# CHANGELOG — kylin-insight

## 0.1.4（2026-10-13）

- 诊断收口增强（215 实弹 sess-1013-5r2j4jwd：报告质量一流但根因未闭合——15 分钟窗 slow 样本 0 条即收口，扩窗建议只写进了拍板点）：kylin-insight-diagnosis 异常下钻增「扩窗复采」硬规——缺省窗 0 样本必须 1h→6h→24h 逐级扩窗复采后才许下「无样本」结论（低流量服务 RPS≈0.5，15 分钟窗 0 样本是常态）；search_traces 0 命中先放宽过滤（去 min_duration→扩窗）复采一次，区分「过滤过严」与「该源无数据/未接入上报」。
- mcp-gateway-usage 两条实弹纪律：①compare_pod_with_peers 的 metrics 是字符串数组（逐字示例 `["rrt","rtt"]`），传字符串被 Schema 直接拒（实弹两轮运行各废一次调用）；②「标识符逐字照抄」硬纪律——pod_uid/service_uid/trace_id 从最近返回逐字符照抄禁凭记忆重敲（实弹 UID 中段漏抄两字符→「Pod 已消失」误报+三次废调用），not_found 先核对标识符完整性再下资源状态结论。
- 两技能 version 0.1.2；十三工具契约与授权零变更。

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
