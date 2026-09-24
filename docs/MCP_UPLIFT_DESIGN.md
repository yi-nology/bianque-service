# MCP 面改进设计——对标 ZCode（提案待拍板）

> 状态：**提案待拍板**（2026-09-24 勘探成文）。本文盘 bianque MCP 面现状，对标
> ZCode 源码（本机 `~/my_project/ZCode-ref`，TS monorepo）的 MCP 服务器设计，给
> 分批改进方案与决策点；**未拍板不动代码**。证据两路并行勘探（ZCode 源码 + 本仓
> 现状），三处承重结论（双重观察包装 / 工具列表无缓存 / InvokeTool 装饰缺口）经
> 主会话亲读源码复核实锤。

## 1. bianque MCP 面现状（file:line）

| 能力 | 现状 | 位置 |
|---|---|---|
| client 内核 | agentkit/mcp：池 lazy 建连+缓存、env 白名单（绝不继承 os.Environ）、调用期自愈（传输死→redial→重试一次）、租约探活+闲置回收 | lacus/agentkit/mcp/pool.go:45-175、selfheal.go:26-72、lease.go:28-110 |
| 宿主装配 | BuildServerConfig（command/url 互斥、CWD `sh -c` 包装、headers `$ENV` 展开、凭证引用 fail-fast→credStager） | internal/mcpclient/assemble.go:22-59、run.go:189-259 |
| url 串行 | per-server 信号量全局排队（k8sgpt 上游并发崩溃前科，一刀切） | internal/mcpclient/serial.go:14-42 |
| 采集装饰链 | WrapErrorAsObservation→url 串行→IdentityGate→Timeout(2m)→AuditGate→OutputBudget(64K spill) | internal/engine/runner/runner.go:499-532 |
| 直调两路 | 编排面 InvokeTool（禁用检查+串行+超时+审计门）；自检面 invokeMCPTool（裸调无审计，有意保留） | runner.go:620-663、service/host_svc.go:56-79 |
| 平台授予 | `BuiltinServerName="platform"` 保留名 + builtinRegistry 三工具；yaml 授予零使用 | internal/agents/registry.go:40、run.go:385-408 |
| 包声明 MCP | `<pack>/mcp/<server>.yaml` 缺省硬关，conf 同名**整条覆盖**；运行时启停 bq_mcp_toggle 与 conf 取与 | internal/agents/mcpdecl.go:64-131、model/models.go:167-177 |
| tools/ 子仓 | catalog 9 Spec（README 自述 8/42 漂移）；serverkit stdio 纯净 stdout；terminalx 服务端黑名单+确认令牌+JSONL 审计 | tools/catalog/catalog.go:46-127、tools/serverkit/serverkit.go、tools/servers/terminalx/safety_rules.go |
| 健康面 | /health 二元聚合（mcp-tools selfcheck 子进程 / mcp-url 全量 tools/list 实测），TTL 1min，无 per-server 状态序列 | run.go:752-790、mcpclient/selfcheck_health.go:26-177 |
| 观测 | 审计事件 operation_audited + 池级 mcp_pool_error；无 per-tool Prometheus 面；isError 降级 agentkit/bianque 双实现 | scheduler/scheduler.go:258-266、mcpclient/observe.go:39-56（自注「待摘」） |
| 输出预算 | 单一全局 64KB 字节截断+落盘 spill，仅 toolsFor 路径生效 | runner/output.go:21-77 |
| 超时 | 全局 tool_timeout 2m + per-server timeout；连接与调用不分层，ping 无独立预算 | conf/config.go:152-172 |
| 远程鉴权 | url 模式静态 headers+`$ENV`；无 OAuth（docs/MCP_REMOTE.md 明示不覆盖） | assemble.go:33-41 |

## 2. ZCode MCP 设计事实（可对标点，ZCode-ref file:line）

1. **注解→风险/并发映射**：工具注解 readOnlyHint/destructiveHint/idempotentHint/openWorldHint
   归一后映射风险级（readOnly→low、destructive→high、缺省 medium），
   `concurrentSafe = readOnly || idempotent`（core/src/mcp/index.ts:108-122,170）。
   权限声明每个 MCP 工具缺省 needsApproval=true + denyPriority beforeAsk（:123,189-197）。
2. **连接时一次 tools/list、注册面全量**：连接成功即列工具注册进 registry，描述经
   provider contract 透传（core/src/tool/registry.ts:104-128）；**无 ToolSearch/懒加载**
   ——compact 工具数超阈值直接不带工具止血（core/src/runtime/methods/compact-active.ts:251-252 自认未做）。
3. **调用时惰性自愈**：callTool 前查断连先重连，"Not connected" 竞态精确重试一次
   （adapters/src/mcp/index.ts:455-467,497-523）——bianque v0.10.17 已同构。
4. **ping 显式化存活性**：HTTP/SSE 停机不派发 onclose，状态会永停 connected——显式
   5s ping + 挂在「用户明确刷新」路径，不做后台心跳（index.ts:393-409）——bianque
   lease.go PingServer 已同构，但缺独立 ping 预算与状态外显。
5. **结构化状态面**：status 结构含 status/transport/toolCount/error/failureKind；
   `/mcp list|status|connect|disconnect` 命令 + 设置页 per-server 状态行内联错误
   （contracts/src/interfaces/mcp.port.ts:104-126）。
6. **resultBudget 双预算**：按 server 分档 inline/model 双预算（普通 100K/50K 截头，
   node_repl 1M+artifact 落盘）+ 图片 200KiB 内联预算超限 artifact 化换占位文本
   （core/src/mcp/index.ts:125-148、image-normalization.ts:21-25）。
7. **超时分层**：per-server timeoutMs（缺省 30s）/连接与列工具分预算/ping 5s/版本探测
   5s/OAuth 等待 15s 与事务 5min 分离/progress 通知重置超时 resetTimeoutOnProgress
   （adapters/src/config/schema.ts:50、mcp/index.ts:93-97,700-704）。
8. **`_meta` 扩展通道**：请求侧 `com.zcode/request-context` 携带 trace/workspace 上下文；
   响应侧 `zcode/` 前缀键只挂失败路径（x-request-id 排障线索）；调用日志只记参数
   **键名不记值**（adapters/src/mcp/index.ts:1767-1770,674-688）。
9. **结果信任分级**：`official` 字段表达「结果由谁产出」——仅 http+宿主逐字符校验
   origin 的官方 server 结果可携带被信任的结构化标识，stdio 结果一律视为可伪造
   （contracts/src/interfaces/mcp.port.ts:170-185,270-288）。
10. **OAuth 全栈**：PKCE+state+本地 loopback callback+fresh DCR，事务 5min TTL；
    token 存共享凭据文件（文件锁+损坏备份+generation 防 ABA）；运行期 401 自愈重授权；
    服务端 WWW-Authenticate 自动触发（adapters/src/mcp/oauth-interactive.ts:38,121-131、
    index.ts:481-496,1853-1857）。

配置面另有：三 scope（common/user/workspace）+ 严格 schema（未知键整个 server 拒载）、
模板变量**只在 env/headers sink 展开**（敏感值不进 args/URL，plugins/mcp.ts:384-446）、
内置 server 合并垫底防同名劫持（runtime-config.ts:90-97）。

## 3. 对标差距与判定

| 维度 | ZCode | bianque | 判定 |
|---|---|---|---|
| 调用期自愈/池化/闲置回收 | index.ts:455-523 | selfheal.go + lease.go | **已对齐**（v0.10.17/18） |
| 子代理借用式访问 | borrowed-mcp-port 生命周期只读 | 单池+grants 收窄，结构等价 | **已对齐** |
| 注解消费 | 风险级+concurrentSafe | 动词启发式 IsMutatingTool+硬编码只读白名单 | **抄（P0）** |
| 工具列表 | 连接时一次 | 每次专家装配/直调全量 tools/list 走线（pool 只缓存连接） | **抄（P0）** |
| 状态面 | 结构化 per-server+failureKind | /health 二元聚合 | **抄（P0）** |
| 两路装饰一致性 | 单点 registry | InvokeTool 缺 OutputBudget/Redact；**两路均二次包裹** | **修缺陷（P0）** |
| 严格配置校验 | 未知键拒载 | 字段校验有、未知键宽松 | **抄（P0，小）** |
| 超时分层 | 五段分离+progress 重置 | 全局 2m+per-server 两段 | **抄（P1）** |
| 结果预算分级 | 双预算+图片预算+分档 | 单一 64KB | **抄（P1）** |
| 调用观测 | metrics 化+参数键日志 | 仅审计事件 | **抄（P1）** |
| `_meta` 透传 | 请求/响应双向 | 无 | **抄（P1，视 mcp-go 支持）** |
| 运行时启停状态外显 | 设置页两态 | bq_mcp_toggle 与 conf 取与但页面只见其一 | **抄（P1，小）** |
| OAuth 远程 | 全栈 | 无 | **缓（P2 大件）** |
| 结果信任分级 | official 字段 | 无 | **缓（P2，市场包多起来再做）** |
| ToolSearch 懒加载 | 未做（自认） | grants 白名单已控面 | **不抄** |
| 宿主托管执行/凭据边界 | __zcode-plugin-host | BQ_TOOLS_BIN 一方二进制+包声明硬关 | **不抄（形态不同，安全目标已覆盖）** |
| 多 scope 配置/user 遮蔽 project | 三 scope 特例 | 单点服务端 conf+包声明 | **不抄（无多租户配置诉求）** |
| session 级连接隔离 | session/workspace 两态 | 全局单池 | **不抄（专家经 grants 收窄已等价）** |

## 4. 改进方案（三批）

### P0——缺陷修复 + 低本高值（一个批次可收）

1. **两路装饰对齐 + 双层观察包装修复（实锤缺陷）**
   - pool.Tools 内部已 `WrapErrorAsObservation`（agentkit/mcp/pool.go:154-166），
     而 toolsFor（runner.go:508）与 InvokeTool（runner.go:626）又用 bianque 副本
     再包一层——两层类型互不识别、幂等检查失效。修法：删两处二次包裹；摘除
     internal/mcpclient/observe.go 副本统一 agentkit 内置（该文件 :39-56 自注「待摘」）。
   - InvokeTool 补 OutputBudget+RedactMask（链节点确定性直调目前可无预算炸上下文）；
     顺带对齐审计门 Mutating 语义（toolsFor 用动词启发无只读豁免、InvokeTool 有
     schedulerReadonlyTools 白名单——两路不一致，注解落地后一并根治）。
   - 验收：grep 无二次包裹；巡检链长输出落 spill；e2e A1/A5 链回归绿。
2. **工具列表缓存**：pool 按 `(server, allow签名)` 缓存 tools/list 结果（连接生命周期
   内复用），evict/self-heal redial 时失效。对标 ZCode「连接时列一次注册面全量」。
   - 验收：同一会话二次 toolsFor 不产生 tools/list 线上往返（计数断言）。
3. **状态面结构化（对标 /mcp status）**：per-server 状态
   `{status: connected|disabled|failed|off, transport, tool_count, last_error,
   failure_kind, last_checked}`；新增状态端点 + 控制台扩展中心 MCP Tab 每行状态徽标
   与错误内联（/health 聚合保持不动）。拔掉 BQ_TOOLS_BIN 应见
   failure_kind=spawn_failed 而非一句聚合文案。
   - 验收：控制台可见每 server 状态；三连挂场景（2026-09-20 前科）页面可直接定位。
4. **注解消费**：tools/serverkit Spec 增 Hints 声明（一方 server 全量补齐）；
   agentkit/mcp 列工具时把 mcp-go Annotations 带回 side-table。消费三处：
   a) 审计门 Mutating 判定优先注解、缺省回落动词启发（根治「run*」误报与白名单打补丁）；
   b) url 串行化放宽：readOnly+idempotent 可并发，conf `mcp.concurrent_readonly`
   **缺省关**（k8sgpt 并发崩溃前科，保守）；
   c) 控制台工具清单风险徽标（low/medium/high）。
5. **配置面清账**：etc/config-local.yaml 旧 oo- MCP 段（:69-180，8 条含已消失的
   oo-k8s-manage-mcp）删除——包声明已是事实源，双源漂移在案；MCPServer conf 解析
   未知键报错拒载（对标 ZCode strict schema）；tools/README 9 Spec 计数修正。

### P1——结构改进（第二批次）

6. **超时分层**：`mcp.connect_timeout`（连接+列工具预算，缺省 30s）与调用超时分离；
   PingServer 探活独立 5s 预算；per-server timeout 覆盖已有，补齐字段即可。
7. **结果预算分级**：per-server `output_budget` 覆盖全局 64KB；图片内容 200KiB 内联
   预算、超限落 spill+占位文本（对标 ZCode resultBudget/图片预算）；预算分档即
   P2 信任分级的挂点。
8. **调用观测面**：Prometheus `bq_mcp_tool_calls_total{server,tool,outcome}` + 延迟
   直方图；审计日志只记参数键名不记值（对标 ZCode 用户输入保护）。
9. **`_meta` 请求上下文透传**：callTool `_meta["com.bianque/request-context"]` 带
   session_id/trace_id/caller；tools/serverkit 读入 audit.log 关联字段。前置：探明
   mcp-go 对 _meta 的支持度，不支持则降级登记不做。
10. **启停两态外显**：状态端点暴露 conf_enabled/runtime_enabled 两列（排障不必登机看 yaml）。

### P2——大件/远期（按需求触发）

11. **远程 MCP OAuth**（对标 ZCode §2.10 全栈）：接 SaaS 数据源数据平面时立项；
    先落 conf `auth: {type: oauth2}` schema 占位 + 「不支持即拒绝启用」诚实报错。
12. **结果信任分级**：pack 声明 server 缺省 mask_output 开、结果不携带结构化信任标识；
    第三方市场包多起来时做。
13. 既有挂账顺带登记：诊断码协议下沉 pack 校验器（PLUGIN_CONTAINER_SPEC 沉淀清单）。

## 5. 不抄清单（裁定+理由，勿再挖）

- **ToolSearch/工具懒加载**：ZCode 自己未做（compact-active.ts:251 自认止血）；bianque
  grants 白名单已把单专家工具面控住，等单专家工具数真破百再议。
- **官方插件宿主托管执行**（__zcode-plugin-host 凭据边界）：桌面分发形态特有；
  bianque 一方二进制 + 包声明缺省硬关已覆盖同等安全目标。
- **user 遮蔽 project 的合并特例 / 三 scope**：bianque 是服务端单点配置，无此诉求。
- **session 级连接隔离**：全局单池 + grants 收窄已等价，per-session 连接纯开销。
- **后台心跳探活**：ZCode 明确不做（ping 挂用户刷新路径）；bianque lease 闲置回收+
  探活已对齐，不加心跳。

## 6. 决策点（拍板项）

1. **P0-4b url 串行化放宽**是否随注解一起做？k8sgpt 上游并发崩溃有前科；方案已设
   conf 缺省关，但也可以裁定「注解先只进审计门与徽标，并发放宽等上游修」。
2. **P0-5 config-local 旧 oo- 段删除**确认：该段是当年 conf-merge 并入产物，包声明
   已覆盖其职责；删还是留（留则加注释标注「已被包声明取代，勿编辑」）。
3. **P1-9 `_meta` 透传**做不做：依赖 mcp-go 支持度探明；若不支持且短期不打算升级，
   直接裁定不做省一个探明步骤。
4. **P2-11 OAuth** 本期是否立项：大件，不做则挂账等 SaaS 数据源真需求。
