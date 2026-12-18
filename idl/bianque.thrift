// bianque.thrift — API 契约唯一事实源（主文件：service 声明 + 按域 include）。
// 结构体按域拆分在同目录 *.thrift：common/session/approval/expert/skill/mcp/
// lineage/credential/audit/overview/plugin/automation（新增域 = 新增文件 + 在此 include）。
// 各拆分文件不再声明 namespace go —— thriftgo 以文件名为 Go 包名，生成层落位
// biz/model/<域>/（package <域>）；handler/router 落位随主文件名 biz/…/bianque。
// 全量生成：`make idl-gen`（hz update）→ biz/{model,router,handler} 三层；
// 路由与 model 一律生成物，handler 体手写填肉（hz update 增量追加，不覆盖已有方法体）。
// 例外（体直写）：GET /sessions/:id/events（SSE 流式）、GET /cases/:id/report
// （Markdown 直出）——路由照常生成，仅方法体不经 resp JSON 序列化。

include "common.thrift"
include "access.thrift"
include "feedback.thrift"
include "session.thrift"
include "approval.thrift"
include "expert.thrift"
include "skill.thrift"
include "mcp.thrift"
include "lineage.thrift"
include "resourcegraph.thrift"
include "credential.thrift"
include "audit.thrift"
include "diagnostics.thrift"
include "overview.thrift"
include "plugin.thrift"
include "automation.thrift"
include "alert.thrift"
include "chain.thrift"
include "knowledge.thrift"
include "settings.thrift"
include "auth.thrift"
include "accesslog.thrift"
include "memory.thrift"
include "im.thrift"
include "file.thrift"
include "webhook.thrift"
include "ticket.thrift"
include "artifact.thrift"
include "team.thrift"
include "eval.thrift"
include "brain.thrift"
include "workspace.thrift"
include "asset.thrift"
include "assetscope.thrift"
include "requirement.thrift"
include "project.thrift"
include "runner.thrift"
include "sandbox.thrift"
include "rsi.thrift"

service BianqueAPI {
    // ── 身份面（spec 2026-09-21-identity-isolation-accesslog）──
    // 登录（收编匿名期会话）
    auth.LoginResultView Login(1: auth.LoginReq req) (api.post="/api/v1/auth/login")

    // 受控注册（邀请码闸门；注册即登录+收编）
    auth.LoginResultView Register(1: auth.RegisterReq req) (api.post="/api/v1/auth/register")

    // 当前身份（匿名附今日剩余提问额度）
    auth.MeView Me() (api.get="/api/v1/auth/me")

    // 助手个人偏好（登录用户；新会话缺省值）
    auth.UserPrefView GetMyPreferences() (api.get="/api/v1/me/preferences")
    auth.UpdateUserPrefView UpdateMyPreferences(1: auth.UpdateUserPrefReq req) (api.post="/api/v1/me/preferences/update")

    // OIDC SSO 状态（登录页渲染 SSO 入口的判据；未配置 enabled=false）
    auth.OidcStatusView OidcStatus() (api.get="/api/v1/auth/oidc/status")

    // OIDC 发起登录：302 跳 IdP 授权页（state+nonce+PKCE S256；未配置 404）。
    // 返回 EmptyResp——handler 直写 302/404 不落信封（同 mcp/oauth/callback 形态）。
    common.EmptyResp OidcLogin(1: auth.OidcLoginReq req) (api.get="/api/v1/auth/oidc/login")

    // OIDC 回调：code 换 token → 验签 → 账号 link → 302 <console_redirect>?token=…（错误 ?error=…）
    common.EmptyResp OidcCallback(1: auth.OidcCallbackReq req) (api.get="/api/v1/auth/oidc/callback")

    // 改密（登录态）
    auth.ChangePasswordView ChangePassword(1: auth.ChangePasswordReq req) (api.post="/api/v1/auth/password")

    // 生成邀请码（admin）
    auth.InviteCodeView CreateInvite(1: auth.CreateInviteReq req) (api.post="/api/v1/invites")

    // 邀请码列表（admin）
    auth.InviteListView ListInvites() (api.get="/api/v1/invites")

    // 作废邀请码（admin；幂等）
    common.EmptyResp RevokeInvite(1: auth.RevokeInviteReq req) (api.post="/api/v1/invites/revoke")

    // 访问行为日志（admin；identity/ip/path 前缀筛选）
    accesslog.AccessLogListView ListAccessLogs(1: accesslog.ListAccessLogsReq req) (api.get="/api/v1/access-logs")

    // ── 评测在线化（批次九十七，G5；admin——真实 LLM 消耗额度面）──
    eval.EvalSetList ListEvalSets() (api.get="/api/v1/evals/sets")
    eval.EvalSetView CreateEvalSet(1: eval.CreateEvalSetReq req) (api.post="/api/v1/evals/sets")
    eval.EvalRunList ListEvalRuns() (api.get="/api/v1/evals/runs")
    eval.EvalRunView CreateEvalRun(1: eval.CreateEvalRunReq req) (api.post="/api/v1/evals/runs")
    eval.EvalRunDetail GetEvalRun(1: eval.EvalRunIdReq req) (api.get="/api/v1/evals/runs/:id")
    common.EmptyResp CancelEvalRun(1: eval.EvalRunIdReq req) (api.post="/api/v1/evals/runs/:id/cancel")

    // 企微智能机器人回调（批次一百零一；公开回调面验签+AES，未配置通道 → 404）
    common.EmptyResp WecomVerify(1: im.WecomCallbackReq req, 2: im.WecomCallbackQuery q) (api.get="/api/v1/im/wecom/:slug/callback")
    common.EmptyResp WecomMessage(1: im.WecomCallbackReq req, 2: im.WecomCallbackQuery q) (api.post="/api/v1/im/wecom/:slug/callback")

    // ── 团队域（批次九十四，G2b；admin 管理面；mine 供登录用户取自身所属）──
    team.TeamList ListTeams() (api.get="/api/v1/teams")
    team.TeamView CreateTeam(1: team.CreateTeamReq req) (api.post="/api/v1/teams")
    team.TeamView GetTeam(1: team.TeamSlugReq req) (api.get="/api/v1/teams/:slug")
    common.EmptyResp TransferOwnership(1: team.TransferOwnershipReq req) (api.post="/api/v1/teams/:slug/transfer")
    team.TeamView UpdateTeam(1: team.UpdateTeamReq req) (api.post="/api/v1/teams/:slug/update")
    common.EmptyResp DeleteTeam(1: team.TeamSlugReq req) (api.post="/api/v1/teams/:slug/delete")
    // 用户名册（批次二百四十九：团队加成员选择器数据源；admin 面）。
    // 批次四百三十八：加 include_disabled 开关——管理台含停用账号（账号生命周期闭环），
    // 成员选择器仍只列未停用账号（缺省语义不变）。
    auth.ListUsersView ListUsers(1: auth.ListUsersReq req) (api.get="/api/v1/users")

    // 全局角色变更（批次二百六十七；admin-only，viewer 只读档指派入口）
    auth.SetUserRoleView SetUserRole(1: auth.SetUserRoleReq req) (api.post="/api/v1/users/:username/role")

    // 账号启停（批次四百三十八；admin-only）：企业级账号生命周期闭环的控制面。
    // enabled=false=停用（存量 token 即刻作废，不等 JWT TTL）；true=恢复启用。
    auth.SetUserEnabledView SetUserEnabled(1: auth.SetUserEnabledReq req) (api.post="/api/v1/users/:username/enabled")

    // 数据主体权利面（批次二百六十八；export=admin 或本人，erase=admin-only）
    auth.UserDataExportView ExportUserData(1: auth.UserDataEraseReq req) (api.get="/api/v1/users/:username/export")
    auth.UserDataEraseView EraseUserData(1: auth.UserDataEraseReq req) (api.post="/api/v1/users/:username/erase")

    // 一键诊断包（批次二百七十五；admin-only，售后/支持取证）
    diagnostics.DiagnosticsBundleView GetDiagnosticsBundle() (api.get="/api/v1/diagnostics/bundle")

    team.TeamView AddTeamMember(1: team.TeamMemberReq req) (api.post="/api/v1/teams/:slug/members")

    // 成员角色变更（批次二百四十五角色细化：admin=团队管理员可管本队成员；owner 行拒改）
    team.ChangeTeamMemberRoleView SetTeamMemberRole(1: team.ChangeTeamMemberRoleReq req) (api.post="/api/v1/teams/:slug/members/:username/role")
    common.EmptyResp RemoveTeamMember(1: team.TeamMemberReq req) (api.post="/api/v1/teams/:slug/members/remove")
    team.MyTeamsView MyTeams() (api.get="/api/v1/teams/mine")

    // 会话分叉（批次九十八，G7）：复制既有会话为独立新会话（锚点接管+承接上下文）；
    // 源读权限即可（CanView），产出归属操作者
    session.CreateSessionView ForkSession(1: session.ForkSessionReq req) (api.post="/api/v1/sessions/:session_id/fork")

    // 会话列表（批B1：keyset 分页，游标=base64url(rfc3339nano|id)，序=updated_at DESC,id DESC；
    // limit 缺省 50 上限 200。响应形状破坏性变更 {sessions}→{items, next_cursor}，前端 B3 同窗适配）
    session.ListSessionsView ListSessions(1: session.ListSessionsReq req) (api.get="/api/v1/sessions")

    // 创建会话（报障/巡检入口）
    session.CreateSessionView CreateSession(1: session.CreateSessionReq req) (api.post="/api/v1/sessions")

    // 会话详情（含环节树；批B4：裸 Query view=full|summary 档位，空=完整档，非法 400+REQ_INVALID）
    session.SessionDetailView GetSession(1: session.GetSessionEventsReq req) (api.get="/api/v1/sessions/:session_id")
    session.SessionSnapshotView GetSessionSnapshot(1: session.GetSessionEventsReq req) (api.get="/api/v1/sessions/:session_id/snapshot")

    // 注入输入（多轮续跑；终态会话可重新触发）
    session.InjectInputView InjectInput(1: session.InjectInputReq req) (api.post="/api/v1/sessions/:session_id/input")

    // 事件流（SSE 流式——handler 体手写，不经生成 resp 序列化）。JSON 回填模式 format=json；
    // 批B4：before/after 互斥（同传 400+PAGINATION_INVALID_COMBINATION），limit/before
    // 非法 400+REQ_INVALID（详见 session.GetSessionEventsReq 注记）
    common.EmptyResp GetSessionEvents(1: session.GetSessionEventsReq req) (api.get="/api/v1/sessions/:session_id/events")

    // 取消会话（created/running/waiting_approval → cancelled 终态；running 为协作式取消；
    // 他副本编排中时 accepted=true 受理，控制事件异步生效——P2-1）
    session.CancelSessionView CancelSession(1: session.CancelSessionReq req) (api.post="/api/v1/sessions/:session_id/cancel")

    // 暂停工作流运行（#28 对标 LoopForge LOOP pause/resume：仅 entry=chain；波次边界
    // 协作让行，当前波节点跑完后不再调度下一波；跨副本经 DB 状态生效）
    session.SessionPauseView PauseSession(1: session.GetSessionEventsReq req) (api.post="/api/v1/sessions/:session_id/pause")

    // 继续已暂停的工作流（状态回 running；执行副本 1s DB 轮询内续跑同一轮）
    session.SessionPauseView ResumeSession(1: session.GetSessionEventsReq req) (api.post="/api/v1/sessions/:session_id/resume")

    // 打开会话即落已读游标（批六四八未读标记）：幂等 upsert；权限=会话读权限。
    session.MarkSessionReadView MarkSessionRead(1: session.GetSessionEventsReq req) (api.post="/api/v1/sessions/:session_id/read")

    // 会话标题重命名（任意状态；首条输入事件原文不动）
    common.EmptyResp RenameSession(1: session.RenameSessionReq req) (api.post="/api/v1/sessions/:session_id/rename")

    // 终态会话硬删（级联清事件/环节/审批；非终态 409）
    common.EmptyResp DeleteSession(1: session.SessionIDReq req) (api.post="/api/v1/sessions/:session_id/delete")

    // ── 会话只读分享（token 制，可撤销）──
    // 取或建活跃分享（重复调用复用同 token，链接稳定）
    session.ShareView CreateSessionShare(1: session.SessionIDReq req) (api.post="/api/v1/sessions/:session_id/share")

    // 撤销分享（幂等；撤销后链接 404）
    common.EmptyResp RevokeSessionShare(1: session.SessionIDReq req) (api.post="/api/v1/sessions/:session_id/share/revoke")

    // 解析分享 → 会话（只读查看用；撤销/不存在 404）
    session.ShareResolveView ResolveSessionShare(1: session.ShareResolveReq req) (api.get="/api/v1/shares/:token")

    // 排队输入列表（admitted，准入序；P2-3 真队列管理面）
    session.SessionQueueView ListSessionQueue(1: session.GetSessionEventsReq req) (api.get="/api/v1/sessions/:session_id/queue")

    // 会话已执行链节点（#26 审批退回重跑的目标候选；chain_node 事件投影，最近状态）
    approval.ChainNodeTargetsView ListSessionChainNodes(1: session.GetSessionEventsReq req) (api.get="/api/v1/sessions/:session_id/chain-nodes")

    // spill 溢出存档清单（批三百零一，控制台取回面；与 read_spill 同会话隔离判据）
    session.SessionSpillsView GetSessionSpills(1: session.GetSessionEventsReq req) (api.get="/api/v1/sessions/:session_id/spills")

    // spill 分页取回（?name=&offset=&limit=；净化/分页语义与 read_spill 工具同源 internal/spill）
    session.SpillContentView GetSessionSpillContent(1: session.SpillContentReq req) (api.get="/api/v1/sessions/:session_id/spills/content")

    // 移除排队条目（仅 admitted；留痕 queue_removed 事件）
    session.SessionQueueView DeleteSessionQueueItem(1: session.QueueItemReq req) (api.delete="/api/v1/sessions/:session_id/queue/:input_id")

    // 排队条目立即执行（接管语义：ErrSteered 中止当前轮，以本条目开新一轮）
    session.PromoteQueueItemView PromoteSessionQueueItem(1: session.QueueItemReq req) (api.post="/api/v1/sessions/:session_id/queue/:input_id/promote")

    // 编辑排队条目（steer=true 编辑并立即执行＝引导；#10 队列编辑面）
    session.SessionQueueView UpdateSessionQueueItem(1: session.UpdateQueueItemReq req) (api.post="/api/v1/sessions/:session_id/queue/:input_id/update")

    // 绑定/替换会话目标（P3-1 目标驻留；active 目标覆写 objective，终态重设从零计轮）
    session.SetGoalView SetSessionGoal(1: session.SetGoalReq req) (api.post="/api/v1/sessions/:session_id/goal")

    // 取消会话目标
    session.CancelGoalView CancelSessionGoal(1: session.GetSessionEventsReq req) (api.delete="/api/v1/sessions/:session_id/goal")

    // 设置会话思考档位（P2-4：auto|on|off；下一轮编排生效）
    session.SetThinkingView SetSessionThinking(1: session.SetThinkingReq req) (api.post="/api/v1/sessions/:session_id/thinking")

    // 运行中切换执行策略模式（批次二百五十：confirm|auto|plan|full；下一轮生效；
    // 审批分离开启时切 auto|full 拒绝——与创建准入同法）
    session.SetPolicyModeView SetSessionPolicyMode(1: session.SetPolicyModeReq req) (api.post="/api/v1/sessions/:session_id/policy-mode")

    // 手动压缩跨轮记忆（批次三十六，对标 ZCode /compact；running/waiting_approval 拒绝）
    session.CompactSessionView CompactSession(1: session.CompactSessionReq req) (api.post="/api/v1/sessions/:session_id/compact")

    // 设置会话对话模式（批次四十：auto|quick|deep；下一轮生效）
    session.SetSessionModeView SetSessionMode(1: session.SetSessionModeReq req) (api.post="/api/v1/sessions/:session_id/mode")

    // 设置会话级自定义设定（批次二百三十五「灵魂设定」；自由文本，空串=清除；下一轮生效）
    session.SetSessionInstructionView SetSessionInstruction(1: session.SetSessionInstructionReq req) (api.post="/api/v1/sessions/:session_id/instruction")

    // 会话级选模（批次二百五十二，全量开放：档案名或空=平台缺省；下一轮生效；匿名强制缺省）
    session.SetModelView SetSessionModel(1: session.SetModelReq req) (api.post="/api/v1/sessions/:session_id/model")

    // 运行中钉/解钉专家（批次二百五十五，@提及通道：slug 空=解钉；存在性/团队派发闸
    // 与创建面同一套校验缝；下一轮生效）
    session.SetSessionPinnedView SetSessionPinned(1: session.SetSessionPinnedReq req) (api.post="/api/v1/sessions/:session_id/pinned")

    // 可选模型档案清单（批次二百五十二用户面：名称+模型名；匿名 403）
    session.ModelsView ListModels(1: session.ListModelsReq req) (api.get="/api/v1/models")

    // 挂/摘团队（批次二百四十前端面；属主或 admin，非 admin 须本队成员；团队日配额在服务层）
    session.SetSessionTeamView SetSessionTeam(1: session.SetSessionTeamReq req) (api.post="/api/v1/sessions/:session_id/team")

    // 节点级重跑（M3-C3，kernel#561）：仅终态会话；reopen=级联后继、force=仅目标。
    session.RerunNodeView RerunSessionNode(1: session.RerunNodeReq req) (api.post="/api/v1/sessions/:session_id/rerun-node")

    // 运行详情节点检查器（LoopForge 对标）：会话节点产物清单/单节点全文（读面，
    // 分享可见；产物不存在 404 而非空壳）。
    session.SessionNodesView ListSessionNodes(1: session.GetSessionEventsReq req) (api.get="/api/v1/sessions/:session_id/nodes")
    session.SessionNodeView GetSessionNode(1: session.SessionNodeReq req) (api.get="/api/v1/sessions/:session_id/nodes/:node_id")
    // 历史运行回放（#19）：当前配置重跑首条输入，新会话独立运行。
    session.ReplaySessionView ReplaySession(1: session.ReplaySessionReq req) (api.post="/api/v1/sessions/:session_id/replay")
    // 节点执行窗口事件（LoopForge 节点日志面）：id ∈ [event_id_start,event_id_end]，
    // after= 前向分页；无区间（历史产物）404，前端回落近似窗口。
    common.EmptyResp GetSessionNodeEvents(1: session.SessionNodeReq req) (api.get="/api/v1/sessions/:session_id/nodes/:node_id/events")

    // 诊断质量反馈（批次四十七，对标 ZCode feedback 现场预填；匿名可提交，creator
    // 取请求身份）
    feedback.CreateFeedbackView CreateFeedback(1: feedback.CreateFeedbackReq req) (api.post="/api/v1/sessions/:session_id/feedback")

    // 反馈管理列表（admin-only）
    feedback.ListFeedbackView ListFeedback(1: feedback.ListFeedbackReq req) (api.get="/api/v1/feedback")

    // 反馈治理（0.11.0 LoopForge feedback triage 对齐）：status/assignee/备注。
    feedback.FeedbackItemView TriageFeedback(1: feedback.TriageFeedbackReq req) (api.post="/api/v1/feedback/:id/triage")

    // 个人访问密钥（0.14.0 LoopForge access 对齐）：自助创建/列表/撤销。
    // 仅登录态 JWT 可管理（密钥本身不得再签发密钥）。
    access.AccessTokenList ListAccessTokens(1: access.ListAccessTokensReq req) (api.get="/api/v1/access/tokens")
    access.CreateAccessTokenView CreateAccessToken(1: access.CreateAccessTokenReq req) (api.post="/api/v1/access/tokens")
    access.RevokeAccessTokenView RevokeAccessToken(1: access.RevokeAccessTokenReq req) (api.delete="/api/v1/access/tokens/:id")

    // 审批单详情
    approval.ApprovalView GetApproval(1: approval.GetApprovalReq req) (api.get="/api/v1/approvals/:approval_id")

    // 审批单列表（跨会话审批中心；status 过滤 + 分页）
    approval.ApprovalListView ListApprovals(1: approval.ListApprovalsReq req) (api.get="/api/v1/approvals")

    // 平台总览聚合（控制台仪表盘；单面聚合失败降级不 500）。days query 聚合窗口档位
    // 7|14|30（批B4：缺省 7，非法 400+REQ_INVALID，不再静默回落）
    overview.OverviewView GetOverview() (api.get="/api/v1/overview")

    // 总览实时活动流（SSE 直写；handler 体手写，不经生成 resp 序列化）。
    // 响应体类型是**占位**：SSE 帧流不是 IDL 可表达的响应体，故与
    // /sessions/:id/events 同一约定声明 common.EmptyResp。
    // 此前此处声明的是 overview.OverviewView——那个类型与实际帧**毫无关系**
    // （帧是逐条活动记录，不是总览聚合），是一句**没人校验的占位谎言**：
    // 读 IDL 的人会以为该端点返回总览视图。
    // **帧的数据形态见 overview.ActivityItemView**（字段集与生产者
    // repo.ActivityRow 的逐字段对齐由 activity_wire_test.go 钉住）。
    // ⚠️ 本路由**刻意不在 IDL 声明**（批次四百二十一）：
    // 真实实现是**手写的 SSE 流**（biz/handler/bianque/overview_extra.go 的
    // GetOverviewActivity：after 游标断线续传 + 非 admin 只收自己会话事件），
    // 而 IDL 里的声明只能是 common.EmptyResp 占位（帧是逐条活动记录，不是总览视图）。
    // ⇒ 在 IDL 声明它会让 `hz update` 生成一份**同名空壳**（EmptyResp）⇒ 与手写
    // 实现**函数重名冲突** ⇒ 整个 biz 包编译不过（此前 HEAD 之所以能编译，是因为
    // 没人重跑 idl-gen）。
    // ⇒ 改由**契约门禁的手写路由例外清单**登记（见 biz/handler/bianque/contract_test.go）。

    // 知识检索（K2：rag 后端 local/hybrid/milvus，与 platform/knowledge-base 工具同源；KB 未配置=enabled:false）
    knowledge.KnowledgeSearchView SearchKnowledge(1: knowledge.KnowledgeSearchReq req) (api.get="/api/v1/knowledge/search")

    // 知识库状态元信息（批次二百三十四状态显形面：后端形态/向量面/语料构成/飞轮治理）
    knowledge.KnowledgeStatusView KnowledgeStatus() (api.get="/api/v1/knowledge/status")

    // 知识文档清单（批次二百三十四文档管理面：路径/来源/组键/大小/更新时间，updated_at 降序；
    // 批次四百四十九补分页与过滤——生产 5998 篇时全量直返 5.5s/1.4MB 已不可用）
    knowledge.KnowledgeDocListView ListKnowledgeDocs(1: knowledge.KnowledgeDocListReq req) (api.get="/api/v1/knowledge/docs")

    // 知识文档内容+切块只读预览（切块与索引侧同源状态机）
    knowledge.KnowledgeDocContentView GetKnowledgeDoc(1: knowledge.KnowledgeDocQueryReq req) (api.get="/api/v1/knowledge/doc")

    // 新建知识文档（粘贴文本/前端读本地文件直传文本；写盘+milvus 增量索引+词料路重建）
    knowledge.KnowledgeDocContentView CreateKnowledgeDoc(1: knowledge.KnowledgeDocCreateReq req) (api.post="/api/v1/knowledge/doc")

    // 编辑知识文档（路径不变、正文替换；写盘+定点重索引+词料路重建；权限沿删除面）
    knowledge.KnowledgeDocContentView UpdateKnowledgeDoc(1: knowledge.KnowledgeDocUpdateReq req) (api.post="/api/v1/knowledge/doc/update")

    // 删除知识文档（删盘+milvus 定点删除+词料路重建；防穿越校验；POST 带 body 形态
    // 对齐 credentials/delete 先例——DELETE+body 有代理剥体风险且 client.del 不带 body）
    knowledge.KnowledgeDocDeleteView DeleteKnowledgeDoc(1: knowledge.KnowledgeDocDeleteReq req) (api.post="/api/v1/knowledge/doc/delete")

    // 检索观测（批次四百四十九 A1）：文档热度榜/零命中查询榜/检索趋势。
    // 数据源=bq_event 中 tool=search_knowledge 的调用对（现算，不做汇总表）。
    knowledge.KnowledgeInsightsView KnowledgeInsights(1: knowledge.KnowledgeInsightsReq req) (api.get="/api/v1/knowledge/insights")

    // 知识组治理台（批次四百四十九 A2）：组键/案例数/饱和度/最新更新（组键单源 internal/kbgroup）
    knowledge.KnowledgeGroupListView KnowledgeGroups() (api.get="/api/v1/knowledge/groups")

    // 组折叠（批次四百四十九 A2 写面）：保最新 keep 条删其余（复用删除通道：文件删除+向量面定点删除+词料路重扫）
    knowledge.KnowledgeGroupCollapseView CollapseKnowledgeGroup(1: knowledge.KnowledgeGroupCollapseReq req) (api.post="/api/v1/knowledge/groups/collapse")

    // 案例提升为手册（批次四百四十九 A3）：复制案例到 knowledge 根成手册（脚手架剥除由服务端做）
    knowledge.KnowledgeDocPromoteView PromoteKnowledgeDoc(1: knowledge.KnowledgeDocPromoteReq req) (api.post="/api/v1/knowledge/doc/promote")

    // 知识审核流（M5-D）：提交候选（任意登录用户；同路径 pending/approved 幂等返回既有行）
    knowledge.KnowledgeReviewView SubmitKnowledgeReview(1: knowledge.KnowledgeReviewSubmitReq req) (api.post="/api/v1/knowledge/reviews")

    // 知识审核流列表（admin；status 空=全部，created_at 降序，limit 缺省 50/上限 200）
    knowledge.KnowledgeReviewListView ListKnowledgeReviews(1: knowledge.KnowledgeReviewListReq req) (api.get="/api/v1/knowledge/reviews")

    // 知识审核流详情（admin；含待写回全文——列表不载荷全文）
    knowledge.KnowledgeReviewDetailView GetKnowledgeReview(1: knowledge.KnowledgeReviewQueryReq req) (api.get="/api/v1/knowledge/review")

    // 批准（admin；写盘+索引+状态收敛；同名文件已存在=409）
    knowledge.KnowledgeReviewView ApproveKnowledgeReview(1: knowledge.KnowledgeReviewDecisionReq req) (api.post="/api/v1/knowledge/review/approve")

    // 驳回（admin；理由必填——驳回无因等于静默丢弃；不触碰知识目录）
    knowledge.KnowledgeReviewView RejectKnowledgeReview(1: knowledge.KnowledgeReviewDecisionReq req) (api.post="/api/v1/knowledge/review/reject")

    // 审批决策（L4 需 confirm_phrase 两次）
    approval.DecideView Decide(1: approval.DecideReq req) (api.post="/api/v1/approvals/:approval_id/decide")

    // 案例报告（Markdown 直出——custom handler 体；批B4：裸 Query view=full|summary，非法 400+REQ_INVALID）
    string GetCaseReport(1: session.GetCaseReportReq req) (api.get="/api/v1/cases/:case_id/report")

    // 目标机连通性预检（创建会话前；经 ask-ops MCP probe_host，继承 ssh config 别名/跳板语义）
    session.HostProbeView ProbeHost(1: session.HostProbeReq req) (api.get="/api/v1/hosts/probe")

    // 主机/集群建议（表单下拉数据源：历史会话目标 + 记忆锚点 + SSH 凭证实例，登录即可读）
    session.HostSuggestView HostSuggest() (api.get="/api/v1/hosts/suggest")

    // 专家名册（平台化：领域包元数据+路由元数据+启停态+锁标记）
    expert.ListExpertsView ListExperts() (api.get="/api/v1/experts")

    // 灵魂只读透出（批次二百三十五「灵魂设定」：平台灵魂段+专家角色 prompt+路由描述，
    // 会话页答主卡「在跟谁说话」展示用；分享 token 守卫拒读）
    expert.ExpertSoulView GetExpertSoul(1: expert.GetExpertSoulReq req) (api.get="/api/v1/experts/soul")

    // 专家启停（基座返回 403；落库+视图原子换+引擎热替换）
    expert.ExpertToggleView SetExpertEnabled(1: expert.SetExpertEnabledReq req) (api.post="/api/v1/experts/enabled")

    // 重扫 experts 目录→全量校验→原子热替换；校验失败 400 带逐条清单，旧视图继续服务
    expert.ReloadExpertsView ReloadExperts() (api.post="/api/v1/experts/reload")

    // 技能挂摘（页面运行时组合专家：覆盖集写 DB，立即生效；reset=true 回文件基座）
    expert.ExpertSkillsView SetExpertSkills(1: expert.SetExpertSkillsReq req) (api.post="/api/v1/experts/skills")

    // 角色定义查看（agent.yaml + 提示词全文；编辑弹窗用；专家管理面权限）
    expert.ExpertContentView GetExpertContent(1: expert.GetExpertContentReq req) (api.get="/api/v1/experts/content")

    // 角色定义保存（写回 agent.yaml + 提示词 + reload 热生效；失败自动回滚）
    expert.SetExpertContentView SetExpertContent(1: expert.SetExpertContentReq req) (api.post="/api/v1/experts/content")

    // 删除平台级自定义角色（目录移入 _trash + reload 热生效；失败自动回滚）
    expert.DeleteExpertView DeleteExpert(1: expert.DeleteExpertReq req) (api.post="/api/v1/experts/delete")

    // 角色定义历史版本列表（编辑保存自动归档旧版本；新→旧；最多保留 20 个）
    expert.ExpertRevisionsView GetExpertRevisions(1: expert.GetExpertRevisionsReq req) (api.get="/api/v1/experts/revisions")

    // 技能名册（独立管理：元数据+mode+来源+被引用专家）
    skill.ListSkillsView ListSkills() (api.get="/api/v1/skills")

    // 技能注入模式切换（写回 SKILL.md frontmatter + 自动重载）
    skill.SkillModeView SetSkillMode(1: skill.SetSkillModeReq req) (api.post="/api/v1/skills/mode")

    // 技能正文查看（frontmatter 元数据单列；编辑器只改正文）
    skill.SkillContentView GetSkillContent(1: skill.GetSkillContentReq req) (api.get="/api/v1/skills/content")

    // 技能正文保存（frontmatter 保留 + 自动 reload 热生效）
    skill.SkillContentView SetSkillContent(1: skill.SetSkillContentReq req) (api.post="/api/v1/skills/content")

    // 会话提炼 SKILL.md 草稿（只读不落盘；确认后经 CreateSkill 入库）
    skill.SkillDraftView DistillSession(1: skill.DistillSessionReq req) (api.post="/api/v1/sessions/:session_id/distill")

    // 技能新建（写 experts/<pack>/skills/<name>/SKILL.md + 热生效；重名/目录冲突 409）
    skill.CreateSkillView CreateSkill(1: skill.CreateSkillReq req) (api.post="/api/v1/skills")

    // ── 一句话创建资产（批次四百六十三）──
    // 统一草稿口：一句自然语言 → 四类资产（skill/expert/pack/chain）的草稿，**不落盘**；
    // 落盘走各类型自己的创建接口（skills/experts/packs/chains），人确认后才落地。
    asset.AssetNlDraftView NlAssetDraft(1: asset.AssetNlDraftReq req) (api.post="/api/v1/assets/nl-draft")

    // 专家新建（写 experts/<pack>/<dir>/agent.yaml + prompt.md + 热生效；重名/目录冲突 409）
    expert.CreateExpertView CreateExpert(1: expert.CreateExpertReq req) (api.post="/api/v1/experts")

    // 领域包新建（写 experts/<name>/pack.yaml + CHANGELOG.md + 热生效；目录冲突 409）
    asset.CreatePackView CreatePack(1: asset.CreatePackReq req) (api.post="/api/v1/packs")

    // MCP 工具底座清单（配置+授予关系推导工具列+运行时启停态）
    mcp.ListMcpView ListMcp() (api.get="/api/v1/mcp")

    // MCP server 运行时启停（派发时工具不可见，Pool 进程不杀；conf 层禁用不可运行时启用）
    mcp.McpToggleView SetMcpEnabled(1: mcp.SetMcpEnabledReq req) (api.post="/api/v1/mcp/enabled")

    // MCP 治理面（批次一百八十七）：包声明 server 激活位/凭证绑定 DB 覆盖——热生效
    //（池重建+Resync），无需改 conf 重启；conf 原生条目激活归 conf（服务端拒）
    mcp.McpGovernanceView SetMcpGovernance(1: mcp.SetMcpGovernanceReq req) (api.post="/api/v1/mcp/governance")

    // MCP 主动探测（批次三百二十四）：真实建连+工具明细（描述/风险级/输入 schema）——
    // 管理面（建连耗资源，与启停/治理同闸 requireAdmin）
    mcp.McpProbeView ProbeMcpServer(1: mcp.McpProbeReq req) (api.post="/api/v1/mcp/probe")

    // OAuth 授权回调落点（IdP 302 目标；匿名+state 对账，见 mcp.thrift 注释）
    mcp.OAuthCallbackView McpOAuthCallback(1: mcp.OAuthCallbackReq req) (api.get="/api/v1/mcp/oauth/callback")

    // 血缘焦点查询（装配图邻接子图：谁依赖我 / 我依赖谁；未知焦点 404）
    lineage.LineageView GetLineage(1: lineage.GetLineageReq req) (api.get="/api/v1/lineage")

    // 凭证类型名册（schema 动态表单数据源）
    credential.ListCredentialTypesView ListCredentialTypes() (api.get="/api/v1/credential-types")

    // 凭证实例名册（掩码视图；任何响应永不回明文）
    credential.ListCredentialsView ListCredentials() (api.get="/api/v1/credentials")

    // 凭证创建（重名 409；未知类型/校验失败 400）
    credential.CredentialView CreateCredential(1: credential.CreateCredentialReq req) (api.post="/api/v1/credentials/create")

    // 凭证更新（secret 留空=保持不变；type 不可改）
    credential.CredentialView UpdateCredential(1: credential.UpdateCredentialReq req) (api.post="/api/v1/credentials/update")

    // 凭证删除（返回删除前装载该凭证的 server 清单，仅提示不阻塞）
    credential.CredentialDeleteView DeleteCredential(1: credential.DeleteCredentialReq req) (api.post="/api/v1/credentials/delete")

    // 凭证启停（staging-at-boot 语义：MCP server 重启后生效）
    credential.CredentialView SetCredentialEnabled(1: credential.SetCredentialEnabledReq req) (api.post="/api/v1/credentials/enabled")

    // 连通性测试（经 MCP 委托；设施不可用 ≠ 凭证坏；未声明测试 supported=false）
    credential.CredentialTestView TestCredential(1: credential.TestCredentialReq req) (api.post="/api/v1/credentials/test")

    // 自然语言配置凭证草稿（批次一百八十三）：LLM 产「类型+实例名+非敏感字段」草稿→
    // 注册表校验不落库——ok 回填凭证新建表单，secret 类在表单粘贴（服务端强制剥离）
    credential.CredentialNlDraftView NlCredentialDraft(1: credential.CredentialNlDraftReq req) (api.post="/api/v1/credentials/nl-draft")

    // OAuth2 动态授权（批次一百九十七 R8）：admin 发起授权（换 IdP 跳转 URL）+ IdP
    // 回调落点（匿名+state 单次对账；token 密封落库不进响应体）
    credential.CredOAuthAuthorizeView CredOAuthAuthorize(1: credential.CredOAuthAuthorizeReq req) (api.post="/api/v1/credentials/oauth/authorize")
    credential.CredOAuthCallbackView CredOAuthCallback(1: credential.CredOAuthCallbackReq req) (api.get="/api/v1/credentials/oauth/callback")

    // 系统级审计分页（type 前缀过滤；id 倒序；limit≤200 缺省 50）
    audit.AuditListView ListAudit(1: audit.ListAuditReq req) (api.get="/api/v1/audit")

    // 管理操作审计（批次二百六十六，admin）：bq_audit_log 哈希链查询+链完整性校验
    audit.AuditLogListView ListAuditLog(1: audit.ListAuditLogReq req) (api.get="/api/v1/audit-log")
    audit.VerifyAuditLogView VerifyAuditLog(1: audit.VerifyAuditLogReq req) (api.get="/api/v1/audit-log/verify")

    // 凭证重物化（P2-④）：staging 即时重写（ssh 类消费端每次建连重读=即时生效；
    // env 路径绑定型如 kubeconfig 仍需进程重启）
    credential.CredentialResyncListView ResyncCredentials() (api.post="/api/v1/credentials/resync")

    // 插件总览（领域包=插件）：组成聚合 + 环境前提满足态（只读）
    plugin.ListPluginsView ListPlugins() (api.get="/api/v1/plugins")

    // 插件管理（批次五十三市场运行时）：登记 × 装配态（来源/版本/包级启停/漂移）
    plugin.ListPluginAdminView ListPluginAdmin() (api.get="/api/v1/plugins/admin")

    // 被诊断资源知识图谱（批次四百四十八）：平台诊断过哪些机器/集群、每个资源被哪些
    // 专家覆盖过（与装配血缘正交：血缘=会什么，本图=在哪些机器上用过）。
    resourcegraph.ResourceGraphView GetResourceGraph(1: resourcegraph.GetResourceGraphReq req) (api.get="/api/v1/resource-graph")

    // 安装 bundle（目录或 zip；同名已存在 409 语义=报错提示走升级；reload 校验失败自动回滚）
    plugin.PluginOpView InstallPlugin(1: plugin.InstallPluginReq req) (api.post="/api/v1/plugins/install")

    // 升级 market 包（同名 bundle 替换；保留启停组合与安装时间；core 拒绝）
    plugin.PluginOpView UpgradePlugin(1: plugin.UpgradePluginReq req) (api.post="/api/v1/plugins/:name/upgrade")

    // 卸载 market 包（目录移入 experts/_trash 可手工找回；core 拒绝）
    plugin.PluginOpView UninstallPlugin(1: plugin.PluginNameReq req) (api.post="/api/v1/plugins/:name/uninstall")

    // 包级启停（禁用=加载期整包跳过；core 拒绝禁用——治理铁律）
    plugin.PluginOpView SetPluginEnabled(1: plugin.SetPluginEnabledReq req) (api.post="/api/v1/plugins/:name/enable")

    // 回滚到最近一个历史版本（批次四百三十八）：升级/接管后旧版留在 experts/_trash/
    // 此前**无任何入口能装回去** ⇒ 装到坏包只能手工搬目录。当前版本亦退场进 _trash
    // ⇒ 回滚可再回滚。
    plugin.PluginOpView RollbackPlugin(1: plugin.PluginNameReq req) (api.post="/api/v1/plugins/:name/rollback")

    // 市场浏览（批598 A 段：hub index.json 目录源 × 本机登记态合并视图；
    // hub 取件失败 500 带原因——降级假空列表会把「市场不可用」伪装成「市场是空的」）
    plugin.ListMarketView ListMarket() (api.get="/api/v1/market/plugins")

    // 市场按名安装（批598 A 段：hub 包备 staging → 复用 Install 原子管线；TOFU 指纹+
    // 缺前提即拒+破坏性授权即拒——披露闭环与手工 bundle 安装同一套，前端复用）
    plugin.PluginOpView InstallMarketPlugin(1: plugin.MarketInstallReq req) (api.post="/api/v1/market/plugins/:name/install")

    // 市场在线升级（批599 A：hub 取新版 → 复用 Upgrade 原子管线——旧版进 _trash 可
    // 回滚、保留启停组合/安装时间、reload 失败自动还原；api_version 门禁/缺前提/
    // 破坏性授权闸门与手工升级同一套。未登记包拒绝指路 install；未知市场包 404、
    // hub 不可达 502、其余 400——同安装先例）
    plugin.PluginOpView UpgradeMarketPlugin(1: plugin.MarketUpgradeReq req) (api.post="/api/v1/market/plugins/:name/upgrade")

    // 读包用户配置（批598E：打码回显——sensitive→__redacted__，bool/number 字符串化；
    // 附 schema 声明面与 required 缺失判定；未登记包 404）
    plugin.PluginUserConfigView GetPluginUserConfig(1: plugin.PluginNameReq req) (api.get="/api/v1/plugins/:name/user-config")

    // 写包用户配置（批598E：values 全字符串化传输，服务端按 schema.type 解析回 typed；
    // 整份替换——required 缺席/置空=拒绝，未知键=拒绝；审计 plugin.config_set 只记键名）
    plugin.PluginOpView SetPluginUserConfig(1: plugin.SetPluginUserConfigReq req) (api.post="/api/v1/plugins/:name/user-config")

    // ── 用户资产作用域（批次六百二十六：按用户启停插件）──
    // 我的可用面：四类资产 × 状态（全局启停/管理员天花板/本人开关/锁定位/最终可用）。
    assetscope.AssetSurfaceView GetMyAssetSurface() (api.get="/api/v1/me/asset-surface")

    // 我的插件开关（整层全量替换的禁用集；只做减法，不能越权打开管理员关掉的东西）
    assetscope.AssetSurfaceView SetMyAssetScope(1: assetscope.SetAssetScopeReq req) (api.post="/api/v1/me/asset-scope")

    // 指定用户的可用面（admin：天花板编辑器读面）
    assetscope.AssetSurfaceView GetUserAssetSurface(1: assetscope.UserAssetScopeReq req) (api.get="/api/v1/users/:username/asset-surface")

    // 指定用户的天花板写入（admin；整层全量替换的禁用集）
    assetscope.AssetSurfaceView SetUserAssetScope(1: assetscope.SetUserAssetScopeReq req) (api.post="/api/v1/users/:username/asset-scope")

    // ─── 自动化（spec 2026-09-11-automation）───
    // 规则名册（新建在前）
    automation.ListAutomationsView ListAutomations() (api.get="/api/v1/automations")

    // 创建自动化（配额超限 409；cron 非法 400 带解析错误）
    automation.CreateAutomationView CreateAutomation(1: automation.AutomationSpecReq req) (api.post="/api/v1/automations/create")

    // 更新（稀疏：携带字段才覆盖；触发面变更即重算锚点）
    automation.AutomationView UpdateAutomation(1: automation.UpdateAutomationReq req) (api.post="/api/v1/automations/update")

    // 启停（停用不删；已挂任务到点自愈丢弃）
    automation.AutomationView SetAutomationEnabled(1: automation.SetAutomationEnabledReq req) (api.post="/api/v1/automations/enabled")

    // 删除（硬删规则，run 历史保留）
    common.EmptyResp DeleteAutomation(1: automation.AutomationIDReq req) (api.post="/api/v1/automations/delete")

    // 立即执行（人工显式触发：不受重叠 skip 约束、不消耗 max_runs、不动排期）
    automation.TriggerAutomationView TriggerAutomation(1: automation.AutomationIDReq req) (api.post="/api/v1/automations/trigger")

    // 运行历史分页（limit≤200 缺省 50，对齐 ListAudit）
    automation.ListAutomationRunsView ListAutomationRuns(1: automation.AutomationRunsReq req) (api.get="/api/v1/automations/runs")

    // 执行概览（近 N 天 vs 上一窗口；可见规则集口径）
    automation.AutomationExecOverviewView AutomationExecOverview(1: automation.AutomationExecOverviewReq req) (api.get="/api/v1/automations/exec-overview")

    // 自然语言草稿：定时任务抽取（LLM fast 档一次调用；只产草稿不落库——回填新建抽屉人工确认，治理零弱化）
    automation.AutomationNlDraftView NlAutomationDraft(1: automation.AutomationNlDraftReq req) (api.post="/api/v1/automations/nl-draft")

    // cron 预览（未来至多 5 次触发时刻）
    automation.CronPreviewView PreviewAutomationCron(1: automation.CronPreviewReq req) (api.get="/api/v1/automations/preview")

    // ─── 诊断链模板（spec 2026-09-18-chain-v2-workflow）───
    // 模板名册（新建在前；可派发不可路由，三入口触发）
    chain.ListChainsView ListChains() (api.get="/api/v1/chains")

    // 创建（slug 规则/DSL 校验/包链冲突，失败 400 带逐条清单）
    chain.CreateChainView CreateChain(1: chain.CreateChainReq req) (api.post="/api/v1/chains/create")

    // 更新（slug 不可变；spec 全量替换；启用中即时刷新视图）
    chain.ChainTemplateView UpdateChain(1: chain.UpdateChainReq req) (api.post="/api/v1/chains/update")

    // 详情（含 spec_yaml）
    chain.ChainTemplateView GetChain(1: chain.GetChainReq req) (api.get="/api/v1/chains/get")

    // 启停（启用=当前 spec 全量复验；停用=从引擎视图摘除）
    chain.ChainTemplateView SetChainEnabled(1: chain.SetChainEnabledReq req) (api.post="/api/v1/chains/enabled")

    // 删除（仅停用态；被 automation 绑定 409）
    common.EmptyResp DeleteChain(1: chain.ChainIDReq req) (api.post="/api/v1/chains/delete")

    // 手动触发（entry=chain 建会话，治理链零旁路；停用 409）
    chain.RunChainView RunChain(1: chain.RunChainReq req) (api.post="/api/v1/chains/run")

    // 告警 webhook 接入（A2 告警驱动面）：外部告警 → 幂等/风暴合并 → 会话（治理链零旁路）
    alert.AlertWebhookView AlertWebhook(1: alert.AlertWebhookReq req) (api.post="/api/v1/alerts/webhook")

    // ─── 告警路由规则平面（批次一百一十二 DB 化：conf seed→控制台单源；命中落团）───
    alert.AlertRouteList ListAlertRoutes() (api.get="/api/v1/alert-routes")
    alert.AlertRouteView CreateAlertRoute(1: alert.AlertRouteSaveReq req) (api.post="/api/v1/alert-routes")
    alert.AlertRouteView UpdateAlertRoute(1: alert.AlertRouteUpdateReq req) (api.post="/api/v1/alert-routes/:id/update")
    alert.AlertRouteView SetAlertRouteEnabled(1: alert.AlertRouteEnabledReq req) (api.post="/api/v1/alert-routes/:id/enabled")
    common.EmptyResp DeleteAlertRoute(1: alert.AlertRouteIDReq req) (api.post="/api/v1/alert-routes/:id/delete")

    // 链运行历史（entry=chain 会话，新→旧；slug=pinned_expert 查询键）
    chain.ChainRunsView ListChainRuns(1: chain.ChainRunsReq req) (api.get="/api/v1/chains/runs")

    // 保存前校验+结构回显（不落库；复用 ValidateSpec 全量清单）
    chain.ChainValidateView ValidateChainSpec(1: chain.ChainValidateReq req) (api.post="/api/v1/chains/validate")
    chain.ChainMigrateView MigrateChain(1: chain.ChainMigrateReq req) (api.post="/api/v1/chains/migrate")

    // 自然语言草稿：工作流编排生成（LLM 产 YAML→ValidateSpec 全量校验不落库；ok 走 DAG 编辑器预填人工审阅）
    chain.ChainNlDraftView NlChainDraft(1: chain.ChainNlDraftReq req) (api.post="/api/v1/chains/nl-draft")

    // 工作流版本（M4-B，spec §6.1）：草稿只写修订行；发布/回滚切换运行时读取面。
    chain.ChainVersionsView GetChainVersions(1: chain.ChainVersionsReq req) (api.get="/api/v1/chains/:chain_id/versions")
    chain.ChainRevisionView SaveChainDraft(1: chain.ChainSaveDraftReq req) (api.post="/api/v1/chains/:chain_id/draft")
    chain.ChainVersionsView PublishChain(1: chain.ChainPublishReq req) (api.post="/api/v1/chains/:chain_id/publish")
    chain.ChainVersionsView RollbackChain(1: chain.ChainRollbackReq req) (api.post="/api/v1/chains/:chain_id/rollback")

    // 变量键表（批次四百二十一）：下游可引用的产出键权威表（后端单一事实源导出，控制台消费）
    chain.ChainVarKeysView GetChainVarKeys() (api.get="/api/v1/chains/var-keys")

    // 存量体检（批次四百六十八）：已启用但引用了**未注册专家**的链（包被停用/专家下线 ⇒
    // 该链运行期派发被 Guard 拒，not_allowed）。此前此类状态零告警、只有运行期才爆。
    chain.StaleChainImpactsView ListStaleChainImpacts() (api.get="/api/v1/chains/stale-impacts")

    // 会话沉淀草稿（批次二百零三，spec 2026-10-07-promotion-channel-generalexec §2）：诊断会话环节序列确定性抽取成链草稿（LLM 零参与），复用 nl-draft 草稿确认制
    chain.ChainPromoteDraftView PromoteChainDraft(1: chain.ChainPromoteDraftReq req) (api.post="/api/v1/chains/promote-draft")

    // 包声明链 def 只读面（运行时拓扑按 slug 寻结构；自定义链走模板表，不入此端点）
    chain.ChainDefGetView GetChainDef(1: chain.ChainDefGetReq req) (api.get="/api/v1/chains/def")

    // 告警→链路由规则只读清单（conf.Alert.ChainRoutes + 链可用性校验；管理面一期只读）
    chain.ChainAlertRoutesView GetChainAlertRoutes() (api.get="/api/v1/chains/routes")

    // 工具节点试调（单节点 dry-run · tool 面）：只读直调一次；变异工具由审计门拦成待批
    chain.ChainNodeProbeView ProbeChainNode(1: chain.ChainNodeProbeReq req) (api.post="/api/v1/chains/node-probe")

    // ─── 设置页（spec 2026-09-20-console-settings-page；LLM 服务配置）───
    // 读=当前生效值（文件基座⊕DB 覆盖）
    settings.LLMSettingsView GetLLMSettings() (api.get="/api/v1/settings/llm")

    // 写=DB 覆盖层 + 模型链热换装（链装配失败不落库；api_key 空=保持现有密封值）
    settings.UpdateLLMSettingsView UpdateLLMSettings(1: settings.UpdateLLMSettingsReq req) (api.post="/api/v1/settings/llm/update")

    // 连通性探测（直打目标端点，不经 mock 桩；未填字段回落当前生效值）
    settings.TestLLMView TestLLMSettings(1: settings.TestLLMReq req) (api.post="/api/v1/settings/llm/test")

    // 治理与通知组生效视图（审批治理/诊断链与合议/IM 推送）
    settings.GovernanceSettingsView GetGovernanceSettings() (api.get="/api/v1/settings/governance")

    // 保存治理与通知覆盖层并热生效（审批/编排/推送逐次读，立即生效）
    settings.UpdateGovernanceSettingsView UpdateGovernanceSettings(1: settings.UpdateGovernanceSettingsReq req) (api.post="/api/v1/settings/governance/update")
    // ─── 分层记忆平面（批次八十，对标 Octop octop-memory；患者档案事实卡）───
    // 记忆事实卡列表（登录可读；status/锚点过滤）
    memory.MemoryAtomListView ListMemoryAtoms(1: memory.ListMemoryAtomsReq req) (api.get="/api/v1/memory/atoms")

    // 人工新建事实卡（admin；同签名幂等）
    memory.CreateMemoryAtomView CreateMemoryAtom(1: memory.CreateMemoryAtomReq req) (api.post="/api/v1/memory/atoms")

    // 锚点聚合（记忆档案页分组卡；登录可读）
    memory.MemorySubjectListView ListMemorySubjects() (api.get="/api/v1/memory/subjects")

    // 作废事实卡（admin）
    common.EmptyResp DeprecateMemoryAtom(1: memory.DeprecateMemoryAtomReq req) (api.post="/api/v1/memory/atoms/:id/deprecate")

    // 裁决待复核事实卡（admin；confirm=确认/reject=驳回）
    common.EmptyResp ResolveMemoryAtom(1: memory.ResolveMemoryAtomReq req) (api.post="/api/v1/memory/atoms/:id/resolve")

    // 患者画像页（批次八十一，登录可读；content 空=未生成）
    memory.MemorySubjectPageView GetMemorySubjectPage(1: memory.MemorySubjectPageReq req) (api.get="/api/v1/memory/subjects/:kind/:subject/page")

    // 生成/更新画像（admin；active 事实卡 → LLM markdown，mock 确定性占位）
    memory.MemorySubjectPageView GenerateMemorySubjectPage(1: memory.MemorySubjectPageReq req) (api.post="/api/v1/memory/subjects/:kind/:subject/page/generate")

    // 保存人工备注（admin；生成路径永不覆写）
    common.EmptyResp SaveMemorySubjectNotes(1: memory.SaveSubjectNotesReq req) (api.post="/api/v1/memory/subjects/:kind/:subject/page/notes")

    // ─── IM 入站通道平面（批次八十二）───
    // 通道状态（登录可读）
    im.ImChannelsView ListImChannels() (api.get="/api/v1/im/channels")

    // 会话绑定列表（登录可读）
    im.ImBindingsView ListImBindings() (api.get="/api/v1/im/bindings")

    // 回环注入（admin；模拟 IM 用户发言走诊断全链）
    common.EmptyResp LoopbackInject(1: im.LoopbackInjectReq req) (api.post="/api/v1/im/loopback/inject")

    // 回环出站回执（登录可读；回投文本留证）
    im.LoopbackOutboxView ListLoopbackOutbox(1: im.LoopbackOutboxReq req) (api.get="/api/v1/im/loopback/outbox")

    // ─── IM 通道配置 DB 化（批次九十三，写面 admin；写后 Resync 动态生效）───
    common.EmptyResp CreateImChannel(1: im.ImChannelSaveReq req) (api.post="/api/v1/im/channels/create")
    common.EmptyResp UpdateImChannel(1: im.ImChannelSaveReq req) (api.post="/api/v1/im/channels/update")
    common.EmptyResp DeleteImChannel(1: im.ImChannelSlugReq req) (api.post="/api/v1/im/channels/delete")
    common.EmptyResp SetImChannelEnabled(1: im.ImChannelEnabledReq req) (api.post="/api/v1/im/channels/enabled")
    im.ImChannelTestView TestImChannel(1: im.ImChannelSlugReq req) (api.post="/api/v1/im/channels/test")

    // ─── 会话附件面（批次八十三，spec docs/COMPETENCE_UPLIFT_SPEC.md §2）───
    // 上传（multipart；先传后绑——返回 file_id 供创建/注入请求绑定）
    file.UploadFileView UploadFile(1: file.UploadFileReq req) (api.post="/api/v1/files")

    // 下载（体直写例外：裸流+Content-Disposition，不经 JSON 信封；归属=本人或 admin）
    common.EmptyResp DownloadFile(1: file.DownloadFileReq req) (api.get="/api/v1/files/:file_id")

    // ─── 通用 webhook 事件源平面（批次八十四，spec docs/COMPETENCE_UPLIFT_SPEC.md §3）───
    // 接入端点（鉴权 Bearer/X-Webhook-Token 或 HMAC 签名按源；载荷原始 JSON 体直解析）
    webhook.IngestWebhookView IngestWebhook(1: webhook.IngestWebhookReq req) (api.post="/api/v1/hooks/:source")

    // 管理面（全部 admin）：源 CRUD + 密钥重置 + 最近触发留痕
    webhook.WebhookSourceList ListWebhookSources() (api.get="/api/v1/webhook-sources")

    webhook.WebhookSourceView CreateWebhookSource(1: webhook.CreateWebhookSourceReq req) (api.post="/api/v1/webhook-sources")

    webhook.WebhookSourceView UpdateWebhookSource(1: webhook.UpdateWebhookSourceReq req) (api.post="/api/v1/webhook-sources/:name/update")

    common.EmptyResp DeleteWebhookSource(1: webhook.SourceNameReq req) (api.post="/api/v1/webhook-sources/:name/delete")

    webhook.ResetSecretView ResetWebhookSecret(1: webhook.SourceNameReq req) (api.post="/api/v1/webhook-sources/:name/reset-secret")

    webhook.WebhookEventList ListWebhookEvents(1: webhook.ListWebhookEventsReq req) (api.get="/api/v1/webhook-sources/:name/events")

    // ─── 会话产物面（批次八十六，spec docs/COMPETENCE_UPLIFT_SPEC.md §5）───
    // 登记（或同产物追加版本；manageGuard 写语义）
    artifact.RegisterArtifactView RegisterSessionArtifact(1: artifact.RegisterArtifactReq req) (api.post="/api/v1/sessions/:session_id/artifacts")

    // 会话产物聚合列表（sessGuard 读语义）
    artifact.ArtifactListView ListSessionArtifacts(1: artifact.ListSessionArtifactsReq req) (api.get="/api/v1/sessions/:session_id/artifacts")

    // 版本下载（体直写例外：裸流+Content-Disposition；归属随会话 CanView；?version=N 缺省最新）
    common.EmptyResp DownloadArtifact(1: artifact.DownloadArtifactReq req) (api.get="/api/v1/artifacts/:artifact_id")

    // 控制台工作区面（批次四百五十五，spec docs/CONSOLE_WORKBENCH_DESIGN.md §7）：
    // 目标主机目录列举（只读；能力词 console.workspace；目标主机取自会话）
    workspace.ListWorkspaceFilesView ListWorkspaceFiles(1: workspace.ListWorkspaceFilesReq req) (api.get="/api/v1/sessions/:session_id/workspace/files")

    // 目标主机文件读取（只读；内容上限服务端钳制，超限截断并显式标注）
    workspace.ReadWorkspaceFileView ReadWorkspaceFile(1: workspace.ReadWorkspaceFileReq req) (api.get="/api/v1/sessions/:session_id/workspace/file")

    // 目标主机文件改动列表（阶段六：改前内容由 terminalx 落盘归档，旧内容不进 LLM 上下文）
    workspace.ListWorkspaceChangesView ListWorkspaceChanges(1: workspace.ListWorkspaceChangesReq req) (api.get="/api/v1/sessions/:session_id/workspace/changes")

    // 读某条改动的改前内容（ref 服务端校验，防目录穿越）
    workspace.ReadWorkspaceChangeView ReadWorkspaceChange(1: workspace.ReadWorkspaceChangeReq req) (api.get="/api/v1/sessions/:session_id/workspace/change")

    // ─── 模型策略+用量报表（批次八十七，spec docs/COMPETENCE_UPLIFT_SPEC.md §6）───
    // 角色模型策略（admin；换装守门的允许集编选）
    settings.GetModelPoliciesView GetModelPolicies() (api.get="/api/v1/model-policies")

    settings.UpdateModelPoliciesView UpdateModelPolicies(1: settings.UpdateModelPoliciesReq req) (api.post="/api/v1/model-policies/update")

    // 用量/成本报表（admin；按日/按创建者/按模型，?days=7 钳 1~90）
    overview.UsageReportView GetUsageReport(1: overview.GetUsageReportReq req) (api.get="/api/v1/overview/usage-report")

    // 效能报表（M5-B1）：成功率/运行数/人工决策/Token 按日周月分桶（admin 平台面）。
    overview.EfficiencyReportView GetEfficiencyReport(1: overview.GetEfficiencyReportReq req) (api.get="/api/v1/overview/efficiency")
    // 效能报表 SVG 导出（#21）：自包含 SVG 直出（非 JSON 信封，同 report/SSE 例外面）
    common.EmptyResp ExportEfficiencySVG(1: overview.GetEfficiencyReportReq req) (api.get="/api/v1/overview/efficiency.svg")

    // ─── 工单双向取单管理面（批次一百零二，G8 闭环末段；全部 admin）───
    ticket.TicketSourceList ListTicketSources() (api.get="/api/v1/ticket-sources")

    ticket.TicketSourceView CreateTicketSource(1: ticket.TicketSourceSaveReq req) (api.post="/api/v1/ticket-sources")

    ticket.TicketSourceView UpdateTicketSource(1: ticket.TicketSourceUpdateReq req) (api.post="/api/v1/ticket-sources/:slug/update")

    common.EmptyResp SetTicketSourceEnabled(1: ticket.TicketEnabledReq req) (api.post="/api/v1/ticket-sources/:slug/enabled")

    common.EmptyResp DeleteTicketSource(1: ticket.TicketSlugReq req) (api.post="/api/v1/ticket-sources/:slug/delete")

    // ─── 诊断大脑横向参照面（批次二百二十三，P2 参照系）───
    // 基线桶读取（按意图 target；登录态共享部署内同类会话分布）
    brain.GetBrainBaselinesResp GetBrainBaselines(1: string target) (api.get="/api/v1/brain/baselines")

    // 基线样本上报（终态会话脑区分布；session_id upsert 幂等，桶内保留最近 20）
    brain.SaveBrainBaselineResp SaveBrainBaseline(1: brain.SaveBrainBaselineReq req) (api.post="/api/v1/brain/baselines")

    // 会话事件直方图对比（同类失败对比：ids 逗号分隔 ≤8；逐会话 CanView 越权静默跳过）
    brain.CompareBrainSessionsResp CompareBrainSessions(1: brain.GetBrainCompareReq req) (api.get="/api/v1/brain/compare")

    // 病灶链 AI 叙述（LLM 润色，服务端提取链节；CanView 读语义；无链=空 narrative）
    brain.BrainNarrativeView GetBrainNarrative(1: brain.GetBrainNarrativeReq req) (api.get="/api/v1/sessions/:session_id/brain-narrative")

    // ─── 需求域（M1b，spec 2026-12-02-loopforge-full-lifecycle §4.1）───
    // 手动通道（Web）：登录态；自动通道（webhook/ticket/im）为服务端摄取钩子，无 wire 面。
    // keyset 分页镜像批B1：?cursor=&limit=（缺省 50 钳 1..200；坏游标 400）。
    requirement.RequirementList ListRequirements() (api.get="/api/v1/requirements")

    requirement.RequirementBoard GetRequirementBoard() (api.get="/api/v1/requirements/board")
    // 交付分析（LoopForge 统计·交付 Tab 对齐）：四段漏斗 + 负责人/来源/工作流下钻。
    requirement.DeliveryAnalyticsView GetDeliveryAnalytics(1: requirement.DeliveryAnalyticsReq req) (api.get="/api/v1/requirements/analytics")

    // ─── 项目空间（0.23 LoopForge Project 对齐 MVP）───
    project.ProjectListView ListProjects() (api.get="/api/v1/projects")
    project.ProjectView CreateProject(1: project.CreateProjectReq req) (api.post="/api/v1/projects")
    project.ProjectView UpdateProject(1: project.UpdateProjectReq req) (api.post="/api/v1/projects/:id/update")
    project.DeleteProjectView DeleteProject(1: project.DeleteProjectReq req) (api.post="/api/v1/projects/:id/delete")

    requirement.RequirementView GetRequirement(1: requirement.GetRequirementReq req) (api.get="/api/v1/requirements/:requirement_id")

    requirement.RequirementActionView CreateRequirement(1: requirement.CreateRequirementReq req) (api.post="/api/v1/requirements")

    requirement.RequirementActionView UpdateRequirement(1: requirement.UpdateRequirementReq req) (api.post="/api/v1/requirements/:requirement_id/update")

    requirement.RequirementActionView DeliverRequirement(1: requirement.GetRequirementReq req) (api.post="/api/v1/requirements/:requirement_id/deliver")

    requirement.RequirementActionView LinkRequirement(1: requirement.LinkRequirementReq req) (api.post="/api/v1/requirements/:requirement_id/link")

    requirement.RequirementActionView UnlinkRequirement(1: requirement.UnlinkRequirementReq req) (api.post="/api/v1/requirements/:requirement_id/unlink")
    // 手动（重新）派发绑定的工作流模板（M4 模板市场/新需求 LOOP）：建 chain 会话并回链
    requirement.DispatchRequirementView DispatchRequirement(1: requirement.DispatchRequirementReq req) (api.post="/api/v1/requirements/:requirement_id/dispatch")

    common.EmptyResp DeleteRequirement(1: requirement.DeleteRequirementReq req) (api.post="/api/v1/requirements/:requirement_id/delete")

    // ─── 需求自动派发触发（LoopForge 定时任务「LOOP 触发」对齐，spec §6.3）───
    // 全局配置 admin-only；团队配置本队成员或 admin 可管理；扫描候选/派发走既有治理链。
    requirement.RequirementTriggerList ListRequirementTriggers() (api.get="/api/v1/requirement-triggers")

    requirement.RequirementTriggerView UpsertRequirementTrigger(1: requirement.UpsertRequirementTriggerReq req) (api.post="/api/v1/requirement-triggers/upsert")

    requirement.RequirementTriggerRunView RunRequirementTriggerNow(1: requirement.RunRequirementTriggerReq req) (api.post="/api/v1/requirement-triggers/:id/run")

    common.EmptyResp DeleteRequirementTrigger(1: requirement.DeleteRequirementTriggerReq req) (api.post="/api/v1/requirement-triggers/:id/delete")

    // ─── 执行机器（M3-A，spec §5.1/§5A.6）───
    // 管理面仅 admin；心跳面是机器认证通道（Bearer 一次性明文令牌，库内只存 sha256）。
    runner.RunnerList ListRunners() (api.get="/api/v1/runners")

    runner.CreateRunnerResp CreateRunner(1: runner.CreateRunnerReq req) (api.post="/api/v1/runners")

    runner.RunnerView UpdateRunner(1: runner.UpdateRunnerReq req) (api.post="/api/v1/runners/:runner_id/update")

    common.EmptyResp DeleteRunner(1: runner.DeleteRunnerReq req) (api.post="/api/v1/runners/:runner_id/delete")

    runner.RunnerHeartbeatResp RunnerHeartbeat(1: runner.RunnerHeartbeatReq req) (api.post="/api/v1/runner/heartbeat")

    // ─── 沙箱管理（LoopForge「沙箱管理」对齐，spec §5.2/§5A.5）：admin-only ───
    // 配置只读呈现 + 活跃会话清单/销毁/闲置回收 + 一次性会话自检（echo 探针后销毁）。
    sandbox.SandboxStatusView GetSandboxStatus() (api.get="/api/v1/sandbox/status")

    sandbox.SandboxProbeView ProbeSandbox() (api.post="/api/v1/sandbox/probe")

    sandbox.SandboxReapView ReapSandboxSessions() (api.post="/api/v1/sandbox/reap")

    common.EmptyResp DestroySandboxSession(1: sandbox.DestroySandboxSessionReq req) (api.post="/api/v1/sandbox/sessions/destroy")

    // ─── RSI 进化生命周期（M5-C2，spec §7.3）───
    // 治理面 admin-only；推进必填闸见 rsi.thrift 头注（草稿/回放验证/发布哈希/回滚原因）。
    rsi.RSIList ListRSITasks() (api.get="/api/v1/rsi")

    rsi.RSITaskView GetRSITask(1: rsi.GetRSIReq req) (api.get="/api/v1/rsi/:task_id")
    // RSI 状态迁移历史（#8 审计时间线；admin）
    rsi.RSITransitionList ListRSITransitions(1: rsi.ListRSITransitionsReq req) (api.get="/api/v1/rsi/:task_id/transitions")

    rsi.RSITaskView CreateRSITask(1: rsi.CreateRSIReq req) (api.post="/api/v1/rsi")

    rsi.RSITaskView AdvanceRSITask(1: rsi.AdvanceRSIReq req) (api.post="/api/v1/rsi/:task_id/advance")
}
