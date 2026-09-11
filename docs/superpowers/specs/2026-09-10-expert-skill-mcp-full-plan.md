# 专家 / 技能 / MCP 三平面解耦 —— 完整版需求规划

日期：2026-09-10 ｜ 状态：**已交付（2026-09-11 评审修订后 A–F 全量实施**；A–D 见 CHANGELOG 批次七，E/F 见批次八） ｜
MVP：`2026-09-10-expert-skill-mcp-decoupling.md` ｜ 平台：`2026-09-10-pluggable-experts-design.md`

## 0. 与 MVP 的关系

| | MVP（已交付） | 完整版（本文） |
|---|---|---|
| 技能元数据 | version / maturity / requires_mcp / deprecated | + provides 能力标签、changelog 钩子 |
| 专家引用 | 裸名 skills 列表 | + 版本范围硬约束（文件基座）、optional 降级 |
| MCP 契约 | 无（仅 conf 装配） | + tool_manifest 声明工具面、min_version |
| 包依赖 | 无 | + pack.depends_on / provides |
| 血缘 | 三页反查字段（各自计算） | + AssemblyGraph（Lineage 单源）、impact diff、lineage 端点 |
| 弃用 | 窗口到期 reload 失败 | + 迁移指引 + reload 响应内 impact 提示（无推送通知机制） |
| 控制台 | 徽标 + 折叠字段 | + 血缘视图、影响面面板、契约校验清单 |

**不变铁律**：文件管定义、DB 管组合、页面管启停；Resync/reload 分流；
不新增运行时第四闸；治理链/审批不归包管。

## 1. 完整版目标（一句话）

> 任意一次「改工具 / 改方法论 / 改专家 / 装新领域包」在 reload 前后都能回答：
> **谁依赖我、依赖是否仍满足、不满足会降级还是失败、何时必须迁移。**

成功判据：

1. 新领域包（k8s/MySQL）从 0 到可路由，**零平台代码改动**，且契约自描述完整。
2. 删/改一个 MCP 工具，reload 给出**精确到技能+专家**的影响清单，而不是会话内静默降级才发现。
3. `_shared` 与包资产的爆炸半径、成熟度、弃用窗口在控制台一眼可见。
4. 包作者有可执行的 Playbook：迭代顺序、breaking 定义、弃用流程。

## 2. 分期路线

```text
Phase A  契约强化（2–3 天）     版本范围 / provides / 可选依赖
Phase B  MCP 工具面清单（3–5 天） tool_manifest + 对账 + min_version
Phase C  装配图与影响面（3–5 天） AssemblyGraph + impact + lineage API
Phase D  包级依赖与能力（2–3 天） pack.depends_on / provides 选型提示
Phase E  控制台体验（3–4 天）    血缘面板 / 影响面 / 契约清单页
Phase F  作者工具链（可选）      校验 CLI / mock 包 / CI 门禁
```

依赖关系：A→B 可并行；C 依赖 A+B 的字段；**D 只依赖 A/B 的字段**（加载期契约校验，不需要 C 的图；其控制台展示才消费 C 的 API）；E 依赖 C/D 的 API；F 随时可插。

---

## Phase A — 契约强化（接在 MVP 上）

### A1 专家侧版本范围（文件基座）

`agent.yaml`：

```yaml
skills:
  - name: security-ssh-attack
    version: ">=1.0.0 <2.0.0"   # semver 区间；缺省=任意
    optional: false             # true=缺失时警告降级，不 fail
  - log-analyzer-diag            # 裸名仍合法
```

**语义**（校验顺序钉死，消除挂摘交互的二义）

- 解析：`AgentDef.Skills` 从 `[]string` 升为 `[]SkillRef`（自定义 Unmarshal 兼容裸串）；运行时消费方继续读派生的名字列表，无波及
- **挂摘覆盖存在时**（该专家在 DB 有 skills_override）：整专家跳过版本区间校验，卡片标注「覆盖中，版本约束未校验」——挂摘优先原则的彻底化，**接受硬约束可被页面旁路**（页面管组合本就是铁律；要收紧约束必须改文件基座并 reset 覆盖）
- **无挂摘时**：库内技能 version ∉ 区间 → **失败**（文件基座声明了约束就必须满足）
  ——此条**有意推翻 MVP 决策**「文件基座不满足仅警告、不 400」（MVP §9）；推翻理由：完整版区间是显式声明（缺省无约束，存量包零波及），不再是 MVP 时代「怕误伤存量」的软提示场景
- optional 语义：引用的技能全库不存在时，`optional: true` → 警告 + 从有效集剔除（专家照常装配）；非 optional → 失败（现状）
- 区间语法：`>=1.0.0 <2.0.0`（空格=AND）；解析用 Masterminds/semver/v3 约束（语法 industry-standard；不满足时错误信息带期望区间/实际版本）

**验收**：无挂摘时区间不满足 reload 400；同一专家设挂摘后 reload 200 且卡片标注；裸名/满足区间 200；optional 缺失出警告且有效集不含它；挂摘后 used_by 仍正确。

### A2 技能 `provides` 能力标签（登记 + 展示）

```yaml
provides: [ssh-attack-detection]
```

- v1 仅登记：技能卡展示、`GET /skills` 返回、跨技能重复 provides → **警告**
- **不做**按能力自动选型（避免与 skills[] 名字引用双轨；选型见 Phase D 讨论）

### A3 包内 CHANGELOG 展示字段

- `pack.yaml` 可选 `changelog: CHANGELOG.md`
- 控制台包元数据展示链接/摘要（纯展示字段，无机制语义——措辞上的「钩子」仅指文件引用）；**不做**自动 semver 校验（人工纪律 + PR review）

### A4 校验矩阵补强（版本/区间校验在 service 层：agents 包不依赖 skills 包，拿不到库内版本——与弃用窗口检查同分层）

| 规则 | 级别 | 校验层 |
|---|---|---|
| skills[].version 区间语法非法 | 失败 | service（Reload） |
| 无挂摘 && 区间不满足已解析版本 | 失败 | service（Reload） |
| 有挂摘 && 区间不满足 | 跳过（卡片标注「覆盖中」） | service（Reload） |
| optional 技能全库缺失 | 警告 + 剔出有效集 | agents（存在性检查处，已有 warns 通道） |
| 非 optional 技能缺失 | 失败（现状不变） | agents |
| provides 重复（跨技能） | 警告 | service（Reload） |

---

## Phase B — MCP 工具面清单（tool_manifest）

### B1 声明文件

```yaml
# experts/_shared/mcp/<server>.yaml   或   <pack>/mcp/<server>.yaml
name: security-assistant
version: 1.3.0
description: 只读安全采集
tools:
  - name: collect_security_logs
    desc: 按类型采集安全日志
  - name: grep_file
    desc: 目标机只读检索
```

- **可选**：无清单 = 现状（授予反查推导）
- **同名规则（多包冲突钉死）**：`_shared/mcp/<server>.yaml` 为基线；**单个**包内同名清单**覆盖**基线，覆盖是**整文件替换**不是 merge（「扩展平台清单」= 拷出全量再增改，避免半份清单漂移）；**两个及以上包**声明同名 server 清单 → 冲突警告 + 按包名字典序第一个生效（确定性、可测试；两包真争同一 server 的工具面属治理问题，警告暴露给人裁决）
- conf `mcp.servers` 仍是**装配事实源**；清单是**契约事实源**

### B2 对账规则

| 场景 | 级别 |
|---|---|
| `tools.allow` ⊄ manifest（有清单时） | 警告 |
| `requires_mcp.tools` ⊄ manifest | 警告 |
| `min_version` > manifest.version | **警告**（专家 tools / 技能 requires 均可声明）——**原稿为失败，评审降级**：版本是纸面契约记录（B3），拿纸面数据打挂 reload 与「真实装配缺失仅警告」（requires_mcp server 未配置）轻重倒置；先警告实跑一个版本，若漂移确凿再升失败（决策记录 §7） |
| manifest 存在但 conf 未配置 server | 警告（包可装、能力降级） |

`agent.yaml`：

```yaml
tools:
  - server: security-assistant
    min_version: "1.0.0"
    allow: [collect_security_logs]
```

技能 frontmatter：

```yaml
requires_mcp:
  - server: security-assistant
    min_version: "1.2.0"
    tools: [collect_security_logs]
```

### B3 运行时诚实边界

- **不**在派发时查 manifest（避免双闸门）；会话内工具可见性仍由 allow + MCPDisabled 决定
- MCP 页展示「声明面 vs 授权面」差集；未声明工具用灰色 Tag 标出
- 版本是**人工/进程侧维护的契约记录**，不是运行时探测结果——文档必须写明

### B4 kyaiops-tools 侧（建议，非阻塞）

- server 支持时导出 `tools/list` JSON schema，CI 与 manifest 对账
- 平台不强制；属工具面仓库纪律

**验收**：装 manifest → allow 超集出警告；min_version 不满足出警告（原稿 400，评审降级见 B2）；
无 manifest 行为与现网一致。

---

## Phase C — 装配图与影响面

### C1 AssemblyGraph（进 Snapshot，不倒依赖）

在 `service` 层组装（**不**塞进 `agents` 包，避免依赖 conf/DB）：

```go
// service/lineage.go（建议）
type Lineage struct {
    Experts map[string]ExpertEdges // slug → skills/tools
    Skills  map[string]SkillEdges  // name → used_by / requires_mcp
    MCPS    map[string]MCPEdges    // server → granted_by / used_by_skills / manifest
}
```

- 数据源：Snapshot.Reg + Skills + SkillsOverride + mcp conf/manifest + MCPDisabled
- 随 reload/Resync 重建（Resync 改变挂摘/禁用，used_by 边随之变）；**可序列化**进 API 响应
- **Lineage 是 used_by/granted_by 等反查字段的单一事实源**：现有三 list API 的反查字段保留（前端兼容），但改由 Lineage 供给，消灭「两处各算一份必然漂移」（评审修正：原稿两路并行计算）

### C2 impact diff（reload 双快照）

- 进程内保留 `prevLineage`（内存即可；重启后首帧无 diff，属预期）
- **双副本部署注记**：prev 基线是每副本进程内独立的——impact 只出现在受理 reload 的副本，或双副本各报一遍，属预期语义（文件系统共享时第二副本 Resync 后无 diff 基线，不重报；不引入跨副本 diff 协调，成本不值）
- reload 成功后 diff：技能 version/maturity 变化、工具面增减、引用边增减、弃用状态跃迁
- impact 以**结构化对象**进 reload 响应新字段（非拼进 warnings 字符串），warnings 仍保留人读摘要行：

```json
{
  "type": "impact",
  "skill": "security-ssh-attack",
  "from": "1.1.0", "to": "1.2.0",
  "used_by": ["specialists/security-assistant"],
  "mcp_tools": {"added": ["grep_file"], "removed": ["collect_security_configuration"]}
}
```

### C3 Lineage API

- `GET /api/v1/lineage?focus=<slug|skill|server>` → 邻接子图（1 跳，可 `depth=2`）
- 现有三 list API 继续保留反查字段（前端兼容），**实现改读 Lineage**（单源，见 C1）
- 工程注记：新端点走既有链路——thrift IDL 增方法与结构 → `make idl-gen` 重新生成 biz 三层 → handler 手写边界组装（与 experts/skills/mcp 同构）；工期已计入 Phase C 估算

**验收**：改技能 version → reload → impact 可见；删 manifest 工具 → 警告+impact；
lineage 焦点查询返回正确邻接。

---

## Phase D — 包级依赖与能力

### D1 pack.yaml

```yaml
api_version: 1
name: k8s
version: 0.2.0
depends_on:
  skills:
    - name: diagnosis-sop
      version: ">=1.0.0"
  mcp:
    - name: ask-ops
      min_version: "1.0.0"
provides:
  skills: [k8s-node-diagnosis]
  experts: [specialists/k8s-analysis]
changelog: CHANGELOG.md
```

**与专家级引用的关系**

- `depends_on` = **包声明的环境前提**（装这个包需要什么）
- 专家 `skills[]` / `tools[]` = **实例装配**（这个专家实际用什么）
- 二者都校验；`depends_on.skills` **不**自动注入专家（避免双源写技能列表）
- `provides` 仅索引/展示；D2 可选消费
- **语义分级**（悬空/未配置/版本不满足分开定，不笼统「都校验」）：

| depends_on 场景 | 级别 |
|---|---|
| skills[].name 全库不存在（悬空） | 失败 |
| skills[].version 区间不满足 | 失败（与 A1 同语义；挂摘不影响包级前提） |
| 区间语法非法 | 失败 |
| mcp[].name 未在 conf 配置 | 警告（与 requires_mcp 同哲学：能力降级不挡加载） |
| mcp[].min_version > manifest.version | 警告（与 B2 同级：纸面契约记录） |

> 注：本 Phase **有意推翻 MVP 决策**「pack.depends_on/provides 不做（双源必漂移；provides 无消费者）」。
> 当时的两点担忧现在的回应：① 双源漂移——depends_on 与专家实例装配职责不同（环境前提 vs 装配），
> 各自校验 + Lineage 使漂移可见，且 depends_on 不注入（不产生第二份生效列表）；② provides 无消费者——
> A2 登记 + D2 展示即消费者（人工选型辅助），自动路由被决策记录锁死不做的背景下，登记/展示就是终态消费。

### D2 能力提示（仍不做自动路由）

- 技能卡：同 `provides` 多实现 → 「另有 N 个实现」
- 挂摘弹窗：按 provides 分组浏览（辅助人工选型）
- **明确不做**：IntentRouter 按能力派发（与词表/LLM 面双轨，治理成本高）

**验收**：depends_on 悬空失败/未配置警告；provides 进 API；挂摘分组展示。

---

## Phase E — 控制台体验（✅ 2026-09-11 交付：批次八）

| 项 | 说明 |
|---|---|
| 血缘折叠增强 | 专家/技能/MCP 卡片「依赖·被依赖」双向 + 跳转对侧 |
| 影响面面板 | reload 结果 Drawer：impact 列表 + 逐条定位包/文件 |
| 成熟度总览 | 名册顶栏统计（experimental/stable/frozen/deprecated 计数） |
| 契约校验清单 | 技能/专家详情展示未满足的 version/min_version/manifest 差集 |
| 弃用迁移条 | deprecated 卡片置顶黄条：替代 + 剩余天数 + 「仍被 X 引用」 |

不做：独立血缘大图页、远程技能市场、在线新建专家表单。

---

## Phase F — 作者工具链（✅ 2026-09-11 交付：批次八；pack-lint/骨架包/Playbook/check 门禁）

- `scripts/pack-lint`：只读校验 experts/（与 reload 同一套矩阵，本地可跑）
- mock 领域包模板：`docs/examples/k8s-pack-skeleton/`
- CI：PR 改 seed → pack-lint + go test + e2e P9
- 文档：`PACK_GUIDE.md` 增补「迭代 Playbook」（MCP→Skill→Expert→Pack→Reload + 弃用两段式）

---

## 3. 跨阶段契约总表

| 资产 | 字段 | 阶段 |
|---|---|---|
| SKILL.md | name/description/mode | 已有 |
| SKILL.md | version/maturity/requires_mcp/deprecated | MVP |
| SKILL.md | provides | A |
| SKILL.md | requires_mcp.min_version | B |
| agent.yaml | skills[] 裸名 | 已有 |
| agent.yaml | skills[].version/optional | A |
| agent.yaml | tools[].min_version | B |
| tool_manifest | name/version/tools[] | B |
| pack.yaml | depends_on/provides/changelog | D |
| Snapshot/API | Lineage / impact / lineage 端点 | C |

## 4. 风险与回退

| 风险 | 缓解 |
|---|---|
| 版本范围过严导致存量包装不上 | 缺省无约束；仅显式声明才 fail；错误信息带期望/实际 |
| manifest 与真实 server 漂移 | 文档标明契约记录；B4 CI 对账可选；差集警告 |
| impact 误报噪音 | 仅 diff 可观察字段；无变化不产出 impact |
| AssemblyGraph 拖慢 reload | 内存组装 O(专家+技能+server)；无 IO |
| 能力路由诱惑 | 决策记录再次锁死：不做自动选型 |
| 跨阶段字段膨胀 | 每阶段可独立发版；后阶段字段全部 optional |

## 5. 建议实施顺序（可交付切片）

1. **切片1（A）**：SkillRef 版本区间 + optional + provides 登记 —— 纯加载器/校验
2. **切片2（B）**：manifest 加载 + 对账 + min_version —— 与 A 可并行
3. **切片3（C）**：Lineage 组装 + impact + lineage API —— 吃 A/B 字段
4. **切片4（D+E）**：pack 依赖 + 控制台面板 —— 产品可见增量最大
5. **切片5（F）**：pack-lint + 文档 Playbook —— 作者体验

每片验收：单测 + reload 场景 + e2e 增量（P9 扩展）+ 手工控制台路径。

## 6. 明确不做（完整版仍排除）

- 按 `provides` 自动路由/替换专家
- 页面在线编辑 agent.yaml 路由词表
- 远程技能/包仓库与拉取安装
- 运行时第四闸（requires_mcp 拦截派发）
- MCP 进程热升级/断连重连（仍 conf 重启）
- 把编排链/扇出成员一并数据化（属另一 spec）

## 7. 决策记录（完整版；2026-09-11 评审修订以 ★ 标注）

| 决策点 | 结论 |
|---|---|
| 分期 | A 契约 → B 工具面 → C 装配图 → D 包依赖 → E 控制台 → F 工具链 |
| 版本范围失败条件 | 仅文件基座显式区间不满足才 fail |
| ★ 挂摘 × 区间校验顺序 | 有挂摘 → 整专家跳过区间校验（接受页面旁路，硬约束要收紧必须改文件+reset）；无挂摘 → 区间不满足 fail。**推翻 MVP「文件基座不满足仅警告不 400」**：完整版区间是显式声明、缺省无约束，无存量误伤面 |
| ★ 区间语法与解析 | `>=1.0.0 <2.0.0` 空格=AND；Masterminds/semver/v3；版本/区间校验在 service 层（agents 不依赖 skills 包，分层与弃用窗口检查一致） |
| manifest 归属 | `_shared` 或包内，可选 |
| ★ manifest 同名冲突 | 包覆盖 `_shared` = 整文件替换（非 merge）；包间同名 = 警告 + 包名字典序第一生效 |
| ★ min_version 违约级别 | **警告**（原稿失败）：纸面契约记录不打挂 reload，与「真实装配缺失仅警告」轻重对齐；实跑一版后复盘是否升失败 |
| 版本语义 | 契约记录，非运行时探测 |
| Lineage 所在层 | service（可读 conf/manifest），不进 agents |
| ★ Lineage 单源 | used_by/granted_by 等反查字段以 Lineage 为单一事实源，三 list API 改读它（消灭双份计算漂移）；随 reload/Resync 重建 |
| impact 基线 | 进程内 prev；重启首帧无 diff；★ 双副本各自 diff 属预期，不做跨副本协调 |
| ★ impact 载体 | reload 响应新增结构化 impact 字段（warnings 保留人读摘要） |
| ★ pack.depends_on/provides | **推翻 MVP 砍除决策**：职责分离（环境前提 vs 实例装配）+ 不注入 + Lineage 可见化回应「双源漂移」；登记/展示即 provides 的消费者；语义分级见 D1 表 |
| 能力 | 只登记/展示，不自动选型 |
| 运行时闸门 | 仍不新增 |
