// 槽位化（2026-09-12）：意图 = 目标（路由选路）+ 槽位（正交意图维度）。
// 槽位独立于目标分类填充：确定性词表是治本兜底（既定拍板「LLM 面优先于词表层，
// 治本靠确定性兜底」的槽位延伸——词表命中不可被 LLM 推翻），LLM 在同一分类调用里
// 顺带提取（agentkit router 槽位扩展，零额外延迟/费用），关键词静默时补齐语义判断。
// Decision.WantPlan/Action 保留为槽位的投影字段（faultChain/runPackChain 与既有
// 事件消费者零改动），Slots 随 intent_routed 事件携带完整来源与证据供复盘。
package scheduler

import "strings"

// 槽位名（Slots map 的 key）。
const (
	SlotPlan     = "plan"             // 方案/处置意图（值 "true"/"false"）
	SlotAction   = "action"           // 交互动作（值 "clarify" = 消歧反问；槽位缺席 = 正常路由）
	SlotStandard = "standard_symptom" // 输入标准化（值 "dimension[:refined]"，Evidence=命中词条；输入标准化层）
	SlotTarget   = "target_kind"      // 诊断目标类型（值 host|k8s|local|none；目标确认层 target.go 消费）
)

// withSlot 槽位写入（nil map 惰性初始化）。
func withSlot(s Slots, name string, v Slot) Slots {
	if s == nil {
		s = Slots{}
	}
	s[name] = v
	return s
}

// Slot 单个槽位的取值与来源（决策树/台账复盘的最小证据单元）。
type Slot struct {
	Value    string `json:"value"`
	Source   string `json:"source"`             // rule|clarify|llm（标准槽）｜keyword-hard|keyword|disambig（其余槽，与 Decision.Source 同词表）
	Evidence string `json:"evidence,omitempty"` // 命中词/来源说明
}

// Slots 槽位集：key 为槽位名；槽位缺席 = 未填充（不等价于否定，除非值为 "false"）。
type Slots map[string]Slot

// PlanTrue 方案/处置意图槽位为 true。
func (s Slots) PlanTrue() bool { return s[SlotPlan].Value == "true" }

// keywordPlanSlot 关键词面方案槽位（want_plan 词表命中）——治本兜底，LLM 不可推翻。
func keywordPlanSlot(kw string) Slot {
	return Slot{Value: "true", Source: "keyword", Evidence: kw}
}

// llmPlanSlot LLM 面方案槽位（router 槽位扩展同调用提取）：归一布尔字面量，
// 其余值视为模型幻觉丢弃。
func llmPlanSlot(raw string) (Slot, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "true":
		return Slot{Value: "true", Source: "llm"}, true
	case "false":
		return Slot{Value: "false", Source: "llm"}, true
	}
	return Slot{}, false
}

// llmTargetKindSlot LLM 面目标类型槽位（与选路同调用顺带提取，零额外调用）：枚举校验，
// 越界值视为幻觉丢弃。词面信号（本机/IP/主机名/凭证名，target.go）优先级恒高于本槽
// ——确定性治本，LLM 只补词面抓不住的表述（「生产环境那台机器」）。
func llmTargetKindSlot(raw string) (Slot, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "host", "k8s", "local", "none":
		return Slot{Value: strings.ToLower(strings.TrimSpace(raw)), Source: "llm"}, true
	}
	return Slot{}, false
}

// planSuffix 决策树留痕后缀：方案槽位已填充为 true 时在胜出节点上可见
// 「目标出自本层、方案意图来自槽位」的来源分离（证据=命中词或槽位来源）。
func planSuffix(s Slots) string {
	p, ok := s[SlotPlan]
	if !ok || p.Value != "true" {
		return ""
	}
	ev := p.Evidence
	if ev == "" {
		ev = p.Source
	}
	return "；方案意图「" + ev + "」"
}
