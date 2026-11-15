// AlertSvc 外部告警 webhook 接入（A2 告警驱动面，spec 2026-09-14-aiops-uplift-design §2）。
// 治理链零旁路：告警 → SessionSvc.Create / InjectInput 同一入口（policy_mode 缺省档、
// P0 红线、审计门、输入标准化全程生效）；本服务只做四件事——token 鉴权、fingerprint
// 幂等、风暴合并窗口、并发收口。落库与会话输入同一路径 logredact 脱敏（labels/annotations
// 可能携带敏感标签）。
package alert

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/oagentkit/guardx/logredact"
	"github.com/oagentkit/textx/textutil"
	ekitretry "github.com/oekit/concurrency/retry"
	ekiterrors "github.com/oekit/pkg/errors"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/repo"

	"git.enjoye.top/enjoydream/bianque/internal/egress"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/service/common"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
	"git.enjoye.top/enjoydream/bianque/internal/service/session"
	"github.com/yi-nology/goagent-kernel/eventbus"
	"github.com/yi-nology/goagent-kernel/pii"
	"github.com/yi-nology/gopkg/alertroute"
)

// alertHostRe 与 session_svc.HostRe 同字符集（超集校验失败回落 localhost——告警
// labels 里的脏 host 不应让整条告警 400 拒收）。
var alertHostRe = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// alertClaimWait 并发败者等待 winner 回填会话的时长：会话创建是纯 DB 写（毫秒级），
// 超时仍未回填即视 winner 已死（崩在占坑与回填之间），条件认领接管。
const alertClaimWait = 2 * time.Second

// AlertInput webhook 请求的服务层形态（handler 从 IDL Req 平移）。
type AlertInput struct {
	Source      string
	Fingerprint string
	Severity    string
	Title       string
	Labels      map[string]string
	Annotations map[string]string
	StartsAt    string
	CallbackURL string // 可选；会话终态回推处理结果 JSON（轻量回写 C1，有损不阻塞）
}

// AlertWebhookResult 接入结果。
type AlertWebhookResult struct {
	SessionID    string
	Deduped      bool
	Merged       bool
	Correlated   bool // 批次九十一：同拓扑键窗口内挂组进既有会话（关联降噪）
	ChangeEvents int  // 批次九十一：新建路径附带的变更关联事件数（0=无；emit 留痕用）
}

// AlertSvc 依赖：sessions 治理链入口 / bus 事件扇出；token 空=端点整体禁用。
type AlertSvc struct {
	db             *gorm.DB
	sessions       *session.SessionSvc
	bus            *eventbus.Bus
	token          string
	mergeWindow    time.Duration
	mergeMax       int
	corrWindow     time.Duration // 关联降噪窗口（批次九十一；0=关）
	changeSources  []string      // 变更关联 webhook 事件源名单（空=关）
	callbackClient *http.Client  // 轻量回写回推客户端（C1）
	// SkipOutboundGuard 跳过出站守卫——**只给回环夹具用**（与 Notifier 同款命名）；
	// 生产恒 false：回推面拒回环正是防 DNS rebinding 的那道关。
	SkipOutboundGuard bool
	// callbackSweep 回推扫描的「墙钟预算 + 轮转起点」（批次五百三十三；批次五百三十五
	// 收成 common.ScanRotation，与自动化通知补推共用同一份判据：每行自带目的地的扫描
	// 不能靠「失败整轮止步」止损，否则一个坏地址永久饿死其余行）。
	//
	// 指针形态：实现单源 oekit/concurrency/scanrotation（批次五百七十），上游零值
	// 不可用（时钟未初始化）⇒ 一律经 common.NewScanRotation 构造（构造器已初始化）。
	callbackSweep *common.ScanRotation
	log           AlertLogger
}

// NewAlertSvc 构造；token 空=端点 403（不裸奔）。回推客户端禁跟随重定向——重定向可把
// 已过守卫的 URL 引到任意内网目标（SSRF 绕行）。
func NewAlertSvc(db *gorm.DB, sessions *session.SessionSvc, bus *eventbus.Bus, token string, mergeWindow time.Duration, mergeMax int) *AlertSvc {
	return &AlertSvc{db: db, sessions: sessions, bus: bus, token: token,
		mergeWindow: mergeWindow, mergeMax: mergeMax,
		callbackSweep:  common.NewScanRotation(0), // 预算由每轮 Begin 的 callbackSweepBudget 给（0=用 def）
		callbackClient: egress.Callback.MustClient(&http.Client{Timeout: 5 * time.Second, CheckRedirect: common.NoRedirect})}
}

// SetLog 注入日志（回推失败留痕）。
func (s *AlertSvc) SetLog(l AlertLogger) { s.log = l }

// AlertLogger 回写面最小日志接口（logx.Logger 子集）。
type AlertLogger interface {
	Errorf(format string, args ...any)
}

// Enabled 端点是否启用（未配置 webhook_token=false，handler 直接 403）。
func (s *AlertSvc) Enabled() bool {
	return s != nil && s.db != nil && s.sessions != nil && s.token != ""
}

// Authorize 常量时间比对 Bearer token（时序侧信道防护）。
func (s *AlertSvc) Authorize(bearer string) bool {
	if !s.Enabled() {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(bearer), []byte(s.token)) == 1
}

// Webhook 告警接入主流程：快路径幂等 → 占坑落库 → 风暴合并 → 建会话（治理链零旁路）。
// 并发正确性靠「先占坑再干活」：同 fingerprint 的唯一索引在落库瞬间裁定唯一 winner，
// 其余请求按幂等收口——会话创建绝不并发双份（Alertmanager 超时/5xx 重投正是并发形态）。
func (s *AlertSvc) Webhook(ctx context.Context, in AlertInput) (*AlertWebhookResult, error) {
	if !s.Enabled() {
		return nil, ekiterrors.NewForbiddenError("告警 webhook 未启用（需配置 alert.webhook_token）")
	}
	// 幂等锚点归一（实现单源 gopkg/alertroute，gopkg#9；批次五百七十一收编）：
	// fingerprint 去空白后必填、starts_at 去空白后空值补 now（非空原样——它是精确
	// 比对的幂等锚点，重格式化会让发送侧重投的值对不上库内行）。
	fp, ferr := alertroute.NormalizeFingerprint(in.Fingerprint)
	if ferr != nil {
		return nil, ekiterrors.NewBadRequestError("fingerprint 必填（幂等锚点）")
	}
	in.Fingerprint = fp
	if in.Source == "" {
		in.Source = "unknown"
	}
	if in.Severity == "" {
		in.Severity = "warning"
	}
	in.StartsAt = alertroute.NormalizeStartsAt(in.StartsAt, time.Now())
	// 回推地址出站守卫（SSRF）：scheme 白名单 + 拒回环/链路本地（云元数据）；私网放行
	//（内网 IM/内部回推是合法场景）。无守卫时持有 webhook_token 的告警源可让平台向
	// 任意内网/元数据地址 POST 终态摘要。
	if in.CallbackURL != "" {
		if err := egress.Callback.Check(strings.TrimSpace(in.CallbackURL)); err != nil {
			return nil, ekiterrors.NewBadRequestError("callback_url 被出站守卫拒绝: " + err.Error())
		}
	}

	// ① 快路径幂等：同 fingerprint+starts_at 已接待 → 复用既有会话（告警重发不重开）。
	var prev model.Alert
	err := s.db.WithContext(ctx).Where("fingerprint=? AND starts_at=?", in.Fingerprint, in.StartsAt).
		Order("id desc").First(&prev).Error
	if err == nil && prev.SessionID != "" {
		return &AlertWebhookResult{SessionID: prev.SessionID, Deduped: true}, nil
	}
	if err != nil && err != gorm.ErrRecordNotFound {
		return nil, err
	}

	// ② 占坑：received 行先落库（唯一索引 uq_alert_fp 裁定并发唯一 winner），再干活。
	row, owned, err := s.claim(ctx, in)
	if err != nil {
		return nil, err
	}
	if !owned { // 并发败者：winner 已接待，幂等复用
		return &AlertWebhookResult{SessionID: row.SessionID, Deduped: true}, nil
	}

	// ③ 关联降噪 + 风暴合并（均限非 critical——critical 每条独立诊断语义）：同拓扑键
	// 窗口内有挂组/已接待告警 → 挂组注入既有会话（批次九十一）；否则风暴合并兜底；
	// 都不命中放行新建。labels["chain"] 显式直指高于降噪（显式路由语义不被吸收）；
	// conf 规则表/缺省映射属隐式路由，降噪优先。变更关联附块仅新建路径携带（组首会话
	// 已带，注入不重复）。
	explicitChain := strings.TrimSpace(in.Labels["chain"]) != ""
	changeCtx, changeN := s.recentChangeBlock(ctx)
	if in.Severity != "critical" && !explicitChain {
		if res, err := s.tryCorrelate(ctx, in, row); err != nil || res != nil {
			return res, err
		}
		if merged, err := s.tryMerge(ctx, in, row); err != nil || merged != nil {
			return merged, err
		}
	}

	// ④ 建会话（severity 映射 entry，spec §2：critical→incident 故障诊断链；
	// warning/info→query ask-ops 分诊）。
	entry := "query"
	if in.Severity == "critical" {
		entry = "incident"
	}
	// 链直指路由（spec 2026-09-18-chain-v2-workflow §8）：labels["chain"] 命中启用中的
	// 自定义链 → entry=chain + 绑定链 slug（Create 校验链在视图，未启用/不存在走回落）。
	// 未命中/绑定校验失败 → 现状 severity 映射分毫不动，绝不因路由失败吞告警。
	// 链路由（spec 2026-09-18-chain-v2-workflow §8/§13.2）：labels["chain"] 直指（显式
	// 最高）→ conf 规则表首条命中 → severity 缺省映射。规则指向的链不存在/停用/建失败
	// → 逐层回落，绝不因路由失败吞告警。
	chainSlug := strings.TrimSpace(in.Labels["chain"])
	routeTeam := ""
	if chainSlug == "" {
		chainSlug, routeTeam = s.matchRoute(ctx, in) // 直指=显式最高（无团队语义，产出全局）
	}
	if chainSlug != "" {
		res, berr := s.tryChainSession(ctx, in, row, chainSlug, changeCtx, changeN, routeTeam)
		if res != nil {
			return res, berr
		}
	}
	slug := "platform/monitoring"
	// enrich 语义（A5 决策点 3）：告警会话绑定 platform/monitoring（粘性直派），先给
	// 当前指标/告警数值佐证；用户追问（「帮我看看为什么」）经多轮注入自然转诊断链。
	// 专家未注册（包未加载）时 Create 校验会拒绝——此时回退自动路由，不吞告警。
	sess, err := s.sessions.Create(ctx, entry, composeAlertInput(in)+changeCtx, alertHost(in.Labels), "", slug, "", "", model.CreatorAlerts+"webhook", identity.Viewer{})
	if err != nil {
		sess, err = s.sessions.Create(ctx, entry, composeAlertInput(in)+changeCtx, alertHost(in.Labels), "", "", "", "", model.CreatorAlerts+"webhook", identity.Viewer{})
		if err != nil {
			return nil, err
		}
	}
	s.stampTeam(ctx, sess.SessionID, routeTeam) // 命中路由的团队归属（纯挂团路由 Chain 空也走此路径）
	res := &AlertWebhookResult{SessionID: sess.SessionID, ChangeEvents: changeN}
	if err := s.settleAlert(ctx, row.ID, sess.SessionID, sess.CaseID, model.AlertSessionCreated, in, res); err != nil {
		return res, err
	}
	return res, nil
}

// SetCorrelation 注入关联降噪参数（conf alert.correlate_window / change_sources；批次
// 九十一）。window<=0=关联关；sources 空=变更关关联。
func (s *AlertSvc) SetCorrelation(window time.Duration, sources []string) {
	s.corrWindow = window
	s.changeSources = sources
}

// matchRoute 路由表首条命中（批次一百一十二 DB 化：bq_alert_route id 升序=匹配次序，
// enabled 才参与）。返回 (链 slug, 团队 slug)：Chain 空=纯挂团路由（不绑链仅落团），
// TeamID 空=全局。severity/source 空=任意档/任意源；labels 全部键值命中才算。查库
// 失败=无路由可用（绝不因路由面故障吞告警）。conf 静态表已退役（seed 进 DB）。
func (s *AlertSvc) matchRoute(ctx context.Context, in AlertInput) (string, string) {
	routes, err := repo.EnabledAlertRoutes(ctx, s.db)
	if err != nil {
		return "", ""
	}
	for _, r := range routes {
		if r.Severity != "" && r.Severity != in.Severity {
			continue
		}
		if r.Source != "" && r.Source != in.Source {
			continue
		}
		if !routeLabelsMatch(r.Labels, in.Labels) {
			continue
		}
		return r.Chain, r.TeamID
	}
	return "", ""
}

// stampTeam 告警产出会话落团（批次一百一十二入口挂团收官）：best-effort——会话已建
// 成功，stamp 失败留痕不吞告警主路径。
func (s *AlertSvc) stampTeam(ctx context.Context, sessionID, teamID string) {
	if teamID == "" {
		return
	}
	if err := repo.SetSessionTeamID(ctx, s.db, sessionID, teamID); err != nil {
		s.warnf("告警产出会话 %s 落团队 %s 失败: %v", sessionID, teamID, err)
	}
}

// tryChainSession 尝试建链会话（entry=chain，治理链零旁路）：链不在视图（未启用/不存在）
// 或创建失败 → 返回 (nil, nil) 落回默认映射；成功走 backfill+emit 同主路径。changeCtx
// 变更关联附块随输入下发、changeN 计数进留痕（批次九十一）。
func (s *AlertSvc) tryChainSession(ctx context.Context, in AlertInput, row *model.Alert, chainSlug, changeCtx string, changeN int, routeTeam string) (*AlertWebhookResult, error) {
	if err := s.sessions.ValidateExpertSlug(chainSlug); err != nil {
		return nil, nil
	}
	sess, err := s.sessions.Create(ctx, "chain", composeAlertInput(in)+changeCtx, alertHost(in.Labels), "", chainSlug, "", "", model.CreatorAlerts+"webhook", identity.Viewer{})
	if err != nil {
		return nil, nil
	}
	s.stampTeam(ctx, sess.SessionID, routeTeam)
	res := &AlertWebhookResult{SessionID: sess.SessionID, ChangeEvents: changeN}
	if err := s.settleAlert(ctx, row.ID, sess.SessionID, sess.CaseID, model.AlertSessionCreated, in, res); err != nil {
		return res, err
	}
	return res, nil
}

// tryCorrelate 告警关联降噪（批次九十一，G1b；Keep/incidentfox 关联层先例）：同拓扑键
// （host，回落 labels.cluster）窗口内已有挂组/已接待告警 → 本条不新建，注入该组会话
// （InjectInput 排队语义承接），占坑行转 correlated。窗内无组=本条即组首，放行新建；
// 注入失败（会话已终态且不可续跑等）放行新建——降噪绝不吞告警。
func (s *AlertSvc) tryCorrelate(ctx context.Context, in AlertInput, row *model.Alert) (*AlertWebhookResult, error) {
	if s.corrWindow <= 0 {
		return nil, nil
	}
	key := alertCorrKey(in)
	if key == "" {
		return nil, nil
	}
	cutoff := time.Now().Add(-s.corrWindow)
	var last model.Alert
	err := s.db.WithContext(ctx).
		Where("correlation_key=? AND status IN ? AND session_id<>'' AND created_at>?", key,
			[]string{model.AlertSessionCreated, model.AlertCorrelated}, cutoff).
		Order("id desc").First(&last).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	if _, _, err := s.sessions.InjectInput(ctx, last.SessionID, composeAlertInput(in), false, identity.Viewer{}); err != nil {
		return nil, nil // 放行新建
	}
	res := &AlertWebhookResult{SessionID: last.SessionID, Correlated: true}
	if err := s.settleAlert(ctx, row.ID, last.SessionID, "", model.AlertCorrelated, in, res); err != nil {
		return res, err
	}
	return res, nil
}

// alertCorrKey 关联拓扑键：host 优先，回落 labels.cluster（字符集守卫同 host——脏键
// 不关联但不拒收）；双空=不参与关联。
func alertCorrKey(in AlertInput) string {
	if h := alertHost(in.Labels); h != "" {
		return h
	}
	c := strings.TrimSpace(in.Labels["cluster"])
	if c != "" && alertHostRe.MatchString(c) {
		return c
	}
	return ""
}

// 变更关联回看窗与摘要上限（固定口径一次说死，不做旋钮——临近性语义不需要配置面）。
const (
	changeEventWindow = 30 * time.Minute
	changeEventMax    = 5
	changeSnippetCap  = 120
)

// recentChangeBlock 变更关联（批次九十一，robusta「告警关联最近变更」先例）：名单内
// webhook 事件源最近窗口的 accepted 事件摘要（时刻+源+载荷截片，logredact 后）拼为
// 会话输入附块，供链做变更-告警归因。无名单/无命中/查询失败返回空串（增益面有损原则）。
// 第二返回值=命中条数（emit 留痕 change_events；e2e 断言锚——输入文本认领即焚不可查）。
func (s *AlertSvc) recentChangeBlock(ctx context.Context) (string, int) {
	if len(s.changeSources) == 0 {
		return "", 0
	}
	cutoff := time.Now().Add(-changeEventWindow)
	var rows []model.WebhookEvent
	if err := s.db.WithContext(ctx).
		Where("source IN ? AND status=? AND created_at>?", s.changeSources, "accepted", cutoff).
		Order("id desc").Limit(changeEventMax).Find(&rows).Error; err != nil || len(rows) == 0 {
		return "", 0
	}
	var b strings.Builder
	b.WriteString("\n\n最近变更（30 分钟内 webhook 事件，供变更-告警归因参考）：")
	for _, r := range rows {
		fmt.Fprintf(&b, "\n- %s %s：%s", r.CreatedAt.Format("15:04:05"), r.Source,
			textutil.TruncEllipsis(logredact.Redact(r.Payload), changeSnippetCap))
	}
	return b.String(), len(rows)
}

// tryMerge 风暴合并窗口：同源同档（severity+host——异档语义不同、异主机不可混）达上限
// 则把本条告警注入最新告警会话（InjectInput 排队语义承接突发），占坑行原位转 merged。
// 注入失败（会话已终态且不可续跑等）→ 放行走新建，不吞告警。
func (s *AlertSvc) tryMerge(ctx context.Context, in AlertInput, row *model.Alert) (*AlertWebhookResult, error) {
	host := alertHost(in.Labels)
	cutoff := time.Now().Add(-s.mergeWindow)
	var cnt int64
	if err := s.db.WithContext(ctx).Model(&model.Alert{}).
		Where("source=? AND severity=? AND host=? AND status=? AND created_at>?",
			in.Source, in.Severity, host, model.AlertSessionCreated, cutoff).
		Count(&cnt).Error; err != nil || cnt < int64(s.mergeMax) {
		return nil, err
	}
	var last model.Alert
	if err := s.db.WithContext(ctx).Where("source=? AND severity=? AND host=? AND status=?",
		in.Source, in.Severity, host, model.AlertSessionCreated).
		Order("id desc").First(&last).Error; err != nil || last.SessionID == "" {
		return nil, err
	}
	if _, _, err := s.sessions.InjectInput(ctx, last.SessionID, composeAlertInput(in), false, identity.Viewer{}); err != nil {
		return nil, nil // 放行新建
	}
	res := &AlertWebhookResult{SessionID: last.SessionID, Merged: true}
	if err := s.settleAlert(ctx, row.ID, last.SessionID, "", model.AlertMerged, in, res); err != nil {
		return res, err
	}
	return res, nil
}

// claim 占坑落库：received 行先落（logredact 后），唯一索引裁定并发唯一 winner。
// 落库撞行（并发同指纹/崩溃残留）→ resolveLoser 收口。
func (s *AlertSvc) claim(ctx context.Context, in AlertInput) (*model.Alert, bool, error) {
	labels, _ := json.Marshal(redactMap(in.Labels))
	annotations, _ := json.Marshal(redactMap(in.Annotations))
	row := &model.Alert{
		Source: in.Source, Fingerprint: in.Fingerprint, StartsAt: in.StartsAt,
		Severity: in.Severity, Host: alertHost(in.Labels),
		Title:  textutil.TruncEllipsis(logredact.Redact(in.Title), 500),
		Labels: string(labels), Annotations: string(annotations),
		CorrelationKey: alertCorrKey(in),
		CallbackURL:    strings.TrimSpace(in.CallbackURL),
		Status:         model.AlertReceived, CreatedAt: time.Now(),
	}
	if err := s.db.WithContext(ctx).Create(row).Error; err == nil {
		return row, true, nil
	}
	// 落库失败：查既有行（唯一索引 winner）；查不到才是真故障。
	var prev model.Alert
	if qerr := s.db.WithContext(ctx).Where("fingerprint=? AND starts_at=?", in.Fingerprint, in.StartsAt).
		Order("id desc").First(&prev).Error; qerr != nil {
		return nil, false, fmt.Errorf("告警落库失败: %w", qerr)
	}
	return s.resolveLoser(ctx, &prev)
}

// resolveLoser 并发败者收口：winner 已接待（session_id 已回填）→ 幂等返回；winner 在途
// → 短暂等待回填；超时（winner 崩在占坑与回填之间）→ CAS 认领接管（received→creating，
// 失败=他人恰已接手 → 重查按幂等返回）。返回 owned=true 表示本请求接管该 fingerprint。
// 轮询骨架单源 ekit/pkg/retry.Poll（ekit v0.34.0 起收编：cond 错误立即透传、超时
// ErrTimeout 供调用方继续走 CAS 兜底路径）。
func (s *AlertSvc) resolveLoser(ctx context.Context, prev *model.Alert) (*model.Alert, bool, error) {
	err := ekitretry.Poll(ctx, 100*time.Millisecond, alertClaimWait, func() (bool, error) {
		if err := s.db.WithContext(ctx).Where("id=?", prev.ID).First(prev).Error; err != nil {
			return false, err
		}
		return prev.SessionID != "", nil
	})
	if err != nil && !errors.Is(err, ekitretry.ErrTimeout) {
		return nil, false, err
	}
	if prev.SessionID != "" {
		return prev, false, nil
	}
	upd := s.db.WithContext(ctx).Model(&model.Alert{}).
		Where("id=? AND status=?", prev.ID, model.AlertReceived).Update("status", model.AlertCreating)
	if upd.Error != nil {
		return nil, false, upd.Error
	}
	if upd.RowsAffected == 0 { // 他人已接手：重查按幂等返回
		if err := s.db.WithContext(ctx).Where("id=?", prev.ID).First(prev).Error; err != nil {
			return nil, false, err
		}
		return prev, false, nil
	}
	prev.Status = model.AlertCreating
	return prev, true, nil
}

// backfill 占坑行回填：会话/合并落点与终态（行已在 claim 时插入，原位 UPDATE）。
func (s *AlertSvc) backfill(ctx context.Context, id uint64, sessionID, status string) error {
	return s.db.WithContext(ctx).Model(&model.Alert{}).
		Where("id=?", id).Updates(map[string]any{"session_id": sessionID, "status": status}).Error
}

// settleAlert 占坑行回填 + 告警接入留痕（webhook 主路径/链会话/风暴合并三处共用，
// 批次二十八收敛）。caseID 由会话路径带入（风暴合并注入路径无 case）。
func (s *AlertSvc) settleAlert(ctx context.Context, alertID uint64, sessionID, caseID, status string,
	in AlertInput, res *AlertWebhookResult) error {
	if err := s.backfill(ctx, alertID, sessionID, status); err != nil {
		return err
	}
	s.emit(sessionID, caseID, in, res)
	return nil
}

// emit 告警接入留痕（会话时间线「来源告警」卡）：委托 PublishEvent 唯一出口；
// severity=critical 时事件升级 critical 级。
func (s *AlertSvc) emit(sessionID, caseID string, in AlertInput, res *AlertWebhookResult) {
	level := "warning"
	if in.Severity == "critical" {
		level = "critical"
	}
	common.PublishEvent(s.db, s.bus, sessionID, caseID, nil, eventbus.EventAlertReceived, level, map[string]any{
		"source": in.Source, "fingerprint": in.Fingerprint, "severity": in.Severity,
		"title": in.Title, "session_id": res.SessionID, "deduped": res.Deduped, "merged": res.Merged,
		"correlated": res.Correlated, "change_events": res.ChangeEvents,
	}, nil)
}

// composeAlertInput 告警 → 会话输入文本（annotations 携带的 description/runbook 全量下发，
// 由输入标准化层与防线按数据消费）。labels/annotations/title 先脱敏——会话输入与告警行
// 是同一 payload 的两条落库路径，脱敏必须同标准（spec §2，审计发现的输入路径绕过已堵）。
func composeAlertInput(in AlertInput) string {
	labels := redactMap(in.Labels)
	annotations := redactMap(in.Annotations)
	var b strings.Builder
	fmt.Fprintf(&b, "【外部事件】%s：%s\n来源: %s｜指纹: %s｜开始: %s",
		in.Severity, logredact.Redact(in.Title), in.Source, in.Fingerprint, in.StartsAt)
	if len(labels) > 1 { // host 已作结构化槽位，其余 labels 随文下发
		b.WriteString("\nlabels:")
		for k, v := range labels {
			if k == "host" {
				continue
			}
			fmt.Fprintf(&b, "\n- %s=%s", k, v)
		}
	}
	if len(annotations) > 0 {
		b.WriteString("\nannotations:")
		for k, v := range annotations {
			fmt.Fprintf(&b, "\n- %s=%s", k, v)
		}
	}
	return textutil.TruncEllipsis(b.String(), session.MaxInputLen)
}

// alertHost labels.host 槽位提取（脏字符集回落空——host 校验失败不应拒收整条告警）。
func alertHost(labels map[string]string) string {
	h := strings.TrimSpace(labels["host"])
	if h != "" && !alertHostRe.MatchString(h) {
		return ""
	}
	return h
}

// redactMap 逐值脱敏。不走 RedactValue：它不下探 map[string]string（只认 string /
// map[string]any / []any），整表传入是静默 no-op（A2 审计发现，落库未脱敏即此因）。
func redactMap(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = logredact.Redact(v)
	}
	return out
}

// ── 轻量回写（C1）：告警源带 callback_url 时，会话终态回推处理结果 JSON ──
// 双入口照自动化通知兜底模式：总线订阅实时推 + 周期扫描兜底（进程重启窗口不丢）。
// 回推有损：失败仅审计留痕，绝不阻塞会话收敛。

// CallbackPayload 会话终态回推体。
type CallbackPayload struct {
	Source      string `json:"source"`
	Fingerprint string `json:"fingerprint"`
	SessionID   string `json:"session_id"`
	Status      string `json:"status"`
	Title       string `json:"title"`
	Summary     string `json:"summary,omitempty"`
	// Remediation 受审执行回执（批次九十五二阶段）：告警→诊断→受审执行→回推的
	// 闭环最后一块——源系统据此标记「已自动处置」。会话未发生执行（纯诊断/被拒）为 nil。
	Remediation *CallbackRemediation `json:"remediation,omitempty"`
}

// CallbackRemediation 受审执行回执（remediation_executed 事件溯源，scheduler 单源发布）。
type CallbackRemediation struct {
	Executed   bool   `json:"executed"`             // 恒 true（字段存在即执行发生过）
	ChangeRef  string `json:"change_ref,omitempty"` // 编目变更块出处；空=未编目自由处方
	Curated    bool   `json:"curated"`
	Executor   string `json:"executor,omitempty"` // ask-ops/run_approved_command 等
	ApprovalID string `json:"approval_id,omitempty"`
	Steps      int    `json:"steps"`
	Host       string `json:"host,omitempty"`
}

// remediationOf 会话的受审执行回执（remediation_executed 事件单源溯源；无执行返回 nil）。
func (s *AlertSvc) remediationOf(ctx context.Context, sessionID string) *CallbackRemediation {
	evs, err := repo.ListEventsByType(ctx, s.db, sessionID, eventbus.EventRemediationExecuted, 1)
	if err != nil || len(evs) == 0 {
		return nil
	}
	var p struct {
		ApprovalID string `json:"approval_id"`
		Host       string `json:"host"`
		Executor   string `json:"executor"`
		ChangeRef  string `json:"change_ref"`
		Steps      int    `json:"steps"`
		Curated    bool   `json:"curated"`
	}
	if json.Unmarshal([]byte(evs[0].Payload), &p) != nil {
		return nil
	}
	return &CallbackRemediation{
		Executed: true, ChangeRef: p.ChangeRef, Curated: p.Curated,
		Executor: p.Executor, ApprovalID: p.ApprovalID, Steps: p.Steps, Host: p.Host,
	}
}

// callbackSweepBudget 单轮回推扫描的墙钟预算。缺省 20s = 扫描周期（1min）的 1/3 位点：
// 50 行 × 8s 超时 = 400s 会把周期整个吃掉，而回推积压只会越滚越大。
const callbackSweepBudget = 20 * time.Second

// SweepCallbacks 周期扫描回推：已终态但未回推的告警行补推（background 周期调用；
// 会话已终态才会真正发出，在途回推自等下一轮——有损不阻塞）。
//
// 批次五百三十三：一轮**有墙钟预算**且**轮转起点**。回推是逐行同步 POST（单行 8s 超时），
// 存量上限 50 行 ⇒ 依赖方全线不可用时一轮可吃 400s，把 1min 的周期整个占满，下一轮更晚
// ——「依赖故障时自伤」。这里不能像审批/身份违规补推那样失败即整轮止步：那两处是单一
// webhook，连不上=整体不可用；本处**每行自带 callback_url**，止步会让一个坏地址永久饿死
// 其余行。故改用「预算用尽让出本轮 + 下轮从停下的位置接着转」，并把剩余条数写进日志
// （静默少推一步都不行）。
func (s *AlertSvc) SweepCallbacks(ctx context.Context) {
	rows, err := s.pendingCallbacks(ctx)
	if err != nil || len(rows) == 0 {
		return
	}
	start, deadline := s.callbackSweep.Begin(len(rows), callbackSweepBudget)
	attempted := 0
	for k := 0; k < len(rows); k++ {
		if !time.Now().Before(deadline) {
			s.warnf("告警回推本轮预算用尽：已尝试 %d/%d 条（起点 %d），其余留待下轮", attempted, len(rows), start)
			break
		}
		s.pushCallback(ctx, &rows[(start+k)%len(rows)])
		attempted++
	}
	s.callbackSweep.Advance(start, attempted, len(rows))
}

// pendingCallbacks 已建会话、带 callback、未回推、且会话已终态的告警行。
func (s *AlertSvc) pendingCallbacks(ctx context.Context) ([]model.Alert, error) {
	// Order 是批次五百三十九补的：批次五百三十三的轮转游标（callbackSweep）默认行集合
	// 顺序**稳定**——「上一轮停在第 k 个，本轮从 k 接着转」只有在两次查询返回同一顺序时
	// 才成立。无 ORDER BY 的 LIMIT 在 SQLite 上碰巧稳定（按 rowid），PG 不保证 ⇒ 同一轮
	// 里既可能重复推同一行、也可能永远轮不到某些行，「多轮内覆盖全集合」这条判据
	// 在 PG 上直接不成立。排序把轮转的前提显式钉住。
	var rows []model.Alert
	err := s.db.WithContext(ctx).
		Where("callback_url <> '' AND notified_at IS NULL AND session_id <> ''").
		Order("id ASC").Limit(50).Find(&rows).Error
	return rows, err
}

// pushCallback 单行回推：读会话终态 → POST JSON（5s 超时）→ 成功落 notified_at。
func (s *AlertSvc) pushCallback(ctx context.Context, row *model.Alert) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	sess, err := repo.GetSession(ctx, s.db, row.SessionID)
	if err != nil {
		// 会话行**已不存在**（404）：回推载荷的全部内容都来自会话终态，这条回推永远无法
		// 完成（批次五百三十九）。不收敛的话它永久留在 pending 集里，每轮白耗一份预算；
		// 批次五百三十三的轮转让它「均匀地空转」——症状是「一条都没推出去，日志里只有
		// 零星失败」。故落标记放弃该行并留痕。
		//
		// 读会话**瞬时**故障（连接/超时）不能标记：留给下轮扫描。
		if repo.IsNotFound(err) {
			s.warnf("告警回推的会话已不存在（落标记放弃该行，不再回推）: fingerprint=%s session=%s", row.Fingerprint, row.SessionID)
			_ = s.db.WithContext(ctx).Model(&model.Alert{}).Where("id = ?", row.ID).
				Update("notified_at", time.Now()).Error
			return
		}
		return // 会话行还没落/读出错：留给下轮扫描
	}
	if !model.IsSessionTerminal(sess.Status) {
		return // 仍在途
	}
	payload := CallbackPayload{
		Source: row.Source, Fingerprint: row.Fingerprint, SessionID: row.SessionID,
		Status: sess.Status, Title: row.Title,
		Summary: textutil.TruncEllipsis(common.PiiRedact(pii.SurfaceOutput, logredact.Redact(sess.FinalReport)), 400),
	}
	if rem := s.remediationOf(ctx, row.SessionID); rem != nil {
		payload.Remediation = rem
	}
	buf, err := json.Marshal(payload)
	if err != nil {
		return
	}
	// 发送前复核（存量行可能早于守卫生效；失败留痕不标记已通知，留给下轮扫描）。
	if !s.SkipOutboundGuard {
		if err := egress.Callback.Check(row.CallbackURL); err != nil {
			s.warnf("告警回推被出站守卫拒绝 fingerprint=%s: %v", row.Fingerprint, err)
			return
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, row.CallbackURL, bytes.NewReader(buf))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.callbackClient.Do(req)
	if err == nil {
		_ = resp.Body.Close()
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			now := time.Now()
			_ = s.db.WithContext(ctx).Model(&model.Alert{}).Where("id = ?", row.ID).
				Update("notified_at", now).Error
			return
		}
		err = fmt.Errorf("回推响应 %d", resp.StatusCode)
	}
	s.warnf("告警回推失败 fingerprint=%s session=%s: %v", row.Fingerprint, row.SessionID, err)
}

func (s *AlertSvc) warnf(format string, args ...any) {
	if s.log != nil {
		s.log.Errorf(format, args...)
	}
}
