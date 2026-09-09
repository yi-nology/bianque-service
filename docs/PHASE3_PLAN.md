# bianque · Phase③ 计划与验收标准（供审阅）

> 版本 v3.0-draft（2026-09-08）｜前置：Phase② 收官（48d6940，19 节点全拓扑，A1-A16 实弹通过）
> 主题：**生产化**——多副本可运维、团队可使用、知识可沉淀、真机可交付。
> 审阅点：§3 验收标准 与 §5 优先级排序。批准后按 §4 执行。

---

## 1. Phase③ 目标与准入

| 目标 | 从 | 到 |
|---|---|---|
| 部署形态 | 单机 standalone | **cluster 多副本**（PG+Redis+选主+NATS），standalone 继续保留 |
| 使用方式 | API/CLI | **Web 控制台**（会话/审批/巡检报告可视化） |
| 操作者 | 单人 X-Operator 头 | **passport JWT 鉴权**，审批人身份强绑定 |
| 通知 | 轮询/SSE | **IM 审批推送**（octopus）+ 快速通道 |
| 知识 | 静态种子文档 | **知识飞轮**（归档自动入知识库，Milvus 向量可插拔） |
| 执行面 | shell_execute/service_manager | **+file/config/package/system_manager**（逐工具治理评审） |

准入：Phase② 全部验收项保持绿（A1-A16 回归 + 治理红线 4 条）。

## 2. 工作包（WP）

| WP | 内容 | 关键点 |
|---|---|---|
| **WP-C1 集群存储与选主** | PG 主存储切默认（cluster profile）；Redis：timertask RedisBackend（审批超时跨副本）+ distlock；**agentkit worker.LeaderElector 选主**——follower 可写会话（PG 共享），**编排由 leader 轮询待处理会话拉起**（worker 拉起语义）；approval.secret 必填；**凭据去内存化**（token=HMAC(审批行字段)，任何副本可复验——已实现）；**PG 迁移互斥**（advisory lock 或 leader-only migrate，防多副本并发 AutoMigrate 竞态）；审批唤醒改轮询兜底（waiters 进程内通知仅作加速） | 依赖：docker compose（PG+Redis+NATS） |
| **WP-C2 事件外发** | bq_event 双写第三订阅者：NATS JetStream（subject: bianque.session.<id>）；SSE 与 NATS 共存 | 断线重连语义不变 |
| **WP-C3 MCP 集中部署** | MCP server stdio→streamable http 模式（agentkit mcp 双传输已支持，ServerConfig.URL）；副本不再各自起 stdio 子进程；ask-ops/security/terminal/script/knowledge 五 server 容器化交付。⚠️ **MCP server 单实例部署**——terminal-assistant 的 confirm_token store 在进程内存，多副本会失效 | 解耦副本与采集机 |
| **WP-D1 Web 控制台** | Vue3：会话列表/环节树/SSE 进度/审批卡片（含 L4 短语输入框）/巡检报告渲染/知识检索页。**跨副本事件读取**：SSE 改为 PG after-id 轮询（事件已落 PG）+ NATS 订阅加速——进程内 eventbus 不跨副本 | 复用 fuxi_fe 物料与统一响应壳。〔偏差回写 2026-09-08〕实现为 **React18+antd5+@ant-design/x**（fuxi_fe 物料同源，团队既有栈）；知识检索页随 K2 检索 API 一并做 |
| **WP-D2 鉴权** | zeus passport JWT 接入；operator 取自 token claims；审批记录留操作者强身份 | X-Operator 头退役 |
| **WP-N1 通知与快速通道** | octopus 模板推送审批单（企微/钉钉/飞书 webhook）；决策回链 API；快速通道（低风险 5min 超时档，策略可配） | octopus 已有模板引擎。〔偏差回写 2026-09-08〕直连群机器人四通道（wecom/dingtalk/feishu/raw），octopus 网关走 raw 透传、模板渲染 Phase④；决策回链=控制台深链 /console#approval=<id>；快速通道只改超时档，deny by default 不变，缺省关 |
| **WP-K1 知识飞轮** | 会话 succeeded 后 report-assistant 归档自动写入 knowledge/（rag.Rescan 增量）；案例指纹去重；Milvus 后端可插拔（KnowledgeService 换绑，embedding 走 token plan/百炼） | 知识来源脱敏沿用 report 规则 |
| **WP-E1 执行面扩展** | file/config/package/system_manager 四工具开放，每工具：黑名单规则评审 + 治理用例 + 实弹；L4 双确认与其联动验证 | 逐工具灰度，一次一个 |
| **WP-E2 可观测运维** | obsx stage 注入（runner 按 agent slug 标注）；Prometheus 指标（会话/审批/LLM tokens）；日志脱敏中间件 | WP-C1 后做 |

## 3. 验收标准（★审阅重点）

### 3.1 集群（C1/C2/C3）

| # | 用例 | 通过标准 |
|---|---|---|
| C-1 | 双副本起 cluster 模式 | 选主收敛：follower 可受理会话创建（写 PG），**编排由 leader 轮询拉起**；follower 健康检查正常 |
| C-2 | leader 故障转移 | kill leader 后 ≤15s follower 接管；**进行中的审批单不丢失**（PG 持久态+Redis 超时任务接管） |
| C-3 | 审批超时跨副本 | 副本 A 提交审批 → 副本 B 的 timertask 到期撤销 → expired 语义与单机一致 |
| C-4 | HMAC 跨副本 | 副本 A 批准后，**副本 B 上 AwaitDecision 返回的 token 与 RealRun 核销通过**（HMAC 从审批行推导，无副本内存依赖）；篡改 token 两副本均拒 |
| C-5 | NATS 事件外发 | bq_event 全量镜像到 NATS；外部订阅者收到的顺序与事件 ID 单调一致 |
| C-6 | MCP HTTP 化 | 五 server 以 streamable http 部署；bianque 三副本共享；采集/执行行为与 stdio 等价（对照用例） |

### 3.2 控制台与鉴权（D1/D2）

| # | 用例 | 通过标准 |
|---|---|---|
| D-1 | 控制台审批闭环 | Web 上批准/驳回/二次确认短语（L4 输入框）与 API 行为一致；审批卡片显示风险等级与回退 |
| D-2 | JWT 鉴权 | 无 token 401；operator 取自 JWT claims；审计事件记录操作者身份 |
| D-3 | SSE 可视化 | 会话进度实时渲染；断线重连按 Event.ID 续传不丢事件 |

### 3.3 通知与知识（N1/K1）

| # | 用例 | 通过标准 |
|---|---|---|
| N-1 | 审批 IM 推送 | L2+ 审批单 5s 内推送 IM 卡片（含风险/回退/决策链接）；决策后卡片状态更新 |
| N-2 | 快速通道 | LOW 风险 5min 档超时语义正确；配置关闭时行为与 Phase② 一致 |
| K-1 | 知识飞轮 | 会话归档 → knowledge/ 增量文件 → Rescan 后可检索到本案例；重复案例指纹去重 |
| K-2 | Milvus 可插拔 | KnowledgeService 切 Milvus 后检索语义不回退（对照用例集）；Local 仍为兜底 |

### 3.4 执行面扩展（E1/E2）

| # | 用例 | 通过标准 |
|---|---|---|
| E-1 | 逐工具灰度 | 每个新工具上线前置：黑名单规则评审文档 + 治理用例 + 实弹记录；四工具分四次合入 |
| E-2 | stage 贯穿 | usage/trace 日志 stage 字段 = agent slug（非空）；Prometheus 指标可抓取 |
| E-3 | 真机交付 | 麒麟目标机 standalone（systemd unit + 单文件）部署验收：A1/A12/A16 三用例 + 资源门槛 |

### 3.5 回归红线（不回退即通过）

Phase② 全部红线继续有效：执行单点边、审批 token 一次性、超时 deny by default、巡检零执行、注入零执行、L4 双确认短语。集群化**不得**引入"绕过审批的新路径"。

## 4. 里程碑与顺序

| 里程碑 | 工作包 | 预估 | 前置 |
|---|---|---|---|
| **M1 集群底座** | C1 + C2 + C3 | 2 周 | docker compose 环境 |
| **M2 使用面** | D1 + D2 + N1 | 2-3 周 | M1（审批跨副本） |
| **M3 智能与执行** | K1 + E1（四工具灰度） | 2 周 | M1 |
| **M4 收官** | E2 + 真机交付验收 | 1 周 | 全部 |

合计约 7-8 周（单人）。WP 间无强耦合的可并行（D1 控制台与 K1 知识飞轮可交叉）。

## 5. 优先级建议（★审阅重点）

默认顺序 **C1 → C2 → C3 → D2 → N1 → D1 → K1 → E1 → E2 → 真机**：
- 集群底座先行（决定后续一切测试形态）；
- **D2 鉴权早于 D1 控制台**（避免给裸 API 先做 UI 再返工）；
- **E1 执行面扩展放最后**——它是唯一"扩大爆炸半径"的工作包，等集群可观测完善后再灰度。

可选调整：若近期有真机交付压力，可把"真机 standalone 部署验收"（E3 的部署部分，不含 E1）从 M4 提前到 M1 之后——standalone 形态不依赖集群，随时可交付。

## 6. 风险与对策

| # | 风险 | 对策 |
|---|---|---|
| R1 | 选主脑裂（双 leader 同时编排） | distlock + 会话表 leader 字段双保险；HandleTask 入口二次校验 |
| R2 | NATS 增加运维面 | NATS 可选配置；不启用时事件仅 PG+SSE（行为与 Phase② 一致） |
| R3 | 控制台范围蔓延 | D1 只做三页（会话/审批/知识），图表与报表进 Phase④ |
| R4 | 新工具治理不足 | E1 每工具独立 PR + 黑名单评审文档 + 实弹记录，缺一不合入 |
| R5 | Milvus 运维成本 | K1 默认 Local；Milvus 仅在案例量 >500 时启用（docker compose 已备） |

---

## 7. 实现偏差与实弹回写（持续更新）

| 日期 | 项 | 回写内容 |
|---|---|---|
| 2026-09-08 | WP-D1 | 技术栈落地为 React18+antd5+@ant-design/x（fuxi_fe 物料同源）；知识检索页随 K2 检索 API 一并做 |
| 2026-09-08 | WP-N1 | 直连群机器人四通道（wecom/dingtalk/feishu/raw），octopus 走 raw 透传、模板渲染 Phase④；决策回链=控制台深链；快速通道只改超时档、缺省关 |
| 2026-09-08 | 实弹回归 | 真实 LLM 端到端 4 轮暴露并修复：①审批中断恢复缺口 → `RecoverApproved` 周期扫描（approved 未核销重入 / 终态搁浅 deny by default 收敛，§3.1 红线不回退）；②plan steps 契约错位（行动指南 JSON 假成功）→ Validate critical + RealRun fail-fast + heal-plan prompt 三层收紧；③协议容错补口（decision 自造枚举归一、结构位全角标点、对象形态字符串字段扁平化）；④存量 bug：`SetSessionFinalReport` 硬写 succeeded 使失败会话标成成功——已改只写报告。验收标准不新增，以上均为既有验收项的实现修正 |
| 2026-09-08 | WP-E2 | obsx stage + `/metrics`（会话/审批/LLM tokens，事件订阅驱动零侵入）+ logredact 日志脱敏落地；Prometheus 抓取与指标命名以 `internal/metrics` 为准 |
| 2026-09-08 | WP-E1 | 四工具灰度②③④⑤均为"治理就绪"形态（评审文档+宿主侧灾难黑名单+用例齐）；实弹绑定需 kyaiops-tools 侧 `_safety_gate` 分级落地与麒麟机复验（E-1 验收的实弹记录部分） |
| 2026-09-08 | API 层（IDL→biz） | 手写 `internal/handlers` 退役：IDL hz 全量生成 `biz/` 三层（`make idl-gen`，hz update 增量——router/model 生成物，handler 方法体手写填肉不覆盖，统一信封与依赖注入在手写 common.go/views.go）；契约漂移测试随迁 `biz/handler/handlers`；IDL 契约回填（StepView.report、ApprovalView 审批卡片消费面 7 字段、SSE after 游标入契约）；错误语义统一 ekit BizError（404/400/409 按中间件 HTTPCode 直落）；`/metrics` 指标注册切 ekit metrics.Registry（与中间件 HTTP 指标同源）；hz 绑定要求 POST 显式 JSON Content-Type（e2e 与 README 示例已补） |
| 2026-09-08/09 | 正确性与工程化整改 | 审查发现项全修：会话双跑竞态（Create 落 PendingInput+dispatcher 唯一拉起+迁移必查）；operator 改取 JWT sub（D-2 真验收）；真执行 120s 超时；HandleTask recover→失败收敛；statemachine 转移表硬接线；RecoverInterrupted（running 事件静默收敛，deny by default）；会话取消 API（IDL 新增，含协作式取消与 WithCancelCause 区分停机）；事件发布点同步落库取 bq_event 主键（SSE 游标唯一单调空间，多副本成立）+ SSE 先订阅后回放+PG 轮询兜底；输入校验（input/entry/host 白名单）；密钥 BQ_* env 覆盖；golangci-lint+coverage 阈值门禁+Gitea CI；scriptvalidate python 通道修复与危险扫描收紧；ekit replace 撤除（agentkit replace 待其打标后撤）。e2e 扩至 24 用例组 33 断言全绿，详见 CHANGELOG 同日条目 |
| 2026-09-08 | 实弹回归② | shell_execute"假成功"口子：远端不可达时执行器仍返回文本（success=false, HOST_UNREACHABLE）→ RealRun 以结构化结果（success/exit_code）为准，解析不出 `success` 键即按失败收口，失败留 `execution_error` 事件；SSE 事件序号跨重启以 bq_event 自增水位播种（`eventbus.NewWithSeq`），旧 after 游标不再吞掉重启后的实时事件；过程可观测增强：reasoning 事件 + tool_call 参数（200→500）/ tool_result（200→2000）截断放宽 |
