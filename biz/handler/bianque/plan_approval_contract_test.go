package bianque

// plan_approval_contract_test.go — 批F1 plan 档契约钉（ux-paradigms 任务 F1）。
//
// 三断言 + 引擎分支钉（批D-H 计划 docs/superpowers/plans/2026-12-02-ux-overhaul-paradigms.md F1）：
//
//  ①批724 案底回归钉（sess-1120-vc2ezmxx / sess-1126-vdr34ukn）：提审单 request_type
//    非空——引擎侧归一（plan.normalizePlanRequestType）已清偿大半，本钉补**审批面单点
//    兜底**：ApprovalSvc.Submit 收到空 request_type 时缺省 "plan"，空值 400 打死整轮
//    的洞在唯一收口点永不再开；wire 面 GET 审批单 request_type=="plan" 透出（F2 计划卡
//    按 request_type=plan 分派的事实源）。
//  ②execute 契约（deny-by-default）：`execute=true` 仅受理 request_type=plan 的单——
//    plan 单受理并落 `approval_execute_requested` 意图帧（批C3 delegate 同款零 DDL
//    事件投影）；非 plan 单（tune）传 execute=true → 400 + REQ_INVALID（error_code
//    信封对齐批740）；execute 缺省=false=现状不执行（FinalizePlanOnly 语义零漂移）。
//  ③拒绝回修订钉：直派 plan 单被拒后引擎进一轮修订重提（复用 PlanAndApprove 既有
//    reviseNote 循环形态，上限 1 次防打转）——修订指令携带驳回意见、修订方案与驳回
//    版本 plan_hash 一致即拒提；二次拒绝按现状收口（返回报告，会话照常收尾）。
//  ④引擎分支钉（Step 5）：plan 档获批读 execute 意图投影——命中且方案带执行面走
//    ExecuteAndVerify（凭据核销+执行+验证）；未命中保持 FinalizePlanOnly。
//
// 夹具范式：error_code_contract_test.go「真 hertz 路由 + 隔离内存库」同款；引擎侧
// 用 plan.Core 测试替身（recovery_test.go fakeCore 同款形态——嵌入契约接口，未覆写
// 方法被调即 panic=「不该走到这条路」的信号）。

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cloudwego/hertz/pkg/app/server"
	"github.com/cloudwego/hertz/pkg/common/ut"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/dispatch"
	"git.enjoye.top/enjoydream/bianque/internal/engine/events"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/plan"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service"
	"git.enjoye.top/enjoydream/bianque/internal/service/common"
	"git.enjoye.top/enjoydream/bianque/internal/service/servicetest"
	"github.com/oagentkit/toolgate/policy"
	"github.com/yi-nology/goagent-kernel/eventbus"
	"github.com/yi-nology/goagent-kernel/protocol"
)

// kindApprovalExecuteRequested 批F1 意图帧 wire 值（= events.KindApprovalExecuteRequested；
// 测试钉 wire 字面量——契约面是落库值，实现常量改名时此处红，防止静默漂移）。
const kindApprovalExecuteRequested = "approval_execute_requested"

// ── ①批724 回归钉：提审单 request_type 非空（审批面单点兜底 + wire 透出）─────────

func TestPlanSubmitRequestTypePinned(t *testing.T) {
	ctx := context.Background()
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.Approval{}, &model.Event{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	bus := eventbus.New()
	svc := service.NewApprovalSvc(db, bus, time.Hour, "test-secret")
	old := deps
	t.Cleanup(func() { deps = old })
	deps = Deps{DB: db, Approvals: svc}

	sess := &model.Session{SessionID: "sess-f1-pin", CaseID: "case-f1-pin", Entry: "incident",
		Status: model.SessionRunning, PolicyMode: "plan", Host: "h1"}
	if err := repo.CreateSession(ctx, db, sess); err != nil {
		t.Fatalf("建会话: %v", err)
	}
	step := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID, Seq: 1,
		AgentSlug: "workflow/heal-plan", StepType: "plan", Status: "succeeded"}
	if err := repo.CreateStep(ctx, db, step); err != nil {
		t.Fatalf("建环节: %v", err)
	}
	// 批724 案底形态：报告缺 request_type（空值）且 requires_approval=true。
	planReport := &protocol.Report{Summary: "巡检修复计划",
		Recommendation: &protocol.Rec{Action: protocol.ActionTune,
			Steps: protocol.StringList{"echo ok"}, RequiresExecution: true, RequiresApproval: true}}

	id, err := svc.Submit(ctx, sess, step, planReport, 2, nil)
	if err != nil {
		t.Fatalf("空 request_type 提审不得 400 打死整轮（批724 案底 sess-1120-vc2ezmxx / sess-1126-vdr34ukn）: %v", err)
	}
	row, err := repo.GetApproval(ctx, db, id)
	if err != nil {
		t.Fatalf("读审批单: %v", err)
	}
	if strings.TrimSpace(row.RequestType) == "" {
		t.Fatalf("提审单 request_type 必须非空（审批面兜底缺省 plan），实得 %q", row.RequestType)
	}
	if row.RequestType != "plan" {
		t.Fatalf("空 request_type 应兜底为 plan（与引擎归一缺省同口径），实得 %q", row.RequestType)
	}

	// wire 透出：F2 计划卡按 view.request_type=="plan" 分派。
	h := server.New()
	h.GET("/api/v1/approvals/:approval_id", GetApproval)
	w := ut.PerformRequest(h.Engine, http.MethodGet, "/api/v1/approvals/"+id, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET 审批单应 200，实得 %d: %s", w.Code, w.Body.String())
	}
	env := decodeEnvelope(t, w.Body.Bytes())
	data, _ := env["data"].(map[string]any)
	if data == nil || data["request_type"] != "plan" {
		t.Fatalf("审批单 wire 面应透出 request_type=plan，信封: %#v", env)
	}

	// 非 plan 类型不受兜底影响：报告已填 tune 原样保留。
	planReport.RequestType = "tune"
	id2, err := svc.Submit(ctx, sess, step, planReport, 2, nil)
	if err != nil {
		t.Fatalf("tune 提审: %v", err)
	}
	row2, _ := repo.GetApproval(ctx, db, id2)
	if row2.RequestType != "tune" {
		t.Fatalf("已填 request_type 不得改写，实得 %q", row2.RequestType)
	}
}

// ── ②execute 契约：plan 单受理 / 非 plan 单 400+REQ_INVALID / 缺省不执行 ────────

func TestPlanDecideExecuteContract(t *testing.T) {
	ctx := context.Background()
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.Approval{}, &model.Event{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	bus := eventbus.New()
	svc := service.NewApprovalSvc(db, bus, time.Hour, "test-secret")
	old := deps
	t.Cleanup(func() { deps = old })
	deps = Deps{DB: db, Approvals: svc}
	h := server.New()
	h.POST("/api/v1/approvals/:approval_id/decide", Decide)

	mkApproval := func(id, reqType string) {
		t.Helper()
		if err := repo.CreateApproval(ctx, db, &model.Approval{
			ApprovalID: id, SessionID: "sess-f1-exec", CaseID: "case-f1-exec", PlanHash: "hash-" + id,
			RequestType: reqType, RiskLevel: 2, Status: model.ApprovalPending,
			ExpiresAt: time.Now().Add(time.Hour),
		}); err != nil {
			t.Fatalf("落审批单 %s: %v", id, err)
		}
	}
	execFrames := func() []model.Event {
		t.Helper()
		evs, err := repo.ListEventsByType(ctx, db, "sess-f1-exec", kindApprovalExecuteRequested, 10)
		if err != nil {
			t.Fatalf("读意图帧: %v", err)
		}
		return evs
	}
	frameFor := func(approvalID string) bool {
		for _, ev := range execFrames() {
			var p struct {
				ApprovalID string `json:"approval_id"`
			}
			if json.Unmarshal(ev.Payload, &p) == nil && p.ApprovalID == approvalID {
				return true
			}
		}
		return false
	}
	rowStatus := func(id string) string {
		t.Helper()
		row, err := repo.GetApproval(ctx, db, id)
		if err != nil {
			t.Fatalf("读审批单 %s: %v", id, err)
		}
		return row.Status
	}

	// (a) plan 单 + execute=true：受理 → 200 + 意图帧落投影（引擎分支的事实源）。
	mkApproval("ap-plan-f1", "plan")
	w := ut.PerformRequest(h.Engine, http.MethodPost, "/api/v1/approvals/ap-plan-f1/decide",
		&ut.Body{Body: strings.NewReader(`{"decision":"approved","execute":true}`), Len: 38},
		ut.Header{Key: "Content-Type", Value: "application/json"})
	if w.Code != http.StatusOK {
		t.Fatalf("plan 单 execute=true 应受理 200，实得 %d: %s", w.Code, w.Body.String())
	}
	if rowStatus("ap-plan-f1") != model.ApprovalApproved {
		t.Fatalf("plan 单 execute=true 应落 approved，实得 %s", rowStatus("ap-plan-f1"))
	}
	if !frameFor("ap-plan-f1") {
		t.Fatalf("plan 单 execute=true 应落 %s 意图帧（引擎读取的事实源）", kindApprovalExecuteRequested)
	}

	// (b) 非 plan 单（tune）+ execute=true：400 + REQ_INVALID（批740 信封口径）。
	mkApproval("ap-tune-f1", "tune")
	w = ut.PerformRequest(h.Engine, http.MethodPost, "/api/v1/approvals/ap-tune-f1/decide",
		&ut.Body{Body: strings.NewReader(`{"decision":"approved","execute":true}`), Len: 38},
		ut.Header{Key: "Content-Type", Value: "application/json"})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("非 plan 单 execute=true 应 400，实得 %d: %s", w.Code, w.Body.String())
	}
	env := decodeEnvelope(t, w.Body.Bytes())
	if env["error_code"] != "REQ_INVALID" {
		t.Fatalf("非 plan 单 execute=true 应 error_code=REQ_INVALID（批740 信封口径），信封: %#v", env)
	}
	if rowStatus("ap-tune-f1") != model.ApprovalPending {
		t.Fatalf("校验拒绝后 tune 单必须仍 pending，实得 %s", rowStatus("ap-tune-f1"))
	}
	if frameFor("ap-tune-f1") {
		t.Fatalf("被拒请求不得落意图帧")
	}

	// (c) deny-by-default 回归钉：plan 单不带 execute → 现状收尾，无意图帧。
	mkApproval("ap-plan-f1-default", "plan")
	w = ut.PerformRequest(h.Engine, http.MethodPost, "/api/v1/approvals/ap-plan-f1-default/decide",
		&ut.Body{Body: strings.NewReader(`{"decision":"approved"}`), Len: 23},
		ut.Header{Key: "Content-Type", Value: "application/json"})
	if w.Code != http.StatusOK {
		t.Fatalf("缺省批准应 200，实得 %d: %s", w.Code, w.Body.String())
	}
	if frameFor("ap-plan-f1-default") {
		t.Fatalf("缺省（execute=false）不得落意图帧——现状 FinalizePlanOnly 语义零漂移")
	}

	// (d) delegate + execute 互斥（批F1 fix I-1②）：委派不是决策（单据保持 pending、
	// 不签执行 token），execute 意图无承载点——静默丢弃=参数被忽略的哑错误，显式
	// 400 + REQ_INVALID（与「非 plan 单 execute=true」同一互斥拒绝口径）。
	mkApproval("ap-plan-f1-delegate", "plan")
	w = ut.PerformRequest(h.Engine, http.MethodPost, "/api/v1/approvals/ap-plan-f1-delegate/decide",
		&ut.Body{Body: strings.NewReader(`{"decision":"delegate","execute":true,"delegate_to":"bob"}`), Len: 58},
		ut.Header{Key: "Content-Type", Value: "application/json"})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("delegate+execute 组合应 400 拒收（互斥参数显式拒），实得 %d: %s", w.Code, w.Body.String())
	}
	env = decodeEnvelope(t, w.Body.Bytes())
	if env["error_code"] != "REQ_INVALID" {
		t.Fatalf("delegate+execute 应 error_code=REQ_INVALID，信封: %#v", env)
	}
	if rowStatus("ap-plan-f1-delegate") != model.ApprovalPending {
		t.Fatalf("互斥拒收后单据必须仍 pending（委派未发生），实得 %s", rowStatus("ap-plan-f1-delegate"))
	}
}

// TestPlanDecideExecuteL4TwoStrikeContract 批F1 fix I-1：L4 双确认×execute 契约钉。
//
// 合同显性化：意图帧只在「落定 approved 终态的那一击」携带 execute=true 才生效——
// 第一击是对上游 MarkL4First 的首确认受理（ok=true 但单仍 pending，非终态），刻意
// 不落帧（帧语义=终态 approved 的执行意图，抢跑会让第二击否决不了第一击的 execute）；
// 因此 **第二击必须再次携带 execute=true**，否则第一击的意图静默丢弃、引擎回落
// plan-only（FinalizePlanOnly 兜底由引擎钉 TestPlanModeApprovedWithoutIntentFinalizesOnly
// 合围）。三个分支全钉：
//
//	(a) 第一击 approve+execute：受理 200、单仍 pending、L4FirstAt 落定、无意图帧（正确形态）；
//	(b) 第二击 approve+execute：终态 approved + 意图帧落定（执行分支生效）；
//	(c) 第二击 approve 不带 execute：终态 approved + 无意图帧（意图丢弃=plan-only，合同内行为）。
func TestPlanDecideExecuteL4TwoStrikeContract(t *testing.T) {
	ctx := context.Background()
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.Approval{}, &model.Event{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	bus := eventbus.New()
	svc := service.NewApprovalSvc(db, bus, time.Hour, "test-secret")
	old := deps
	t.Cleanup(func() { deps = old })
	deps = Deps{DB: db, Approvals: svc}
	h := server.New()
	h.POST("/api/v1/approvals/:approval_id/decide", Decide)

	const phrase = "确认执行 plan" // = gapproval.L4Phrase("plan")（上游 store.go:162）
	mkL4Plan := func(id string) {
		t.Helper()
		if err := repo.CreateApproval(ctx, db, &model.Approval{
			ApprovalID: id, SessionID: "sess-f1-l4", CaseID: "case-f1-l4", PlanHash: "hash-" + id,
			RequestType: "plan", RiskLevel: 4, Status: model.ApprovalPending, // RiskL4=4
			ExpiresAt: time.Now().Add(time.Hour),
		}); err != nil {
			t.Fatalf("落 L4 plan 审批单 %s: %v", id, err)
		}
	}
	decide := func(id, body string, n int) *ut.ResponseRecorder {
		t.Helper()
		return ut.PerformRequest(h.Engine, http.MethodPost, "/api/v1/approvals/"+id+"/decide",
			&ut.Body{Body: strings.NewReader(body), Len: n},
			ut.Header{Key: "Content-Type", Value: "application/json"})
	}
	rowOf := func(id string) *model.Approval {
		t.Helper()
		row, err := repo.GetApproval(ctx, db, id)
		if err != nil {
			t.Fatalf("读审批单 %s: %v", id, err)
		}
		return row
	}
	frameFor := func(approvalID string) bool {
		t.Helper()
		evs, err := repo.ListEventsByType(ctx, db, "sess-f1-l4", kindApprovalExecuteRequested, 10)
		if err != nil {
			t.Fatalf("读意图帧: %v", err)
		}
		for _, ev := range evs {
			var p struct {
				ApprovalID string `json:"approval_id"`
			}
			if json.Unmarshal(ev.Payload, &p) == nil && p.ApprovalID == approvalID {
				return true
			}
		}
		return false
	}

	// (a)(b) 同一张单走完两击：第二击带 execute → 意图帧落定生效。
	mkL4Plan("ap-l4-exec")
	w := decide("ap-l4-exec", `{"decision":"approved","execute":true,"confirm_phrase":"`+phrase+`"}`, 75)
	if w.Code != http.StatusOK {
		t.Fatalf("L4 第一击（带短语+execute）应受理 200，实得 %d: %s", w.Code, w.Body.String())
	}
	first := rowOf("ap-l4-exec")
	if first.Status != model.ApprovalPending || first.L4FirstAt == nil {
		t.Fatalf("L4 第一击应=首确认受理（仍 pending + L4FirstAt 落定），实得 status=%s l4_first_at=%v",
			first.Status, first.L4FirstAt)
	}
	if frameFor("ap-l4-exec") {
		t.Fatalf("第一击非终态不得落意图帧（帧语义=approved 终态的执行意图）")
	}
	w = decide("ap-l4-exec", `{"decision":"approved","execute":true,"confirm_phrase":"`+phrase+`"}`, 75)
	if w.Code != http.StatusOK {
		t.Fatalf("L4 第二击（带短语+execute）应 200，实得 %d: %s", w.Code, w.Body.String())
	}
	if rowOf("ap-l4-exec").Status != model.ApprovalApproved {
		t.Fatalf("L4 第二击应落 approved 终态，实得 %s", rowOf("ap-l4-exec").Status)
	}
	if !frameFor("ap-l4-exec") {
		t.Fatalf("第二击携带 execute=true 必须落意图帧（执行分支生效——「第二击必须带 execute」合同的正例）")
	}

	// (c) 独立一张单：第一击带 execute、第二击不带 → 意图静默丢弃（无帧，plan-only 回落）。
	mkL4Plan("ap-l4-noexec")
	if w = decide("ap-l4-noexec", `{"decision":"approved","execute":true,"confirm_phrase":"`+phrase+`"}`, 75); w.Code != http.StatusOK {
		t.Fatalf("L4 第一击应受理 200，实得 %d: %s", w.Code, w.Body.String())
	}
	w = decide("ap-l4-noexec", `{"decision":"approved","confirm_phrase":"`+phrase+`"}`, 60)
	if w.Code != http.StatusOK {
		t.Fatalf("L4 第二击（不带 execute）应 200，实得 %d: %s", w.Code, w.Body.String())
	}
	if rowOf("ap-l4-noexec").Status != model.ApprovalApproved {
		t.Fatalf("L4 第二击应落 approved 终态，实得 %s", rowOf("ap-l4-noexec").Status)
	}
	if frameFor("ap-l4-noexec") {
		t.Fatalf("第二击不带 execute 不得落意图帧——第一击意图被丢弃、引擎回落 plan-only（合同内行为，F2 卡片两击都须带 execute）")
	}
}

// ── 引擎侧测试替身（recovery_test fakeCore 同款形态）────────────────────────

// planFakeGate 审批闸门替身：脚本化决策序列 + 调用计数。
type planFakeGate struct {
	contract.ApprovalGate

	mu           sync.Mutex
	submitIDs    []string
	submitCalls  int
	decisions    []planDecision // AwaitDecision 逐次弹出；耗尽后取最后一条
	consumeCalls int
	consumeOK    bool
	sameHash     bool
}

type planDecision struct {
	status string
	token  string
	note   string
}

func (f *planFakeGate) Submit(ctx context.Context, sess *model.Session, step *model.CaseStep,
	plan *protocol.Report, riskLevel int, llmAssessment json.RawMessage) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.submitCalls++
	id := "appr-f1-" + strconv.Itoa(f.submitCalls)
	f.submitIDs = append(f.submitIDs, id)
	return id, nil
}

func (f *planFakeGate) AwaitDecision(ctx context.Context, approvalID string) (string, string, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.decisions) == 0 {
		return "expired", "", "", nil
	}
	d := f.decisions[0]
	if len(f.decisions) > 1 {
		f.decisions = f.decisions[1:]
	}
	return d.status, d.token, d.note, nil
}

func (f *planFakeGate) ConsumeToken(ctx context.Context, approvalID, token string) (bool, error) {
	f.mu.Lock()
	f.consumeCalls++
	ok := f.consumeOK
	f.mu.Unlock()
	return ok, nil
}

func (f *planFakeGate) HasSamePlanHash(ctx context.Context, caseID, planHash string) (bool, error) {
	return f.sameHash, nil
}

// planFakePublisher 事件出口替身。
type planFakePublisher struct {
	contract.Publisher

	mu   sync.Mutex
	pubs []string // "type/level" 留痕
}

func (f *planFakePublisher) Pub(sessionID, caseID string, stepID *uint64, typ, level string, payload map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pubs = append(f.pubs, typ+"/"+level)
}

func (f *planFakePublisher) PubEvent(sessionID, caseID string, stepID *uint64, ev events.Event) {
	f.Pub(sessionID, caseID, stepID, ev.Type, ev.Level, ev.Payload)
}

func (f *planFakePublisher) StepFinished(sessionID, caseID string, stepID uint64, agent, status string) {
}

func (f *planFakePublisher) Publish(sessionID, caseID string, stepID *uint64, typ, level string, payload map[string]any) {
	f.Pub(sessionID, caseID, stepID, typ, level, payload)
}

func (f *planFakePublisher) PublishOperationAudited(sessionID, caseID string, stepID uint64,
	toolName string, dec policy.Decision, mode policy.Mode) {
}

func (f *planFakePublisher) Gate() *policy.Gate { return policy.NewGate(nil, nil) }

// planFakeFlow 编排面替身：按 slug 出报告并留痕指令。
type planFakeFlow struct {
	contract.Flow

	plansBySlug map[string]*protocol.Report
	mu          sync.Mutex
	runs        []planRun // 按调用序留痕
}

type planRun struct {
	slug        string
	instruction string
}

func (f *planFakeFlow) RunAgentStep(ctx context.Context, sess *model.Session, parent *uint64, seq int,
	caller, slug, stepType, instruction string, depth int, artifacts []protocol.Report,
	opts ...contract.StepOpt) (*model.CaseStep, *protocol.Report, error) {
	f.mu.Lock()
	f.runs = append(f.runs, planRun{slug: slug, instruction: instruction})
	rep := f.plansBySlug[slug]
	f.mu.Unlock()
	return &model.CaseStep{ID: uint64(1000 + len(f.runs)), CaseID: sess.CaseID, SessionID: sess.SessionID,
		Seq: seq, AgentSlug: slug, StepType: stepType}, rep, nil
}

func (f *planFakeFlow) CollectSnapshot(ctx context.Context, host string) string { return "" }

func (f *planFakeFlow) runsOf(slug string) []planRun {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []planRun
	for _, r := range f.runs {
		if r.slug == slug {
			out = append(out, r)
		}
	}
	return out
}

// planFakeVerifier 后验面替身：只覆写 VerifyRemediation（执行路径会话回读）。
type planFakeVerifier struct {
	contract.Verifier
}

func (f *planFakeVerifier) VerifyRemediation(ctx context.Context, sess *model.Session,
	plan *protocol.Report) contract.RecoveryOutcome {
	return contract.RecoveryOutcome{}
}

// planFakeCore plan.Core 测试替身。
type planFakeCore struct {
	deps *contract.Deps
	pub  *planFakePublisher
	flow *planFakeFlow
	ver  *planFakeVerifier
}

func (f *planFakeCore) Deps() *contract.Deps          { return f.deps }
func (f *planFakeCore) Logf(string, ...any)           {}
func (f *planFakeCore) LogWarn(string, ...any)        {}
func (f *planFakeCore) Publisher() contract.Publisher { return f.pub }
func (f *planFakeCore) Flow() contract.Flow           { return f.flow }
func (f *planFakeCore) Verifier() contract.Verifier   { return f.ver }

// planEngineFixture 引擎侧夹具：全量迁移内存库 + plan 档会话 + 脚本化闸门/编排。
type planEngineFixture struct {
	db   *gorm.DB
	core *planFakeCore
	gate *planFakeGate
	flow *planFakeFlow
	sess *model.Session
}

func newPlanEngineFixture(t *testing.T, decisions ...planDecision) *planEngineFixture {
	t.Helper()
	ctx := context.Background()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := repo.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	sess := &model.Session{SessionID: "sess-f1-eng", CaseID: "case-f1-eng", Entry: "incident",
		Status: model.SessionRunning, PolicyMode: "plan", Host: "h1"}
	if err := repo.CreateSession(ctx, db, sess); err != nil {
		t.Fatal(err)
	}
	// 直派专家环节已由 SimpleAgentFlow 落库（MaybeSubmitDirectPlan 的 expert 载体）。
	if err := repo.CreateStep(ctx, db, &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID,
		Seq: 1, AgentSlug: "workflow/heal-plan", StepType: "plan", Status: "succeeded"}); err != nil {
		t.Fatal(err)
	}
	// 注册表：heal-plan 为 approval_subject 专家（直派提请闸）；change-control 可达执行器
	// 与验证（Guard.Assert 拓扑，全拓扑唯一 allow 边）。
	reg, err := agents.NewRegistry([]*agents.AgentDef{
		{Slug: "workflow/heal-plan", Name: "修复方案", Layer: "expert", Kind: agents.KindEngine, ApprovalSubject: true,
			DispatchAllow: []string{agents.ChangeControlSlug}},
		{Slug: agents.ChangeControlSlug, Name: "变更管控", Layer: "governance", Kind: agents.KindEngine,
			DispatchAllow: []string{agents.HealExecuteSlug, agents.PostVerifySlug}},
		{Slug: agents.HealExecuteSlug, Name: "执行器", Layer: "flow", Kind: agents.KindEngine},
		{Slug: agents.PostVerifySlug, Name: "处置验证", Layer: "governance", Kind: agents.KindEngine},
	}, 4)
	if err != nil {
		t.Fatal(err)
	}
	gate := &planFakeGate{consumeOK: true, decisions: decisions}
	flow := &planFakeFlow{plansBySlug: map[string]*protocol.Report{
		agents.ChangeControlSlug: {Risk: "MEDIUM"},
		"workflow/heal-plan": {Summary: "修订方案",
			Recommendation: &protocol.Rec{Action: protocol.ActionTune,
				Steps: protocol.StringList{"echo ok"}, RequiresExecution: true, RequiresApproval: true},
			RequestType: "plan"},
	}}
	core := &planFakeCore{
		deps: &contract.Deps{DB: db, Reg: reg, Guard: dispatch.NewGuard(reg, 4), Gate: gate, Bus: eventbus.New()},
		pub:  &planFakePublisher{},
		flow: flow,
		ver:  &planFakeVerifier{},
	}
	return &planEngineFixture{db: db, core: core, gate: gate, flow: flow, sess: sess}
}

// ── ③拒绝回修订钉：直派 plan 单一轮修订重提、二次拒绝收口 ────────────────────

func TestPlanDirectRejectReviseOnce(t *testing.T) {
	f := newPlanEngineFixture(t,
		planDecision{status: "rejected", note: "回滚方案不完整"},
		planDecision{status: "rejected", note: "修订版仍不可接受"},
	)
	pl := plan.New(f.core)
	v1 := &protocol.Report{Summary: "初版方案",
		Recommendation: &protocol.Rec{Action: protocol.ActionTune,
			Steps: protocol.StringList{"echo v1"}, RequiresExecution: true, RequiresApproval: true},
		RequestType: "plan"}

	got, err := pl.MaybeSubmitDirectPlan(context.Background(), f.sess, "workflow/heal-plan", v1)
	if err != nil {
		t.Fatalf("二次拒绝按现状收口（返回报告，会话照常收尾），不得报错: %v", err)
	}
	if got == nil {
		t.Fatalf("二次拒绝应返回方案报告收口，实得 nil")
	}
	if f.gate.submitCalls != 2 {
		t.Fatalf("拒绝后应修订重提恰好一轮（上限 1 次防打转）：闸门提审应 2 次，实得 %d", f.gate.submitCalls)
	}
	runs := f.flow.runsOf("workflow/heal-plan")
	if len(runs) != 1 {
		t.Fatalf("修订环节应恰好重跑一次直派专家，实得 %d 次", len(runs))
	}
	if !strings.Contains(runs[0].instruction, "驳回意见") || !strings.Contains(runs[0].instruction, "回滚方案不完整") {
		t.Fatalf("修订指令必须携带驳回意见，实得: %q", runs[0].instruction)
	}
	if len(f.flow.runsOf(agents.ChangeControlSlug)) != 2 {
		t.Fatalf("每轮提审各一次独立风险评估，实得 %d", len(f.flow.runsOf(agents.ChangeControlSlug)))
	}
}

// 修订方案与驳回版本 plan_hash 一致 → 拒绝重提（防原样重提，与 PlanAndApprove 同规）。
func TestPlanDirectRejectReviseSameHashDenied(t *testing.T) {
	f := newPlanEngineFixture(t,
		planDecision{status: "rejected", note: "不合格"},
		planDecision{status: "approved"},
	)
	f.gate.sameHash = true // 修订版哈希与驳回版本一致
	pl := plan.New(f.core)
	v1 := &protocol.Report{Summary: "初版方案",
		Recommendation: &protocol.Rec{Action: protocol.ActionTune,
			Steps: protocol.StringList{"echo v1"}, RequiresExecution: true, RequiresApproval: true},
		RequestType: "plan"}

	_, err := pl.MaybeSubmitDirectPlan(context.Background(), f.sess, "workflow/heal-plan", v1)
	if err == nil || !strings.Contains(err.Error(), "plan_hash") {
		t.Fatalf("修订方案与驳回版本相同应拒绝重提（plan_hash 判据），实得 err=%v", err)
	}
}

// ── ④引擎分支钉（Step 5）：plan 档获批读 execute 意图投影 ────────────────────

// planSubmitFixture 直跑 SubmitForApproval 的最小夹具（审批行/环节行/会话态真落库）。
func planSubmitFixture(t *testing.T, f *planEngineFixture, withExecuteFrame bool) (*protocol.Report, error) {
	t.Helper()
	ctx := context.Background()
	planStep := &model.CaseStep{CaseID: f.sess.CaseID, SessionID: f.sess.SessionID,
		Seq: 2, AgentSlug: "workflow/heal-plan", StepType: "plan", Status: "succeeded"}
	if err := repo.CreateStep(ctx, f.db, planStep); err != nil {
		t.Fatal(err)
	}
	if withExecuteFrame {
		stepID := planStep.ID
		if !common.PublishEvent(f.db, f.core.deps.Bus, f.sess.SessionID, f.sess.CaseID, &stepID,
			kindApprovalExecuteRequested, "info", map[string]any{"approval_id": "appr-f1-1"}, nil) {
			t.Fatalf("意图帧落库失败")
		}
	}
	planReport := &protocol.Report{Summary: "修复方案",
		Recommendation: &protocol.Rec{Action: protocol.ActionTune,
			Steps: protocol.StringList{"echo ok"}, RequiresExecution: true, RequiresApproval: true},
		RequestType: "plan"}
	_, _, final, err := plan.New(f.core).SubmitForApproval(ctx, f.sess, planReport, planStep)
	return final, err
}

func TestPlanModeApprovedExecuteIntentDrivesExecution(t *testing.T) {
	f := newPlanEngineFixture(t, planDecision{status: "approved", token: "tok-f1"})
	final, err := planSubmitFixture(t, f, true)
	if err != nil {
		t.Fatalf("execute 意图获批应走执行链: %v", err)
	}
	if f.gate.consumeCalls != 1 {
		t.Fatalf("执行链必须核销一次性凭据，ConsumeToken 应 1 次，实得 %d", f.gate.consumeCalls)
	}
	var execSteps int64
	if err := f.db.Model(&model.CaseStep{}).
		Where("session_id = ? AND step_type = 'execute'", f.sess.SessionID).
		Count(&execSteps).Error; err != nil {
		t.Fatal(err)
	}
	if execSteps != 1 {
		t.Fatalf("execute 意图获批应建执行环节，实得 %d 个", execSteps)
	}
	if final == nil || strings.Contains(final.Summary, "【计划模式】") {
		t.Fatalf("execute 意图获批不得走 FinalizePlanOnly 收尾，实得 Summary: %q", finalSummary(final))
	}
}

func TestPlanModeApprovedWithoutIntentFinalizesOnly(t *testing.T) {
	f := newPlanEngineFixture(t, planDecision{status: "approved", token: "tok-f1"})
	final, err := planSubmitFixture(t, f, false)
	if err != nil {
		t.Fatalf("无 execute 意图获批应照常收尾: %v", err)
	}
	if f.gate.consumeCalls != 0 {
		t.Fatalf("deny-by-default：无意图不得核销凭据，实得 %d 次", f.gate.consumeCalls)
	}
	var execSteps int64
	if err := f.db.Model(&model.CaseStep{}).
		Where("session_id = ? AND step_type = 'execute'", f.sess.SessionID).
		Count(&execSteps).Error; err != nil {
		t.Fatal(err)
	}
	if execSteps != 0 {
		t.Fatalf("无 execute 意图不得建执行环节，实得 %d 个", execSteps)
	}
	if final == nil || !strings.Contains(final.Summary, "【计划模式】") {
		t.Fatalf("无 execute 意图应 FinalizePlanOnly 收尾（未执行标注），实得 Summary: %q", finalSummary(final))
	}
}

func finalSummary(r *protocol.Report) string {
	if r == nil {
		return ""
	}
	return r.Summary
}
