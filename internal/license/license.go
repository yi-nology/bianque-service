// Package license 私有化授权（license）机制：加载 → 验签 → 档位/到期/实例数判定。
//
// 这是商业化的头号缺口（docs/PRODUCT_EVOLUTION_20261020.md §2.7）：此前平台
// **没有任何**授权/许可机制——无 license 文件、无签名校验、无到期行为、无
// edition 能力门禁；仓内唯一的 `"edition":"community"` 字面量只是 markettool
// manifest 里的元数据，与运行期无关（private markettool/derive.go:246）。
//
// 本包提供**机制**（不含产品决策——「哪些能力要门禁」是产品问题，见
// HasFeature 与 docs/LICENSE.md）：
//
//   - license 文件格式：JSON + Ed25519 签名（标准库 crypto/ed25519）；
//   - **公钥编译进二进制**（PublicKeyB64）——这是防篡改的前提：改环境变量、
//     换文件、改配置都拿不到企业能力；私钥在运营方手里，**永不入仓**；
//   - 无 license = community edition（现状延续，**不阻塞启动**）；
//   - license 存在但**验签失败 / 已过期** → 降级 community + **明确原因**
//     （不静默——静默会让「买了 license 却没生效」变得无从察觉）。
//
// 关键设计：签名覆盖**除 signature 外的全部字段**（载荷结构体固定顺序
// 序列化），故任何字段被改动都会验签失败；判据是**类型化判定**（errors.Is
// 语义），消费方不要去匹配错误文本。
//
// ⭐ 签名/验签内核 = github.com/yi-nology/gopkg/licensx（gopkg#16 下沉自本包
// 的 Ed25519 机制面，批次五百七十八收编）：
//
//   - **v2 信封**（新签发一律此形态）：`{serial?, issued_at, expires_at?,
//     payload:{edition, customer, issued_at, expires_at?, max_instances?,
//     features?}, signature}`，签名覆盖 serial/issued_at/expires_at/payload
//     的紧凑 JSON（字段序确定；载荷禁 map——键序随机则签名不确定）；
//   - **v1 旧文件**（平铺字段：edition/customer/…/signature，签名覆盖产品
//     payload struct）：**存量客户文件必须继续验得通**（客户侧持久化外置
//     契约，不能在升级时全部失效）⇒ 保留本地 legacy 验签分支；读到 v1 文件
//     重写时也保持 v1 形态（签名面不迁移，避免「读进来还能签出无效文件」）。
//
// 到期/降级语义留在本包（产品 Status 形态），吊销清单能力由上游
// licensx.WithRevokedSerials 提供，本仓当前无分发面故未接。
package license

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"

	"github.com/yi-nology/gopkg/licensx"
)

// Edition 授权档位。
type Edition string

const (
	// EditionCommunity 社区版：未装 license，或 license 无效/过期时的档位。
	// 现状延续（平台本来就没有授权概念），不阻塞启动。
	EditionCommunity Edition = "community"
	// EditionEnterprise 企业版：**仅**装且验签通过且未过期的 license 生效。
	EditionEnterprise Edition = "enterprise"
)

// PublicKeyB64 生产验签公钥（base64 编码的 Ed25519 公钥，32 字节）。
//
// **私钥在运营方手里，永不入仓。** 轮换：跑 `bianque license keygen` 生成新
// 密钥对（私钥落仓外路径），把新公钥填到这里**重新编译**——公钥编译进二进制
// 是防篡改的代价（也是行业惯例：改 env 或换文件都拿不到企业能力）。
//
// ⚠️ 替换本值时**同时**确认：旧 license 将全部失效（签名对不上）——轮换窗口
// 要与客户约定。
//
// 当前值对应 2026-10-20 首次签发用的那把密钥（私钥在运营方手里，仓内无副本）。
const PublicKeyB64 = "BdY0HaLXAJGrZpMJivsvoUB4xlZlyjazIZn2cltc4PQ="

// PublicKey 解析内置公钥。公钥非法 → 返回错误（**不**静默当成 community：
// 那会让「编译时公钥填错」表现为「license 全部无效」，且看不出根因）。
func PublicKey() (ed25519.PublicKey, error) {
	raw, err := base64.StdEncoding.DecodeString(PublicKeyB64)
	if err != nil {
		return nil, ekiterrors.Wrap(err, "内置公钥不是合法 base64")
	}
	if len(raw) != ed25519.PublicKeySize {
		return nil, ekiterrors.Newf("内置公钥长度非法: %d 字节（期望 %d）", len(raw), ed25519.PublicKeySize)
	}
	return ed25519.PublicKey(raw), nil
}

// License license 文件内容（产品视图；线上是 v2 信封或 v1 平铺 JSON，见包注释）。
//
// 签名覆盖除 Signature 外的全部字段：改任何一项都会验签失败。
type License struct {
	// Serial 序列号（v2 信封的顶层字段；吊销对账用。v1 旧文件无此字段）。
	Serial string `json:"serial,omitempty"`
	// Edition 授权档位（community|enterprise；签发时写 enterprise）。
	Edition Edition `json:"edition"`
	// Customer 客户标识（审计与开票用，不参与签名之外的逻辑）。
	Customer string `json:"customer"`
	// IssuedAt 签发时间。
	IssuedAt time.Time `json:"issued_at"`
	// ExpiresAt 到期时间；nil/零值 = 永久授权。
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	// MaxInstances 允许的部署实例数上限；0 = 不限。
	MaxInstances int `json:"max_instances,omitempty"`
	// Features 授权能力清单（企业版可用的能力标识）。
	Features []string `json:"features,omitempty"`
	// Signature base64 的 Ed25519 签名。
	Signature string `json:"signature"`

	// legacy 本实例是否由 v1 平铺文件解出（决定验签面与重写形态）。
	legacy bool
}

// payload 签名载荷的内容（v2 时嵌在信封的 payload 字段；v1 时是整个签名面）。
//
// 用独立 struct 序列化以保证**字段顺序确定**（encoding/json 对 struct 按声明
// 顺序输出）→ 签与验用同一份字节，不依赖 map 迭代顺序。
type payload struct {
	Edition      Edition    `json:"edition"`
	Customer     string     `json:"customer"`
	IssuedAt     time.Time  `json:"issued_at"`
	ExpiresAt    *time.Time `json:"expires_at,omitempty"`
	MaxInstances int        `json:"max_instances,omitempty"`
	Features     []string   `json:"features,omitempty"`
}

// payload 取签名载荷（license → payload；sign 与 verify 共用这一处）。
func (l *License) payload() payload {
	return payload{
		Edition:      l.Edition,
		Customer:     l.Customer,
		IssuedAt:     l.IssuedAt,
		ExpiresAt:    l.ExpiresAt,
		MaxInstances: l.MaxInstances,
		Features:     l.Features,
	}
}

// envelope v2 信封的线上形态（字段序 = licensx.License 的签名面白名单）。
type envelope struct {
	Serial    string          `json:"serial,omitempty"`
	IssuedAt  time.Time       `json:"issued_at,omitempty"`
	ExpiresAt *time.Time      `json:"expires_at,omitempty"`
	Payload   json.RawMessage `json:"payload"`
	Signature string          `json:"signature,omitempty"`
}

// MarshalJSON 序列化为线上形态：
//   - v2（默认）：licensx 信封（payload = 产品 claims 的固定序 JSON）；
//   - v1（本实例由旧平铺文件解出）：保持旧形态——签名面不迁移。
func (l License) MarshalJSON() ([]byte, error) {
	if l.legacy {
		type flat License
		return json.Marshal(flat(l))
	}
	payloadBytes, err := json.Marshal(l.payload())
	if err != nil {
		return nil, ekiterrors.Wrap(err, "license 载荷序列化失败")
	}
	return json.Marshal(envelope{
		Serial:    l.Serial,
		IssuedAt:  l.IssuedAt,
		ExpiresAt: l.ExpiresAt,
		Payload:   payloadBytes,
		Signature: l.Signature,
	})
}

// UnmarshalJSON 解析两种线上形态（v2 信封 / v1 平铺旧文件）。
func (l *License) UnmarshalJSON(b []byte) error {
	var probe struct {
		Payload json.RawMessage `json:"payload"`
	}
	if err := json.Unmarshal(b, &probe); err != nil {
		return err
	}
	if len(probe.Payload) > 0 { // v2 信封
		var env envelope
		if err := json.Unmarshal(b, &env); err != nil {
			return err
		}
		var p payload
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			return ekiterrors.Wrap(err, "license 载荷解析失败")
		}
		l.Serial = env.Serial
		l.Edition, l.Customer = p.Edition, p.Customer
		l.IssuedAt, l.ExpiresAt = env.IssuedAt, env.ExpiresAt
		l.MaxInstances, l.Features = p.MaxInstances, p.Features
		l.Signature = env.Signature
		l.legacy = false
		return nil
	}
	var f struct {
		Serial       string     `json:"serial,omitempty"`
		Edition      Edition    `json:"edition"`
		Customer     string     `json:"customer"`
		IssuedAt     time.Time  `json:"issued_at"`
		ExpiresAt    *time.Time `json:"expires_at,omitempty"`
		MaxInstances int        `json:"max_instances,omitempty"`
		Features     []string   `json:"features,omitempty"`
		Signature    string     `json:"signature"`
	}
	if err := json.Unmarshal(b, &f); err != nil {
		return err
	}
	l.Serial, l.Edition, l.Customer = f.Serial, f.Edition, f.Customer
	l.IssuedAt, l.ExpiresAt = f.IssuedAt, f.ExpiresAt
	l.MaxInstances, l.Features = f.MaxInstances, f.Features
	l.Signature = f.Signature
	l.legacy = true
	return nil
}

// Sign 对给定 license 计算签名并写回 Signature 字段（**私钥在运营方手里**；
// 本函数供签发工具使用，不在运行期路径上）。内核 = licensx.Sign。
func Sign(l *License, priv ed25519.PrivateKey) error {
	if l == nil {
		return errors.New("license 为 nil")
	}
	payloadBytes, err := json.Marshal(l.payload())
	if err != nil {
		return ekiterrors.Wrap(err, "签名载荷序列化失败")
	}
	lx := &licensx.License{
		Serial:    l.Serial,
		IssuedAt:  l.IssuedAt,
		ExpiresAt: l.ExpiresAt,
		Payload:   payloadBytes,
	}
	if err := licensx.Sign(lx, priv); err != nil {
		return err
	}
	l.Signature = lx.Signature
	l.legacy = false
	return nil
}

// ErrSignatureInvalid 签名校验失败（文件被篡改 / 公钥不匹配 / 签名格式非法）。
// 消费方一律 errors.Is 判定，**不要**匹配错误文本。
var ErrSignatureInvalid = errors.New("license 签名校验失败")

// Verify 用给定公钥验签（v2 走 licensx.Verify，v1 走本地 legacy 面）。
// 失败返回 ErrSignatureInvalid 包装的错误。
func (l *License) Verify(pub ed25519.PublicKey) error {
	if l.legacy {
		return l.verifyLegacy(pub)
	}
	payloadBytes, err := json.Marshal(l.payload())
	if err != nil {
		return ekiterrors.Wrap(err, "签名载荷序列化失败")
	}
	lx := &licensx.License{
		Serial:    l.Serial,
		IssuedAt:  l.IssuedAt,
		ExpiresAt: l.ExpiresAt,
		Payload:   payloadBytes,
		Signature: l.Signature,
	}
	if err := lx.Verify(pub); err != nil {
		return wrapSigErr(err)
	}
	return nil
}

// verifyLegacy v1 旧文件验签（签名只覆盖产品 payload struct，不含信封字段）。
// **存量客户文件的外置契约**：这段不能删——删了等于升级即全部授权失效。
func (l *License) verifyLegacy(pub ed25519.PublicKey) error {
	if len(pub) != ed25519.PublicKeySize {
		return fmt.Errorf("%w: 公钥长度非法（%d 字节）", ErrSignatureInvalid, len(pub))
	}
	sig, err := base64.StdEncoding.DecodeString(l.Signature)
	if err != nil {
		return fmt.Errorf("%w: 签名不是合法 base64（%v）", ErrSignatureInvalid, err)
	}
	if len(sig) != ed25519.SignatureSize {
		return fmt.Errorf("%w: 签名长度非法（%d 字节）", ErrSignatureInvalid, len(sig))
	}
	b, err := json.Marshal(l.payload())
	if err != nil {
		return ekiterrors.Wrap(err, "签名载荷序列化失败")
	}
	if !ed25519.Verify(pub, b, sig) {
		return fmt.Errorf("%w: 内容与签名不匹配（文件被改动，或公钥不是签发方那把）", ErrSignatureInvalid)
	}
	return nil
}

// wrapSigErr 上游签名哨兵 → 本包哨兵（文本去重，保留上游的具体原因）。
func wrapSigErr(err error) error {
	if errors.Is(err, licensx.ErrSignatureInvalid) {
		detail := strings.TrimSpace(strings.TrimPrefix(err.Error(), licensx.ErrSignatureInvalid.Error()))
		detail = strings.TrimSpace(strings.TrimPrefix(detail, ":"))
		if detail != "" {
			return fmt.Errorf("%w: %s", ErrSignatureInvalid, detail)
		}
	}
	return fmt.Errorf("%w: %v", ErrSignatureInvalid, err)
}

// Status license 加载结果（自解释：为什么不是企业版写在 Reason 里）。
type Status struct {
	// Loaded 是否找到 license 文件。
	Loaded bool `json:"loaded"`
	// Valid 验签通过且未过期。
	Valid bool `json:"valid"`
	// Edition 生效档位（无效时 = community）。
	Edition Edition `json:"edition"`
	// Customer 客户标识。
	Customer string `json:"customer,omitempty"`
	// Features 授权能力清单。
	Features []string `json:"features,omitempty"`
	// ExpiresAt 到期时间（nil=永久）。
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	// MaxInstances 实例数上限（0=不限）。
	MaxInstances int `json:"max_instances,omitempty"`
	// Reason 未装/无效/已过期的原因（完全有效时为空）。
	Reason string `json:"reason,omitempty"`
}

// Load 加载并校验 license 文件（用内置公钥）。
//
// 语义：
//   - path 为空或文件不存在 → community edition（现状延续，不阻塞启动）；
//   - 文件存在但解析失败/验签失败/已过期 → **降级 community + 明确原因**。
//
// 为什么不因无效 license 拒绝启动：平台要能启动才能让运维**看见**「你的
// license 无效」并去查（拒绝启动会让人只知道「起不来」）。防篡改靠的是
// 「无效 license 拿不到企业能力」，不是靠拒绝启动。
func Load(path string) Status {
	pub, err := PublicKey()
	if err != nil {
		return Status{Edition: EditionCommunity, Reason: "内置公钥不可用: " + err.Error()}
	}
	return LoadWith(path, pub)
}

// LoadWith 用给定公钥加载并校验（测试注入测试密钥用；生产走 Load）。
func LoadWith(path string, pub ed25519.PublicKey) Status {
	if path == "" {
		return Status{Edition: EditionCommunity, Reason: "未配置 license 文件（运行于 community edition）"}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return Status{Edition: EditionCommunity, Reason: "license 文件不存在（运行于 community edition）"}
		}
		return Status{Edition: EditionCommunity, Reason: "license 文件读取失败: " + err.Error()}
	}
	var l License
	if err := json.Unmarshal(raw, &l); err != nil {
		return Status{Edition: EditionCommunity, Reason: "license 文件解析失败: " + err.Error()}
	}
	if err := l.Verify(pub); err != nil {
		return Status{Edition: EditionCommunity, Reason: err.Error()}
	}
	if l.Edition != EditionEnterprise {
		return Status{
			Loaded: true, Valid: true, Edition: l.Edition, Customer: l.Customer,
			Features: l.Features, ExpiresAt: l.ExpiresAt, MaxInstances: l.MaxInstances,
			Reason: "license 档位为 " + string(l.Edition) + "（非 enterprise）",
		}
	}
	if l.ExpiresAt != nil && !l.ExpiresAt.IsZero() && time.Now().After(*l.ExpiresAt) {
		return Status{
			Loaded: true, Edition: EditionCommunity, Customer: l.Customer,
			Features: l.Features, ExpiresAt: l.ExpiresAt, MaxInstances: l.MaxInstances,
			Reason: "license 已于 " + l.ExpiresAt.Format(time.RFC3339) + " 过期（降级为 community edition）",
		}
	}
	return Status{
		Loaded: true, Valid: true, Edition: EditionEnterprise, Customer: l.Customer,
		Features: l.Features, ExpiresAt: l.ExpiresAt, MaxInstances: l.MaxInstances,
	}
}

// HasFeature 某能力是否在授权清单内。**仅企业版**且清单列出时为真——
// community 档的能力门禁由调用方自己判（社区能力不经过 license）。
func (s Status) HasFeature(name string) bool {
	if s.Edition != EditionEnterprise || !s.Valid {
		return false
	}
	return slices.Contains(s.Features, name)
}

// AllowsInstances 部署实例数是否在授权范围内。max_instances=0 = 不限。
// 判据只读本机状态，**不**做跨副本计数（那需要集群协调，属另说）——调用方
// 传本副本数即可。
func (s Status) AllowsInstances(n int) bool {
	if s.MaxInstances <= 0 {
		return true
	}
	return n <= s.MaxInstances
}

// Keygen 生成新的签名密钥对（供轮换）。**私钥必须写到仓外路径**——调用方
// 负责落盘位置（CLI 默认写 ~/.bianque/ 并告警）。内核 = licensx.Keygen。
func Keygen() (pub ed25519.PublicKey, priv ed25519.PrivateKey, err error) {
	return licensx.Keygen()
}
