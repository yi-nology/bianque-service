# 专家粘性会话 + 自动化绑定专家（对标 OpenOcta 数字员工）设计

> 日期：2026-09-13。背景：OpenOcta 数字员工（docs/OPENOCTA_RESEARCH.md §2.5）扒开看是「会话模板 + 静态路由」，真价值两块——①跨轮跨入口统一会话身份（会话绑定员工，后续输入不重路由）；②cron 绑定员工执行。扁鹊专家体系的路由/治理/派发全面领先，缺的恰是这两块「身份」语义：现状每轮输入从头跑完整决策链（硬规则→消歧→P0→LLM→关键词→症状，internal/engine/scheduler/intent.go），多轮追问措辞稍歧义即改派他专家或触发反问；自动化触发只带 entry/input/host，与人工创建同路重路由，执行者身份隐式。本批次把两块真价值以「专家粘性」落地。extractSkill 式知识沉淀扁鹊已有（runbook_svc），IM 渠道维持独立路线不做。

## 1. 范围与非目标

**做**：
1. 路由决策链新增「粘性短路层」：会话绑定专家后，域内输入直派（跳过消歧/LLM/关键词/症状选路面），出域词表命中即回落全量链并改绑新落点。
2. 绑定两条入口：显式（Create 带 `expert_slug`；专家页「对话」入口、自动化表单选专家）+ 首轮自动粘（普通会话首轮路由产出专家落点后回写）。
3. 自动化任务加 `expert_slug` 字段：触发会话直派指定专家，空则维持现状。
4. IDL 字段 + hz 重生成 + 前端（专家页对话入口、会话绑定徽章、自动化执行专家下拉、决策树 pinned 层节点）。

**不做**（含理由）：
- 首轮粘性不做「出域需用户确认」：自动出域改派 + trace 留痕已可观测，交互确认打断多轮节奏。
- 不做专家级独立对话历史/人设模板：dialogueHistory 结构与回放面改动大，现有跨轮历史已覆盖，YAGNI。
- 不做 IM 通道 / OpenAPI key 入口：跨入口统一身份依赖新通道，独立立项。
- 权限模型、审批面、凭证面不变。

## 2. 语义规则（粘性层）

决策链改造分两条路径，无粘性路径与现状完全一致（层序不动）：

```
无 PinnedExpert（含存量会话）：
  ①硬规则 → ②消歧 → ③P0 → LLM → ④关键词 → ⑤症状   （现状原样）

有 PinnedExpert：
  ①硬规则 → ③P0 → clarify衔接（挂起时，确定性直派）→ 粘性判定：
      直派前查 Plugboard 可用性；不可用（停用/reload 窗口）→ 降级走全量链，不报错
      出域检查：输入命中【其他专家】的 P1 高区分度 route_keywords？
        否 → 直派 PinnedExpert，trace 记 layer=pinned, winner=true（本轮零 LLM 路由调用）
        是 → 粘性失效，接②消歧→LLM→④→⑤全量链；新落点回写 PinnedExpert
```

规则明细：
- **无粘性路径零改动**：普通会话在首轮自动粘回写之前，行为与今天逐字节一致；P0 先于消歧仅发生在粘性路径（守门更早更严，语义安全面只紧不松）。
- **出域词表零新配置**：复用各专家 `route_keywords`（P1 复合词本就高区分度）。「继续/然后呢」等空指输入无词命中 → 域内直派，正是多轮追问主场景。
- **显式绑定**：Create 带 `expert_slug` 时校验——slug 须在名册且未被四闸门停用，违规 400；通过则首轮跳过选路直派（trace 记「显式绑定」），此后语义同自动粘。
- **落点回写与清空**：路由决策产出后、派发前，单列 update（单会话单编排协程，无并发面）。首轮自动粘只粘真专家 slug（self/websearch/概念自答不粘）；出域后新落点非真专家 → 清空 PinnedExpert；clarify 消解的落点为真专家 → 同样回写（新粘性锚点）。
- **trace**：`pinned` 进 TraceNode.Layer 枚举；直派与出域均留痕，出域节点 detail 记命中词——控制台决策树可见「从 X 粘性出域改派 Y」与省掉的选路层。

## 3. 数据模型与 API

两列，均向后兼容（空 = 现状行为）：

| 模型 | 字段 | 语义 |
|---|---|---|
| `Session` | `PinnedExpert string`（size:64） | 空=未绑定；非空=粘性直派目标 slug |
| `Automation` | `ExpertSlug string`（size:64） | 空=按 entry 自动路由（存量不变）；非空=触发会话直派该专家 |

- `idl/session.thrift`：CreateSession 请求加可选 `expert_slug`。
- `idl/automation.thrift`：任务结构加 `expert_slug`（创建/更新/视图透传）。
- hz 重生成只加域文件字段，无新端点（无 register.go 追加坑）。
- `automation_suggest`（FR-11）槽位化 prompt 增加执行专家槽位，建议可产出 `expert_slug`。
- `fireSession` 透传 `ExpertSlug` → 会话创建；自动化显式指定即直派，未指定则首轮自动粘（与普通会话一致）。
- 通知投递面不动（FR-11/12 + webhook notifier 已有，非本次缺口）。

## 4. 前端

- 专家页（InventoryView 专家区）：每个可用专家加「对话」入口 → 带 `expert_slug` 创建会话并跳转时间线。专家页从纯运维面（启停/reload）扩展为对话入口——数字员工「跟谁聊」体验的对等物。
- 会话时间线头部：绑定专家徽章（PinnedExpert 非空显示；出域改派后跟随更新）。
- 自动化表单：加「执行专家」下拉，默认「自动路由」（=空值）。
- 决策树渲染：`pinned` 层节点复用现有 layer 样式机制加一档。

## 5. 测试矩阵

单测（scheduler / session_svc / automation_svc）：
1. 粘性直派：绑定后域内追问 trace 仅 hard/p0/pinned，无 llm/keyword 层。
2. 出域改派：命中他专家 P1 词 → 全量链接管，新落点回写。
3. clarify 优先：PendingClarify 挂起时粘性不参与。
4. P0 先于粘性：粘性会话内危险词（kill 类硬规则/P0）仍被守门。
5. 显式绑定校验：未知 slug / 停用专家 / stub → 400。
6. 停用降级：绑定专家被 SetEnabled(false) 后直派降级全量路由。
7. 首轮自动粘：普通会话首轮路由专家后回写；self/概念落点不粘。
8. 自动化：ExpertSlug 空=现状；非空=触发会话 PinnedExpert 预置。

e2e 新场景：显式绑定专家多轮对话（trace 断言）、自动化绑定专家触发直派、出域改派全链。
实弹验收：绑定 security-assistant 连续追问 3 轮，决策树 pinned 直派、路由 LLM 调用归零，token 与首字延迟对比基线下降。

## 6. 风险与兼容

- **首轮自动粘改变存量多轮行为**：话题漂移依赖出域词表召回。兜底三层——出域词表、专家自身 dispatch_allow 派发边、硬规则/P0 每轮必跑；错误方向代价 = 回到今天的重路由，不会更差。实弹需覆盖「patrol 粘住后问安全话题」漂移场景。
- **绑定专家停用竞态**：直派前查 Plugboard（§2 已覆盖），reload 换视图窗口内不报错。
- 存量数据零迁移：两列默认空 = 现状语义。
