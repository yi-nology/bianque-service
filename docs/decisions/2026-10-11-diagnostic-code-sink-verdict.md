# 诊断码协议下沉 agentkit · 复判据定案（维持不下沉）

- 日期：2026-10-11
- 关联挂账：bianque-pending.md「诊断码下沉 agentkit（复制判据再评）」（批次五十三挂账，
  2026-10-11 挂账清偿轮批三百零八复核）
- 结论：**维持不下沉**（与「收尾竞态守卫下沉 agentkit」同判同源：单一实现不满足复制判据）

## 复判据核实（2026-10-11 实况）

判据（批次十七确立）：跨仓下沉要求**两个及以上独立消费面**同一协议形态并存在真实
漂移风险；否则下沉=把产品专属协议塞进共享库的过早通用化。

| 核实点 | 实况 | 锚点 |
|---|---|---|
| 协议实现数 | 唯一：bianque `internal/agents/loadoutcome.go`（Diagnostic 诊断码/LoadOutcome 组件流） | internal/agents/loadoutcome.go:26-47 |
| 消费链 | service/engine 单仓消费（校验告警统一落 DiagContractWarning） | 同上注释；service/engine 导入面 |
| agentkit 侧同形态面 | **零**：pack（布局/清单契约）、skill.Library、mcp 扫描全部裸 error 返回，无结构化诊断面 | agentkit pack/pack.go 头注释；grep 诊断/Warn/Diagnostic 零命中 |
| 潜在第二实现 | hub validator/pack-lint 均在本仓 cmd 侧同 repo，非独立仓消费 | cmd/bq-markettool |

## 判定

复制判据不满足：协议只有一个产品面、agentkit 侧无并行形态可归一。下沉既无归一收益，
又把产品语义（诊断码表、DiagContractWarning 落点）外移进共享库，违背既定原则。

## 重启条件（再评触发器）

agentkit 侧出现**独立的打包装载面**且需要结构化加载诊断时（如基于 agentkit/pack 的
standalone hub validator/CLI 在 agentkit 仓重建装载诊断形态）——那时协议有第二实现，
复制判据满足，再启下沉评审（届时顺带把诊断码表随迁）。
