// 意图决策链各层（自 intent.go 拆出）：硬规则层→消歧合并层→关键词/兜底尾段
// （ClassifyTail），层次次序即决策链次序（spec 见各函数注释）。
package intent

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	clarifykit "github.com/oagentkit/agent/clarify"
	"github.com/oagentkit/textx/textutil"
	"github.com/oekit/pkg/contextx"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

// classifyHard 硬规则层（决策链第 0 层）：处置/执行意图确定性命中（不咨询 LLM；否定守门：
// 「不要执行」不命中；非处置构式守门：处置词落在「怎么执行」「可执行文件」构式内部该处作废——
// 问句/名词性短语是询问/指称不是处置命令，同句真处置词不受牵连）。
// 词面外置 _shared/hard_rules.yaml；kill 类拉丁词走词边界判定（防 skill/killed 误命中）。
// ok=true 时 dec 为最终决策（Trace 由调用方装配，ClassifyTail 除外）。
func (r *IntentRouter) classifyHard(lower string, en func(string) bool, trace *[]TraceNode) (Decision, bool) {
	note := func(layer, label string, detail string) {
		*trace = append(*trace, TraceNode{Layer: layer, Label: label, Detail: detail})
	}
	for _, rule := range r.table.EffectiveHardRules() {
		maskedOnly := false
		hitCheck := func(kw string, boundary bool) bool {
			if !agents.KeywordHit(lower, kw) {
				return false // 词根本不在句中
			}
			maskedOnly = true // 词在句中，但可能全部落在排除构式内
			if boundary {
				return agents.KeywordHitBoundaryExcept(lower, kw, rule.Excludes)
			}
			return agents.KeywordHitExcept(lower, kw, rule.Excludes)
		}
		// 普通词与词边界词两轮扫描同构（仅 boundary 判定差异），收敛为一个闭包：
		// 词在句中且目标可用即返回命中词；目标被停用转 plugNote 留痕不命中。
		scan := func(kws []string, boundary bool) string {
			for _, kw := range kws {
				if !hitCheck(kw, boundary) {
					continue
				}
				if !en(rule.Target) {
					plugNote(trace, rule.Target)
					continue
				}
				return kw
			}
			return ""
		}
		hitOnce := scan(rule.Keywords, false)
		if hitOnce == "" {
			hitOnce = scan(rule.BoundaryKeywords, true)
		}
		if hitOnce != "" {
			*trace = append(*trace, TraceNode{Layer: "hard", Label: "硬规则「" + hitOnce + "」",
				Hit: true, Winner: true, Target: rule.Target, Detail: "处置/执行意图确定性命中（不咨询 LLM）"})
			return Decision{Priority: rule.Priority, Target: rule.Target, WantPlan: true,
				Slots:  Slots{SlotPlan: {Value: "true", Source: "keyword-hard", Evidence: hitOnce}},
				Reason: "硬规则命中「" + hitOnce + "」", Source: "keyword-hard"}, true
		}
		if maskedOnly {
			if excluded, ex := ruleExcluded(lower, rule); excluded {
				note("hard", "硬规则排除构式「"+ex+"」", "处置词仅出现在问句/名词性构式内，不触发执行链")
			}
		}
	}
	note("hard", "硬规则（执行/kill）", "无处置/执行意图词")
	return Decision{}, false
}

// classifyDisambigMerged 消歧匹配层（二阶，优先级最高）+ 同句方案意图合并。ok=true 时
// dec.Trace 已装配。
// longestDomainKeyword 输入显式命中的最长 route_keyword 复合短语所属条目
// （rune≥4，防单/双字泛词；lower 已归一）。多域同现时最长者胜（k8s集群诊断 > 检查健康）。
// 返回 ok=true 表示存在显式域词命中——消歧让位、仲裁不翻案（显式点名优先）。
func longestDomainKeyword(entries []*agents.RouteEntry, lower string, en func(string) bool) (string, string, bool) {
	bestKw, bestSlug := "", ""
	for _, e := range entries {
		if en != nil && !en(e.Slug) {
			continue
		}
		for _, kw := range e.RouteKeywords {
			if utf8.RuneCountInString(kw) < 4 || !strings.Contains(lower, strings.ToLower(kw)) {
				continue
			}
			if len([]rune(kw)) > len([]rune(bestKw)) {
				bestKw, bestSlug = kw, e.Slug
			}
		}
	}
	if bestKw == "" {
		return "", "", false
	}
	return bestSlug, bestKw, true
}

// explicitHitForSlug 输入是否显式命中指定条目的任一 route_keyword（≥2 字非单字域词；
// lower 已归一；en=启停视图）。与 longestDomainKeyword 同一命中判据，长度下限从 ≥4
// 放宽到 ≥2：2 字域词（脚本/日志/巡检）与更长词**等长相撞**时「最长者胜」的旧口径
// 会让显式点名保护漏护（批725 实弹：LLM conf=0.98 判 script-assistant 被无干域的
// 「日志」P2 翻案——「脚本」命中因短于地板进不了守卫）。守卫语义=决策对称：护的是
// 「LLM 所选条目被输入点名」这件事，不是特定条目。
func explicitHitForSlug(entries []*agents.RouteEntry, lower string, en func(string) bool, slug string) bool {
	for _, e := range entries {
		if e.Slug != slug || (en != nil && !en(e.Slug)) {
			continue
		}
		for _, kw := range e.RouteKeywords {
			if utf8.RuneCountInString(kw) < 2 || !strings.Contains(lower, strings.ToLower(kw)) {
				continue
			}
			return true
		}
	}
	return false
}

func (r *IntentRouter) classifyDisambigMerged(lower string, en func(string) bool,
	wpKw string, kwSlots Slots, trace *[]TraceNode) (Decision, bool) {
	if d, ok := r.classifyDisambig(lower, trace, en); ok {
		if wpKw != "" && d.Target != TargetSelf {
			d.Slots = Slots{SlotPlan: KeywordPlanSlot(wpKw)}
			d.WantPlan = true
			d.Reason += "；同句方案意图「" + wpKw + "」"
		}
		d.Trace = *trace
		return d, true
	}
	*trace = append(*trace, TraceNode{Layer: "disambig", Label: "消歧规则（审计/报错/检查/切换）",
		Detail: "无消歧关键词命中"})
	return Decision{}, false
}

// classifyP0Layer P0 红线守门层：安全域确定性命中，先于 LLM——LLM 把安全诉求判给低优先级
// 专家或概念自答时红线失守，红线域不赌语义面。仅 P0 提前；P1-P6 仍居 LLM 之后
// （LLM 面优先于词表层的既定拍板不变）。
func (r *IntentRouter) classifyP0Layer(lower string, en func(string) bool,
	kwSlots Slots, trace *[]TraceNode) (Decision, bool) {
	for _, e := range r.table.Entries() {
		if e.RoutePriority != "P0" {
			continue
		}
		if !en(e.Slug) {
			plugNote(trace, e.Slug)
			continue
		}
		for _, kw := range e.RouteKeywords {
			if agents.KeywordHit(lower, kw) {
				*trace = append(*trace, TraceNode{Layer: "p0", Label: "P0 红线词「" + kw + "」",
					Hit: true, Winner: true, Target: e.Slug,
					Detail: "安全域确定性守门（先于 LLM）→ " + e.Slug + PlanSuffix(kwSlots)})
				return Decision{Priority: e.RoutePriority, Target: e.Slug, WantPlan: kwSlots.PlanTrue(),
					Slots: kwSlots, Reason: "P0 红线词命中「" + kw + "」（确定性守门）", Source: "keyword"}, true
			}
		}
	}
	*trace = append(*trace, TraceNode{Layer: "p0", Label: "P0 红线词", Detail: "未命中，交 LLM 语义面"})
	return Decision{}, false
}

// ClassifyTail 选路尾段：LLM 语义面 → 优先级 P1→P6 关键词 → P6 兜底 → 降级自答。
// 全量链与粘性出域两条路径共用；history 只进 LLM 面（词表层必须只匹配本轮输入，
// 历史里的「执行」「检查」等词会把追问误判成处置/巡检意图）。llmTried：粘性分支已试过
// 追问轮选路面（F 项）时为真——**只用于跳过追问面本身**；追问面失败（解析失败/低置信/
// 端点抖动）不得连带跳过基础 LLM 面：一次失败就把整条请求降级为 P5 概念自答是错误放大
// （2026-12-04 prod-home 实弹：设置保存后追问面一次非 JSON 回复 ⇒ 明确「建文件」诉求被
// 答成概念引导；trace 还误标「未配置（确定性模式）」）。基础面候选是追问面子集，失败时
// 多付一次分类调用的代价远小于错误降级。
func (r *IntentRouter) ClassifyTail(ctx context.Context, input, lower string,
	en func(string) bool, kwSlots Slots, trace *[]TraceNode, llmTried bool, history ...string) Decision {
	note := func(layer, label string, detail string) {
		*trace = append(*trace, TraceNode{Layer: layer, Label: label, Detail: detail})
	}
	winT := func(layer, label, target, detail string) {
		*trace = append(*trace, TraceNode{Layer: layer, Label: label, Hit: true, Winner: true,
			Target: target, Detail: detail})
	}

	// 语义层（批次一百一十八 A 项）：embedding 近邻过线即路由，省一次 LLM 分类调用；
	// 未装配/不过线/失败静默旁路（层内自留痕），确定性词表与 LLM 面照常兜底。
	if d, ok := r.semanticRoute(ctx, lower, en, kwSlots, trace); ok {
		return d
	}

	// 追问轮编排器选路（F 项，非粘性路径）：候选=启用专家+链目录+concept，带全量历史。
	// 失败/低置信落回下方确定性词表层——与粘性路径同一回退语义。
	if !llmTried && r.chatModel != nil && len(history) > 0 {
		if d, done := r.classifyFollowupFace(ctx, input, lower, history[0], "", en, kwSlots, trace); done {
			return d
		}
	}

	// 选路输入（历史 + 本轮）：决策面与 LLM 面**同口径**拼装（同一份 llmFaceInput）。
	var hist string
	if len(history) > 0 {
		hist = history[0]
	}
	llmInput := llmFaceInput(hist, input)

	// 决策快路径（System One 协议决策模型）：**先问决策模型**，路由题置信度达标
	// 即采纳（省一次 LLM 分类调用）；不达标/端点故障/影子模式一律回落下面的
	// LLM 面——决策模型是加速件，不得阻断主链（fail-open）。
	//
	// 刻意**不**挂在「LLM 面存在」的分支里：决策模型不依赖 LLM（它自己就是分类器），
	// 挂在里面会让它随「没配 LLM」一起变成死代码（mock/确定性模式下静默失效，
	// 且 e2e 无法验证这条面）。现在：LLM 面在不在都先问决策模型。
	if d, ok := r.classifyDecisionFace(ctx, llmInput, lower, en, kwSlots, trace); ok {
		return d
	}

	// LLM 语义选路：agentkit Classify 自守门槛——低置信/未知名（含 none）/解析失败均返回
	// 错误，此处 err != nil 一律落确定性兜底路径。多轮时把对话历史带进选路上下文。
	// 注意**不**带 !llmTried：追问面尝试过但没给出决策（失败）时必须继续试基础面，
	// 否则单次分类失败直接降级 P5（见函数头注释的实弹）。
	if face := r.faceFor(ctx); face != nil && face.router != nil {
		lctx, cancel := context.WithTimeout(ctx, llmClassifyTimeout)
		dec, err := face.router.Classify(lctx, llmInput)
		cancel()
		if err == nil {
			if t, ok := face.byPath[dec.Route]; ok {
				// 方案槽位·LLM 面（同调用顺带提取）：关键词命中优先，词表静默时采纳 LLM 值。
				llmSlots := kwSlots
				if raw, has := dec.Slots[SlotPlan]; has {
					if s, ok2 := LLMPlanSlot(raw); ok2 {
						if _, filled := llmSlots[SlotPlan]; !filled {
							if llmSlots == nil {
								llmSlots = Slots{}
							}
							llmSlots[SlotPlan] = s
						}
					}
				}
				// 标准化槽位·LLM 面：值校验（维度须在词表全集、细分拉丁键）后随槽位走；
				// 词表命中时 AttachStandard 覆盖（词表治本）。仲裁翻案分支不带 LLM 槽
				//（与 plan 槽同语义：词表胜出时丢弃 LLM 面）。
				if raw, has := dec.Slots[SlotStandard]; has {
					if s, ok2 := llmStandardSlot(raw, r.stdDims()); ok2 {
						if _, filled := llmSlots[SlotStandard]; !filled {
							llmSlots = withSlot(llmSlots, SlotStandard, s)
						}
					}
				}
				// 目标类型槽位·LLM 面（意图驱动创建，target.go 消费）：枚举校验后随槽位走，
				// 无词表覆盖方（词面信号在 target.go 独立于槽位生效且优先）。
				if raw, has := dec.Slots[SlotTarget]; has {
					if s, ok2 := LLMTargetKindSlot(raw); ok2 {
						llmSlots = withSlot(llmSlots, SlotTarget, s)
					}
				}
				// 任务性质槽位·LLM 面（批次一百八十三 双轨）：词面构式命中时词面治本
				//（AssessNatureSlot 已在 kwSlots），LLM 只补词面抓不住的表述。
				if raw, has := dec.Slots[SlotTask]; has {
					if s, ok2 := LLMTaskSlot(raw); ok2 {
						if _, filled := llmSlots[SlotTask]; !filled {
							llmSlots = withSlot(llmSlots, SlotTask, s)
						}
					}
				}
				// 分歧仲裁收尾：LLM 胜出但词表也命中了**更高优先级**的目标时，词表胜——
				// 高优先级词（P1/P2 复合词、方案词）是更强的显式意图信号，LLM 偏向语义相近
				// 的描述型专家（实弹：负载曲线被 LLM 判进巡检兜底）。同级冲突仍信 LLM
				//（既定拍板：LLM 面优先于同级词表层），分歧全量留痕供复盘。
				if d, arbitrated := r.closeLLMWin(lower, en, trace, "llm", dec.Route, t.slug, t.priority,
					dec.Confidence, dec.Reason, false, llmSlots, kwSlots); arbitrated {
					return d
				}
				return Decision{Priority: t.priority, Target: t.slug, WantPlan: llmSlots.PlanTrue(),
					Slots:  llmSlots,
					Reason: fmt.Sprintf("llm 分类 conf=%.2f %s", dec.Confidence, dec.Reason), Source: "llm", Trace: *trace}
			}
			if dec.Route == "concept" {
				// 概念类同走仲裁：显式方案词/处置词在场时 P5 自答不合适（「给个修复方案」
				// 被 LLM 判成概念类 → 词表 P1/P2 仲裁翻案进故障链）。
				if d, arbitrated := r.closeLLMWin(lower, en, trace, "llm", "concept", TargetSelf, "P5",
					dec.Confidence, "概念类", false, nil, kwSlots); arbitrated {
					return d
				}
				return Decision{Priority: "P5", Target: TargetSelf,
					Reason: fmt.Sprintf("llm 概念类 conf=%.2f", dec.Confidence), Source: "llm", Trace: *trace}
			}
			note("llm", "LLM → "+dec.Route, "路由名未映射，落确定性词表层")
		} else {
			detail := "分类未过门槛/不可用，落确定性词表层"
			// 超时/失败可区分（实弹审计）：LLM 挂满 60s 降级与一次普通低置信在决策树上
			// 曾逐字节相同——超时是最需复盘的分支。
			if contextx.IsTimeout(err) {
				detail = fmt.Sprintf("LLM 分类超时（%s），落确定性词表层", llmClassifyTimeout)
			} else if err != nil {
				detail = "LLM 分类失败：" + textutil.TruncEllipsis(err.Error(), 120)
			}
			note("llm", "LLM 语义面", detail)
		}
	} else {
		// 只有面不可用才落这里（追问面失败已允许回落基础面）。区分两种成因：
		// 无模型=确定性部署（预期形态）；有模型但面/路由未就绪=装配异常（需排障）。
		detail := "未配置（确定性模式）"
		if r.chatModel != nil {
			detail = "LLM 面不可用（候选面/路由未就绪）"
		}
		note("llm", "LLM 语义面", detail)
	}

	// 显式域词优先（批次一百一十八，golden 回归集抓出的存量缺陷）：输入完整命中 rune≥4
	// 复合短语时，短语属主条目直接胜出——泛词（如 patrol 的 P1「健康」）不得劫持显式
	// 领域词（「k8s集群诊断:检查节点健康」曾落容器自检冒充集群）。与消歧短路、closeLLMWin
	// 域词短路一致性三处同语义（显式点名优先于优先级，2026-09-21 k8s 106 审计拍板）。
	// 三重守门：① 短语须过否定守门（「没有内存泄漏，就是告警多」的被否定短语不是显式
	// 点名）；② 故障链统筹位例外（faultChainSupremacy——同句含链词时链先接管，域专家由
	// 链内环节承载）；③ P0 不在此列——红线守门在先，能到这里说明其词未命中。
	if slug, kw, explicit := longestDomainKeyword(r.table.Entries(), lower, en); explicit &&
		agents.KeywordHit(lower, kw) && !r.faultChainSupremacy(lower, en, slug) {
		if e, ok := r.table.BySlug(slug); ok {
			winT("keyword", "「"+kw+"」→ "+e.Slug, e.Slug,
				"显式领域词（rune≥4）优先于泛词命中"+PlanSuffix(kwSlots))
			return Decision{Priority: e.RoutePriority, Target: e.Slug, WantPlan: kwSlots.PlanTrue(),
				Slots:  kwSlots,
				Reason: "显式领域词命中「" + kw + "」（" + e.RoutePriority + "，泛词让位）",
				Source: "keyword", Trace: *trace}
		}
	}

	// 评估/咨询诉求改派（批次一百八十三 双轨·通用轨）：强构式（能不能/可行性/评估族）
	// 且 LLM 面未给出有效路由（能到这说明走了确定性路径或 LLM 失败/低置信）——无确定性
	// 承接的开放评估问题改派通用顾问勘探，不再落降级自答。三个恒优先不放行：显式域词
	//（上一块已返回，域评估归域专家）、方案意图（want_plan 在场归故障链）、处置意图
	//（硬规则在更早层已返回）。weak 构式不在此接管——「怎么做」族交给词表与兜底。
	if r.GeneralistRoutable(en) && AssessStrong(kwSlots) {
		cue := kwSlots[SlotTask].Evidence
		winT("dispatch", "评估诉求 → "+TargetGeneralist, TargetGeneralist,
			"强评估构式「"+cue+"」且无确定性承接，改派通用顾问勘探（双轨对话决策）")
		return Decision{Priority: r.generalistPriority(), Target: TargetGeneralist,
			WantPlan: false, Slots: kwSlots,
			Reason: "评估/咨询构式「" + cue + "」命中且无确定性路由承接，改派通用顾问（只读勘探+评估报告）",
			Source: "keyword", Trace: *trace}
	}

	// ③ 优先级路由 P1→P6（P0 已守门）：与既有语义一致，先全表扫 route_keywords
	// 再全表扫 want_plan_keywords（词序不变，避免行为漂移；want_plan 命中即带方案意图）。
	// route 词命中时同步补带 want_plan 槽位（见 firstWantPlanHit）。
	for _, e := range r.table.Entries() {
		if e.RoutePriority == "P0" {
			continue
		}
		if !en(e.Slug) {
			plugNote(trace, e.Slug)
			continue
		}
		for _, kw := range e.RouteKeywords {
			if agents.KeywordHit(lower, kw) {
				winT("keyword", "「"+kw+"」→ "+e.Slug, e.Slug, "优先级 "+e.RoutePriority+PlanSuffix(kwSlots))
				return Decision{Priority: e.RoutePriority, Target: e.Slug, WantPlan: kwSlots.PlanTrue(),
					Slots:  kwSlots,
					Reason: "关键词命中「" + kw + "」（" + e.RoutePriority + "）", Source: "keyword", Trace: *trace}
			}
		}
	}
	for _, e := range r.table.Entries() {
		if e.RoutePriority == "P0" {
			continue
		}
		if !en(e.Slug) {
			plugNote(trace, e.Slug)
			continue
		}
		for _, kw := range e.WantPlanKeywords {
			if agents.KeywordHit(lower, kw) {
				winT("keyword", "方案词「"+kw+"」→ "+e.Slug, e.Slug, "优先级 "+e.RoutePriority+" 带方案意图")
				return Decision{Priority: e.RoutePriority, Target: e.Slug, WantPlan: true,
					Reason: "方案/处置意图命中「" + kw + "」（" + e.RoutePriority + "）", Source: "keyword", Trace: *trace}
			}
		}
	}
	note("keyword", "P1-P6 关键词", "未命中")

	// ④ P6 症状兜底：route_keywords 未中时按 symptoms 兜底（symptoms 允许泛词，
	// 全表按 P0→P6 顺序扫描；组名只进留痕文案）。
	for _, e := range r.table.Entries() {
		if e.RoutePriority != "P6" {
			continue
		}
		if !en(e.Slug) {
			plugNote(trace, e.Slug)
			continue
		}
		for _, s := range e.Symptoms {
			if agents.KeywordHit(lower, s) {
				winT("fallback", "症状「"+s+"」→ "+e.Slug, e.Slug, "组:"+e.RouteGroup+PlanSuffix(kwSlots))
				return Decision{Priority: "P6", Target: e.Slug, WantPlan: kwSlots.PlanTrue(),
					Slots:  kwSlots,
					Reason: "P6 兜底命中症状「" + s + "」（组:" + e.RouteGroup + "）", Source: "fallback", Trace: *trace}
			}
		}
	}
	note("fallback", "P6 症状兜底", "未命中")

	// 弱评估构式兜底改派（批次一百八十三 双轨·通用轨）：「怎么做」族方法咨询在词表
	// 全未命中时不落引导话术自答——有通用顾问时给真勘探（三路只读勘探+评估报告）。
	if r.GeneralistRoutable(en) && AssessAny(kwSlots) {
		cue := kwSlots[SlotTask].Evidence
		winT("dispatch", "方法咨询 → "+TargetGeneralist, TargetGeneralist,
			"评估构式「"+cue+"」命中且词表全未命中，改派通用顾问勘探")
		return Decision{Priority: r.generalistPriority(), Target: TargetGeneralist,
			WantPlan: false, Slots: kwSlots,
			Reason: "方法咨询「" + cue + "」且无词表承接，改派通用顾问（只读勘探+评估报告）",
			Source: "keyword", Trace: *trace}
	}

	// ⑤ 降级自答。
	winT("self", "降级自答（P5 概念类）", TargetSelf, "无任何规则命中，按概念类引导")
	return Decision{Priority: "P5", Target: TargetSelf, Reason: "无匹配规则，按概念类自答", Source: "keyword", Trace: *trace}
}

// employeeExplicitOverride 显式产品名 + 故障症状时，一线员工优先于深诊分析专家。
//
// 背景（金标准 r4 复现）：LLM 面对「Nginx 502 / Redis 慢 / MySQL 慢查询」常选
// *-analyst（desc 更像深诊），而期望是一线 *-employee。词表层其实已显式命中员工包
// 的产品词（Nginx/Redis/MySQL…），但 LLM 所选 analyst 自身也被点名，explicitHitForSlug
// 只保护「LLM 选中项不被他词翻案」，不会在两条显式命中之间选员工。
//
// 本规则是**窄口径**的显式点名平局裁决：
//   - 仅当 LLM 选中 *-analyst；
//   - 输入有故障/排障症状词（避免把架构/配置咨询从 analyst 抢走）；
//   - 输入显式命中某 *-employee 的 route_keywords/symptoms（rune≥4，含症状短语）；
//   - analyst 的 slug/关键词/描述里出现同一产品 token（cache-analyst 靠关键词含 redis 命中）。
//
// 命中即改派员工（Arbitrated 留痕），不改变 P0/硬规则/故障链统筹位的更早层序。
func (r *IntentRouter) employeeExplicitOverride(lower string, en func(string) bool, llmSlug string) (string, string, bool) {
	if !strings.HasSuffix(llmSlug, "-analyst") || !incidentCue(lower) {
		return "", "", false
	}
	bestSlug, bestKw, bestLen := "", "", 0
	for _, e := range r.table.Entries() {
		if e.RoutePriority == "P0" || !strings.HasSuffix(e.Slug, "-employee") || !en(e.Slug) {
			continue
		}
		// 症状短语也算显式产品信号（mysql 员工的 route_keywords 只有「MySQL DBA」，
		// 但 symptoms 有「mysql慢查询」「连接池打满」）。
		for _, kw := range append(append([]string{}, e.RouteKeywords...), e.Symptoms...) {
			if utf8.RuneCountInString(kw) < 4 || !agents.KeywordHit(lower, kw) {
				continue
			}
			if len([]rune(kw)) > bestLen {
				bestSlug, bestKw, bestLen = e.Slug, kw, len([]rune(kw))
			}
		}
	}
	if bestSlug == "" {
		// 产品 token 兜底（MySQL 主从延迟这类输入：员工词表只有「MySQL DBA」/症状短语，
		// 不覆盖裸产品名；输入里出现 ASCII 产品名本身就是显式点名）。只认 ≥4 字符的
		// 产品 token，跳过 sre/web/es 这类过短泛 token。
		for _, e := range r.table.Entries() {
			if e.RoutePriority == "P0" || !strings.HasSuffix(e.Slug, "-employee") || !en(e.Slug) {
				continue
			}
			token := productToken(e.Slug)
			if len([]rune(token)) < 4 || !strings.Contains(lower, token) {
				continue
			}
			if len([]rune(token)) > bestLen {
				bestSlug, bestKw, bestLen = e.Slug, token, len([]rune(token))
			}
		}
	}
	if bestSlug == "" {
		return "", "", false
	}
	// 故障链统筹位优先：同句含链泛词（告警/挂了/宕机…）时链先接管，域专家由链内
	// 环节承载——员工优先规则不得绕过这条既有的显式域词例外。
	if r.faultChainSupremacy(lower, en, bestSlug) {
		return "", "", false
	}
	token := productToken(bestSlug)
	if token == "" || !r.entryMentions(llmSlug, token) {
		return "", "", false
	}
	return bestSlug, bestKw, true
}

// incidentCue 故障/排障症状词（员工优先规则的窄闸）。
func incidentCue(lower string) bool {
	for _, w := range []string{"慢", "超时", "502", "504", "积压", "报错", "排查", "重启", "打满",
		"挂了", "不可用", "延迟", "卡顿", "失败", "爆", "崩", "异常", "定位", "抖动", "丢包"} {
		if strings.Contains(lower, w) {
			return true
		}
	}
	return false
}

// productToken 员工 slug 的产品 token（imports/mysql-dba-employee → mysql）。
func productToken(slug string) string {
	if i := strings.LastIndex(slug, "/"); i >= 0 {
		slug = slug[i+1:]
	}
	parts := strings.Split(strings.ToLower(slug), "-")
	if len(parts) == 0 {
		return ""
	}
	switch parts[0] {
	case "es", "esx":
		return "elasticsearch"
	default:
		return parts[0]
	}
}

// entryMentions analyst 条目是否属于同一产品家族（slug/关键词/描述任一含 token）。
func (r *IntentRouter) entryMentions(slug, token string) bool {
	e, ok := r.table.BySlug(slug)
	if !ok {
		return false
	}
	if strings.Contains(strings.ToLower(e.Slug), token) {
		return true
	}
	for _, kw := range append(append([]string{}, e.RouteKeywords...), e.Symptoms...) {
		if strings.Contains(strings.ToLower(kw), token) {
			return true
		}
	}
	return strings.Contains(strings.ToLower(e.RouteDesc), token)
}

// closeLLMWin LLM 胜出后的统一收尾：记录 LLM 节点、收集被抢跑词表命中留痕，并做
// 「严格更高优先级词表翻案」仲裁。arbitrated=false 时 LLM 节点为唯一 winner（d 零值，
// 调用方按原样返回 LLM 决策）；true 时 LLM 节点翻为被抢跑（winner=false），词表胜出
// 节点恰一个 winner，d 为仲裁决策——保证决策树 winner 恰一个的渲染契约。
func (r *IntentRouter) closeLLMWin(lower string, en func(string) bool, trace *[]TraceNode, layer string,
	route, slug, prio string, conf float64, reason string, sticky bool, llmSlots, kwSlots Slots) (Decision, bool) {
	// layer 是**语义面来源**（"llm" / "decision"）：留痕必须能区分"谁选的路"——
	// 决策树里把决策模型的判定写成 LLM 是谎报（复盘会照着错的归因走）。
	winner := "LLM"
	if layer != "llm" {
		winner = "决策面"
	}
	// 员工优先平局裁决：LLM 选中深诊 analyst，但输入显式点名了同产品的一线员工且带
	// 故障症状——改派员工。放在所有词表仲裁之前：这是「两条显式命中之间」的选择，
	// 不是优先级比较；P0/硬规则/故障链统筹位已在更早层序处理。
	if emp, kw, ok := r.employeeExplicitOverride(lower, en, slug); ok {
		empPrio := "P6"
		if e, ok2 := r.table.BySlug(emp); ok2 {
			empPrio = e.RoutePriority
		}
		*trace = append(*trace, TraceNode{Layer: "keyword", Label: "员工优先「" + kw + "」→ " + emp,
			Hit: true, Winner: true, Target: emp,
			Detail: "显式产品名+故障症状：一线员工优先于深诊分析专家（" + winner + " 选了 " + slug + "）"})
		return Decision{Priority: empPrio, Target: emp, WantPlan: kwSlots.PlanTrue(), Slots: kwSlots,
			Arbitrated: true,
			Reason:     fmt.Sprintf("员工优先：输入显式点名「%s」且带故障症状，LLM 选中的深诊专家 %s 同产品——改派一线员工 %s", kw, slug, emp),
			Source:     "keyword", Trace: *trace}, true
	}
	sups := r.suppressedKeywordHits(lower, en)
	// 域词短路一致性（P0 配套）：LLM 命中的条目被输入显式点名（route_keyword **任一**
	// 命中，≥2 字非单字域词也算）时，其他域词（route_keyword 类命中）不得仲裁翻案——
	// 显式点名优先于优先级（k8s 集群诊断 不被「检查健康」P1 压制）。扩面（批725 实弹）：
	// 旧口径只认 ≥4 字最长命中，2 字域词（脚本/日志）等长相撞时「写脚本统计 nginx
	// 日志」LLM conf=0.98 判对 script-assistant 被无干域的「日志」P2 翻案。
	// 两处豁免纪律：①**方案词（want_plan）不豁免**——方案词是行动意图（P1），域点名
	// 是域归属，行动意图优先级更高不被失权（TestClassifyPlanSlotKeywordOverLLM 既有
	// 钉：磁盘满+修复方案仍翻 P6 专家判进方案链）；②≥4 字复合词的消歧让位口径照旧由
	// longestDomainKeyword 服务（ClassifyTail 显式点名让位面）。
	if explicitHitForSlug(r.table.Entries(), lower, en, slug) {
		sups = keepPlanHits(sups)
	}
	// 咨询句式守卫（批次三百三十五）：文档/咨询构式在场（「官方文档…步骤…出处链接」）
	// 时 rune<4 短泛词失仲裁权——要文档的问题不再被动作泛词（「扩容」）劫进故障链；
	// rune≥4 复合词（「修复方案」）显式点名哲学不变照旧仲裁，无构式行为零变化
	//（「顺便做个全面体检」追问轮翻案不受影响）。
	if cue, ok := docSeekingCue(lower); ok {
		sups = muteShortHits(sups, trace, "咨询句式守卫",
			"文档/咨询构式「"+cue+"」在场，短泛词 ")
	}
	// 追问延续守卫（批次三百三十八追加一）：粘性追问面（sticky=classifyFollowupFace
	// 全路由）且疑问/分析延续构式在场时，rune<4 短泛词失仲裁权——话题内诊断措辞
	//（异常/原因/故障）不得翻掉带全量历史的 LLM 判定并改绑锚点（实弹双发：
	// sess-1013-d58e4c6v LLM stay 0.88 被「异常」P1 翻进 fault-diagnosis；复测轮
	// LLM k8s-health 0.95 同词再翻——守卫只护 stay 分支不够，LLM 转派判定同样是
	// 高信息量判定）。rune≥4 复合词仲裁权保留（显式点名哲学不变），无延续构式的
	// 任务诉求句（「顺便做个全面体检」既有黄金）零变化；非粘性 ClassifyTail 路径
	//（首轮/出域后全量链）不受影响——那里短词仲裁是正常域竞争。
	if sticky {
		if cue, ok := stayContinuationCue(lower); ok {
			sups = muteShortHits(sups, trace, "追问延续守卫",
				"粘性追问+延续构式「"+cue+"」在场，短泛词 ")
		}
	}
	best := arbitrate(sups, prio)
	llmDetail := fmt.Sprintf("conf=%.2f %s%s", conf, reason, PlanSuffix(llmSlots))
	llmTarget := slug
	if route == "concept" {
		llmTarget = TargetSelf
	}
	if best == nil {
		*trace = append(*trace, TraceNode{Layer: layer, Label: winner + " → " + route, Hit: true, Winner: true,
			Target: llmTarget, Detail: llmDetail})
		for _, s := range sups {
			*trace = append(*trace, TraceNode{Layer: "keyword", Label: "「" + s.kw + "」→ " + s.slug,
				Hit: true, Target: s.slug, Detail: "被 " + winner + " 抢跑（" + s.prio + "）"})
		}
		return Decision{}, false
	}
	*trace = append(*trace, TraceNode{Layer: layer, Label: winner + " → " + route, Hit: true, Target: llmTarget,
		Detail: llmDetail + "；被词表仲裁推翻"})
	for _, s := range sups {
		if s.slug == best.slug && s.kw == best.kw {
			continue // 仲裁胜出者单独记 winner 节点，不重复记抢跑
		}
		*trace = append(*trace, TraceNode{Layer: "keyword", Label: "「" + s.kw + "」→ " + s.slug,
			Hit: true, Target: s.slug, Detail: "被 " + winner + " 抢跑（" + s.prio + "）"})
	}
	*trace = append(*trace, TraceNode{Layer: "keyword", Label: "「" + best.kw + "」→ " + best.slug,
		Hit: true, Winner: true, Target: best.slug,
		Detail: "词表仲裁 " + best.prio + " 胜过 LLM " + prio})
	return Decision{Priority: best.prio, Target: best.slug, WantPlan: kwSlots.PlanTrue(),
		Slots:      kwSlots,
		Arbitrated: true,
		Reason: fmt.Sprintf("词表仲裁：「%s」命中 %s（%s），优先级高于 LLM 分类（conf=%.2f）",
			best.kw, best.slug, best.prio, conf),
		Source: "keyword", Trace: *trace}, true
}

// muteShortHits rune<4 短泛词失仲裁权的共享内核（批337 咨询句式守卫/批338追加一
// 追问延续守卫同款判定）：复合词命中原样保留，被失权的短词命中落决策树留痕。
func muteShortHits(sups []suppressedHit, trace *[]TraceNode, label, detailPrefix string) []suppressedHit {
	kept := make([]suppressedHit, 0, len(sups))
	var muted []string
	for _, h := range sups {
		if utf8.RuneCountInString(h.kw) >= 4 {
			kept = append(kept, h)
		} else {
			muted = append(muted, "「"+h.kw+"」→"+h.slug)
		}
	}
	if len(muted) > 0 {
		*trace = append(*trace, TraceNode{Layer: "keyword", Label: label,
			Detail: detailPrefix + strings.Join(muted, "、") + "（rune<4）失仲裁权"})
	}
	return kept
}

// 概念题构式（conceptQuestion 用）：锚定首尾——问句主体之外不得有诉求尾巴
// （「什么是负载高？帮我排查」不构成概念题）。
var (
	conceptQPrefixRe = regexp.MustCompile(`^(什么是|何为|介绍一下|讲讲|简述)[\p{Han}A-Za-z0-9._ -]{1,24}[?？!！。]?$`)
	conceptQSuffixRe = regexp.MustCompile(`^[\p{Han}A-Za-z0-9._ -]{2,16}(是什么意思|是什么)[?？]?$`)
)

// ConceptQTailExclude 问句主体含这些词=诊断/追问/方案诉求，不是概念题
// （「CPU 飙高的原因是什么」「介绍下排查步骤」）。逐一 contains，量小不值得词表化。
var ConceptQTailExclude = []string{"原因", "问题", "情况", "流程", "步骤", "区别", "影响", "风险",
	"如何", "怎么", "为什么", "哪些", "哪个", "方法", "方案", "建议", "排查", "诊断", "修复", "执行"}

// RepairCues 修复意图词族（批次一百五十，粘性逃逸接力判据）：诊断会话后续轮的高置信
// 修复诉求动词——仅在「上轮已有诊断结论（final_report 非空）+ 非首轮」前置闸下生效，
// 诊断中段/首轮的「修复」字样不触发（误伤面收窄到续轮明确动词）。
var RepairCues = []string{"修复", "修一下", "修好", "解决掉", "处理掉", "恢复它", "执行方案", "按方案处理", "整改"}

// HasRepairCue 修复意图词族命中判定（contains 即可：词族本身高置信，宁可用 wording
// 明确的短清单也不做模糊匹配）。
func HasRepairCue(lower string) bool {
	for _, cue := range RepairCues {
		if strings.Contains(lower, cue) {
			return true
		}
	}
	return false
}

// conceptQuestion 纯概念发问判定（概念题守卫，ClassifyAll 非粘性路径 P0 后调用）。
// 构式 + 主体排除词双闸，误拦代价是概念题落自答而非专家，宁可放过不可错杀。
func conceptQuestion(lower string) bool {
	if !conceptQPrefixRe.MatchString(lower) && !conceptQSuffixRe.MatchString(lower) {
		return false
	}
	for _, w := range ConceptQTailExclude {
		if strings.Contains(lower, w) {
			return false
		}
	}
	return true
}

// faultChainSupremacy 故障链统筹位（显式域词优先的例外，批次一百一十八）：故障链是
// 事件统筹入口（采集→分析→方案→审批），同句同时出现显式域词与链泛词（告警/挂了/宕机…）
// 时链先接管——域专家诉求由链内环节承载（「内存泄漏没清干净，系统一直告警」归故障链，
// 不是钻进内存域）。仅当显式词属主不是链本身时生效（链自己的显式短语走属主胜出）。
func (r *IntentRouter) faultChainSupremacy(lower string, en func(string) bool, explicitSlug string) bool {
	if explicitSlug == TargetFault {
		return false
	}
	e, ok := r.table.BySlug(TargetFault)
	if !ok || (en != nil && !en(TargetFault)) {
		return false
	}
	for _, kw := range e.RouteKeywords {
		if agents.KeywordHit(lower, kw) {
			return true
		}
	}
	return false
}

// HasExplicitRouteWord 输入命中任一已启用条目的 route_keywords（P0 红线词在更早层已接管，
// 不参与此判定）。供标准化反问做显式指令守卫：用户点名了某工作流/域（如「巡检」）时，
// 模糊词只是产出对象（「输出负载结论」）而非求助症状，反问会对抗明确指令。
func (r *IntentRouter) HasExplicitRouteWord(ctx context.Context, lower string) bool {
	en := r.scopedEnabled(ctx)
	for _, e := range r.table.Entries() {
		if e.RoutePriority == "P0" || !en(e.Slug) {
			continue
		}
		for _, kw := range e.RouteKeywords {
			if agents.KeywordHit(lower, kw) {
				return true
			}
		}
	}
	return false
}

// suppressedHit 词表层被 LLM 抢跑的命中（分歧仲裁与留痕的数据载体）。plan=true 标记
// want_plan 词（行动意图；批725 显式点名守卫扩面后只清 route_keyword 类命中——方案
// 词 P1 行动意图不被域点名失权）。
type suppressedHit struct {
	kw, slug, prio string
	plan           bool
}

// keepPlanHits 守卫扩面后的豁免过滤：只留 want_plan 类命中（行动意图不被域点名失权）。
func keepPlanHits(sups []suppressedHit) []suppressedHit {
	var kept []suppressedHit
	for _, s := range sups {
		if s.plan {
			kept = append(kept, s)
		}
	}
	return kept
}

// ruleExcluded 输入含本条硬规则的任一非处置构式即 true（ex 携带首个命中的构式）。
// 仅作决策树留痕用——命中判定以 KeywordHitExcept 的位置感知结果为准。
func ruleExcluded(lower string, rule keywordRule) (excluded bool, ex string) {
	for _, e := range rule.Excludes {
		if agents.KeywordHit(lower, e) {
			return true, e
		}
	}
	return false, ""
}

// suppressedKeywordHits LLM 胜出后的词表命中全量收集（route_keywords + want_plan_keywords，
// 跳过 P0——守门在 LLM 之前；插拔被禁条目不可作仲裁落点，直接排除）。
func (r *IntentRouter) suppressedKeywordHits(lower string, en func(string) bool) []suppressedHit {
	var hits []suppressedHit
	for _, e := range r.table.Entries() {
		if e.RoutePriority == "P0" || !en(e.Slug) {
			continue
		}
		for _, kw := range e.RouteKeywords {
			if agents.KeywordHit(lower, kw) {
				hits = append(hits, suppressedHit{kw: kw, slug: e.Slug, prio: e.RoutePriority})
			}
		}
		for _, kw := range e.WantPlanKeywords {
			if agents.KeywordHit(lower, kw) {
				hits = append(hits, suppressedHit{kw: kw, slug: e.Slug, prio: e.RoutePriority, plan: true})
			}
		}
	}
	return hits
}

// arbitrate 分歧仲裁：被抢跑词表命中里挑严格更高优先级（rank 更小）者；同级/更低不翻
// LLM 决策。多个高优先级命中按登记序取首个（与词表扫层语义一致）。
func arbitrate(sups []suppressedHit, llmPriority string) *suppressedHit {
	llmRank, ok := agents.PriorityRank(llmPriority)
	if !ok {
		return nil
	}
	var best *suppressedHit
	for i := range sups {
		rank, ok := agents.PriorityRank(sups[i].prio)
		if !ok || rank >= llmRank {
			continue
		}
		if best == nil || rank < agentPriorityRank(best.prio) {
			best = &sups[i]
		}
	}
	return best
}

// agentPriorityRank 包内优先级权重便捷封装。
func agentPriorityRank(p string) int {
	r, _ := agents.PriorityRank(p)
	return r
}

// ResolveClarify 澄清回答的确定性衔接（clarify 有状态化）：按上一轮反问的消歧关键词取
// 规则，跳过 clarify 分支（"*" 兜底反问不是可选答案），逐支与回答做 context 匹配，命中
// 即返回目标。回答含序数指代（「第一个」「第2个」）时按分支序号直取——序号顺序与反问
// 选项（Decision.Options，即 YAML 分支序）一致。回答不含任何分支上下文/序数 → false
// （调用方清掉挂起态走正常分类——用户可能已换话题）。此前这类回答全靠 LLM+history 兜，
// 确定性模式下直接降级自答。
func (r *IntentRouter) ResolveClarify(keyword, answer string) (slug, priority string, ok bool) {
	lower := strings.ToLower(answer)
	for _, rule := range r.table.DisambigRules() {
		if rule.Keyword != keyword {
			continue
		}
		// 可选分支（跳过 clarify 兜底反问）——序数解析与 context 匹配共用同一视图。
		var branches []DisambigBranch
		for _, c := range rule.Rules {
			if c.Action == "clarify" {
				continue
			}
			branches = append(branches, DisambigBranch{Context: c.Context, Target: c.Target})
		}
		if n, ok := clarifykit.OrdinalIndex(lower); ok {
			if n >= 1 && n <= len(branches) {
				c := branches[n-1]
				prio := "-"
				if e, ok2 := r.table.BySlug(c.Target); ok2 {
					prio = e.RoutePriority
				}
				return c.Target, prio, true
			}
			return "", "", false // 序号越界（「第五个」但只有两支）：放弃衔接
		}
		for _, c := range branches {
			if matchContext(lower, c.Context) {
				prio := "-"
				if e, ok2 := r.table.BySlug(c.Target); ok2 {
					prio = e.RoutePriority
				}
				return c.Target, prio, true
			}
		}
		return "", "", false
	}
	return "", "", false // 未知关键词（路由表已变更）：放弃衔接
}

// DisambigBranch 澄清衔接的可选分支视图（ResolveClarify 内部用）。
type DisambigBranch struct {
	Context []string
	Target  string
}

// ordinalIndex 解析回答里的序数指代——已沉淀 agentkit/clarify（v0.9.7，消歧衔接与
// 标准化反问两处消费者合一），本文件经 clarifykit.OrdinalIndex 调用。

// classifyDisambig 消歧层：命中 keyword 后按 rules 顺序取 context 交集非空者；
// "*" 兜底；action=clarify 时返回澄清决策。分支经过与命中留痕进 trace。
func (r *IntentRouter) classifyDisambig(lower string, trace *[]TraceNode, en func(string) bool) (Decision, bool) {
	if en == nil {
		en = func(string) bool { return true }
	}
	for _, rule := range r.table.DisambigRules() {
		if !agents.KeywordHit(lower, rule.Keyword) {
			continue
		}
		*trace = append(*trace, TraceNode{Layer: "disambig", Label: "消歧「" + rule.Keyword + "」",
			Hit: true, Detail: "命中消歧关键词，按上下文分流"})
		for _, c := range rule.Rules {
			if !matchContext(lower, c.Context) {
				continue
			}
			if c.Action == "clarify" {
				*trace = append(*trace, TraceNode{Layer: "disambig", Label: "上下文不足 → 澄清",
					Hit: true, Winner: true, Detail: c.Note})
				return Decision{Priority: "P5", Target: TargetSelf, Action: "clarify", Question: c.Note,
					Clarify: rule.Keyword,
					Options: ClarifyOptions(rule),
					Slots:   Slots{SlotAction: {Value: "clarify", Source: "disambig", Evidence: rule.Keyword}},
					Reason:  "消歧「" + rule.Keyword + "」无法判定：" + c.Note, Source: "disambig"}, true
			}
			// 插拔闸门：target 被禁 → 跳过该分支（落 "*" 兜底或下一规则），spec §4 闸门 2。
			if !en(c.Target) {
				*trace = append(*trace, TraceNode{Layer: "plug", Label: "插拔闸门（消歧分支）",
					Detail: c.Target + " 已停用，跳过本分支"})
				continue
			}
			priority := "-"
			if e, ok := r.table.BySlug(c.Target); ok {
				priority = e.RoutePriority
			}
			*trace = append(*trace, TraceNode{Layer: "disambig", Label: "「" + rule.Keyword + "」→ " + c.Target,
				Hit: true, Winner: true, Target: c.Target, Detail: c.Note})
			return Decision{Priority: priority, Target: c.Target,
				Reason: "消歧命中「" + rule.Keyword + "」（" + c.Note + "）", Source: "disambig"}, true
		}
	}
	return Decision{}, false
}

// matchContext context 与输入取交集非空即命中；"*" 为兜底；逐词走 KeywordHit（含否定守门）。
func matchContext(lower string, context []string) bool {
	if len(context) == 1 && context[0] == "*" {
		return true
	}
	for _, w := range context {
		if agents.KeywordHit(lower, w) {
			return true
		}
	}
	return false
}

// ClarifyOptions 消歧规则的可枚举选项（跳过 clarify 兜底分支）：Label 取分支 note
// （YAML 人工撰写的短语，如「安全审计」，本身含分支上下文词——作为回答可直接被
// ResolveClarify 的 context 交集匹配），确保回答可枚举、前端可出快捷应答按钮。
func ClarifyOptions(rule agents.DisambigRule) []ClarifyOption {
	var opts []ClarifyOption
	for _, c := range rule.Rules {
		if c.Action == "clarify" || c.Target == "" {
			continue
		}
		label := c.Note
		if label == "" {
			label = c.Target
		}
		opts = append(opts, ClarifyOption{Label: label, Target: c.Target})
	}
	return opts
}

// ChainPinnedEscape 链会话追问出域判定（2026-09-28 拍板方案 B）：概念题（conceptQuestion
// 构式）或显式路由词命中 → 逃逸链直派落全量决策链；其余追问保持链语义（重跑整链）。
func ChainPinnedEscape(lower string, hasRouteWord bool) bool {
	return conceptQuestion(lower) || hasRouteWord
}
