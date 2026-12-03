# bianque 契约现代化（批 A/B/C）终审报告 — final-review

- 日期：2026-12-02
- 审查对象：后端 `feat/ux-contracts-wt` 3839bca6..85264430（16 个契约线 commit）+ 前端 `feat/ux-contracts-fe` 869e6814..dd65fd31（9 commit）；diff 总量 503KB / 71 文件
- 审查方式：spec §2/§6/§7 对照 + 全 diff 分段精读 + 两 ledger 逐条 triage + 现场 worktree 只读核验 + 关键包测试/架构检查/前端构建实测
- 输入：spec 2026-12-01-ux-overhaul-design.md、plan 2026-12-01-ux-overhaul-contracts.md、两份 progress.md ledger

---

## 1. 总裁决：**FINDINGS**（无 Critical；1 项合入前必修代码项 + 2 项 finishing 工艺项；其余可带病合入）

结论先说：**17 任务的代码本体质量过关，契约线可以合入**——前提是清掉 §3 的 1 项必修、按 §6 完成同窗部署工艺。三条红线全部核验通过（§2），spec §6 静态可验部分全部满足（§5），跨任务接口演化链无断裂（§4）。

---

## 2. 红线总核（三条全过）

### 红线 1 — extapi 只加不删 & 无非审 schema 变更 & auth.enabled=false — **PASS**
- `body=report` 参数名与语义零变化：`internal/extapi/runs.go:107` 仍 `Query().Get("body") == "report"`；批C2 只改了内部过滤（`toFrame` 入口改调 `events.AllowExtAPIFrame`，runs.go:317），分支 diff 对该文件的删行仅旧 switch 内联过滤注释/逻辑。
- `auth.enabled=false` 行为：本分支零改动 `internal/conf/`；`config.go:950 AuthEnabled()` 三态语义原样；契约测试的匿名档语义（decide 匿名不收紧等）未触碰。
- 零 schema 变更：全 diff 中 `AutoMigrate` 6 处命中**全部位于 `_test.go` 夹具**（approval_delegate_isolation_test/common_errcode_test/error_code_contract_test/query_contract_test/approval_delegate_test/session_isolation_test）；`model.Approval` 无 `delegated_to` 列（委派走 bq_event 投影零 DDL）；无 CREATE TABLE/ADD COLUMN/ALTER TABLE 增量；无新迁移文件。

### 红线 2 — sessions 破坏性变更同窗部署约束 — **约束成立但可执行性取决于 finishing（见 §6）**
- 后端 B1/B2 先行、前端 B3 后行的提交序与计划一致；IDL→ts-gen→FE 消费链字段级一致（`{items, next_cursor}` 双侧同形）。
- 前端分支相对**本地 main（=origin/main=869e6814）是干净 fast-forward**；后端分支 base 3839bca6 已落后 master（见 Finding I-3），同窗翻窗前必须先 rebase。
- 同窗执行口径（§6 给出）。

### 红线 3 — 扫描策略红线（批718 案底） — **PASS 且超额**
- 盘点含装饰接线面（run_http.go/anonlimit.go/overview_extra.go 均已重发）；
- 实测现场 `grep mw.ErrorResp/mw.Fail`（biz/handler + cmd，排除 _test）= **0 残留**——超出计划「仅高频≥3」档，罕见站点归通用码（codedRespOfStatus 经 codeByHTTP 单源映射），枚举定稿 14 码含盘点补齐的 NOT_FOUND/UNAUTHORIZED（Ruling R2 落地）。

---

## 3. Findings

### Critical — 无

### Important（合入前处置）

**I-1【合入前必修，1 行修复】TeamDetailDrawer 团队会话计数失真（本分支引入的回归）**
- 文件：`bianque-frontend/src/components/admin/TeamDetailDrawer.tsx:37`（`listSessions({ team: slug })` 未传 limit）+ `:214`（Statistic）+ `:277`（「共 N 条」）。
- B1 把端点从「最多 200 条」改为 keyset 缺省 50 条后，>50 会话的团队在本抽屉显示 `共 N 条`（N≤50）且 Statistic 同错。前端 ledger F-1 标 Important 挂账「B3-followup 认领」——**现场核验确认 follow-up 未落地**。
- 判定：挂账不落地=Important 随分支出库；且旧行为本就上限 200，`listSessions({ team: slug, limit: 200 })` 一行即恢复与旧行为**完全等价**。必修（修法即顺手修级）。

**I-2【合入前控制器裁决】前端测试套件红：runtime/projections/conversation.test.ts 金标准漂移**
- `pnpm test`：1336 用例 1335 绿，唯一红 = `conversationItems 输出等价（对照搬迁前金标准）`。
- 现场核验：本分支对 `src/runtime/` **零触碰**（`git diff 869e6814..dd65fd31 -- src/runtime/` 为空）；ledger 已记载为 pre-existing（fe66cb5a 批701 改实现未重录金标准，批737 mappers 叠加），main 上即红。
- 判定：非本分支回归、不阻断合入；但**测试全绿信号已被污染**——要求控制器明示豁免并立即单开任务重录金标准，否则后续批（D/E/F 全是前端重批）的门禁判据失效。

**I-3【finishing 工艺，同窗部署前必须完成】后端分支 base 落后 master 大截 + 并行提交夹入**
- 现场：`git merge-base master 85264430` = 3839bca6；master 已推进至 4712e29b（批738/739/739a-e 落地）。
- 分支 range 内夹 2 个并行会话 commit：`dcecbbfb`（批739a 防线段 steps 契约——内容与 master 4c21c21d 重复，runner.go 已与 master 分叉 5+/16-，rebase 必冲突）与 `4749d6ba`（批738 BATCHES.md 台账）；BATCHES.md 批734/736 行**两侧同在**（master 与分支各 2 行）→ 合并须去重（ledger R3 已裁定推迟至 finishing，此为兑现点）。
- 处置：finishing 时 rebase onto master；`dcecbbfb`/`4749d6ba` 与 master 重复内容以 master 侧为准 drop；runner.go 冲突按「批739e master 版本为准 + 分支契约线改动重放」消解；BATCHES.md 去重。**此项不完成不得进入 §6 部署窗**（同窗翻要求两侧都是最新集成态）。

### Minor（不阻断，随手或移交）

- **M-1** `bianque_api.go:705` 注释仍写「（202 受理，异步生效——P2-1）」，现行 wire 是 200+code:0 信封（A3 M3 残留）——<5min 注释订正，建议合并前捎带。
- **M-2** ask_user 单可被委派但受委派人必撞 403（`Decide` 的 ask_user 分支按 CanManage 判，不走委派放行闸）→ 委派死路。API 角落（FE 转交入口只由分离闸 403 触发，ask_user 卡不会出现），带病合入；后续批建议 `Delegate` 对 ask_user 显式拒。
- **M-3** FE 对 `approval_delegated` 事件无投影联动（eventkinds.ts 已登记不落 unknown 桶，但 store 不因它回读 getApproval）→ 他端转交后本端 pending 卡不显「已转交」直至下次审批事件/刷新。与 C3「列表快照面未填 delegated_to」同族，移交后续批。
- **M-4** `errcode.go` 自述「239 处 mw.Fail」为盘点期数字，现场现状 0 残留——文档陈述与现场有出入，顺手改一句。

---

## 4. 新破坏扫描（跨任务接口演化链）— 无断裂点

| 链 | 核验 | 结论 |
|---|---|---|
| errcode.New → failCoded → CodedErrorResp | common.go 桥三层（As→FromBizError→500 兜底）签名一致；跨包口 `CodedErrorResp` 导出薄封装与私有口同 wire（run_http.go:104/232 消费）；svc 层 CodedError（session_svc ListSummariesPage REQ_INVALID）经 failCoded 路径 1 直通，信封 `code` 与 HTTP 码分离逻辑（BizCode 4090 族透传）双侧同口径 | ✓ 一致 |
| 信封与 ResponseMiddleware 共存 | codedResponse 顶层 `code` 字段触发 hasCodeField 跳过二次包壳；`common_errcode_test`/`error_code_contract_test`/`run_http_test` 三层断言防二次包壳（无嵌套 data.code） | ✓ 钉死 |
| AllowReportFrame → AllowExtAPIFrame | filter.go 单源表四帧；主 API JSON+SSE 两路共用（filterReportRows + emit 闸，被滤帧游标照常推进防页循环不放尽）；extapi C2 复用（取页后全量翻页语义，非单窗假放尽，replayMaxFrames 兜底）；filter_test 字面量表与上游常量互证 | ✓ 单源成立 |
| Delegate → DelegateCandidates → FE | IDL DecideReq.8/delegate_to、ApprovalView.16/delegated_to、DecideView.2/delegated_to ↔ 前端 types/api/approvals.ts 逐字段一致（ts-gen 同步）；svc 校验链（非空/≠from/pending/非L4/目标持 PermApprovalDecide 未停用）↔ IDL 注释 ↔ FE 注释三处同文；can_delegate 数据：后端 `data:{can_delegate,candidates}`（L4 不查询不透出、候选只回给撞 403 的请求方）↔ FE `e.data` 消费 + L4 前端域钳制双层；L4 常量单源（svc.L4RiskLevel=gapproval.RiskL4 → facade.ApprovalL4RiskLevel → handler） | ✓ 无断链 |
| 403 can_delegate 空头支票消解 | 分离闸对 `decision != "delegate"` 才 403，delegate 直通委派分支——「按名单转交不再被闸拦死」闭环 | ✓ |
| keyset 信封全消费面 | FE 存量 `.sessions` 读取逐点核验：全部为 store 态或异端点（compareSessions/overview/diagnostics），无旧信封残留消费；`{items, next_cursor}` 判尽判据单源（游标空串，M-3 纪律测试钉死 items:[]+非空游标形态） | ✓ |
| 三保险（activity 路由） | 标记行 `DO NOT DELETE: HANDWRITTEN_ROUTE`（router）+ `TestHandWrittenRoutesRegistered` 双校验（路由注册表+源码标记 grep）+ Makefile idl-gen 末尾强制闸 + DONE_CHECKLIST 2.9——四件齐 | ✓ |
| C1 I-1 carry（密集 text_delta 带下 500 行窗零白名单帧） | 主 API frames=report JSON before/after 取页后过滤仍有该理论面；**当前 FE 零消费方**（grep 证实），C2 已把「repo 级 WHERE type IN 下推」挂账——休眠面，可带病合入，移交清单置顶第二位 | ✓ 已挂账 |
| zero-DDL 委派投影 | DelegatedTo 从 bq_event 取最新 approval_delegated 帧且 approval_id 对齐防跨单串帧；救援读（WithoutScope 三条件逃生门）有隔离面回归闸（approval_delegate_isolation_test） | ✓ |

实测门禁（终审现场复跑）：后端 7 关键包 `go test -count=1` 全绿；`go build ./... && go vet` 净；`make architecture-check` 通过；`gofmt -l` 净；前端 `pnpm build` 绿、`pnpm test` 1335/1336（唯一红=I-2 pre-existing）。

---

## 5. spec §6 验收标准核验

**静态可验（本次已全部满足）：**
- [x] 错误码响应面契约测试钉死（error_code_contract_test 表驱动全必选码 + 五段 wire + 防二次包壳 + BizCode 4090 族）
- [x] 分页契约钉死（repo keyset 无重无漏/同刻 id 决胜/垃圾游标 400；query_contract_test 含 GET /sessions 线缆级 200 信封形+cursor=garbage 400+team 空串不过滤——B1 M-2/N6b 已兑现）
- [x] SSE/Query 参数面钉死（events before/after 互斥真站点、view/days 档位、frames=report 白名单/非法档 400；extapi 批700 判据：报告四帧齐全、零 text_delta/tool_call 混入、缺省仍放 text_delta，类型级断言补强）
- [x] ApiError.errorCode/data 分派 + isErrorCode（client.test 8 例）
- [x] App 级双出口 ErrorBoundary + SSE 404 终结态（ErrorBoundary.test 4 例）
- [x] 裸 Query 收编定参器三件 + IDL 注记双侧同步（含 ts 侧注释行 e158c013）
- [x] 批736 清偿：approved_steps 单源解析/全选归一/L4 首击门控（approvedSteps.test 24 例）+ 已决回显卡/列表双面

**必须 43 实弹终验（静态验不了，交控制器）：**
1. **PG 产线 keyset 双方言语义**——B1 N5 明示挂账项：`updated_at` timestamptz 精度/时区与 rfc3339nano 游标等值条件在 PG 的实际匹配（SQLite 测试不能替证）。
2. **同窗翻实弹**：sessions 列表/加载更多在翻窗前后的表现（含 >50 会话真团队分页续拉无重无漏）。
3. **extapi 挂件真链批700 判据**：真挂件 body=report 帧口径齐全、零 text_delta（单测不能替真挂件）。
4. **delegate 全链**：分离模式真账号 403→候选名单→转交→被委派人决策→徽标；L4 拒委派；跨副本场景。
5. **events 参数面实弹**：before+after 同传 400、frames=report 缺省全量/report 档帧面（真 SSE 客户端）。
6. **CANCEL_ACCEPTED 产线形态**：跨副本取消（43 若单副本则验证本副本 accepted=false 路径 + 任一 error_code 站点 wire 抽查）。
7. **批736 回显实弹**：真审批单部分放行→列表/卡 Tag 回显。
8. **ErrorBoundary/ApiError 分派实弹**：死会话深链 SESSION_NOT_FOUND 终结态、SSE 配额 429。
9. **activity SSE 路由**：idl-gen 后 + 43 上 /overview/activity 帧流存活。
10. **ResponseMiddleware 无二次包壳**：任一错误站点产线 wire 形态。
11. **保持性电池三发**（批726 判据）+ 健康闸三层（双铁证/readyz/插件·专家持平）+ 版本失配闸。

---

## 6. 部署顺序建议（sessions 破坏性同窗翻执行口径）

**前置（部署窗开启前全部完成）：**
1. I-1 一行修复 + M-1/M-4 注释顺手项。
2. I-3 finishing：后端 rebase onto master（runner.go 冲突按 §3 I-3 规则消解；drop 重复并行提交；BATCHES.md 去重）；前端 fetch origin 确认无漂移（当前本地 main=origin/main=分支 base，fast-forward 即可）；rebase 后重跑：后端 7 包 test + `make architecture-check` + `make idl-gen` 后跑 `TestHandWrittenRoutesRegistered`（借真机再验三保险一次）；前端 `pnpm test && pnpm build`。
3. 两仓最终 commit 指纹留档（hostPath 配方的双铁证输入）。

**部署窗（分钟级同窗翻，spec §7 配方）：**
1. 先构建后端二进制 + 前端 dist（`npm build`），sha 双端留档。
2. **同窗顺序**：hostPath 原地解包覆盖 dist（不可 mv，零 404 窗口）→ 后端二进制原地覆盖 + rollout restart → 版本失配闸开启（旧前端读 `{items,next_cursor}` 失败窗与旧后端读裸数组失败窗都被闸收敛到分钟级）。
3. 翻窗内禁令：窗口期间不跑 idl-gen、不做其它批部署（唯一窗口原则）。
4. 窗后立即执行 §5 实弹清单 1-11； sessions 列表作为第一验证面（首页 50 条 + 加载更多）。
5. 回滚预案：两侧回滚也必须同窗（旧前端+旧后端成对回退）；AutoMigrate 零副作用（本分支无 schema 变更）使回滚干净——这是本次零 DDL 红线的直接红利。

---

## 7. Deferred Minors Triage 表（两 ledger 全量逐条）

### 合入前必修（1 条）
| # | 条目 | 来源 | 处置 |
|---|---|---|---|
| 1 | TeamDetailDrawer >50 计数失真（:37/:214/:277） | FE B3 F-1（Important 挂账，follow-up 未落地） | **必修**：`limit:200` 一行恢复与旧端点等价上限（§3 I-1） |

### finishing 必做（工艺，2 条）
| # | 条目 | 来源 | 处置 |
|---|---|---|---|
| 2 | 并行提交夹入（dcecbbfb/4749d6ba）+ BATCHES.md 重复行 | 后端 A1+A2 deferred / R3 / R5 | rebase 时 drop 重复、去重台账（§3 I-3） |
| 3 | conversation.test 金标准漂移 | FE B3 pre-existing 红挂账 | 控制器豁免 + 立即单独任务重录（§3 I-2） |

### 顺手修（<5 分钟，建议合并前捎带，不强制）
| # | 条目 | 来源 |
|---|---|---|
| 4 | bianque_api.go:705「202 受理」注释残留 | 后端 A3 M3 |
| 5 | errcode.go 包头「239 处 mw.Fail」陈述过期 | 本次新发现 M-4 |

### 带病合入（移交清单，均不阻断）
**后端（13 条）**
| # | 条目 | 来源 | 一句话理由 |
|---|---|---|---|
| 6 | codedRespOfStatus 死回退分支 common.go:305-306 | A3 M1 | FromBizError 构造输入不可能 nil，防御性冗余 |
| 7 | failSessionCoded 依赖 BizError BizCode==404 构造前提 | A3 M2 | 现网所有 404 均经 repo NewNotFoundError；未来换错误形态才失效 |
| 8 | 4091 探针保持探针形态（竞态窗不可确定性驱动） | A6 deferred | 注释已自证；4090 已换真站点链 |
| 9 | repo limit=0 防御 doc 声明 | B1 M-1 | 文档 |
| 10 | TeamFilter 属主穿透语义补文档 | B2 M-1 | 文档 |
| 11 | 三处注释重复卫生 | B2 M-2 | 化妆 |
| 12 | after 负值静默按无游标（before 负值 400，不对称） | B4 M-1 | bind 层 i64 固有；可选对称校验一行+测试 |
| 13 | GetSessionSnapshot view 收编挂账 | B4 deferred | 行为不变（raw 透传），后续批收编 |
| 14 | Makefile FRONTEND_DIR 缺省路径双 worktree 布局 | B4 deferred | 构建约定批 |
| 15 | B5 三化妆项（Makefile 回显/标记邻近性/Error 1） | B5 | 化妆 |
| 16 | C1 三项（消费边界注记/Hub 变异依赖注释/基线脏注释） | C1 | 注释类 |
| 17 | **policy 门禁收窄 forbid_import_regex（extapi→engine 整包放行收窄到 events 子包）** | C2 deferred | **移交清单置顶一**：policy 工具 HasPrefix 限制收窄不了；治理面加宽在库，下个治理批补 |
| 18 | **repo 级 WHERE type IN 下推** | C2 deferred | **移交清单置顶二**：frames=report 现无前端消费方=休眠面；D/E/F 批接前端消费前须落 |
| 19 | C4 三项（报告计数/降级文案/一行断言） | C4 | 报告与 nice-to-have |

**后端功能角落（2 条，建议后续批早修）**
| # | 条目 | 来源 |
|---|---|---|
| 20 | ask_user 单委派死路（受委派人必撞 403） | C3 M-2 / §3 M-2 |
| 21 | 匿名审计 Actor 空 + DelegatedTo 冗余回查 + 重复委派无次数闸 + 列表快照面未填 delegated_to | C3 M-3/M-4/deferred×2 |

**前端（9 条）**
| # | 条目 | 来源 | 一句话理由 |
|---|---|---|---|
| 22 | 英文黑话正则既有局限 | A4 M2 | pre-existing |
| 23 | useSessionEvents:216 注释过度承诺 + detailError 未按 selectedId 收窄 | A5 M1/M2 | **批 H 已认领**（有归属，不算漂） |
| 24 | B3 三项（已删行滞留尾部/降级态按钮共存/limit 省略风格） | B3 | 合并不回缩的删除滞后是记录在案的取舍 |
| 25 | 卡级提交路径回归测试缺（grep 假命中教训） | C5 M-3 | 后续补卡级 e2e |
| 26 | 列表行 Tag 未卡 status（防御 nit） | C5 M-4 | 数据面 approved_steps 恒空 pending |
| 27 | C6 四项（回读失败双 toast/candidates 无 string 过滤/rc-select portal 脆断言/decide 7 位置参数 options 化） | C6 | nit/脆断言/重构建议 |
| 28 | FE approval_delegated 无投影联动（本次终审新观察，同 M-3） | 新 | 移交批 F/后续批 |
| 29 | FE 无 frames=report 消费方 | 新 | 休眠面（与 #18 配对盯梢） |

---

## 8. 附：终审现场核验证据索引

- 红线1：`internal/extapi/runs.go:107,317`；红线 schema：diff AutoMigrate 6 命中全 `_test.go`、`internal/model/` 无 delegated_to 列；红线3：`grep mw.ErrorResp/mw.Fail`（prod）=0
- 单源：`internal/engine/events/filter.go`（AllowReportFrame/AllowExtAPIFrame）；`internal/errcode/errcode.go`（codeByHTTP 单源，codedRespOfStatus 借 FromBizError 防抄第二张表）
- 信封桥：`biz/handler/bianque/common.go`（writeCodedErrorResp 支持 http/body 分离；failCoded 三层；failSessionCoded 经 repo.IsNotFound）
- 委派链：`internal/service/approval/approval_svc.go:383-475`（Delegate 五校验/DelegatedTo 投影 approval_id 对齐/DelegateCandidates 空切片契约）；`bianque_api.go` Decide（救援读三条件逃生门、分离闸 delegate 直通、L4 不透名单）
- 分页：`internal/repo/repo_session.go`（SessionCursor/Encode/Decode/SessionListOpts/Page limit+1）；`internal/service/session/session_svc.go`（ListSummariesPage 钳制/REQ_INVALID/批733 豁免）
- 三保险：`biz/router/bianque/bianque.go:117`（标记）、`contract_test.go`（双校验）、`Makefile idl-gen` 闸、`docs/DONE_CHECKLIST.md` 2.9
- 前端：`src/api/client.ts`（errorCode/data/isErrorCode）、`src/store/sessionStore.ts`（refreshSessions 合并不回缩/loadMoreSessions 游标判尽）、`src/utils/approvedSteps.ts`（三函数单源）、`src/components/timeline/ApprovalCard.tsx`（委派区/L4 双钳制/stepsToSubmit 门控）
- 门禁复跑：后端 7 包 go test 全绿 / go vet 净 / architecture-check 通过 / gofmt 净；前端 build 绿 / test 1335/1336（唯一红=pre-existing I-2）
