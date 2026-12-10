// audit_svc 管理操作审计面（批次二百六十六，企业级 P0；spec 2026-10-10 企业级 P0 设计
// §①，设计档已归档 git 历史）。
//
// 与既有两套留痕的分工：bq_access_log=HTTP 行为面（中间件自动、30 天）；
// bq_event=运行过程面（PublishEvent，会被 events.retention_days 清扫）；
// 本面=管理动作面（谁在何时对什么管理资源做了什么），防篡改哈希链、
// append-only、缺省永保留、可外发 SIEM（webhook HMAC / syslog RFC5424）。
//
// 注入惯例：各被埋点 svc 持 SetAudit(*AuditSvc) setter；nil 接收者全方法
// no-op（未装配/关闭时埋点调用零开销零 nil 判断负担）。
package audit

import (
	"bytes"
	"context"
	"crypto"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"

	"github.com/oagentkit/guardx/logredact"
	"github.com/oekit/pkg/webhook"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/metrics"

	"git.enjoye.top/enjoydream/bianque/internal/egress"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/redact"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/common"
	"github.com/oekit/pkg/pii"
)

// 动作词表（单源常量；域.资源.动作 三段式，SIEM 侧按前缀路由规则）。
const (
	AuditSettingsGovUpdate         = "settings.governance.update"
	AuditSettingsLLMUpdate         = "settings.llm.update"
	AuditSettingsModelPolicyUpdate = "settings.model_policies.update"

	AuditAuthLogin          = "auth.login"
	AuditAuthLoginFailed    = "auth.login_failed"
	AuditAuthOidcLogin      = "auth.oidc_login"
	AuditAuthRegister       = "auth.register"
	AuditAuthPasswordChange = "auth.password_change"

	AuditUserInviteCreate = "user.invite.create"
	AuditUserInviteRevoke = "user.invite.revoke"
	AuditUserRoleSet      = "user.role.set" // 批次二百六十七
	AuditUserExport       = "user.export"   // 批次二百六十八
	AuditUserErase        = "user.erase"    // 批次二百六十八
	AuditUserDisable      = "user.disable"  // 批次四百三十八（账号停用：存量 token 即时作废）
	AuditUserEnable       = "user.enable"   // 批次四百三十八（账号恢复启用）

	AuditCredentialCreate = "credential.create"
	AuditCredentialUpdate = "credential.update"
	AuditCredentialDelete = "credential.delete"
	AuditCredentialEnable = "credential.enable"
	AuditCredentialScope  = "credential.scope"
	AuditCredentialUse    = "credential.use"

	AuditApprovalSettle = "approval.settle" // 决策/超时/取消统一出口（settle 单点），终态在 detail.status

	AuditPluginInstall   = "plugin.install"
	AuditPluginUpgrade   = "plugin.upgrade"
	AuditPluginUninstall = "plugin.uninstall"
	AuditPluginEnable    = "plugin.enable"
	AuditPluginDisable   = "plugin.disable"
	AuditPluginRollback  = "plugin.rollback"   // 批次四百三十八（回滚到历史版本）
	AuditPluginReconcile = "plugin.reconcile"  // 批597 boot 对账摘要（filled/refreshed 非空才发，无漂移零噪声）
	AuditPluginConfigSet = "plugin.config_set" // 批598E：包级用户配置写入（detail 只记键名集——sensitive 值不进审计）

	// 用户资产作用域（批次六百二十六）：按用户启停插件（包/专家/MCP/技能）。
	// 两层写面分动作：管理员天花板（对他人）与本人收窄（自助）——审计查询时
	// "谁改了我的可用面"与"我自己关了什么"是两类问题，不该合并。
	AuditAssetScopeAdminSet = "asset_scope.admin_set" // detail 只记禁用键名集
	AuditAssetScopeSelfSet  = "asset_scope.self_set"

	AuditTeamCreate     = "team.create"
	AuditTeamUpdate     = "team.update"
	AuditTeamDelete     = "team.delete"
	AuditTeamMemberAdd  = "team.member.add"
	AuditTeamMemberDel  = "team.member.remove"
	AuditTeamMemberRole = "team.member.role"
)

// AuditForwardCursorKey 外发游标的 bq_setting 键（多副本共享、重启续传）。
const AuditForwardCursorKey = "audit.forward.cursor"

// 第二层键名面（脱敏纵深）下沉到 internal/redact（批次三百七十六）：
// 事件面（bq_event 永久留存 + SSE 回放）与审计链（bq_audit 永久留存 + 外发 SIEM）
// 是仓内两个永久留存出口，威胁模型同款 ⇒ 规则单源。
// 本处用**子串**口径（`redact.LooseKey`）：命中面与迁移前的正则
// `(?i)(password|passwd|secret|token|api_?key|access_?key|private_?key|credential)`
// **逐字一致** ⇒ 迁移零行为变化；事件面用精确口径（避免打掉计量字段）。

// AuditEntry 一条审计记录的业务面（ID/链哈希由 repo 追加时补齐）。
type AuditEntry struct {
	Actor        string // 操作者身份（用户名/机器身份；空=系统自发）
	Role         string // 操作者角色（可空——服务层不总持有请求角色）
	Action       string // 动作词表常量
	ResourceType string // setting|credential|approval|plugin|team|user|…
	ResourceID   string
	IP           string // 可空（服务层拿不到请求 IP 的点位留空，行为面由 access_log 补齐）
	Detail       map[string]any
}

// AuditForwardConfig SIEM 外发配置（run.go 从 conf.Audit.Forward 映射——conf 侧是
// 匿名结构体，service 不反向依赖其形状）。
type AuditForwardConfig struct {
	BatchSize     int
	WebhookURL    string
	WebhookSecret string
	SyslogAddr    string
	SyslogNetwork string // udp|tcp
}

// AuditSvc 管理操作审计服务（哈希链落库 + 查询 + 链校验 + SIEM 外发）。
type AuditSvc struct {
	db            *gorm.DB
	retentionDays int // 0=永保留（缺省）；>0 时链头会被清扫截断（校验自动降级锚定语义）
	fwd           AuditForwardConfig
	http          *http.Client
	// httpFixture 测试夹具专用客户端：放行回环（httptest 跑在 127.0.0.1，
	// 而拨号守卫按「回环=危险」判）。**守卫仍在**——只是放行面放宽。
	httpFixture *http.Client
	host        string
	warn        func(format string, args ...any)
	// SkipOutboundGuard 测试缝（httptest 环回地址过不了拨号守卫；notifier 同款）。
	SkipOutboundGuard bool
}

// NewAuditSvc 构造（fwd 零值=不外发，仅本地链；retentionDays 0=永保留）。
func NewAuditSvc(db *gorm.DB, retentionDays int, fwd AuditForwardConfig) *AuditSvc {
	host, _ := os.Hostname()
	if host == "" {
		host = "bianque"
	}
	if fwd.BatchSize <= 0 {
		fwd.BatchSize = 200
	}
	if fwd.SyslogNetwork == "" {
		fwd.SyslogNetwork = "udp"
	}
	return &AuditSvc{
		db:            db,
		retentionDays: retentionDays,
		fwd:           fwd,
		http:          egress.Callback.MustClient(&http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}),
		httpFixture:   egress.TestFixture().MustClient(&http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}),
		host:          host,
		warn:          func(format string, args ...any) {},
	}
}

// GenesisAnchored 链校验是否含创世锚（未开保留清扫=链头完整，首行必须衔接创世锚；
// 开了清扫则链头截断，校验自动从最早存活行起——verify 端点透出该语义）。
func (s *AuditSvc) GenesisAnchored() bool { return s != nil && s.retentionDays <= 0 }

// RetentionDays 保留窗口（background 清扫 job 读取；<=0=永保留不清扫）。
func (s *AuditSvc) RetentionDays() int {
	if s == nil {
		return 0
	}
	return s.retentionDays
}

// SetWarn 注入告警日志（run.go 装配 logx；缺省吞——审计自身故障不得 panic 主链）。
func (s *AuditSvc) SetWarn(fn func(format string, args ...any)) *AuditSvc {
	if fn != nil {
		s.warn = fn
	}
	return s
}

// Record 追加一条审计（同步落库，detached 5s ctx——审计不得随调用方请求取消而丢，
// PublishEvent 同款语义）。落库失败打 WARN 不阻塞调用方：审计面故障降级为缺口可
// 观测（WARN+链上 ID 跳号），不拖垮管理操作主流程。nil 接收者/无 db no-op。
func (s *AuditSvc) Record(e AuditEntry) {
	if s == nil || s.db == nil || e.Action == "" {
		return
	}
	detail := e.Detail
	if detail == nil {
		detail = map[string]any{}
	}
	// 形状归一放在三层脱敏**之前**（kernel v0.42 pii#295）：命名 map/slice 类型与
	// 结构体在 logredact/键名面/pii 三处都是「看不懂的形状」——不归一就会被 pii
	// 整段红块，或让前两层静默跳过（嵌套 map[string]string 即历史盲区）。
	if normalized, ok := redact.NormalizePayload(detail).(map[string]any); ok {
		detail = normalized
	}
	redacted, _ := logredact.RedactValue(detail).(map[string]any)
	if redacted == nil {
		redacted = map[string]any{}
	}
	// 第二层：键名脱敏（logredact 值模式打不到的 map 裸值形态）。
	redacted, _ = redact.RedactKeys(redacted, "***", redact.LooseKey).(map[string]any)
	// 第三层：PII 价值面（批次二百七十八）——手机号/身份证与键名无关，价值模式
	// 直接命中；审计链永久留存+SIEM 外发，个人信息必须比过程日志更严。
	// 面=出口面（留痕+外发，给人看）；blocked 信号的处置理由见 pii_redact.go。
	redacted, _ = common.PiiRedactValue(pii.SurfaceOutput, redacted).(map[string]any)
	raw, err := json.Marshal(redacted)
	if err != nil {
		raw = []byte("{}")
	}
	row := &model.AuditLog{
		Ts:           repo.NormalizeAuditTs(time.Now()),
		Actor:        e.Actor,
		Role:         e.Role,
		Action:       e.Action,
		ResourceType: e.ResourceType,
		ResourceID:   e.ResourceID,
		IP:           e.IP,
		Detail:       raw,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := repo.AppendAuditLog(ctx, s.db, row); err != nil {
		// 落库失败 ⇒ 这条管理动作**没有留痕**（链缺行，但链本身自洽 ⇒ verify 仍报 ok
		// ⇒ 缺口在面板上看不出来）⇒ 除 WARN 日志外必须打点（ObserveAuditPersistFailed），
		// 否则「管理动作有没有入链」不可观测（与「配置项静默丢弃」同族：两种状态长得一样）。
		metrics.ObserveAuditPersistFailed(e.Action)
		s.warn("审计落库失败: action=%s actor=%s err=%v", e.Action, e.Actor, err)
	}
}

// List 分页查询（admin 面消费）。
func (s *AuditSvc) List(ctx context.Context, f repo.AuditLogFilter) ([]model.AuditLog, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	return repo.ListAuditLogs(ctx, s.db, f)
}

// Verify 链校验。anchorGenesis=链头完整部署（未开保留清扫）时首行必须衔接创世锚；
// 开了清扫的部署链头已截断，自动降级为「最早存活行起」（头行截断的防篡改对账靠
// 外发 SIEM 侧游标连续性，本地链无法自证）。
func (s *AuditSvc) Verify(ctx context.Context, fromID uint64, anchorGenesis bool) (repo.AuditVerifyResult, error) {
	if s == nil || s.db == nil {
		return repo.AuditVerifyResult{OK: true}, nil
	}
	return repo.VerifyAuditChain(ctx, s.db, fromID, anchorGenesis)
}

// Prune 保留期清扫（retentionDays<=0 no-op=永保留缺省语义）。
func (s *AuditSvc) Prune(ctx context.Context, retentionDays int) {
	if s == nil || s.db == nil || retentionDays <= 0 {
		return
	}
	cut := time.Now().AddDate(0, 0, -retentionDays)
	if n, err := repo.DeleteAuditLogsBefore(ctx, s.db, cut); err != nil {
		s.warn("审计保留清扫失败: %v", err)
	} else if n > 0 {
		s.warn("审计保留清扫：回收 %d 条（窗口 %d 天，链头自此截断）", n, retentionDays)
	}
}

// auditWireEvent 外发载荷行（JSON 字段名即 SIEM 对接契约，文档给 CEF 映射说明）。
type auditWireEvent struct {
	ID           uint64          `json:"id"`
	Ts           string          `json:"ts"`
	Actor        string          `json:"actor,omitempty"`
	Role         string          `json:"role,omitempty"`
	Action       string          `json:"action"`
	ResourceType string          `json:"resource_type,omitempty"`
	ResourceID   string          `json:"resource_id,omitempty"`
	IP           string          `json:"ip,omitempty"`
	Detail       json.RawMessage `json:"detail,omitempty"`
	PrevHash     string          `json:"prev_hash"`
	Hash         string          `json:"hash"`
}

func auditWireOf(row *model.AuditLog) auditWireEvent {
	return auditWireEvent{
		ID: row.ID, Ts: row.Ts.UTC().Format(time.RFC3339Nano),
		Actor: row.Actor, Role: row.Role, Action: row.Action,
		ResourceType: row.ResourceType, ResourceID: row.ResourceID, IP: row.IP,
		Detail: row.Detail, PrevHash: row.PrevHash, Hash: row.Hash,
	}
}

// ForwardOnce 外发一轮：游标（bq_setting）→ 取批 → 全 sink 发送 → 推进游标。
// at-least-once：任一 sink 失败游标不动，下轮重发（SIEM 侧按 id 去重——载荷带
// 链哈希，重复可自证同一事件）。返回本轮推进到的游标（未动=原值）。
func (s *AuditSvc) ForwardOnce(ctx context.Context) (uint64, error) {
	if s == nil || s.db == nil {
		return 0, nil
	}
	if s.fwd.WebhookURL == "" && s.fwd.SyslogAddr == "" {
		return 0, nil
	}
	cursor, err := s.loadCursor(ctx)
	if err != nil {
		return cursor, err
	}
	rows, err := repo.ListAuditLogsAfter(ctx, s.db, cursor, s.fwd.BatchSize)
	if err != nil {
		return cursor, err
	}
	if len(rows) == 0 {
		return cursor, nil
	}
	events := make([]auditWireEvent, 0, len(rows))
	for i := range rows {
		events = append(events, auditWireOf(&rows[i]))
	}
	if s.fwd.WebhookURL != "" {
		if err := s.sendWebhook(events); err != nil {
			metrics.ObserveAuditForwardFailed("webhook")
			return cursor, ekiterrors.Wrap(err, "audit webhook 外发失败")
		}
	}
	if s.fwd.SyslogAddr != "" {
		if err := s.sendSyslog(events); err != nil {
			metrics.ObserveAuditForwardFailed("syslog")
			return cursor, ekiterrors.Wrap(err, "audit syslog 外发失败")
		}
	}
	last := rows[len(rows)-1].ID
	if err := repo.PutSetting(ctx, s.db, AuditForwardCursorKey, strconv.FormatUint(last, 10)); err != nil {
		return cursor, ekiterrors.Wrap(err, "audit 游标推进失败")
	}
	return last, nil
}

func (s *AuditSvc) loadCursor(ctx context.Context) (uint64, error) {
	v, err := repo.GetSetting(ctx, s.db, AuditForwardCursorKey)
	if err != nil || v == "" {
		return 0, err // 无游标=从未外发，从链头开始
	}
	n, err := strconv.ParseUint(v, 10, 64)
	if err != nil {
		return 0, ekiterrors.Wrapf(err, "audit 游标损坏 %q", v)
	}
	return n, nil
}

// sendWebhook 批量 POST（{"events":[…]}）；配置 secret 时带 HMAC-SHA256 签名头
// X-Bianque-Signature: sha256=<hex(body)>——SIEM 侧验签防伪造注入。
func (s *AuditSvc) sendWebhook(events []auditWireEvent) error {
	body, err := json.Marshal(map[string]any{"events": events})
	if err != nil {
		return err
	}
	if !s.SkipOutboundGuard {
		if err := egress.Callback.Check(s.fwd.WebhookURL); err != nil {
			return ekiterrors.Wrap(err, "出站守卫拒绝")
		}
	}
	req, err := http.NewRequest(http.MethodPost, s.fwd.WebhookURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if s.fwd.WebhookSecret != "" {
		// 签名口径单源 = oekit webhook.SignHMAC（hex + "sha256=" 前缀，逐字节同旧格式）。
		req.Header.Set("X-Bianque-Signature",
			webhook.SignHMAC([]byte(s.fwd.WebhookSecret), crypto.SHA256, body, webhook.WithSignaturePrefix("sha256=")))
	}
	// 夹具缝：SkipOutboundGuard 时用放行回环的夹具客户端（守卫仍在）。
	client := s.http
	if s.SkipOutboundGuard {
		client = s.httpFixture
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return ekiterrors.Newf("非 2xx: status=%d", resp.StatusCode)
	}
	return nil
}

// sendSyslog RFC5424 逐条发送（facility 10=security/authorization, severity 6=info
// → PRI 86；MSG=与 webhook 同构 JSON）。每轮一条连接（批量 200 条量级，连接成本
// 可忽略；tcp 断链下轮重试语义天然成立）。
func (s *AuditSvc) sendSyslog(events []auditWireEvent) error {
	conn, err := net.DialTimeout(s.fwd.SyslogNetwork, s.fwd.SyslogAddr, 5*time.Second)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	for i := range events {
		msg, err := json.Marshal(events[i])
		if err != nil {
			return err
		}
		line := webhook.FormatRFC5424(webhook.RFC5424Message{
			Facility: webhook.FacilityAuthPriv, Severity: webhook.SeverityInformational,
			Timestamp: time.Now(), Hostname: s.host, AppName: "bianque",
			ProcID: "audit", MsgID: strconv.FormatUint(events[i].ID, 10), Message: string(msg),
		}) + "\n"
		if _, err := conn.Write([]byte(line)); err != nil {
			return err
		}
	}
	return nil
}
