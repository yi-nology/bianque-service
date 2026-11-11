// 通用 webhook 事件源服务（批次八十四，spec docs/COMPETENCE_UPLIFT_SPEC §3，对标
// CubePlex triggers 管道）：外部事件按源接入，管道五段——鉴权（Bearer token 或
// HMAC-SHA256 签名，按源二选一强制）→ 限频（每源滑动窗口）→ 过滤（确定性字段匹配）
// → 模板（{{path}} 占位渲染会话输入）→ 建会话（机器身份 creator=webhook:<name>，
// 治理链零旁路：审批/执行策略与告警同语义）。每步留痕 bq_webhook_event（管理面
// 「最近触发」+拒绝原因溯源）。告警 webhook（alert_svc：幂等+风暴合并+链路由领域
// 语义）保持独立并存——本平面是泛化新面不是替代（A2 段守门）。
package webhook

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/redact"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/oagentkit/guardx/logredact"
	"github.com/oekit/concurrency/ratelimit"
	ekituidgen "github.com/oekit/kitx/uidgen"
	"github.com/yi-nology/goagent-kernel/pii"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/service/common"
	"git.enjoye.top/enjoydream/bianque/internal/service/content"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
	"git.enjoye.top/enjoydream/bianque/internal/service/session"
	ekiterrors "github.com/oekit/pkg/errors"
)

// 源名 slug 与载荷体量口径。
var webhookNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,63}$`)

const (
	// WebhookBodyMaxBytes 请求体上限（防大载荷打爆内存；截断即拒，不静默剪）。
	WebhookBodyMaxBytes = 512 * 1024
	// webhookPayloadCap 留痕载荷快照上限。
	webhookPayloadCap = 2000
	// webhookInputCap 渲染后会话输入上限（对齐 session.MaxInputLen 语义，模板膨胀在此收口）。
	webhookInputCap = 16000
	// webhookEventsRetentionDays 留痕保留窗口（启动清扫）。
	webhookEventsRetentionDays = 7
)

// WebhookFilter 过滤条目（Filters 列 JSON 数组元素）：payload 按 path 取值做确定性
// 匹配，全部条目命中才放行（AND）。op ∈ eq|ne|contains|exists|regex。
type WebhookFilter struct {
	Path  string `json:"path"`
	Op    string `json:"op"`
	Value string `json:"value,omitempty"`
}

// WebhookFilterBuilders op→判定策略表（此前词表 map 与 FilterHit switch 两处各持一半，
// 2026-10-04 收口为注册表）：has 门槛由各算子自表（取值缺失时仅 exists 与 ne 可命中）；
// 校验侧合法值 WebhookFilterOps 由本表键派生——新增算子只加一行，校验与执行永不分叉。
var WebhookFilterBuilders = map[string]func(f WebhookFilter, v any, has bool) bool{
	"exists": func(f WebhookFilter, _ any, has bool) bool { return has == (f.Value == "true" || f.Value == "") },
	"ne":     func(f WebhookFilter, v any, has bool) bool { return has && stringify(v) != f.Value },
	"eq":     func(f WebhookFilter, v any, has bool) bool { return has && stringify(v) == f.Value },
	"contains": func(f WebhookFilter, v any, has bool) bool {
		return has && strings.Contains(stringify(v), f.Value)
	},
	"regex": func(f WebhookFilter, v any, has bool) bool {
		if !has {
			return false
		}
		re, err := regexp.Compile(f.Value)
		return err == nil && re.MatchString(stringify(v))
	},
}

// WebhookFilterOps 合法算子词表（由策略表键派生）。
var WebhookFilterOps = func() map[string]bool {
	ops := make(map[string]bool, len(WebhookFilterBuilders))
	for op := range WebhookFilterBuilders {
		ops[op] = true
	}
	return ops
}()

// 拒绝原因（bq_webhook_event.reason；留痕可溯源）。
const (
	whRejUnknownSource = "unknown_source"
	whRejDisabled      = "disabled"
	whRejBadToken      = "bad_token"
	whRejBadSignature  = "bad_signature"
	whRejRateLimited   = "rate_limited"
	whRejBadPayload    = "bad_payload"
	whRejFiltered      = "filtered"
	whRejError         = "error"
	whRejNoAnchor      = "no_anchor" // sink=memory 但源未配 host/cluster 锚点（批次九十一）
)

// webhookSinkMemory 事件去向取值：事件→事实卡候选（needs_review），不建会话。
const webhookSinkMemory = "memory"

type WebhookSvc struct {
	db       *gorm.DB
	sessions *session.SessionSvc
	memory   *content.MemorySvc // sink=memory 沉淀面（SetMemory 注入；nil 时该类源报 error 留痕）
	teams    *identity.TeamSvc  // 团队域（批次一百一十二入口平面团队化收官；可 nil=退化 global 语义)
	// rl 每源滑动窗口（批次四百七十九收编 KeyedLimiterOf：原手搓 map+mutex 无空闲
	// 回收——停用源死窗常驻；库版带 IdleTTL 回收与容量护栏）。
	rl *ratelimit.KeyedLimiter
}

// srcWindow 源限频档（内嵌 *SlidingWindow 承接全部 Limiter 方法集；perMin 随源
// 配置动态变化，换档经 KeyedLimiterOf.Replace 重建窗口——档位自报，免再持一份
// 键→档映射）。
type srcWindow struct {
	perMin int
	*ratelimit.SlidingWindow
}

func NewWebhookSvc(db *gorm.DB, sessions *session.SessionSvc) *WebhookSvc {
	return &WebhookSvc{db: db, sessions: sessions,
		rl: ratelimit.NewKeyedLimiterByFunc(func(string) ratelimit.Limiter { return nil },
			ratelimit.WithIdleTTL[string](10*time.Minute), ratelimit.WithMaxEntries[string](1000))}
}

// Close 释放限频表的后台清扫协程（进程内单例通常无需调用；测试构造多实例时防堆积）。
func (s *WebhookSvc) Close() { s.rl.Close() }

// SetMemory 注入记忆面（sink=memory 沉淀用；批次九十一）。
func (s *WebhookSvc) SetMemory(m *content.MemorySvc) { s.memory = m }

// SetTeams 注入团队域（批次一百一十二；组合根装配）。
func (s *WebhookSvc) SetTeams(t *identity.TeamSvc) { s.teams = t }

// IngestResult 接入结果（filtered 也是成功送达——HTTP 200 由 handler 判 Accepted 定形态）。
type IngestResult struct {
	Accepted  bool   `json:"accepted"`
	Reason    string `json:"reason,omitempty"`
	SessionID string `json:"session_id,omitempty"`
}

// Ingest 接入主流程：源查找 → 启停 → 鉴权 → 限频 → 载荷 → 过滤 → 模板 → 建会话，
// 每步落留痕。硬拒绝（未知源/停用/鉴权/限频/坏载荷）返回 BizError（handler 直透状态
// 码）；filtered 走 Accepted=false 正常返回。
func (s *WebhookSvc) Ingest(ctx context.Context, name, bearer, whToken, signature string, body []byte) (*IngestResult, error) {
	snap := payloadSnap(body)
	src, err := repo.GetWebhookSource(ctx, s.db, name)
	if err != nil {
		return nil, err
	}
	if src == nil {
		s.record(ctx, name, whRejUnknownSource, "", snap)
		return nil, ekiterrors.NewNotFoundError("事件源不存在")
	}
	if !src.Enabled {
		s.record(ctx, name, whRejDisabled, "", snap)
		return nil, ekiterrors.NewForbiddenError("事件源已停用")
	}
	// 鉴权（第一段）：signature_required 强制 HMAC；否则 Bearer/X-Webhook-Token 之一
	// 命中即可。subtle 恒时比较防时序侧信道。
	if src.SignatureRequired {
		if !verifySignature(src.Secret, signature, body) {
			s.record(ctx, name, whRejBadSignature, "", snap)
			return nil, ekiterrors.NewUnauthorizedError("签名校验失败（X-Bianque-Signature: sha256=<hex>）")
		}
	} else if !tokenMatch(src.Secret, bearer, whToken) {
		s.record(ctx, name, whRejBadToken, "", snap)
		return nil, ekiterrors.NewUnauthorizedError("鉴权失败（Authorization: Bearer <secret> 或 X-Webhook-Token）")
	}
	// 限频（第二段）：超窗 429——「不跑在准入时明说」，与队列钳制同哲学。
	if !s.allowRate(name, src.RatePerMin) {
		s.record(ctx, name, whRejRateLimited, "", snap)
		return nil, ekiterrors.NewBizErrorWithStatus(429, 429,
			fmt.Sprintf("事件源触发超限（%d/分钟）", src.RatePerMin))
	}
	// 载荷（第三段前置）：必须是 JSON 对象（点路径过滤/模板的根形态）。
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		s.record(ctx, name, whRejBadPayload, "", snap)
		return nil, ekiterrors.NewBadRequestError("载荷必须是 JSON 对象: " + err.Error())
	}
	// 过滤（第三段）：任一条目不命中即静默放行不动作（送达成功、平台选择不响应）。
	if ok, fop := matchFilters(src.Filters, payload); !ok {
		s.record(ctx, name, whRejFiltered, "", snap)
		return &IngestResult{Accepted: false, Reason: "filtered（" + fop + " 未命中）"}, nil
	}
	// 模板（第四段）→ 事件去向分流 → 建会话（第五段，治理链零旁路：审批/执行策略与
	// 告警同语义；机器身份不置目标待确认、不受审批分离钳制、豁免匿名配额）。链入口与
	// chains/run 同机制：entry=chain + expert_slug=链 slug（PinnedExpert 锚点，无输入前缀）。
	input := renderTemplate(src.Template, src.Name, payload)
	// 事件去向（批次九十一 G14）：sink=memory → 事实卡候选（needs_review 待裁决），
	// 不建会话；锚点二态 cluster 优先/host 回落（memorySubjectOf 同语义），双缺配拒收。
	if src.Sink == webhookSinkMemory {
		kind, subject := model.MemorySubjectCluster, strings.TrimSpace(src.Cluster)
		if subject == "" {
			kind, subject = model.MemorySubjectHost, strings.TrimSpace(src.Host)
		}
		if subject == "" {
			s.record(ctx, name, whRejNoAnchor, "", snap)
			return nil, ekiterrors.NewBadRequestError("sink=memory 事件源需配置 host 或 cluster 锚点")
		}
		if s.memory == nil {
			s.record(ctx, name, whRejError, "", snap)
			return nil, ekiterrors.NewBizErrorWithStatus(500, 500, "记忆面未装配（sink=memory 不可用）")
		}
		if _, _, err := s.memory.CreateFromEvent(ctx, kind, subject, input, src.TeamID); err != nil { // 事实卡随源落团（批次一百一十五）
			s.record(ctx, name, whRejError, "", snap)
			return nil, err
		}
		s.record(ctx, name, "", "", snap)
		return &IngestResult{Accepted: true}, nil
	}
	sess, err := s.sessions.Create(ctx, src.Entry, input, src.Host, src.Cluster, src.ExpertSlug, "", "",
		model.CreatorWebhook+src.Name, identity.Viewer{})
	if err != nil {
		s.record(ctx, name, whRejError, "", snap)
		return nil, err
	}
	// 产出会话随源落团（批次一百一十二入口平面收官）：best-effort，留痕不炸主流程。
	if src.TeamID != "" {
		if terr := repo.SetSessionTeamID(ctx, s.db, sess.SessionID, src.TeamID); terr != nil {
			fmt.Printf("[webhook] 源 %s 产出会话 %s 落团队 %s 失败: %v\n", name, sess.SessionID, src.TeamID, terr)
		}
	}
	s.record(ctx, name, "", sess.SessionID, snap)
	return &IngestResult{Accepted: true, SessionID: sess.SessionID}, nil
}

// record 触发留痕（失败不阻断主流程——观测有损原则）。
func (s *WebhookSvc) record(ctx context.Context, source, reason, sessionID, snap string) {
	status, r := "accepted", ""
	if reason != "" {
		status, r = "rejected", reason
	}
	_ = repo.CreateWebhookEvent(ctx, s.db, &model.WebhookEvent{
		Source: source, Status: status, Reason: r, SessionID: sessionID, Payload: snap,
	})
}

// allowRate 每源滑动窗口限频（0=不限；ekit ratelimit.SlidingWindow，1min 窗）。
// 内存态：cluster 按副本计（文档已注明）。换档（perMin 变更）经 Replace 重建窗口。
// ⭐ concurrency#135 修复后（v0.26+）：NewSlidingWindow(…, 0)=不限流恒放行、负值 panic
// ——0 短路与库语义一致（省建桶），负值经配置面校验拒载（webhook_svc.go RatePerMin
// 越界检查）不到达此处；库不再静默恒拒（修复前 0 会静默拒绝一切流量）。
func (s *WebhookSvc) allowRate(name string, perMin int) bool {
	if perMin <= 0 {
		return true
	}
	if cur, ok := s.rl.Get(name).(*srcWindow); !ok || cur.perMin != perMin {
		s.rl.Replace(name, &srcWindow{perMin: perMin, SlidingWindow: ratelimit.NewSlidingWindow(time.Minute, perMin)})
	}
	return s.rl.Allow(name)
}

// payloadSnap 载荷快照（留痕截断 + 三层脱敏，批次三百七十八）。
//
// # 为什么必须脱敏（缺口本体，台账 §8.32.8）
//
// 快照是**入站请求体原文**，而 Ingest 的**第一行**就取它 ⇒ 任何分支
// （未知源 / 停用 / 鉴权失败 / 限频 / 坏载荷）都会把 body 落进
// bq_webhook_event.payload。此前**零脱敏** ⇒ 外部系统推来的凭据与手机号
// **明文进库**（探针实测：`{"password":"p@ssw0rd","phone":"13812345678"}`
// 原样落库）。该表保留窗口 7 天（启动清扫）且 `ListEvents` 可查。
//
// # 三层与顺序（与事件面 publish.Pub / 审计链 audit_svc.Record 同构）
//
// 值模式（logredact）→ 键名面（internal/redact）→ PII（pii）。
//
// **先脱敏再截断**（顺序不能反）：截断在前 ⇒ JSON 变得不完整 ⇒ 键名面
// 无从命中（只能回落文本级值模式）。
// **实测校正**（探针，见台账 §8.34）：文本级值模式**能**覆盖 JSON 文本形态
// （`"password":"x"` → `"password=****"`）⇒ 对**字符串值**而言顺序不敏感；
// 但**只有键名面能覆盖的形态**（敏感键的**值是对象/数组** ⇒ 文本级值模式
// 打不到内层明文）会漏 ⇒ 顺序一旦倒置，这类载荷的明文就留在快照里。
//
// # 凭据打码**不依赖 PII 开关**
//
// 值模式与键名面是无条件的（logredact / redact 都不看 pii 的全局开关）⇒
// 即使生产把 PII 关掉（`run.go` 的 `pii.SetEnabled(cfg.PIIValueMaskOn())`），
// **凭据也不会明文入库**；PII 只决定手机号/身份证这类**个人信息**打不打码。
//
// # 键名面用**子串**口径（`redact.LooseKey`）
//
// webhook 载荷由**外部系统**决定，键空间不可控 ⇒ 取严（同审计链取舍：
// 留痕里少一个计量数字的代价，远小于留明文凭据）。
//
// # 形态变化（已知且刻意）
//
// JSON body 脱敏后**重新序列化** ⇒ 快照不再逐字等于原 body（键序按
// json.Marshal 稳定、空白消失），但**语义等价**；非 JSON body 保留原文本
// （只过值模式 + PII）。快照的第一用途是**排障**（看清请求体里有什么），
// 不是「逐字回放」⇒ 语义等价足够。
func payloadSnap(body []byte) string {
	snap := string(body)
	var obj any
	if err := json.Unmarshal(body, &obj); err != nil {
		// 非 JSON（坏载荷分支也会留痕）：回落字符串级值模式 + PII。
		snap = logredact.Redact(snap)
		snap = common.PiiRedact(pii.SurfaceOutput, snap)
	} else {
		// 结构化 body：三层脱敏后重新序列化。
		out := logredact.RedactValue(obj)
		out = redact.RedactKeys(out, "***", redact.LooseKey)
		out = common.PiiRedactValue(pii.SurfaceOutput, out)
		if b, err := json.Marshal(out); err == nil {
			snap = string(b)
		}
	}
	return snap[:min(len(snap), webhookPayloadCap)]
}

// verifySignature HMAC-SHA256 验签：头形态 `sha256=<hex hex小写>`，对原始 body 计算。
func verifySignature(secret, header string, body []byte) bool {
	const prefix = "sha256="
	if secret == "" || !strings.HasPrefix(header, prefix) {
		return false
	}
	got := strings.TrimPrefix(header, prefix)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	want := hex.EncodeToString(mac.Sum(nil))
	return subtle.ConstantTimeCompare([]byte(want), []byte(got)) == 1
}

// tokenMatch 裸 token 双通道（Bearer 优先）恒时比较。
func tokenMatch(secret, bearer, whToken string) bool {
	if secret == "" {
		return false
	}
	ok := subtle.ConstantTimeCompare([]byte(secret), []byte(strings.TrimPrefix(bearer, "Bearer "))) == 1 ||
		subtle.ConstantTimeCompare([]byte(secret), []byte(whToken)) == 1
	return ok
}

// matchFilters 全条目 AND 匹配；返回未命中条目的 op 供留痕定位。
func matchFilters(raw string, payload map[string]any) (bool, string) {
	if strings.TrimSpace(raw) == "" {
		return true, ""
	}
	var fs []WebhookFilter
	if err := json.Unmarshal([]byte(raw), &fs); err != nil {
		return false, "filters"
	}
	for _, f := range fs {
		v, has := lookupPath(payload, f.Path)
		if !FilterHit(f, v, has) {
			return false, f.Op
		}
	}
	return true, ""
}

// FilterHit 单条目判定：未登记 op 恒 false（deny by default）；has 门槛在策略表内表达。
func FilterHit(f WebhookFilter, v any, has bool) bool {
	build, ok := WebhookFilterBuilders[f.Op]
	return ok && build(f, v, has)
}

// lookupPath 点分路径取值：map 逐层下钻 + 数组数字下标；返回 (值, 是否存在)。
func lookupPath(payload map[string]any, path string) (any, bool) {
	if path == "" {
		return nil, false
	}
	var cur any = payload
	for seg := range strings.SplitSeq(path, ".") {
		switch node := cur.(type) {
		case map[string]any:
			v, ok := node[seg]
			if !ok {
				return nil, false
			}
			cur = v
		case []any:
			idx, err := strconv.Atoi(seg)
			if err != nil || idx < 0 || idx >= len(node) {
				return nil, false
			}
			cur = node[idx]
		default:
			return nil, false
		}
	}
	return cur, true
}

// stringify 标量原样、容器紧凑 JSON（模板/过滤共用一个字符串化口径）。
func stringify(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case bool:
		return strconv.FormatBool(t)
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	default:
		b, err := json.Marshal(t)
		if err != nil {
			return fmt.Sprintf("%v", t)
		}
		return string(b)
	}
}

// tmplPlaceholderRe 模板占位：{{path}} / {{_raw}} / {{_source}}（路径段字母数字._-）。
var tmplPlaceholderRe = regexp.MustCompile(`\{\{\s*([A-Za-z0-9_.\-]+)\s*\}\}`)

// renderTemplate 模板渲染（确定性替换，占位未知路径替换为空串——不报错不阻断）。
// 空模板回退缺省形态：来源+载荷紧凑 JSON（模板未配时事件文本仍有完整信息量）。
func renderTemplate(tmpl, source string, payload map[string]any) string {
	raw := compactJSON(payload)
	if strings.TrimSpace(tmpl) == "" {
		return fmt.Sprintf("收到外部事件（webhook 源: %s）。事件载荷：\n%s", source, raw)
	}
	out := tmplPlaceholderRe.ReplaceAllStringFunc(tmpl, func(m string) string {
		path := tmplPlaceholderRe.FindStringSubmatch(m)[1]
		switch path {
		case "_raw":
			return raw
		case "_source":
			return source
		}
		if v, ok := lookupPath(payload, path); ok {
			return stringify(v)
		}
		return ""
	})
	if len(out) > webhookInputCap {
		out = out[:webhookInputCap] + "\n…（模板渲染结果超限截断）"
	}
	return out
}

func compactJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// ── 管理面 CRUD ──

// WebhookSourceInput 创建/更新共用入参（handler 从 IDL Req 平移）。布尔用指针三态：
// nil=保持不变（Update）/缺省（Create：signature_required=false、enabled=true）——
// 「不带字段」绝不隐含 false，否则部分提交会静默停用源（实弹在案）。
type WebhookSourceInput struct {
	Name              string
	Entry             string
	ExpertSlug        string
	Host              string
	Cluster           string
	Filters           string
	Template          string
	SignatureRequired *bool
	RatePerMin        int
	Enabled           *bool
	Sink              string // 空=建会话|memory=事件→事实卡候选
	TeamID            string // 团队作用域（批次一百一十二）：空=全局仅 admin；非空=本队源
}

// validateSource 源配置校验：slug/entry/filters JSON+op+regex/数值域。返回规整后的 input。
func validateSource(in WebhookSourceInput) (WebhookSourceInput, error) {
	in.Name = strings.TrimSpace(in.Name)
	if !webhookNameRe.MatchString(in.Name) {
		return in, ekiterrors.NewBadRequestError("源名非法（小写字母数字连字符，3-64 位，字母或数字开头）: " + in.Name)
	}
	in.Entry = strings.TrimSpace(in.Entry)
	switch in.Entry {
	case "incident", "patrol", "query", "chain":
	default:
		return in, ekiterrors.NewBadRequestError("entry 非法（incident|patrol|query|chain）: " + in.Entry)
	}
	if in.RatePerMin < 0 || in.RatePerMin > 10000 {
		return in, ekiterrors.NewBadRequestError("rate_per_min 越界（0=不限，上限 10000）")
	}
	if strings.TrimSpace(in.Filters) != "" {
		var fs []WebhookFilter
		if err := json.Unmarshal([]byte(in.Filters), &fs); err != nil {
			return in, ekiterrors.NewBadRequestError("filters 必须是 JSON 数组: " + err.Error())
		}
		for _, f := range fs {
			if !WebhookFilterOps[f.Op] {
				return in, ekiterrors.NewBadRequestError("过滤 op 非法（eq|ne|contains|exists|regex）: " + f.Op)
			}
			if f.Op == "regex" {
				if _, err := regexp.Compile(f.Value); err != nil {
					return in, ekiterrors.NewBadRequestError("过滤 regex 编译失败: " + err.Error())
				}
			}
			if f.Path == "" {
				return in, ekiterrors.NewBadRequestError("过滤 path 必填")
			}
		}
	}
	if len(in.Template) > webhookInputCap {
		return in, ekiterrors.NewBadRequestError("template 过长")
	}
	in.Sink = strings.TrimSpace(in.Sink)
	switch in.Sink {
	case "", webhookSinkMemory:
	default:
		return in, ekiterrors.NewBadRequestError("sink 非法（空=建会话|memory=事实卡候选）: " + in.Sink)
	}
	return in, nil
}

// Create 建源（批次一百一十二接 Viewer：admin 任意含全局；成员须挂本队——入口平面
// 守卫原语同款）。
func (s *WebhookSvc) Create(ctx context.Context, in WebhookSourceInput, v identity.Viewer) (*model.WebhookSource, error) {
	mine := identity.MineTeamsOf(ctx, s.teams, v)
	if !identity.EntryTeamWriteAllowed(v, in.TeamID, mine) {
		return nil, ekiterrors.NewForbiddenError("全局事件源仅管理员可建；团队源须挂本队")
	}
	if err := identity.EntryTeamClaimable(ctx, s.db, s.teams, v, "", in.TeamID, mine); err != nil {
		return nil, err
	}
	in, err := validateSource(in)
	if err != nil {
		return nil, err
	}
	if dup, _ := repo.GetWebhookSource(ctx, s.db, in.Name); dup != nil {
		return nil, ekiterrors.NewConflictError("事件源已存在: " + in.Name)
	}
	if in.ExpertSlug != "" && s.sessions != nil {
		// 团队派发闸（批次二百四十一）：配置保存是真人操作面，团队链归属照闸
		if err := s.sessions.ValidateExpertSlugFor(in.ExpertSlug, v, ""); err != nil {
			return nil, err
		}
	}
	row := &model.WebhookSource{
		Name: in.Name, Secret: newWebhookSecret(), Entry: in.Entry,
		ExpertSlug: in.ExpertSlug, Host: in.Host, Cluster: in.Cluster,
		Filters: strings.TrimSpace(in.Filters), Template: in.Template, Sink: in.Sink,
		SignatureRequired: in.SignatureRequired != nil && *in.SignatureRequired,
		RatePerMin:        in.RatePerMin,
		Enabled:           in.Enabled == nil || *in.Enabled,
		TeamID:            in.TeamID,
	}
	if err := repo.CreateWebhookSource(ctx, s.db, row); err != nil {
		return nil, err
	}
	return row, nil
}

// Update 整对象更新（name/secret 不可变；enabled 显式字段）。批次一百一十二接
// Viewer：非 admin 仅本队源；整对象语义下 in.TeamID 空即回全局——成员操作本队源
// 传空会被守卫拒（成员不可降级为全局）。
func (s *WebhookSvc) Update(ctx context.Context, name string, in WebhookSourceInput, v identity.Viewer) (*model.WebhookSource, error) {
	in, err := validateSource(in)
	if err != nil {
		return nil, err
	}
	row, err := repo.GetWebhookSource(ctx, s.db, name)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, ekiterrors.NewNotFoundError("事件源不存在")
	}
	mine := identity.MineTeamsOf(ctx, s.teams, v)
	if !identity.EntryTeamWriteAllowed(v, row.TeamID, mine) {
		return nil, ekiterrors.NewForbiddenError("仅管理员或本队成员可改该事件源")
	}
	if err := identity.EntryTeamClaimable(ctx, s.db, s.teams, v, row.TeamID, in.TeamID, mine); err != nil {
		return nil, err
	}
	if in.ExpertSlug != "" && in.ExpertSlug != row.ExpertSlug && s.sessions != nil {
		// 团队派发闸（批次二百四十一）：同上，真人配置面照闸
		if err := s.sessions.ValidateExpertSlugFor(in.ExpertSlug, v, ""); err != nil {
			return nil, err
		}
	}
	row.Entry, row.ExpertSlug, row.Host, row.Cluster = in.Entry, in.ExpertSlug, in.Host, in.Cluster
	row.Filters, row.Template, row.Sink = strings.TrimSpace(in.Filters), in.Template, in.Sink
	if in.SignatureRequired != nil {
		row.SignatureRequired = *in.SignatureRequired
	}
	if in.Enabled != nil {
		row.Enabled = *in.Enabled
	}
	row.RatePerMin = in.RatePerMin
	row.TeamID = in.TeamID
	if err := repo.SaveWebhookSource(ctx, s.db, row); err != nil {
		return nil, err
	}
	return row, nil
}

// Delete 删源（留痕保留——历史可溯源）。批次一百一十二：非 admin 仅本队源。
func (s *WebhookSvc) Delete(ctx context.Context, name string, v identity.Viewer) (bool, error) {
	row, err := repo.GetWebhookSource(ctx, s.db, name)
	if err != nil {
		return false, err
	}
	if row == nil {
		return false, ekiterrors.NewNotFoundError("事件源不存在")
	}
	if !identity.EntryTeamWriteAllowed(v, row.TeamID, identity.MineTeamsOf(ctx, s.teams, v)) {
		return false, ekiterrors.NewForbiddenError("仅管理员或本队成员可删该事件源")
	}
	n, err := repo.DeleteWebhookSource(ctx, s.db, name)
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// ResetSecret 重置密钥（旧密钥立即失效；仅本次响应返回新密钥）。批次一百一十二：
// 非 admin 仅本队源。
func (s *WebhookSvc) ResetSecret(ctx context.Context, name string, v identity.Viewer) (string, error) {
	row, err := repo.GetWebhookSource(ctx, s.db, name)
	if err != nil {
		return "", err
	}
	if row == nil {
		return "", ekiterrors.NewNotFoundError("事件源不存在")
	}
	if !identity.EntryTeamWriteAllowed(v, row.TeamID, identity.MineTeamsOf(ctx, s.teams, v)) {
		return "", ekiterrors.NewForbiddenError("仅管理员或本队成员可重置该事件源密钥")
	}
	row.Secret = newWebhookSecret()
	if err := repo.SaveWebhookSource(ctx, s.db, row); err != nil {
		return "", err
	}
	return row.Secret, nil
}

// ListSources 管理列表（secret 不出层——视图由 handler 组装）。批次一百零六读面
// 过滤：admin 全量；成员=全局+本队（读面收口由 handler requireLogin）。
func (s *WebhookSvc) ListSources(ctx context.Context, v identity.Viewer) ([]model.WebhookSource, error) {
	rows, err := repo.ListWebhookSources(ctx, s.db)
	if err != nil {
		return nil, err
	}
	if v.Admin() {
		return rows, nil
	}
	return identity.TeamRowsVisible(rows, identity.MineTeamsOf(ctx, s.teams, v), func(r model.WebhookSource) string { return r.TeamID }), nil
}

// ListEvents 最近触发留痕。
func (s *WebhookSvc) ListEvents(ctx context.Context, source string, limit int) ([]model.WebhookEvent, error) {
	return repo.ListWebhookEvents(ctx, s.db, source, limit)
}

// PruneEvents 启动清扫：清理保留窗口外留痕。
func (s *WebhookSvc) PruneEvents(ctx context.Context) (int64, error) {
	cut := time.Now().Add(-webhookEventsRetentionDays * 24 * time.Hour)
	return repo.PruneWebhookEvents(ctx, s.db, cut)
}

// newWebhookSecret 32 hex 随机接入密钥。
func newWebhookSecret() string {
	return ekituidgen.RandomHex(16)
}
