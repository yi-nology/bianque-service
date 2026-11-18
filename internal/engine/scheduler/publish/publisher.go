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

	"git.enjoye.top/enjoydream/bianque/internal/engine/events"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/redact"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/oagentkit/guardx/logredact"
	"github.com/oagentkit/toolgate/policy"
	"github.com/yi-nology/goagent-kernel/eventbus"
	"github.com/yi-nology/goagent-kernel/pii"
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
	// testHookPub 仅测试用：观察一次发布的三段并决定是否吞掉本次发布
	// （返回 true = 不再落库/广播；nil = 不启用，生产零行为）。
	//
	// 为什么要能吞：Pub 的下一段是落库（repo.InsertEvent）+ 广播，测试若不能
	// 短路就必须造一个真 DB 才能观察载荷——那是把「载荷是否原样透传」这个纯
	// 结构问题，绑到了数据库装配上。
	//
	// 为什么不给 Core 加一个「测试用」方法：那会把测试钩子钉进生产接口，
	// 实现方（宿主 Scheduler）被迫为此写空方法；这里留一个包内可写的字段，
	// 只有同包测试能设，生产代码没有写它的路径。
	testHookPub func(typ, level string, payload map[string]any) bool
}

func New(c Core) *Publisher { return &Publisher{c: c} }

// Pub 会话/环节事件主出口。载荷脱敏在落库与 SSE 同一处完成：
// 工具参数/返回文本可能携带凭据（logredact），手机号/身份证按价值模式打码（pii）——
// bq_event 永久留存 + SSE 回放，值本身即敏感，与键名无关。
//
// 落库失败 = 降级为「记数 + 日志」（普通事件面不中断主链）；需要**可判投递结果**
// 的出口走 PubErr（终态 Outbox 补做面）。
func (p *Publisher) Pub(sessionID, caseID string, stepID *uint64, typ, level string, payload map[string]any) {
	if err := p.PubErr(sessionID, caseID, stepID, typ, level, payload); err != nil {
		n := p.c.Dropped()
		p.c.Logf("事件落库失败（已丢弃，不进 SSE/审计；累计 %d）: type=%s session=%s err=%v", n, typ, sessionID, err)
	}
}

// PubErr 与 Pub 同管线，但把「落库失败」作为**可判错误**返回。
//
// 为什么需要它：终态 Outbox 的补做投递必须能分辨「投出去了」与「没投出去」——
// 失败 ⇒ Outbox 行保留、恢复循环幂等重投；普通事件面仍走 Pub 的「记数+日志」
// 降级（不中断主链）。广播段不返回错误：进程内广播无失败概念（有损总线），
// 落库成功即视为投递完成（bq_event 是 SSE 回放与审计的持久真相）。
func (p *Publisher) PubErr(sessionID, caseID string, stepID *uint64, typ, level string, payload map[string]any) error {
	if h := p.testHookPub; h != nil && h(typ, level, payload) {
		return nil
	}
	payload = RedactPayload(payload)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	row := model.Event{
		SessionID: sessionID, CaseID: caseID, StepID: stepID,
		Type: typ, Level: level, Payload: repo.MustPayload(payload), CreatedAt: time.Now(),
	}
	if err := repo.InsertEvent(ctx, p.c.Deps().DB, &row); err != nil {
		return err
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
	return nil
}

// RedactPayload 发布载荷的三层脱敏管道**单源**：Pub（bq_event 落库）与终态 Outbox
// 写入（bq_finalize_outbox，同为持久留存面）共用同一套——Outbox 行不是绕过脱敏的
// 第二条明文进库通道。
//
// 步骤与原 Pub 内联版逐字一致（顺序不可调换）：
func RedactPayload(payload map[string]any) map[string]any {
	// 形状归一（kernel v0.42 pii#295 配套）：未登记形状（命名 map/slice 类型、
	// 结构体、[]byte…）会被 pii 整段红块——事件载荷大量是 contract.Slots /
	// []contract.TraceNode 这类命名类型，必须先归一再脱敏（细节见
	// internal/redact/normalize.go）。归一化在数值快照**之前**：命名数值类型
	// 也由此变成 int64，快照豁免才认得出。
	payload, _ = redact.NormalizePayload(payload).(map[string]any)
	// 数值快照须在 logredact 之前取（guardx v0.18.0 连带修复，批次四百八十八）：
	// logredact 的结构化键名面把「以凭证词结尾」的键整值打码——其词表含 tokens?/
	// auths?，OpenAI 兼容 usage 块的 prompt_tokens/total_tokens 会被打成 ****
	//（用量被毁=数据损坏，比漏打更坏）。数字不可能是凭据 ⇒ 三层打码后被掩的
	// 数值位一律按原值回填。刻意不按计量键名枚举（厂商词表漂移追不起），按
	// 「原值是数值」这一结构性判据豁免（guardx#52，v0.19.0 已修：tokens? 后缀
	// 收窄，prompt_tokens 等不再被打码——**主要触发源已消**；本豁免按批次四百九十
	// 三裁定保留作防线：它兜未来任何键名面（上游或本仓 redact.RedactKeys）误伤
	// 数值的回归，成本是两次浅遍历）。
	nums := snapshotNumerics(payload)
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
	payload, _ = restoreMaskedNumerics(nums, payload).(map[string]any)
	return payload
}

// PubEvent 是构造器路径的统一入口（批次五百一十）：载荷由 internal/engine/events
// 产出，本方法只做三段解构转交 Pub。之所以不让调用方直接传 events.Event 给 Pub：
// Pub 的 (typ, level, payload) 是上游广播/落库/SSE 的既有面，保持不动使旁路面
// （Publish / PublishOperationAudited）零改动。
func (p *Publisher) PubEvent(sessionID, caseID string, stepID *uint64, ev events.Event) {
	p.Pub(sessionID, caseID, stepID, ev.Type, ev.Level, ev.Payload)
}

// stepFinished 环节收口事件（step_finished）：前端据此即时刷新环节状态/耗时。
func (p *Publisher) StepFinished(sid, cid string, stepID uint64, agent, status string) {
	p.PubEvent(sid, cid, &stepID, events.StepFinished(agent, status))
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

// snapshotNumerics 深度快照 payload 里的全部数值型原值（map/slice 递归配对用，
// 不按键名枚举）。数值是计量/计数字段的结构性特征——数字不可能是凭据。
func snapshotNumerics(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, vv := range t {
			out[k] = snapshotNumerics(vv)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, vv := range t {
			out[i] = snapshotNumerics(vv)
		}
		return out
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
		return v
	default:
		return nil // 非数值不快照（nil = 该位无豁免资格）
	}
}

// restoreMaskedNumerics 三层打码后回填被误掩的数值位：原值是数值而打码结果是
// 掩码串 ⇒ 键名面误伤，按原值回填；容器递归配对。其余形态（字符串凭据等）不受影响。
func restoreMaskedNumerics(orig, cur any) any {
	switch o := orig.(type) {
	case map[string]any:
		c, ok := cur.(map[string]any)
		if !ok {
			return cur
		}
		for k, ov := range o {
			if cv, exists := c[k]; exists {
				if isMaskLiteral(cv) && ov != nil {
					c[k] = ov
					continue
				}
				c[k] = restoreMaskedNumerics(ov, cv)
			}
		}
		return c
	case []any:
		c, ok := cur.([]any)
		if !ok {
			return cur
		}
		for i := 0; i < len(o) && i < len(c); i++ {
			if isMaskLiteral(c[i]) && o[i] != nil {
				c[i] = o[i]
				continue
			}
			c[i] = restoreMaskedNumerics(o[i], c[i])
		}
		return c
	default:
		return cur
	}
}

// isMaskLiteral 判据与 logredact 键名面/本仓键名面共用的掩码形态逐字一致。
func isMaskLiteral(v any) bool {
	s, ok := v.(string)
	return ok && s == "****"
}
