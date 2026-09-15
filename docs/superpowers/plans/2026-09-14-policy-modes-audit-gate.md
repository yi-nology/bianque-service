# 执行策略四模式与操作审计门 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 按 spec `docs/superpowers/specs/2026-09-14-policy-modes-audit-gate-design.md` 落地 OperationGate（confirm/auto/plan/full 四模式统一操作裁决）+ 系统代批 + plan 模式只审不执行 + 前端/自动化/e2e 全套。

**Architecture:** 新增 `internal/engine/policy` 纯函数裁决门（规则层→矩阵层→灰区仲裁插件），两个插点（plan.go 提审链代批、runner 工具审计装饰器）；审批单语义不变，代批走 `DecideSystem(decided_by=system_policy)`。

**Tech Stack:** Go 1.x + GORM（SQLite/PG 双方言）+ thriftgo/hz IDL 生成 + React/zustand/antd 前端 + bash e2e。

## Global Constraints

- 工作树有批次十七未提交改动（23 文件），与本特性在 conf/approval_svc/scheduler/session_svc 等文件**同文件交叠**：**全程不做 git commit**（除非用户中途自行提交并明示），收尾汇报改动文件清单，由用户统一提交。
- e2e 必须 `BQ_E2E_PORT=8933`（默认 8900 会杀用户实例）；e2e 跑前确认 8900 端口属主。
- 现有 e2e 已占用编号到 A39；本特性场景 **A40-A44**（spec 预排的 A39-A44 顺延一位）。
- L4 双确认任何模式不豁免；黑名单/P0/server 端 safety 门位置不动。
- 阈值外置 `operation_policy.yaml` 只能调低不能调高（clamp 到 seed 基座）。
- 中文写入文件后 grep U+FFFD 自检。
- go:embed seed（`internal/agents/seed`）与 `experts/_shared/` 两份 yaml 必须同步；`experts/` 不入库，seed 入库。

---

### Task 1: policy 包（裁决门内核 + 外置规则 + 测试）

**Files:**
- Create: `internal/engine/policy/policy.go`
- Create: `internal/engine/policy/policy_test.go`
- Create: `internal/engine/policy/overrides.go`（yaml 加载+clamp）
- Create: `internal/agents/seed/_shared/operation_policy.yaml`
- Modify: `internal/agents/packs.go`（loadSharedDefs 豁免清单 + 参照 loadHardRules 的解析函数不进 agents 包——解析放 policy 包，packs.go 只加豁免）

**Interfaces (Produces):**
```go
package policy
type Mode string // confirm|auto|plan|full
const ( ModeConfirm, ModeAuto, ModePlan, ModeFull Mode )
func Normalize(s string) Mode   // 空/非法 → ModeConfirm
func ValidMode(s string) bool   // 严格校验（API 入参用；空串=false 由调用方走缺省）
type Verdict string // auto_proceed|need_human|deny|plan_only|unknown
const ( VerdictAuto, VerdictNeedHuman, VerdictDeny, VerdictPlanOnly, VerdictUnknown Verdict )
type OpType string // tool_call|execute_step|plan_submit
const ( OpToolCall, OpExecuteStep, OpPlanSubmit OpType )
type Decider string // rule|llm|human|system_policy
const ( DeciderRule, DeciderLLM, DeciderHuman, DeciderSystem Decider )
type Op struct { Type OpType; Mode Mode; Tool string; Risk int; Mutating bool }
type Decision struct { Verdict Verdict; Decider Decider; RuleID string; Reason string }
type Rule struct { ID string; OpTypes, Tools []string; MinRisk, MaxRisk int; Mutating *bool; Verdict Verdict; Reason string } // yaml tags
type Policy struct { AutoMaxRisk, FullMaxRisk int; Rules []Rule } // yaml tags
func DefaultPolicy() *Policy // {AutoMaxRisk:2, FullMaxRisk:3, Rules:nil}
func LoadOverrides(fsys fs.FS) (*Policy, error) // 读 _shared/operation_policy.yaml；ErrNotExist→DefaultPolicy；阈值 clamp 只降不升
type Arbiter interface { Arbitrate(ctx context.Context, op Op) (Verdict, string, error) }
type Gate struct { ... }
func NewGate(p *Policy, a Arbiter) *Gate // p nil→DefaultPolicy
func (g *Gate) Decide(ctx context.Context, op Op) Decision
```

**裁决逻辑（policy.go Decide）:**
1. 例外规则遍历（首个命中即返回）：`verdict=unknown` → 有仲裁器走仲裁（成功→DeciderLLM；失败/非法输出→`need_human` fail-safe）；无仲裁器→`need_human`。
2. 矩阵层：
   - `tool_call && Mutating` → `deny / mutating_tool_guard`（采集面 LLM 自主变异调用一律拒绝，变更必须走方案审批面——防御纵深，任何模式）
   - `tool_call`（只读）→ `auto / readonly_allowlist`
   - `execute_step` → `auto / approved_plan`（审批+token 上游已把关，审计复读）
   - `plan_submit`：plan 模式→`plan_only / plan_mode`；auto 模式 `Risk<=AutoMaxRisk`→auto 否则 need_human；full 模式 `Risk<=FullMaxRisk`→auto 否则 need_human；confirm→need_human
3. 兜底 `need_human`（未知 OpType fail-safe）。

**seed yaml**（`internal/agents/seed/_shared/operation_policy.yaml`，同内容落 `experts/_shared/`）:
```yaml
# 操作审计门策略（spec 2026-09-14-policy-modes-audit-gate-design）
# 阈值只能调低不能调高：加载时 clamp 到内置基座（调高=扩权，须改 internal/agents/seed 基座走评审）。
operation_policy:
  auto_max_risk: 2   # auto 模式系统代批的最高风险等级（L1/L2 自动，L3+ 人工）
  full_max_risk: 3   # full 模式系统代批的最高风险等级（L4 恒人工双确认）
  rules: []          # 例外规则：verdict 限 auto_proceed|need_human|deny|unknown（unknown=灰区，交仲裁插件，无仲裁器 fail-safe 升人审）
```

**packs.go 豁免**：读 `internal/agents/packs.go:455+` loadSharedDefs，找到 hard_rules.yaml 的既有豁免方式（跳过列表或类型判断），把 `operation_policy.yaml` 加入同样豁免——否则会被当平台级 AgentDef 解析炸启动。

- [ ] Step 1: 写 `policy_test.go` 失败测试：矩阵全组合表测（4 模式 × plan_submit L1-L4 + tool_call 只读/变异 + execute_step）；clamp 测试（yaml auto_max_risk=4 → 生效 2）；unknown 规则无仲裁器 → need_human；仲裁器成功/失败两路。
- [ ] Step 2: `go test ./internal/engine/policy/ 2>&1 | tail -5` → FAIL（包不存在）。
- [ ] Step 3: 实现 policy.go + overrides.go + seed yaml + packs.go 豁免。
- [ ] Step 4: `go test ./internal/engine/policy/ ./internal/agents/` 全绿；`go build ./...`。
- [ ] Step 5: 不提交（全局约束）。

### Task 2: 事件常量 + 模型列 + conf

**Files:**
- Modify: `internal/engine/eventbus/eventbus.go:82`（常量块尾）
- Modify: `internal/model/models.go`（Session:82 区域 + Automation:163 区域）
- Modify: `internal/conf/config.go:131-139`（Approval struct）+ `applyDefaults` + `validate`

**改动：**
```go
// eventbus.go 常量块尾追加：
// 操作审计门事件（spec 2026-09-14-policy-modes-audit-gate-design）：plan_submit 裁决与
// 工具调用面逐次审计留痕（verdict/decider/rule_id 随 payload）。
EventOperationAudited = "operation_audited"
```
```go
// models.go Session.TraceID 行后加：
// PolicyMode 执行策略模式（spec 2026-09-14-policy-modes-audit-gate-design）：
// confirm（缺省，变更前确认）| auto（低风险系统代批）| plan（只审不执行）| full（L1-L3 代批）。
// 空 = confirm。创建后不可变更（一期不做运行中切换，防悬空审批竞态）。
PolicyMode string `gorm:"size:16" json:"policy_mode,omitempty"`
// models.go Automation.LastSessionID 行后加：
PolicyMode string `gorm:"size:16" json:"policy_mode"` // 到点会话的执行策略模式；空=confirm
```
```go
// conf Approval struct 内追加：
// DefaultMode 会话缺省执行策略模式（请求未带 policy_mode 时；confirm|auto|plan|full，缺省 confirm）。
DefaultMode string `yaml:"default_mode"`
// LLMArbiter 灰区仲裁插件（可选）：例外规则 verdict=unknown 时才触发；默认关。
LLMArbiter struct {
    Enabled bool   `yaml:"enabled"`
    Model   string `yaml:"model"` // 空=llm.model
} `yaml:"llm_arbiter"`
// applyDefaults 追加：
if c.Approval.DefaultMode == "" { c.Approval.DefaultMode = "confirm" }
// validate 追加：
switch c.Approval.DefaultMode {
case "", "confirm", "auto", "plan", "full":
default:
    return fmt.Errorf("approval.default_mode 非法: %q（confirm|auto|plan|full）", c.Approval.DefaultMode)
}
```
- [ ] Step 1: 三处编辑 + `go build ./...` + `go test ./internal/conf/`（config_test.go 存量须仍绿）。

### Task 3: ApprovalSvc.DecideSystem（系统代批）

**Files:**
- Modify: `internal/service/approval_svc.go`（Decide 之后新增）
- Test: `internal/service/approval_svc_test.go`（存在则追加；不存在新建，参照同目录其他 _test 的 sqlite harness）

**新方法：**
```go
// DecideSystem 操作审计门的策略代批：auto/full 模式矩阵放行的审批单由策略决策而非人——
// 审批单/事件/token 与人工决策同一语义，仅 decided_by=system_policy（审计完整性零降级）。
// L4 永不代批（矩阵阈值上限 3，此处防御性再拦一道）；过期单不得批准（同 Decide 红线）。
func (s *ApprovalSvc) DecideSystem(ctx context.Context, approvalID, decision, reason string) (bool, error) {
	if decision != "approved" && decision != "rejected" {
		return false, ekiterrors.NewBadRequestError(fmt.Sprintf("decision 非法: %q（approved|rejected）", decision))
	}
	a, err := repo.GetApproval(ctx, s.db, approvalID)
	if err != nil {
		return false, err
	}
	if a.RiskLevel >= 4 {
		return false, ekiterrors.NewConflictError("L4 高危变更不允许策略代批（须人工双确认）")
	}
	if decision == "approved" && !a.ExpiresAt.After(time.Now()) {
		s.expireOne(ctx, approvalID)
		return false, ekiterrors.NewConflictError("审批单已超时过期（deny by default），不可代批")
	}
	token, tokenHash := "", ""
	if decision == "approved" {
		token = s.signToken(a)
		tokenHash = sha256Hex(token)
	}
	ok, err := repo.DecideApproval(ctx, s.db, approvalID, decision, "system_policy", "策略代批: "+reason, tokenHash)
	if err != nil || !ok {
		return ok, err
	}
	s.stopTimer(approvalID)
	if a, err := repo.GetApproval(ctx, s.db, approvalID); err == nil {
		s.emit(a, a.StepID, eventbus.EventApprovalDecided, "info",
			map[string]any{"approval_id": approvalID, "status": decision, "by": "system_policy", "policy_reason": reason})
		s.notifier.ApprovalDecided(a, decision, "system_policy")
	}
	s.notify(approvalID)
	return true, nil
}
```
**测试断言：** submit 后 DecideSystem(approved) → status=approved、`DecidedBy=="system_policy"`、ConsumeToken 成功；L4 单拒绝（Conflict）；二绝不重复核销（第二次 false）。
- [ ] Step 1: 失败测试 → Step 2: 跑红 → Step 3: 实现 → Step 4: `go test ./internal/service/ -run Approval -v` 绿。

### Task 4: runner 工具审计装饰器

**Files:**
- Create: `internal/engine/runner/audit.go`
- Modify: `internal/engine/runner/runner.go`（RunRequest 加 PolicyMode；Runner 加 auditGate/auditEmitter；toolsFor 加 req 参数并包装饰器）
- Test: `internal/engine/runner/audit_test.go`

**audit.go：**
```go
// auditTool 操作审计门装饰器（spec 2026-09-14 §5 插点二）：每次工具调用先过 Gate 裁决、
// 回调留痕，deny 即返回错误（沿工具结果通道如实降级，与 dispatch_denied 同语义）。
type auditTool struct {
	gate    *policy.Gate
	op      policy.Op
	onAudit func(policy.Op, policy.Decision)
	tool.InvokableTool
}

func (t auditTool) InvokableRun(ctx context.Context, args string, opts ...tool.Option) (string, error) {
	dec := t.gate.Decide(ctx, t.op)
	if t.onAudit != nil {
		t.onAudit(t.op, dec)
	}
	if dec.Verdict == policy.VerdictDeny {
		return "", fmt.Errorf("操作审计门拒绝该工具调用（%s: %s）", dec.RuleID, dec.Reason)
	}
	return t.InvokableTool.InvokableRun(ctx, args, opts...)
}

// WithAuditGate 装饰；gate 为 nil 原样返回（未装配审计门=存量行为）。
func WithAuditGate(g *policy.Gate, op policy.Op, onAudit func(policy.Op, policy.Decision), t tool.InvokableTool) tool.InvokableTool {
	if g == nil {
		return t
	}
	return auditTool{gate: g, op: op, onAudit: onAudit, InvokableTool: t}
}
```

**runner.go 改动：**
- `RunRequest` 加 `PolicyMode string // 会话执行策略模式（空=confirm；审计门裁决入参）`
- `Runner` 加字段 `auditGate *policy.Gate` 与 `auditEmitter func(req RunRequest, toolName string, dec policy.Decision)`；链式 `func (r *Runner) WithAudit(g *policy.Gate, emit func(RunRequest, string, policy.Decision)) *Runner`
- `toolsFor(ctx, def)` → `toolsFor(ctx, def, req RunRequest)`（唯一调用点 Run:123 同步改）；mcpTools 循环改为：
```go
for i, t := range mcpTools {
	if it, ok := t.(tool.InvokableTool); ok {
		wrapped := WithTimeoutFor(r.toolTimeout, it)
		if r.auditGate != nil && r.auditEmitter != nil {
			name := t.Name()
			op := policy.Op{Type: policy.OpToolCall, Mode: policy.Normalize(req.PolicyMode),
				Tool: name, Mutating: agentrun.IsMutatingTool(name)}
			wrapped = WithAuditGate(r.auditGate, op,
				func(_ policy.Op, dec policy.Decision) { r.auditEmitter(req, name, dec) }, wrapped)
		}
		mcpTools[i] = wrapped
	}
}
```
（import 追加 `agentrun "git.enjoye.top/enjoydream/agentkit/agentrun"` 与 policy——注意 runner.go 现有 import 里 agentrun 已存在。）

**audit_test.go：** fake InvokableTool（记录调用）；① 变异工具 + confirm 模式 → Decide=deny → 返回 error、底层未调用、onAudit 收到 deny；② 只读工具 → 透传、onAudit 收到 auto；③ gate=nil → 原样透传。
- [ ] Step 1: 失败测试 → Step 2: 跑红 → Step 3: 实现 → Step 4: `go test ./internal/engine/runner/` 绿。

### Task 5: scheduler 集成（提审代批 + plan 模式收尾 + 执行面审计）

**Files:**
- Modify: `internal/engine/scheduler/scheduler.go`（Deps 加 PolicyGate；ApprovalGate 接口加 DecideSystem；新增 PublishOperationAudited）
- Modify: `internal/engine/scheduler/plan.go`（提审链裁决 + 代批 + plan 模式收尾 + shell 工具审计包装）
- Modify: `internal/engine/scheduler/steps.go`（runAgentStep 给 RunRequest 传 PolicyMode——先读 :141 区域确认构造点）
- Test: `internal/engine/scheduler/scheduler_test.go` / `scheduler_recovery_test.go` 的 fake ApprovalGate 补 DecideSystem 方法

**scheduler.go 改动：**
```go
// ApprovalGate 接口加（Decide 之后）：
// DecideSystem 操作审计门的策略代批（auto/full 矩阵放行）：决策者=system_policy。
DecideSystem(ctx context.Context, approvalID, decision, reason string) (bool, error)

// Deps 加（Gate 字段后）：
PolicyGate *policy.Gate // 操作审计门（spec 2026-09-14）；nil=内置缺省门（confirm 语义）

// Scheduler 方法：
// policyGate 缺省门兜底（tests 直构 &Scheduler{} 时 Deps 未装配）。
func (s *Scheduler) policyGate() *policy.Gate {
	if g := s.d().PolicyGate; g != nil {
		return g
	}
	return policy.NewGate(nil, nil)
}

// PublishOperationAudited 工具面审计事件出口（runner auditEmitter 回调；SSE+落库同 pub 语义）。
func (s *Scheduler) PublishOperationAudited(sessionID, caseID string, stepID uint64, tool string, dec policy.Decision, mode policy.Mode) {
	s.pub(sessionID, caseID, &stepID, eventbus.EventOperationAudited, "info", map[string]any{
		"op_type": "tool_call", "tool": tool, "mode": string(mode),
		"verdict": string(dec.Verdict), "decider": string(dec.Decider),
		"rule_id": dec.RuleID, "reason": dec.Reason,
	})
}
```

**plan.go planAndApprove 改动**（ Submit + approval_requested 事件之后、AwaitDecision 之前插入）：
```go
mode := policy.Normalize(sess.PolicyMode)
dec := s.policyGate().Decide(ctx, policy.Op{Type: policy.OpPlanSubmit, Mode: mode, Risk: llmRisk})
s.pub(sess.SessionID, sess.CaseID, &apStep.ID, eventbus.EventOperationAudited, "info", map[string]any{
	"op_type": "plan_submit", "mode": string(mode), "verdict": string(dec.Verdict),
	"decider": string(dec.Decider), "rule_id": dec.RuleID, "reason": dec.Reason,
	"risk_level": llmRisk, "request_type": plan.RequestType,
})
if dec.Verdict == policy.VerdictAuto {
	if ok, derr := s.d().Gate.DecideSystem(ctx, approvalID, "approved", dec.Reason); derr != nil || !ok {
		s.logf("策略代批未落（回退人工审批）: approval=%s ok=%v err=%v", approvalID, ok, derr)
	}
}
```
`switch status { case "approved":` 分支改为：
```go
case "approved":
	if mode == policy.ModePlan {
		return s.finalizePlanOnly(ctx, sess, plan, plan.Summary)
	}
	return s.executeAndVerify(ctx, sess, planStep.ID, approvalID, plan, execToken)
```

**新函数 finalizePlanOnly（plan.go 尾部）：**
```go
// finalizePlanOnly 计划模式的批准收尾：方案获批但不执行（token 已签不消费，一次性 HMAC
// 无副作用，随审批单 approved 终态存在）。会话照常 succeeded，报告 Summary 标注未执行——
// 前端「以此方案执行」用方案文本组装新会话（confirm 缺省）再走完整治理链。
func (s *Scheduler) finalizePlanOnly(ctx context.Context, sess *model.Session, plan *protocol.Report, _ string) (*protocol.Report, error) {
	marked := *plan
	marked.Summary = strings.TrimSpace(marked.Summary) + "；【计划模式】方案已批准、未执行（执行请以此方案新发起会话）"
	return &marked, nil
}
```
（协议字段名 Summary 以 protocol.Report 实际字段为准，实现时核对；Render(final) 在 HandleTask 收尾自动落 FinalReport，无需额外写库。）

**executeAndVerify shell 工具审计包装**（plan.go:183 WithTimeoutFor 之后）：
```go
inv = runner.WithAuditGate(s.policyGate(),
	policy.Op{Type: policy.OpExecuteStep, Mode: policy.Normalize(sess.PolicyMode), Tool: "shell_execute", Mutating: true},
	func(op policy.Op, dec policy.Decision) {
		s.pub(sess.SessionID, sess.CaseID, &execStep.ID, eventbus.EventOperationAudited, "info", map[string]any{
			"op_type": "execute_step", "tool": op.Tool, "mode": string(op.Mode),
			"verdict": string(dec.Verdict), "decider": string(dec.Decider),
			"rule_id": dec.RuleID, "reason": dec.Reason,
		})
	}, inv)
```

**steps.go**：runAgentStep 内 `runner.RunRequest{...}` 构造处加 `PolicyMode: sess.PolicyMode`。

**runner auditEmitter 装配**（Task 7 main.go 里做；scheduler_test 若直构 Runner 需相应处理——仅当测试用到审计路径）。

**fake Gate 修补**：`grep -n "AwaitDecision" internal/engine/scheduler/*_test.go` 找到 fake ApprovalGate 实现，补 `func (f *fakeGate) DecideSystem(...) (bool, error) { return false, nil }`（fake 缺省不代批，行为与存量测试一致）。

- [ ] Step 1: 改接口+实现；Step 2: `go build ./... && go test ./internal/engine/scheduler/ ./internal/service/`（存量全绿=回归保证；新增 plan 模式调度测试视 harness 成本决定，e2e A43 兜底）。

### Task 6: main.go 装配（Gate 构造 + emitter + 仲裁插件决策）

**Files:**
- Modify: `main.go`（ApprovalSvc/Runner/Scheduler 装配区，先 grep 定位 NewRunner/NewApprovalSvc/New Scheduler）

**改动：**
```go
// 操作审计门：experts/_shared/operation_policy.yaml 外置策略（缺文件=内置基座；解析失败 fail-fast）
pol, err := policy.LoadOverrides(os.DirFS(cfg.Experts.Dir))
if err != nil { log.Fatalf("操作审计门策略加载失败: %v", err) }
policyGate := policy.NewGate(pol, nil) // LLMArbiter 插件：v1 仅接口+fail-safe，无 LLM 适配器（拍板④默认关）；enabled=true 启动告警不阻塞
if cfg.Approval.LLMArbiter.Enabled { log.Warnf("approval.llm_arbiter.enabled=true 但仲裁适配器未接线（v1），灰区规则将 fail-safe 升人审") }
// Scheduler 创建后：
runner.WithAudit(policyGate, func(req runner.RunRequest, toolName string, dec policy.Decision) {
	sched.PublishOperationAudited(req.SessionID, req.CaseID, req.StepID, toolName, dec, policy.Normalize(req.PolicyMode))
})
// Deps{..., PolicyGate: policyGate}
```
（Runner 与 Scheduler 构造顺序以 main.go 实际为准：先 sched 后 runner 则 emitter 在 runner.WithAudit 闭包里引用 sched 变量即可，Go 闭包允许前向引用已声明变量——若声明顺序相反，把 WithAudit 挪到 sched 构造之后调用。）
- [ ] Step 1: 装配 + `go build ./...`；Step 2: 冒烟 `BQ_LLM_MOCK=1 BQ_SERVER_PORT=8935 BQ_SQLITE_PATH=data-smoke-8935/bianque.db go run . -env local` 启动无错、`experts/_shared/operation_policy.yaml` 被 seed 落盘。

### Task 7: IDL + handler + service 签名（API 面）

**Files:**
- Modify: `idl/session.thrift`（CreateSessionReq 加 `5: optional string policy_mode (api.json="policy_mode")`；SessionView 加 `16: string policy_mode (api.json="policy_mode")`）
- Modify: `idl/automation.thrift`（AutomationSpecReq 加 `11: optional string policy_mode`；AutomationView 加 `21: string policy_mode`）
- Run: `make idl-gen`（hz update；optional → *string）
- Modify: `biz/handler/bianque/bianque_api.go`（CreateSession :65、CreateAutomation 透传；解引用 nil-safe）
- Modify: `biz/handler/bianque/views.go`（toSessionView/toAutomationView 补 policy_mode；确认 toApprovalView 已映射 decided_by）
- Modify: `internal/service/session_svc.go`（Create 加参数 policyMode string；校验：非空须 policy.ValidMode，空→s.defaultMode；`WithDefaultMode` 链式注入 conf.Approval.DefaultMode）
- Modify: `internal/service/automation_svc.go` + `automation_runner.go`（创建入参加 policy_mode 落列；fireSession 传给 SessionSvc.Create——先读 automation_runner.go:274 区域）
- Test: `biz/handler/bianque/contract_test.go` 存量契约测试必须绿

**session_svc.Create 校验块（expertSlug 校验后）：**
```go
policyMode = strings.TrimSpace(policyMode)
if policyMode == "" {
	policyMode = s.defaultMode
}
if !policy.ValidMode(policyMode) {
	return nil, ekiterrors.NewBadRequestError(fmt.Sprintf("policy_mode 非法: %q（confirm|auto|plan|full）", policyMode))
}
```
Session 构造加 `PolicyMode: policyMode`。handler 侧解引用：`pm := ""; if req.PolicyMode != nil { pm = *req.PolicyMode }`。
- [ ] Step 1: IDL 编辑 + `make idl-gen`；Step 2: handler/views/service/automation 改造；Step 3: `go build ./... && go test ./internal/... ./biz/...` 绿。

### Task 8: 前端

**Files:**
- Modify: `web/src/types/api.ts`（SessionView + policy_mode；AutomationSpec + policy_mode；确认 ApprovalView.decided_by 存在）
- Modify: `web/src/api/sessions.ts`（createSession 加第 5 参 policyMode?: string）
- Modify: `web/src/components/session/CreateSessionModal.tsx`（Form 加模式 Select：变更前确认 confirm/自动执行 auto/计划模式 plan/完全访问 full，默认 confirm；auto/full 附风险说明；提交透传）
- Modify: `web/src/components/automation/AutomationFormDrawer.tsx`（同款 Select + spec.policy_mode）
- Modify: `web/src/components/session/SessionHeader.tsx`（policy_mode && !=confirm 时 Tag：auto=gold「自动执行」/plan=purple「计划模式」/full=red「完全访问」，照 pinned_expert Tag 形态 L106-112）
- Modify: `web/src/components/approvals/ApprovalsView.tsx`（决策列 decided_by==='system_policy' → blue Tag「系统代批」，照 L163-171 既有条件 Tag 形态）+ `web/src/components/timeline/ApprovalCard.tsx`（决策人行同判）
- Modify: `web/src/types/domain.ts`（EVENT_TYPES 追加 'operation_audited'）+ `web/src/utils/timeline.ts`（buildTimeline 加 case：notice 卡，标题「操作审计」，描述 `${tool||op_type} → ${verdict 映射中文}（${rule_id}）`）+ `web/src/components/timeline/EventTimeline.tsx`（新 kind 映射，复用 notice 渲染）

verdict 中文映射：auto_proceed=自动放行 / need_human=升级人审 / deny=拒绝 / plan_only=只审不执行。
- [ ] Step 1: 类型与 api 封装；Step 2: 五个组件；Step 3: `make console-build`（pnpm，禁 npm）+ `cd web && pnpm vitest run` 存量绿。

### Task 9: e2e 场景 A40-A44

**Files:**
- Modify: `scripts/e2e-acceptance.sh`（A39 块之后、pkill 之前追加；先读 A16 MOCK_PLAN 夹具 L36-37/L187，把夹具 request_type 调成 `package_install`（L3）以满足 A41/A42 的分档断言；若现有夹具 request_type 已是 L3 则不动）

**场景（照 A1 样例用 curl+wait_session+events 辅助函数）：**
- A40 confirm 缺省回归：不带 policy_mode 创建 + MOCK_PLAN → 断言进入 waiting_approval（未被代批）→ decide API 批准 → succeeded；`decided_by` 非 system_policy。
- A41 auto 升人审：`"policy_mode":"auto"` 创建（夹具 L3 > auto_max_risk=2）→ 断言 waiting_approval 且 bq_approval.decided_by ≠ system_policy → 人工批准 → succeeded。
- A42 full 代批闭环：`"policy_mode":"full"` 创建（L3 ≤ full_max_risk=3）→ **不调用 decide**，断言直接 succeeded；sqlite 查 `decided_by='system_policy'`；`events` 断言存在 `operation_audited` 且 payload 含 `"verdict":"auto_proceed"`；A16 真执行链可用则加断言 execute_step 审计事件存在。
- A43 plan 只审不执行：`"policy_mode":"plan"` 创建 → waiting_approval → decide 批准 → succeeded；`steps_of` 断言无 execute 环节；final_report 含「计划模式」标注。
- A44 automation 无人值守：POST /automations/create 带 `"policy_mode":"full"`（run_at 未来 5s 或 trigger-now API）→ 等 last_session 的会话 succeeded 且无人工决策；automation_view 回读 policy_mode=full。

- [ ] Step 1: 读脚本夹具区+辅助函数 → Step 2: 追加五段 → Step 3: `BQ_E2E_PORT=8933 make e2e`（先 `lsof -i :8900` 确认用户实例未被触碰）全绿（存量 A1-A39 + 新 A40-A44）。

### Task 10: 收尾验证

- [ ] `go build ./... && go vet ./... && go test ./internal/... ./biz/...` 全绿
- [ ] U+FFFD 自检：`grep -rn $'\uFFFD' internal/ web/src/ idl/ scripts/ | wc -l` = 0
- [ ] 汇总改动文件清单（含与批次十七交叠文件标注），汇报用户统一提交

## Self-Review 记录

- Spec 覆盖：§2 语义（T1/T3/T5）、§3 矩阵+红线（T1 矩阵；黑名单/P0/server 门零改动=天然不可绕过）、§4 数据模型与 API（T2/T7）、§5 插点（T4/T5）、§6 plan 模式（T5 finalizePlanOnly）、§7 自动化（T7/T9-A44）、§8 前端（T8）、§9 测试（T1-T4 单测、T9 e2e）。spec §9 的 A43「红线不可绕过 e2e」调整：MOCK_PLAN 夹具全局唯一无法同批构造 L4 场景，黑名单是提审前既有代码路径（gate 之前），改由 T1 单测覆盖矩阵 deny + 黑名单回归由存量 e2e 保证——偏差已接受。
- 类型一致性：DecideSystem 签名在三处（接口/实现/调用）一致 `(ctx, approvalID, decision, reason string) (bool, error)`；Decision 四字段名全计划统一 Verdict/Decider/RuleID/Reason。
- 已知风险：protocol.Report.Summary 字段名与 Render 行为需在 T5 实现时核对；automation API 的 trigger-now 端点形态需在 T9 实现时读 automation.thrift 确认。
