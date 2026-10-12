# CHANGELOG — kylin-insight

## 0.1.1（2026-10-12）

- mcp-gateway-usage 增「目标发现先行」顶层硬纪律：cluster/namespace/UID 真值只能来自 search_k8s_targets/resolve_pod 返回，发现结果未回前不得对下游工具并行抢跑或按环境惯例名臆测（215 实弹：首跑臆造 production/staging-01 废两次调用，靠错误信封自纠回真实集群）。
- 包清单/MCP 编目/README 版本号同步；十三工具契约与授权语义零变更。

## 0.1.0（2026-10-10）

- 首版：一名 Insights 查询诊断专家、MCP Gateway 使用规则与 Insights 诊断两技能。
- 对齐 K8s 实测十三工具，保存工具描述和输入 Schema 快照；显式授权十三项只读工具。
- HTTP MCP 默认禁用，地址由站点覆盖，Bearer 由扁鹊进程环境提供；未安装到在线实例。
- 区分 Server 目标发现与 Querier 诊断/观测，明确查询过滤、清单新鲜度、数据缺口和截断边界。
