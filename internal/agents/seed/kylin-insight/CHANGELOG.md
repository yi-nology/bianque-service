# CHANGELOG — kylin-insight

## 0.1.3（2026-10-12）

- charts 条款从「可选」升级「分布必配」：按集群/命名空间/种类维度的计数分布（类别≥3）必须配 pie/bar，不得只散文报占比（0.1.2 复测 sess-1012-v87m8md3：11 张表格落地但 charts=NULL，「ClusterIP 14/NodePort 9」仍是散文）；prompt 内给出五型图表字段形态逐字示例（items/series/nodes+edges/events，status 仅 ok|warn|down）。
- executed_steps 纪律：只列专家/链节点 slug，工具名与自造步骤名不入（0.1.2 复测 report_validated 六连 warn 消音）。
- 技能文件与十三工具契约零变更。

## 0.1.2（2026-10-12）

- 呈现规约（215 实弹 sess-1012-nhafcx9a：57 Pod+23 Service 清单落成 4242 字散文墙）：清单/枚举类回答 conclusion 用分组 markdown 表格，数量分布进 charts（pie/bar/line/topo/timeline 形态映射补全），表格已充分表达的小清单不强配图。
- mcp-gateway-usage 增枚举配方：search_k8s_targets 通配探测（query=「-」）→ truncated 分段补查 → scanned 对账；先定分段序列禁参数试错（实弹 25 次调用/20 轮 LLM 的教训），同形态连败两次即换策略。
- 两技能 version 0.1.1；十三工具契约与授权零变更。

## 0.1.1（2026-10-12）

- mcp-gateway-usage 增「目标发现先行」顶层硬纪律：cluster/namespace/UID 真值只能来自 search_k8s_targets/resolve_pod 返回，发现结果未回前不得对下游工具并行抢跑或按环境惯例名臆测（215 实弹：首跑臆造 production/staging-01 废两次调用，靠错误信封自纠回真实集群）。
- 包清单/MCP 编目/README 版本号同步；十三工具契约与授权语义零变更。

## 0.1.0（2026-10-10）

- 首版：一名 Insights 查询诊断专家、MCP Gateway 使用规则与 Insights 诊断两技能。
- 对齐 K8s 实测十三工具，保存工具描述和输入 Schema 快照；显式授权十三项只读工具。
- HTTP MCP 默认禁用，地址由站点覆盖，Bearer 由扁鹊进程环境提供；未安装到在线实例。
- 区分 Server 目标发现与 Querier 诊断/观测，明确查询过滤、清单新鲜度、数据缺口和截断边界。
