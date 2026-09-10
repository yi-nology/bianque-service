# 专家可插拔体系设计——外置领域包与通用诊断平台化

日期：2026-09-10 ｜ 状态：已批准（设计阶段，待实施计划）

## 0. 定位转变

bianque 从「自带专家天团的 AIOps 诊断产品」转为**通用诊断平台**：

- **平台核心** = 引擎（三层路由/决策树/审批闸门/扇出/报告）+ 控制台 + 工具底座（MCP，配置外置已成立：`mcp.servers`）
- **专家** = 纯内容包，运行时全外置于 `experts/` 目录，二进制不内置任何专家
- 新领域接入（k8s、MySQL、中间件……）= 放领域包 + 挂 MCP 工具服务，平台代码零改动
- **能力边界（v1）**：包扩展点=叶子专家（单 agent 多轮工具迭代自主诊断）；巡检/故障/审批三种编排链为平台内置（scheduler 代码定义），包不可自定义 workflow——k8s/MySQL 诊断靠单专家多轮迭代可达；编排链数据化如需，另立 spec

这一步的地基已在前期工作中打好：路由数据化（agents.yaml 唯一事实源、新增专家不改 intent.go）、决策链与校验矩阵分离、审批/扇出/报告链路域无关。

## 1. 总体架构

```
experts/（外置，唯一事实源）            控制台「专家」页（包管理界面）
  _shared/agents.yaml（仅全局配置）     ┌────────────────────────┐
  _shared/prompts/*.md                 │ 名册 · 启停开关 · 重载    │
  os-basics/                           └───────────┬────────────┘
    pack.yaml / disambiguation.yaml                │ REST
    io-analysis/{agent.yaml,prompt.md}   GET /api/experts
    memory-analysis/…                    PUT /api/experts/:slug/enabled
  k8s/（未来领域包）                      POST /api/experts/reload
         │                                    │
         ▼                                    ▼
  加载层（扫描+校验矩阵+版本门+跨包冲突检查）    bq_expert_toggle（DB 启停态）
         │                                    │
         ▼                                    ▼
  Registry + RoutingTable ◀────合并──── 有效视图（atomic.Pointer 原子替换）
         │
         ▼
  IntentRouter 决策链 ──▶ 四闸门：路由命中 / 消歧分支 / 扇出构建 / 链内子步骤
```

三条核心原则：

1. **文件管定义，页面管状态**——专家是什么（词表/prompt/工具授权）在包文件里；专家开不开在 DB 里；二者合并出有效视图
2. **路由算法零改动**——intent.go 决策链不动，插拔是数据层的启用视图过滤，与决策树留痕体系同构
3. **二进制零专家，init 种子保底**——embed 只存种子模板（现有 13 专家转成的参考包），首次启动自动落盘，此后运行时纯外置、与二进制无关

## 2. 领域包格式（平台核心扩展契约）

一个领域包一个目录，可含多个专家（如 k8s 包内 k8s-analysis 等多个分析专家；编排链不随包分发，见 §0 能力边界）：

```
experts/
  _shared/agents.yaml          # 仅全局配置（校验开关/路径等）；消歧不再集中
  _shared/prompts/             # 跨包共享 prompt 片段（现 shared/platform-matrix.md 等）
  os-basics/
    pack.yaml                  # 包清单
    disambiguation.yaml        # 本包消歧规则（包作用域——删包即连同其消歧一起卸载）
    io-analysis/
      agent.yaml               # def 与路由条目合并声明（见下）
      prompt.md
      ui.yaml                  # 可选：extra_fields 声明（§6 卡片增强）
    memory-analysis/…
```

`pack.yaml`：

```yaml
api_version: 1          # 目标平台契约版本；主版本不兼容即校验失败
name: os-basics
version: 1.0.0
description: Linux/Unix 基础诊断参考包
```

`agent.yaml`（def 与 agents.yaml 路由条目合并为单文件声明）：

```yaml
slug: specialists/io-analysis
name: IO与存储分析Agent
layer: expert
kind: llm
pluggable: true                  # 新字段：true=可插拔；false=基座锁定；缺省视为 true（基座必须显式 false）
route_priority: P6
route_group: storage
route_keywords: [磁盘, inode, …]
symptoms: [磁盘满, io高, …]
domain: [磁盘, 文件系统]
want_plan_keywords: []           # 可选
route_desc: ""                   # 可选，LLM 路由描述覆盖
tools: [{server: ask-ops, allow: []}]
temperature: 0.1
max_iterations: 10
prompt_file: prompt.md           # 包内相对路径；_shared/prompts/ 跨包引用
prompt_includes: [_shared/prompts/platform-matrix.md]
```

### 2.1 锁定语义：平台固定锁 + 引用闭包锁

两类条目锁定不可禁用，页面显示 🔒 徽标：

- **平台固定锁**：`platform/ask-ops`（P6 兜底自答 + 工具服务底座，域无关）
- **引用闭包锁**：被平台治理结构引用的 target 必须存在且 pluggable: false——硬规则（处置/执行意图，intent.go 代码级治理铁律）固定引用 `workflow/fault-diagnosis`（处置意图必须进审批链，属平台治理结构而非 OS 域内容）；各包消歧规则的 target 同理闭包锁定

由此：装了 OS 参考包，其消歧引用 system-patrol → patrol 自动锁定；纯 k8s 部署不装 OS 包 → patrol 非必需（OS 消歧随包卸载），不再被迫携带 OS 巡检。**P0 安全条目默认 pluggable: false**——安全红线不允许页面插拔，防安全请求静默降级为巡检/自答并误判「没问题」。其余条目 pluggable 缺省 true（基座必须显式 false）。

### 2.2 校验矩阵扩展（平台拥有校验，包只是数据）

现有启动校验全量保留，新增：

- **api_version 门**：主版本不匹配 → 失败；次版本漂移 → 警告
- **跨包冲突分层判定**：route_keywords / symptoms / 消歧 keyword **同优先级同层重复 → 失败**（真歧义，无法裁决先后）；**跨层重复 → 警告**，高优先级胜出（决策链本就按 P0→P6 分层遍历，跨层并存是合法的分层设计）——保证装第三方包不会因个别词撞车炸掉整个目录
- **引用闭包**：硬规则 target（fault-diagnosis）与全部消歧 target 必须存在且 pluggable: false（§2.1）
- **保留命名空间**：`workflow/` 前缀为平台内置编排保留，包内声明 workflow/ slug → 失败（防通用直派语义错位）
- **包结构完整性**：prompt_file/ui.yaml 引用存在；slug 全局唯一（含跨包）

校验错误逐条定位到 包/文件/字段。

## 3. init 种子机制

- embed 只存 `seed/`（现有 13 专家迁移成的 os-basics 参考包 + `_shared/`）
- 首次启动（或 `--init-experts`）若 `experts/` 缺失或为空 → 自动落盘种子，日志显著提示
- 落盘幂等：只补缺失的包目录，**绝不覆盖已存在的包**（用户改过的包不被冲掉）
- 目录位置：配置键 `experts.dir`（默认 `./experts`，相对服务工作目录），部署文档同步
- **升级死锁处置**：二进制升级后旧包过不了新校验 = 启动 fail-fast，而 init 不覆盖已存在包——校验错误清单必须标注 包名/字段/seed 版本对照，处置路径 = 修包或删包后重 init（写进部署文档）
- 此后二进制升级不带专家变更；平台升级改变契约时由 api_version 门把关

## 4. 运行时启停语义（完整插拔）

- 新表 `bq_expert_toggle`（slug 主键、disabled、updated_at、updated_by）
- 内存视图：启用集 `map[slug]bool` 挂 `atomic.Pointer`，写 DB 成功后整体替换；reload 后重新合并（新出现的专家默认启用；toggle 表残留已删 slug 静默清理）
- **四个闸门点**：
  1. IntentRouter 决策链各层命中判定前查视图——被禁算 miss，trace 留痕 `{gate:"plug", slug, disabled:true}`，决策树页面可见「io-analysis（已禁用）」
  2. 消歧分支 target 被禁 → 跳过该分支，落 `"*"` 兜底或下一规则
  3. 扇出计划构建（scheduler helpers）过滤被禁成员——巡检 5 域禁 2 域跑 3 域，报告标注「XX 域已禁用跳过」
  4. 链内子步骤执行前兜底检查（覆盖会话运行中被禁用）——被禁步骤 skip 留痕，不阻塞链条
- 已派发步骤跑完不中断，新意图即时生效；P6 兜底是逐条 symptoms 扫描（无组内换人语义），被禁专家 miss 后直接落降级自答
- **LLM 候选面随启用视图重建**：toggle/reload 成功后以启用视图重新生成 agentkit 路由候选——被禁专家的 route_desc 不再进 LLM 面（否则 LLM 会选中被禁专家再被闸门打回，决策树出现怪分支）；重建失败保留旧候选面并上报错误
- **单写者串行**：toggle 写与 reload 共用互斥（视图读走 atomic.Pointer 无锁），消除「reload 读库 → 换视图窗口内写入丢失」竞态
- **重装语义**：包卸载时其 toggle 行随漂移清理删除，重装同名包默认启用（有意的重置语义，文档点明）
- 启停/重载 API 走现有 JWT 鉴权

## 5. API 面（hz 三层照旧，idl 增补）

| 端点 | 语义 |
|---|---|
| `GET /api/experts` | 名册：包元数据+专家条目+路由元数据+启停态+锁标记 |
| `PUT /api/experts/:slug/enabled` | 启停；基座返回 403 |
| `POST /api/experts/reload` | 重扫目录→全量校验→原子热替换；失败 400 带逐条错误清单，旧视图继续服务 |

## 6. 前端「专家」页

- AppHeader 加「专家」视图（与会话视图切换），zustand 新增 experts store
- 名册按 route_group 分组（组列表=全量包并集，按优先级+组名排序），卡片=名称+slug+来源包+层级徽标+优先级+route_desc+启停开关（基座锁徽标+tooltip）
- **卡片三层 UI 递进**（「专家自带 UI」的落法）：
  1. 通用卡片：元数据渲染，新专家零改动自动出现
  2. `ui.yaml` 的 `extra_fields`：声明式键值对，通用渲染器渲染，零改动
  3. 前端注册表 `expertUIRegistry[slug]`：真正专属组件（如安全专家合规视图），需发版，未注册自动回退通用卡片
- 重载按钮 + 校验错误清单展示（逐条定位）；决策树渲染补 disabled 门节点样式

## 7. 错误处理

- **坏包**：启动时校验失败 → fail-fast，错误定位到包/文件/字段（与现有校验矩阵行为一致）；页面 reload 失败 → 400 错误清单，**旧视图继续服务**
- **漂移**：toggle 表残留已删除 slug → 忽略并清理；新专家默认启用
- **并发**：视图原子替换；reload 期间运行中会话继续用旧计划跑完，新意图用新视图
- **版本漂移**：api_version 门拦截不兼容包，错误清单指明期望版本

## 8. 测试

- 单测：包加载/pack.yaml 解析/api_version 门/同层冲突失败与跨层警告/引用闭包锁定/workflow 保留字拦截；四闸门点过滤；toggle CRUD 与漂移清理；reload 原子性与单写者串行；LLM 候选面重建（被禁专家不进候选）；种子落盘幂等
- e2e：启停→路由 trace 断言；巡检扇出裁剪；**拷一个 mock 领域包进 experts/ →重载→名册出现→路由可达→删包→重载→消失**（零编译插拔验收闭环）；种子首次启动自动落盘；P0 条目禁用请求 403
- 前端 vitest：名册渲染/开关交互/注册表回退/错误清单展示

## 9. 迁移与文档

- 现有 `internal/agents/defs/**` + `agents.yaml` agents 列表 + `prompts/**` 一次性重组为 `seed/os-basics/` 包 + `_shared/`；旧 embed 加载路径移除，Registry/RoutingTable 加载源改为 experts/ FS（接口不变，intent.go 零改动）
- 消歧规则包内化：迁至 `seed/os-basics/disambiguation.yaml`（`_shared/agents.yaml` 仅留全局配置）——引用闭包锁定的前提
- 存量 e2e（54 项）必须保持全绿；新增 §8 场景
- 文档同步：README/SYSTEM_INTRO 更新平台定位；新增「领域包编写指南」（包格式+校验规则+冲突纪律），作为平台扩展点的对外契约文档

## 10. 决策记录

| 决策点 | 结论 |
|---|---|
| 可插拔能力范围 | 数据驱动名册 + 运行时启停（落库+路由+扇出全拦）+ 前端组件级插件，三者都要 |
| 启停语义 | 完整插拔：落库持久化，路由/消歧/扇出/链内四闸门全拦 |
| 保护边界 | pluggable 字段数据化（缺省 true），锁定语义见下方「基座语义」行 |
| 配置边界 | 页面管启停+重载，文件管定义（不做页面编辑词表/新建专家） |
| 平台化程度 | 全外置，二进制零专家；工具底座靠 mcp.servers 配置外置（已成立） |
| 首次运行 | init 种子落盘：embed 只存种子模板，落盘后运行时纯外置 |
| 专属 UI 机制 | 三层递进：通用卡片 → extra_fields 声明 → 注册表组件带回退（否决纯声明式与远程模块加载） |
| 编排链边界 | v1 包扩展点=叶子专家，巡检/故障/审批链平台内置；链数据化另立 spec（2026-09-10 审查修正） |
| 跨包冲突 | 同层失败、跨层警告+高优先级胜出（原「全量硬失败」会炸掉自由装包，审查修正） |
| 基座语义 | ask-ops 平台固定锁 + 引用闭包锁定（硬规则/消歧 target），替代固定三基座清单（审查修正） |
| P0 安全 | P0 条目默认 pluggable: false，安全红线不插拔（审查修正） |
| 消歧归属 | 消歧规则包内化（删包连同其消歧一起卸载），_shared 仅留全局配置（审查修正） |
