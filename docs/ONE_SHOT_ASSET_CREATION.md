# 一句话创建资产（skill / 专家 / 包）—— 平台侧设计

> 状态：设计稿（批次四百六十三）
> 目标：把「一句话造资产」从**本地文件操作**升级为**平台产品能力**——用户说一句自然语言，平台生成草稿、用户确认、落盘、热生效。

## 0. 为什么现在做

MCode 侧的「一句话创建」已落地并实测通过（`~/.minimax/skills/maker/`）：一句话 → 推断规格 → 写文件 → **用加载器同款校验器验** → 读回来自证 → 回报生效口径。这套流程验证了三件事，是本设计的地基：

1. **生成 ≠ 生效**：落盘后必须自证，且要说准"可按名加载"与"可自然语言触发"两个时机。
2. **校验器必须与加载器同源**：用 `akskill.ParseRichFrontmatter` + `meta.Validate()` 校验的草稿，才能保证落盘后真能被装载器读进来。平台侧照搬此纪律。
3. **用户的一句话是不可信输入**：与会话素材同级，提示注入防护不能省。

平台侧当前只有一半能力：

| 资产 | 现有入口 | 缺口 |
|---|---|---|
| skill | `POST /api/v1/skills`；`POST /api/v1/sessions/:id/distill`（从**已发生的会话**取料） | 缺"从自然语言"入口；distill 的原料必须是一次成功的会话，不能凭空造 |
| 专家 | **无创建 API**——手写包目录 + `POST /api/v1/experts/reload` 重扫 | 缺创建 API + 缺自然语言生成 |
| 包 | **无创建 API**——只有 `internal/agents/seed/` 快照 + hub 同步 | 同上 |

## 1. 四段式闭环

```
一句话 ──▶ ①路由 ──▶ ②生成 ──▶ ③确认 ──▶ ④落盘 + 自证
          类型/包归属   LLM 产出   草稿不落盘   校验器验 + 生效
```

**③是硬闸**：草稿接口永不落盘。落盘只发生在用户确认之后的那一次调用。这一条不能省——`experts/` 是运行时目录，一句话生成的东西直接落进去会变成脏数据源。

## 2. 新增接口

### 2.1 `POST /api/v1/assets/draft` —— 统一草稿口

```jsonc
// 请求
{
  "type": "skill | expert | pack",
  "intent": "用户那句自然语言",
  "pack": "os-basics"        // expert/pack 可选：目标包；skill 可选：归属包
}

// 响应
{
  "type": "expert",
  "mock": false,             // true = LLM 不可用时的占位草稿，UI 必须显式标注
  "draft": { /* 类型相关字段，见 §3 */ },
  "warnings": ["route_keywords 与现有专家 security-assistant 重叠 3 个"]
}
```

**草稿不落盘、无状态**。前端确认后，把 `draft` 里的字段直接喂给对应类型的创建接口——不需要 draft token、不需要服务端暂存草稿。幂等由创建接口的 409 承担。

### 2.2 类型相关的落盘接口

| 类型 | 接口 | 状态 |
|---|---|---|
| skill | `POST /api/v1/skills` | **既有**，复用 |
| expert | `POST /api/v1/experts` | **新增** |
| pack | `POST /api/v1/packs` | **新增** |

新增的两个接口的参数 = 对应落盘格式的完整字段（见 §3），与 `pack.yaml` / `agent.yaml` 一一对应。

## 3. 各类型的生成产物与校验

**核心纪律：生成产物必须用「运行时加载器同款解析器」校验。** 校验器与加载器不同源 ⇒ 草稿能过校验、落盘却装载失败 ⇒ 用户看到的是「保存成功但专家不出现」。

| 类型 | 产物 | 校验器 |
|---|---|---|
| skill | SKILL.md（frontmatter + 正文） | `akskill.ParseRichFrontmatter` + `meta.Validate()`（加载器同款） |
| expert | `<pack>/<slug>/agent.yaml` + `prompt.md` | `internal/agents` 里解析 `pack.yaml` / `agent.yaml` 的**同一套** loader |
| pack | `<pack>/pack.yaml` | 同上 + pack-lint |

### 3.1 专家的 agent.yaml 是 18 字段，不是 3 字段

现实约束：`internal/agents/seed/os-basics/security-assistant/agent.yaml` 有 slug / name / layer / kind / status / temperature / max_iterations / prompt_file / prompt_includes / skills / tools / dispatch_allow / route_priority / route_keywords / route_group / route_desc / domain / symptoms / pluggable。

⇒ LLM 生成 agent.yaml 时**必须给默认值策略**，而不是逐字段自由发挥：

- 必填且无默认值：`slug`、`name`、`layer`、`kind`、`prompt_file`
- 可默认：`status: active`、`temperature: 0.1`、`max_iterations`、`dispatch_allow: []`、`pluggable: false`
- **派生而非生成**：`route_keywords` / `symptoms` / `domain` 从专家用途反推；`tools` **留空**（新专家不该自带 MCP 工具授权——工具面要显式授予，见 AGENTS.md 插件容器纪律）
- `prompt_includes` 默认空；引用 `_shared/prompts/*` 需校验文件真存在

### 3.2 路由重叠检查（落盘前的必检项）

新专家的 `route_keywords` / `symptoms` 若与现有专家重叠，扁鹊的语义路由会**随机命中**，表现是"专家抢单"且难以复现。

⇒ 落盘前必须跑一次与 `internal/agents/routing.go` 同款的重叠检查，重叠项作为 `warnings` 随草稿返回。**警告不阻断**（用户可能就是要扩展既有专家），但必须让人看见。

## 4. 复用的积木（全部已在本仓验证）

`internal/service/runbook/runbook_svc.go` 里那套就是平台侧的生成骨架，逐件复用：

| 积木 | 用法 |
|---|---|
| `llm.ModelRouter`（slug `platform/runbook-distill` → 新开 `platform/asset-draft`） | 生成走平台模型链 |
| `llm.AuxBudget` | 辅助调用预算闸（生成是 best-effort 增益件，打满即跳过） |
| `akskill.ParseRichFrontmatter` + `meta.Validate()` | skill 草稿校验 |
| `escapeMaterial` + `<session_material>` 定界符 | **intent 与会话素材同级不可信**，必须做提示注入防护 |
| `stripFence` / `slugify` | 剥围栏 / 命名规整 |

新增代码应落在 `internal/service/assetdraft/`（新包），与 `runbook` 平级——两者共用积木但职责不同（runbook = 从会话提炼，assetdraft = 从自然语言生成）。

## 5. 落盘位置与内容单源

- 平台创建的资产落在**运行时目录** `experts/<pack>/...`，由 reload 生效。
- ⛔ **不进 `internal/agents/seed/`**——那是 hub 同步快照，直接改会被下次 `seed-sync --apply` 覆盖。
- 要进仓的内容走：hub 仓 → `bq-markettool seed-sync --hub <hub> --apply` → pack-lint → go build。平台创建的资产要入库，同样走这条路，不能从平台侧直接写仓内 seed 目录。

## 6. 权限面

- skill：`PermSkillManage`（既有）
- expert / pack：**需新权限**（建议 `PermExpertManage` / `PermPackManage`）。复用 `PermSkillManage` 会让"能建技能的人也能建专家"，范围过大。

## 7. 失败形态

| 情形 | 表现 | 处置 |
|---|---|---|
| LLM 不可用 / mock 模式 | 占位草稿 | `mock: true` 必须回传，UI 显式标注"占位草稿"。**不能让占位物冒充正常产物**（AGENTS.md：mock 模式要显式化） |
| 草稿 schema 校验失败 | 草稿不出 | 重试一次；仍失败则返回结构化错误，不落盘 |
| 名字冲突 | 409 | 与现有 `CreateSkill` 同口径 |
| 落盘成功但 reload 失败 | 资产在盘上但不生效 | **回滚落盘** + 明确报错。不能留半产物（半成品 = 下次 reload 会加载到一个半残专家） |
| 路由重叠 | 新专家抢单 | 落盘前 warnings 提示，不阻断 |

## 8. 批次拆分（建议）

| 批次 | 内容 |
|---|---|
| A | `POST /api/v1/assets/draft`（**只做 skill**）+ 复用 Runbook 积木 + IDL `asset.thrift` + 契约测试 |
| B | 专家草稿生成 + `POST /api/v1/experts` + reload 联动 + 路由重叠检查 |
| C | 包草稿生成 + `POST /api/v1/packs` |
| D | 控制台「一句话创建」面板 + 草稿预览/确认流 + 路由重叠警告展示 |

每批独立可交付、可回滚。A 批就能兑现"一句话创建 skill"，B 批兑现"一句话创建专家"。

## 9. IDL 与前端

- 新增 `idl/asset.thrift`（AssetType / AssetDraftReq / AssetDraftView）、`idl/expert.thrift`（CreateExpertReq/View）、`idl/pack.thrift`（CreatePackReq/View）。
- ⚠️ **改 IDL 必须 `make idl-gen && make ts-gen` 成对跑**，漂移由 biz/handler/bianque 的 TS 契约测试拦截。
- ⚠️ 改 `web/` 后 **`make console-build` 与 go build 必须成对**——控制台 embed 进二进制，只跑一边就是跑旧产物。
- 前端 HTTP 只经 `web/src/api` 客户端。

## 10. 与 MCode 侧 maker 的关系

MCode 侧的 `maker` 技能（本地造资产）与本设计（平台造资产）是**两层**，不是同一件事的两种写法：

- maker = 造**本机**的 skill / agent，供本地开发用
- 本设计 = 造**平台里**的专家 / 技能 / 包，供平台用户用

两者共用同一套原则：**生成 → 同源校验器验 → 确认 → 落盘 → 自证**。maker 已把这套流程在真实环境跑通，平台侧照搬即可——但平台的落盘面、权限面、审核面是平台自己的，不能照搬本机那套（尤其：**本机落盘是即时的，平台落盘涉及 reload 与多租户**）。
