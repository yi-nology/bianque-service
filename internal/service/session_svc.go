package service

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	ekiterrors "git.enjoye.top/enjoydream/ekit/pkg/errors"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/agentkit/textutil"
	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/policy"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// SessionSvc 会话管理：创建（dispatcher 认领拉起编排）、查询、取消、注入输入（多轮续跑）。
type SessionSvc struct {
	db        *gorm.DB
	sched     *scheduler.Scheduler
	approvals *ApprovalSvc // 取消待批审批单用
	// defaultMode 请求未带 policy_mode 时的缺省执行策略模式（conf approval.default_mode；空=confirm）
	defaultMode string
	// enforceHumanConfirm 审批分离钳制：人为创建的会话强制 confirm（approval.require_
	// separate_approver 开启时由 main 注入；机器身份会话不受钳制）。
	enforceHumanConfirm bool
	// credAudit 凭证 per-use 归因回调（凭证平面 P2；SetCredentialAudit 注入，可 nil）
	credAudit func(sessionID, caseID, host string)
}

// WithDefaultMode 注入缺省执行策略模式（conf approval.default_mode；链式）。
func (s *SessionSvc) WithDefaultMode(m string) *SessionSvc { s.defaultMode = m; return s }

// SetEnforceHumanConfirm 注入审批分离的 policy_mode 钳制开关。
func (s *SessionSvc) SetEnforceHumanConfirm(v bool) { s.enforceHumanConfirm = v }

// isMachineCreator 机器身份会话（alerts:webhook / automation:<id>）。
func isMachineCreator(creator string) bool {
	return strings.HasPrefix(creator, "alerts:") || strings.HasPrefix(creator, "automation:")
}

// NewSessionSvc 构造。
func NewSessionSvc(db *gorm.DB, sched *scheduler.Scheduler, approvals *ApprovalSvc) *SessionSvc {
	return &SessionSvc{db: db, sched: sched, approvals: approvals}
}

// SetCredentialAudit 注入凭证使用归因回调：会话创建后按 host 命中凭证实例时留痕（可 nil）。
func (s *SessionSvc) SetCredentialAudit(fn func(sessionID, caseID, host string)) { s.credAudit = fn }

func randChars(n int) string {
	const alphabet = "abcdefghjkmnpqrstuvwxyz23456789" // 31 字符（非 2 的幂）：拒绝采样消模偏差
	b := make([]byte, 0, n+8)
	buf := make([]byte, n+8)
	for len(b) < n {
		if _, err := rand.Read(buf); err != nil {
			continue // crypto/rand 读取失败极罕见；重试
		}
		for _, c := range buf {
			if int(c) < 248 { // 248 = 8*31：丢弃会造成偏差的高位取值
				b = append(b, alphabet[int(c)%31])
				if len(b) == n {
					break
				}
			}
		}
	}
	return string(b)
}

// maxInputLen 会话输入上限（进 PendingInput 文本列并作为 LLM prompt 前缀——不设防会被
// 超大请求体打爆存储与 token 成本）。
const maxInputLen = 8000

// validEntry 入口白名单（IDL 契约：报障/巡检/查询/健康检查/诊断链）。
var validEntry = map[string]bool{"incident": true, "patrol": true, "query": true, "healthcheck": true, "chain": true}

// hostRe 主机名/IP 白名单：host 会作为 MCP 工具的目标参数下发，拒绝空白符/shell 元字符。
var hostRe = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9._-]{0,251}[A-Za-z0-9])?$`)

// validateSessionInput 创建/注入共用的入参校验。
func validateSessionInput(entry, input, host string) error {
	if input == "" {
		return ekiterrors.NewBadRequestError("input 必填")
	}
	if len(input) > maxInputLen {
		return ekiterrors.NewBadRequestError(fmt.Sprintf("input 超长（>%d 字节），请精简后重试", maxInputLen))
	}
	if entry != "" && !validEntry[entry] {
		return ekiterrors.NewBadRequestError(fmt.Sprintf("entry 非法: %q（incident|patrol|query|healthcheck|chain）", entry))
	}
	if host != "" && !hostRe.MatchString(host) {
		return ekiterrors.NewBadRequestError(fmt.Sprintf("host 含非法字符（仅允许主机名/IP 字符集）: %q", textutil.TruncEllipsis(host, 40)))
	}
	return nil
}

// ValidateExpertSlug 显式绑定校验：slug 须在名册（registry 已注册）且未被四闸门停用；
// stub 不可绑定（与路由表「不路由 stub」同款红线——stub 无真实现，绑定即产出失败会话）。
// 装配不完整（sched 未注入/名册未加载）一律拒绝，宁错杀不绕过。
// 例外：自定义诊断链 slug（spec 2026-09-18-chain-v2-workflow §8）——可派发不可路由，
// 不在 Reg 名册；校验对象=引擎视图 Chains（启用即在视图，停用即摘除）。
func (s *SessionSvc) ValidateExpertSlug(slug string) error {
	if slug == "" {
		return nil
	}
	if s.sched == nil {
		return ekiterrors.NewBadRequestError("调度器未装配，不可绑定专家")
	}
	dp := s.sched.Deps()
	if agents.ValidCustomChainSlug(slug) {
		if dp.Chains == nil || dp.Chains[slug] == nil {
			return ekiterrors.NewBadRequestError(fmt.Sprintf("chain slug %q 不存在或已停用", slug))
		}
		return nil
	}
	if dp.Reg == nil {
		return ekiterrors.NewBadRequestError("专家名册未装配，不可绑定专家")
	}
	def, ok := dp.Reg.Get(slug)
	if !ok {
		return ekiterrors.NewBadRequestError(fmt.Sprintf("expert_slug 未知: %q（未注册专家）", slug))
	}
	if def.Kind == agents.KindStub {
		return ekiterrors.NewBadRequestError(fmt.Sprintf("expert_slug %q 是 stub 占位，不可绑定", slug))
	}
	if !dp.Plug.Enabled(slug) {
		return ekiterrors.NewBadRequestError(fmt.Sprintf("expert_slug %q 已停用，请启用后再绑定", slug))
	}
	return nil
}

// Create 创建会话（HTTP 立即返回，进度走 SSE/轮询）。编排由 dispatcher 周期认领拉起——
// 不在此处直起 goroutine：那会与 dispatcher 的 created 认领构成双跑竞态（同一会话
// 并发产出两套环节/审批单）。expertSlug 非空=显式绑定执行专家（专家粘性会话，
// 首轮跳过选路直派；校验失败 400）。policyMode 执行策略模式（spec 2026-09-14）：
// confirm|auto|plan|full，空=conf 缺省档；创建后不可变更（一期不做运行中切换）。
func (s *SessionSvc) Create(ctx context.Context, entry, input, host, expertSlug, policyMode, creator string) (*model.Session, error) {
	if err := validateSessionInput(entry, input, host); err != nil {
		return nil, err
	}
	expertSlug = strings.TrimSpace(expertSlug)
	if err := s.ValidateExpertSlug(expertSlug); err != nil {
		return nil, err
	}
	policyMode = strings.TrimSpace(policyMode)
	if policyMode == "" {
		policyMode = s.defaultMode // conf approval.default_mode（直构服务未注入时仍空，下行归一 confirm）
	}
	// 审批分离钳制（实弹审计 Critical）：require_separate_approver 开启时，**人为创建**
	// 的会话一律收敛 confirm——否则提审人自选 auto/full，L≤3 的方案由 system_policy 代批
	// 直接执行，「自提自批」从决策面绕到策略面，分离开关形同虚设。机器身份
	//（automation:/alerts:）不受钳制：其代批语义由 DecideSystem 设计承担。
	if s.enforceHumanConfirm && !isMachineCreator(creator) {
		policyMode = string(policy.ModeConfirm)
	}
	if policyMode == "" {
		policyMode = string(policy.ModeConfirm)
	}
	if !policy.ValidMode(policyMode) {
		return nil, ekiterrors.NewBadRequestError(fmt.Sprintf("policy_mode 非法: %q（confirm|auto|plan|full）", policyMode))
	}
	if host == "" {
		host = "localhost" // 目标机规则：未指定默认本机（§5.4）
	}
	if entry == "" {
		entry = "incident"
	}
	now := time.Now()
	sess := &model.Session{
		SessionID: fmt.Sprintf("sess-%s-%s", now.Format("0102"), randChars(6)),
		// 8 字符随机段（31^8≈2.8e12）：CaseID 是报告查询/防重提判据/知识飞轮文件名的
		// 关联键且无唯一索引，4 字符段（92 万/日）在常年运行下碰撞即跨会话串案。
		CaseID:       fmt.Sprintf("%s-%s", now.Format("0102"), randChars(8)),
		Entry:        entry,
		Host:         host,
		Status:       "created",
		Title:        textutil.TruncEllipsis(input, 80),
		PendingInput: input, // worker 拉起语义：输入落库，dispatcher 认领后消费（Create 不再直起编排）
		PinnedExpert: expertSlug,
		PolicyMode:   policyMode,
		Creator:      creator, // 提审分离链路起点（空=鉴权关闭期无身份，分离不生效）
	}
	if err := repo.CreateSession(ctx, s.db, sess); err != nil {
		return nil, err
	}
	s.sched.PublishUserInput(sess.SessionID, sess.CaseID, input, false, false) // 用户侧留痕（时间线 + 下一轮历史）
	if s.credAudit != nil {
		s.credAudit(sess.SessionID, sess.CaseID, host) // 凭证 per-use 归因（凭证平面 P2）
	}
	return sess, nil
}

// Cancel 取消会话：created/waiting_approval 直接落 cancelled 终态；running/waiting_approval
// 同时向本副本编排协程发协作信号（编排 ctx 以 ErrUserCancelled 原因中止，进行中的
// LLM/MCP 调用随即收敛）。信号先于落库：先改库再信号会留下"状态已 cancelled 但流程
// 仍在执行"的窗口（ waiting_approval 恰逢审批刚被批准时尤其危险——执行段会照常跑完）。
func (s *SessionSvc) Cancel(ctx context.Context, sessionID, operator string) (*model.Session, error) {
	sess, err := repo.GetSession(ctx, s.db, sessionID)
	if err != nil {
		return nil, err
	}
	// 协作信号先行（非运行态时 Cancel 返回 false，无副作用）。
	signalled := s.sched.Cancel(sessionID)
	switch sess.Status {
	case "created":
		ok, err := repo.UpdateSessionStatus(ctx, s.db, sessionID, "created", "cancelled")
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, ekiterrors.NewConflictError("会话状态已变化，请刷新后重试")
		}
		// 排队输入随取消作废（文本仍在 user_input 事件流，下一轮历史上下文不丢）；
		// 不清会让前端气泡永远卡「排队中」，且下次注入被静默覆写。
		_ = repo.ClearSessionPendingInput(ctx, s.db, sessionID)
		// 补发取消终局：created 态无编排协程，HandleTask 尾段不会发终态事件——
		// 不补则时间线对取消无痕，排队气泡的 dropped 判定永不成立。
		s.sched.PublishSessionCancelled(sessionID, sess.CaseID, "用户取消会话（尚未开始编排）")
	case "waiting_approval":
		// 审批单置 cancelled（pending→cancelled 条件更新，超时/决策竞态安全；单已被批准
		// 时 CancelPending 零行，走下方会话条件迁移的冲突路径）。
		a, aerr := repo.LatestApprovalForSession(ctx, s.db, sessionID)
		if aerr != nil {
			return nil, aerr
		}
		if a.Status == "pending" {
			if _, err := s.approvals.CancelPending(ctx, a.ApprovalID, operator, "用户取消会话"); err != nil {
				return nil, err
			}
		} else if !signalled {
			// 审批已非 pending 且本副本无编排信号：恰逢「已批准、编排尚未迁移 running」
			// 窗口（cluster 下信号未命中）或编排进程已死。此时照样迁移 cancelled 会让
			// 已批准的方案（可能含高危变更）在被「取消」的会话里照常执行完——拒绝，
			// 存活副本路径按 running 语义重试，死编排路径由恢复循环收敛。
			return nil, ekiterrors.NewConflictError("审批已决策且会话不在本副本编排，无法取消；请刷新后重试")
		}
		if ok, err := repo.UpdateSessionStatus(ctx, s.db, sessionID, "waiting_approval", "cancelled"); err != nil {
			return nil, err
		} else if !ok {
			// 恰逢批准：流程已转 running——信号已发，调用方按 running 语义重试即可。
			return nil, ekiterrors.NewConflictError("会话状态已变化（审批刚被决策），请重试取消")
		}
		_ = repo.ClearSessionPendingInput(ctx, s.db, sessionID)
	case "running":
		if !signalled {
			return nil, ekiterrors.NewConflictError("会话不在本副本执行（cluster 他副本编排中）或编排已结束，无法协作取消；中断会话将由恢复循环回收")
		}
		ok, err := repo.UpdateSessionStatus(ctx, s.db, sessionID, "running", "cancelled")
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, ekiterrors.NewConflictError("会话状态已变化，请刷新后重试")
		}
		_ = repo.ClearSessionPendingInput(ctx, s.db, sessionID)
	default:
		return nil, ekiterrors.NewConflictError(fmt.Sprintf("会话已终态（status=%s），无可取消对象", sess.Status))
	}
	return repo.GetSession(ctx, s.db, sessionID)
}

// ListSummaries 会话列表摘要（API 列表页；此前 handler 直连 repo）。
func (s *SessionSvc) ListSummaries(ctx context.Context, limit int) ([]repo.SessionSummary, error) {
	return repo.ListSessionSummaries(ctx, s.db, limit)
}

// Get 会话详情 + 环节列表。
func (s *SessionSvc) Get(ctx context.Context, sessionID string) (*model.Session, []model.CaseStep, error) {
	sess, err := repo.GetSession(ctx, s.db, sessionID)
	if err != nil {
		return nil, nil, err
	}
	steps, err := repo.ListStepsBySession(ctx, s.db, sessionID)
	if err != nil {
		return nil, nil, err
	}
	return sess, steps, nil
}

// InjectInput 多轮注入：终态会话重置为 created 续跑新一轮；运行中（created/waiting_approval）
// 排队挂到 pending_input，本轮成功收尾后由 HandleTask 自动续跑下一轮；takeover=true 且
// running 时走接管（spec 2026-09-13-interrupt-insert §4）：覆写排队列 + ErrSteered 协作
// 中止当前轮，收尾回 created 后 dispatcher 立即以本消息开新一轮。
// degraded=true = 取消句柄未命中（编排恰在收尾/他副本），已自动降级为排队续跑。
func (s *SessionSvc) InjectInput(ctx context.Context, sessionID, text string, takeover bool) (*model.Session, bool, error) {
	if text == "" {
		return nil, false, fmt.Errorf("text 必填")
	}
	if len(text) > maxInputLen {
		return nil, false, ekiterrors.NewBadRequestError(fmt.Sprintf("text 超长（>%d 字节），请精简后重试", maxInputLen))
	}
	// 状态在读写间隙可能被编排收敛（running→succeeded 等），两个状态集合恰补全值域：
	// 一路零行就按新状态重判一次，两轮后仍落空再报冲突（正常调度节奏下不可达）。
	for i := 0; i < 2; i++ {
		sess, err := repo.GetSession(ctx, s.db, sessionID)
		if err != nil {
			return nil, false, err
		}
		switch {
		case sess.Status == "succeeded" || sess.Status == "failed" || sess.Status == "cancelled":
			// 终态续跑：直接以新输入开新一轮（pending_input 覆写，遗留排队作废）。
			// title 不动——标题是会话的话题锚点（创建时定死），追问覆盖会把
			// 「检查本机内存」一路漂成「继续」「继续啊」，列表里无法辨认会话。
			// 零行 = 状态在读写间隙被他路收敛（并发注入另一注方已置 created）：
			// 与函数头契约一致 continue 重判，否则消息不进 pending_input 永不被消费，
			// 调用方还拿到假成功响应。
			res := s.db.WithContext(ctx).Model(&model.Session{}).
				Where("session_id = ? AND status IN ?", sessionID, []string{"succeeded", "failed", "cancelled"}).
				Updates(map[string]any{"status": "created", "pending_input": text, "owner": ""})
			if res.Error != nil {
				return nil, false, res.Error
			}
			if res.RowsAffected == 0 {
				continue
			}
			s.sched.PublishUserInput(sessionID, sess.CaseID, text, false, false)
			got, err := repo.GetSession(ctx, s.db, sessionID)
			return got, false, err
		case takeover && sess.Status == "running":
			// 接管：条件覆写（0 行 = 恰好收敛出 running，重读重判回退排队）→ 事件 →
			// ErrSteered 协作中止。CancelCause 未命中不报错——编排收尾的 queuedInput
			// 检查会自动续跑本消息，体验降级为「本轮结束后续跑」（degraded 供前端提示）。
			ok, err := repo.SetSessionPendingInput(ctx, s.db, sessionID, text)
			if err != nil {
				return nil, false, err
			}
			if !ok {
				continue
			}
			s.sched.PublishUserInput(sessionID, sess.CaseID, text, true, true)
			hit := s.sched.CancelCause(sessionID, scheduler.ErrSteered)
			got, err := repo.GetSession(ctx, s.db, sessionID)
			if err != nil {
				return nil, false, err
			}
			return got, !hit, nil
		default:
			ok, err := repo.QueueSessionInput(ctx, s.db, sessionID, text,
				[]string{"created", "running", "waiting_approval"})
			if err != nil {
				return nil, false, err
			}
			if ok {
				s.sched.PublishUserInput(sessionID, sess.CaseID, text, true, false)
				got, err := repo.GetSession(ctx, s.db, sessionID)
				return got, false, err
			}
			// 恰好收敛进终态：重读后走终态续跑分支。
		}
	}
	return nil, false, ekiterrors.NewConflictError("会话状态连续变化，请刷新后重试")
}

// ReportByCase 案例最终报告（Markdown）。
func (s *SessionSvc) ReportByCase(ctx context.Context, caseID string) (string, error) {
	var sess model.Session
	err := s.db.WithContext(ctx).Where("case_id = ?", caseID).First(&sess).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", ekiterrors.NewNotFoundError(fmt.Sprintf("案例 %s 不存在", caseID))
	}
	if err != nil {
		return "", err
	}
	if sess.FinalReport == "" {
		return "", ekiterrors.NewConflictError(fmt.Sprintf("报告尚未生成（status=%s）", sess.Status))
	}
	return sess.FinalReport, nil
}
