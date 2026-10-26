---
name: kylin-insight-diagnosis
description: Kylin Insights 十三工具支持的业务查询与证据诊断：目标消歧、Service 候选后端定位、指标趋势、Pod 应用与网络分诊、异常请求与 Trace 下钻、同伴比较和规则结论复核；区分事实、根因候选、数据缺口及无法证明的归属。
mode: on_demand
version: 0.1.2
maturity: experimental
requires_mcp:
  - server: kylin-insight
    tools: [search_k8s_targets, get_service_backends, resolve_pod, get_pod_runtime_status, get_pod_network_summary, get_pod_application_summary, get_abnormal_requests, trace_request, compare_pod_with_peers, diagnose_pod, query_metrics, search_traces, get_trace]
---

## 触发条件

用户明确要求使用 Kylin Insights 查询服务/Pod、分析错误率或延迟、检查应用/网络证据、追踪慢请求、比较副本或解释已有诊断。仅问资源清单就只答清单，不自动扩展全量诊断。平台自身部署故障、K8s 控制面实时排障和任何变更执行归对应运维领域。

## 数据来源

十三工具均经 kylin-insight MCP server 调用；参数和响应约束应用 mcp-gateway-usage。目标资源来自 Server 资源清单，Pod 诊断和指标/Trace 来自 Querier。Agent 只消费已有查询与诊断能力，不直接访问数据库，不重写规则引擎。

## 方法论（固定顺序）

1. **明确问题与范围**：提取用户要查询还是诊断、目标身份、现象和时间窗。未知身份先发现；缺失且工具不能查明的关键信息一次列出请用户补充。明确名称语义是 K8s Service、Pod 还是 Trace 服务，不因同名自动合并。
2. **发现与消歧**：只有模糊名称时 search_k8s_targets；多个候选按 cluster/namespace/kind/name/UID 列出让用户选择。K8s Service 问题先 get_service_backends 获取同范围 selector 候选；无 selector、ExternalName、扫描截断等只报告映射限制，不能推断无后端。指定 Pod 则 resolve_pod，确认唯一 UID 后进入证据采集。后端候选多时根据用户范围和已见异常选择有限目标，注明未覆盖副本，禁止无界逐 Pod 扇出。
3. **按问题选择最小路径**：
   - 资源查询：search_k8s_targets/get_service_backends，回答身份和候选关系即可。
   - 指标趋势：query_metrics，按症状选请求速率、错误率或 P95；同一窗口和单位展示趋势，不额外传 cluster。指标标签不能唯一证明目标归属时先声明限制。
   - Pod 综合诊断：目标确认后 diagnose_pod，先读规则结论、证据、排除项和缺口；已有信息足够则收口，不自动重复全部摘要。
   - 明确应用/网络问题，或综合诊断留有待解问题：get_pod_application_summary/get_pod_network_summary 针对性采集；必要时 get_pod_runtime_status 仅补清单 phase。保留客户端/服务端角色、入口/出口方向与时间窗口径。
4. **异常下钻**：应用错误或时延异常需要具体请求时 get_abnormal_requests，样本不可当全部请求。**缺省 15 分钟窗口返回 0 条样本时，不得直接以「无样本」收口——必须先扩窗复采**（start_time/end_time 成对，1h→6h→24h 上限逐级放宽；低流量服务 15 分钟窗样本为 0 是常态，2026-10-13 实弹：RPS≈0.5 的服务两副本 15 分钟窗 slow 样本均 0 条）；扩窗后仍 0 条才是有效缺口，进 needs_followup 并注明已试窗口口径。样本有 trace_id 可用 trace_request 看最近 15 分钟摘要，或 get_trace 看详细 Span；需要历史范围优先 get_trace 并成对传时间。没有 trace_id 时列明缺口，不能伪造链路。按 Trace 服务搜索用 search_traces，0 命中时先放宽过滤复采一次（去 min_duration，再扩时间窗）以区分「过滤过严」与「该源无数据」；仍 0 命中则如实报告链路源缺口（可能是目标服务未接入 Trace 上报），不猜同名资源。search_traces 无集群/命名空间过滤，跨范围证据不能直接归给已选 Pod。get_trace 的截断、缺 parent 或脱敏字段限制完整因果判断，不编造节点和边。
5. **比较影响范围**：怀疑单副本、节点或全局差异时 compare_pod_with_peers；比较同一指标、时间和有效基线。无同伴或无基线不能得出“仅一个实例异常”。多个独立证据方向一致才增强候选可信度，不把共同出现自动当因果。
6. **归因与收口**：区分已确认事实、根因候选、排除项、未知项。应用错误/慢 Endpoint 支持应用层异常；TCP 建连失败、重传、RTT 等支持网络异常；Trace 下游耗时和错误位置支持依赖候选，但不自动认定服务方责任。说明替代解释与下一条能区分解释的证据；证据足够就结束，不强制调用十三工具。

## 判读基准

- 清单 phase、selector 候选和 Ready 实时状态不同；本工具面不覆盖 OOMKilled/CrashLoopBackOff/探针/Ready 控制面诊断。用户问这些时列缺失证据，转相应领域，不用 phase 或 diagnose_pod 的 scope 冒充覆盖。
- 空观测、not_found、部分数据、后端错误分开；healthy 只表示已取得证据范围内，完整健康需要检查数据覆盖。unknown/freshness_unavailable 保留，不强称“当前实时”。
- 网络 RTT 是往返耗时，应用 RRT 是响应耗时；错误率、P95、计数和比率各按返回单位展示，不猜倍率。指标标签和 Tempo service_tag 对真实数据源的映射需要核验，发现工具自带待核验说明时如实转述。
- Trace service.name 与 K8s Service 关系须额外证据证明。链路包含慢 Span 只说明相关耗时；关键路径不把并行 Span 时长直接相加。
- 同伴差异不直接证明节点故障；后端规则 confidence 不表示概率；生成的查询表达式和数据缺口保留供核对，不替用户修改过滤范围。

## 输出要求

通过专家统一 JSON 报告输出：结论先行，明确目标身份、实际时间范围、已确认事实和根因候选；evidence 每项可定位到工具及返回字段，引用具体数值和单位；缺口、截断、新鲜度及未验证的归属进入 needs_followup。清单回答不冒充诊断，呈现用分组 markdown 表格而非散文逐项罗列，数量分布优先进 charts（pie/bar，只用真实计数）；趋势图标明窗口与样本口径，拓扑只画有证据的边。所有修改资源、重启或配置建议须经平台审批，本技能只读取、分析与建议。
