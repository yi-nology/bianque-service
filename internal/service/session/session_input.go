package session

// session_input.go 多轮输入面：InjectInput（终态续跑/接管/排队三路准入）+ 真队列
// 管理面（P1-1 队列化 / P2-3 管理）。自 session_svc.go 按输入域拆出（2026-10-04
// 收敛轮）——同包零行为变化，三路分支的竞态论证随函数走。

import (
	"context"
	"fmt"
	"strings"

	"github.com/oekit/gormx/tenant"
	ekiterrors "github.com/oekit/pkg/errors"
	"github.com/yi-nology/goagent-kernel/scheduling"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/metrics"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/common"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
	"github.com/oagentkit/textx/textutil"
	"github.com/yi-nology/goagent-kernel/eventbus"
)

// queueAdmission 排队准入裁决（纯函数，批次五百八十五）。
//
// 判定面 = kernel scheduling 的背压裁决：排队面是**单轴**（只有等待队列深度，
// 在途由会话状态本身表达）⇒ MaxInFlight 留 0（不设限）。用 Decision 而不是裸比较，
// 是为了与 spawn 容量闸共用**同一套拒绝原因词表**（queue_full vs in_flight_full）——
// 两值的处置动作不同：前者退避重试有意义，后者要加容量/收敛在途。
func queueAdmission(queued int) scheduling.Decision {
	return scheduling.Policy{MaxQueue: repo.QueueMaxItems}.Decide(queued, 0)
}

// inputAuthor 人类发言人（时间线消息作者 + 会话参与者统计，LoopForge 参与者对齐）：
// 仅登录人类身份落 user_input.payload.author；匿名/机器/空身份不记（来源标记/创建者
// 徽标另有表达，不外发匿名 uuid）。
func inputAuthor(v identity.Viewer) string {
	if v.Anonymous() {
		return ""
	}
	id := strings.TrimSpace(v.Identity)
	if id == "" || model.IsMachineCreator(id) {
		return ""
	}
	return id
}

// inputAuthorOfCreator 创建面作者：handler 传 viewer.Identity 作为 creator；机器/匿名/
// 评测等非人类前缀不记（各通道已有自己的来源徽标）。
func inputAuthorOfCreator(creator string) string {
	c := strings.TrimSpace(creator)
	if c == "" || model.IsMachineCreator(c) || strings.HasPrefix(c, "anon:") || strings.HasPrefix(c, "eval:") {
		return ""
	}
	return c
}

// InjectInput 多轮注入（P1-1 真队列化）：终态会话重置为 created 续跑新一轮；运行中
// （created/waiting_approval）准入 bq_session_input 行排队，本轮成功收尾后由 HandleTask
// 预算闸放行自动续跑下一轮；takeover=true 且 running 时走接管：既有排队结算 taken_over +
// 新接管条目入队 + ErrSteered 协作中止当前轮，收尾回 created 后 dispatcher 立即以本消息
// 开新一轮。degraded=true = 取消句柄未命中（编排恰在收尾/他副本），已自动降级为排队续跑。
// fileIDs 可变参（批次八十三）：准入前完成归属校验与绑定——无论后续落终态续跑/接管/
// 排队哪条路，这批附件都由下一轮 HandleTask 消费注入。
//
// tenant:iso 会话归属隔离在 handler manageGuard（属主或 admin；分享只豁免读）——
// 本函数按 session_id 定点写会话，不按 team_id 过滤读面，故服务层不做归属判定。
func (s *SessionSvc) InjectInput(ctx context.Context, sessionID, text string, takeover bool, v identity.Viewer, fileIDs ...string) (*model.Session, bool, error) {
	ctx = tenant.WithoutScope(ctx) // 团队共享面逃生（见文件头注）
	author := inputAuthor(v)
	if text == "" {
		return nil, false, ekiterrors.New("text 必填")
	}
	if len(text) > MaxInputLen {
		return nil, false, ekiterrors.NewBadRequestError(fmt.Sprintf("text 超长（>%d 字节），请精简后重试", MaxInputLen))
	}
	// 会话附件绑定（批次八十三）：归属/条数/重复引用三道校验在准入前完成，元数据
	// 随本轮 user_input 事件下发（排队注入的芯片也即时可见）。
	var atts []scheduler.InputAttachment
	if len(fileIDs) > 0 {
		if s.atts == nil {
			return nil, false, ekiterrors.NewBadRequestError("附件面未装配")
		}
		rows, err := s.atts.Bind(ctx, fileIDs, sessionID, v.Identity, v.Admin())
		if err != nil {
			return nil, false, err
		}
		atts = toInputAtts(rows)
	}
	// 追问同计一次提问（排队/接管/终态续跑三路都计——配额在准入前结算）。
	if s.quotaGate != nil && v.Role != "" {
		if err := s.quotaGate(v); err != nil {
			return nil, false, err
		}
	}
	// 状态在读写间隙可能被编排收敛（running→succeeded 等），两个状态集合恰补全值域：
	// 一路零行就按新状态重判一次，两轮后仍落空再报冲突（正常调度节奏下不可达）。
	for range 2 {
		sess, err := s.repos().Sessions.Get(ctx, sessionID)
		if err != nil {
			return nil, false, err
		}
		switch {
		case model.IsSessionReopenable(sess.Status):
			// 授权重校验（批次五百二十六，方案 §3.3）：唤醒已结束会话是**授权判定点**，
			// 此前是零重校验点——规则收紧后，昨天接下的活今天照样续跑而系统一无所知。
			// 必须在「结算排队/回写状态/发事件」之前：拒了就不该产生任何副作用。
			if msg, deny := s.recheckMandate(ctx, sess); deny {
				return nil, false, ekiterrors.NewForbiddenError(msg)
			}
			// 终态续跑：直接以新输入开新一轮（遗留排队结算 superseded——文本仍在
			// user_input 事件流，下一轮历史不丢）。
			// title 不动——标题是会话的话题锚点（创建时定死），追问覆盖会把
			// 「检查本机内存」一路漂成「继续」「继续啊」，列表里无法辨认会话。
			// 准入先于状态回写：输入单源后认领条件含 EXISTS admitted，先有工再回
			// created，认领窗口不会领到无工会话。
			// 零行 = 状态在读写间隙被他路收敛（并发注入另一注方已置 created）：
			// 与函数头契约一致 continue 重判，否则消息不进队列永不被消费，
			// 调用方还拿到假成功响应。
			if _, err := s.repos().Inputs.Settle(ctx, sessionID, repo.InputDiscarded, repo.InputReasonSuperseded); err != nil {
				return nil, false, err
			}
			if err := s.repos().Inputs.Admit(ctx, &model.SessionInput{SessionID: sessionID, Content: text, Author: author}); err != nil {
				return nil, false, err
			}
			ok, err := s.repos().Sessions.ReopenTerminal(ctx, sessionID)
			if err != nil {
				return nil, false, err
			}
			if !ok {
				continue
			}
			// 重开成功 ⇒ **新轮开始**：处理上一轮的终报（先折叠进压缩面，再清终报位）
			// ⇒ 读者（控制台 / extapi）看到的是「本轮进行中」，而不是上一轮的结论。
			//
			// ⭐ 实弹形态（2026-10-30，生产环境）：恢复循环写了
			// 「## 会话失败…请重新发起」，而新轮其实正在跑（第 6 步 running）⇒
			// 界面显示「已失败，请重新发起」与真实进展**相反**（用户据此以为要重来）。
			//
			// 落点选在**重开**而不是「引擎认领」：认领会因满载/故障延后 ⇒ 终报位上的
			// 旧结论会多留一会儿；且此处能直接断言落库状态（判据有牙）。
			s.foldAndClearStaleReport(ctx, sess)
			s.sched.PublishUserInput(sessionID, sess.CaseID, text, author, false, false, atts)
			got, err := s.repos().Sessions.Get(ctx, sessionID)
			return got, false, err
		case takeover && sess.Status == model.SessionRunning:
			// 接管（P1-1）：既有排队结算 taken_over + 新条目入队，单事务原子；条件守卫
			// 0 行 = 恰好收敛出 running，重读重判回退排队 → 事件 → ErrSteered 协作中止。
			// CancelCause 未命中不报错——编排收尾的排队检查会自动续跑本消息，体验降级
			// 为「本轮结束后续跑」（degraded 供前端提示）。
			ok, err := s.repos().Inputs.Takeover(ctx, sessionID, text, author)
			if err != nil {
				return nil, false, err
			}
			if !ok {
				continue
			}
			s.sched.PublishUserInput(sessionID, sess.CaseID, text, author, true, true, atts)
			hit := s.sched.CancelCause(sessionID, scheduler.ErrSteered)
			got, err := s.repos().Sessions.Get(ctx, sessionID)
			if err != nil {
				return nil, false, err
			}
			return got, !hit, nil
		default:
			// 排队（P1-1）：准入钳制（条数/总字节）→ 带状态守卫的队列准入（输入单源：
			// 行记账 + 未终态守卫单事务；旧 pending_input 追加载体已退役）。
			if err := s.queueClampCheck(ctx, sessionID, len(text)); err != nil {
				return nil, false, err
			}
			ok, err := s.repos().Inputs.AdmitGuarded(ctx, sessionID, text, author,
				[]string{model.SessionCreated, model.SessionRunning, model.SessionWaitingApproval, model.SessionPaused})
			if err != nil {
				return nil, false, err
			}
			if !ok {
				// 恰好收敛进终态：重读后走终态续跑分支。
				continue
			}
			s.sched.PublishUserInput(sessionID, sess.CaseID, text, author, true, false, atts)
			got, err := s.repos().Sessions.Get(ctx, sessionID)
			return got, false, err
		}
	}
	return nil, false, common.ErrStaleState("会话状态连续变化，请刷新后重试")
}

// foldAndClearStaleReport 上一轮终报的处理：**先折叠进压缩面，再清终报位**。
//
// # 为什么要有这个动作（2026-10-30 实弹，生产环境）
//
// 终态续跑时 `final_report` **不清** ⇒ 新轮在跑期间，读者（控制台 / extapi）
// 读到的是**上一轮**的终报。实弹形态：恢复循环写了「## 会话失败…请重新发起」，
// 而新轮其实正在跑（第 6 步 running、第 1/2 步都 succeeded）⇒
// 界面显示「已失败，请重新发起」与真实进展**相反**——用户据此以为要重来，实际在跑。
//
// # 为什么顺序是「先折叠再清」
//
// 裸清会**丢**上一轮结论：压缩面拿不到它 ⇒ 下一轮 LLM 看不到上一轮诊断 ⇒
// 多轮对话质量退化（上一轮的结论恰恰是「基于这次工作流结论继续追问」的价值所在）。
//
// # 落点为什么在 service 层（而不是引擎认领时）
//
// 认领会因满载/故障延后 ⇒ 旧结论会在终报位上多留一会儿；且此处能**直接断言落库
// 状态**（判据有牙：断言打在真正被读取的量上）。
//
// scheduler 未装配时**什么都不做**（保持原行为，不引入「只清不折叠」的半截状态
// ——那会真丢上一轮结论）。
func (s *SessionSvc) foldAndClearStaleReport(ctx context.Context, sess *model.Session) {
	if sess == nil || strings.TrimSpace(sess.FinalReport) == "" {
		return // 首轮无旧结论：no-op（零写放大）
	}
	if s.sched == nil {
		return // 压缩面不可达：不折叠就不清（半截状态比旧行为更糟）
	}
	s.sched.Compactor().FoldAndClearStaleReport(s.db, sess)
}

// queueClampCheck 排队准入钳制（P1-1）：admitted 条数与累计字节上限，超限 400 带明确
// 原因（对齐 ZCode 队列 input_too_large 语义——「不跑」在准入时就明说，不静默吞）。
func (s *SessionSvc) queueClampCheck(ctx context.Context, sessionID string, incoming int) error {
	rows, err := s.repos().Inputs.ListAdmitted(ctx, sessionID)
	if err != nil {
		return err
	}
	if d := queueAdmission(len(rows)); !d.Admit {
		metrics.ObserveAdmissionRejected("input_queue", string(d.Reason))
		return ekiterrors.NewBadRequestError(fmt.Sprintf("排队已满（≥%d 条），请等待本轮结束后再补充输入", repo.QueueMaxItems))
	}
	total := incoming
	for _, r := range rows {
		total += len(r.Content)
	}
	if total > repo.QueueMaxBytes {
		return ekiterrors.NewBadRequestError(fmt.Sprintf("排队总量超限（>%d 字节），请精简或稍后再试", repo.QueueMaxBytes))
	}
	return nil
}

// ── 队列管理面（P2-3）──

// QueueList 会话排队条目（admitted，准入序）。
func (s *SessionSvc) QueueList(ctx context.Context, sessionID string) ([]model.SessionInput, error) {
	ctx = tenant.WithoutScope(ctx) // 团队共享面逃生（见文件头注）
	if _, err := s.repos().Sessions.Get(ctx, sessionID); err != nil {
		return nil, err
	}
	return s.repos().Inputs.ListAdmitted(ctx, sessionID)
}

// QueueDelete 单条移除：仅 admitted 可移除；移除留痕 queue_removed 事件（前端气泡
// 「已移除」判定与审计依据）。
func (s *SessionSvc) QueueDelete(ctx context.Context, sessionID string, inputID uint64) (bool, error) {
	ctx = tenant.WithoutScope(ctx) // 团队共享面逃生（见文件头注）
	content, ok, err := s.repos().Inputs.Discard(ctx, sessionID, inputID)
	if err != nil || !ok {
		return ok, err
	}
	if sess, serr := s.repos().Sessions.Get(ctx, sessionID); serr == nil {
		s.sched.Publish(sessionID, sess.CaseID, nil, eventbus.EventQueueRemoved, "info",
			map[string]any{"input_id": inputID, "reason": repo.InputReasonUserRemoved,
				"text": textutil.TruncEllipsis(content, 80)})
	}
	return true, nil
}

// QueuePromote 队列条目立即执行（对标 ZCode sendNow）：条目翻转为接管语义（既有排队
// 结算 taken_over + 本条接管入队）+ ErrSteered 协作中止当前轮。会话不在 running 时
// 返回冲突。degraded=true = 取消句柄未命中（编排恰在收尾/他副本），降级排队续跑。
func (s *SessionSvc) QueuePromote(ctx context.Context, sessionID string, inputID uint64) (*model.Session, bool, error) {
	ctx = tenant.WithoutScope(ctx) // 团队共享面逃生（见文件头注）
	content, author, ok, err := s.repos().Inputs.Promote(ctx, sessionID, inputID)
	if err != nil {
		return nil, false, err
	}
	if !ok {
		return nil, false, common.ErrNoPending("条目不可执行（已消费/已移除，或会话不在编排中）")
	}
	got, gerr := s.repos().Sessions.Get(ctx, sessionID)
	if gerr != nil {
		return nil, false, gerr
	}
	// 附件元数据补发（批次八十三）：附件在排队时已绑定，Promote 只发布文本——
	// 待消费行即本批附件，补查元数据供时间线芯片渲染。
	var atts []scheduler.InputAttachment
	if s.atts != nil {
		if rows, qerr := s.atts.UnconsumedRows(ctx, sessionID); qerr == nil {
			atts = toInputAtts(rows)
		}
	}
	s.sched.PublishUserInput(sessionID, got.CaseID, content, author, true, true, atts)
	hit := s.sched.CancelCause(sessionID, scheduler.ErrSteered)
	return got, !hit, nil
}

// QueueEdit 编辑排队条目（对标 LoopForge / ZCode 队列编辑与引导）：仅 admitted 条目可改；
// steer=true 表示「编辑并立即执行」——先落新文本再走 QueuePromote（同一行的接管语义 +
// ErrSteered 协作中止当前轮），语义与前端「引导」一致。返回编辑后的队列快照供前端刷新。
func (s *SessionSvc) QueueEdit(ctx context.Context, sessionID string, inputID uint64, text string, steer bool) ([]model.SessionInput, error) {
	ctx = tenant.WithoutScope(ctx) // 团队共享面逃生（见文件头注）
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, ekiterrors.NewBadRequestError("内容不能为空")
	}
	if len(text) > MaxInputLen {
		return nil, ekiterrors.NewBadRequestError(fmt.Sprintf("text 超长（>%d 字节），请精简后重试", MaxInputLen))
	}
	ok, err := s.repos().Inputs.Update(ctx, sessionID, inputID, text)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, common.ErrNoPending("条目不可编辑（已消费/已移除）")
	}
	if steer {
		if _, _, perr := s.QueuePromote(ctx, sessionID, inputID); perr != nil {
			// 竞态：编辑已落库，但本轮恰在此刻收尾、条目被下一轮消费（auto continue）。
			// QueuePromote 的条件更新命中 0 行 → 409「条目不可执行」；但用户意图
			// （新内容继续跑）已经达成——消费事务在内容更新之后，读到的是新文本。
			// 2026-12-05 UI 实弹：轮末点「保存并引导」弹 409，实际新轮已按新内容启动。
			if ferr := s.steerEditedConsumedOrError(ctx, sessionID, inputID, perr); ferr != nil {
				return nil, ferr
			}
		}
	}
	return s.QueueList(ctx, sessionID)
}

// steerEditedConsumedOrError 引导路径的竞态裁决：内容已更新但 Promote 失败时，
// 条目若已不在排队（被下一轮消费）⇒ 引导目的已达成（nil）；仍在排队 ⇒ 原错误
// 上抛（真冲突：会话不在编排中/条目不可执行）。读失败按原错误处理（不静默吞）。
func (s *SessionSvc) steerEditedConsumedOrError(ctx context.Context, sessionID string, inputID uint64, perr error) error {
	rows, err := s.repos().Inputs.ListAdmitted(ctx, sessionID)
	if err != nil {
		return perr
	}
	for _, r := range rows {
		if r.ID == inputID {
			return perr
		}
	}
	return nil
}
