# goagent-kernel 判死清单复审（2026-11-16，批 587）

> 对象：AGENTS.md「编排内核外仓」段与各批调研记录里被判「不接 / 挂账」的 kernel 包
> （v0.40.0 口径，51 包全量）。方法：**逐条打原判据**——原判据是「本仓没有 X」的，
> 就去代码里证明 X 有没有；是「语义相反」的，就去读上游签名与我们的实现对照；
> 是「触发条件未到」的，就去找触发面是否已经出现。**不以「之前判过」为理由复述。**

## 结论速览

| 结论 | 数量 | 包 |
|---|---|---|
| 已接（本轮之前落地） | 3 | `trajectory`(586)、`scheduling`(585)、`shellx.QuoteMinimal`(582) |
| 部分接 | 1 | `metrics`（键面禁区门禁，583；`SpecSet` 仍不可用） |
| **判死理由需订正**（结论可能维持） | 3 | `worker`/`taskboard`/`controlplane`、`skilldisclose`、`sideeffect` |
| 维持原判（证据有效） | 其余 | 见下表 |

**没有新增可立即收编的包**；唯一需要拍板的是「会话派发面是否迁移到 `worker.Loop`」。

## 逐条复核

| 包 | 原判据 | 复核证据（本次实测） | 结论 |
|---|---|---|---|
| `tooldisclose` | 重叠仅 `dedupTools` 12 行；渐进披露新增失败模式 | `tools_plane.go:357` 仍是纯名字去重；全仓无检索式披露 | 维持 |
| `budget` | 三处语义相反：`capacity<=0` 判 Critical / 85% 一档 vs 75-90 两档 / `Report` 拒绝 provider 回填 | `budget/window.go:139`：`capacity<=0 → Critical`；`TightAtPct=75, CriticalAtPct=90`；本仓 `pressure.go:65` 是**单一 0.85 高水位**（`PressureHighWater`），且 `ContextWindowTokens<0` = 整面关闭（不调判定） | 维持（原判据逐条仍成立） |
| `offload` | 等多模态图片进上下文 | `attachment_svc.go:5` 明确「视觉通道预留语义，本批仅存盘+报名字」 | 维持（触发未到） |
| `checkpoint` | 恢复语义相反（deny-by-default vs 续跑） | `chain_resume.go:5` 仍写「恢复循环的 deny-by-default 收敛」 | 维持 |
| `retryplan` | 重复实现；`PathReplayed` 需要 sideeffect | `runner.go:572 runWithProtocolRetry` 仍在；`runner.go:531` 变更类工具守卫在 | 维持 |
| `sidetest` | 依附 sideeffect | 本仓零 `kernel/sideeffect` 引用 | 维持 |
| `gatecheck` | sandbox 档位 + 工具层逐笔审计各有归属，叠加=重复审批 | `runprogram.go` 走 `sandbox.Execute`；审计门在 `wrapMCPTool` 链内（批 584 已实读确认前置裁决） | 维持 |
| `commitgate` | 本地 CAS 已够；补齐了守门员用例 | `finalize_terminal_cas_internal_test.go` 在 | 维持 |
| `guardset` | （批 584 定案）本仓前置纯判定 = 0 个 | `identity` 后置判出参、`schema` 后置且不拒、`audit` 唯一前置但带副作用 | 维持（已定案） |
| `cmdpolicy` | 本仓命令面不做前缀放行，只做白名单 + 拒绝控制字符 | `askops/readonly.go:49`「subshell syntax rejected (injection guard)」——**先拒绝 `;`/`$()` 再判单命令**，拆分需求不存在 | 维持 |
| `delegate` | 对位 a2ax 出向桥；触发=需要「完成判定」时 | `tools/servers/a2ax/a2ax.go`（234 行）只有 `fetchCard`/`sendTask`，**无执行方路由、无收据判定** | 维持（a2ax 还没有这个语义） |
| `egress` | 本仓 spawn 点全在进程之外（用户 shell/ssh/容器编排），施加不了代理 | `docs/architecture-policy.yaml` 的 `egress_paths` 15+ 条登记全部 `unrestricted` 并写明理由 | 维持 |
| `hookengine` | 本仓无 hooks 形态 | 无 hooks 装配面 | 维持 |
| `memorypipe` | 对位 memstore，语义面广，专项评估后再定 | memstore 仍只做 store 适配，无「注入/引用/打标」三段 | 维持（挂账） |
| `preset` | 本仓是三件散参数，没有组装点 | `sandbox.Level` 只在 `runprogram.go` 作为常量；`PolicyMode` 逐请求传参；两者无共同装配面 | 维持 |
| `sessionref` | 无消费点（本仓接力是链内） | 接力 = `flows.go` 的 chain artifacts（同会话链内），非跨会话 | 维持 |
| `pathx` | 与 `SanitizeFilename` 语义不同（文件名 vs 路径段） | 未变 | 维持 |
| `secretx` | 本仓 AAD 绑定 `typ+name` 更强且存量密文格式绑定 | `credentials/crypto.go` 未变 | 维持 |
| `ptrx` | 零依赖小件，需要时直用 | — | 维持 |
| `cost` | 用量账在 DB+事件流；`cost.Ledger` 是进程内账 = 第二份真相 | `usage.go` 仍是 DB 记账 + 事件广播 | 维持 |
| `tenant` | `tenant.Context` 与 `identity.Viewer` 同层第二载体 | `Viewer` 仍是唯一授权载体；RLS 走 `tenantpolicy` | 维持 |
| `metrics` | `SpecSet` 不可用：`LabelDim.Values` 封闭枚举，配置驱动维度声明不了 | 已由 `internal/metrics/forbidden_labels_test.go` 覆盖键面；值面靠 `intentTargetKind` 封闭词表 | **部分接**（SpecSet 仍判死） |
| `eval` | 无「拿轨迹做回归比对」需求 | 金标准评测比诊断质量，不比轨迹确定性 | 维持 |
| `backend` | 无容器/任务式执行后端 | 执行面只有命令执行与 ssh | 维持 |
| `handoff` | 无跨进程交接单 | — | 维持 |
| `worktree` | 无每 agent 文件系统工作区 | — | 维持 |

## 三条需要订正的判死理由

### 1. `worker` / `taskboard` / `controlplane`：原判据「本仓无跨进程任务板」**事实不成立**

原判据写的是「本仓子任务跑在单进程 Runner，无跨进程任务板」。这句对**一轮内的
spawn 子任务**成立，对**会话派发面**不成立——后者就是一张跨副本任务板：

| 任务板要素 | 本仓现成实现 | 位置 |
|---|---|---|
| 原子认领 | `UPDATE ... WHERE status=created AND (owner='' OR owner=?) ... FOR UPDATE SKIP LOCKED RETURNING *` | `repo_session.go:337` |
| 认领者身份 | `owner = instanceID` | 同上 |
| 存活租约 | `bq_instance_heartbeat`（`InstanceHeartbeat`） | `repo_heartbeat.go` |
| 死主回收 | 心跳过期 + 宽限窗对账（`reconcile` 判定单源） | `scheduler/recovery` |
| 优先级 | `ORDER BY priority ASC, id ASC` | 同上 |

也就是说 `worker.Loop`（注册→心跳→领取→执行→续期/恢复）与本仓派发循环**形状同构**。

**但结论仍维持不接**，理由换成三条可验证的差异：
1. **租约语义不同**：kernel 的 `ClaimRequest.TTL` + 存储铸令牌 + 显式 `Renew`；本仓是
   `owner` 字段 + 心跳表 + 宽限期，**没有令牌**。迁移要重定义「谁拥有这个会话」，
   而 `owner` 被 recovery / 事件 / 诊断多处消费。
2. **任务形状不同**：`taskboard.Task` 带依赖图与子任务状态机；本仓的「任务」是会话行
   （37 字段，带 Host/Cluster/PolicyMode 等纯运维语义）。适配器会把 kernel 契约撑成
   宿主形状，等于把 `contract` 那一层的教训重演一遍。
3. **收益**：`worker.Loop` 的并发池、逐任务续期、panic 隔离确有价值，但本仓派发循环
   已有等价约束（`dispatcher.go` 的槽位信号量、`recoverBootOrphans`、`drain`）。
   **迁移是核心调度面的重构，不是收编**——须专项设计与压测，不能顺手做。

⇒ 记一条**待拍板**：会话派发面是否迁移到 `worker.Loop`（含 `taskboard` 适配器）。
在此之前 `controlplane` 随之继续不接（它绑 `taskboard.Task`，且「裁决未知结果」在本仓
没有对位概念——我们没有 `sideeffect` 的 uncertain 态）。

### 2. `skilldisclose`：原判据「技能数不够多」不完整

本仓**已经有**确定性的技能披露降级：`internal/engine/runner/skill_budget.go`
（`skills.list_budget_bytes` 清单预算 + `content_cap_bytes` 全文上限，
「清单超限确定性降级」）。所以这不是「没需求」，而是**已有一份自造实现**。

**仍维持不接**的理由换成：kernel `skilldisclose` 的增量是「相关度打分 + 用户点名」
**双信号**挑选；本仓技能总数 **18 篇 / 6 个包**（`internal/agents/seed`），且注入面
是 on_demand 清单（正文由 `use_skill` 按需取）——在 18 篇规模下按相关度挑选的收益
低于新增失败模式（漏挑一个相关技能 = 模型不知道它存在）。
**触发条件**：技能总数进入数百量级、或清单预算开始稳定截断时，再按 kernel 的
「点名优先于相关度」口径接入。

### 3. `sideeffect`：原判据「本仓无通用幂等机制」需精确化

本仓确有 `internal/effects`（统一副作用队列），它的不变量是「同一 `(kind,key)` 恒一行；
重入 = 替换 payload 并立即到期」。**但那是 at-least-once 投递**（保证最终送达），
不是 `sideeffect.Store` 的 **at-most-once**（幂等键 + 租约 + 结果已知/未知态）。

两者相邻但保证相反：
- `effects`：允许重试，重复执行由消费方幂等；
- `sideeffect`：**不允许重复施加**，未知态必须对账（`uncertain` → 裁决）。

本仓的对外变更（IM 推送/工单回写）走 `effects` 是**正确选择**（重复通知可接受），
而「重复执行变更命令」由「变更后不重试」策略规避。⇒ 仍不接，但把「无幂等机制」
改成「幂等保证的种类不同」，并写明触发条件不变（出现「变更已落地但需要安全重跑」
的实弹需求，届时 `sideeffect`+`sidetest`+`retryplan` 三件配套）。

## 方法说明（下轮复用它）

- **判死理由要写成可证伪的句子**（「本仓没有 X」「X 与本仓语义相反」），复审时逐句
  找反例——本轮正是靠这一点发现「无跨进程任务板」不成立。
- **「重复实现」类判据要读实现的保证强度，不只读功能名**：`effects` 与 `sideeffect`
  名字都像「副作用」，保证却相反。同族的坑还有 `budget.Classify` 与
  `pressure.PressureHighWater`（三档 vs 单档）。
- **触发条件必须写成可观察事件**（「技能数到数百」「出现变更后重跑需求」），
  否则挂账永远不会被重看。