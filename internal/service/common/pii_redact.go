// PII 价值面打码助手（批次二百七十八的弃用门面迁移）。
//
// 背景：agent-harness v0.5.0 把 pii.Redact / pii.RedactValue 标为 Deprecated——
// 「面无关的历史门面，且**不回报是否阻断**」；替代面是 pii.Apply / pii.ApplyValue
// （显式指定面 + 回报 blocked 信号）。本文件是 service 包四条出口面（审计链/
// 事件面/工单与告警外发文案）打码的唯一入口，面的选择与 blocked 信号的处置
// 理由单源登记在此，避免各调用点各写一份、彼此漂移。
package common

import (
	"github.com/yi-nology/goagent-kernel/pii"

	"git.enjoye.top/enjoydream/bianque/internal/redact"
)

// PiiRedact 面内 PII 价值面打码（文本）。
//
// # 面的选择（调用方按数据流向显式指定）
//
//   - pii.SurfaceOutput：给人看的出口面——审计链留痕（永久留存 + SIEM 外发）、
//     事件面（bq_event 留存 + SSE 回放）、工单回写 / Jira 建单、告警回推文案、
//     **入站 webhook 留痕**（bq_webhook_event.payload：窗口 7 天 + ListEvents 可查，
//     批次三百七十八登记）。
//   - pii.SurfaceInput：进模型面——记忆事实卡（召回时进 system prompt，
//     runner/assemble.go 把召回块拼进 system）。
//
// # 为什么显式忽略 blocked 信号（行为中性的关键）
//
// 原调用点走的是 pii.Redact（只返回文本，本来就拿不到阻断信号），调用链上也没有
// 「检出即中断」的契约：审计/事件/工单/告警都是留痕与外发通道，把它们改成会
// 中断，等于把一次脱敏升级成一次主链失败。故此处只取处置后的文本，丢弃 blocked
// ——保持原行为。
//
// # 与原调用逐字节等价的条件（本仓当前恒成立）
//
// 本仓只调用 pii.SetEnabled（run.go），面集合与处置策略均取 agent-harness 缺省：
// 三面全开（SurfaceAll）+ 保长打码（mask）。在此前提下：
//
//   - 处置是否发生：Redact（任一面启用即处置）≡ Apply（指定面已启用）——三面全开，
//     四个已登记面都命中；
//   - 处置形态：同一策略（mask）作用于同一组 span → 输出逐字节相同；
//   - blocked：策略为 mask 时恒为 false（block 策略本仓不启用，agent-harness 也
//     只回报信号、不代为抛错）。
//
// 唯一会与之分叉的组合是「某面被显式关闭而其余面仍开」+「按面调用」——本仓无
// SetSurfaces 调用点（面集合不可配），该组合不可达。
func PiiRedact(surface pii.Surface, s string) string {
	out, _ := pii.Apply(surface, s)
	return out
}

// PiiRedactValue 面内 PII 价值面打码（载荷递归下探；结构面同 RedactValue：
// map[string]any / map[string]string / []any / []string，nil 容器原样保留）。
// blocked 信号的处置理由见 PiiRedact。
//
// 入参先经 `redact.NormalizePayload` 归一（kernel v0.42 pii#295）：未登记形状
// （命名 map/slice 类型、结构体、[]byte…）会被 pii 整段红块——审计/工单/告警
// 载荷里嵌套的命名类型（如 `map[string]string` 之外的业务结构）会静默变成
// `"[redacted]"`。归一化只改形状不改值，且让每个字符串真的过一遍规则。
func PiiRedactValue(surface pii.Surface, v any) any {
	out, _ := pii.ApplyValue(surface, redact.NormalizePayload(v))
	return out
}
