# 请求压力计取 usage 锚定保守形

- 日期：2026-10-11（批次二百八十七）
- 状态：已实施·带挂账
- 对标：deepseek-harness token-meter（provider usage 真值锚定 baseline + 表面按同一
  路由重定价出带符号 surfaceDelta + 逐节点定价）

## 背景

扁鹊 token 面只有 EstimateTokens 启发式（CJK 感知字符估算），且只服务压缩面 2200
阈值判定；llm_usage 事件记账了 provider 真值（prompt_tokens 等）却从不回流任何压力
判定——「上一次请求实际多大」这一最硬的证据闲置。且无上下文窗口口径：压力没有分母，
「快满了」无从谈起。

## 选项

1. **全量 dsh 形**：逐表面节点定价+锚定重定价 delta+按路由 image 定价。否——需要
   请求信封规范化比对（canonical request envelope）与逐事件节点价格表，扁鹊的事件面
   没有「表面节点」概念（段装配是一次性字符串），硬造对齐层成本远超收益。
2. **纯启发式+窗口占比**：给现有估算加分母。否——工具 schema/系统段不在 segs 计量
   内，纯启发式系统性低估；且放着 usage 真值不用。
3. **双基线取大（选定）**：锚定基线=会话最新 llm_usage 的 prompt_tokens（真值=压力
   实证下限）；启发式基线=当前装配段总字符×2/3（EstTokensCJK 的 CJK 主导比率倒推）；
   读数取两者较大，baseline 字段标明主导方。

## 决定

选 3。消费面两处：①context_composition 事件扩四字段（pressure_tokens/
pressure_baseline/window_tokens/window_pct）；②高水位（≥85%）双动作——
context_pressure warn 事件显形+压缩面预折叠闸（材料过 200 token 下限才折，防空折；
只信 usage 锚不信启发式，防字符估算把冷会话判热）。窗口口径 conf
scheduler.context_window_tokens（0=缺省 128000，负=压力面整体关）。

## 理由

「取大」的语义各自兜底：锚定捕捉「表面缩小但真实请求仍大」（schema/系统段盲区），
启发式捕捉「本轮表面已超上次真值」（锚尚未刷新）。预折叠闸只信真值是 deny-by-
default 的镜像：观测面（事件字段）可以粗，触发动作（烧 LLM 折叠）的证据必须硬。

## 后果与拆除条件

- **挂账（触发器=选模多窗口混用成为实态）**：窗口是平台级单值，会话选模档案各模型
  窗口不同——v1 按在用最小窗口设保守值；随 provider 面元数据化（模型档案带
  context_window）改为按解析后的实际路由取窗口，pressure.go 的 window 读取点单源
  可换。
- 启发式 ×2/3 比率对 ASCII 重负载会话（英文日志为主）偏高估：压力读数偏保守方向，
  可接受；若构成条前端（批二百九十一）透出后用户反馈虚高，再按段内容采样校准。
- context_pressure 事件每热环节一条不去重：热会话多环节会连发——每条都是该环节真实
  读数，去重需要会话级状态位，观测价值不抵复杂度；若告警面（ALERT_RULES）接入后
  嫌噪，在告警规则侧做窗口聚合而非事件侧去重。
