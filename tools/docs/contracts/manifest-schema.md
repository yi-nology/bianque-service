# 契约：工具治理清单 YAML（Manifest Schema）

权威源：本文件 + `bianque-tools manifest <server>` 输出。消费端：bianque 治理层（agentkit `pack.LoadToolManifests`，`_shared/mcp/*.yaml` 基线 + 包 `mcp/*.yaml` 覆盖；`declared_tools` 对账）。

改动 schema 前必须先改本文档并同步 agentkit `pack.ToolManifest`（`agentkit/pack/pack.go`）。

## Schema（对齐 agentkit `pack.ToolManifest`）

```yaml
name: ask-ops            # server 名（= 文件名 <server>.yaml 的 <server>；= bianque conf mcp.servers 键）
version: 0.1.0           # 工具面版本（= 工具 _API_VERSION；bianque 校验 min_version 时比较）
description: <一句话描述>
tools:
  - name: get_performance_snapshot   # 工具名（= MCP tools/list 的 name，逐字）
    desc: <工具描述，= docstring/描述首行原文>
```

## 语义钉点

- `tools[].name` 与实际注册面**必须同源**（bianque-tools 由 `serverkit.Tools()` 注册表快照生成，勿手写）——治理对账（`undeclared_tools` 灰标）依赖两者一致。
- `desc` 是给治理面/人工审阅的描述，不进 wire；wire 上的工具描述以 MCP `tools/list` 为准。
- 包间同名规则（整文件替换基线、字典序生效）由 bianque/agentkit 侧定义，本契约只管单文件 schema。
