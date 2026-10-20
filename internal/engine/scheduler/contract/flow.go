package contract

import (
	"context"
	"strings"

	"github.com/cloudwego/eino/components/tool"

	"github.com/oagentkit/rag"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/yi-nology/agent-harness/protocol"
)

// StepOpts 环节执行选项（跨簇共享：编排引擎产出，派发/合议/治理簇消费）。
//
// 为什么进契约包：选项类型出现在**环节执行方法签名**上（变参 opts ...StepOpt），
// 而该方法被三个簇调用（编排、派发、合议）——选项类型不共享，方法就没法共享。
type StepOpts struct {
	PinnedSkills  []string // 钉扎技能（链 agent 节点 skill 字段 → RunRequest.PinnedSkills）
	ArtifactsView string   // 上游产物注入视图档位（批次一百二十八：合议步传 evidence 证据档）
	Label         string   // 环节语义标签（批次一百八十四：step_started 随载荷下发，前端子任务卡副标题）
}

// StepOpt 环节执行选项构造器。
type StepOpt func(*StepOpts)

// WithPinnedSkills 本步钉扎技能（强制 static 注入，spec 2026-09-30-chain-skill-pin）。
func WithPinnedSkills(names []string) StepOpt {
	return func(o *StepOpts) { o.PinnedSkills = names }
}

// WithArtifactsView 本步注入视图档位（runner.ArtifactsViewEvidence=合议证据增强档）。
func WithArtifactsView(view string) StepOpt {
	return func(o *StepOpts) { o.ArtifactsView = view }
}

// WithStepLabel 本步语义标签（step_started payload.label；空=不下发，存量消费者零感知）。
func WithStepLabel(label string) StepOpt {
	return func(o *StepOpts) { o.Label = label }
}

// Flow 编排引擎面（簇间最热能力：执行一个 agent 环节）。
//
// 为什么是窄接口而不是具体类型：编排引擎（flow 簇）与专家调度（dispatch 簇）互为
// 类型引用（dispatch 的粘性改派要重入跑环节；flow 的派发要问改派候选）——直接用具体
// 类型会成 import 环。本接口是破环点：两侧只认契约，实现方在各自包里。
type Flow interface {
	// RunAgentStep 执行一个 agent 环节（建行 + 跑模型 + 落报告）。
	RunAgentStep(ctx context.Context, sess *model.Session, parent *uint64, seq int,
		caller, slug, stepType, instruction string, depth int, artifacts []protocol.Report,
		opts ...StepOpt) (*model.CaseStep, *protocol.Report, error)
	// CollectSnapshot 采集性能快照（治理闭环的证据面之一）。
	CollectSnapshot(ctx context.Context, host string) string
	// OpenFlowStep 开一个编排环节行（建 created 行并回填 stepID）。
	OpenFlowStep(ctx context.Context, sess *model.Session, slug, label string) (uint64, error)
	// FanoutReports 扇出子环节并发执行并回收报告。
	FanoutReports(ctx context.Context, sess *model.Session, stepID *uint64,
		parentSlug string, children []FanoutChild) []protocol.Report
	// FinalizeStepReport 环节收尾（终态事件 + 报告归一）。
	FinalizeStepReport(ctx context.Context, sess *model.Session, stepID uint64,
		agentSlug string, report *protocol.Report, validated map[string]any)
	// FilterDisabled 过滤掉已停用的子环节（按注册表实时判定）。
	FilterDisabled(children []FanoutChild) ([]FanoutChild, []string)
	// SimpleAgentFlow 单专家直派流（直派专家 / 问答 / websearch 调研）。
	SimpleAgentFlow(ctx context.Context, sess *model.Session, slug, input string) (*protocol.Report, error)
	// FaultChain 故障诊断链（并行专业诊断 → N→1 聚合 → 方案 → 审批 → 执行 → 验证）。
	FaultChain(ctx context.Context, sess *model.Session, input string, wantPlan bool) (*protocol.Report, error)
	// PatrolFlow 巡检编排（并行多域只读采集 → 异常项聚合）。
	PatrolFlow(ctx context.Context, sess *model.Session, input string) (*protocol.Report, error)
	// HealthcheckFlow 健康检查确定性管道（不经意图路由）。
	HealthcheckFlow(ctx context.Context, sess *model.Session, input string) (*protocol.Report, error)
	// RunPackChain 包链编排（按链定义逐节点执行）。
	RunPackChain(ctx context.Context, sess *model.Session, flowInput, rawInput string,
		ch *agents.ChainDef, wantPlan bool) (*protocol.Report, error)
	// ToolsForServer 取某个 MCP server 的某几个工具（工具面装配）。
	//
	// 为什么进契约：受审执行通道（ask-ops run_approved_command）与执行后恢复确认
	// （ask-ops run_readonly_commands）都要「按 server + 工具名白名单」取到可调用
	// 工具——编排面内部怎么装配工具是实现细节，跨簇只需这一个入口。
	ToolsForServer(ctx context.Context, server string, allow []string) (tool.BaseTool, error)
}

// Adjudicator 裁决面（**判定与装配**：结论合议 + 选模悬空显形 + 语义面装配）。
//
// 三个关注点同属一簇（god object 分解第 14 簇的原始定义）：都是「读装配 → 判 → 留痕」
// 形状，且都只在编排面被消费一次。
type Adjudicator interface {
	// JudgeEnabled 该流是否启用结论合议。
	JudgeEnabled(flow string) bool
	// RunVerdictJudge 跑一轮合议裁决（LLM 只裁决，引擎侧全是硬防线）。
	RunVerdictJudge(ctx context.Context, sess *model.Session, parent *uint64,
		seq int, caller, flow, input, recSource string, reports []protocol.Report) *protocol.Report
	// CheckModelProfileFallback 轮级选模悬空检查 + 留痕（不炸会话，显形回落）。
	CheckModelProfileFallback(sess *model.Session)
	// ModelProfileKnown 模型档案是否在路由器快照内。
	ModelProfileKnown(name string) bool
	// ApplySemanticFace 语义面装配（治理覆盖热应用缝；nil embedder=卸载）。
	ApplySemanticFace(embedder rag.Embedder, minScore float64, queryInstr string) error
}

// FanoutChild 扇出子项（一次环节拆成多个子环节时的子项描述）。
//
// 跨簇共享：编排面（扇出执行）与通用顾问面（勘探扇出）都要用它。
type FanoutChild struct {
	Slug        string
	Instruction string
	Label       string
}

// Generalist 通用顾问面（开放型会话的三棱镜勘探 + 建议交接）。
type Generalist interface {
	// GeneralistFlow 通用顾问编排流（评估/咨询类开放问题的三棱镜勘探）。
	GeneralistFlow(ctx context.Context, sess *model.Session, input, flowInput string) (*protocol.Report, error)
	// AdviceHandoffDecision 建议交接判定（命中则改派/改模式）。
	AdviceHandoffDecision(ctx context.Context, sess *model.Session, input string) Decision
	// AssessModeNote 模式提示注记（澄清面消费：把「本轮为何是当前模式」写进决策）。
	AssessModeNote(dec Decision) string
}

// Dispatcher 专家调度面（派发策略 + 改派候选 + 粘性失败改派 + 出域/钉住判定）。
//
// 方法集按**跨簇真实调用面**收敛（不是「把整个 dispatcher 搬过来」）：编排面要问
// 改派候选与出域判定，通用顾问面要问链锚点，治理面要问钉住更新。
type Dispatcher interface {
	// ClassifyFor 出域/直派判定（领域专家 vs 链 vs 引擎编排面）。
	ClassifyFor(ctx context.Context, sess *model.Session, input, history string) Decision
	// FailoverCandidates 改派候选（按能力画像排序；无画像退化表序）。
	FailoverCandidates(from string, tried map[string]bool, sameDomain bool) []string
	// IsChainAnchor 落点是否为诊断链（链视图成员判定）。
	IsChainAnchor(slug string) bool
	// IsChainInView 链视图成员判定（仅成员，不含前缀兜底——停用链到不了该层）。
	IsChainInView(slug string) bool
	// StickyFailover 粘性失败改派（用同一组调用参数换专家重试）。
	StickyFailover(c StepCall, slug string, stepID uint64, runErr error) (*protocol.Report, error)
	// ToolingDispatch 落点是否走工具组装面（tooling 组）。
	ToolingDispatch(slug string) bool
	// UpdatePinned 钉住专家/链的更新（粘性锚点持久化）。
	UpdatePinned(ctx context.Context, db *gorm.DB, sess *model.Session, dec Decision)
}

// DispatchContextNote 调度上下文结构化注入（阶段一·交接载荷结构化）：意图槽位/目标端点
// 以结构段随 flowInput 下发——此前交接=裸文本拼接，槽位证据（target_kind/standard/plan）
// 只活在台账里，下游专家看不到。追加式不替换原文；反问轮不注入（调用方闸）。
func DispatchContextNote(sess *model.Session, dec Decision) string {
	var b strings.Builder
	// 禁复述纪律（批次一百五十七）：模型曾把本段原文复述进报告（展示层 sanitizeReportMd
	// 兜底存量，此处收敛源头行为）。
	b.WriteString("【调度上下文】（结构化补充，仅供分析参考，以用户原始表述为准；禁止原样复述进报告）")
	target := "本机"
	if sess.Cluster != "" {
		target = "K8s 集群 " + sess.Cluster
	} else if sess.Host != "" {
		target = sess.Host
	}
	b.WriteString("\n诊断目标: " + target)
	if st, ok := dec.Slots[SlotTarget]; ok && st.Value != "" {
		b.WriteString("\n目标类型: " + map[string]string{"host": "远程主机", "k8s": "K8s 集群/Pod", "local": "本机"}[st.Value] + "（" + st.Source + "）")
	}
	if st, ok := dec.Slots[SlotStandard]; ok && st.Value != "" {
		b.WriteString("\n症状维度: " + st.Value + "（" + st.Source + "）")
	}
	if dec.Slots.PlanTrue() {
		b.WriteString("\n方案意图: 是（含处置/修复诉求，产出须落到可执行方案）")
	}
	return b.String()
}
