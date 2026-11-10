# 控制台适配后端能力 · 设计档（批次五百五十六）

- 日期：2026-11-11
- 状态：待评审
- 范围：`web/src` 控制台前端 + 必要的 IDL/handler 侧配合
- 承接：批次五百一十「会话页深度重构」（设计档 `2026-11-07-console-session-page-rebuild-design.md`，
  状态仍为「待审」；P1/P2 已落代码，P3/G3 未落地）

---

## 0. 用户裁定（2026-11-11）

1. 范围=**架构重构优先**（C）：先做会话页投影单源，再补零出口能力；
2. 零出口能力的优先级顺序：**B→D→E→A→C**（见 §3）；
3. 交付纪律：**全量门禁 + 台账回填 + 每项单独提交**。

---

## 1. 现状（两跳实测，非推测）

### 1.1 覆盖面已经很高

实测方法：`biz/handler/**` 的 `@router` 注解抽后端路由表（190 条），
抽 `web/src/api/**` 的客户端函数与其路径，再抽组件层的引用。

| 指标 | 实测值 |
|---|---|
| 后端路由总数 | 190 |
| 被前端 API 客户端函数命中的 | 171 |
| IDL 字段总数（thrift struct） | 1423 |
| IDL 字段未被 web/src 引用 | 21（集中在 `WecomCallbackQuery`/`FieldDefView`，无 UI 价值） |

**结论：缺口不是「大面积没接」**，而是**一批后端已实现的能力在界面上找不到出口**。
这决定了本轮不做「补全量端点」的蠢工，只做「零出口」的精准收口。

### 1.2 真缺口清单（已逐条核实，排除误报）

误报已排除：`/audit-log/verify`、`/users`、`/overview/activity`、`/sessions/:id/brain-narrative`、
`/hosts/probe` 等因路径模板拼接（`${BASE}/xxx${qs}`）被脚本漏判，逐条读源码后确认**已有 UI 出口**。

| # | 能力 | 后端端点 | 后端语义（源码核实） | 前端现状 |
|---|---|---|---|---|
| A | 会话分叉 | `POST /api/v1/sessions/:id/fork` | 批次九十八 G7；源读权限即可，产出归属操作者；**分享 token 禁写**（批次一百六十一） | **无 API 客户端函数**，UI 零出口 |
| B | 评测运行取消 | `POST /api/v1/evals/runs/:id/cancel` | `PermEvalManage` 门；当前案例跑完即停 | `evals.ts` 只有 list/get/import/start，**在途评测无法停止** |
| C | 反馈列表 | `GET /api/v1/feedback` | `PermFeedbackRead` 门；`repo.ListFeedback` | 前端只 POST 提交，**无列表页** |
| D | 主机预检 | `GET /api/v1/hosts/probe` | `PermProbeExecute` 门；返回 available/local/reachable | `probeHost` 函数存在但**无任何组件调用** |
| E | 告警路由编辑 | `POST /api/v1/alert-routes/:id/update` | 非 admin 限本队；整对象语义，team_id 空即回全局 | `updateAlertRoute` 函数存在但**无 UI 入口**（只能建/删/启停） |

### 1.3 架构面：投影未单源（C 选项的主战场）

批次五百一十 P1/P2 已落：事件载荷 typed 表、`runtime/normalize.ts` 判别联合、
快照端点、`metrics` 投影。**但投影单源（G3）未落地**：

| 面 | 现状 |
|---|---|
| runtime 层 | 仅 `normalize.ts`（69 行）+ `projections/metrics.ts`（41 行）——**投影层基本是空的** |
| 5 套渲染器 | `EventTimeline` 641 / `ObservationFeed` 529 / `BrainView` 1392 / `ThoughtStream` 198 / `workbench/trajectory` 4 文件 362 |
| 派生逻辑住在 `utils/` | `timeline/assemble` 582 / `brain` 852 / `waterfall` 199 / `thoughtStream` 128 / `rounds` 109 / `execTimeline` 82 / `stepTree` 93 / `timeline/mappers` 261 / `timeline/rounds` 143 / `timeline/postprocess` 142 / `timeline/findText` 56 / `timeline/queueState` 53 / `trajectory/trajectoryModel` 420（共约 3120 行） |

> ⚠️ **实测口径修正（2026-11-11，执行前复核）**：本节原写「同一事件流被 5 套渲染器各自派生，
> 同一概念（轮次/环节/工具调用对）有 3–5 份实现」——**该表述不成立，已作废**。
>
> 实测：`buildTimeline` / `buildStepTree` / `buildThoughtStream` / `buildExecTimeline` /
> `buildWaterfall` / `regionActivities` **每个都只有 1 处定义**（grep 计数 = 1），
> 各渲染器本来就共享同一实现；唯二处 `buildRounds` 是**同名不同义**
> （`ObservationVM`→`RoundVM` vs `TimelineItem`→`RoundSegment`），是巧合撞名而非重复实现。
>
> ⇒ **真实问题不是「N 份实现」，而是「派生逻辑住在 `utils/`，视图直接 import 它，投影层是空的」**。
> 本批收益相应改为：**依赖方向收敛**（视图 → `runtime/projections` → `utils`）+ grep 门禁防回退，
> **不是**「消除重复实现」。用户已裁定按此实测口径继续。

---

## 2. 架构重构部分（P3/G3：投影单源）

### 2.1 目标

把「同一事件流被 5 套渲染器各自派生」收敛成「**一份 runtime 模型 + N 个纯投影**」。

### 2.2 分层（承批次五百一十 §3.1，此处补落地形态）

```
web/src/
  runtime/
    normalize.ts        已落（唯一 wire→domain 解析点）
    reducer.ts          (RuntimeState, DomainEvent) → RuntimeState   【新增】
    state.ts            RuntimeState 定义（聚合态）                   【新增】
    projections/
      conversation.ts   对话流条目（吸收 utils/timeline + utils/rounds）
      steps.ts          环节树（吸收 utils/stepTree）
      trajectory.ts     轨迹账本（吸收 workbench/trajectory + utils/execTimeline）
      metrics.ts        已落
      brain.ts          脑区活动 + 病灶链（吸收 utils/brain 纯计算）
      waterfall.ts      瀑布时序（吸收 utils/waterfall）
      thought.ts        思维流（吸收 utils/thoughtStream）
  views/                纯渲染，逐个替换现有渲染器内部派生
```

**依赖方向**：`views` 只依赖 `runtime` 的类型与 `types/events`；`runtime` 只依赖 `types`。
**禁止 `views` 直接 import 旧的 `utils/(timeline|rounds|thoughtStream|execTimeline|waterfall|brain|stepTree)`**
——迁移完成后加 grep 门禁钉死（同 `event-check` 做法：grep 判据 + 豁免登记）。

> **门禁判定面 = 全部派生逻辑**（用户裁定 2026-11-11：管全部，不留已知例外）。
> ⇒ 上列 `utils/timeline/*` 的五个子模块（mappers/rounds/findText/queueState/postprocess，655 行）、
> `utils/rounds.ts`（109 行）、`components/workbench/trajectory/trajectoryModel.ts`（420 行）
> **一并迁进 `runtime/projections/`**，否则门禁一上线即红（判定面含未迁面 ⇒ 恒红 = 空转）。

### 2.3 迁移策略（关键：不能一次动 3000 行）

**投影优先、渲染器后动**：先把派生逻辑搬到 `runtime/projections/`（纯函数，行为不变，
可用现有测试锁住），再让渲染器改用投影。分三步：

- **步骤 1**：`reducer.ts` + `state.ts` 落地，聚合态由事件流唯一推导。
- **步骤 2**：7 个投影模块逐个搬迁，每个搬迁前后**跑同一份既有测试**确认行为等价
  （`utils/*.test.ts` 随迁，不删测试）。
- **步骤 3**：渲染器逐个切换消费面 + grep 门禁钉死旧路径。

**行为等价判据**：搬迁是**纯移动**，不是重写。任何投影输出差异 ⇒ 判回归，不是「顺手优化」。

### 2.4 不做

- 不改引擎侧事件产生时机与业务语义；
- 不改审批/执行/报告的业务规则；
- 不为老事件做兼容层（用户已裁定库可清）；
- 不引入新状态库（仍 zustand）。

---

## 3. 零出口能力部分（B→D→E→A→C）

每项一个独立提交，各自跑全量门禁。

### 3.1 B：评测运行取消

- 后端：`CancelEvalRun`（`PermEvalManage`，当前案例跑完即停）。
- 前端：`web/src/api/evals.ts` 加 `cancelEvalRun(id)`；`EvalsView` 的在途运行行加「停止」按钮。
- 交互：确认后调用；按钮在运行中显示，停止后行状态刷新。
- 诚实性：取消是「当前案例跑完即停」，**不是立即中止** ⇒ 文案必须写实，不写「立即终止」。

### 3.2 D：主机预检

- 后端：`ProbeHost`（`PermProbeExecute`），返回 available/local/reachable。
- 前端：`probeHost` 已存在 ⇒ **只需接 UI**：建会话前的主机输入处加「预检」动作，就地展示可达性结果。
- 交互判定：`available=false`（未配置采集面）≠ `reachable=false`（不可达）——
  两者含义不同，UI 必须分开措辞，不合并成一个红叉。

### 3.3 E：告警路由编辑

- 后端：`UpdateAlertRoute`（整对象语义，team_id 空即回全局）。
- 前端：`updateAlertRoute` 已存在 ⇒ 接 UI：`WebhooksView` 的路由行加「编辑」，
  复用现有新建表单的字段集（severity/source/labels/chain）。
- 注意：整对象语义 ⇒ 编辑表单必须**回填全字段**，不能只提交改动字段。

### 3.4 A：会话分叉

- 后端：`ForkSession`（读权限即可；产出归属操作者；**分享 token 禁写**）。
- 前端：新增 `forkSession(sessionId, input)`；会话头部分叉入口。
- 交互：分叉后跳新会话；**分享页不得出现分叉入口**（后端会拒，前端也不应给）。

### 3.5 C：反馈列表

- 后端：`ListFeedback`（`PermFeedbackRead`）。
- 前端：新增反馈列表页（进 ROUTES 的 settings/管理 段，adminOnly）；
  会话内提交面（`FeedbackBlock`）保持不变。
- 位置理由：反馈是**平台侧收集的运营信号**，属管理面，不属工作台。

---

## 4. 风险与纪律

| 风险 | 处置 |
|---|---|
| 投影搬迁引入行为回归 | 纯移动判据 + 既有测试随迁 + 差异即判回归 |
| 改 `web/` 后二进制跑旧产物 | `make console-build` 与 `CGO_ENABLED=0 go build` **成对**跑 |
| 前端 wire 类型是生成件 | `web/src/types/api/`（除 envelope.ts）**禁手编**；改 IDL 必须 `make idl-gen && make ts-gen` 成对 |
| 多会话共用工作树 | 逐路径 `git add`，提交前 `git diff --cached --stat` 复核，禁 `git add -A` |
| 并行会话夹带改动 | 台账批次号先领用（本次领 556） |
| 本机 CGO 兼容 | 所有 go 命令带 `CGO_ENABLED=0` |

---

## 5. 验收

- `make ci-verify` 全绿（含 web-test / lint / architecture-check / TS 契约测试）；
- `make console-build` + `CGO_ENABLED=0 go build` 成对通过；
- 投影迁移：每个投影的既有测试随迁且通过；旧 utils 路径 grep 门禁生效；
- 五项零出口能力：每项至少一条组件级测试钉住「入口存在 + 调用正确端点」；
- 台账回填：批次五百五十六行状态更新。

---

## 6. 交付顺序

1. **P3-a**：`reducer.ts` + `state.ts`（架构底座）
2. **P3-b**：7 个投影逐个搬迁（每投影一提交）
3. **P3-c**：5 套渲染器切消费面 + grep 门禁
4. **B** 评测取消 → **D** 主机预检 → **E** 路由编辑 → **A** 会话分叉 → **C** 反馈列表
5. 台账回填 + CHANGELOG
