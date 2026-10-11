# PTC 程序化工具编排 设计档（spec 挂账，批次二百九十二）

状态：**设计已定稿、实施挂账**（deepseek-harness ptc-runtime 对标·方案B批H 的评估
产物）。触发器：通用轨/勘探面出现「多次采集只为一次归并计算」的真实 token 账单，
或 R 路线图（docs/AGENT_OSS_GAP_ROADMAP_20261006.md）排期到 R-PTC。

## 1. 问题与 dsh 参照

诊断会话里一类固定浪费：模型要 5 个面板/主机的同类指标做对比归并，只能发 5 次
工具调用（5 个 ReAct 轮次，每轮全量上下文重发），拿到 5 份原始输出后再自己心算。
dsh 的解法是 PTC（programmatic tool calling）：模型写一段程序，宿主在沙盘里执行，
程序内经 bindings 调用宿主工具，只把**归并后的小结果**带回上下文——N 轮往返塌缩成
1 轮，原始数据不过模型面。

dsh ptc-runtime 的关键契约（packages/ptc-runtime，docs/subsystems/ptc-runtime.md）：

- `PtcRunRequest{program, bindings, cwd, timeoutMs, sandboxPolicy, signal}`；程序作为
  async 函数体执行（顶层 await/return 可用），完成值即结果；
- bindings=按命名空间暴露的宿主函数（工具即绑定）；
- 失败是**结果字段**不是异常（`PtcRunResult.error`，kind 含 abort）——报告失败是
  调用方的事，不是崩溃路径；
- 沙盘事实三元组（mode/denied/enforcement）与程序成败**分开陈述**——程序跑通不
  等于限制都被执行了；
- 执行 provider 是 sandboxed Node（决策档 2026-09-11-sandboxed-node-ptc-runtime）。

## 2. 扁鹊形态（与 dsh 的差异即取舍）

| 维度 | dsh | 扁鹊方案 | 理由 |
|---|---|---|---|
| 运行时 | sandboxed Node 子进程 | **goja 进程内 VM**（纯 Go，零 CGO——本机 CGO_ENABLED=0 纪律天然兼容） | 无 Node 依赖面；bianque-tools 已是单二进制分发，塞 Node 运行时分发成本不成比例 |
| 语言面 | 完整 Node/JS | 保守 JS 子集（goja=ES5.1+部分 ES2017；**无 fetch/无 fs/无 require**） | 能力只来自 bindings——语言面越窄，逃逸面越小 |
| 隔离 | OS 沙盘（bwrap/Seatbelt） | VM 边界+三重预算：墙钟 deadline（vm.Interrupt）+输出字节上限+绑定调用次数上限 | 进程内 VM 没有 OS 级文件/网络可达性，主要风险是失控循环与内存，用中断+上限治理 |
| 工具可达 | 宿主 bindings 全量 | **只暴露该 agent 已被授予的工具**（含 platform 内置），且经**同一条装饰链**（审计门/超时/预算+spill/重复提醒/掩码） | 权限即拓扑的既有原则：程序不放大授予面；变更类工具在程序内逐笔过审批闸（审批义务随调用走，同 dispatch_agent 子面纪律） |
| 结果契约 | 完成值+error 字段 | return 值必须 JSON 可序列化且 ≤ 输出预算（超限走 spill 存档+定位符，read_spill 可取回——批二百八十五闭环直接复用） | 与工具输出治理同一套预算语义，不另造面 |

## 3. 落点与分层（架构红线核对）

- 新包 `internal/engine/ptc`：goja VM 生命周期、bindings 桥、三预算执行器。依赖
  eino tool 接口与 protocol，不依赖 service/repo（engine 层内自治）。
- 内置工具 `run_program`（internal/engine/tools，InferTool 同 read_spill 打法）：
  执行缝组合根注入（AskUserFn 同款）——缝实现持 Runner 的**当次运行工具表**
  （toolsFor 产物），保证「程序内可达=本环节模型可达」恒等式。
- 授予面：agent.yaml platform allow 显式声明（唯一来源纪律）。**试点只授
  platform/generalist 与 platform/explore**（只读工具面专家，变更风险零）；专家面
  扩授在试点数据（token 节省/失败率）出来后再议。
- 观测面：程序原文+归并结果进 tool_call/tool_result 事件（既有载荷截断+spill 语义
  自动生效）；`ptc_run` 明细事件（bindings 调用清单/各预算余量/中断原因）供诊断
  大脑与审计。
- 前端：时间线程序卡（代码折叠+结果），随批二百九十一后续面另批。

## 4. 分阶段

- **P0（本档）**：设计定稿+挂账。
- **P1 试点**：goja 执行器+只读 bindings+generalist/explore 授予+三预算+事件面；
  golden 补「多指标归并」钉测（同题对比：PTC 路径 vs 逐调路径的 llm_usage token 账）。
- **P2（批三百零七已实施）**：变更类工具语义定案——绑定面不滤变更类，逐笔经同一
  装饰链过审批闸；审批等待超墙钟预算=终止+CallLog 留痕（runCtx 断阻塞调用是收刀
  正解：vm.Interrupt 打不断阻塞中的 Go 调用）；语法预检 goja.Compile 先行
  （syntax kind 带行号，不烧预算）；对拍回归门=确定性代理测试（归并结果比逐调
  路径小两个数量级；真 LLM golden 对拍仍随 golden --real 人工面）。script_validate
  联动改判不做：validate.py 面向 shell 脚本，JS 语法预检已内建（goja 即解析器）。
- **P3（挂账）**：控制台程序卡+运行明细。

## 5. 风险与钉档

- **失控循环/内存**：goja 无原生内存上限——deadline 中断（vm.Interrupt）+单次
  bindings 输出累计上限+调用次数上限三闸；中断=结果字段（kind=abort）不是 panic。
- **注入升级面**：程序内 bindings 拿到的是工具**原始输出**（未截断）——与模型直接
  读输出同一信任级（注入嫌疑扫描 ScanInjection 在装饰链上照常生效），不新增面；
  但程序可以把大输出「洗」成小结果绕过 spill 留痕——ptc_run 事件记录 bindings
  调用与返回字节数，账目不缺。
- **模型写码质量**：script-assistant 已有脚本面先例；run_program 描述词强调保守
  子集（无 fetch/require），失败回包带 goja 错误原文（模型可自修，同 NL 草稿自修轮
  模式）。
- **与 dispatch_explore 的边界**：explore=并行**子任务**（各自带模型推理）；PTC=
  单环节内**确定性数据加工**（零额外 LLM 调用）。描述词写清分工，防模型拿
  run_program 干推理活。

## 6. 不做的

- 不做 Node 运行时/OS 沙盘（分发与运维成本，见 §2 取舍）。
- 不做程序持久化复用库（模型每次现写；沉淀走技能面既有通道）。
- P1 不授专家面（试点数据先行）。
