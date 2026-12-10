// 通用 webhook 事件源服务（批次八十四，spec docs/COMPETENCE_UPLIFT_SPEC §3，对标
// CubePlex triggers 管道）：外部事件按源接入，管道五段——鉴权（Bearer token 或
// HMAC-SHA256 签名，按源二选一强制）→ 限频（每源滑动窗口）→ 过滤（确定性字段匹配）
// → 模板（{{path}} 占位渲染会话输入）→ 建会话（机器身份 creator=webhook:<name>，
// 治理链零旁路：审批/执行策略与告警同语义）。每步留痕 bq_webhook_event（管理面
// 「最近触发」+拒绝原因溯源）。告警 webhook（alert_svc：幂等+风暴合并+链路由领域
// 语义）保持独立并存——本平面是泛化新面不是替代（A2 段守门）。
//
// ⭐ 五段管道（鉴权/限频/载荷形态/过滤/模板/留痕/快照）= github.com/yi-nology/gopkg/
// eventsrc（gopkg#14 下沉自本文件，批次五百七十六收编）。本包只留**产品面**：
//   - 源 CRUD（Viewer/团队守卫 + 产品字段 entry/expert/host/cluster/sink/team）；
//   - Sink（第五段去向）：sink=memory → 事实卡候选；否则建会话（机器身份）并随源落团；
//   - 留痕快照 = 本地三层脱敏（值模式 + 键名面 LooseKey + PII；见 payloadSnap 注释）——
//     上游 WithSnapshot 注入点，**不换**成上游默认快照（它没有键名面与 PII 层）；
//   - 错误信封：上游 RejectError → 本仓 ekierrors（状态码/文案与历史一致）。
//
// 兼容口径：签名头**新旧双认**——canonical 已是 `X-Webhook-Signature`（上游词表），
// 旧 `X-Bianque-Signature` 继续接受（handler 先读新头再回落旧头）。
package webhook

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/oagentkit/guardx/logredact"
	"github.com/oagentkit/textx/textutil"
	"github.com/oekit/pkg/encoding"
	ekiterrors "github.com/oekit/pkg/errors"
	"github.com/oekit/pkg/pii"
	"github.com/yi-nology/gopkg/eventsrc"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/redact"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/common"
	"git.enjoye.top/enjoydream/bianque/internal/service/content"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
	"git.enjoye.top/enjoydream/bianque/internal/service/requirement"
	"git.enjoye.top/enjoydream/bianque/internal/service/session"
)

// 源名 slug（上游同口径：小写字母数字连字符，3-64 位，字母或数字开头）。
var webhookNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{2,63}$`)

const (
	// WebhookBodyMaxBytes 请求体上限（防大载荷打爆内存；截断即拒，不静默剪）。
	WebhookBodyMaxBytes = eventsrc.MaxBodyBytes
	// webhookPayloadCap 留痕载荷快照上限。
	webhookPayloadCap = eventsrc.PayloadCap
	// webhookInputCap 渲染后会话输入上限（模板膨胀在上游 RenderTemplate 内收口）。
	webhookInputCap = eventsrc.InputCap
	// webhookEventsRetentionDays 留痕保留窗口（启动清扫；产品留存策略，上游默认同值）。
	webhookEventsRetentionDays = 7
)

// WebhookFilter 过滤条目（= eventsrc.Filter）：payload 按 path 取值做确定性匹配，
// 全部条目命中才放行（AND）。op ∈ eq|ne|contains|exists|regex。
type WebhookFilter = eventsrc.Filter

// WebhookFilterBuilders op→判定策略表（= eventsrc.FilterBuilders，实现单源）。
var WebhookFilterBuilders = eventsrc.FilterBuilders

// WebhookFilterOps 合法算子词表（= eventsrc.FilterOps，由策略表键派生）。
var WebhookFilterOps = eventsrc.FilterOps

// FilterHit 单条目判定（实现单源 eventsrc.FilterHit）。
func FilterHit(f WebhookFilter, v any, has bool) bool { return eventsrc.FilterHit(f, v, has) }

// 拒绝原因（bq_webhook_event.reason；与上游词表同值，no_anchor 为本地扩展）。
const (
	whRejUnknownSource = eventsrc.ReasonUnknownSource
	whRejDisabled      = eventsrc.ReasonDisabled
	whRejBadToken      = eventsrc.ReasonBadToken
	whRejBadSignature  = eventsrc.ReasonBadSignature
	whRejRateLimited   = eventsrc.ReasonRateLimited
	whRejBadPayload    = eventsrc.ReasonBadPayload
	whRejFiltered      = eventsrc.ReasonFiltered
	whRejError         = eventsrc.ReasonError
	whRejNoAnchor      = "no_anchor" // sink=memory 但源未配 host/cluster 锚点（批次九十一）
)

// webhookSinkMemory 事件去向取值：事件→事实卡候选（needs_review），不建会话。
const webhookSinkMemory = "memory"

type WebhookSvc struct {
	db       *gorm.DB
	sessions *session.SessionSvc
	memory   *content.MemorySvc // sink=memory 沉淀面（SetMemory 注入；nil 时该类源报 error 留痕）
	teams    *identity.TeamSvc  // 团队域（批次一百一十二入口平面团队化收官；可 nil=退化 global 语义)
	// requirements 需求自动建档钩子（M1b 来源三通道；nil=关闭，行为与接线前逐字一致）。
	requirements requirement.Ensurer
	// svc 五段管道（限频/鉴权/过滤/模板/留痕）。
	svc *eventsrc.Service
}

func NewWebhookSvc(db *gorm.DB, sessions *session.SessionSvc) *WebhookSvc {
	return newWebhookSvc(db, sessions)
}

// newWebhookSvc 带管道选项的构造（测试注入假时钟：限频窗口按注入时钟判定）。
func newWebhookSvc(db *gorm.DB, sessions *session.SessionSvc, opts ...eventsrc.Option) *WebhookSvc {
	s := &WebhookSvc{db: db, sessions: sessions}
	all := append([]eventsrc.Option{eventsrc.WithSnapshot(payloadSnap)}, opts...)
	s.svc = eventsrc.New(webhookSourceStore{db: db}, webhookEventStore{db: db}, s.deliver, all...)
	return s
}

// Close 兼容占位：上游限频窗口按源惰性建、无常驻后台协程（进程退出即回收）。
func (s *WebhookSvc) Close() {}

// SetRequirements 注入需求自动建档钩子（M1b 来源三通道；nil=关闭）。
func (s *WebhookSvc) SetRequirements(r requirement.Ensurer) { s.requirements = r }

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

// Ingest 接入主流程（五段管道在上游 `eventsrc.Service.Ingest`，本函数只做三件产品事）：
// ① sink=memory 的锚点前置校验（旧口径 400 + no_anchor 留痕——上游把 sink 失败一律
// 记 error/500，会把「少配一个锚点」的配置问题说成「投递失败」）；② 签名头新旧双认；
// ③ 结果/错误回到本仓形态（Reason 文案与 ekierrors 信封）。
func (s *WebhookSvc) Ingest(ctx context.Context, name, bearer, whToken, signature string, body []byte) (*IngestResult, error) {
	if src, err := repo.GetWebhookSource(ctx, s.db, name); err == nil && src != nil && src.Enabled &&
		src.Sink == webhookSinkMemory &&
		strings.TrimSpace(src.Host) == "" && strings.TrimSpace(src.Cluster) == "" {
		s.recordDirect(ctx, name, whRejNoAnchor, "", payloadSnap(body))
		return nil, ekiterrors.NewBadRequestError("sink=memory 事件源需配置 host 或 cluster 锚点")
	}
	h := http.Header{}
	if bearer != "" {
		h.Set(eventsrc.HeaderAuthorization, bearer)
	}
	if whToken != "" {
		h.Set(eventsrc.HeaderToken, whToken)
	}
	if signature != "" {
		h.Set(eventsrc.HeaderSignature, signature)
	}
	res, err := s.svc.Ingest(ctx, eventsrc.Request{Name: name, Header: h, Body: body})
	if err != nil {
		return nil, translateIngestErr(err)
	}
	out := &IngestResult{Accepted: res.Accepted, SessionID: res.DeliveryID}
	switch {
	case res.Accepted:
	case res.Reason == eventsrc.ReasonFiltered:
		out.Reason = "filtered（" + res.FilterOp + " 未命中）"
	default:
		out.Reason = res.Reason
	}
	return out, nil
}

// deliver 第五段去向（产品语义）：sink=memory → 事实卡候选；否则建会话 + 随源落团。
// 返回会话号作为留痕的 delivery_id。
func (s *WebhookSvc) deliver(ctx context.Context, name, input string) (string, error) {
	src, err := repo.GetWebhookSource(ctx, s.db, name)
	if err != nil {
		return "", sinkError{err}
	}
	if src == nil { // 上游刚读过同一行：竞态删除（按投递失败上抛，留痕 error）
		return "", sinkError{ekiterrors.NewNotFoundError("事件源不存在")}
	}
	if src.Sink == webhookSinkMemory {
		// 锚点二态 cluster 优先/host 回落（memorySubjectOf 同语义）；前置校验已挡缺失。
		kind, subject := model.MemorySubjectCluster, strings.TrimSpace(src.Cluster)
		if subject == "" {
			kind, subject = model.MemorySubjectHost, strings.TrimSpace(src.Host)
		}
		if s.memory == nil {
			return "", sinkError{ekiterrors.NewBizErrorWithStatus(500, 500, "记忆面未装配（sink=memory 不可用）")}
		}
		if _, _, err := s.memory.CreateFromEvent(ctx, kind, subject, input, src.TeamID); err != nil {
			return "", sinkError{err}
		}
		return "", nil
	}
	sess, err := s.sessions.Create(ctx, src.Entry, input, src.Host, src.Cluster, src.ExpertSlug, "", "",
		model.CreatorWebhook+src.Name, identity.Viewer{})
	if err != nil {
		return "", sinkError{err}
	}
	// 产出会话随源落团（批次一百一十二入口平面收官）：best-effort，留痕不炸主流程。
	if src.TeamID != "" {
		if terr := repo.SetSessionTeamID(ctx, s.db, sess.SessionID, src.TeamID); terr != nil {
			fmt.Printf("[webhook] 源 %s 产出会话 %s 落团队 %s 失败: %v\n", name, sess.SessionID, src.TeamID, terr)
		}
	}
	// 需求自动建档（M1b 来源三通道）：source_ref=事件身份（源名+渲染后文本指纹，
	// 同文重投=同事件去重命中）；best-effort，失败留痕不炸投递主流程。
	s.ensureRequirementBestEffort(ctx, src, name, input, sess.SessionID)
	return sess.SessionID, nil
}

// ensureRequirementBestEffort requirement auto-registration (M1b). source_ref =
// wh:<source>:<sha256(input) prefix 16> -- same rendered text re-delivered hits
// the same row (idempotent); distinct events differ. Creator carries the
// webhook machine identity so owner joins and tenant scope align.
func (s *WebhookSvc) ensureRequirementBestEffort(ctx context.Context, src *model.WebhookSource, name, input, sessionID string) {
	if s.requirements == nil {
		return
	}
	ref := fmt.Sprintf("wh:%s:%s", name, encoding.Sha256Hex([]byte(input))[:16])
	title := strings.TrimSpace(input)
	if idx := strings.IndexAny(title, "\r\n"); idx > 0 {
		title = title[:idx]
	}
	_, _, err := s.requirements.EnsureFromSource(ctx, requirement.EnsureInput{
		SourceType: model.ReqSourceWebhook,
		SourceRef:  ref,
		Title:      title,
		TeamID:     src.TeamID,
		SessionID:  sessionID,
		Creator:    model.CreatorWebhook + src.Name,
	})
	if err != nil {
		fmt.Printf("[webhook] 源 %s 需求自动建档失败（session=%s）: %v\n", name, sessionID, err)
	}
}

// sinkError Sink 错误包装：上游会把 sink 失败统一裹成 ErrSink（500「事件投递失败」），
// 这层包装让我们在 translateIngestErr 里取回**原始业务错误**（保 ekierrors 的码与文案）。
type sinkError struct{ err error }

func (e sinkError) Error() string { return e.err.Error() }
func (e sinkError) Unwrap() error { return e.err }

// translateIngestErr 上游 RejectError → 本仓 ekierrors（状态码与文案口径与历史一致）。
func translateIngestErr(err error) error {
	var se sinkError
	if ekiterrors.As(err, &se) {
		return se.err
	}
	var re *eventsrc.RejectError
	if !ekiterrors.As(err, &re) {
		return err
	}
	msg := re.Message
	switch re.Reason {
	case eventsrc.ReasonUnknownSource:
		return ekiterrors.NewNotFoundError(msg)
	case eventsrc.ReasonDisabled:
		return ekiterrors.NewForbiddenError(msg)
	case eventsrc.ReasonBadToken:
		return ekiterrors.NewUnauthorizedError(msg)
	case eventsrc.ReasonBadSignature:
		// 旧头名兼容说明进文案（canonical 已随上游改为 X-Webhook-Signature）。
		return ekiterrors.NewUnauthorizedError(msg + "（旧头 X-Bianque-Signature 仍兼容）")
	case eventsrc.ReasonRateLimited:
		return ekiterrors.NewBizErrorWithStatus(429, 429, msg)
	case eventsrc.ReasonBadPayload:
		return ekiterrors.NewBadRequestError(msg)
	}
	return err
}

// recordDirect 触发留痕（失败不阻断主流程——观测有损原则）。上游管道自己留痕；
// 本函数只服务上游管道之外的本地判定（no_anchor）。
func (s *WebhookSvc) recordDirect(ctx context.Context, source, reason, sessionID, snap string) {
	status, r := eventsrc.StatusAccepted, ""
	if reason != "" {
		status, r = eventsrc.StatusRejected, reason
	}
	_ = repo.CreateWebhookEvent(ctx, s.db, &model.WebhookEvent{
		Source: source, Status: status, Reason: r, SessionID: sessionID, Payload: snap,
	})
}

// payloadSnap 载荷快照（留痕截断 + 三层脱敏，批次三百七十八）——注入上游
// `eventsrc.WithSnapshot`（**不换**上游默认快照：它只有凭据键名/文本值模式两层，
// 没有本仓的键名子串面（redact.LooseKey）与 PII 层）。
//
// # 三层与顺序（与事件面 publish.Pub / 审计链 audit_svc.Record 同构）
//
// 值模式（logredact）→ 键名面（internal/redact）→ PII（pii）。
// **先脱敏再截断**（顺序不能反）：截断在前 ⇒ JSON 变得不完整 ⇒ 键名面无从命中。
// 凭据打码**不依赖 PII 开关**：值模式与键名面无条件生效，PII 只决定手机号/身份证
// 这类个人信息打不打码。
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
	cut, _ := textutil.TruncBytes(snap, webhookPayloadCap)
	return cut
}

// matchFilters 全条目 AND 匹配（实现单源 eventsrc）：返回未命中条目的 op 供留痕定位。
func matchFilters(raw string, payload map[string]any) (bool, string) {
	return eventsrc.MatchFilters(mustParseFilters(raw), payload)
}

// mustParseFilters Filters 列 JSON → 条目集（坏 JSON 视为「全部条目都不存在」以外的
// 不可判形态：返回空集=放行——与历史「坏 JSON 记 filtered」不同，故这里保留历史语义：
// 解析失败返回一个**永不命中**的条目，让调用方拿到不匹配结论）。
func mustParseFilters(raw string) []eventsrc.Filter {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	fs, err := eventsrc.ParseFilters(raw)
	if err != nil {
		return []eventsrc.Filter{{Path: "", Op: "exists", Value: "true"}} // 空 path 恒不命中
	}
	return fs
}

// renderTemplate 模板渲染（实现单源 eventsrc.RenderTemplate）。
func renderTemplate(tmpl, source string, payload map[string]any) string {
	return eventsrc.RenderTemplate(tmpl, source, payload)
}

// ── 存储适配（上游 SourceStore/EventStore 接口 → 本仓 repo）──

// webhookSourceStore 源读取适配。管理面 CRUD 仍走本包（Viewer/团队守卫 + 产品字段），
// 适配器只服务管道读取；写方法显式拒绝，避免有人误用上游 CRUD 丢掉产品字段。
type webhookSourceStore struct{ db *gorm.DB }

func (a webhookSourceStore) Get(ctx context.Context, name string) (*eventsrc.Source, error) {
	row, err := repo.GetWebhookSource(ctx, a.db, name)
	if err != nil || row == nil {
		return nil, err
	}
	return sourceOf(row)
}

func (a webhookSourceStore) List(ctx context.Context) ([]eventsrc.Source, error) {
	rows, err := repo.ListWebhookSources(ctx, a.db)
	if err != nil {
		return nil, err
	}
	out := make([]eventsrc.Source, 0, len(rows))
	for i := range rows {
		src, serr := sourceOf(&rows[i])
		if serr != nil {
			return nil, serr
		}
		out = append(out, *src)
	}
	return out, nil
}

// ErrSourceWriteUnsupported 适配器不提供写面（产品 CRUD 在本包，见 Create/Update）。
var ErrSourceWriteUnsupported = ekiterrors.New("webhook: 源写面走本包 CRUD（适配器不提供）")

func (a webhookSourceStore) Create(context.Context, *eventsrc.Source) error {
	return ErrSourceWriteUnsupported
}

func (a webhookSourceStore) Save(context.Context, *eventsrc.Source) error {
	return ErrSourceWriteUnsupported
}

func (a webhookSourceStore) Delete(context.Context, string) (bool, error) {
	return false, ErrSourceWriteUnsupported
}

// sourceOf 存储行 → 上游源形态（只映射管道需要的字段；产品字段不进上游）。
func sourceOf(row *model.WebhookSource) (*eventsrc.Source, error) {
	var filters []eventsrc.Filter
	if strings.TrimSpace(row.Filters) != "" {
		fs, err := eventsrc.ParseFilters(row.Filters)
		if err != nil {
			return nil, ekiterrors.Wrapf(err, "事件源 %s 的 filters 非法", row.Name)
		}
		filters = fs
	}
	mode := eventsrc.AuthBearer
	if row.SignatureRequired {
		mode = eventsrc.AuthHMAC
	}
	return &eventsrc.Source{
		Name:       row.Name,
		Enabled:    row.Enabled,
		AuthMode:   mode,
		Secret:     row.Secret,
		RatePerMin: row.RatePerMin,
		Filters:    filters,
		Template:   row.Template,
	}, nil
}

// webhookEventStore 留痕适配（DeliveryID ← → bq_webhook_event.session_id）。
type webhookEventStore struct{ db *gorm.DB }

func (a webhookEventStore) Record(ctx context.Context, ev eventsrc.Event) error {
	return repo.CreateWebhookEvent(ctx, a.db, &model.WebhookEvent{
		Source: ev.Source, Status: ev.Status, Reason: ev.Reason,
		SessionID: ev.DeliveryID, Payload: ev.Payload, CreatedAt: ev.CreatedAt,
	})
}

func (a webhookEventStore) List(ctx context.Context, source string, limit int) ([]eventsrc.Event, error) {
	rows, err := repo.ListWebhookEvents(ctx, a.db, source, limit)
	if err != nil {
		return nil, err
	}
	out := make([]eventsrc.Event, 0, len(rows))
	for _, r := range rows {
		out = append(out, eventsrc.Event{Source: r.Source, Status: r.Status, Reason: r.Reason,
			DeliveryID: r.SessionID, Payload: r.Payload, CreatedAt: r.CreatedAt})
	}
	return out, nil
}

func (a webhookEventStore) Prune(ctx context.Context, _ string, before time.Time) (int64, error) {
	return repo.PruneWebhookEvents(ctx, a.db, before)
}

// ── 管理面 CRUD（产品语义：Viewer/团队守卫 + 产品字段）──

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
	if in.RatePerMin < 0 || in.RatePerMin > eventsrc.MaxRatePerMin {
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
		// 本人可用面闸（批 680）：与团队闸分离——creator="" 的语义只是「按人类过团队闸」，
		// 不能连带跳过操作者自己的天花板/自禁用。
		if err := s.sessions.ValidateExpertScopeFor(in.ExpertSlug, v.Identity); err != nil {
			return nil, err
		}
	}
	secret, err := newWebhookSecret()
	if err != nil {
		return nil, err
	}
	row := &model.WebhookSource{
		Name: in.Name, Secret: secret, Entry: in.Entry,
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
		// 本人可用面闸（批 680）：同 Create。
		if err := s.sessions.ValidateExpertScopeFor(in.ExpertSlug, v.Identity); err != nil {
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
	secret, err := newWebhookSecret()
	if err != nil {
		return "", err
	}
	row.Secret = secret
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

// newWebhookSecret 32 hex 随机接入密钥（实现单源 eventsrc.NewSecret）。
func newWebhookSecret() (string, error) {
	return eventsrc.NewSecret()
}
