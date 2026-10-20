package contract

import (
	"context"
	"strings"
	"time"

	"github.com/cloudwego/eino/components/tool"
	"gorm.io/gorm"

	hdelta "github.com/yi-nology/agent-harness/delta"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/yi-nology/agent-harness/protocol"
)

// DeltaPacer 增量节流器（同一 key 的重复请求按节奏放行；内核在 agent-harness/delta）。
//
// 为什么进契约包：编排簇（编排面）与 agent 采集面都用它做「同一目标的重复请求
// 降频」——节流器是跨簇共享的机制件，契约包收它免得两簇各引一次上游。
type DeltaPacer = hdelta.Pacer

// NewDeltaPacer 构造增量节流器（契约单源：agent-harness/delta 内核）。
var NewDeltaPacer = hdelta.New

// DetachedCtx 与编排生命周期无关的短超时写入上下文（取消/停机收敛路径的终态落库专用）。
//
// 为什么在契约包：治理闭环簇与编排簇都要用（终态落库不能被编排 ctx 的取消连坐），
// 它是**跨簇共用的零依赖小工具**（纯 stdlib 五行）——契约包除类型与接口外，
// 也收这类极小的共享实现。
func DetachedCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 5*time.Second)
}

// ApprovalGateSpec 审批闸门环节参数（plan 提审与链内人工闸门共用同一生命周期骨架，
// 路径差异全部显式在此）。
//
// 放契约包的理由：它是**跨簇方法签名的一部分**（plan 的 RunApprovalGate 收它、
// 编排簇的链闸门造它）——不共享就没法共享方法。
type ApprovalGateSpec struct {
	Step        *model.CaseStep  // 未落库环节行（Create/迁移由 RunApprovalGate 负责）
	Slug        string           // pubStepFinished 的 agentSlug（提审=compliance/change-control，链=链 slug）
	Plan        *protocol.Report // 提审计划（链闸门=纯问语，无 Recommendation 无执行面）
	Risk        int
	Assessment  []byte
	RequestType string                  // EventApprovalRequested 的 request_type（plan.RequestType / chain_gate）
	AfterSubmit func(approvalID string) // Submit 成功后、等决策前的附加动作（审计门代批/链闸门通知）
}

// GateOutcome 审批闸门决策产物：决策后续的消费者各异——plan 路径消费
// ExecToken/Note，链闸门只消费 Status。
type GateOutcome struct {
	Status     string
	ApprovalID string
	ExecToken  string
	Note       string
}

// Planner 治理闭环面（提审 → 审批闸 → 执行与验证 → 计划收尾）。
//
// 治理闭环是**全局语义**的一簇：一次提审牵动审批单、策略代批、执行凭据核销、
// 后验验证——拆开就会出现「提审在 A 簇、执行在 B 簇」的中间态。
type Planner interface {
	// MaybeSubmitDirectPlan 编目强制门下的直提路径（免提审面）。
	MaybeSubmitDirectPlan(ctx context.Context, sess *model.Session, target string,
		final *protocol.Report) (*protocol.Report, error)
	// PlanAndApprove 出方案并提审（返回最终报告）。
	PlanAndApprove(ctx context.Context, sess *model.Session, input string,
		artifacts []protocol.Report) (*protocol.Report, error)
	// SubmitForApproval 提审（返回 approvalID / 决策备注 / 落库报告）。
	SubmitForApproval(ctx context.Context, sess *model.Session, plan *protocol.Report,
		planStep *model.CaseStep) (string, string, *protocol.Report, error)
	// RunApprovalGate 审批闸门环节统一生命周期。
	RunApprovalGate(ctx context.Context, sess *model.Session, sp ApprovalGateSpec) (*GateOutcome, error)
	// ExecuteAndVerify 执行已批准方案并做后验验证。
	ExecuteAndVerify(ctx context.Context, sess *model.Session, planStepID uint64,
		approvalID string, plan *protocol.Report, token string) (*protocol.Report, error)
	// FinalizePlanOnly 计划收尾（不执行）。
	FinalizePlanOnly(plan *protocol.Report) *protocol.Report
	// ConsumeSessionGrant 核销会话级执行授权。
	ConsumeSessionGrant(ctx context.Context, sess *model.Session, approvalID, requestType string, riskLevel int)
}

// RecoveryOutcome 后验校验的产出（证据 + 是否降级 + 说明）。
//
// 跨簇共享类型：治理闭环簇消费它（决定「已验证」还是「降级放行」）。
type RecoveryOutcome struct {
	Evidence []protocol.Evidence
	Degraded bool
	Notes    []string
}

// ApprovalToStep 审批状态 → 环节状态（跨簇共用：治理闭环簇与恢复簇各要一次）。
func ApprovalToStep(status string) string {
	switch status {
	case "approved":
		return StepApproved
	case "rejected":
		return StepRejected
	case "expired":
		return StepExpired
	case "cancelled":
		return StepCancelled
	default:
		return StepFailed
	}
}

// ExecutorShortName 执行器短名（去掉路径前缀）——报错文案用。
func ExecutorShortName(name string) string {
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		return name[i+1:]
	}
	return name
}

// Verifier 后验校验面（编目变更落库 + 断点续跑回放 + 执行器装配 + 补救验证）。
type Verifier interface {
	// ApplyCuratedChange 编目强制门：把已批准方案的变更块落库。
	ApplyCuratedChange(plan *protocol.Report) error
	// BuildExecutor 装配已批准方案的执行器（凭据 + 目标 + 工具面）。
	BuildExecutor(ctx context.Context, sess *model.Session, approvalID string,
		plan *protocol.Report) (tool.InvokableTool, string, error)
	// VerifyRemediation 补救后验验证（证据 + 降级与否）。
	VerifyRemediation(ctx context.Context, sess *model.Session, plan *protocol.Report) RecoveryOutcome
	// GoalContinuationPrompt 目标核验续跑提示词（目标未达成时给的续跑指令）。
	GoalContinuationPrompt(tgt *model.SessionTarget, sess *model.Session) string
	// TryGoalContinuation 目标核验续跑（目标未达成时给一次续跑指令）。
	TryGoalContinuation(ctx context.Context, db *gorm.DB, sess *model.Session,
		orchestraCtx context.Context, finalReport string, seq int) (string, bool, error)
}
