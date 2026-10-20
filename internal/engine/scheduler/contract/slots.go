package contract

// 槽位化（2026-09-12）：意图 = 目标（路由选路）+ 槽位（正交意图维度）。
// 槽位独立于目标分类填充：确定性词表是治本兜底（既定拍板「LLM 面优先于词表层，
// 治本靠确定性兜底」的槽位延伸——词表命中不可被 LLM 推翻），LLM 在同一分类调用里
// 顺带提取（agentkit router 槽位扩展，零额外延迟/费用），关键词静默时补齐语义判断。
// Decision.WantPlan/Action 保留为槽位的投影字段（faultChain/runPackChain 与既有
// 事件消费者零改动），Slots 随 intent_routed 事件携带完整来源与证据供复盘。
//
// 本文件只放**槽位类型与取值**（跨簇共享契约）；槽位**识别逻辑**（词面/LLM 面判定）
// 留在 intent 包——那是路由算法，不是契约。

// 槽位名（Slots map 的 key）。
const (
	SlotPlan     = "plan"             // 方案/处置意图（值 "true"/"false"）
	SlotAction   = "action"           // 交互动作（值 "clarify" = 消歧反问；槽位缺席 = 正常路由）
	SlotStandard = "standard_symptom" // 输入标准化（值 "dimension[:refined]"，Evidence=命中词条；输入标准化层）
	SlotTarget   = "target_kind"      // 诊断目标类型（值 host|k8s|local|none；目标确认层 target.go 消费）
	SlotTask     = "task_nature"      // 任务性质（值 execute|assess|answer；双轨对话决策轨判定，批次一百八十三）
)

// 任务性质槽位取值（批次一百八十三，双轨对话决策）：execute=动手执行/变更（既有确定性
// 路由承接）；assess=评估可行性/方案建议/做法咨询（无确定性承接时改派通用顾问勘探）；
// answer=纯知识问答（concept 守卫与自答既有面承接）。槽位缺席 = 未判，一切照旧——
// 行为零漂移是本槽位的硬约束。
const (
	TaskNatureExecute = "execute"
	TaskNatureAssess  = "assess"
	TaskNatureAnswer  = "answer"
)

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

// TaskNature 任务性质槽位值（缺席 = 空串）。
func (s Slots) TaskNature() string { return s[SlotTask].Value }

// WithSlot 槽位写入（nil map 惰性初始化）——跨簇写入共用单一口径。
func WithSlot(s Slots, name string, v Slot) Slots {
	if s == nil {
		s = Slots{}
	}
	s[name] = v
	return s
}
