# 诊断：模型用裸名调工具 → 该步骤整步失败（工具名形态不一致）（2026-10-30）

## 现象

领域专家（如 `imports/obs-analyst`）运行时，某一步报：

```
[NodeRunError] tool run_readonly_commands not found in toolsNode indexes
```

⇒ **该 agent 步骤整步失败**（不是单次工具调用失败）⇒ 链降级 ⇒ 报告少一环。

## 根因：两处「工具名形态」不一致

| 位置 | 形态 | 说明 |
|---|---|---|
| **暴露名**（模型看到的、也是 Eino 索引的键） | `server.裸名`（如 `ask-ops.run_readonly_commands`） | mcpkit v0.9.0 起 = `Info().Name`；本仓 `internal/engine/runner/tools_plane.go:471` 与 `toolIsRaw()` 均确认 |
| **模型实际请求的名字** | 裸名（`run_readonly_commands`） | 模型从工具描述/上下文/习惯推断出「工具名就是短名」 |

⇒ Eino `ToolNode` 按 `toolCall.Function.Name` 查索引（`compose/tool_node.go:925`）
⇒ 裸名查不到 ⇒ `unknownToolHandler == nil` ⇒ 直接报错。

## 生产实弹（215，rd2 链第 3 步）

同一 agent 连续两次调用同一工具的**不同写法**：

```
imports/obs-analyst -> run_readonly_commands          ← 裸名：失败
imports/obs-analyst -> ask-ops.run_readonly_commands  ← 全名：成功
```

模型**自我纠正**了，但第一步已把步骤打成 failed。扁鹊侧的重试策略还会因
「已执行变更类工具」跳过整步重试 ⇒ 链条缺一环结论。

**影响面**：所有用 MCP 工具、且暴露名带 server 前缀的专家（= mcpkit v0.9.0 之后
的全部 MCP 工具面）。触发概率取决于模型（本次 obs-analyst 触发）。

## Eino 本来就有正解，但 agentrun 不暴露

`compose.ToolsNodeConfig` 提供两个能力：

- `ToolAliases map[string]ToolAliasConfig` —— 给工具声明**备选名**
  （`NameAliases`：模型返回任一别名都解析回规范名，`tool_node.go:520`）；
- `UnknownToolsHandler` —— 幻觉工具兜底（不设则报错）。

但 `agentrun.Config` 只暴露 `Tools []tool.BaseTool`，构造时硬编码：

```go
ToolsNodeConfig: compose.ToolsNodeConfig{Tools: tools},   // agentrun.go:273
```

⇒ 下游**无法注入** ⇒ 只能靠模型自律。

## 已做

向上游提 issue：**oagentkit/agent#36**
（`[agentrun] 暴露 ToolsNodeConfig.ToolAliases / UnknownToolsHandler`）
—— 要求至少暴露 `ToolAliases`（声明式：下游可自行把「裸名」注册为 `server.裸名` 的别名）。

## 候选修法（待定）

### A. 上游暴露 `ToolAliases`（推荐）

纯增量（默认 nil ⇒ 行为不变）。下游在装配工具时把裸名注册为别名 ⇒
两种写法都命中，**不需要模型自我纠正**，也不必重试一轮 LLM。

### B. 本仓侧兜底：生成「别名副本」

在本仓装配层给每个 MCP 工具**额外生成一个裸名暴露的副本**（同一执行体，
`Info().Name` 改写）⇒ 索引里两种形态都有 ⇒ 命中。

代价：
- 工具清单**变长**（每个 MCP 工具 +1）；
- 若副本**带完整描述** ⇒ 上下文成本近乎翻倍（工具描述很长）；
  ⇒ 缓解：副本描述置空（只作兼容入口），主形态保留描述。

### C. 本仓侧兜底：失败后改写调用再试

本仓已有「运行失败 ⇒ 重试」策略（见步骤错误里的「跳过整体重试（防副作用重复）」）
⇒ 可在识别到 `not found in toolsNode indexes` 时，**改写工具名**（加/去 server 前缀）
后重试该步。

代价：多一轮 LLM 调用；且要能安全地改写 tool_call（涉及副作用判定）。

### D. 只改暴露名为裸名

不足：模型仍可能脑补出带前缀名（本次现象就是模型脑补**反方向**）⇒ 不能根治。

## 判据要求（若在本仓做兜底）

断言必须打在**真正被读取的量**上：索引里**两种形态都命中** ⇒ 变体必须
真的能被 Eino 找到，而不是「工具清单里有这个名字」。反向验证：
把别名副本去掉 ⇒ 用例必须变红（否则是假绿）。
