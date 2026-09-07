// Package service 业务逻辑层：审批闸门（PHASE1_PLAN §5）与会话管理。
package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// ApprovalSvc 审批闸门（实现 scheduler.ApprovalGate）。
// 安全语义（§5.2）：token 明文只在 approve 内部生成与引擎内存中传递；库存 sha256 哈希；
// ConsumeToken 一次性核销；超时 deny by default。
type ApprovalSvc struct {
	db      *gorm.DB
	bus     *eventbus.Bus
	timeout time.Duration

	mu      sync.Mutex
	waiters map[string][]chan struct{}
	tokens  map[string]string // approvalID → 明文 token（引擎内存）
}

// NewApprovalSvc 构造。
func NewApprovalSvc(db *gorm.DB, bus *eventbus.Bus, timeout time.Duration) *ApprovalSvc {
	return &ApprovalSvc{
		db: db, bus: bus, timeout: timeout,
		waiters: map[string][]chan struct{}{},
		tokens:  map[string]string{},
	}
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func randToken() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func mustJSON(v any) json.RawMessage {
	data, err := json.Marshal(v)
	if err != nil {
		data, _ = json.Marshal(map[string]string{"error": fmt.Sprintf("marshal: %v", err)})
	}
	return data
}

// Submit 创建审批单（pending + expires_at）并注册超时撤销任务。
// riskLevel 由调度器传入（llm 评估与引擎基准合成后的终值，只升不降）。
func (s *ApprovalSvc) Submit(ctx context.Context, sess *model.Session, step *model.CaseStep, plan *protocol.Report, riskLevel int, llmAssessment json.RawMessage) (string, error) {
	now := time.Now()
	planJSON := mustJSON(plan)
	a := &model.Approval{
		ApprovalID:  fmt.Sprintf("appr-%s-%d", sess.CaseID, step.Seq),
		CaseID:      sess.CaseID,
		SessionID:   sess.SessionID,
		StepID:      step.ID,
		PlanReport:  planJSON,
		PlanHash:    sha256Hex(string(planJSON)),
		RequestType: plan.RequestType,
		RiskLevel:   riskLevel, // 已合成终值（engine 基准 vs change-control LLM 评估取大）
		LLMRiskAssessment: func() json.RawMessage {
			if len(llmAssessment) > 0 {
				return llmAssessment
			}
			return json.RawMessage("{}")
		}(),
		Status:    "pending",
		ExpiresAt: now.Add(s.timeout),
		CreatedAt: now,
	}
	if err := repo.CreateApproval(ctx, s.db, a); err != nil {
		return "", err
	}
	// 超时撤销任务：Phase① 单实例 AfterFunc + 惰性扫描双保险；Phase③ 换 timertask RedisBackend。
	time.AfterFunc(s.timeout, func() { s.expireOne(context.Background(), a.ApprovalID) })
	return a.ApprovalID, nil
}

// Decide 审批决策（API 入口）：仅 pending 可迁移（条件 UPDATE，§5.3）；
// approve 时签发一次性执行 token（明文仅入引擎内存）。
func (s *ApprovalSvc) Decide(ctx context.Context, approvalID, decision, by, note string) (bool, error) {
	if decision != "approved" && decision != "rejected" {
		return false, fmt.Errorf("decision 非法: %q（approved|rejected）", decision)
	}
	token, tokenHash := "", ""
	if decision == "approved" {
		token = randToken()
		tokenHash = sha256Hex(token)
	}
	ok, err := repo.DecideApproval(ctx, s.db, approvalID, decision, by, note, tokenHash)
	if err != nil || !ok {
		return ok, err // !ok = 竞态失败（他方已决策/已过期）→ 409
	}
	if token != "" {
		s.mu.Lock()
		s.tokens[approvalID] = token
		s.mu.Unlock()
	}
	if a, err := repo.GetApproval(ctx, s.db, approvalID); err == nil {
		stepID := a.StepID
		s.bus.Publish(a.SessionID, a.CaseID, &stepID, eventbus.EventApprovalDecided, "info",
			map[string]any{"approval_id": approvalID, "status": decision, "by": by})
	}
	s.notify(approvalID)
	return true, nil
}

// AwaitDecision 阻塞等待决策（轮询 + 通知双通道；惰性超时撤销兜底）。
func (s *ApprovalSvc) AwaitDecision(ctx context.Context, approvalID string) (status, token, note string, err error) {
	ch := s.subscribe(approvalID)
	defer s.unsubscribe(approvalID, ch)
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()

	for {
		a, err := repo.GetApproval(ctx, s.db, approvalID)
		if err != nil {
			return "", "", "", err
		}
		if a.Status == "pending" && !a.ExpiresAt.After(time.Now()) {
			s.expireOne(ctx, approvalID)
			continue
		}
		if a.Status != "pending" {
			s.mu.Lock()
			token := s.tokens[approvalID]
			s.mu.Unlock()
			return a.Status, token, a.DecisionNote, nil
		}
		select {
		case <-ctx.Done():
			return "", "", "", ctx.Err()
		case <-ticker.C:
		case <-ch:
		}
	}
}

// ConsumeToken 一次性核销执行凭据。
func (s *ApprovalSvc) ConsumeToken(ctx context.Context, approvalID, token string) (bool, error) {
	return repo.ConsumeToken(ctx, s.db, approvalID, sha256Hex(token))
}

// HasSamePlanHash 防驳回后原样重提。
func (s *ApprovalSvc) HasSamePlanHash(ctx context.Context, caseID, planHash string) (bool, error) {
	return repo.ExistsPlanHash(ctx, s.db, caseID, planHash)
}

// SweepExpired 周期扫描到期待批单（与会话级 AfterFunc 双保险；可测试注入短周期）。
func (s *ApprovalSvc) SweepExpired(ctx context.Context) {
	ids, err := repo.ExpireDueApprovals(ctx, s.db, time.Now())
	if err != nil {
		return
	}
	for _, id := range ids {
		s.expireOne(ctx, id)
	}
}

func (s *ApprovalSvc) expireOne(ctx context.Context, approvalID string) {
	ok, err := repo.ExpireApproval(ctx, s.db, approvalID)
	if err != nil || !ok {
		return
	}
	if a, err := repo.GetApproval(ctx, s.db, approvalID); err == nil {
		stepID := a.StepID
		s.bus.Publish(a.SessionID, a.CaseID, &stepID, eventbus.EventApprovalExpired, "warn",
			map[string]any{"approval_id": approvalID, "policy": "超时未批一律不执行"})
	}
	s.notify(approvalID)
}

func (s *ApprovalSvc) subscribe(approvalID string) chan struct{} {
	ch := make(chan struct{})
	s.mu.Lock()
	s.waiters[approvalID] = append(s.waiters[approvalID], ch)
	s.mu.Unlock()
	return ch
}

func (s *ApprovalSvc) unsubscribe(approvalID string, ch chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := s.waiters[approvalID]
	for i, c := range list {
		if c == ch {
			s.waiters[approvalID] = append(list[:i], list[i+1:]...)
			break
		}
	}
	if len(s.waiters[approvalID]) == 0 {
		delete(s.waiters, approvalID)
	}
}

func (s *ApprovalSvc) notify(approvalID string) {
	s.mu.Lock()
	list := s.waiters[approvalID]
	delete(s.waiters, approvalID)
	s.mu.Unlock()
	for _, ch := range list {
		close(ch)
	}
}

// Get 读取审批单（API 详情）。
func (s *ApprovalSvc) Get(ctx context.Context, approvalID string) (*model.Approval, error) {
	return repo.GetApproval(ctx, s.db, approvalID)
}
