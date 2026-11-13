package publish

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

	"github.com/oagentkit/guardx/logredact"
	"github.com/yi-nology/agent-harness/eventbus"
	"github.com/yi-nology/agent-harness/pii"
	"github.com/yi-nology/agent-harness/policy"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/redact"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// Core 子结构向宿主索取的最小能力面（装配 + 日志 + 丢事件计数）——
// 契约面（contract.Base / contract.DroppedCounter）在契约包声明，宿主以适配器实现。
type Core interface {
	contract.Base
	// Dropped 丢事件累计并自增 1（原子语义内聚在宿主）。
	//
	// 为什么就地声明而不进契约包：只有发布簇消费它（丢事件计数只服务事件落库失败告警）。
	Dropped() int64
}

// Publisher 事件发布面：脱敏 → 落库 → 总线广播 → Hub 直投，三出口同源。
type Publisher struct {
	c Core
}

func New(c Core) *Publisher { return &Publisher{c: c} }

// pub 会话/环节事件主出口。载荷脱敏在落库与 SSE 同一处完成：
// 工具参数/返回文本可能携带凭据（logredact），手机号/身份证按价值模式打码（pii）——
// bq_event 永久留存 + SSE 回放，值本身即敏感，与键名无关。
func (p *Publisher) Pub(sessionID, caseID string, stepID *uint64, typ, level string, payload map[string]any) {
	payload, _ = logredact.RedactValue(payload).(map[string]any)
	// PII 价值面（批次二百七十八）：面=出口面——本面是 bq_event 留存 + SSE 回放
	// （给人看），不当轮输入直进 LLM（进模型面见 service 包的记忆召回）。
	// pii.RedactValue 已弃用（面无关的历史门面，不回报阻断），改 ApplyValue 显式
	// 指定面；blocked 信号显式忽略：原调用走 RedactValue 拿不到阻断信号，事件出口
	// 是留痕通道、不承担「检出即中断」契约。本仓只注入 pii.SetEnabled（面集合三面
	// 全开 + mask 缺省），故处置形态与原调用逐字节相同。
	redacted, _ := pii.ApplyValue(pii.SurfaceOutput, payload)
	payload, _ = redacted.(map[string]any)
	// 键名面（第二层纵深防御，批次三百七十六）：值模式打不到的 **map 裸值形态**
	// （`{"password":"x"}` 不含值形态 ⇒ logredact 无从命中）⇒ 命中敏感**键名**即整值打码。
	//
	// 为什么用**精确**匹配而非子串：发布载荷里有大量计量字段（prompt_tokens /
	// completion_tokens / cached_tokens / total_tokens …）⇒ 子串匹配「token」会把
	// 用量数据全打成 ****（比漏打更坏的数据损坏：bq_event 的用量被毁 ⇒ 计价与评测
	// 读到掩码）。审计链那条子串口径留在审计面（它的载荷里没有计量字段）。
	//
	// 规则单源在 internal/redact（引擎不得依赖 service ⇒ 规则不能住在审计包里）。
	payload, _ = redact.RedactKeys(payload, "****", redact.ExactKey).(map[string]any)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	row := model.Event{
		SessionID: sessionID, CaseID: caseID, StepID: stepID,
		Type: typ, Level: level, Payload: repo.MustPayload(payload), CreatedAt: time.Now(),
	}
	if err := repo.InsertEvent(ctx, p.c.Deps().DB, &row); err != nil {
		n := p.c.Dropped()
		p.c.Logf("事件落库失败（已丢弃，不进 SSE/审计；累计 %d）: type=%s session=%s err=%v", n, typ, sessionID, err)
		return
	}
	ev := eventbus.Event{
		ID: row.ID, SessionID: sessionID, CaseID: caseID, StepID: stepID,
		Type: typ, Level: level, Payload: payload, OccurredAt: row.CreatedAt,
	}
	p.c.Deps().Bus.Broadcast(ev)
	// Hub 直投：本副本 SSE 连接零延迟收到（跨副本/丢帧由 event-tail ≤1s 从 bq_event
	// 补灌 Hub，重复帧被 SSE 游标幂等吸收）。
	if h := p.c.Deps().Hub; h != nil {
		h.Publish(ev)
	}
}

// stepFinished 环节收口事件（step_finished）：前端据此即时刷新环节状态/耗时。
func (p *Publisher) StepFinished(sid, cid string, stepID uint64, agent, status string) {
	p.Pub(sid, cid, &stepID, eventbus.EventStepFinished, "info", map[string]any{"agent": agent, "status": status})
}

// publish 旁路面事件出口（watchdog 配对泄漏告警等）：复用同一脱敏落库+SSE 广播路径，
// 避免旁路组件各自拼 InsertEvent+Broadcast（脱敏语义分叉）。
func (p *Publisher) Publish(sessionID, caseID string, stepID *uint64, typ, level string, payload map[string]any) {
	p.Pub(sessionID, caseID, stepID, typ, level, payload)
}

// publishOperationAudited 工具面审计事件出口（runner auditEmitter 回调）：
// operation_audited 事件含裁决者/依据（spec §5 插点二）。
func (p *Publisher) PublishOperationAudited(sessionID, caseID string, stepID uint64, toolName string,
	dec policy.Decision, mode policy.Mode) {
	p.Pub(sessionID, caseID, &stepID, eventbus.EventOperationAudited, "info", map[string]any{
		"op_type": "tool_call", "tool": toolName, "mode": string(mode),
		"verdict": string(dec.Verdict), "decider": string(dec.Decider),
		"rule_id": dec.RuleID, "reason": dec.Reason,
	})
}

// gate 操作审计门缺省兜底（tests 直构 &Scheduler{} 时 Deps 未装配）：
// 内置基座 = confirm 语义，全部行为与存量一致。
func (p *Publisher) Gate() *policy.Gate {
	if g := p.c.Deps().PolicyGate; g != nil {
		return g
	}
	return policy.NewGate(nil, nil)
}
