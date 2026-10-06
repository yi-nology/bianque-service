// 输入标准化层（spec 2026-09-14-input-standardization）：口语→标准症状术语归一。
// 三条不变式：原始输入永不改写（归一是补充段不是替换）；词表治本、LLM 只补齐且不可推翻；
// 归一与路由解耦（不改变路由目标，只影响下游注入、反问与留痕）。
// 载体 = standard_symptom 槽位（Slots[SlotStandard]，值 "dimension[:refined]"，
// Evidence=命中词条 word）——与 plan 槽同构：词表面优先，LLM 同调用顺带提取，意图卡直渲。
package scheduler

import (
	"regexp"
	"strings"

	clarifykit "git.enjoye.top/enjoydream/agentkit/clarify"
	routerkit "git.enjoye.top/enjoydream/agentkit/router"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

// pending_clarify 前缀标记：标准化反问的挂起/已消解态（复用 bq_session.pending_clarify 列，
// 无前缀 = 既有消歧关键词，向后兼容）。
const (
	termAskPrefix  = "@term:" // 值="词条|原路由|wantPlan"：已反问待消解（携带被中断的原决策点）
	termDonePrefix = "@done:" // 值=词条 word：已反问已消解，输入仍命中同词条期间持续抑制（防隔轮追问循环），不再命中即解除
)

// refinedRe LLM 细分维度合法性（拉丁键）；中文细分走 clarify 消解路径不经此处。
var refinedRe = regexp.MustCompile(`^[a-z0-9_]{1,32}$`)

// normalizeTerms 词表面归一：遍历 term_map（声明序，specific 在前），首个命中词条即胜出。
// 前置否定由 KeywordHit 守门（「不要看负载」不命中）；后置否定（「负载不高」「磁盘不满」）
// 由 KeywordPostNegated 守门（agentkit/router v0.9.6，沉自本层）——归一的误产出代价是
// 给专家一段反向提示，宁可错过。
func normalizeTerms(tbl *agents.RoutingTable, lower string) (Slot, bool) {
	if tbl == nil {
		return Slot{}, false
	}
	for _, e := range tbl.TermMap {
		w := strings.ToLower(e.Word)
		if !agents.KeywordHit(lower, w) || routerkit.KeywordPostNegated(lower, w) {
			continue
		}
		return Slot{Value: e.Dimension, Source: "rule", Evidence: e.Word}, true
	}
	return Slot{}, false
}

// llmStandardSlot LLM 面 standard_symptom 槽位校验：值格式 "dimension[:refined]"，
// 维度必须在词表全集内（否则视为模型幻觉丢弃）；细分须为非空拉丁键（中文细分走 clarify）。
func llmStandardSlot(raw string, dims map[string]bool) (Slot, bool) {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "" {
		return Slot{}, false
	}
	dim, refined := v, ""
	hasRefined := false
	if i := strings.Index(v, ":"); i >= 0 {
		dim, refined, hasRefined = v[:i], v[i+1:], true
	}
	if !dims[dim] {
		return Slot{}, false
	}
	if hasRefined && !refinedRe.MatchString(refined) {
		return Slot{}, false
	}
	return Slot{Value: v, Source: "llm", Evidence: dim}, true
}

// termEntryByWord 按词条 word 回查 term_map（反问模板与注入段术语的取数入口）。
func termEntryByWord(tbl *agents.RoutingTable, word string) (*agents.TermEntry, bool) {
	if tbl == nil {
		return nil, false
	}
	for i := range tbl.TermMap {
		if tbl.TermMap[i].Word == word {
			return &tbl.TermMap[i], true
		}
	}
	return nil, false
}

// standardNote 渲染 flowInput 注入段；无槽位返回 ""（调用方不注入，flowInput 与现状
// 逐字节一致）。术语取数：rule/clarify 按命中词条；llm 按维度聚合词条并集。
func standardNote(tbl *agents.RoutingTable, slots Slots) string {
	st, ok := slots[SlotStandard]
	if !ok || st.Value == "" {
		return ""
	}
	dim, refined := st.Value, ""
	if i := strings.Index(st.Value, ":"); i >= 0 {
		dim, refined = st.Value[:i], st.Value[i+1:]
	}
	var src string
	var terms []string
	switch st.Source {
	case "llm":
		src = "语义推断"
		seen := map[string]bool{}
		if tbl != nil {
			for _, e := range tbl.TermMap {
				if e.Dimension != dim {
					continue
				}
				for _, t := range e.Terms {
					if !seen[t] {
						seen[t] = true
						terms = append(terms, t)
					}
				}
			}
		}
	case "clarify":
		src = "用户澄清"
		if e, ok := termEntryByWord(tbl, st.Evidence); ok {
			terms = e.Terms
		}
	default:
		src = "词表命中「" + st.Evidence + "」"
		if e, ok := termEntryByWord(tbl, st.Evidence); ok {
			terms = e.Terms
		}
	}
	var b strings.Builder
	b.WriteString("【症状标准化】（系统补充，仅供分析参考，以用户原始表述为准）\n维度: ")
	b.WriteString(dim)
	b.WriteString("（来源: ")
	b.WriteString(src)
	b.WriteString("）")
	if len(terms) > 0 {
		b.WriteString("\n标准术语: ")
		b.WriteString(strings.Join(terms, "、"))
	}
	if refined != "" {
		b.WriteString("\n细分: ")
		b.WriteString(refined)
	}
	return b.String()
}

// resolveTermAnswer 标准化反问的回答消解——消解核心（序数指代→选项词包含→逃生兜底
// 前缀命中）已沉淀 agentkit/clarify（v0.9.7），此处处理 nil 词条/无模板并维持原签名。
// 否定守门（实弹审计 Critical）：消解核心是纯包含匹配，「不是CPU，是内存」会被声明序
// 先命中的 CPU 误消解并锁定错误结论——命中选项词前窗内出现否定线索即按被否定排除，
// 否定语境下的逃生兜底同样不消解；不消解=清挂起交给正常分类（换话题语义）。
func resolveTermAnswer(e *agents.TermEntry, answer string) (refined string, fallback bool, ok bool) {
	if e == nil || e.Clarify == nil {
		return "", false, false
	}
	refined, fallback, ok = clarifykit.ResolveAnswer(e.Clarify.Options, e.Clarify.Fallback, answer)
	if !ok {
		return "", false, false
	}
	if fallback {
		for _, c := range negCues {
			if strings.Contains(answer, c) {
				return "", false, false
			}
		}
		return refined, true, true
	}
	if optionNegated(refined, answer) {
		return "", false, false
	}
	return refined, false, true
}

// negCues 反问消解的否定线索（答案中命中选项词的前窗内出现即按被否定排除）。
var negCues = []string{"不是", "并非", "没有", "排除", "去掉", "别提", "不要"}

// optionNegated 选项词在答案中有出现且**全部出现都被否定**时返回 true（序数指代等
// 字面未出现=无从判定否定，视为有效候选；「内存，不是 CPU」中 CPU 被否定但内存未否定）。
func optionNegated(option, answer string) bool {
	a := strings.ToLower(answer)
	o := strings.ToLower(option)
	if o == "" {
		return false
	}
	occurrences := 0
	for i := 0; i+len(o) <= len(a); i++ {
		if a[i:i+len(o)] != o {
			continue
		}
		occurrences++
		lo := i - 12
		if lo < 0 {
			lo = 0
		}
		prefix := a[lo:i]
		negated := false
		for _, c := range negCues {
			if strings.Contains(prefix, c) {
				negated = true
				break
			}
		}
		if !negated {
			return false // 存在未否定出现：有效候选
		}
	}
	return false // 字面未出现：无从判定否定（序数指代等间接引用）
}

// standardRefined 取槽位值中的细分段（无冒号 = 空）。
func standardRefined(value string) string {
	if i := strings.Index(value, ":"); i >= 0 {
		return value[i+1:]
	}
	return ""
}

// annotateRefinedSlot 反问消解后的槽位回填：回答未自带归一槽位（更具体的口语词命中词表）
// 时，按被问词条 + 消解结果补 clarify 槽位——维度沿用被问词条，细分来自选项词。
func annotateRefinedSlot(dec *Decision, e *agents.TermEntry, refined string) {
	if _, ok := dec.Slots[SlotStandard]; ok {
		return
	}
	v := e.Dimension
	if refined != "" {
		v += ":" + refined
	}
	dec.Slots = withSlot(dec.Slots, SlotStandard, Slot{Value: v, Source: "clarify", Evidence: e.Word})
}

// maybeTermClarify 标准化反问触发（spec §5 克制条件全满足才问）：词表槽位、非 LLM 面、
// 未细分、词条声明 vague 且有模板、suppress 未抑制同词（仅抑制同词——一刀切会吞掉同轮
// 其他 vague 词条的反问资格，与下方持续判定语义不一致，实弹审计发现）、路由走向决策点
// （故障诊断链或方案意图）、且无显式工作流指令（路由词在场说明模糊词是产出对象而非求助
// 症状）。命中则把 dec 原地改写为 clarify 决策（下一轮 @term: 前缀确定性衔接），返回
// true。巡检/查询/概念类不问——全量扫本身就是答案。挂起态由调用方写 pending_clarify。
// auto（批次一百六十一 自主压缩交互）：机器身份会话首轮跳过反问——模糊维度不做臆测
// 细分（细分错了专家侧无从纠偏），以现有信息随链下发（standardNote 照常注入），专家侧
// 全量排查兜底；Autonomy 标记留痕供复盘。
func (s *Scheduler) maybeTermClarify(dec *Decision, suppress, lower string, auto bool) bool {
	if dec == nil || dec.Action != "" {
		return false
	}
	st, ok := dec.Slots[SlotStandard]
	if !ok || st.Source != "rule" || standardRefined(st.Value) != "" {
		return false
	}
	// 抑制仅作用于同词（实弹审计）：一刀切会让 @done 态那一轮内其他 vague 词条的反问
	// 资格也被吞掉，与持续判定「未抑制同词」的语义不一致。
	if suppress == st.Evidence {
		return false
	}
	e, ok := termEntryByWord(s.d().Reg.Routing(), st.Evidence)
	if !ok || !e.Vague || e.Clarify == nil {
		return false
	}
	if dec.Target != TargetFault && !dec.WantPlan {
		return false
	}
	if s.d().Intent != nil && s.d().Intent.HasExplicitRouteWord(lower) {
		return false
	}
	// 自主压缩（批次一百六十一追加三 勘误）：反问资格全部成立才标记跳过——资格不成立
	// 时本无反问可言，提前打标会让每台机器会话首轮都亮「跳过反问」徽标（标记膨胀=
	// 观测面污染，深挖自审实锤；标记语义=「反事实反问存在且被压缩」）。
	if auto {
		dec.Autonomy = AutonomyTermSkipped
		return false
	}
	opts := make([]ClarifyOption, 0, len(e.Clarify.Options)+1)
	for _, o := range e.Clarify.Options {
		opts = append(opts, ClarifyOption{Label: o})
	}
	opts = append(opts, ClarifyOption{Label: e.Clarify.Fallback})
	orig := dec.Target
	wp := "0"
	if dec.WantPlan {
		wp = "1"
	}
	dec.Action = "clarify"
	dec.Question = e.Clarify.Question
	dec.Clarify = EncodePending(PendingState{Kind: pendingTerm, Word: e.Word, Orig: orig, Plan: wp})
	dec.Options = opts
	dec.Target = TargetSelf
	dec.Priority = "P5"
	dec.Reason = "症状「" + e.Word + "」维度模糊，标准化反问补齐（原路由 " + orig + "）"
	return true
}

// parseTermAsk 拆挂起标记 "word|origTarget|wantPlan"。旧格式（无管道，跨版本存量挂起态）
// 只回词条：消解衔接照常，无决策点可恢复——平滑降级为既有行为。
func parseTermAsk(ask string) (word, origTarget, wantPlan string) {
	parts := strings.SplitN(ask, "|", 3)
	word = parts[0]
	if len(parts) > 1 {
		origTarget = parts[1]
	}
	if len(parts) > 2 {
		wantPlan = parts[2]
	}
	return
}

// restoreTermDecisionPoint 反问消解后恢复原决策点：反问因走向故障链/方案意图而触发，
// 而裸回答（「CPU」「第一个」）分类不出路由词，原目标必须由挂起态带回——否则反问反而
// 中断了它想补齐的那个决策（确定性模式尤甚）。目标专家已停用时维持分类结果（插拔语义
// 与澄清衔接同闸）。
func (s *Scheduler) restoreTermDecisionPoint(dec *Decision, origTarget, wantPlan string) {
	if origTarget != "" && origTarget != TargetSelf && s.d().Plug.Enabled(origTarget) {
		demoteClarifyWinners(dec) // 单 winner 渲染契约：恢复节点是唯一 winner（实弹审计）
		dec.Target = origTarget
		dec.Priority = "P1"
		dec.Source = "clarify"
		dec.Reason = "标准化反问已消解，恢复原路由 " + origTarget
		dec.Trace = append(dec.Trace, TraceNode{Layer: "clarify",
			Label: "反问消解 → 恢复 " + origTarget, Hit: true, Winner: true,
			Detail: "被反问中断的原决策点由挂起态恢复，本轮回答仅补细分维度"})
	}
	if wantPlan == "1" {
		dec.WantPlan = true
	}
}

// demoteClarifyWinners 把 Trace 中既有 winner 节点降级（渲染契约：决策树恰一个 winner；
// 反问消解轮会先产生分类自身 winner、再由恢复/槽位逻辑追加节点——双 winner 让前端下钻
// 与「被抢跑分支」统计失真，实弹审计发现）。
func demoteClarifyWinners(dec *Decision) {
	for i := range dec.Trace {
		dec.Trace[i].Winner = false
	}
}
