package agents

// policy_matrix_contract_test.go -- M1c judgment-table contract (spec
// 2026-12-02-loopforge section 4.3 / docs/POLICY_MODE_MATRIX.md):
// mode x risk FULL matrix pinned against the REAL seed baseline
// (internal/agents/seed/_shared/operation_policy.yaml) x upstream matrix
// (toolgate policy.Gate.Decide). Any drift on either side turns this red.
// Hard boundaries (only-tighten): L4 never exempted; thresholds clamped.

import (
	"os"
	"testing"

	"github.com/oagentkit/toolgate/policy"
)

// loadSeedGate load the judgment gate from the in-repo seed baseline (the
// same file the production clamp consumes; deployment copies may only
// tighten).
func loadSeedGate(t *testing.T) (*policy.Gate, *policy.Policy) {
	t.Helper()
	p, err := policy.LoadOverrides(os.DirFS("seed"), "_shared/operation_policy.yaml")
	if err != nil {
		t.Fatalf("load seed operation_policy.yaml: %v", err)
	}
	return policy.NewGate(p, nil), p
}

func planSubmit(mode policy.Mode, risk int) policy.Op {
	m := policy.Normalize(string(mode))
	return policy.Op{Type: policy.OpPlanSubmit, Mode: m, Risk: risk}
}

// TestPolicyMatrixFullTable mode x risk full table (section 2 of the doc).
func TestPolicyMatrixFullTable(t *testing.T) {
	gate, _ := loadSeedGate(t)
	cases := []struct {
		mode   policy.Mode
		risk   int
		want   policy.Verdict
		ruleID string
	}{
		// confirm: everything human
		{policy.ModeConfirm, 1, policy.VerdictNeedHuman, "confirm_default"},
		{policy.ModeConfirm, 2, policy.VerdictNeedHuman, "confirm_default"},
		{policy.ModeConfirm, 3, policy.VerdictNeedHuman, "confirm_default"},
		{policy.ModeConfirm, 4, policy.VerdictNeedHuman, "confirm_default"},
		// auto: L1-L2 delegated, L3+ human (seed auto_max_risk=2)
		{policy.ModeAuto, 1, policy.VerdictAuto, "auto_matrix"},
		{policy.ModeAuto, 2, policy.VerdictAuto, "auto_matrix"},
		{policy.ModeAuto, 3, policy.VerdictNeedHuman, "auto_matrix"},
		{policy.ModeAuto, 4, policy.VerdictNeedHuman, "auto_matrix"},
		// plan: review-only across the board
		{policy.ModePlan, 1, policy.VerdictPlanOnly, "plan_mode"},
		{policy.ModePlan, 4, policy.VerdictPlanOnly, "plan_mode"},
		// full: L1-L3 delegated, L4 human (seed full_max_risk=3; H1)
		{policy.ModeFull, 1, policy.VerdictAuto, "full_matrix"},
		{policy.ModeFull, 2, policy.VerdictAuto, "full_matrix"},
		{policy.ModeFull, 3, policy.VerdictAuto, "full_matrix"},
		{policy.ModeFull, 4, policy.VerdictNeedHuman, "full_matrix"},
	}
	for _, tc := range cases {
		dec := gate.Decide(t.Context(), planSubmit(tc.mode, tc.risk))
		if dec.Verdict != tc.want || dec.RuleID != tc.ruleID {
			t.Fatalf("plan_submit mode=%s risk=%d: want %s/%s got %s/%s (%s)",
				tc.mode, tc.risk, tc.want, tc.ruleID, dec.Verdict, dec.RuleID, dec.Reason)
		}
	}
}

// TestPolicyMatrixL4NeverExempted H1: no mode delegates L4 plan_submit.
func TestPolicyMatrixL4NeverExempted(t *testing.T) {
	gate, _ := loadSeedGate(t)
	for _, mode := range []policy.Mode{policy.ModeConfirm, policy.ModeAuto, policy.ModePlan, policy.ModeFull} {
		dec := gate.Decide(t.Context(), planSubmit(mode, 4))
		if dec.Verdict == policy.VerdictAuto {
			t.Fatalf("L4 must never be system-delegated: mode=%s verdict=%s", mode, dec.Verdict)
		}
	}
}

// TestPolicyThresholdsPinnedToSeed H7: seed baseline thresholds, clamp direction.
func TestPolicyThresholdsPinnedToSeed(t *testing.T) {
	_, p := loadSeedGate(t)
	if p.AutoMaxRisk != 2 {
		t.Fatalf("auto_max_risk want 2 (seed baseline), got %d", p.AutoMaxRisk)
	}
	if p.FullMaxRisk != 3 {
		t.Fatalf("full_max_risk want 3 (seed baseline), got %d", p.FullMaxRisk)
	}
}

// TestPolicyExecuteAndToolFaces section 3: execute_step + tool_call red lines.
func TestPolicyExecuteAndToolFaces(t *testing.T) {
	gate, _ := loadSeedGate(t)
	// execute_step under plan = never (no approved plan can exist)
	dec := gate.Decide(t.Context(), policy.Op{Type: policy.OpExecuteStep,
		Mode: policy.Normalize(string(policy.ModePlan)), Risk: 2})
	if dec.Verdict != policy.VerdictNeedHuman || dec.RuleID != "plan_mode_no_exec" {
		t.Fatalf("plan-mode execute must be need_human, got %s/%s", dec.Verdict, dec.RuleID)
	}
	// execute_step other modes = audit-replay pass
	for _, mode := range []policy.Mode{policy.ModeConfirm, policy.ModeAuto, policy.ModeFull} {
		dec := gate.Decide(t.Context(), policy.Op{Type: policy.OpExecuteStep,
			Mode: policy.Normalize(string(mode)), Risk: 4})
		if dec.Verdict != policy.VerdictAuto || dec.RuleID != "approved_plan" {
			t.Fatalf("execute_step mode=%s want approved_plan auto, got %s/%s", mode, dec.Verdict, dec.RuleID)
		}
	}
	// tool_call red lines (H8): nil = fail-safe; true = deny any mode; false = pass
	mut := func(b *bool) policy.Op {
		return policy.Op{Type: policy.OpToolCall, Mode: policy.Normalize(string(policy.ModeFull)), Mutating: b}
	}
	dec = gate.Decide(t.Context(), mut(nil))
	if dec.Verdict != policy.VerdictNeedHuman || dec.RuleID != "mutating_unclassified" {
		t.Fatalf("nil mutating want need_human, got %s/%s", dec.Verdict, dec.RuleID)
	}
	mtrue := true
	dec = gate.Decide(t.Context(), mut(&mtrue))
	if dec.Verdict != policy.VerdictDeny || dec.RuleID != "mutating_tool_guard" {
		t.Fatalf("mutating=true want deny, got %s/%s", dec.Verdict, dec.RuleID)
	}
	mfalse := false
	dec = gate.Decide(t.Context(), mut(&mfalse))
	if dec.Verdict != policy.VerdictAuto || dec.RuleID != "not_classified_as_mutating" {
		t.Fatalf("mutating=false want auto, got %s/%s", dec.Verdict, dec.RuleID)
	}
}
