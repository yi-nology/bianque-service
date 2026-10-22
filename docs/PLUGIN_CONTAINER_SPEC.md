# 技能/插件/MCP 容器模型重构（对标 ZCode）

> 状态：**W1-W5 已实施（批次五十三，2026-09-22；清理与全量回归收官同日）**。
> 输入：ZCode-ref 源码勘探（插件=纯容器+PluginLoadOutcome、技能两级渐进披露+预算降级、
> MCP 连接池 connectionKey/租约/pingServer、稳定 ID+声明式启停+抑制标记、诊断码协议）
> 与 bianque 现状勘探（file:line 证据当日工作区为准）。
> 范围：技能(skills)/插件(plugins=领域包)/MCP 三块的运行时模型重构 + 插件市场运行时。
> 不在本篇：专家路由决策树、诊断链 v2 编排语义、凭证平面内部实现、IM 入站/RBAC。
>
> 实施偏差备忘（对下文设计正文的修正，以本条为准）：
> ① §2.3 包声明 server 的「运行时启停」改为「conf 激活缺省硬关」——包条目合并进
>   EffectiveMCPServers 时 Enabled 显式 false（硬关而非软关），激活=站点 conf 显式
>   enabled:true 覆盖；装包≠开洞在两层同时成立，池装配日志对未激活包条目静默。
> ② §4 W3 的「convert 产 definition 段 / oo- server 迁入包」留待市场批次配 mirror
>   fixtures 落地（conf-merge 已打退役标记，运行时机制本批全量就绪并有测试）。
> ③ 升级语义修正：升级保留 Disabled/InstalledAt（spec 原文「保留 enabled 与组件
>   toggle」与此一致；漂移清理只对真消失的包生效，口径未变）。
> ④ §2.5 共享锁裁定撤销：pluginMut 共享互斥与「inventory 持锁调 reload/Resync」
>   形成同锁自锁死锁（e2e P8/P9 实弹：skills/mode、MCP 启停全部 -m5 超时）——
>   撤销共享，恢复各服务独立锁；跨服务一致性维持原「DB 行级 upsert + 快照原子
>   换新」口径。教训：共享锁改造必须先盘点「持本锁再调注入回调」的复用路径。

## 0. 一句话

把「领域包」升级为 ZCode 式**插件容器**：加载器一次发现、产出纯数据组件流
（专家/技能/MCP server 声明/链/分析器 + 结构化诊断），运行时只消费组件流；
MCP 直调四路归一两路；技能清单注入加确定性预算降级；市场从离线导入器升级为
运行时（安装/升级/卸载/包级启停 + bq_plugin 表 + 前端市场页）。

## 1. 现状靶子（重构要消灭的问题）

| # | 问题 | 证据（2026-09-22 工作区） |
|---|------|------|
| P1 | 加载器返回 5 元组散装结果，组件流无显式契约；包来源（手写 vs 市场导入）无身份字段 | `internal/agents/packs.go:162` LoadExperts 返回 `(*Registry,*RoutingTable,[]PackMeta,map[string]*ChainDef,[]string,error)` |
| P2 | 技能扫描双实现：packs.go `collectSkillNames` 与 skills 库各扫一遍，漂移风险 | packs.go:806-848 vs `internal/skills/skills.go`（agentkit skill 别名壳） |
| P3 | MCP 直调四条路，装饰链口径不齐：toolsFor（全装饰）/InvokeTool（审计门+超时）/invokeMCPTool（裸调）/runToolNode（自带超时+解析，无审计门） | runner.go:419/537、host_svc.go:60、scheduler/chain_nodes.go:213 |
| P4 | pack `mcp/` 声明面（ToolManifest 工具契约）装配了但 experts/ 下零数据空转；oo- 市场 server 反而住在 conf 片段里 | expert_svc.go Reload 调 LoadToolManifests；etc/config-local.yaml「OpenOcta 市场 MCP」段 |
| P5 | 技能清单注入无预算：oo-devops 海量技能若全量 on_demand，清单无限增长；全文无上限（2026-09-24 已有技能预算，convert 去重收敛至 189） | runner.go:341-361（assemble）/ agentkit skill.ListPrompt |
| P6 | 双服务双锁（InventorySvc.mu 与 ExpertSvc.mu 各自为政）；reload 全量重扫 | inventory_svc.go:72-73、expert_svc.go:224 |
| P7 | 插件无运行时状态模型：装/卸=手工放删目录+reload；无 market DB 表；PluginView 只读换皮 | idl/plugin.thrift（纯只读）、model/models.go（无 plugin 表） |
| P8 | 遗留物：diagnosis-sop 指向不存在的 `.opencode/` 路径；38MB pack-lint 二进制入库 | experts/_shared/skills/diagnosis-sop/SKILL.md:12、仓库根 pack-lint |

## 2. 目标架构

### 2.1 插件容器与组件流（对齐 ZCode PluginLoadOutcome）

`pack` 保留为内部术语（= ZCode 的 plugin；控制台/API 面继续呈现「插件」）。
`agents.LoadOutcome` 成为唯一加载契约：

```go
type Diagnostic struct {
    Code     string // pack_api_version_mismatch / skill_ref_missing / route_conflict / ...
    Severity string // error | warning
    Pack     string
    Path     string
    Message  string
}
type LoadOutcome struct {
    Reg      *Registry
    Table    *RoutingTable
    Metas    []PackMeta        // 每个 PackMeta 带 Source/Origin/Provenance
    Chains   map[string]*ChainDef
    Skills   *skills.Library
    Manifests map[string]pack.ToolManifest
    MCPDecls  map[string]MCPDecl   // 2.4：包声明 MCP server（新）
    Diagnostics []Diagnostic       // 结构化诊断（取代散装 []string warnings 的主路径）
}
func LoadExperts(fsys fs.FS, maxDepth int) (*LoadOutcome, error)
```

- **语义裁定**：fail-fast 保留于治理级校验（api_version 门、跨包路由冲突、引用闭包锁、
  平台链必需成员）——这是 bianque 的治理铁律，不照抄 ZCode「单组件坏不拖垮整体」；
  ZCode 语义只在**市场安装预检**生效（装之前 lint，装进来就受治理约束）。
- 警告迁移：存量 `[]string` warnings 逐条转为 `Diagnostic{Severity:warning}`；
  API/事件面的 warnings 渲染为 `code+message` 字符串（线缆兼容）。
- `PackMeta` 增 `Source string`（`core`｜`market`）与 `Origin string`（来源注册表/指纹，
  读包根 `provenance.json`，缺省 core）。手写三包（os-basics/k8s-pack/_shared）标 core，
  oo-devops 由 provenance.json 自动判 market。

### 2.2 技能面（消灭双扫描 + 预算降级）

- **单源扫描**：`skills.LoadFromFS` 先行，库实例传入 `LoadExperts`（经 LoadOutcome 装配），
  `collectSkillNames` 删除；专家技能引用存在性校验改查库 `Names()`。
- **清单预算降级**（ZCode 两级披露的确定性降级，落点 bianque runner）：
  `assemble` 渲染 on_demand 清单后，超 `skillListBudget`（缺省 20000 字符）降级为
  纯名单（name only，去描述）；仍超限则截断+末尾注明「清单已截断 N 条」。
  预算走 conf 可配（`skills.list_budget`，0=不限）。
- **全文上限**：use_skill 装饰链加内容上限（缺省 100KB，超出截断+标注），bianque 侧
  wrapper 实现；机制沉淀 agentkit 记入 §6 清单。
- static 全文注入维持现状（专家显式声明的技能是设计行为，不走预算）。

### 2.3 MCP 面（四路归一两路 + 包声明 server）

- **归一**：
  - 代理面（LLM ReAct）：`toolsFor`（现状不动）。
  - 编排面（链 tool 节点 / 调度器直派）：`runToolNode` 改走 `Runner.InvokeTool`
    （继承审计门+超时+禁用检查；schedulerReadonlyTools 白名单语义保留）。
  - 基础设施自检面（health/凭证连通性 Probe）：保留 pool 直调（`invokeMCPTool`），
    显式裁定为「非代理路径，无审计门」——给健康检查挂审批门是语义错误。
  - 净效果：四路→两路，且每路装饰口径显式。
- **包声明 MCP server**（激活 P4 空转面，对齐 ZCode 插件携带 mcpServers）：
  - `<pack>/mcp/<server>.yaml` 的 ToolManifest 增可选 `definition` 段
    （command/url/timeout/env/credentials，字段与 conf.MCPServer 对齐）。
  - 有效 MCP 配置 = `conf.servers ⊕ Σ包声明`；同名冲突 **conf 覆盖包声明**（ZCode 同序）。
  - 包声明 server **缺省 disabled**（安全缺省：装包≠开洞），页面/`bq_mcp_toggle` 运行时
    启停照旧；conf `enabled:false` 硬关语义不变。
  - oo- 市场 server 从 etc/config-*.yaml 片段迁入 `experts/oo-devops/mcp/*.yaml`
    （convert 管线同步改产出 definition 段）；conf 里的 oo- 条目删除。
  - `conf-merge` 子命令退役（保留 harvest/convert）；`gen/mcp-openocta.yaml` 停产。
    （子命令本体已于 2026-10-07 兼容清扫批删除，零调用方在案。）
- **MCP 声明进入 LoadOutcome**：`MCPDecls` 随快照流转，`mcpclient.BuildServerConfig`
  消费合并视图；`bq_mcp_toggle`、McpRow、/health 检查项自动覆盖包声明 server。

### 2.4 市场运行时（P7 地基）

- **bq_plugin 表**：`name`(pk)、`source`(core|market)、`origin`、`version`、
  `api_version`、`manifest_fingerprint`（pack.yaml sha256）、`enabled`(bool，包级启停)、
  `installed_at`、`updated_at`。core 包首启播种（upsert 幂等）。
- **包级启停**：`enabled=false` 的包整体不进 LoadOutcome（加载期过滤），
  专家/技能/链/声明 server 一并消失；专家级/工具级 toggle（bq_expert_toggle/
  bq_mcp_toggle）保持组件粒度，两层语义正交。core 包不可禁用（治理铁律依赖闭包锁
  已保证，DB 层再拒一次）。
- **安装流**（对齐 ZCode 原子激活）：
  `staging 目录（experts/.staging/<name>-<ts>）→ 独立 LoadExperts 预检（ZCode 语义：
  单包坏只拒该包）→ 原子 rename 进 experts/ → bq_plugin upsert → reload`。
  失败清 staging，旧视图全程不受影响。
- **升级** = 同名 `source=market` 重装（version/fingerprint 更新，enabled 与组件
  toggle 保留——重装不重置用户组合，修正现状「卸载包残留 toggle 靠 reload 清理」的
  被动语义为主动保留+漂移清理仅对真消失的包生效）。
- **卸载**：仅 `source=market` 可卸（core 拒绝）；目录移入 `experts/.trash/<name>-<ts>`
  （可手工找回）+ bq_plugin 删行 + reload。
- **API**（idl/plugin.thrift 扩展）：`GET /api/v1/plugins`（+source/origin/enabled）、
  `GET /api/v1/plugins/admin`（管理面总览）、
  `POST /api/v1/plugins/install`（{path} 服务端本地 bundle；web 上传走 multipart 落临时）、
  `POST /api/v1/plugins/{name}/upgrade`、
  `POST /api/v1/plugins/{name}/uninstall`（**POST**，非 DELETE）、
  `POST /api/v1/plugins/{name}/enable`（请求体 `{enabled}` 布尔——**启停二合一**，
  停用即 enabled=false，没有独立的 `/disable` 路由）。
  > **订正（2026-10-20）**：本节原写 `DELETE /api/v1/plugins/{name}`、
  > `POST /api/v1/plugins/{name}/enable|disable`、`GET /api/v1/market/entries`
  > （读 market/mirror/index.json，缺文件返回空列表）——**三条均与实现不符**：
  > 卸载走 `POST /uninstall`、启停走 `enable` 的 enabled 字段；
  > 而 `/api/v1/market/entries` 的路由+handler+IDL 路由链与 web 死客户端
  > 已于**批次一百三十七**（oo-devops 平台侧退役）整体删除，见
  > `docs/OO_DEVOPS_MIGRATION_RUNBOOK.md` §平台侧退役——**该端点已不存在**。
  > 路由面以 `biz/router/bianque` 运行时注册表为准（`@router` 注解面与之一致，
  > 由 `biz/handler/bianque/router_annotation_test.go` 双向门禁）。
- **前端**：PluginsView 只读总览 → 管理页（来源徽标/版本/包级开关/安装/
  升级/卸载；`source=market` 仅作来源徽标展示，**无 mirror 市场浏览**——
  镜像面随批次一百三十七一并退役）。

### 2.5 单锁与快照（P6）

- 注入共享 `*sync.Mutex`（PluginMut）给 ExpertSvc 与 InventorySvc（市场安装流同锁），
  消灭跨服务并发写窗口；快照仍是 `SnapshotStore` 单点。
- reload 全量重扫**本批不动**（oo-devops 400+ 条目实测可接受；增量重扫涉及
  Registry 局部替换，风险/收益比不划算，记 §6）。

## 3. 不变量（回归防线）

1. 「文件管定义、DB 管状态」纪律不变；快照原子热替换语义不变。
2. 治理铁律不放松：api_version 门、P0 红线、引用闭包锁、平台链必需成员、
  注册即授权、conf enabled:false 硬关。
3. e2e 现有断言除本 spec 显式改动点（oo- conf 条目迁移、warnings 线缆格式、
  插件 API 扩展）外全部保持绿。
4. 每波收口：`CGO_ENABLED=0 go build ./... && go vet && make architecture-check`，
   关键波跑 `make e2e`（BQ_E2E_PORT=8933）。

## 4. 实施波次

| 波 | 内容 | 验收 |
|----|------|------|
| W1 | LoadOutcome 容器化 + Diagnostic 结构化 + PackMeta.Source/Origin（provenance.json）+ 共享 PluginMut | build+vet+arch-check，定向 e2e（experts/skills 段） |
| W2 | 技能单源扫描（删 collectSkillNames）+ 清单预算降级 + use_skill 内容上限 | 同上 + 技能相关断言 |
| W3 | MCP 直调归一（runToolNode→InvokeTool）+ 包声明 server（definition 段/合并视图/oo- 迁移/conf-merge 退役） | MCP/插件相关断言 |
| W4 | bq_plugin 表 + 安装/升级/卸载/包级启停 API + 市场浏览 API | 安装流 e2e 新段 |
| W5 | 前端插件页升级（市场/管理）+ web vitest | pnpm vitest + e2e 冒烟 |
| W6 | 清理：diagnosis-sop `.opencode` 引用、pack-lint 二进制出库+gitignore、spec 状态头收账 | 全量 e2e 447+ |

## 5. 线缆/兼容影响面

- `GET /api/v1/plugins` 响应新增字段（source/origin/enabled/fingerprint），旧字段不动。
- warnings 事件线缆：由纯字符串数组变为 `[{code,message}]` 映射后的字符串
  （`code: message` 前缀），前端按字符串继续渲染，无 breaking。
- etc/config-*.yaml：oo- 市场条目删除（迁移进包）；平台 8 server 不动。
- `bq-markettool conf-merge` 退役：`make market` 链路更新；harvest/convert 不变。
  （2026-10-07 起子命令已删除。）

## 6. 沉淀清单（agentkit）——前两项已随 v0.10.18 完成（2026-09-22 同日）

- ✅ 技能清单预算/降级与全文上限：agentkit/skill `RenderList` + `AsSkillTool
  WithContentCap`（bianque runner 已改薄消费，conf 换算语义留在本仓）。
- ✅ MCP 租约面：agentkit/mcp `PingServer` 探活 + `ReapIdle/StartIdleReaper`
  闲置回收（借用模型裁定：ZCode 式 refcount 在工具对象生命周期不可见的池里
  不可行，闲置回收+透明重建等价）；bianque 经 conf `mcp.idle_reap` 接线（0=关）。
- 诊断码协议若证明好用，下沉 pack 校验器统一错误模型（未做）。
