package clarify

// 自主压缩交互面（批次一百六十一，对标 ZCode 自主运行范式「由于我正在按您的指令
// 进行自主运行，我将压缩其交互环节」）：机器身份会话（alerts:/automation:/im:/
// webhook:/ticket:）的首轮分诊不做反问——凌晨告警自建的会话问「您指的是 A 还是 B」
// 无人应答，告警在澄清面空转。压缩纪律与 ZCode 同构：带假设继续跑，把「问了什么、
// 选了什么、为什么」写进 Reason/Trace 事后可审；人类接入后的追问轮（history 非空）
// 不压缩，交互强度恢复常态。
//
// 记忆先读面（同批，对标 ZCode「同时读取我的迭代约定记忆」）：机器首轮全链分类落
// self（硬规则→消歧→P0→语义→LLM→关键词→症状兜底全部未命中）时，沿用同主机近期
// 会话的专家绑定作为经验路由。与语义层同一纪律：增益件非正确性依赖件——显式开关
// 缺省关（intent.memory_hint.enabled），任何失败静默旁路，命中必过插拔闸。

import (
	"context"
	"fmt"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"strings"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/metrics"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// 自主面调整标记（contract.Decision.Autonomy 取值；随 intent_routed payload.autonomy 下发，
// 决策复盘可辨「反问被压缩」与「经验路由接管」两类非标准分诊）。
const (
	AutonomyClarifyAuto = "clarify_auto" // 消歧反问自动消解（机器首轮取首选分支）
	AutonomyTermSkipped = "term_skipped" // 标准化反问跳过（模糊维度不臆测细分，随链全量排查）
	AutonomyMemoryHint  = "memory_hint"  // 记忆先读接管（同主机经验路由）
)

const (
	// memoryHintWindow 记忆先读回看窗口：同主机最近 N 次 succeeded 会话的粘性绑定。
	memoryHintWindow = 10
	// defaultMemoryHintMinSessions 经验成立下限：窗口内同专家绑定至少 N 次才算「经验」
	//（conf intent.memory_hint.min_sessions 可调；0=缺省 2）。
	defaultMemoryHintMinSessions = 2
)

// autonomousTurn 自主压缩轮判定：机器身份会话的首轮（history 空=输入机器生成，
// 尚无人类接入）。只压机器生成的输入轮——人类后续追答轮照常可被反问。
// IM 通道豁免（批次一百六十一追加）：im: 前缀虽属机器身份（通道编目），但其会话
// 首轮输入是**真人首问**（IM 入站平面=用户消息建会话，批次八十二/一百四十六），
// 人在线等回复、反问有应答方——不属于「无人应答」的自主面，照常反问。
func autonomousTurn(sess *model.Session, history string) bool {
	if sess == nil || strings.TrimSpace(history) != "" || !model.IsMachineCreator(sess.Creator) {
		return false
	}
	return !strings.HasPrefix(sess.Creator, model.CreatorIM)
}

// autoResolveClarify 消歧反问自动消解：按规则声明序取首个插拔可用分支直派（Options
// 由 intent.ClarifyOptions 产出，序即规则作者的概率表达；「*」兜底分支天然殿后）。反问前的
// 「问哪个」转为事后「选了哪个、候选还有谁」（trace 留痕全候选）；原「上下文不足 →
// 澄清」winner 节点降级，决策树恒一 winner。候选全被停用=保留反问（分派面引导话术
// 收口，会话完成而非挂起——比臆派一个不可用落点诚实）。
func (cl *Clarifier) autoResolveClarify(ctx context.Context, dec contract.Decision) contract.Decision {
	for _, opt := range dec.Options {
		if opt.Target == "" || !contract.ExpertEnabled(ctx, cl.Deps(), opt.Target) {
			continue
		}
		candidates := clarifyCandidateSummary(dec.Options)
		contract.DemoteClarifyWinners(&dec) // 澄清 winner 节点让位，树内恒一 winner
		priority := dec.Priority
		if reg := cl.Deps().Reg; reg != nil {
			if e, ok := reg.Routing().BySlug(opt.Target); ok && e.RoutePriority != "" {
				priority = e.RoutePriority
			}
		}
		dec.Priority = priority
		dec.Target = opt.Target
		dec.Action = ""
		dec.Question = ""
		dec.Clarify = ""
		dec.Options = nil
		delete(dec.Slots, contract.SlotAction) // 消歧反问的 action=clarify 槽位投影随消解撤除
		dec.Autonomy = AutonomyClarifyAuto
		dec.Reason = "自主入口压缩反问：机器身份会话无人应答澄清，自动取首选分支「" + opt.Label + "」派 " + opt.Target
		dec.Trace = append(dec.Trace, contract.TraceNode{Layer: "dispatch", Label: "自主压缩：澄清 → " + opt.Target,
			Hit: true, Winner: true, Target: opt.Target,
			Detail: "机器身份首轮压缩反问，候选[" + candidates + "]自动取首选（插拔可用）"})
		metrics.ObserveIntentClarify("auto_resolved")
		return dec
	}
	return dec
}

// clarifyCandidateSummary 候选清单摘要（进 trace detail，事后可审「当时还有什么可选」）。
func clarifyCandidateSummary(opts []contract.ClarifyOption) string {
	parts := make([]string, 0, len(opts))
	for _, o := range opts {
		parts = append(parts, o.Label)
	}
	return strings.Join(parts, "|")
}

// memoryHintFace 记忆先读路由提示面：同主机近期 succeeded 会话的粘性绑定按次数聚合
// （平票取最近——order 保持 updated_at 降序，先见者胜），达 min_sessions 下限且插拔
// 可用才接管。接管语义是「沿用经验」不是「改判」：Priority 随表目、Reason 写明统计
// 依据，原自答 winner 节点降级留痕。
func (cl *Clarifier) memoryHintFace(ctx context.Context, db *gorm.DB, sess *model.Session, dec contract.Decision) contract.Decision {
	host := strings.TrimSpace(sess.Host)
	if db == nil || host == "" {
		return dec
	}
	experts, err := repo.ListRecentHostExperts(ctx, db, host, sess.SessionID, memoryHintWindow)
	if err != nil {
		metrics.ObserveIntentMemoryHint("error")
		cl.Logf("session=%s 记忆先读查询失败（旁路）: %v", sess.SessionID, err)
		return dec
	}
	counts := map[string]int{}
	var order []string
	for _, raw := range experts {
		slug := strings.TrimSpace(raw)
		if slug == "" {
			continue
		}
		if _, seen := counts[slug]; !seen {
			order = append(order, slug)
		}
		counts[slug]++
	}
	min := cl.Deps().MemoryHintMinSessions
	if min <= 0 {
		min = defaultMemoryHintMinSessions
	}
	best, bestN := "", 0
	for _, slug := range order {
		if counts[slug] > bestN && contract.ExpertEnabled(ctx, cl.Deps(), slug) {
			best, bestN = slug, counts[slug]
		}
	}
	if best == "" || bestN < min {
		metrics.ObserveIntentMemoryHint("miss")
		return dec
	}
	contract.DemoteClarifyWinners(&dec) // 自答 winner 节点让位，树内恒一 winner
	dec.Target = best
	dec.Source = "memory_hint"
	dec.Autonomy = AutonomyMemoryHint
	if reg := cl.Deps().Reg; reg != nil {
		if e, ok := reg.Routing().BySlug(best); ok && e.RoutePriority != "" {
			dec.Priority = e.RoutePriority
		}
	}
	dec.Reason = fmt.Sprintf("记忆先读：主机 %s 近期 %d 次会话由 %s 处理，沿用经验路由", host, bestN, best)
	dec.Trace = append(dec.Trace, contract.TraceNode{Layer: "memory", Label: "记忆先读 → " + best,
		Hit: true, Winner: true, Target: best,
		Detail: fmt.Sprintf("主机 %s 窗口 %d 次中 %d 次绑定该专家（下限 %d）", host, len(experts), bestN, min)})
	metrics.ObserveIntentMemoryHint("hit")
	return dec
}

// guardMemoryHintApplicable 记忆先读准入：机器身份首轮 + 全链未命中（self/空）+ 非集群
// 锚点会话。人类会话不适用——概念题（什么是 X）落 self 是有意的引导语义，经验接管会把
// 概念问句劫持到历史专家；机器告警输入无概念题形态，self 即「告警没人管」。集群会话
// 不适用——目标是集群面（k8s-health 域），同 host 标签的主机历史经验会把集群问题劫持
// 到本机域专家（追加三深挖补防）。
func guardMemoryHintApplicable(sess *model.Session, history string, dec contract.Decision) bool {
	return autonomousTurn(sess, history) && dec.Action == "" &&
		(dec.Target == contract.TargetSelf || dec.Target == "") &&
		strings.TrimSpace(sess.Cluster) == ""
}
