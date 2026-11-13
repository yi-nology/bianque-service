// 槽位化（2026-09-12）：意图 = 目标（路由选路）+ 槽位（正交意图维度）。
// 槽位独立于目标分类填充：确定性词表是治本兜底（既定拍板「LLM 面优先于词表层，
// 治本靠确定性兜底」的槽位延伸——词表命中不可被 LLM 推翻），LLM 在同一分类调用里
// 顺带提取（agentkit router 槽位扩展，零额外延迟/费用），关键词静默时补齐语义判断。
// contract.Decision.WantPlan/Action 保留为槽位的投影字段（faultChain/runPackChain 与既有
// 事件消费者零改动），contract.Slots 随 intent_routed 事件携带完整来源与证据供复盘。
package intent

import (
	"slices"
	"strings"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
)

// KeywordPlanSlot 关键词面方案槽位（want_plan 词表命中）——治本兜底，LLM 不可推翻。
func KeywordPlanSlot(kw string) contract.Slot {
	return contract.Slot{Value: "true", Source: "keyword", Evidence: kw}
}

// LLMPlanSlot LLM 面方案槽位（router 槽位扩展同调用提取）：归一布尔字面量，
// 其余值视为模型幻觉丢弃。
func LLMPlanSlot(raw string) (contract.Slot, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "true":
		return contract.Slot{Value: "true", Source: "llm"}, true
	case "false":
		return contract.Slot{Value: "false", Source: "llm"}, true
	}
	return contract.Slot{}, false
}

// LLMTargetKindSlot LLM 面目标类型槽位（与选路同调用顺带提取，零额外调用）：枚举校验，
// 越界值视为幻觉丢弃。词面信号（本机/IP/主机名/凭证名，target.go）优先级恒高于本槽
// ——确定性治本，LLM 只补词面抓不住的表述（「生产环境那台机器」）。
func LLMTargetKindSlot(raw string) (contract.Slot, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "host", "k8s", "local", "none":
		return contract.Slot{Value: strings.ToLower(strings.TrimSpace(raw)), Source: "llm"}, true
	}
	return contract.Slot{}, false
}

// LLMTaskSlot LLM 面任务性质槽位：枚举校验，越界值视为幻觉丢弃。词面构式（assessScan）
// 命中时词面治本，LLM 不可推翻——与 plan/target_kind 槽同一纪律。
func LLMTaskSlot(raw string) (contract.Slot, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case contract.TaskNatureExecute, contract.TaskNatureAssess, contract.TaskNatureAnswer:
		return contract.Slot{Value: strings.ToLower(strings.TrimSpace(raw)), Source: "llm"}, true
	}
	return contract.Slot{}, false
}

// 评估/咨询构式词族（批次一百八十三，双轨轨判定词面）。
//
// 强构式=明确的可行性/评估诉求（「能不能/可行性/评估一下」族）——LLM 面未给出有效
// 路由时在弱关键词层之前接管改派通用顾问：这类问句是评估不是处置，P1-P6 泛词命中
// （「配置」「告警」）不是它想要的承接。显式域词（rune≥4 复合短语）恒优先——
// 「k8s集群诊断:评估节点健康」归域专家；处置词/方案词恒优先——硬规则在先，
// want_plan 在场不改派（「能不能给个修复方案」归故障链）。
//
// 弱构式=「怎么做」族方法咨询——只在降级自答前接管（词表全未命中时给真勘探，
// 不给引导话术）：任何词表命中都不被它抢。
//
// 全部走 KeywordHit（自带否定守门，「不要评估」不误命中）。
var (
	strongAssessCues = []string{
		"能不能", "能否", "可不可以", "可不可行", "是否可行", "可行性",
		"有没有办法", "有没有方案", "有什么办法", "值不值得",
		"评估一下", "评估下", "帮我评估", "帮我分析下值不值",
	}
	weakAssessCues = []string{
		"怎么做", "怎么弄", "怎么搞", "怎么办", "怎么改",
		"如何实现", "怎么实现", "怎么解决", "怎么处理",
	}
)

// docSeekingCues 文档/咨询诉求构式族（批次三百三十五，sess-1012-ck7mjbnz 实弹：
// 「ODF 扩容官方文档推荐步骤+出处链接」被 2 字泛词「扩容」P1 仲裁翻案进故障链，
// LLM knowledge-base 0.72 的正确判定被推翻，会话只剩目标反问）。全部为 rune≥4 高
// 精度复合构式（词面外置纪律的反例教训——只收无歧义短语，不收裸词）；命中时短泛词
// （rune<4）失仲裁权，复合词（「修复方案」族）仲裁权保留，无构式行为零变化。
var docSeekingCues = []string{
	"官方文档", "文档出处", "出处链接", "附出处", "文档链接", "官方手册",
	"操作手册", "用户手册", "安装手册", "推荐的操作步骤", "文档推荐", "手册推荐",
	"kb文章", "知识库文章", "文档依据", "best practice",
}

// docSeekingCue 文档/咨询构式扫描：返回首个命中构式（走 KeywordHit 否定守门，
// 「不要官方文档」不误命中）；未命中 ok=false。
func docSeekingCue(lower string) (string, bool) {
	for _, c := range docSeekingCues {
		if agents.KeywordHit(lower, c) {
			return c, true
		}
	}
	return "", false
}

// stayContinuationCues 追问延续构式族（批次三百三十八追加一，sess-1013-d58e4c6v
// 实弹：钉 imports/kylin-insight-analyst 后追问「这些 pod 为什么是这个运行状态？
// 有没有什么异常，帮我分析下原因」被 2 字泛词「异常」（P1 fault-diagnosis）仲裁
// 翻案进主机故障链且锚点改绑——LLM 带全量历史的判定〔stay 0.88/复测轮转派
// k8s-health 0.95 两形态实弹〕是高信息量判定，话题内的诊断措辞是句子成分不是换域
// 诉求）。粘性追问面（classifyFollowupFace 全路由）构式在场时，rune<4 短泛词失
// 仲裁权；rune≥4 复合词（「健康巡检/根因分析」）显式点名仲裁权保留；无延续构式的
// 任务诉求句（「顺便做个全面体检」黄金）行为零变化；非粘性 ClassifyTail 路径不适用
// （首轮/出域后的短词仲裁是正常域竞争）。
var stayContinuationCues = []string{
	"为什么", "为何", "什么原因", "啥原因", "怎么回事", "咋回事",
	"有没有", "有无", "是不是", "会不会", "存不存在",
	"帮我分析", "分析一下", "分析下", "帮我看看", "帮忙看看", "帮我判断",
	"再查查", "再查一下", "再看下", "再看看", "继续查", "继续分析", "深入分析",
}

// stayContinuationCue 追问延续构式扫描：返回首个命中构式（走 KeywordHit 否定守门）；
// 未命中 ok=false。
func stayContinuationCue(lower string) (string, bool) {
	for _, c := range stayContinuationCues {
		if agents.KeywordHit(lower, c) {
			return c, true
		}
	}
	return "", false
}

// AssessCue 评估构式扫描：返回首个命中的构式词（strong=强构式先行；均未命中 ok=false）。
func AssessCue(lower string) (cue string, strong bool, ok bool) {
	for _, c := range strongAssessCues {
		if agents.KeywordHit(lower, c) {
			return c, true, true
		}
	}
	for _, c := range weakAssessCues {
		if agents.KeywordHit(lower, c) {
			return c, false, true
		}
	}
	return "", false, false
}

// AssessNatureSlot 任务性质槽位·词面（确定性治本兜底，LLM 不可推翻）。
func AssessNatureSlot(lower string) (contract.Slot, bool) {
	cue, _, ok := AssessCue(lower)
	if !ok {
		return contract.Slot{}, false
	}
	return contract.Slot{Value: contract.TaskNatureAssess, Source: "keyword", Evidence: cue}, true
}

// StrongCue 构式词是否属强构式族（改派档位判定用）。
func StrongCue(cue string) bool {
	return slices.Contains(strongAssessCues, cue)
}

// AssessStrong 强评估改派判据：任务性质=assess、构式属强族、且无方案意图（方案词在
// 场归故障链——「能不能给个修复方案」是方案诉求不是咨询）。只消费词面来源的槽位：
// LLM 面给出有效路由时决策即刻返回到不了这里，而仲裁翻案分支按纪律丢弃 LLM 槽。
func AssessStrong(s contract.Slots) bool {
	return AssessAny(s) && StrongCue(s[contract.SlotTask].Evidence)
}

// AssessAny 评估改派判据（强弱均含）：任务性质=assess 且无方案意图。
func AssessAny(s contract.Slots) bool {
	return !s.PlanTrue() && s[contract.SlotTask].Value == contract.TaskNatureAssess
}

// PlanSuffix 决策树留痕后缀：方案槽位已填充为 true 时在胜出节点上可见
// 「目标出自本层、方案意图来自槽位」的来源分离（证据=命中词或槽位来源）。
func PlanSuffix(s contract.Slots) string {
	p, ok := s[contract.SlotPlan]
	if !ok || p.Value != "true" {
		return ""
	}
	ev := p.Evidence
	if ev == "" {
		ev = p.Source
	}
	return "；方案意图「" + ev + "」"
}
