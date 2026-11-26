package contract

// 审批闸门域（提审参数 + 闸门决策产物）。
//
// 为什么单独成文件：审批闸门是**跨簇生命周期骨架**（治理闭环簇提审、编排簇的链内人工
// 闸门造它、审批面消费它的决策）——它既不是「决策」也不是「环节状态」，
// 但与两者都强相关，单开一个域文件比塞进 decision.go 更可找。

import (
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/oagentkit/goagent-kernel/protocol"
)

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
