# 四工具实弹绑定 · 现状定案与残余拍板点（P0 遗留收口）

- 日期：2026-10-11
- 关联挂账：bianque-pending.md P0「四工具实弹绑定」（2026-09-16 起挂）
- 结论：**挂账所述形态已被架构分化吸收，转「计划结构化」触发条件件**；变更执行单点
  红线不因绑定破口（判定见下）。

## 现状核实（2026-10-11）

| 面 | 实况 | 锚点 |
|---|---|---|
| 四工具治理 | **就绪**：terminalx MCP server 注册 file/config/package/system_manager，SafetyGate 分级+confirm_token+配置备份+审计留痕 | tools/servers/terminalx/handlers.go:233-359 |
| RealRun 主路径 | 仍是 shell_execute——**计划形态决定**：plan.Recommendation.Steps 是命令字符串序列，结构化工具无法消费任意命令串 | internal/engine/executors/realrun.go:105-175 |
| 变更安全面 | 已被**受审变更通道**承接（批94/95）：run_approved_command 唯一通道+编目风险分级+审批门+执行凭据逐字绑定 | internal/engine/scheduler/approved_exec.go:1-38 |
| 专家授予面 | 四工具未授予任何专家（seed 零命中）；terminal-assistant 专家是命令解释类（三条只读 inventory） | internal/agents/seed/_shared/terminal-assistant.yaml |
| RealRun 受审形态 | 同一 RealRun 通道已承载 shell_execute 与受审变更两形态 | realrun.go:100 注记 |

## 判定

9-16 的「四工具绑定」诉求分化为两半：

1. **变更执行的安全面**——已被受审变更通道以更强形态承接（带审批门与凭据绑定，比
   terminalx 自带 confirm_token 多一层平台 L4 双确认）。把四工具再绑给专家面开变更
   通路=在受审通道之外开第二执行出口，**触「执行单点边」红线**——不做。
2. **结构化管理操作面**（模型调 file_manager 而非拼 shell，借工具级备份/分级）——
   价值真实但依赖**计划步骤结构化**（tool+action+params 形态），现计划是字符串序列
   （LLM 输出 recommendation.steps 文本），路由无从谈起。

## 残余拍板点（触发=计划步骤结构化立项）

计划协议从 `steps: []string` 演进为结构化步骤（tool/action/params）时一并评估：
RealRun 结构化步骤路由到四工具（经同一条审计/审批装饰链），shell 字符串步骤保留
shell_execute 形态。届时验收=四工具分级实弹+目标机复验（现网络面阻断）。
