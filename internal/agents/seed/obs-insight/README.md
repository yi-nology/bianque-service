# kylin-insight — Kylin Insights 查询与诊断包（v0.1.3）

让扁鹊通过独立 MCP Gateway 消费 Insights 查询和诊断能力。一包内分两类职责：mcp-gateway-usage 负责调用规则，kylin-insight-diagnosis 负责业务方法；专家将二者组合。无 Gateway/Querier/Server 程序代码，不复制后端引擎。

## 构成

- pack.yaml：包清单，提供 imports/kylin-insight-analyst 和两技能。
- mcp/kylin-insight.yaml：十三工具编目，HTTP 连接定义，默认 enabled:false。
- kylin-insight-analyst/：agent.yaml 授权与路由，prompt.md 统一报告及职责边界。
- skills/mcp-gateway-usage/：调用规则及 references/tools.json 实测工具 Schema。
- skills/kylin-insight-diagnosis/：目标发现、趋势、分诊、链路下钻和证据判读。

## 最新十三工具

| 能力 | 工具 | 后端 |
| --- | --- | --- |
| 目标发现 | search_k8s_targets、get_service_backends | Server |
| Pod 身份与摘要 | resolve_pod、get_pod_runtime_status、get_pod_network_summary、get_pod_application_summary | Querier |
| 请求与比较 | get_abnormal_requests、trace_request、compare_pod_with_peers | Querier |
| 复合诊断 | diagnose_pod | Querier |
| 指标与链路 | query_metrics、search_traces、get_trace | Querier |

13 项以 2026-10-10 K8s tools/list 捕获为依据，不使用旧八工具清单。Server/Querier 是并列下游，目标发现并非先经过 Querier 再到 Server。

## 安装与激活（站点操作）

1. 从内网 hub 安装：`bianque markettool install kylin-insight --url <内部仓路径>`；或在控制台“安装 bundle”上传整个包目录的 ZIP。ZIP 保留 kylin-insight/ 根目录，内含 pack.yaml，不包裹整个仓库。页面安装器对 ZIP 的具体兼容性尚待在线实例验证。
2. 在扁鹊服务器上核查到 Gateway 的网络，再设置同名 mcp.servers.kylin-insight。包默认 URL 是结构参考用的本机地址，**在线扁鹊不能用它访问你电脑**。站点须覆盖为可达的 Gateway HTTP /mcp 地址；内网入口以环境映射检查记录为准，集群内入口须确认同集群和 DNS。
3. 由部署管理员向**扁鹊服务进程**安全提供 KYLIN_INSIGHTS_MCP_TOKEN；它是 Gateway Bearer 凭证，非 GitLab PAT 或模型密钥。HTTP 模式不使用 credentials 引用，控制台凭证绑定不能假定会自动覆盖 HTTP 请求头。
4. 服务定义/环境变更按平台部署机制加载；运行时再于治理面激活 server。包内 agent.yaml 已授权同名 server 的十三工具；自建专家需另外授予。
5. 验证连接与运行时工具清单，然后选本专家发起一次明确目标的只读查询。安装成功、连接成功、业务查询成功、完整诊断验证是不同验收层级。

站点覆盖示意（只使用占位地址和环境变量）：

```yaml
mcp:
  servers:
    kylin-insight:
      enabled: true
      url: https://gateway.example.com/mcp
      headers:
        Authorization: "Bearer ${KYLIN_INSIGHTS_MCP_TOKEN}"
```

上例为参照现有 Argus 声明的配置形状；配置版本、tool_timeout、环境展开和热加载方式须由当前扁鹊部署文档确认。综合诊断预算须覆盖后端实际耗时；不要把包 definition.timeout 当作可无限延长的工具执行预算。

## 边界与验收

- 所有工具只读；不新增写工具，不直连存储，不修改线上平台。修复建议走既有审批。
- query_metrics 不支持 cluster；search_traces 不支持 cluster/namespace。不能凭这些结果证明集群归属。
- 资源清单不代表实时 Ready 后端；phase 不提供 OOM、重启或探针证据。无数据、截断和缺口均须报告。
- 快照保留 query_metrics/search_traces 的真实映射待核验提示；十三工具可发现不等于十三项业务调用均完成验收。
- 已验证：K8s Gateway 服务健康、未鉴权 401、initialize/tools/list 成功以及 resolve_pod 返回真实资源。
- 待验证：扁鹊服务器网络、鉴权环境注入、bundle 安装/激活、统一报告兼容及其余十二工具业务场景。

建议会话：明确集群/命名空间的 Pod 查询；服务多候选消歧；无数据、部分结果及后端不可用；趋势查询过滤边界；历史 Trace 下钻与截断。验收必须看工具实际返回，不能只看 Agent 自述“查询成功”。
