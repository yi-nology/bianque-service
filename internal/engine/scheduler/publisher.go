package scheduler

// 事件发布子结构（god object 分解 · 第 1 簇）。
//
// 为什么要拆：Scheduler 有 175 个方法，门禁按 max_methods_per_type 持续监控。
// 事件发布是其中**边界最清晰**的一簇——落库 + SSE 广播 + 审计留痕三条出口共用
// 一个脱敏管道，任何改动的影响面就是这一个函数。先拆它有两个理由：
//  1. 它是其他所有簇的**依赖源**（11+ 个方法调用 pub），先把地基切成窄接口，
//     后续簇才能顺着同一条缝切；
//  2. 它的扇出为 0（只依赖 DB/Bus/Hub 三个装配项与脱敏管道），不需要反向引用
//     Scheduler——这正是「子结构持窄接口而非持 *Scheduler」的正确形态。
//
// 纪律：子结构**不持 *Scheduler**。它只向 core 接口要装配与日志，
// 依赖方向单向（子结构 → core），不构成环。

import (
	"context"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/oagentkit/guardx/logredact"
	"github.com/yi-nology/agent-harness/eventbus"
	"github.com/yi-nology/agent-harness/pii"
	"github.com/yi-nology/agent-harness/policy"
)

// pubCore 子结构向宿主索取的最小能力面（装配 + 日志 + 丢事件计数）。
// 接口方法均为包内小写——实现方只能是本包的 Scheduler，外部无法伪造。
type pubCore interface {
	d() *Deps
	logf(format string, args ...any)
	// dropped 返回丢事件累计并自增 1（原子语义内聚在宿主，计数器与调度器同生命周期）。
	dropped() int64
}

// publisher 事件发布面：脱敏 → 落库 → 总线广播 → Hub 直投，三出口同源。
type publisher struct {
	c pubCore
}

func newPublisher(c pubCore) *publisher { return &publisher{c: c} }

// publisher 惰性访问器：零值 Scheduler 也可用。
func (s *Scheduler) publisher() *publisher {
	s.pbOnce.Do(func() { s.pb = newPublisher(s) })
	return s.pb
}

// pub 会话/环节事件主出口。载荷脱敏在落库与 SSE 同一处完成：
// 工具参数/返回文本可能携带凭据（logredact），手机号/身份证按价值模式打码（pii）——
// bq_event 永久留存 + SSE 回放，值本身即敏感，与键名无关。
func (p *publisher) pub(sessionID, caseID string, stepID *uint64, typ, level string, payload map[string]any) {
	payload, _ = logredact.RedactValue(payload).(map[string]any)
	// PII 价值面（批次二百七十八）：面=出口面——本面是 bq_event 留存 + SSE 回放
	// （给人看），不当轮输入直进 LLM（进模型面见 service 包的记忆召回）。
	// pii.RedactValue 已弃用（面无关的历史门面，不回报阻断），改 ApplyValue 显式
	// 指定面；blocked 信号显式忽略：原调用走 RedactValue 拿不到阻断信号，事件出口
	// 是留痕通道、不承担「检出即中断」契约。本仓只注入 pii.SetEnabled（面集合三面
	// 全开 + mask 缺省），故处置形态与原调用逐字节相同。
	redacted, _ := pii.ApplyValue(pii.SurfaceOutput, payload)
	payload, _ = redacted.(map[string]any)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	row := model.Event{
		SessionID: sessionID, CaseID: caseID, StepID: stepID,
		Type: typ, Level: level, Payload: repo.MustPayload(payload), CreatedAt: time.Now(),
	}
	if err := repo.InsertEvent(ctx, p.c.d().DB, &row); err != nil {
		n := p.c.dropped()
		p.c.logf("事件落库失败（已丢弃，不进 SSE/审计；累计 %d）: type=%s session=%s err=%v", n, typ, sessionID, err)
		return
	}
	ev := eventbus.Event{
		ID: row.ID, SessionID: sessionID, CaseID: caseID, StepID: stepID,
		Type: typ, Level: level, Payload: payload, OccurredAt: row.CreatedAt,
	}
	p.c.d().Bus.Broadcast(ev)
	// Hub 直投：本副本 SSE 连接零延迟收到（跨副本/丢帧由 event-tail ≤1s 从 bq_event
	// 补灌 Hub，重复帧被 SSE 游标幂等吸收）。
	if h := p.c.d().Hub; h != nil {
		h.Publish(ev)
	}
}

// stepFinished 环节收口事件（step_finished）：前端据此即时刷新环节状态/耗时。
func (p *publisher) stepFinished(sid, cid string, stepID uint64, agent, status string) {
	p.pub(sid, cid, &stepID, eventbus.EventStepFinished, "info", map[string]any{"agent": agent, "status": status})
}

// publish 旁路面事件出口（watchdog 配对泄漏告警等）：复用同一脱敏落库+SSE 广播路径，
// 避免旁路组件各自拼 InsertEvent+Broadcast（脱敏语义分叉）。
func (p *publisher) publish(sessionID, caseID string, stepID *uint64, typ, level string, payload map[string]any) {
	p.pub(sessionID, caseID, stepID, typ, level, payload)
}

// publishOperationAudited 工具面审计事件出口（runner auditEmitter 回调）：
// operation_audited 事件含裁决者/依据（spec §5 插点二）。
func (p *publisher) publishOperationAudited(sessionID, caseID string, stepID uint64, toolName string,
	dec policy.Decision, mode policy.Mode) {
	p.pub(sessionID, caseID, &stepID, eventbus.EventOperationAudited, "info", map[string]any{
		"op_type": "tool_call", "tool": toolName, "mode": string(mode),
		"verdict": string(dec.Verdict), "decider": string(dec.Decider),
		"rule_id": dec.RuleID, "reason": dec.Reason,
	})
}

// gate 操作审计门缺省兜底（tests 直构 &Scheduler{} 时 Deps 未装配）：
// 内置基座 = confirm 语义，全部行为与存量一致。
func (p *publisher) gate() *policy.Gate {
	if g := p.c.d().PolicyGate; g != nil {
		return g
	}
	return policy.NewGate(nil, nil)
}

// ── 宿主侧对外面（保持既有调用面零改动）────────────────────────────────

// Publish 旁路面事件出口（对宿主/watchdog 公开）。
func (s *Scheduler) Publish(sessionID, caseID string, stepID *uint64, typ, level string, payload map[string]any) {
	s.publisher().publish(sessionID, caseID, stepID, typ, level, payload)
}

// PublishOperationAudited 工具面审计事件出口（对 runner 的 auditEmitter 公开）。
func (s *Scheduler) PublishOperationAudited(sessionID, caseID string, stepID uint64, toolName string,
	dec policy.Decision, mode policy.Mode) {
	s.publisher().publishOperationAudited(sessionID, caseID, stepID, toolName, dec, mode)
}

// dropped 丢事件计数自增（原子加一后返回新值）。
func (s *Scheduler) dropped() int64 { return s.eventsDropped.Add(1) }

// EventsDropped 事件落库失败累计（指标面直读）。
func (s *Scheduler) EventsDropped() int64 { return s.eventsDropped.Load() }
