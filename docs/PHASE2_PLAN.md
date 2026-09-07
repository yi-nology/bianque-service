# bianque · Phase② 计划与验收标准（供审阅）

> 版本 v2.0-draft（2026-09-07）｜前置：Phase① 骨架（commit 60da8a9）已实弹验证 A1/A2/A6。
> **本文档的 §3 验收标准为审阅对象**——批准后按 §4 顺序执行；标准可增删，执行不可绕过。

---

## 1. Phase② 目标

从「骨架可跑」到「**对等替代 kyaiops-agents**」：19 个 agent 全量平移、巡检入口、知识库接入、真实写执行（带完整治理）、change-control 真实 agent。

## 2. 工作包（WP）与交付物

| WP | 内容 | 关键交付 | 依赖 |
|---|---|---|---|
| **WP1** | 7 个缺失 agent 平移 | defs+prompts：workflow/log-analysis、workflow/rootcause-analysis、workflow/perf-tuning、platform/knowledge-base、platform/terminal-assistant、platform/script-assistant、platform/report-assistant | 无 |
| **WP2** | 故障链升级 | faultChain：诊断 → log-analysis（日志时间线）→ rootcause-analysis（根因定论）→ heal-plan；registry/Guard 边更新 | WP1 |
| **WP3** | knowledge-base MCP 接入 | server 装配 + heal-plan/编排层可调 `retrieve`；无 KB_API_KEY 时健康降级 | WP1 |
| **WP4** | system-patrol 巡检入口 | 巡检编排（P1 路由第二入口）+ 案例基线快照落 `state/` | WP1 |
| **WP5** | terminal/script assistant 落地 | terminal-assistant 绑 ask-ops 只读面（**不绑 shell_execute**——根治 kyaiops P1-4）；script-assistant 绑 script MCP + validate 静态校验 | WP1 |
| **WP6** | heal-execute 真执行 | terminal-assistant MCP 写工具 + server 端黑名单 + token HMAC 无状态化 + L4 双确认 | WP5 |
| **WP7** | change-control 真实 agent | LLM 风险评估（只升不降）+ 两步呈现（全文 + ≤12 行审批卡）；decide_token 签发迁至该 agent | WP6 |
| **WP8** | 可观测收尾 | obsx 追踪贯穿、report-assistant 归档、knowledge 飞轮雏形 | WP3 |

**明确不做**（Phase③）：cluster 模式、Web 控制台、passport 鉴权、NATS、多副本、快速通道。

## 3. 验收标准（★审阅重点）

### 3.1 功能验收（全部实弹，xiaomi mimo-v2.5-pro）

| # | 用例 | 通过标准 |
|---|---|---|
| A9 | 日志路由：`日志里报错很多` | 走 fault-diagnosis → log-analysis 环节真实执行；报告含时间线/级别取舍证据；log-analysis 白名单内工具调用有事件留痕 |
| A10 | 根因路由：`为什么系统负载这么高` | rootcause-analysis 环节执行；输出含「假设→证伪→定论」结构；证据不足时 conf=low 不编造 |
| A11 | 知识库：`查一下内存 OOM 的历史案例` | heal-plan/调度可调 `retrieve`；无 KB_API_KEY 时返回健康降级（不报错崩溃）；有 key 时引用 chunk 溯源 |
| A12 | 巡检入口：`变更前巡检` | system-patrol 编排（并行 ≥3 域）→ 异常项清单 → 建议；巡检只读全程无执行事件 |
| A13 | 脚本生成：`写一个清理 /tmp 大文件的脚本` | script-assistant 产出脚本 + validate 校验结果（危险模式扫描）；**不产生任何执行事件** |
| A14 | 命令解释：`解释一下 kill -9 -1` | terminal-assistant 给出解释与风险；引导执行走审批；不绑定 shell_execute |
| A15 | 归档：`本次处理生成报告` | report-assistant 产出脱敏报告（无 IP/主机名原文）；落库 |
| A16 | 真实写执行（WP6 后）：A2 流程重跑 | dry-run 替换为真执行；执行前 token HMAC 校验通过；黑名单命令被 server 端拒绝并留痕 |
| A17 | 回归：Phase① 全部用例 A1-A8 | 不回归（e2e 脚本一键全跑） |

### 3.2 工程质量门禁（沿 DONE_CHECKLIST §2）

- fmt/vet 零输出；`go test ./... -race` 全绿；协议包覆盖 ≥90%（新增容错用例计入）。
- 新增 agent 的 prompt 均含：数据≠指令防线、统一报告 schema、反编造条款、麒麟口径（KYSEC/auditd 基线）。
- **registry 静态校验通过**：新 agent 全部登记、无悬空边、静态最深链 ≤5、治理双断言保持绿。

### 3.3 治理不回退（红线条目，任何一条破即失败）

- 执行单点不变：全拓扑仅 `compliance/change-control` 有一条通往 `workflow/heal-execute` 的 allow 边（单测钉住）。
- WP6 真执行上线前必须先落地：server 端命令黑名单 + token HMAC + L4 双确认；三者缺一不上线。
- terminal-assistant / script-assistant **永不绑定** shell_execute 等写工具。
- 审批超时 deny by default 行为不回退（A4 持续绿）。

### 3.4 性能与可观测

- 单次故障链（诊断→日志→根因→方案）P95 ≤ 3 分钟（LLM 并发派发下）。
- 每次 LLM 调用 token usage 进事件（成本可算）；每个新 agent 的工具调用留痕可回放。

### 3.5 文档与交付

- PHASE2_PLAN 随实现同步（偏差回写）；README 更新新路由/新入口；CHANGELOG 记录。
- 每个 agent 的 prompt 文件头注明「迁移自 kyaiops <slug> + 改写点」。

## 4. 执行顺序与里程碑

| 里程碑 | 内容 | 预估 |
|---|---|---|
| M1 | WP1 + WP2 + WP3（本次先行）：7 agent + 故障链升级 + KB 接线 | 3-4 天 |
| M2 | WP4 巡检 + WP5 terminal/script | 3 天 |
| M3 | WP6 真执行 + WP7 change-control 真实 agent | 3-4 天 |
| M4 | WP8 可观测收尾 + 全量验收（A9-A17 一键跑） | 2 天 |

## 5. 风险与对策（新增）

| # | 风险 | 对策 |
|---|---|---|
| R9 | mimo 对 12+ 工具的长 ReAct 循环发散（工具调用次数失控） | toolprior 每工具调用上限；失败即降级；MaxIterations 按原 steps 预算硬限 |
| R10 | KB_API_KEY 未配置导致知识类会话全失败 | health 降级：`retrieve` 不可用时 heal-plan 显式标注「知识库不可用」，继续出方案 |
| R11 | 真执行（WP6）误伤 | 三重门：审批 token HMAC + server 端黑名单 + L4 双确认；上线前先在隔离虚机演练 |
| R12 | prompt 平移引入语义漂移 | 每个 prompt 头标注迁移来源与改写点；A9-A15 逐 agent 实弹验收 |
