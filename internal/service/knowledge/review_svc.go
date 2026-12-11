package knowledge

// 知识文档审核流服务（M5-D）：候选提交/待审列表/批准写回/驳回。
//
// 写回路径单源：批准 = 既有「写盘 + index(rel)」通道（与 CreateKnowledgeDoc 同语义），
// 不另造索引路径；驳回不触碰知识目录。
import (
	"context"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"
	"github.com/oekit/pkg/pagination"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// ReviewSvc 审核流服务。dir=知识根目录（空=写回面未装配，批准报 503 语义错误）；
// index=批准后的索引回调（nil=只落盘不索引，测试/未装配形态）。
type ReviewSvc struct {
	db    *gorm.DB
	dir   string
	index func(rel string)
	now   func() time.Time
}

func NewReviewSvc(db *gorm.DB, dir string, index func(rel string)) *ReviewSvc {
	return &ReviewSvc{db: db, dir: dir, index: index, now: time.Now}
}

// cleanReviewPath 审核目标路径形态：相对知识根、不以 / 起始、无 .. 段、.md/.markdown。
func cleanReviewPath(p string) (string, error) {
	p = strings.TrimSpace(p)
	if p == "" {
		return "", ekiterrors.NewBadRequestError("doc_path 不能为空")
	}
	if strings.HasPrefix(p, "/") || strings.Contains(p, "\\") {
		return "", ekiterrors.NewBadRequestError("doc_path 必须是相对路径（禁绝对/反斜杠）")
	}
	clean := path.Clean(p)
	if clean == "." || strings.HasPrefix(clean, "../") || strings.Contains(clean, "/../") {
		return "", ekiterrors.NewBadRequestError("doc_path 非法（禁 .. 穿越）")
	}
	lower := strings.ToLower(clean)
	if !strings.HasSuffix(lower, ".md") && !strings.HasSuffix(lower, ".markdown") {
		return "", ekiterrors.NewBadRequestError("doc_path 必须是 .md/.markdown 文档")
	}
	return clean, nil
}

// Submit 提交候选。幂等规则（2026-12-03 43 实弹两轮修正）：
//
//	① 同路径**任一历史行**同内容 ⇒ 返回该行 created=false（不限 status）。
//	   43 实弹：sweep 每 5 分钟对 succeeded 会话补归档，内容与历史行相同即不能再入队；
//	   第二轮实弹又发现「同路径另有一条修稿 rejected 行」时，只比最新行会误判内容变化
//	   ⇒ 必须与**所有**历史行比内容（同路径行数很小，限 50 足够）。
//	② 同路径内容不同 + 最新行 pending/approved ⇒ 返回最新行（既有语义）。
//	③ 同路径内容不同 + 最新行 rejected：
//	   - flywheel 提交 ⇒ 返回最新行 created=false（同 case 终局判定；飞轮内容由同会话
//	     FinalReport 生成，重跑同 case 才有新报告，而重跑会生成新 case_id/路径）；
//	   - 人工/专家提交 ⇒ 允许新 pending（修稿后再次提交）。
//
// 目标文件已存在 ⇒ 409（审核流一期只收新文档；修订走直写通道）。
func (s *ReviewSvc) Submit(ctx context.Context, docPath, title, content, by string) (*model.KnowledgeReview, bool, error) {
	rel, err := cleanReviewPath(docPath)
	if err != nil {
		return nil, false, err
	}
	if strings.TrimSpace(content) == "" {
		return nil, false, ekiterrors.NewBadRequestError("内容为空")
	}
	by = strings.TrimSpace(by)
	if by == "" {
		return nil, false, ekiterrors.NewBadRequestError("提交人不能为空")
	}
	var rows []model.KnowledgeReview
	if err := s.db.WithContext(ctx).
		Where("doc_path = ?", rel).Order("id desc").Limit(50).Find(&rows).Error; err != nil {
		return nil, false, err
	}
	if len(rows) > 0 {
		for i := range rows {
			if rows[i].Content == content {
				return &rows[i], false, nil
			}
		}
		last := &rows[0]
		if last.Status == model.ReviewPending || last.Status == model.ReviewApproved || by == "flywheel" {
			return last, false, nil
		}
		// 最新行 rejected + 内容不同 + 人工提交：允许修稿重投（走下方新建）。
	}
	if s.dir != "" {
		if _, statErr := os.Stat(filepath.Join(s.dir, filepath.FromSlash(rel))); statErr == nil {
			return nil, false, ekiterrors.NewConflictError("同名知识文档已存在: " + rel)
		}
	}
	if strings.TrimSpace(title) == "" {
		title = path.Base(rel)
	}
	row := &model.KnowledgeReview{
		DocPath: rel, Title: strings.TrimSpace(title), Content: content,
		Status: model.ReviewPending, SubmittedBy: strings.TrimSpace(by), CreatedAt: s.now(), UpdatedAt: s.now(),
	}
	if err := s.db.WithContext(ctx).Create(row).Error; err != nil {
		return nil, false, err
	}
	return row, true, nil
}

// List 待审/历史清单（status 空=全部；created_at 降序）。
func (s *ReviewSvc) List(ctx context.Context, status string, limit int) ([]model.KnowledgeReview, error) {
	status = strings.TrimSpace(status)
	switch status {
	case "", model.ReviewPending, model.ReviewApproved, model.ReviewRejected:
	default:
		return nil, ekiterrors.NewBadRequestError("status 非法（pending|approved|rejected|空）")
	}
	limit = pagination.Policy{DefaultPageSize: 50, MaxPageSize: 200}.NormalizeLimit(limit)
	q := s.db.WithContext(ctx).Model(&model.KnowledgeReview{}).Order("created_at desc, id desc").Limit(limit)
	if status != "" {
		q = q.Where("status = ?", status)
	}
	var out []model.KnowledgeReview
	if err := q.Find(&out).Error; err != nil {
		return nil, err
	}
	return out, nil
}

// Get 审核单详情（含全文；审核页展开候选时取）。
func (s *ReviewSvc) Get(ctx context.Context, id uint64) (*model.KnowledgeReview, error) {
	return s.get(ctx, id)
}

// Approve 批准：写盘 + 索引 + 状态收敛（条件更新 pending→approved，竞态 0 行=409）。
func (s *ReviewSvc) Approve(ctx context.Context, id uint64, by, note string) (*model.KnowledgeReview, error) {
	if s.dir == "" {
		return nil, ekiterrors.NewBadRequestError("知识写回面未装配（knowledge.dir 未配置）")
	}
	if strings.TrimSpace(by) == "" {
		return nil, ekiterrors.NewBadRequestError("审核人不能为空")
	}
	row, err := s.getPending(ctx, id)
	if err != nil {
		return nil, err
	}
	full := filepath.Join(s.dir, filepath.FromSlash(row.DocPath))
	if _, statErr := os.Stat(full); statErr == nil {
		return nil, ekiterrors.NewConflictError("同名知识文档已存在: " + row.DocPath)
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(full, []byte(row.Content), 0o644); err != nil {
		return nil, err
	}
	res := s.db.WithContext(ctx).Model(&model.KnowledgeReview{}).
		Where("id = ? AND status = ?", id, model.ReviewPending).
		Updates(map[string]any{
			"status": model.ReviewApproved, "reviewed_by": strings.TrimSpace(by),
			"note": note, "updated_at": s.now(),
		})
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, ekiterrors.NewConflictError("审核单状态已变化，请刷新")
	}
	if s.index != nil {
		s.index(row.DocPath)
	}
	return s.get(ctx, id)
}

// Reject 驳回：只收敛状态与理由，不触碰知识目录（理由必填——驳回无因等于静默丢弃）。
func (s *ReviewSvc) Reject(ctx context.Context, id uint64, by, note string) (*model.KnowledgeReview, error) {
	if strings.TrimSpace(note) == "" {
		return nil, ekiterrors.NewBadRequestError("驳回必须填写理由")
	}
	if strings.TrimSpace(by) == "" {
		return nil, ekiterrors.NewBadRequestError("审核人不能为空")
	}
	res := s.db.WithContext(ctx).Model(&model.KnowledgeReview{}).
		Where("id = ? AND status = ?", id, model.ReviewPending).
		Updates(map[string]any{
			"status": model.ReviewRejected, "reviewed_by": strings.TrimSpace(by),
			"note": note, "updated_at": s.now(),
		})
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, ekiterrors.NewConflictError("审核单不存在或已处理")
	}
	return s.get(ctx, id)
}

func (s *ReviewSvc) get(ctx context.Context, id uint64) (*model.KnowledgeReview, error) {
	var row model.KnowledgeReview
	if err := s.db.WithContext(ctx).First(&row, id).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, ekiterrors.NewNotFoundError("审核单不存在")
		}
		return nil, err
	}
	return &row, nil
}

func (s *ReviewSvc) getPending(ctx context.Context, id uint64) (*model.KnowledgeReview, error) {
	row, err := s.get(ctx, id)
	if err != nil {
		return nil, err
	}
	if row.Status != model.ReviewPending {
		return nil, ekiterrors.NewConflictError("审核单已处理（status=" + row.Status + "）")
	}
	return row, nil
}
