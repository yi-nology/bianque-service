// 诊断质量反馈服务（批次四十七，对标 ZCode feedback 的「现场预填」）：报告卡一键
// 提交，会话/案例/报告快照由服务端补齐——反馈与诊断结果天然可溯源。匿名可提交
// （creator 记请求身份 anon:<cid>），管理面列表 admin-only（handler 守卫）。
package service

import (
	"context"
	"fmt"
	"strings"

	"git.enjoye.top/enjoydream/agentkit/textutil"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"gorm.io/gorm"

	ekiterrors "git.enjoye.top/enjoydream/ekit/pkg/errors"
)

// 反馈快照与备注的体量口径（limits 单源同级语义）。
const (
	feedbackReportCap  = 2000
	feedbackCommentCap = 2000
)

type FeedbackSvc struct {
	db *gorm.DB
}

func NewFeedbackSvc(db *gorm.DB) *FeedbackSvc {
	return &FeedbackSvc{db: db}
}

// Create 提交反馈：kind 校验（helpful|issue）→ 会话存在性 → 现场快照（案例 ID +
// 报告首段）→ 落库。issue 建议带 comment（不强制——用户可能只点不满意）。
func (s *FeedbackSvc) Create(ctx context.Context, sessionID, kind, comment, creator string) (*model.Feedback, error) {
	kind = strings.TrimSpace(strings.ToLower(kind))
	if kind != "helpful" && kind != "issue" {
		return nil, ekiterrors.NewBadRequestError(fmt.Sprintf("kind 非法: %q（helpful|issue）", kind))
	}
	sess, err := repo.GetSession(ctx, s.db, sessionID)
	if err != nil {
		return nil, err
	}
	fb := &model.Feedback{
		SessionID: sess.SessionID,
		CaseID:    sess.CaseID,
		Creator:   creator,
		Kind:      kind,
		Comment:   textutil.TruncEllipsis(strings.TrimSpace(comment), feedbackCommentCap),
		Report:    textutil.TruncEllipsis(strings.TrimSpace(sess.FinalReport), feedbackReportCap),
	}
	if err := repo.CreateFeedback(ctx, s.db, fb); err != nil {
		return nil, err
	}
	return fb, nil
}

// List 管理列表（admin 守卫在 handler 层）。
func (s *FeedbackSvc) List(ctx context.Context, limit int) ([]model.Feedback, error) {
	return repo.ListFeedback(ctx, s.db, limit)
}
