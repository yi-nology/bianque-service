# 控制台页面收敛（hash 路由 + 页面注册表）与 repo 层聚合拆分设计

> 2026-09-19。**状态：已实施并全量验收**——前端 vitest 111/111（新增 11 条路由用例）、
> `pnpm build`（tsc --noEmit + vite）绿；后端 gofmt/vet/`make check` 全绿（race/cover-gate/
> pack-lint 3 包 50 专家 384 技能 0 警告；race 首轮 internal/service 偶发 flake 单包复跑+全量
> 复跑均绿，与 f1dd5e6 记录的同类计时 flake）；e2e 350/350（BQ_E2E_PORT=8933）。
> 来源：产品一致性审计（2026-09-18）矛盾⑥「控制台 9 页无 URL 路由」
> 与用户指令「收敛整合重构前端页面、后端逻辑梳理、高内聚低耦合」。本轮为**低风险结构性收敛**，
> 不引入新依赖、不改任何 API/行为语义（除两处标注的 UX 修正）。

## 0. 现状核查结论（决定「做什么/不做什么」）

前端（web/src，约 1.16 万行）：
- 分层健康：`api/` 按域拆分且裸 fetch 收口在 `api/client.ts`（仅 SSE 流在 `useSessionEvents` 例外，合理）；
  状态在 `store/` 分治；`utils/` 纯函数带测试；组件按 feature 分目录。
- **真实缺口 1**：页面切换状态只活在 `assetNavStore` 内存里——刷新丢页面、无法外链直达任意页、
  浏览器前进/后退无效。URL 里只有 `#approval=`/`#session=` 两个各写各的深链特判（App.tsx:63-81）。
- **真实缺口 2**：同一份页面清单存在三处重复——`assetNavStore.ts` 的 AssetView 联合类型、
  `AppHeader.tsx:64-75` 的 Segmented options（含标签文案）、`App.tsx:126-143` 的三元链渲染。
  新增一页要改三处且编译器不保证完整。
- 结论：前端做「URL 化 + 注册表收拢」；**不做** ListPage 之类更深抽象（9 个 View 结构相似但各有
  领域细节，强行抽壳是过度设计，记为未来可选项）。

后端（手写约 2.5 万行）：
- 分层方向干净：handler 平均约 24 行/个是薄的（1308 行 55 个函数，主要为视图映射）；
  依赖单向 handler→service→repo，service→scheduler 单向，**engine 不反向 import service**（grep 核实）；
  scheduler 已按 intent/plan/steps/flows/chain_nodes/judge/normalize/recovery 分文件，flows.go
  是「每条业务链一个 Flow 函数」的内聚组织，不再细拆。
- **真实内聚债 1 处**：`internal/repo/repo.go` 1073 行把全部聚合（session/step/event/approval/
  usage/toggle/automation/notify/chain_template）的查询函数塞在一个文件里。
- 结论：后端只动 repo 拆分；handler 保持 hz「增量追加不覆盖」约定原样（拆文件会与 hz update
  的再生成交互产生重复定义风险，不做）。

## 1. 前端：hash 路由 + 页面注册表

### 1.1 页面注册表 `web/src/routes.ts`（新）

唯一事实源：导航顺序、标签文案、AssetView 类型全部从一张有序表派生：

```ts
export const ROUTES = [
  { key: 'overview', label: '总览' },
  { key: 'sessions', label: '会话' },
  // ...experts/skills/mcp/credentials/plugins/automation/chains/approvals
] as const;
export type AssetView = (typeof ROUTES)[number]['key'];
```

- `assetNavStore.ts` 改为 `export type { AssetView } from '../routes'` 再导出——11 个现有
  使用方（App、9 个 View/卡片、useAssetFocus）**零改动**。
- `AppHeader` 的 Segmented options 由 ROUTES map 生成，标签不再手抄。
- `App.tsx` 的渲染收拢为 `Record<AssetView, ReactNode>` 页面映射表——key 由类型系统保证穷尽，
  新增页面漏注册会编译报错。

### 1.2 assetNavStore 升级为 URL 事实源

- hash 形态 `#/experts`（**刻意不用 path 路由**：控制台嵌在 Go 二进制 `/console` 下且
  vite base 严禁改，hash 零服务端配合；也不引 react-router——解析逻辑 30 行内，依赖为零）。
- `navigate(view, focus?)` 语义不变：写 store 状态 + 同步 `location.hash='#/'+view`；
  focus/focusSeq 仍是内存态（页内高亮是瞬态，不入 URL，与现状一致）。
- 监听 `hashchange` 同步回 store（只在不一致且能解析时覆盖 view，避免与 navigate/set 打架）——
  浏览器前进/后退、手动改 URL、外链打开全部生效。
- 初始 view 从 `location.hash` 解析，`#/未知` 或非页面形态（含旧深链）→ 回落 `'sessions'`。
- 旧深链 `#approval=`/`#session=` 两个 effect 保留原语义（选中会话后 replaceState 清 hash），
  仅加一处 UX 修正：选中后若当前不在会话页则 `navigate('sessions')`，IM 卡回链在已开标签里
  也能真的落到该会话（现状会停在原页面）。

### 1.3 测试

- 新增 `assetNavStore.test.ts`：初始解析/未知回落/navigate 写 hash/hashchange 同步/重复导航幂等。
- 既有 vitest（100 用例）与 `tsc` 构建必须全绿。

## 2. 后端：repo 按聚合拆文件（同包纯移动）

`internal/repo/repo.go` 沿既有 `─── Xxx ───` 分节缝拆为：

| 新文件 | 内容 |
| --- | --- |
| `repo.go` | 包注释、`notFoundf`、`MustPayload`（跨聚合共用件） |
| `repo_session.go` | 会话生命周期/输入队列/clarify/pin/usage/领取/汇总/needs_review |
| `repo_step.go` | CaseStep CRUD/迁移/报告与错误落库/CountStepAgents |
| `repo_event.go` | 事件写入与查询/审计流/LastEventAt（含 parseEventTime） |
| `repo_approval.go` | 审批 CRUD/CAS 决策/过期/令牌消费/plan 幂等 |
| `repo_usage.go` | 汇总聚合查询与 SessionSummary/StatusCount/UsageAgg/AgentCount/SessionUsageRow 类型 |
| `repo_toggle.go` | 专家/MCP 启停 toggle |
| `repo_automation.go` | 自动化与运行记录全部函数 |
| `repo_notify.go` | 终态通知游标/身份违规 sweep 通知 |
| `repo_chain.go` | 链模板 CRUD/slug 冲突 |

约束：同包 `repo`，**零 import 变更、零函数签名变更、零行为变更**；改完 `gofmt` +
`go build ./...` + 全量 `go test ./...` 兜底。

## 3. 不做清单（明确排除）

- handler 文件拆分（hz 增量生成约定风险）；scheduler/flows.go 再拆（已按链内聚）；conf/agents 大文件拆分（无耦合债）。
- ListPage 抽象壳、types/api.ts 拆分（当前单一文件可维护）。
- 任何 API、存储、路由（HTTP）语义变化。

## 4. 验收

1. `pnpm vitest run` 全绿 + `pnpm build`（tsc）通过；
2. `go build ./...`、`go vet ./internal/...`、`go test ./...` 全绿；
3. e2e 全量（隔离端口 8933）通过——前端为纯控制台改动、后端为纯移动，e2e 为回归兜底；
4. 手工冒烟：`#/experts` 直达、刷新保持、前进后退、旧深链 `#session=` 仍落会话。
