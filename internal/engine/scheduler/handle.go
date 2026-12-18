package scheduler

import (
	"context"
	"strings"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/flow"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/intent"
	"git.enjoye.top/enjoydream/bianque/internal/llm"
	"git.enjoye.top/enjoydream/bianque/internal/metrics"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	kdeadline "github.com/yi-nology/goagent-kernel/deadline"
	"github.com/yi-nology/goagent-kernel/eventbus"
	"github.com/yi-nology/goagent-kernel/protocol"
)

func (s *Scheduler) HandleTask(ctx context.Context, sess *model.Session) (finalStatus string, err error) {
	defer s.recovery().RecoverPanic(ctx, sess)

	// 协作式取消：注册句柄（带取消原因）。用户取消与进程停机都表现为 ctx 中止，
	// 靠 Cause 区分收敛语义（见错误尾段）。基座先做轮次排水脱钩（批次二百九十四）：
	// 根 ctx 取消（SIGTERM→bootstrap 关停）不再即时杀轮，由 DrainTurns closer 统一
	// 等待/收刀——计划内重启零孤儿零体验损失；conf 负值=存量语义（脱钩旁路）。
	ctx, cancel := context.WithCancelCause(s.detachTurnCtx(ctx))
	defer cancel(nil)

	// 会话级墙钟上限（0=关闭）：WithTimeoutCause 携带专属原因值，收尾段与用户取消/
	// 进程停机三分——超时落 timed_out 终态（deny-by-default 家族：超时的产出不可信），
	// 停机仍不落终态留给恢复循环。父 ctx 取消时子 ctx 的 Cause 传播父原因，协作取消
	// 语义不受影响。shared 模式（P1-4）：自动续跑轮沿用首轮写入的 deadline_at 锚点，
	// 锚点已过期则标记 wallConstraint=expired，认领迁移后立即 timed_out 收敛。
	// 判定内核单源 = kernel deadline.Config.Begin（kernel#170 下沉，批次五百六十九收编）：
	// v0.43 起返回值是**三态** Constraint（issue #318：off/active/expired）——「关闭直通」
	// 与「受约束」不再同为 false，本轮是否过期只认 `.Expired()`（off 也算不受约束但
	// 不是过期，混用会把关闭模式的每一轮都判成 timed_out）。
	wallClock := kdeadline.Config{Timeout: s.d().SessionTimeout, Shared: s.d().SharedWallClock}
	var dlAnchor *kdeadline.Anchor
	if sess.DeadlineAt != nil {
		dlAnchor = &kdeadline.Anchor{DeadlineAt: *sess.DeadlineAt}
	}
	ctx, dcancelWall, wallConstraint := wallClock.Begin(ctx, dlAnchor, time.Now())
	defer dcancelWall()

	db := s.d().DB

	// 认领迁移：零行 = 已被他路接手（contract.Dispatcher 与创建方双跑守卫——迁移结果此前被丢弃，
	// 同一会话可能并发产出两套环节/审批单）或已被取消。未接手者不产出任何环节与事件。
	started, err := repo.UpdateSessionStatus(ctx, db, sess.SessionID, model.SessionCreated, model.SessionRunning)
	if err != nil {
		return model.SessionFailed, err
	}
	if !started {
		return "", nil
	}
	// 取消句柄在认领成功后才注册：此前注册在认领前——并发重入时败者（认领零行退出）
	// 的无条件 delete 会把胜者的句柄删掉，运行中会话从此对 Cancel API 不可见。
	defer s.recovery().TrackCancel(sess.SessionID, cancel)()

	// 单轮 token 预算（scheduler.turn_token_budget / turn_token_budget_by_chain）：
	// 认领成功即新一轮（续跑轮同样归零），轮结束释放计数条目。用量在 PublishUsage
	// （每次 LLM 调用落账后）累加，达线协作取消；阈值在 reset 时固化（按链覆盖只认
	// 会话钉扎的链，见 turnBudgetFor）。
	s.resetTurnBudget(sess)
	defer s.turnBudget().clear(sess.SessionID)

	// 轮次生命周期括号（批次二百八十四）：认领成功即落 turn_started，收尾出口落
	// turn_ended（payload.status=本函数返回的会话终态）。停机路径不落 turn_ended——
	// 轮括号保持开放，由恢复循环/启动对账以 closed_by=recovery|boot-reconcile 关闭；
	// panic 路径由 recoverPanic 以 closed_by=panic 关闭（本 defer 在 ("", nil) 返回时
	// 静默，避免与 recoverPanic 双写）。pub 内部自持独立 ctx，编排 ctx 已取消也能落库。
	s.Publisher().Pub(sess.SessionID, sess.CaseID, nil, eventbus.EventTurnStarted, "info",
		map[string]any{"entry": sess.Entry})

	// 用户资产作用域（批次六百二十六）：按会话创建者解析一次，随轮次 ctx 下传——
	// 仅真人身份（服务层判定；机器身份/匿名返回 nil=无作用域，存量行为不变）。
	// 解析失败由注入缝 fail-open（记 WARN），不让偏好存储抖动掐死会话：本能力是
	// 测试隔离面，不是安全边界（边界仍由全局开关 + RBAC 守）。
	if fn := s.d().AssetScopeFor; fn != nil {
		if sc := fn(ctx, sess.Creator); !sc.Empty() {
			ctx = agents.WithAssetScope(ctx, sc)
		}
	}

	// ⚠️ 上一轮终报的处理（折叠进压缩面 + 清终报位）**不在这里**——
	// 落点在 service 层 InjectInput 的终态续跑分支（session_input.go）：
	// 重开的那一刻就处理，读者更早不再看到上一轮结论；且判据可直接断言落库状态。
	// 详见 compact.FoldAndClearStaleReport 与 session.foldAndClearStaleReport。

	// 选模悬空检查（批次二百五十二）：会话档案不在已装配链快照=本轮回落缺省链并显形
	// 事件，不静默换脑（配置变了运行面必须留痕）。位置在轮括号开启之后（批次二百九十六）：
	// 此前在认领前——checkModelProfileFallback panic 时 recoverPanic 会关一个从未开过的
	// 括号（孤儿 turn_ended）；probe 是用户代码面（ModelProbe 闭包），挪进括号内语义更严
	// （panic 收口=带 opener 的正常闭合）。
	s.Adjudicator().CheckModelProfileFallback(sess)
	defer func() {
		if finalStatus == "" && err == nil {
			return // panic（recoverPanic 收口）或接管迁移零行竞态：括号由对应路径关闭
		}
		if finalStatus == "" && err != nil && ctx.Err() != nil {
			return // 进程停机（收尾漏斗唯一 ("", ctx.Err()) 出口）：不落 turn_ended，括号留给恢复循环/启动对账（不谎报正常收尾）
		}
		payload := map[string]any{"status": finalStatus, "closed_by": "loop"}
		if err != nil {
			payload["error"] = err.Error()
		}
		if finalStatus == "" {
			payload["status"] = model.SessionFailed // 异常出口（err 非空但无终态名）：按失败定性
		}
		s.Publisher().Pub(sess.SessionID, sess.CaseID, nil, eventbus.EventTurnEnded, "info", payload)
	}()

	s.Publisher().Pub(sess.SessionID, sess.CaseID, nil, eventbus.EventSessionCreated, "info",
		map[string]any{"entry": sess.Entry, "host": sess.Host, "cluster": sess.Cluster, "case_id": sess.CaseID})

	// shared 墙钟锚点：首轮认领成功后写入（自动续跑轮由此沿用同一 deadline）；锚点已
	// 过期的续跑轮（认领排队窗口消耗完余量）立即 timed_out 收敛，不再进编排。
	if s.d().SessionTimeout > 0 && s.d().SharedWallClock {
		if sess.DeadlineAt == nil {
			// 首轮锚点落位：Persist 只在该写时写一次（0=关闭/非 shared/已有锚点都不写，
			// 绝不刷新——总时限不因续跑轮重置；kernel#170 收编）。
			// SaveAnchor 已把锚点写进 bq_session.deadline_at（deadlineStore 适配），
			// 这里不再二次写库；写失败静默（与旧行为一致：下一轮会再试）。
			_, _ = kdeadline.Persist(ctx, deadlineStore{db: db, sessionID: sess.SessionID}, wallClock, nil, time.Now())
		} else if wallConstraint.Expired() {
			dctx, dcancel := contract.DetachedCtx()
			defer dcancel()
			s.Compactor().FoldHistoryOnOverwrite(db, sess) // 超时报告覆写 FinalReport 前折叠旧结论（续跑轮过期分支）
			return s.finalize().FinalizeTimedOut(dctx, db, sess, nil)
		}
	}

	// 真队列消费（输入单源）：本轮输入 = 队列全部 admitted 条目按准入序拼接（接管条目是
	// 唯一 admitted 行时自然成为本轮主语）。条目逐条标 consumed，消费与入队两侧竞态由
	// 事务快照隔离——消费窗口内新插入的条目留给下一轮，不丢不重。
	// 空轮 = 输入单源不变式破坏（认领条件含 EXISTS admitted；接管竞态由收尾段
	// queue-aware 判定兜住）——响亮收敛 failed，不静默空转烧路由/LLM。
	input, qerr := repo.ConsumeSessionInputs(ctx, db, sess.SessionID)
	if qerr != nil {
		return s.finalize().FinalizeTaskError(ctx, db, sess, ekiterrors.Wrap(qerr, "队列消费失败"))
	}
	if strings.TrimSpace(input) == "" {
		return s.finalize().FinalizeTaskError(ctx, db, sess, ekiterrors.New("空轮：认领会话无 admitted 输入（输入单源不变式破坏，请排查认领/收尾竞态）"))
	}

	// 会话附件注入（批次八十三）：文本类附件内容拼 flowInput（LLM 面）；input 原样进
	// 路由——词表/硬规则/消歧只认用户原文，附件文本不参与路由判定（与跨轮历史同纪律，
	// 防日志里的「执行/检查」字样污染意图面）。附件面未装配或消费失败只降级不阻断编排。
	attBlock := ""
	if s.d().Attachments != nil {
		if block, aerr := s.d().Attachments.ConsumeForRound(ctx, sess.SessionID); aerr != nil {
			s.logf("session=%s 附件消费失败（跳过注入）: %v", sess.SessionID, aerr)
		} else {
			attBlock = strings.TrimSpace(block)
		}
	}

	// @ 引用标记注入（M1b-2，service issue #17）：输入中的 [@type:name] 按类型
	// 检索资源内容渲染注入块（词表闭集 skill|knowledge|file；专家=钉扎不走标记）。
	// 只拼 LLM 面——路由面仍用原始 input（与附件块同纪律）；面未装配/无标记/检索
	// 失败=空块或占位，永不阻断编排（fail-open 只读增强面）。
	mentionBlock := ""
	if s.d().Mentions != nil {
		mentionBlock = s.d().Mentions.RenderBlock(ctx, sess.SessionID, input)
	}

	// 跨轮对话历史（多轮续跑的记忆面）：喂给 LLM 面（路由语义选路 + 专家 prompt）；
	// 确定性词表匹配仍用原始输入，防历史文本污染硬规则/消歧。
	history := s.Compactor().DialogueHistory(ctx, sess, input)
	flowInput := input
	if attBlock != "" {
		flowInput += "\n\n" + attBlock
	}
	if mentionBlock != "" {
		flowInput += "\n\n" + mentionBlock
	}
	if history != "" {
		flowInput = history + intent.CurrentInputSep + flowInput
	}

	// 会话对话模式（批次四十）：quick/deep 轮向 LLM 面声明当前模式（对标 ZCode
	// runtime_mode 通道；contract.SystemReminder 单源防伪）。
	if mode := contract.SessionConvMode(sess); mode != contract.ConvModeAuto {
		if remind := contract.ConversationModeReminder(mode); remind != "" {
			flowInput = remind + "\n\n" + flowInput
		}
	}

	// 轮次根 span（批次五百九十三）：一次会话轮 = 一条 Langfuse trace。
	// 没有它每个环节各成孤岛；有了它 intent → agent → tool/generation 归成一棵树，
	// langfuse.session.id 让多轮归入同一 session。span 在收尾出口统一收口
	// （defer 读命名返回 err；panic 由 recoverPanic 兜，迟到 End 对已结束 span 无操作）。
	// 正文采集规则与 flow/observe 同源（conf otel.capture_content，缺省关）。
	turnRules := flow.ContentRules{Capture: s.d().OTelCaptureContent, MaxChars: s.d().OTelContentMaxChars}
	ctx, turnSpan := flow.TurnSpan(ctx, sess.SessionID, sess.CaseID, input, turnRules)
	var traceTarget, traceSummary string
	defer func() {
		flow.TurnSpanEnd(turnSpan, traceTarget, traceSummary, err, turnRules)
	}()

	// 会话级用量归因：意图路由等环节外 LLM 调用也计入会话（无 StepID，事件不挂环节，
	// agent 标 intent 供账本按环节分解时不落 unknown 桶）；环节内调用在 runner.Run 里覆写。
	ctx = llm.WithAttribution(ctx, llm.Attribution{
		SessionID: sess.SessionID, CaseID: sess.CaseID, Agent: "intent", Model: s.d().IntentModel,
	})

	// 路由决策与留痕（routeInput）：healthcheck 确定性入口 / 澄清与 term 衔接状态机 /
	// 意图分类 → dec；随路写澄清挂起态、反问改写、粘性锚点回写、路由事件与标准化注入。
	// quick/deep 模式轮跳过分诊（模式本身就是用户给的分诊答案，直接构造确定性 dec）。
	// 通用轨交接分诊（批次二百零七）更前置一档——确认构式含处置词族，不抢在硬规则前
	// 就会被劫去直派执行面（判定次序即正确性）。
	// 平台元问题短路（批次二百三十五）再前置 modeDecision 一档：explore/quick/deep 的
	// 模式短路对输入零判定，「你是谁」进不了 intent.ClassifyAll 就被派去巡检（实弹
	// sess-1008-3gfvw7ed）——本面不接管则零值回落，模式/路由语义零漂移。命中时路由
	// 事件自发（routeInput 不经过，控制台决策树该轮不能空白）。
	// 寒暄客套短路（批次二百六十一）同槽再一面：问候/感谢/道别不进编排也不落 P5 兜底
	// 引导话术（实弹 sess-1010-akyekwwv：一句「你好啊」收配置键行话机械报告）。
	var dec Decision
	if handoffDec := s.Generalist().AdviceHandoffDecision(ctx, sess, input); handoffDec.Target != "" {
		dec = handoffDec
	} else if metaDec := s.Clarifier().MetaQuestionDecision(input); metaDec.Target != "" {
		dec = metaDec
		s.Publisher().Pub(sess.SessionID, sess.CaseID, nil, eventbus.EventIntentRouted, "info", map[string]any{
			"priority": dec.Priority, "target": dec.Target, "reason": dec.Reason, "source": dec.Source,
			"track": DecisionTrack(dec.Target), "meta": dec.Meta, "trace": dec.Trace,
		})
	} else if chitDec := s.Clarifier().ChitchatDecision(input); chitDec.Target != "" {
		dec = chitDec
		s.Publisher().Pub(sess.SessionID, sess.CaseID, nil, eventbus.EventIntentRouted, "info", map[string]any{
			"priority": dec.Priority, "target": dec.Target, "reason": dec.Reason, "source": dec.Source,
			"track": DecisionTrack(dec.Target), "chitchat": dec.Chitchat, "trace": dec.Trace,
		})
	} else if modeDec := s.Clarifier().ModeDecision(ctx, sess); modeDec.Target != "" {
		dec = modeDec
	} else {
		// GenAI span 包裹（批次一百一十八 G 项）：gen_ai.* 模型归属 + bq.intent.* 决策落点。
		rctx, rsp := flow.IntentSpan(ctx, sess.SessionID, sess.CaseID, s.d().IntentModel)
		flowInput, dec = s.Clarifier().RouteInput(rctx, db, sess, input, history, flowInput)
		flow.IntentSpanEnd(rsp, dec)
	}
	traceTarget = dec.Target
	final, err := s.dispatchFlow(ctx, db, sess, input, flowInput, dec)
	if err != nil {
		return s.finalize().FinalizeTaskError(ctx, db, sess, err)
	}
	if final != nil {
		traceSummary = final.Summary
	}
	return s.finalize().FinalizeTaskSuccess(ctx, db, sess, final)
}

// dispatchFlow 路由分派（HandleTask 分段提取，批次二十九）：dec 决定编排流——clarify
// 反问、粘性链缺失引导、健康检查、故障链、巡检、包声明链（插拔闸门）、P5 概念类
// （websearch 或引导降级）、其余已注册目标单 agent 直派（allow 边已在路由表启动校验期保证）。
func (s *Scheduler) dispatchFlow(ctx context.Context, db *gorm.DB, sess *model.Session, input, flowInput string, dec Decision) (*protocol.Report, error) {
	// 单环节上限按派发目标动态解析（批次一百八十）：内置重链缺省 → conf 覆盖 →
	// deep 档 ×2，经 ctx 线程到全部环节调用（RunAgentStep/收敛文案同源读取）。
	ctx = flow.WithStepTimeout(ctx, flow.ResolveStepTimeout(s.d(), sess, dec.Target))
	switch {
	case dec.Action == "clarify": // 消歧失败：反问用户，不做臆测派发；关键词挂起到会话供下一轮确定性衔接
		metrics.ObserveIntentClarify("asked")
		// 反问轮显式观测事件（P3-5）：此前反问只有 intent_routed 的 question 字段可辨，
		// 无独立事件——补一条留痕（keyword/question 随 payload，审计与指标直读）。
		s.Publisher().Pub(sess.SessionID, sess.CaseID, nil, eventbus.EventClarifyAsked, "info", map[string]any{
			"keyword": dec.Clarify, "question": dec.Question, "target": dec.Target,
		})
		if dec.Clarify != "" {
			if err := repo.SetSessionPendingClarify(ctx, db, sess.SessionID, pendingColumnValue(dec.Clarify)); err != nil {
				s.logf("session=%s 记录澄清挂起态失败: %v", sess.SessionID, err)
			}
		}
		// 目标确认反问（target.go）的检测对象尚未成立——如实报「待确认」，不冒认 localhost。
		symptom, summary := flow.SymptomLine(sess.Host, input), "意图消歧：需澄清后继续"
		if contract.ParsePendingState(dec.Clarify).Kind == contract.PendingTarget {
			symptom, summary = "检测对象：待确认。"+input, "目标确认：需澄清后继续"
		}
		rep := flow.GuidanceReport(symptom, dec.Question, summary)
		rep.AwaitingUser = true // 待确认态专属呈现（批次三百三十四）：反问不是结论，渲染改「待确认」标签
		return rep, nil
	case dec.Action == "chain_disabled":
		// 绑定链不存在/已停用（粘性直派前置裁决）：引导话术，不报错不裸派——
		// 与 Chains 分支的「链已停用」同一话术形态。
		return flow.GuidanceReport(flow.SymptomLine(sess.Host, input),
			"您要触发的诊断链「"+sess.PinnedExpert+"」不存在或已被停用，请换一种问法或联系管理员启用。",
			"诊断链不可用"), nil
	case dec.Target == TargetHealthcheck:
		return s.flow().HealthcheckFlow(ctx, sess, flowInput)
	case dec.Target == TargetFault:
		return s.flow().FaultChain(ctx, sess, flowInput, dec.WantPlan)
	case dec.Target == TargetPatrol:
		return s.flow().PatrolFlow(ctx, sess, flowInput)
	case s.d().Chains != nil && s.d().Chains[dec.Target] != nil:
		// 包声明诊断链（平台化编排链数据化 v1）：链被禁（会话运行中被禁用/本人关包派生）
		// → 引导话术+插拔留痕，不跑半截链。链无全局插拔面（停用=从 Chains 视图摘除），
		// 此处只判本人作用域（批 680：包禁用连带其内置链）。
		if !contract.ChainEnabled(ctx, dec.Target) {
			dec.Trace = append(dec.Trace, TraceNode{Layer: "plug", Label: "插拔闸门（链入口）",
				Detail: dec.Target + " 已停用（本人可用面：归属包已关闭），转引导话术"})
			return flow.GuidanceReport(flow.SymptomLine(sess.Host, input),
				"您要触发的诊断链「"+dec.Target+"」已被停用，请换一种问法、联系管理员启用或检查你的可用面设置。",
				"诊断链已停用"), nil
		}
		return s.flow().RunPackChain(ctx, sess, flowInput, input, s.d().Chains[dec.Target], dec.WantPlan)
	case dec.Target == TargetGeneralist:
		// 通用评估流（批次一百八十三 双轨·通用轨）：三棱镜只读勘探+综合，评估报告收口。
		// 专用分支不走 default 的直派/审批面——顾问无执行语义，绝不提请审批。
		return s.Generalist().GeneralistFlow(ctx, sess, input, flowInput)
	case dec.Target == TargetSelf: // P5 概念类：配了检索走 websearch 调研；未配置走单次 LLM 直答（失败才降级引导话术）
		if dec.Chitchat != nil {
			// 寒暄客套直答（批次二百六十一）：同元问题零环节收口——答案卡即终报，
			// 不落 websearch（拿「你好」去公开资料调研是错域）。
			return flow.GuidanceReport("检测对象：无（寒暄客套，不涉及主机）",
				dec.Chitchat.Answer, "P5 自答：寒暄客套直答"), nil
		}
		if dec.Meta != nil {
			// 平台元问题直答（批次二百三十五）：身份/模型/配置类问句零环节收口——
			// 不落 websearch（拿「你是谁」去公开资料调研是错域），答案卡即终报。
			return flow.GuidanceReport("检测对象：无（平台自身元问题，不涉及主机）",
				dec.Meta.Answer, "P5 自答：平台元问题直答"), nil
		}
		if dec.Guide != nil {
			// 接入引导卡（批次一百八十六）：卡面已给候选深链与话术，正文收口一句话——
			// 不另起 websearch 调研（配置动作的答案在凭证页，不在公开资料里）。
			return flow.GuidanceReport("接入对象："+strings.Join(contract.GuideTitles(dec.Guide), "、"),
				dec.Guide.Hint+"（对话里只指路；token 等密钥请在凭证页表单里粘贴，不要发进对话）",
				"P5 自答：凭证配置接入引导卡"), nil
		}
		if s.d().Search != nil {
			rep, err := s.flow().SimpleAgentFlow(ctx, sess, TargetWebSearch, flowInput)
			if err != nil {
				return nil, err
			}
			// P5 调研也是回答不是诊断（批次二百一十七追加一）：websearch 产物落 answer
			// 档。设档在调用位不在流内——simpleAgentFlow 是通用直派流（:427 服务运维
			// 专家直派），ask-ops 等带真实采集的报告保持诊断大纲。
			if rep != nil {
				rep.Profile = protocol.ProfileAnswer
			}
			return rep, nil
		}
		// 未配置公开资料检索：不再冷拒「概念/操作方法类问题」——平台是通用智能体，
		// 概念/知识类问题直接走单次无工具 LLM 直答（平台知识与常识作答，不派发/不执行）。
		// LLM 调用失败才降级引导话术（不把会话打成 failed）。
		if rep, cerr := s.flow().ConceptAnswer(ctx, sess, flowInput); cerr == nil && rep != nil {
			return rep, nil
		} else if cerr != nil {
			s.logf("session=%s 概念问答直答失败，降级引导话术: %v", sess.SessionID, cerr)
		}
		// 兜底话术用户视角（批次二百六十一）：配置键/SearXNG 等管理员行话不进用户面
		//（接入面在设置页治理段），只给能力引导与示例问句。
		return flow.GuidanceReport("检测对象：无（概念类问题，不涉及主机）",
			"概念/操作方法类问题。我能帮你做主机故障排查、巡检、安全审计与运维问答，请描述具体问题（如「检查本机内存」「检查 SSH 暴力破解风险」）；管理员接入公开资料检索后，我还可以帮你调研公开资料。",
			"P5 自答：未接入检索，引导话术"), nil
	default:
		// 路由数据驱动：其余已注册目标一律单 agent 直派。
		final, err := s.flow().SimpleAgentFlow(ctx, sess, dec.Target, flowInput)
		if err != nil {
			return nil, err
		}
		// 数据消费型专家直派是回答不是诊断（批次二百三十二，二百一十七追加一 websearch
		// 设档同纪律）：route_group=tooling 专家（禅道/GitLab-CI/报告组装/脚本/终端助手
		// ——工作对象是外部系统数据面，不是主机/集群故障）终报落 answer 直答档，不再硬
		// 撑「影响范围/风险与回退」诊断腔（生产实弹 sess-1008-35amhsvk：查数请求的收口
		// 是一份取数缺口诊断报告）。设档在调用位不在流内——simpleAgentFlow 同时服务
		// ask-ops/security 等真实采集专家，那些保持诊断大纲零漂移。
		if final != nil && s.Dispatcher().ToolingDispatch(dec.Target) {
			final.Profile = protocol.ProfileAnswer
		}
		// 直派审批提请（批次一百七十七/一百七十八）：approval_subject 专家的
		// requires_approval 方案提请真实审批——此前报告写「待审批确认后执行」但
		// 审批单不存在（一百五十一挂账 (a) 案）。
		return s.Planner().MaybeSubmitDirectPlan(ctx, sess, dec.Target, final)
	}
}

// routeGroupTooling 工具域组名（_shared/agents.yaml route_groups 词表成员）。

// toolingDispatch 直派落点是否为数据消费型工具域专家（批次二百三十二）：工作对象是
// 外部系统数据面（禅道/GitLab-CI/报告组装/脚本/终端助手）而非主机/集群故障的专家，
// 终报形态按回答渲染（answer 档）。链目标不入路由表 BySlug 即 false；Reg 缺席
// （降级装配/单测）= false 保持诊断档零漂移。
