package intent

import (
	"regexp"
	"strings"

	routerkit "github.com/oagentkit/agent/router"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
)

// 输入标准化层的**词面/LLM 面槽位取数**（spec 2026-09-14-input-standardization）：
// 口语→标准症状术语归一。三条不变式：原始输入永不改写（归一是补充段不是替换）；
// 词表治本、LLM 只补齐且不可推翻；归一与路由解耦（不改变路由目标，只影响下游注入、
// 反问与留痕）。
//
// 载体 = standard_symptom 槽位（contract.Slots[contract.SlotStandard]，值 "dimension[:refined]"，
// Evidence=命中词条 word）——与 plan 槽同构：词表面优先，LLM 同调用顺带提取，意图卡直渲。
//
// 为什么取数在 intent 包、渲染在宿主：取数是**路由算法的一部分**（它决定槽位填什么，
// 与选路同一次调用完成）；渲染（standardNote 注入段）是**下游消费**，属编排侧。
// 两者共享同一份词表（agents.RoutingTable），但生命周期不同——拆包不混淆这两层。

// refinedRe LLM 细分维度合法性（拉丁键）；中文细分走 clarify 消解路径不经此处。
var refinedRe = regexp.MustCompile(`^[a-z0-9_]{1,32}$`)

// normalizeTerms 词表面归一：遍历 term_map（声明序，specific 在前），首个命中词条即胜出。
// 前置否定由 KeywordHit 守门（「不要看负载」不命中）；后置否定（「负载不高」「磁盘不满」）
// 由 KeywordPostNegated 守门（agentkit/router v0.9.6，沉自本层）——归一的误产出代价是
// 给专家一段反向提示，宁可错过。
func normalizeTerms(tbl *agents.RoutingTable, lower string) (contract.Slot, bool) {
	if tbl == nil {
		return contract.Slot{}, false
	}
	for _, e := range tbl.TermMap {
		w := strings.ToLower(e.Word)
		if !agents.KeywordHit(lower, w) || routerkit.KeywordPostNegated(lower, w) {
			continue
		}
		return contract.Slot{Value: e.Dimension, Source: "rule", Evidence: e.Word}, true
	}
	return contract.Slot{}, false
}

// llmStandardSlot LLM 面 standard_symptom 槽位校验：值格式 "dimension[:refined]"，
// 维度必须在词表全集内（否则视为模型幻觉丢弃）；细分须为非空拉丁键（中文细分走 clarify）。
func llmStandardSlot(raw string, dims map[string]bool) (contract.Slot, bool) {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "" {
		return contract.Slot{}, false
	}
	dim, refined := v, ""
	hasRefined := false
	if i := strings.Index(v, ":"); i >= 0 {
		dim, refined, hasRefined = v[:i], v[i+1:], true
	}
	if !dims[dim] {
		return contract.Slot{}, false
	}
	if hasRefined && !refinedRe.MatchString(refined) {
		return contract.Slot{}, false
	}
	return contract.Slot{Value: v, Source: "llm", Evidence: dim}, true
}
