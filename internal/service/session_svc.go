package service

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// ErrConflict 状态冲突（运行中注入/报告未生成等）→ HTTP 409。
var ErrConflict = errors.New("service: 状态冲突")

// SessionSvc 会话管理：创建（派发后台编排）、查询、注入输入（多轮续跑）。
type SessionSvc struct {
	db      *gorm.DB
	sched   *scheduler.Scheduler
	baseCtx context.Context // 后台编排根上下文（携带可观测 callbacks）
}

// NewSessionSvc 构造。
func NewSessionSvc(db *gorm.DB, sched *scheduler.Scheduler, baseCtx context.Context) *SessionSvc {
	return &SessionSvc{db: db, sched: sched, baseCtx: baseCtx}
}

func randChars(n int) string {
	const alphabet = "abcdefghjkmnpqrstuvwxyz23456789"
	b := make([]byte, n)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return string(b)
}

// Create 创建会话并以后台 goroutine 启动编排（HTTP 立即返回，进度走 SSE/轮询）。
func (s *SessionSvc) Create(ctx context.Context, entry, input, host string) (*model.Session, error) {
	if input == "" {
		return nil, fmt.Errorf("input 必填")
	}
	if host == "" {
		host = "localhost" // 目标机规则：未指定默认本机（§5.4）
	}
	if entry == "" {
		entry = "incident"
	}
	now := time.Now()
	sess := &model.Session{
		SessionID: fmt.Sprintf("sess-%s-%s", now.Format("0102"), randChars(6)),
		CaseID:    fmt.Sprintf("%s-%s", now.Format("0102"), randChars(4)),
		Entry:     entry,
		Host:      host,
		Status:    "created",
		Title:     truncate(input, 80),
	}
	if err := repo.CreateSession(ctx, s.db, sess); err != nil {
		return nil, err
	}
	// 后台编排：脱离请求 ctx（请求即返；生命周期由会话终态收敛）。
	go func() {
		_, _ = s.sched.HandleTask(s.baseCtx, sess, input)
	}()
	return sess, nil
}

// Get 会话详情 + 环节列表。
func (s *SessionSvc) Get(ctx context.Context, sessionID string) (*model.Session, []model.CaseStep, error) {
	sess, err := repo.GetSession(ctx, s.db, sessionID)
	if err != nil {
		return nil, nil, err
	}
	steps, err := repo.ListStepsBySession(ctx, s.db, sessionID)
	if err != nil {
		return nil, nil, err
	}
	return sess, steps, nil
}

// InjectInput 多轮注入：终态会话接受新输入（续跑新一轮）；运行中返回冲突。
func (s *SessionSvc) InjectInput(ctx context.Context, sessionID, text string) (*model.Session, error) {
	if text == "" {
		return nil, fmt.Errorf("text 必填")
	}
	sess, err := repo.GetSession(ctx, s.db, sessionID)
	if err != nil {
		return nil, err
	}
	if sess.Status != "succeeded" && sess.Status != "failed" {
		return nil, fmt.Errorf("%w: 会话运行中（status=%s），暂不接受注入", ErrConflict, sess.Status)
	}
	sess.Title = truncate(text, 80)
	if err := s.db.WithContext(ctx).Model(&model.Session{}).
		Where("session_id = ? AND status IN ?", sessionID, []string{"succeeded", "failed"}).
		Updates(map[string]any{"status": "created", "title": sess.Title}).Error; err != nil {
		return nil, err
	}
	go func() {
		_, _ = s.sched.HandleTask(s.baseCtx, sess, text)
	}()
	return sess, nil
}

// ReportByCase 案例最终报告（Markdown）。
func (s *SessionSvc) ReportByCase(ctx context.Context, caseID string) (string, error) {
	var sess model.Session
	err := s.db.WithContext(ctx).Where("case_id = ?", caseID).First(&sess).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", repo.ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if sess.FinalReport == "" {
		return "", fmt.Errorf("%w: 报告尚未生成（status=%s）", ErrConflict, sess.Status)
	}
	return sess.FinalReport, nil
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
