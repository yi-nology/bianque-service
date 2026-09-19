// AlertSvc 外部告警 webhook 接入（A2 告警驱动面，spec 2026-09-14-aiops-uplift-design §2）。
// 治理链零旁路：告警 → SessionSvc.Create / InjectInput 同一入口（policy_mode 缺省档、
// P0 红线、审计门、输入标准化全程生效）；本服务只做四件事——token 鉴权、fingerprint
// 幂等、风暴合并窗口、并发收口。落库与会话输入同一路径 logredact 脱敏（labels/annotations
// 可能携带敏感标签）。
package service

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"git.enjoye.top/enjoydream/agentkit/logredact"
	"git.enjoye.top/enjoydream/agentkit/textutil"
	ekiterrors "git.enjoye.top/enjoydream/ekit/pkg/errors"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// alertHostRe 与 session_svc.hostRe 同字符集（超集校验失败回落 localhost——告警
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
}

// AlertWebhookResult 接入结果。
type AlertWebhookResult struct {
	SessionID string
	Deduped   bool
	Merged    bool
}

// AlertSvc 依赖：sessions 治理链入口 / bus 事件扇出；token 空=端点整体禁用。
type AlertSvc struct {
	db          *gorm.DB
	sessions    *SessionSvc
	bus         *eventbus.Bus
	token       string
	mergeWindow time.Duration
	mergeMax    int
	chainRoutes []conf.AlertChainRoute // 告警→链路由规则表（spec §13.2；conf 装配期注入）
}

// NewAlertSvc 构造；token 空=端点 403（不裸奔）。
func NewAlertSvc(db *gorm.DB, sessions *SessionSvc, bus *eventbus.Bus, token string, mergeWindow time.Duration, mergeMax int) *AlertSvc {
	return &AlertSvc{db: db, sessions: sessions, bus: bus, token: token,
		mergeWindow: mergeWindow, mergeMax: mergeMax}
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
	in.Fingerprint = strings.TrimSpace(in.Fingerprint)
	if in.Fingerprint == "" {
		return nil, ekiterrors.NewBadRequestError("fingerprint 必填（幂等锚点）")
	}
	if in.Source == "" {
		in.Source = "unknown"
	}
	if in.Severity == "" {
		in.Severity = "warning"
	}
	if in.StartsAt == "" {
		in.StartsAt = time.Now().UTC().Format(time.RFC3339)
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

	// ③ 风暴合并：合并窗口内同源同档已建会话告警达上限 → 注入最新告警会话而非新建
	//（告警风暴=会话风暴是最坏路径）。critical 不合并——每条 critical 独立诊断，
	// 并入异档/异主机的会话会让 critical 处置语义失效。
	if in.Severity != "critical" {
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
	if chainSlug == "" {
		chainSlug = s.matchChainRoute(in)
	}
	if chainSlug != "" {
		res, berr := s.tryChainSession(ctx, in, row, chainSlug)
		if res != nil {
			return res, berr
		}
	}
	slug := "platform/monitoring"
	// enrich 语义（A5 决策点 3）：告警会话绑定 platform/monitoring（粘性直派），先给
	// 当前指标/告警数值佐证；用户追问（「帮我看看为什么」）经多轮注入自然转诊断链。
	// 专家未注册（包未加载）时 Create 校验会拒绝——此时回退自动路由，不吞告警。
	sess, err := s.sessions.Create(ctx, entry, composeAlertInput(in), alertHost(in.Labels), slug, "", "alerts:webhook")
	if err != nil {
		sess, err = s.sessions.Create(ctx, entry, composeAlertInput(in), alertHost(in.Labels), "", "", "alerts:webhook")
		if err != nil {
			return nil, err
		}
	}
	res := &AlertWebhookResult{SessionID: sess.SessionID}
	if err := s.backfill(ctx, row.ID, sess.SessionID, "session_created"); err != nil {
		return res, err
	}
	s.emit(sess.SessionID, sess.CaseID, in, res)
	return res, nil
}

// SetChainRoutes 注入告警→链路由规则表（conf 装配期注入，重启生效；spec §13.2）。
func (s *AlertSvc) SetChainRoutes(routes []conf.AlertChainRoute) { s.chainRoutes = routes }

// matchChainRoute conf 规则表首条命中（severity/source 空=任意档/任意源；labels 全部
// 键值命中才算）；无命中返回空串。
func (s *AlertSvc) matchChainRoute(in AlertInput) string {
	for _, r := range s.chainRoutes {
		if r.Chain == "" {
			continue
		}
		if r.Severity != "" && r.Severity != in.Severity {
			continue
		}
		if r.Source != "" && r.Source != in.Source {
			continue
		}
		ok := true
		for k, v := range r.Labels {
			if in.Labels[k] != v {
				ok = false
				break
			}
		}
		if ok {
			return r.Chain
		}
	}
	return ""
}

// tryChainSession 尝试建链会话（entry=chain，治理链零旁路）：链不在视图（未启用/不存在）
// 或创建失败 → 返回 (nil, nil) 落回默认映射；成功走 backfill+emit 同主路径。
func (s *AlertSvc) tryChainSession(ctx context.Context, in AlertInput, row *model.Alert, chainSlug string) (*AlertWebhookResult, error) {
	if err := s.sessions.ValidateExpertSlug(chainSlug); err != nil {
		return nil, nil
	}
	sess, err := s.sessions.Create(ctx, "chain", composeAlertInput(in), alertHost(in.Labels), chainSlug, "", "alerts:webhook")
	if err != nil {
		return nil, nil
	}
	res := &AlertWebhookResult{SessionID: sess.SessionID}
	if err := s.backfill(ctx, row.ID, sess.SessionID, "session_created"); err != nil {
		return res, err
	}
	s.emit(sess.SessionID, sess.CaseID, in, res)
	return res, nil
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
			in.Source, in.Severity, host, "session_created", cutoff).
		Count(&cnt).Error; err != nil || cnt < int64(s.mergeMax) {
		return nil, err
	}
	var last model.Alert
	if err := s.db.WithContext(ctx).Where("source=? AND severity=? AND host=? AND status=?",
		in.Source, in.Severity, host, "session_created").
		Order("id desc").First(&last).Error; err != nil || last.SessionID == "" {
		return nil, err
	}
	if _, _, err := s.sessions.InjectInput(ctx, last.SessionID, composeAlertInput(in), false); err != nil {
		return nil, nil // 放行新建
	}
	res := &AlertWebhookResult{SessionID: last.SessionID, Merged: true}
	if err := s.backfill(ctx, row.ID, last.SessionID, "merged"); err != nil {
		return res, err
	}
	s.emit(last.SessionID, "", in, res)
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
		Status: "received", CreatedAt: time.Now(),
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
func (s *AlertSvc) resolveLoser(ctx context.Context, prev *model.Alert) (*model.Alert, bool, error) {
	deadline := time.Now().Add(alertClaimWait)
	for prev.SessionID == "" && time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
		if err := s.db.WithContext(ctx).Where("id=?", prev.ID).First(prev).Error; err != nil {
			return nil, false, err
		}
	}
	if prev.SessionID != "" {
		return prev, false, nil
	}
	upd := s.db.WithContext(ctx).Model(&model.Alert{}).
		Where("id=? AND status=?", prev.ID, "received").Update("status", "creating")
	if upd.Error != nil {
		return nil, false, upd.Error
	}
	if upd.RowsAffected == 0 { // 他人已接手：重查按幂等返回
		if err := s.db.WithContext(ctx).Where("id=?", prev.ID).First(prev).Error; err != nil {
			return nil, false, err
		}
		return prev, false, nil
	}
	prev.Status = "creating"
	return prev, true, nil
}

// backfill 占坑行回填：会话/合并落点与终态（行已在 claim 时插入，原位 UPDATE）。
func (s *AlertSvc) backfill(ctx context.Context, id uint64, sessionID, status string) error {
	return s.db.WithContext(ctx).Model(&model.Alert{}).
		Where("id=?", id).Updates(map[string]any{"session_id": sessionID, "status": status}).Error
}

// emit 告警接入留痕（会话时间线「来源告警」卡；落库前同一脱敏标准）。
func (s *AlertSvc) emit(sessionID, caseID string, in AlertInput, res *AlertWebhookResult) {
	payload, _ := logredact.RedactValue(map[string]any{
		"source": in.Source, "fingerprint": in.Fingerprint, "severity": in.Severity,
		"title": in.Title, "session_id": res.SessionID, "deduped": res.Deduped, "merged": res.Merged,
	}).(map[string]any)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	row := model.Event{SessionID: sessionID, CaseID: caseID, Type: eventbus.EventAlertReceived,
		Level: "warning", Payload: repo.MustPayload(payload), CreatedAt: time.Now()}
	if in.Severity == "critical" {
		row.Level = "critical"
	}
	if err := repo.InsertEvent(ctx, s.db, &row); err != nil {
		return
	}
	if s.bus != nil {
		s.bus.Broadcast(eventbus.Event{ID: row.ID, SessionID: sessionID, CaseID: caseID,
			Type: row.Type, Level: row.Level, Payload: payload, OccurredAt: row.CreatedAt})
	}
}

// composeAlertInput 告警 → 会话输入文本（annotations 携带的 description/runbook 全量下发，
// 由输入标准化层与防线按数据消费）。labels/annotations/title 先脱敏——会话输入与告警行
// 是同一 payload 的两条落库路径，脱敏必须同标准（spec §2，审计发现的输入路径绕过已堵）。
func composeAlertInput(in AlertInput) string {
	labels := redactMap(in.Labels)
	annotations := redactMap(in.Annotations)
	b := fmt.Sprintf("【外部事件】%s：%s\n来源: %s｜指纹: %s｜开始: %s",
		in.Severity, logredact.Redact(in.Title), in.Source, in.Fingerprint, in.StartsAt)
	if len(labels) > 1 { // host 已作结构化槽位，其余 labels 随文下发
		b += "\nlabels:"
		for k, v := range labels {
			if k == "host" {
				continue
			}
			b += fmt.Sprintf("\n- %s=%s", k, v)
		}
	}
	if len(annotations) > 0 {
		b += "\nannotations:"
		for k, v := range annotations {
			b += fmt.Sprintf("\n- %s=%s", k, v)
		}
	}
	return textutil.TruncEllipsis(b, maxInputLen)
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
