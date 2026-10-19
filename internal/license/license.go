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
// 关键设计：签名覆盖**除 signature 外的全部字段**（payload 结构体固定顺序
// 序列化），故任何字段被改动都会验签失败；判据是**类型化判定**（errors.Is
// 语义），消费方不要去匹配错误文本。
package license

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"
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
		return nil, fmt.Errorf("内置公钥不是合法 base64: %w", err)
	}
	if len(raw) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("内置公钥长度非法: %d 字节（期望 %d）", len(raw), ed25519.PublicKeySize)
	}
	return ed25519.PublicKey(raw), nil
}

// License license 文件内容（JSON）。
//
// 签名覆盖除 Signature 外的全部字段：改任何一项都会验签失败。
type License struct {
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
}

// payload 签名覆盖的内容（除 signature 外全部字段）。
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

// Sign 对给定 license 计算签名并写回 Signature 字段（**私钥在运营方手里**；
// 本函数供签发工具使用，不在运行期路径上）。
func Sign(l *License, priv ed25519.PrivateKey) error {
	if len(priv) != ed25519.PrivateKeySize {
		return fmt.Errorf("私钥长度非法: %d 字节（期望 %d）", len(priv), ed25519.PrivateKeySize)
	}
	b, err := json.Marshal(l.payload())
	if err != nil {
		return fmt.Errorf("签名载荷序列化失败: %w", err)
	}
	l.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, b))
	return nil
}

// ErrSignatureInvalid 签名校验失败（文件被篡改 / 公钥不匹配 / 签名格式非法）。
// 消费方一律 errors.Is 判定，**不要**匹配错误文本。
var ErrSignatureInvalid = errors.New("license 签名校验失败")

// Verify 用给定公钥验签。失败返回 ErrSignatureInvalid 包装的错误。
func (l *License) Verify(pub ed25519.PublicKey) error {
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
		return fmt.Errorf("签名载荷序列化失败: %w", err)
	}
	if !ed25519.Verify(pub, b, sig) {
		return fmt.Errorf("%w: 内容与签名不匹配（文件被改动，或公钥不是签发方那把）", ErrSignatureInvalid)
	}
	return nil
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
	for _, f := range s.Features {
		if f == name {
			return true
		}
	}
	return false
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
// 负责落盘位置（CLI 默认写 ~/.bianque/ 并告警）。
func Keygen() (pub ed25519.PublicKey, priv ed25519.PrivateKey, err error) {
	return ed25519.GenerateKey(nil)
}
