package clarify

import (
	"context"
	"encoding/json"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"strings"

	routerkit "github.com/oagentkit/agent/router"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/metrics"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/oagentkit/goagent-kernel/eventbus"
)

// 路由决策段（自 scheduler.go 迁出，批次二十九分段提取）：healthcheck 确定性入口 /
// 澄清与 term 衔接状态机（resolveClarifyPending）/ 意图分类 → dec；随路写澄清挂起态、
// 标准化反问改写、粘性锚点回写、路由事件留痕与症状标准化注入。

// 澄清与路由决策面（god object 分解 · 第 10 簇：clarifier 12 方法 / 八文件）。
//
// route.go / normalize.go / autonomy.go / meta_answer.go / conv_mode.go /
// chitchat_answer.go / supervisor.go / config_guide.go 八文件合为一簇：它们共同回答
// 「这一轮该问什么、该怎么问、答案怎么衔接」——术语标准化反问、目标/自主澄清、元问题、
// 会话模式、闲聊、督导、凭据引导卡，加总入口 RouteInput。拆开会把簇内边变成簇外边。
//
// 本簇的簇外依赖实测极小：normalize / conv_mode / supervisor / config_guide **只索取
// Deps**，autonomy 只多要 Logf，chitchat_answer **零依赖**；只有总入口 RouteInput 需要
// Dispatcher / Generalist / Publisher / TargetResolver 四个子结构访问器。
//
// Core 是**消费者侧窄接口**（宿主适配器实现）：本簇只认契约，不认宿主的具体类型——
// 换宿主实现不动簇内代码。
type Core interface {
	contract.Base           // Deps() *contract.Deps + Logf/LogWarn
	contract.PublisherAware // Publisher() 事件出口
	// Dispatcher 专家调度面（出域/直派判定 + 粘性锚点回写）。
	Dispatcher() contract.Dispatcher
	// Generalist 通用顾问面（评估口径注记）。
	Generalist() contract.Generalist
	// TargetResolver 目标面（目标反问发起/迁移/消解）。
	TargetResolver() contract.TargetResolver
}

// Clarifier 澄清面实现（宿主只经 contract.Clarifier 窄接口消费）。
type Clarifier struct{ Core }

// New 构造澄清面（宿主适配器接线点）。
func New(c Core) *Clarifier { return &Clarifier{Core: c} }

// routeInput 路由决策段（HandleTask 分段提取，批次二十九）：healthcheck 确定性入口 /
// 澄清与 term 衔接状态机 / 意图分类 → dec；随路写澄清挂起态、标准化反问改写、粘性
// 锚点回写、路由事件留痕与症状标准化注入。返回（注入标准化段后的）flowInput。
func (cl *Clarifier) RouteInput(ctx context.Context, db *gorm.DB, sess *model.Session,
	input, history, flowInput string) (string, contract.Decision) {
	// 澄清衔接（clarify 有状态化）：上一轮消歧反问后，用户回答先按挂起的关键词做
	// 确定性分支匹配——「安全审计」「看看日志」这类回答直派对应专家，不再赌语义面
	//（此前 mock/确定性模式下此类回答直接降级自答）。未命中（用户换了话题）清掉
	// 挂起态走正常分类。挂起态列恒 JSON（pending.go 单源；term/done/target/disambig
	// 四态同构）。
	// A6 健康检查入口（entry=healthcheck，spec 2026-09-14-aiops-uplift-design §6）：
	// 发布后自动验证是确定性管道，不经意图路由（路由的 LLM/词表在此没有发言权）；
	// 零 findings 静默 succeeded 是降噪核心（无事不扰，异常才建会话面）。
	var dec contract.Decision
	if sess.Entry == "healthcheck" {
		dec = contract.Decision{Target: contract.TargetHealthcheck, Priority: "P1", Source: "entry", Reason: "健康检查入口（确定性管道，不经路由）"}
	} else {
		var pending, suppress string
		dec, pending, suppress = cl.resolveClarifyPending(ctx, db, sess, input, history)
		if err := repo.SetSessionPendingClarify(ctx, db, sess.SessionID, pending); err != nil {
			cl.Logf("session=%s 写澄清挂起态失败: %v", sess.SessionID, err)
		}
		// 目标面（意图驱动创建，target.go）：先于标准化反问——目标是更基础的分诊维度，
		// 一次只问一件事。待确认会话走反问门（命中即改写为 clarify 决策，下一轮 @target:
		// 前缀确定性衔接）；已定目标会话走多轮迁移（文本显式点名另一目标随迁——静默
		// 错目标比反问更糟）。均须在 updatePinned 之前——反问轮不动锚点。
		lowerInput := strings.ToLower(input)
		auto := autonomousTurn(sess, history)
		// 接入引导卡（批次一百八十六）：凭证配置构式（凭证词×配置动词双锚定）确定性接
		// 引导——名册匹配候选类型+深链凭证页「用一句话创建」预填。对话只指路，落库在
		// 表单人工确认。反问衔接轮与机器身份会话不拦（前者用户在答上轮的问题，后者
		// 告警/webhook 不会配凭证）。
		if dec.Action != "clarify" && !auto {
			if card := cl.credentialGuideFace(input, lowerInput); card != nil {
				dec = contract.Decision{Target: contract.TargetSelf, Priority: "P5", Source: "keyword",
					Reason: "凭证配置意图（确定性识别），出接入引导卡", Guide: card,
					Trace: []contract.TraceNode{{Layer: "self", Label: "接入引导卡", Hit: true, Winner: true,
						Detail: "凭证词×配置动词构式命中，免选路直接出卡（名册候选见卡面）"}}}
			}
		}
		if sess.TargetPending && dec.Guide == nil {
			if !cl.TargetResolver().MaybeTargetClarify(ctx, db, &dec, sess, input, lowerInput) {
				// 标准化反问（输入标准化层）：词表槽位 vague 且走向决策点时把路由改写为反问
				//（下一轮 @term: 前缀确定性衔接）。
				cl.maybeTermClarify(ctx, &dec, suppress, lowerInput, auto)
			}
		} else {
			cl.TargetResolver().MaybeTargetMigrate(ctx, db, &dec, sess, lowerInput, history)
			cl.maybeTermClarify(ctx, &dec, suppress, lowerInput, auto)
		}
		// 自主压缩交互（批次一百六十一）：机器身份首轮的消歧反问自动消解——按规则声明序
		// 取首选插拔可用分支直派，压缩依据全量进 Reason/Trace（对标 ZCode「自主运行压缩
		// 交互环节」：带假设继续跑，事后可审）。须在 updatePinned 之前——消解落点即锚点
		// 回写依据（机器告警会话首轮自动粘到实际处理专家）。
		if auto && dec.Action == "clarify" {
			dec = cl.autoResolveClarify(ctx, dec)
		}
		// 记忆先读（批次一百六十一）：机器首轮全链未命中（self/空）时沿用同主机经验
		// 路由（显式开关缺省关）。同样先于 updatePinned——接管落点即锚点依据。
		if cl.Deps().MemoryHint && guardMemoryHintApplicable(sess, history, dec) {
			dec = cl.memoryHintFace(ctx, db, sess, dec)
		}
		// 粘性锚点回写（专家粘性会话）：真专家落点绑定/改绑；self/websearch 清空；
		// clarify 反问轮不动（下一轮消解后按落点回写——updatePinned 统一裁决）。
		// 首轮自动粘由此生效：存量会话首轮路由出专家落点后即获得锚点。
		cl.Dispatcher().UpdatePinned(ctx, db, sess, dec)
		// 待确认卡数据落库（批次一百三十八）：反问轮持久化问题+结构化选项（前端渲染
		// 可点选卡片），消解/逃逸/正常路由轮清除——卡片状态与路由决策单源同轮。
		if dec.Action == "clarify" && dec.Question != "" {
			optsJSON := ""
			if len(dec.Options) > 0 {
				if raw, err := json.Marshal(dec.Options); err == nil {
					optsJSON = string(raw)
				}
			}
			if err := repo.SetSessionPendingAsk(ctx, db, sess.SessionID, dec.Question, optsJSON); err != nil {
				cl.Logf("session=%s 写待确认卡失败: %v", sess.SessionID, err)
			}
		} else if sess.TargetPending || sess.PendingQuestion != "" {
			if err := repo.SetSessionPendingAsk(ctx, db, sess.SessionID, "", ""); err != nil {
				cl.Logf("session=%s 清待确认卡失败: %v", sess.SessionID, err)
			}
		}
		payload := map[string]any{
			"priority": dec.Priority, "target": dec.Target, "reason": dec.Reason, "source": dec.Source,
			"track": contract.DecisionTrack(dec.Target), // 轨道标记（批次一百九十六 R3 主件；误路由率观测地基）
		}
		if dec.Question != "" {
			payload["question"] = dec.Question
		}
		if dec.Clarify != "" {
			payload["clarify"] = dec.Clarify
		}
		if len(dec.Options) > 0 {
			payload["options"] = dec.Options
		}
		if dec.Arbitrated {
			payload["arbitrated"] = true
		}
		// 自主面调整标记（批次一百六十一）：clarify_auto 消歧自动消解 / term_skipped
		// 标准化反问跳过 / memory_hint 记忆先读接管。控制台未识别键自动忽略（增量兼容）。
		if dec.Autonomy != "" {
			payload["autonomy"] = dec.Autonomy
		}
		// 意图槽位（plan/action，含来源与证据）：槽位化后随台账下发，决策复盘可见
		// 「方案意图来自词表还是 LLM」。控制台未识别的 payload 键自动忽略（增量兼容）。
		if len(dec.Slots) > 0 {
			payload["slots"] = dec.Slots
		}
		if dec.Guide != nil {
			payload["guide"] = dec.Guide
		}
		if dec.Target == contract.TargetSelf && dec.Guide == nil && cl.Deps().Search != nil && dec.Action != "clarify" {
			// 概念类且配了检索后端：实际派发 websearch 调研（下方 switch 同路径）。
			// 路由事件如实报实际 target——路由台账与环节树/用量归因对得上账；
			// 决策树同步补一个派发调整节点，落点与台账一致。clarify 例外：反问派发
			// 不改道，target 保持 self。
			// 注意：派发节点必须先 append 再装 payload——map 捕获的是 slice 头，
			// 先装后 append 的节点不进事件（2026-09-12 审查发现的确定性 bug，已修）。
			payload["target"] = contract.TargetWebSearch
			if len(dec.Trace) > 0 {
				dec.Trace = append(dec.Trace, contract.TraceNode{Layer: "dispatch", Label: "调度调整 → " + contract.TargetWebSearch,
					Hit: true, Winner: true, Detail: "概念类且已配置检索后端，改派 websearch 调研"})
			}
		}
		// 决策树留痕：路由决策链每层的 tried/hit/miss（硬规则→消歧→P0 守门→LLM→关键词→兜底），
		// 控制台渲染为决策树；被抢跑分支（LLM 胜出但词表也会命中）是路由复盘的关键证据。
		if len(dec.Trace) > 0 {
			payload["trace"] = dec.Trace
		}
		cl.Publisher().Pub(sess.SessionID, sess.CaseID, nil, eventbus.EventIntentRouted, "info", payload)

		// 症状标准化注入（输入标准化层）：归一结果作为补充段随 flowInput 全链下发
		//（扇出指令/包链模板/直派/专家 prompt 同源消费这段字符串）；原始输入保持原文。
		// 反问轮无编排，不注入。
		if dec.Action != "clarify" {
			if reg := cl.Deps().Reg; reg != nil {
				if note := standardNote(reg.Routing(), dec.Slots); note != "" {
					flowInput += "\n\n" + note
				}
			}
			// 调度上下文结构段（阶段一·交接载荷结构化）：槽位证据/目标端点随链下发，
			// 下游专家不再只见拼接文本（专家调度设计 2026-09-24）。
			if note := contract.DispatchContextNote(sess, dec); note != "" {
				flowInput += "\n\n" + note
			}
			// 评估模式声明（批次一百八十三 双轨·运维轨轻形态）：task_nature=assess 且
			// 落点为真实域专家时随链下发评估口径提醒（不改派只调口径，contract.SystemReminder 单源）。
			if note := cl.Generalist().AssessModeNote(dec); note != "" {
				flowInput += "\n\n" + note
			}
		}
	}
	return flowInput, dec
}

// resolveClarifyPending 澄清挂起态状态机（routeInput 拆出；批次一百一十八 E 项结构化）：
// pendingState 四态（term/done/target/disambig，pending.go 统一解析三代格式）分派，
// 无挂起走正常分类。返回本轮决策与写回挂起值（pending）、抑制词条（suppress——供
// maybeTermClarify 判持续抑制）。
func (cl *Clarifier) resolveClarifyPending(ctx context.Context, db *gorm.DB, sess *model.Session,
	input, history string) (dec contract.Decision, pending, suppress string) {
	ps := contract.ParsePendingState(sess.PendingClarify)
	switch ps.Kind {
	case contract.PendingTerm:
		dec = cl.Dispatcher().ClassifyFor(ctx, sess, input, history)
		var entry *agents.TermEntry
		if reg := cl.Deps().Reg; reg != nil {
			entry, _ = termEntryByWord(reg.Routing(), ps.Word)
		}
		if entry != nil {
			if refined, _, matched := resolveTermAnswer(entry, input); matched {
				annotateRefinedSlot(&dec, entry, refined)
				// 仅在分类结果**无真实路由**（self/空）或胜者来自语义层时恢复（实弹审计+
				// 2026-10-04 假 embedding 事件）：答案自带有效路由（「内存泄漏了，帮我检查」
				// → 巡检/内存域）时不被挂起态劫持，只保留槽位回填；语义层胜者是对**回答
				// 文本**的弱相似度判定（回答往往只是「web-01」这类主机标识），不足以推翻
				// 挂起前对完整请求的原决策点。
				if dec.Target == contract.TargetSelf || dec.Target == "" || dec.Source == "semantic" {
					contract.DemoteClarifyWinners(&dec) // 语义胜者随恢复降级（与 contract.PendingTarget 恢复分支同纪律）
					cl.restoreTermDecisionPoint(ctx, &dec, ps.Orig, ps.Plan)
				} else {
					contract.DemoteClarifyWinners(&dec)
				}
				pending = contract.EncodePending(contract.PendingState{Kind: contract.PendingDone, Word: ps.Word}) // 抑制标记：同词条命中期间不二次反问
				metrics.ObserveIntentClarify("term_resolved")
			} else {
				pending = "" // 换话题：清挂起走正常分类（dec 已算）
			}
		} else {
			pending = "" // 词表已变更：放弃衔接
		}
	case contract.PendingDone:
		suppress = ps.Word
		dec = cl.Dispatcher().ClassifyFor(ctx, sess, input, history)
		// 抑制态生命周期：输入仍命中被抑制词条 → 持续抑制（一次性清空会让隔轮
		// 追问陷入奇偶循环）；不再命中（换话题/表述已具体）→ 解除，恢复正常反问资格。
		// 用 KeywordHit 判命中（实弹审计）：normalizeTerms 首命中≠被抑制词——
		// 「磁盘空间不足，负载也高」首命中磁盘会提前解除负载的抑制，隔轮二次反问。
		pending = ""
		if routerkit.KeywordHit(strings.ToLower(input), suppress) {
			pending = contract.EncodePending(contract.PendingState{Kind: contract.PendingDone, Word: suppress})
		}
	case contract.PendingTarget:
		// 目标反问衔接（意图驱动创建，target.go）：回答按状态机消解；消解后先按回答
		// 重新分类（回答可能自带完整诉求与路由词），分类无真实路由时由挂起态恢复原
		// 决策点——裸回答（「本机」「第一个」）分类不出路由词。集群消解后 PinnedExpert
		// 已补粘，classifyFor 的 Cluster!="" 粘性分支自然接管后续轮次。答非所问=
		// 换话题：清挂起与待确认位，回落创建缺省（本机），不与用户拉扯。
		step := cl.TargetResolver().ResolveTargetStep(ctx, db, sess, ps.Stage, input, strings.ToLower(input), ps.Orig, ps.Plan)
		switch {
		case step.Resolved:
			dec = cl.Dispatcher().ClassifyFor(ctx, sess, input, history)
			// 恢复条件含语义层豁免（2026-10-04 假 embedding 事件）：回答文本的弱相似度
			// 命中（Source=semantic）不构成「答案自带有效路由」——否则重选路丢掉挂起前
			// 的硬规则/词面决策点（负载执行修复→rootcause 单步直派实弹）。
			if (dec.Target == contract.TargetSelf || dec.Target == "" || dec.Source == "semantic") && ps.Orig != "" && ps.Orig != contract.TargetSelf && contract.ExpertEnabled(ctx, cl.Deps(), ps.Orig) {
				contract.DemoteClarifyWinners(&dec)
				dec.Target = ps.Orig
				dec.Priority = "P1"
				dec.Source = "clarify"
				dec.Reason = "目标反问已消解（" + step.Note + "），恢复原路由 " + ps.Orig
				dec.Trace = append(dec.Trace, contract.TraceNode{Layer: "clarify", Label: "目标确认 → 恢复 " + ps.Orig,
					Hit: true, Winner: true, Detail: "被反问中断的原决策点由挂起态恢复，本轮回答仅确认目标"})
			} else {
				contract.DemoteClarifyWinners(&dec)
			}
			if ps.Plan == "1" {
				dec.WantPlan = true
			}
			pending = ""
			metrics.ObserveIntentClarify("target_resolved")
		case step.Ask:
			dec = contract.Decision{Action: "clarify", Question: step.Question, Clarify: step.Pending,
				Options: step.Options, Target: contract.TargetSelf, Priority: "P5", Reason: step.Note, Source: "clarify"}
			pending = step.Pending
		default:
			pending = ""
			if err := repo.UpdateSessionEndpoint(ctx, db, sess.SessionID, sess.Host, sess.Cluster, false); err != nil {
				cl.Logf("session=%s 目标待确认位清除失败: %v", sess.SessionID, err)
			}
			sess.TargetPending = false
			dec = cl.Dispatcher().ClassifyFor(ctx, sess, input, history)
			// 逃逸轮软衔接（批次二百三十七）：被打断的 none-scope 决策点（原路由是
			// target_scope=none 的外部系统专家——其反问本不该发生，逃逸多因用户答非
			// 所问续问同诉求，sess-1008-35amhsvk：查数请求被反问拦后，「给我个汇报」
			// 字面被 LLM 泛化劫去无工具的 report-assistant）——重分类落点错域时恢复
			// 原专家而非放任错派：新落点是 target 需目标专家（工作对象本就主机/集群
			// 的故障链/巡检类，none-scope 诉求天然够不着）或胜者恰是被打断的原专家
			// 之外的 P4+ 无工具组装面（report-assistant 泛化陷阱）。词面/LLM 强命中
			// 的其他域专家（用户真换了话题）不拦——恢复条件只兜「错域」不抢「改派」。
			if ps.Orig != "" && ps.Orig != contract.TargetSelf && contract.ExpertEnabled(ctx, cl.Deps(), ps.Orig) &&
				cl.TargetResolver().NoneScopeTarget(ps.Orig) && cl.TargetResolver().TargetEscapeMistarget(dec.Target, ps.Orig) {
				contract.DemoteClarifyWinners(&dec)
				dec.Target = ps.Orig
				dec.Priority = "P1"
				dec.Source = "clarify"
				dec.Reason = "目标反问逃逸轮错域收口：恢复原 none-scope 路由 " + ps.Orig
				dec.Trace = append(dec.Trace, contract.TraceNode{Layer: "clarify", Label: "目标逃逸收口 → 恢复 " + ps.Orig,
					Hit: true, Winner: true, Detail: "被打断的 none-scope 决策点由挂起态恢复（逃逸轮落点错域）"})
			} else {
				contract.DemoteClarifyWinners(&dec)
			}
		}
	case contract.PendingDisambig:
		if slug, prio, ok := cl.Deps().Intent.ResolveClarify(ps.Word, input); ok {
			metrics.ObserveIntentClarify("resolved")
			// 插拔兜底闸（spec §4）：clarify 衔接绕过 Classify 决策链，挂起期间专家被禁
			// 时不得直派——转引导话术，插拔语义对旁路同样成立。
			if !contract.ExpertEnabled(ctx, cl.Deps(), slug) {
				dec = contract.Decision{Priority: "P5", Target: contract.TargetSelf, Source: "clarify",
					Reason:   "澄清目标已停用",
					Question: "您此前澄清指向的「" + slug + "」专家已停用，请重新描述问题或联系管理员启用。",
					Trace: []contract.TraceNode{{Layer: "plug", Label: "插拔闸门（澄清衔接）",
						Detail: slug + " 已停用，转引导话术"}},
				}
			} else {
				dec = contract.Decision{Priority: prio, Target: slug, Source: "clarify",
					Reason: "澄清回答命中消歧「" + ps.Word + "」分支，确定性衔接",
					Trace: []contract.TraceNode{{Layer: "clarify", Label: "澄清回答 → " + slug, Hit: true, Winner: true,
						Detail: "上一轮消歧「" + ps.Word + "」反问的回答，按分支词表确定性匹配"}},
				}
			}
		} else {
			dec = cl.Dispatcher().ClassifyFor(ctx, sess, input, history)
		}
		pending = ""
	default:
		dec = cl.Dispatcher().ClassifyFor(ctx, sess, input, history)
	}
	return dec, pending, suppress
}
