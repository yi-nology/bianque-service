# 专家 / 技能 / MCP 三平面解耦与可追溯迭代设计（MVP）

日期：2026-09-10 ｜ 状态：已实施（MVP：M1–M4 后端+种子+前端；M5 到期强制已接 reload；e2e P9） ｜ 前置：`2026-09-10-pluggable-experts-design.md` ｜ 完整版：`2026-09-10-expert-skill-mcp-full-plan.md`

> 评审记录：初稿全量范围经批判性评审后收束为 MVP。砍掉 tool_manifest / pack.depends_on /
> 独立 AssemblyGraph / impact diff / provides；frontmatter 升级为 yaml.v3；
> 页面挂摘与版本范围冲突时挂摘优先（软提示）。决策见 §9。

## 0. 问题陈述

平台化之后，专家已是外置领域包、技能已是自由组合资产、MCP 已是配置外置工具底座。
真正的痛点不是「能不能插拔」，而是**三类资产各自迭代时彼此看不见**：

| 耦合点 | 现状 | 后果 |
|---|---|---|
| 技能 → MCP 工具 | 散文写在 SKILL.md「## MCP Tool」段，平台不可见 | 血缘断；改工具面时技能侧无预警 |
| 技能无版本/成熟度 | 只有 name/description/mode | `_shared` 一改全包承压，无法灰度/弃用 |
| 血缘不可见 | 技能页仅有 used_by，专家/MCP 页依赖不完整 | 无法回答「改这个会波及谁」 |
| 弃用无窗口 | 直接删或改名 | 引用方静默失效 |

**MVP 目标**：让「改一个技能时知道波及谁、何时该弃用、共享资产不可随便动」成立。
工具面对账、包级依赖、变更影响 diff 留待后续批次。

## 1. 三平面模型（职责边界不变）

| 平面 | 负责 | 不负责 |
|---|---|---|
| Expert | 意图路由、领域判读、报告协议、派发边界 | 具体采集手法、工具进程 |
| Skill | 可复用诊断方法论、触发条件、**显式声明用到的 MCP** | 路由词表、编排、审批 |
| MCP | 工具进程、采集/执行能力、server 端安全门 | 诊断逻辑、报告格式 |

三平面只通过声明式契约引用；散文可保留作人读文档，但**校验与血缘只认 frontmatter/结构化字段**。

## 2. 元数据升级（MVP 只动 Skill）

### 2.1 Skill frontmatter（yaml.v3 解析）

```yaml
---
name: security-ssh-attack
description: 检测 SSH 暴力破解与异常登录…
mode: on_demand                 # static | on_demand（已有）
version: 1.2.0                  # SemVer；缺省 0.0.0
maturity: stable                # experimental | stable | frozen | deprecated
                                # 缺省：包内=experimental；_shared/=frozen（loader 强制）
deprecated:                     # 仅 maturity=deprecated 时生效
  replaced_by: null             # 替代技能名（可空）
  remove_after: 2026-12-31      # YYYY-MM-DD；必填（弃用窗口终点）
requires_mcp:                   # 机器可读 MCP 依赖（血缘 + 配置存在性）
  - server: security-assistant
    tools:                      # 本技能用到的工具名；仅供血缘展示与人工对账
      - collect_security_logs
      - grep_file
---
```

**解析器变更（硬约束）**

- `parseFrontmatter` 从行式 `key: value` 改为 **yaml.v3** 解析整段 frontmatter。
- **mode 写回 / 正文围栏编辑**必须同步改造：不能正则替换单行，改为「结构化读 → 改字段 → yaml 序列化写回 frontmatter → 保留 body」。
- frontmatter 非法 YAML → fail-fast（与现 mode 非法同哲学）。

### 2.2 Expert `agent.yaml`（MVP 可选增强）

```yaml
skills:
  - name: security-ssh-attack
    version: ">=1.0.0 <2.0.0"   # 可选；仅约束【文件基座】
  - log-analyzer-diag            # 裸名仍合法（无版本约束）
```

- **版本范围只约束 agent.yaml 文件基座**；页面挂摘（`skills_override`）优先，**不做硬拒绝**，
  卡片标注「覆盖中，版本约束未校验」。
- 解析：`[]string` 与 `[]{name,version,optional}` 兼容（yaml 自定义 Unmarshal 或加载期归一）。
- **MVP 不加** `tools.min_version`（无 tool_manifest 可对账）。

### 2.3 明确不做（MVP 边界）

| 砍掉 | 原因 |
|---|---|
| MCP tool_manifest | 无运行时真实工具面对账源；先靠血缘展示 + 人工纪律 |
| pack.depends_on / provides | 与专家级 `skills[]` 双源必漂移；provides 无消费者 |
| 独立 AssemblyGraph 类型 / impact diff | 跨包边界未理顺；重启无 diff 基线 |
| skill `owner` / `since` | 无强制消费者，纯漂移源 |
| 「experimental 不进巡检扇出」 | 扇出成员是 expert 且 scheduler 硬编码，规则错位 |

## 3. 血缘（复用现有反查，不新建图类型）

在**已有** API 上补字段，不新开 `/lineage` 端点、不新增 Snapshot 结构：

| API | 新增字段 |
|---|---|
| `GET /api/v1/skills` | `version` `maturity` `requires_mcp[]`（server+tools）`deprecated`；`used_by` 已有 |
| `GET /api/v1/experts` | 技能解析结果 `skills[]`：`{name, version, source, maturity, overridden}`；`overridden=true` 时附 `version_constraint_unmet` 布尔（挂摘覆盖时对文件基座约束的偏离提示） |
| `GET /api/v1/mcp` | `used_by_skills[]`（由 requires_mcp 反查）；`granted_by` 已有 |

前端：三页卡片折叠「依赖 / 被依赖」；成熟度徽标（⚗ experimental / 无 stable / ❄ frozen / ⚠ deprecated）；
弃用 tooltip 含 `replaced_by` 与 `remove_after`。

数据源仍是 Snapshot（Skills Library + Reg + SkillsOverride + conf），**service 层组装**，
不把 MCP conf 塞进 agents 包（避免倒依赖）。

## 4. 成熟度与弃用

| 级别 | 允许的变更 | 平台行为 |
|---|---|---|
| `experimental` | 任意 breaking | ⚗ 徽标 |
| `stable` | minor 可扩展；breaking 须先 deprecated | 正常 |
| `frozen` | 只修缺陷与安全 | ❄ 徽标 |
| `deprecated` | 只修致命缺陷 | ⚠ + 替代/窗口提示；被引用 → 警告 |

**缺省规则（loader 强制，不靠人写）**

- 路径 `_shared/skills/**` 且 frontmatter 无 `maturity` → **frozen**
- 其它路径无 `maturity` → **experimental**
- 种子可显式写 `maturity`，但 loader 缺省才是保护真源

**弃用两段式**

1. 标记 `maturity: deprecated` + `remove_after: YYYY-MM-DD`（可继续被引用，reload 警告）
2. 到期日之后 reload：**仍被引用 → 失败**（逼迁移）；无引用 → 允许删除

`remove_after` **只支持日期**（`YYYY-MM-DD`），不再支持版本号二义。

## 5. 校验矩阵扩展（reload）

| 规则 | 级别 | 说明 |
|---|---|---|
| frontmatter 非法 YAML | 失败 | 解析失败即拒 |
| `version` 非 SemVer（若填写） | 失败 | 缺省 0.0.0 合法 |
| `maturity` 枚举外 | 失败 | 四级 |
| `deprecated` 时缺 `remove_after` 或非日期 | 失败 | 弃用必须有窗口终点 |
| `remove_after` 已过期且仍被引用 | 失败 | 逼迁移 |
| 被引用技能 `maturity: deprecated` | 警告 | 不阻断 |
| `requires_mcp[].server` 未在 `mcp.servers` 配置 | 警告 | 配置缺失不挡加载（能力降级已有哲学） |
| 专家文件基座 `skills[].version` 范围不满足 | 警告 | **MVP 不失败**（挂摘优先原则下避免误伤）；血缘页高亮 |
| `_shared` 技能被修改（相对上一快照 hash 变） | 警告 | 爆炸半径提示，不阻断 |

错误定位保持：`包/文件/字段: 消息`。

## 6. 运行时语义

- **不改**三道前置闸 + runAgentStep 兜底闸
- **不改** Resync / reload 分流
- `requires_mcp` **仅静态**：加载期校验 + 血缘展示；不新增派发拦截
- 挂摘覆盖后：`used_by` 以有效技能集为准（现 `inventory_svc.Skills` 已含 override，保持）
- mode / 正文编辑写回：升级为结构化 frontmatter 读写（见 §2.1）

## 7. 迁移

| 步骤 | 动作 | 兼容 |
|---|---|---|
| M1 | frontmatter 解析改 yaml.v3 + 写回改造；新字段可选 | 存量可 reload；单测覆盖 mode 写回 |
| M2 | seed 技能补 `version` + 显式 `maturity`（安全检测→stable；diagnosis-sop/log-analyzer-diag→frozen） | 仅元数据 |
| M3 | seed 技能补 `requires_mcp`（从「## MCP Tool」散文人工摘录） | 血缘可用 |
| M4 | 前端徽标 + 折叠血缘 + API 字段 | 纯展示 |
| M5 | 过期弃用强制（可先仅警告一个版本，再升失败） | 治理收紧 |

M1 一个 PR；M2–M3 数据批次；M4 前端；M5 可开关。

## 8. 验收

- 单测：yaml frontmatter 解析（嵌套 deprecated / requires_mcp）；非法 YAML fail-fast；
  `_shared` 缺省 frozen / 包内缺省 experimental；弃用窗口（缺 remove_after / 过期仍被引用）；
  version 范围求解与文件基座警告；mode 写回保持 body 不变
- e2e：改技能 maturity/version → reload → `GET /skills` 可见；过期弃用仍被引用 → reload 400；
  挂摘覆盖 → experts API 标 overridden
- 手工：三页血缘折叠；frozen/⚠ 徽标；mode 切换后正文未损坏

## 9. 决策记录（含评审修正）

| 决策点 | 结论 |
|---|---|
| v1 范围 | **MVP**：仅 Skill 元数据 + requires_mcp + 血缘反查字段 + 弃用窗口 |
| frontmatter | **升级 yaml.v3**；同步改造 mode/正文围栏写回 |
| `_shared` 缺省 | **loader 路径强制 frozen**，不依赖种子手写 |
| 挂摘 vs 版本范围 | **挂摘优先**；文件基座不满足仅警告 + UI 提示，不 400 |
| remove_after | **仅日期** `YYYY-MM-DD` |
| MCP version / manifest | MVP 不做；requires_mcp 不校验工具名是否真实存在 |
| 装配图 / impact | 不做；血缘走 service 层组装现有 Snapshot |
| pack.depends_on / provides | 不做（双源/无消费者） |
| experimental 与扇出 | 删除该规则（错位） |
| 运行时闸门 | 不新增；requires_mcp 静态 |
