# MCP 面改进设计——对标 ZCode（批次 A/B/C 已全量实施）

> 状态：**批次 A/B/C 已全量实施**（master 直提）。批次 C（2026-09-25，7e4159d..8f7060c 三笔：agentkit v0.10.21/22 OAuth 客户端装配+授权必需错误直通 + OAuthManager 授权单/密封 TokenStore/匿名回调端点/状态面 authorization_required/控制台去授权按钮；Go 全链测试（httptest 假 IdP）钉住，e2e 527/0）。三批均 **e2e 527/0 全绿**、三门绿。批次 A（2026-09-25，5f08a49..807faac：
> agentkit v0.10.19 目录层 + 双包裹摘除/InvokeTool 对齐 + 可切换并发三档 + 注解消费 +
> 配置清账）。批次 B（2026-09-25，8fa8497..ee895df 四笔：agentkit v0.10.20
> RequestMeta `_meta` 透传 + 状态面结构化 + 超时分层 + 结果预算分级 + 调用观测面 +
> terminalx 审计 request_context + 控制台状态徽标/风险着色）。两批均 **e2e 527/0
> 全绿**（8946/8947 隔离端口实测）、单测 42 包 + vitest 174 全绿、三门绿。
> **批次 C（OAuth，§7.3）未动工**——设计已细到接口（mcp-go 原生承载已验证）。
> 本文盘 bianque MCP 面现状，对标 ZCode 源码（本机 `~/my_project/ZCode-ref`，
> TS monorepo）的 MCP 服务器设计。证据两路并行勘探（ZCode 源码 + 本仓现状），三处
> 承重结论（双重观察包装 / 工具列表无缓存 / InvokeTool 装饰缺口）经主会话亲读源码
> 复核实锤；§7 三项详细设计的关键可行性已在 mcp-go v0.43.0 模块源码逐一验证
> （file:line 在案）。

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
| `_meta` 透传 | 请求/响应双向 | 无 | **做（批次 B；两侧字段已验证 §7.2）** |
| 运行时启停状态外显 | 设置页两态 | bq_mcp_toggle 与 conf 取与但页面只见其一 | **抄（P1，小）** |
| OAuth 远程 | 全栈 | 无 | **做（批次 C；mcp-go 原生承载 §7.3）** |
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
   b) url 并发/串行**可切换**（拍板 ①）：全局 `mcp.concurrency: serial|annotations`
   缺省 serial（=现状），per-server 覆盖 serial|annotations|concurrent，实现见 §7.1；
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
9. **`_meta` 请求上下文透传（已拍板做）**：callTool `_meta` 带
   `com.bianque/{session_id,trace_id,caller}`；agentkit 池 client 装饰器注入，
   tools/serverkit 读入 audit.log。详细设计见 §7.2（mcp-go 两侧字段已验证）。
10. **启停两态外显**：状态端点暴露 conf_enabled/runtime_enabled 两列（排障不必登机看 yaml）。

### P2——大件/远期（按需求触发）

11. **远程 MCP OAuth（已拍板做，升批次 C）**：授权码+PKCE，浏览器环节由控制台承担；
    mcp-go 原生承载（NewOAuthStreamableHttpClient/DCR/TokenStore/401 触发），详细
    设计见 §7.3。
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

## 6. 决策点（2026-09-24 用户拍板记录）

1. 注解消费 + 并发放宽：**按推荐做**，并发/串行**可切换**（落为 §7.1 三档开关）。
2. config-local 旧 oo- 段：**不保留**，删除（P0-5 维持删除方案）。
3. `_meta` 透传：**做**（P1-9 升级，可行性已验证，§7.2）。
4. OAuth：**做**（P2-11 升批次 C，详细设计 §7.3）。

## 7. 详细设计（拍板项落地）

### 7.1 可切换并发（url 模式）

**配置**：全局 `mcp.concurrency: serial|annotations`（缺省 `serial` = 现状）；per-server
`mcp.servers.<n>.concurrency: serial|annotations|concurrent|default`（缺省 `default` 跟全局）。

- `serial`：整 server 互斥（现状语义，k8sgpt 并发崩溃前科的保守档）。
- `annotations`：注解驱动——readOnly+idempotent 工具共享读锁并发，其余互斥。
- `concurrent`：全并发（自担风险档，给自研已知并发安全的 server）。

**实现**：`WithURLSerial(server)` 泛化为 `WithURLConcurrency(server, mode, hints)`——
per-server 锁对象三态：serial = `sync.Mutex`；annotations = `sync.RWMutex`（注解表
命中 `ReadOnlyHint&&IdempotentHint` → RLock，否则 Lock）；concurrent = 无锁直通。
注解表来自 tools/list 时 mcp-go `Tool.Annotations{ReadOnlyHint,IdempotentHint,
DestructiveHint}`，装配层 side-table `map[server/tool]hints`，与 P0-2 工具列表缓存
同生命周期、evict/self-heal redial 同失效。第三方 server 不带注解时按「非只读」
处理走互斥——保守缺省。

**边界**：并发治理只挂 url 模式（前科所在）；stdio 一方 server 并发安全由 serverkit
无状态 handler 自担，不挂锁。验收：单测三态锁语义（读读并行/读写互斥/全串行）+
e2e k8sgpt 串行档零回归 + concurrent 档 prom_query 并行不排队（时间戳断言）。

### 7.2 `_meta` 请求上下文透传（批次 B）

**键规范**（对标 ZCode `com.zcode/request-context`，adapters/src/mcp/index.ts:1767-1770）：
`com.bianque/session_id`、`com.bianque/trace_id`、`com.bianque/caller`（expert slug /
scheduler 节点 / manual / selfcheck）。

**client 侧**：agentkit/mcp `Pool` 增 `RequestMeta func(ctx) map[string]any`（nil 安全）；
在 `client()` 建连返回单点包装饰器 `metaClient`（初次建连与自愈 redial 同走此路）——
embedding `client.MCPClient` 仅覆写 `CallTool`（interface.go:90，其余方法透传），前置
`req.Params.Meta = mcp.NewMetaFromMap(metaFn(ctx))`（v0.43.0 `mcp/tools.go:63`
`CallToolParams.Meta *Meta` 已验证；metaFn 返回空则不注入）。bianque 装配侧自实现
metaFn 从 ctx 取值——agentkit 不感知业务键，边界干净。

**server 侧**：tools/serverkit 工具 handler 读 `req.Params.Meta`（stdio 与 HTTP 同走
JSON-RPC params，通吃），写入 audit.log 新增 `request_context` 字段；契约记入
PACK_GUIDE §4.2.x。不做子进程 env 注入（魔法面，只进审计）。

**验收**：agentkit 单测（注入/覆盖/nil 安全）+ e2e 断言 terminalx audit.log 出现
session_id 与 caller 字段。

### 7.3 远程 MCP OAuth（批次 C）

**形态裁定**：授权码 + PKCE，**浏览器环节由控制台承担**——bianque 是无头服务端，
ZCode 的本地 loopback 回调不适用；回调落在 bianque 固定端点
`/api/v1/mcp/oauth/callback`（平台固定值，conf 不可覆盖，防开放重定向）。
client_credentials 裁定不做：mcp-go v0.43.0 无此 grant，等真实 IdP 需求再自实现
token fetch 塞 TokenStore。

**mcp-go 原生承载**（均已在 v0.43.0 client/oauth.go + client/transport/oauth.go 验证）：
`client.NewOAuthStreamableHttpClient(url, OAuthConfig{...})`；401 触发
`OAuthAuthorizationRequiredError`（IsOAuthAuthorizationRequiredError/GetOAuthHandler）；
PKCE GenerateCodeVerifier/Challenge/State；元数据发现 GetServerMetadata（conf
`metadata_url` 可选，缺省从 base URL `.well-known` 发现）；DCR RegisterClient——
conf 未给 client_id 时首次授权流程自动注册，注册结果持久化 DB setting 层（conf 保持
声明式只读，与包声明/conf 双层语义同构）；IdP 不支持 DCR 则 conf `client_id` +
`client_secret`（credentials `$ENV` 引用纪律）静态兜底。

**流程**：
1. 建连/健康检查遇 `OAuthAuthorizationRequiredError` → 取 handler 生成 state+PKCE →
   `GetAuthorizationURL` → server 状态转 `authorization_required`（挂授权 URL）+
   事件 `mcp_oauth_required`。
2. 控制台 MCP Tab 该行「需要授权」→（admin 已登录）跳授权 URL → IdP 登录 → redirect
   回 `/api/v1/mcp/oauth/callback?code&state`（requireAdmin + state 对账）→
   `ProcessAuthorizationResponse` → token 落 TokenStore → 状态 connected + 事件
   `mcp_oauth_authorized`。
3. 运行期 `GetAuthorizationHeader` 自动 Bearer + refresh_token 自动续期（handler 内建
   getValidToken/refreshToken）；续期失败/再 401 → 重走 1，工具调用如实报
   「授权过期需重新授权」，不静默重试死循环。

**TokenStore**：bianque 实现 `transport.TokenStore`（GetToken/SaveToken 接口，
transport/oauth.go:51）——DB 存储 per-server 隔离，token 落库过既有密封加密；对标
ZCode「共享凭据文件 + generation 防 ABA」简化为「DB + 密封加密 + server 键隔离」。

**配置 schema**：`mcp.servers.<n>.auth: {type: oauth2, client_id?, client_secret?
(credentials 引用), scopes?, metadata_url?}`；未知 type 报错拒载（严格校验同 P0-5）。

**安全纪律**：state 对账防 CSRF（handler expectedState）；回调端点 requireAdmin；
token 永不进日志/审计（P1-8 参数键名纪律同源）；授权单带 5min TTL（对标 ZCode
oauth-interactive 事务 TTL），过期未完成即作废重发起。

**e2e**：helper 内 net/http 假 IdP（`/.well-known/oauth-authorization-server` +
`/register` + `/authorize` + `/token`）全链断言：401 触发 → 控制台回调授权 → 工具
调用带 Bearer → token 过期 401 → 重授权闭环；控制台授权按钮走 IAB 真浏览器。

### 7.4 实施分批（拍板后全景）

- **批次 A（P0 + 可切换并发）**：双包裹修复 + 两路装饰对齐、tools/list 缓存、注解
  消费（审计门 + 风险徽标）、可切换并发（§7.1）、配置清账（oo- 段删除 + 未知键拒载
  + README 计数）。
- **批次 B（P1 + _meta）**：状态面结构化（对标 /mcp status）、超时分层、结果预算
  分级、观测面（Prometheus + 参数键名日志）、`_meta` 透传（§7.2）、启停两态外显。
- **批次 C（OAuth）**：§7.3 全栈（conf schema + TokenStore + 回调端点 + 控制台授权
  面 + 假 IdP e2e）。

依赖关系：注解表与工具列表缓存同生命周期，A 内先做缓存再做注解表；B 的状态面是 C
「需要授权」展示的挂点，B 先于 C；_meta 的 serverkit 侧与 C 无依赖可并行。
