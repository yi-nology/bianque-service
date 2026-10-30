# 诊断：extapi 深链 `106-k8s-daily-health-inspection` 派发被拒（2026-10-30）

> **订正说明**：本文初版把根因写成「专家包 `kylin-insight` 未安装」，**这是错的**——
> 那是「确实存在的缺失」但不是元凶。真正触发点是 `chain-starter` 包被**管理员停用**
> ⇒ 其专家 `imports/starter-analyst` 不注册 ⇒ `workflow/custom/host-patrol`
> 的合成链顶 allow 边悬空 ⇒ 注册表**整体**构建失败 ⇒ fail-open 回落基座 ⇒
> **所有**自定义链的派发边一起消失。
> 真凶由生产启动日志直接给出（下方「告警直证」一节），不是推断。

## 现象

控制台「工作流 → 外部嵌入 → 试一试」打开的深链
`https://bianque.kylin.me/extapi/?workflow=workflow%2Fcustom%2F106-k8s-daily-health-inspection`
页面本身**完全正常**（向导渲染、片段已带 `data-workflow`、extapi 服务在线、
`/v1/meta` 鉴权面生效），但经该深链启动的工作流运行**第 2 步被 Guard 拒绝**：

```
派发被拒绝: workflow/custom/106-k8s-daily-health-inspection → specialists/k8s-health
(depth=2, reason=not_allowed)
```

且**外层会话状态报 `succeeded`**（内层失败被降级成散文报告，不影响外层状态判定）。

## 告警直证（生产启动日志，一击定案）

```json
{"caller":"run.go:665","level":"WARN",
 "message":"自定义链注册失败（模板引用未注册专家？），以包链基座运行: 悬空 dispatch_allow 引用: workflow/custom/host-patrol → imports/starter-analyst（目标未注册）"}
```

⇒ 元凶是 **`host-patrol`**，不是 `106-k8s-daily-health-inspection`。
用户在 106 链上看到的症状，真凶是**另一条链**引用了一个**被停用包**里的示例专家。

## 关键对照实验（决定性）

同一台生产机、同一批链、同一条 `specialists/k8s-health` 叶子：

| 会话 | 时间 | 入口 | `specialists/k8s-health` 结果 |
|---|---|---|---|
| `sess-1007-3a32tscw` | 2026-10-07 13:53 | 控制台 | **succeeded** |
| `sess-1030-ymd9w5w2` | 2026-10-30 02:23 | extapi | **failed / not_allowed** |

⇒ 不是链定义问题，是**运行时注册表（Guard allow 矩阵）状态**问题。

## 根因链

1. **包 `chain-starter` 被管理员停用**：`bq_plugin` 表 `chain-starter | 0.1.2 | disabled=t | admin | 2026-10-13 09:57`。
2. `packs_load.go:224`「包级禁用（bq_plugin.disabled）：整包跳过加载」
   ⇒ 该包的专家 `imports/starter-analyst` **不进注册表**。
3. 自定义链 `workflow/custom/host-patrol` 的 spec 引用了
   `agent: imports/starter-analyst`（`bq_chain_template.spec` 实证）。
4. `agents.ChainTopDef`（`internal/agents/chain_v2.go:224`）把链内 agent 叶子 +
   `workflow/verdict-judge` 合成链顶 def 的 `DispatchAllow`。
5. `Registry.WithExtraDefs` → `NewRegistry`（`internal/agents/registry.go:190`）
   校验**悬空 dispatch_allow 引用**，命中未注册的 `imports/starter-analyst`
   ⇒ **返回 error，整个注册表构建失败**（不是只跳过这条坏 def）。
6. `run.go:663` `mergeReg` 是 **fail-open**：`err != nil` ⇒ 回落基座
   ⇒ `grd := dispatch.NewGuard(mergeReg(reg), ...)`（`run.go:685`）拿到的是**基座注册表**，
   **一条链顶 def 都没进去** ⇒ 所有自定义链的 allow 边全部缺失。
7. 运行期 `chain_nodes.go:65` 以 `st.ChainSlug`（链自己）作 caller 派发叶子
   ⇒ caller 在 Guard 矩阵里查不到 ⇒ `reason=not_allowed`。

### 为什么「全局塌」而非「只有 host-patrol 坏」

`NewRegistry` 的悬空引用校验是**全表级**的：一条坏 def ⇒ 整表构建失败 ⇒ fail-open
回落基座 ⇒ **全体**自定义链失去 allow 边。生产实测同时受害：

- `workflow/custom/host-patrol`：4 个 agent 节点全被拒
- `workflow/custom/106-k8s-daily-health-inspection`：1 个节点被拒
- `workflow/custom/rd2-kylin-insights-obs-inspection`：2 个节点被拒
- `workflow/custom/bq215-exec-probe`：**正常**（节点是 tool 类型 `ask-ops.probe_host`，不走 Guard）

### 为什么 10-07 能跑、今天全挂

`chain-starter` 于 **10-13** 被停用；容器 `bianque-bianque-1` 最近一次启动在
**10-29T13:19Z**（Guard 在**启动时一次性构建**）。10-07 那次跑通时包还没被停；
10-29 重启后启动即塌 ⇒ 10-30 全部复现。

## 故障二：卡在审批闸的会话，追问返回**空白**（同一轮排查发现）

用户在挂件里追问「你看看现在咋样」，拿到的却是**空白**（`answer=""` + `report=""`）。

**根因**：

1. 外部接入面**没有审批面**（钉 plan 档：外部程序里没有人能批）；
2. 链跑到处置建议阶段会自提 `config_change` 审批（实弹：`bq_approval` 有 pending 单）；
3. 没人批 ⇒ 本轮永远收不了尾 ⇒ 会话永久 `waiting_approval`；
4. `InjectInput` 对运行中会话走**排队**路（`session_input.go`：进 `bq_session_input` 队列，
   等本轮成功收尾后由 HandleTask 放行续跑）⇒ 排队的追问永远不会被放行；
5. `waitAnswer` 等**终态**才返回 ⇒ 等满超时 ⇒ 返回空。

而此时诊断正文**早已通过事件流产出**（`text_delta` 数百条）⇒ 用户明明拿到了内容，
面板却什么都看不到。

**修法**：

- 服务端：追问前**先判会话是否卡在审批闸** ⇒ 直接回吐**已产出正文**
  （`producedText` 从事件流重建，**只取** `text_delta`/`report_delta`，
  **不取** `reasoning_delta`——那是模型的思考过程，不是给用户的答复）
  + `note` 人话说明「卡在审批闸、需在扁鹊控制台里批、追问已排队」；
- 挂件：`ask()` 改 `wait: true`（同步回答复，不再只等事件流）；
- 挂件副标题：`waiting_approval` 单列「待审批 · 」档——写成「已结束」会让人以为没戏了，
  写成「已完成」是撒谎。

**生产验证**（对 `sess-1030-e6rng9pb`，waiting_approval）：

```
status  = waiting_approval
note    = 本次运行卡在人工审批闸（外部接入面没有审批面，需在扁鹊控制台里批）……
answer  = 41417 字符（真实巡检报告正文；修复前为 0）
```

## 修复

### 生产止血（已执行并验证）

1. `host-patrol` 的 n1 叶子从 `imports/starter-analyst` 换成 `platform/terminal-assistant`
   （同链 n2/n3 已在用它，功能等价；**不改包停用状态**——那是 admin 的决定）。
2. 顺带停用 `workflow/custom/rd2-kylin-insights-obs-inspection`
   （它引用 `imports/kylin-insight-analyst`，该专家包本机未安装）。
3. 重启 `bianque` 容器 ⇒ 本次启动**零链注册告警**。

**验证**：两条链的第 2 步从 `not_allowed` 变为真跑并 `succeeded`：
`specialists/k8s-health`（106 链）、`platform/terminal-assistant`（host-patrol 链）。

### 代码根治（仓内，批次四百六十八）

`internal/agents/registry.go` 新增 `WithExtraDefsLenient`：**逐条**追加额外 def，
坏的只跳过自己并收集原因（`SkippedDef`），其余照常并入 ⇒ **故障域从「一条坏链」
收回成「一条坏链」**。`run.go` 的 `mergeReg` 改用它，并把跳过项**显式告警**
（此前是静默塌陷，没人知道哪条链坏了）。

严格版 `WithExtraDefs` 保留（启动期整体校验用）；容错版用于运行期增量并入。

回归用例 `internal/agents/registry_lenient_test.go`（5 条），已做**反向验证**：
把实现改回「坏 def ⇒ 整体失败回落基座」⇒ 3 条用例精确变红。

### 故障二的修法（代码 + 挂件）

`internal/extapi/questions.go` 前置判定 `waiting_approval` + `producedText` 回吐正文；
`internal/extapi/wire.go` 的 `AnswerView` 加 `Note` 字段；
`internal/extapi/assets/widget.js` 改 `wait: true` + `renderAnswer` + 「待审批」档。

回归用例 `internal/extapi/questions_waiting_test.go`（2 条），同样做**反向验证**：
去掉前置判定 ⇒ 用例精确变红（失败信息直指「实得空白（report="" note="")」）。

### 上线（215 生产，提交 `7fd8dd27`）

- `scripts/deploy-215.sh` rsync 模式部署；容器 healthy，`/health` 与 `/console` 均 200；
- 本次启动**零链注册告警**；
- 修复后 `dispatch_denied` 事件 **0 条**；历史 15 条 `not_allowed` 的时间范围
  **10-29 09:46 → 10-30 02:39**，全在修复（02:49 重启）**之前**；
- 公网挂件脚本已含新逻辑（`renderAnswer` / `wait: true` / `待审批 · `）。

## 教训

1. **一条链引用被停用包的专家 ⇒ 全体自定义链瘫**——故障域放大是架构级缺陷，
   不是配置错误。fail-open 只保证「平台还能起」，不保证「别的链还能跑」。
2. **症状与元凶不在同一条链上**：106 链报错，真凶在 host-patrol。
   排查必须先拿到**启动告警原文**（它直接点名 caller→callee），
   而不是从症状链反推。
3. **「包被停用」是运营动作，不是故障**：链模板引用停用包的专家时，
   平台当时**没有任何告警**——直到运行期才以「派发被拒绝」的形式爆出来。
4. 停用包（`bq_plugin.disabled`）与链模板引用（`bq_chain_template.spec`）
   之间**没有一致性校验**——这是缺口，值得单独收口（链保存/启用期查引用专家是否可解析）。
