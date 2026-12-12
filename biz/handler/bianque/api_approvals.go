package bianque

import (
	"context"
	"strings"

	"github.com/cloudwego/hertz/pkg/protocol/consts"

	approval "git.enjoye.top/enjoydream/bianque/biz/model/approval"
	"github.com/cloudwego/hertz/pkg/app"
	"github.com/oekit/gormx/tenant"
	mw "github.com/oekit/middleware"
	ekiterrors "github.com/oekit/pkg/errors"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/errcode"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service"
)

// approvals 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type approvalsHandlers struct{}

func (approvalsHandlers) GetApproval(ctx context.Context, c *app.RequestContext) {
	var req approval.GetApprovalReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	a, err := deps.Approvals.Get(ctx, req.ApprovalID)
	teamRead := false // ask_user 团队代答救援是否接管（见下方救援读）
	if err != nil && repo.IsNotFound(err) {
		// ask_user 团队代答救援读（共驾一期 2026-12-12）：提问卡 creator=会话属主
		//（引擎自提），同队成员在自己桶里读不到——「单存在 + ask_user +
		// CanDrive(会话)」三条件齐时 WithoutScope 续行（授权依据=会话驾驶权，
		// 与委派救援同款逃生纪律）；否则按原 404 口径（不泄露存在性，批735 零变）。
		if a2, gerr := deps.Approvals.Get(tenant.WithoutScope(ctx), req.ApprovalID); gerr == nil &&
			a2.RequestType == model.RequestTypeAskUser {
			if ok, derr := deps.Sessions.CanDrive(tenant.WithoutScope(ctx), a2.SessionID, viewerOf(c)); derr == nil && ok {
				a, err, teamRead = a2, nil, true
				ctx = tenant.WithoutScope(ctx) // 后续 DelegatedTo 投影查询同口径
			}
		}
	}
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	// 权限面（2026-09-29）：审批单详情仅提审人与 admin 可见。鉴权关闭形态（匿名）不收紧，
	// 存量调用方（e2e/IM 回链）无身份，收紧即全灭；鉴权开启下匿名在 authz 层已被拒。
	// 分享读者走只读豁免（批次一百七十六修正一百六十误伤）：仅钉住会话的审批单可读
	// （分享页时间线渲染审批卡必需），跨会话审批单保持封锁；decide 面无此豁免。
	viewer := viewerOf(c)
	switch {
	case shareApprovalReadAllowed(viewer, a.SessionID):
		// 分享读者只读豁免：钉住会话的审批单放行（只读展示面）。
	case teamRead:
		// ask_user 团队代答读（共驾一期）：救援已验 CanDrive——提问卡回答者是会话对象。
	case blockedShareReader(ctx, c):
		return
	case viewer.LoggedIn() && !viewer.Admin() && a.CreatedBy != viewer.Identity:
		failCoded(ctx, c, ekiterrors.NewForbiddenError("无权访问该审批单"))
		return
	}
	// 不回显 decide_token_hash（安全）。session_id 供 IM 卡片决策回链定位会话。
	// 批C3：pending 单透出当前被委派人（bq_event approval_delegated 帧投影）——
	// 详情卡据此渲染「已委派给 X」；列表面不填（逐行投影是 N 次事件查询，列表无此消费）。
	view := toApprovalView(a)
	if a.Status == model.ApprovalPending {
		view.DelegatedTo = optStr(deps.Approvals.DelegatedTo(ctx, a.ApprovalID))
	}
	mw.SuccessResp(c, view)
}

func (approvalsHandlers) Decide(ctx context.Context, c *app.RequestContext) {
	var req approval.DecideReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	// 分享 token 不配决策审批（批次一百六十）：否则持任一分享链接可以 share-reader
	// 身份批准/拒绝任意审批单（含 L4 高危）。
	if blockedShareReader(ctx, c) {
		return
	}
	operator := operatorOf(c)
	// 权限面（2026-09-29）：已登录非 admin 仅可决策本人提审的审批单（预检属主，命中即拒）；
	// 鉴权关闭形态（匿名）不收紧——存量 e2e/自动化的 decide 无身份，收紧即全灭。
	viewer := viewerOf(c)
	if viewer.LoggedIn() && !viewer.Admin() {
		// 批次四百三十八：决策权接能力矩阵（PermApprovalDecide = admin|user）。
		// ⚠️ **不能改成硬 requirePerm**：鉴权关闭形态下匿名决策是既有产品语义
		// （自动化/e2e 的 decide 无身份，收紧即全灭）⇒ 匿名档不在本闸内。
		// 这里是**档位内的纵深**：登录态但不具备决策能力的档位（viewer）直接拒，
		// 早于属主预检（原本只靠全局只读写闸兜住——端点级自持更稳）。
		if !bianqueauth.Can(viewer.Role, bianqueauth.PermApprovalDecide) {
			failCoded(ctx, c, errcode.New(errcode.ApprovalForbidden, consts.StatusForbidden, "无权决策审批单"))
			return
		}
		a, err := deps.Approvals.Get(ctx, req.ApprovalID)
		if err != nil {
			// 委派救援读（批C3 现场调整）：isolation 开启时 bq_approval 的 creator 谓词把
			// 被委派人锁在自己的桶里——提审人的单对被委派人是 404（属主闸与委派放行闸
			// 都到不了，委派决策链断裂）。仅当「单真实存在 + 委派投影命中本人 + 被委派人
			// ≠提审人」三条件齐时才以 WithoutScope 续行（与分享主体同一逃生门纪律，
			// 授权依据=委派投影本身）；否则按原 404 口径放行（不泄露存在性，批735 口径零变）。
			if !repo.IsNotFound(err) {
				failCoded(ctx, c, err)
				return
			}
			a2, gerr := deps.Approvals.Get(tenant.WithoutScope(ctx), req.ApprovalID)
			delegated := deps.Approvals.DelegatedTo(tenant.WithoutScope(ctx), req.ApprovalID)
			// ask_user 团队代答救援读（共驾一期 2026-12-12）：提问卡 creator=会话属主
			//（引擎自提），同队成员在自己桶里读不到——「单存在 + ask_user +
			// CanDrive(会话)」三条件齐时 WithoutScope 续行（授权依据=会话驾驶权，
			// 与委派救援同款逃生纪律）；否则维持委派判据与原 404 口径（批735 零变）。
			teamAnswer := false
			if gerr == nil && a2.RequestType == model.RequestTypeAskUser {
				if ok, derr := deps.Sessions.CanDrive(tenant.WithoutScope(ctx), a2.SessionID, viewer); derr == nil && ok {
					teamAnswer = true
				}
			}
			if !teamAnswer && (gerr != nil || delegated != viewer.Identity || a2.CreatedBy == viewer.Identity) {
				failCoded(ctx, c, err)
				return
			}
			a = a2
			ctx = tenant.WithoutScope(ctx) // 后续 svc.Decide 的条件更新同样受 creator 谓词罩，必须同口径逃生
		}
		// ask_user 提问卡（批次二百五十一）：提审人恒空（引擎自提，无「本人提审」面），
		// 回答者是会话对象而非提审方——决策权=会话属主、同队成员或 admin（driveGuard
		// 同口径，团队共驾一期：队友可代答本会话提问）。
		if a.RequestType == model.RequestTypeAskUser {
			ok, gerr := deps.Sessions.CanDrive(ctx, a.SessionID, viewer)
			if gerr != nil {
				failCoded(ctx, c, gerr)
				return
			}
			if !ok {
				failCoded(ctx, c, errcode.New(errcode.ApprovalForbidden, consts.StatusForbidden, "仅会话属主、团队成员或管理员可回答本会话提问"))
				return
			}
		} else if a.CreatedBy != viewer.Identity {
			// 委派放行（批C3）：单据已被委派给当前登录者且被委派人≠提审人 ⇒ 决策权
			// 已合法转移，属主闸放行。校验链在 svc.Delegate 单源——被委派人必持
			// PermApprovalDecide，故本分支不会为无决策档位打开；delegatedTo==提审人
			// 的帧（如 admin 把单委派回提审人）不放行，审批分离语义不被委派绕开。
			if d := deps.Approvals.DelegatedTo(ctx, req.ApprovalID); d == viewer.Identity && d != a.CreatedBy {
				// fallthrough：被委派人放行
			} else {
				failCoded(ctx, c, errcode.New(errcode.ApprovalForbidden, consts.StatusForbidden, "仅可决策本人提审的审批单"))
				return
			}
		} else if deps.Approvals.RequireSeparateApprover() {
			// 审批分离已开启 + 提审人本人：决策面会拒（提审人不得自批），而普通操作者
			// 又无权直接决策他人提审的审批单 ⇒ 本人档位下**无权限决策**。批C4：文案由
			// 「无人可批」死锁改为「无权限决策，可转交」语义，403 data 附 can_delegate +
			// 候选审批人名单（DelegateCandidates），前端据此出「转交给 X」动作。委派不是
			// 决策（单据保持 pending、不签执行 token），decision=delegate 放行到下方委派
			// 分支——否则 can_delegate:true 成空头支票：用户按名单转交仍被本闸拦死。
			if req.Decision != "delegate" {
				// can_delegate 判据 = 非 L4 且候选非空。L4 禁委派（svc.Delegate 同一
				// 红线，常量经 service 门面同源转发）：名单不查询不透出——高危单不给
				// 「可转交」误导信号。候选名单是信息暴露面：只回给已认证且确实撞 403
				// 的请求方（本分支=提审人本人，属主行读已过），不进任何 GET 面。
				canDelegate, cands := false, []string{}
				if a.RiskLevel < service.ApprovalL4RiskLevel {
					var derr error
					if cands, derr = deps.Approvals.DelegateCandidates(ctx, viewer.Identity, a.CreatedBy); derr != nil {
						// 候选枚举失败不掩盖 403 主语义：降级空名单，留日志可观测。
						deps.warnf("委派候选名单查询失败（降级为空名单）: approval=%s err=%v", req.ApprovalID, derr)
						cands = []string{}
					}
					canDelegate = len(cands) > 0
				}
				msg := "审批分离已开启：无权限决策本人提审的审批单，可将审批权转交给候选审批人后由其代批"
				switch {
				case a.RiskLevel >= service.ApprovalL4RiskLevel:
					msg = "审批分离已开启：无权限决策本人提审的审批单；L4 高危单禁止委派，须由管理员双确认"
				case !canDelegate:
					msg = "审批分离已开启：无权限决策本人提审的审批单，且当前无可用候选审批人，请联系管理员"
				}
				codedErrorResp(c, consts.StatusForbidden, errcode.ApprovalForbidden, msg, map[string]any{"can_delegate": canDelegate, "candidates": cands})
				return
			}
		}
	}
	// 批C3 委派分支：decision=delegate 走 Delegate（校验链在 svc 层单源）。委派不是
	// 决策——单据保持 pending，confirm_phrase/approved_steps/scope 均不适用（红线：
	// 不触 approved/rejected 的决策内核，不签执行 token）。
	if req.Decision == "rework" {
		// #26 退回重跑：权限面与 reject 完全同链（上面的大段预检已跑完），这里只做
		// 参数校验与编排委托——驳回当前闸门 + 以 target_node 为起点续跑。
		target := strings.TrimSpace(req.GetTargetNode())
		if target == "" {
			codedErrorResp(c, consts.StatusBadRequest, errcode.ReqInvalid,
				"decision=rework 需 target_node（退回重跑的起点节点）", nil)
			return
		}
		ok, rerr := deps.Approvals.Rework(ctx, req.ApprovalID, target, req.Note, operator)
		if rerr != nil {
			failCoded(ctx, c, rerr)
			return
		}
		if !ok {
			codedErrorResp(c, 409, errcode.ApprovalAlreadyDecided, "审批单已被决策或已过期（条件更新零行）", nil)
			return
		}
		a, gerr := deps.Approvals.Get(ctx, req.ApprovalID)
		if gerr != nil {
			failCoded(ctx, c, gerr)
			return
		}
		mw.SuccessResp(c, &approval.DecideView{Status: a.Status})
		return
	}
	if req.Decision == "delegate" {
		// 批F1 fix I-1：delegate 与 execute 互斥——委派不触决策内核，execute 意图没有
		// 承载点，静默丢弃=参数被忽略的哑错误；显式 400 与「非 plan 单 execute=true」
		// 同一互斥拒绝口径（互斥参数一律显式拒，不做静默降级）。
		if req.GetExecute() {
			codedErrorResp(c, consts.StatusBadRequest, errcode.ReqInvalid,
				"decision=delegate 不受理 execute（委派不是决策，无执行意图承载点）", nil)
			return
		}
		delegateTo := strings.TrimSpace(req.GetDelegateTo()) // M-1：回显与校验同用归一值（svc 层再 Trim 一次是幂等防御）
		a, derr := deps.Approvals.Delegate(ctx, req.ApprovalID, operator, delegateTo, req.Note)
		if derr != nil {
			failCoded(ctx, c, derr)
			return
		}
		mw.SuccessResp(c, &approval.DecideView{Status: a.Status, DelegatedTo: optStr(delegateTo)})
		return
	}
	// IDL 生成 []int64（thrift i64），svc 层收 []int（JSON 落库对齐）——薄转换在此。
	steps := make([]int, 0, len(req.ApprovedSteps))
	for _, n := range req.ApprovedSteps {
		steps = append(steps, int(n))
	}
	// 批F1：execute 意图透传（GetExecute nil 安全缺省 false=仅认可方案）。校验链在
	// svc.Decide 单源：非 plan 单传 true → 400 + REQ_INVALID；plan 单受理后落
	// approval_execute_requested 意图帧，引擎 plan.go 获批分支据此决定执行或收尾。
	okDecided, err := deps.Approvals.Decide(ctx, req.ApprovalID, req.Decision, operator, req.Note, req.ConfirmPhrase, steps, req.GetExecute())
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	if !okDecided {
		codedErrorResp(c, 409, errcode.ApprovalAlreadyDecided, "审批单已被决策或已过期（条件更新零行）", nil)
		return
	}
	// 回真实状态而非回显请求参数：L4 首次批准受理成功但单据仍 pending——回显
	// req.Decision 会让调用方误以为已 approved，不再发起二次确认，高危单据僵到超时。
	a, err := deps.Approvals.Get(ctx, req.ApprovalID)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	// 会话同类授权（批次五十一，对标 ZCode sessionRuleset 的 PG 形态）：批准时可授
	// 「本会话同类不再确认」。L4（delete 级）永不授予——alwaysAsk 语义，高危操作
	// 任何宽松授予都不豁免。落 PG：多副本下轮次跨副本漂移，进程内授权会失效。
	if okDecided && req.Decision == model.ApprovalApproved && req.Scope == "session_same" {
		if err := deps.Approvals.GrantSessionSame(ctx, a.SessionID, a.RequestType, operator, int(a.RiskLevel)); err != nil {
			failCoded(ctx, c, err)
			return
		}
	}

	// 会话全放行（批次八十一）：通配授权，L4 由服务层拒写（与同类授权同红线）。
	if okDecided && req.Decision == model.ApprovalApproved && req.Scope == "session_all" {
		if err := deps.Approvals.GrantSessionAll(ctx, a.SessionID, operator, int(a.RiskLevel)); err != nil {
			failCoded(ctx, c, err)
			return
		}
	}
	mw.SuccessResp(c, &approval.DecideView{Status: a.Status})
}

func (approvalsHandlers) ListApprovals(ctx context.Context, c *app.RequestContext) {
	var req approval.ListApprovalsReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	// 分享 token 不配触碰审批面（批次一百六十）：creator 留空分支=全量审批单。
	if blockedShareReader(ctx, c) {
		return
	}
	limit := repo.ClampLimitCap(int(req.Limit))
	offset := repo.ClampOffset(int(req.Offset))
	// 权限面（2026-09-29）：已登录非 admin 仅见自己提审的审批单；admin 空 creator 看全量。
	// 鉴权关闭形态（e2e/旧内网部署，匿名无身份）不收紧——creator 恒空保持旧行为。
	viewer := viewerOf(c)
	creator := ""
	if viewer.LoggedIn() && !viewer.Admin() {
		creator = viewer.Identity
	}
	rows, total, err := deps.Approvals.List(ctx, req.Status, creator, limit, offset)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &approval.ApprovalListView{Items: toApprovalViews(rows), Total: total})
}
