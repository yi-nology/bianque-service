package knowledge

// 知识审核流（M5-D）：候选幂等/批准写盘+索引/驳回理由必填/路径与冲突面。

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func reviewFixture(t *testing.T) (*ReviewSvc, *gorm.DB, string, *[]string) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.KnowledgeReview{}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	indexed := &[]string{}
	svc := NewReviewSvc(db, dir, func(rel string) { *indexed = append(*indexed, rel) })
	return svc, db, dir, indexed
}

func TestReviewLifecycle(t *testing.T) {
	svc, _, dir, indexed := reviewFixture(t)
	ctx := context.Background()

	row, created, err := svc.Submit(ctx, "cases/c1.md", "案例 c1", "# 内容", "expert/a")
	if err != nil || !created || row.Status != model.ReviewPending {
		t.Fatalf("提交应成功: %+v created=%v err=%v", row, created, err)
	}
	// 幂等：同路径重复提交返回既有行、不新增。
	again, created2, err := svc.Submit(ctx, "cases/c1.md", "别名", "x", "expert/b")
	if err != nil || created2 || again.ID != row.ID {
		t.Fatalf("重复提交应幂等: %+v created=%v err=%v", again, created2, err)
	}
	list, err := svc.List(ctx, model.ReviewPending, 10)
	if err != nil || len(list) != 1 {
		t.Fatalf("待审列表应 1 条: %v %v", list, err)
	}

	// 批准：写盘 + 索引 + 状态收敛。
	got, err := svc.Approve(ctx, row.ID, "admin", "通过")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != model.ReviewApproved || got.ReviewedBy != "admin" {
		t.Fatalf("批准后状态不符: %+v", got)
	}
	full := filepath.Join(dir, "cases", "c1.md")
	if b, err := os.ReadFile(full); err != nil || string(b) != "# 内容" {
		t.Fatalf("批准应写盘原样内容: %q err=%v", string(b), err)
	}
	if len(*indexed) != 1 || (*indexed)[0] != "cases/c1.md" {
		t.Fatalf("批准后应触发索引: %v", *indexed)
	}
	// 已处理单再批准 ⇒ 冲突。
	if _, err := svc.Approve(ctx, row.ID, "admin", ""); err == nil {
		t.Fatal("已处理单再批准应报错")
	}

	// 驳回：理由必填；不触碰目录。
	r2, _, err := svc.Submit(ctx, "cases/c2.md", "", "内容2", "expert/a")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Reject(ctx, r2.ID, "admin", "  "); err == nil || !strings.Contains(err.Error(), "理由") {
		t.Fatalf("驳回缺理由应报错: %v", err)
	}
	if _, err := svc.Reject(ctx, r2.ID, "admin", "内容不合规"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "cases", "c2.md")); !os.IsNotExist(err) {
		t.Fatal("驳回不得写盘")
	}

	// 43 实弹缺陷：飞轮 sweep 对已驳回候选每 5 分钟重投——同路径同内容必须任何状态幂等。
	againRej, createdRej, err := svc.Submit(ctx, "cases/c2.md", "别名2", "内容2", "flywheel")
	if err != nil || createdRej || againRej.ID != r2.ID || againRej.Status != model.ReviewRejected {
		t.Fatalf("驳回后同内容重投应幂等返回原行: %+v created=%v err=%v", againRej, createdRej, err)
	}
	// 内容不同（人工修稿/重新生成）⇒ 允许重投新 pending。
	r3, created3, err := svc.Submit(ctx, "cases/c2.md", "修稿", "内容3", "expert/a")
	if err != nil || !created3 || r3.ID == r2.ID || r3.Status != model.ReviewPending {
		t.Fatalf("驳回后内容变化应允许重投: %+v created=%v err=%v", r3, created3, err)
	}
	// 第二轮实弹：同路径存在「修稿 rejected 行」时，飞轮回投原始内容必须命中历史行
	// （只比最新行会误判内容变化，队列再次增长）。
	if _, err := svc.Reject(ctx, r3.ID, "admin", "再驳"); err != nil {
		t.Fatal(err)
	}
	back, createdBack, err := svc.Submit(ctx, "cases/c2.md", "", "内容2", "flywheel")
	if err != nil || createdBack || back.ID != r2.ID {
		t.Fatalf("飞轮回投历史同内容应命中原行: %+v created=%v err=%v", back, createdBack, err)
	}
	// 飞轮提交全新内容：同 case 终局判定，不新增（返回最新 rejected 行）。
	none, createdNone, err := svc.Submit(ctx, "cases/c2.md", "", "内容4", "flywheel")
	if err != nil || createdNone || none.ID != r3.ID || none.Status != model.ReviewRejected {
		t.Fatalf("飞轮已驳回 case 不应重投: %+v created=%v err=%v", none, createdNone, err)
	}
	// 人工全新内容仍可重投。
	r4, created4, err := svc.Submit(ctx, "cases/c2.md", "再修", "内容5", "expert/a")
	if err != nil || !created4 || r4.Status != model.ReviewPending {
		t.Fatalf("人工修稿应允许重投: %+v created=%v err=%v", r4, created4, err)
	}
}

func TestReviewSubmitValidation(t *testing.T) {
	svc, _, dir, _ := reviewFixture(t)
	ctx := context.Background()
	for _, p := range []string{"", "/abs.md", "../evil.md", "cases/x.txt"} {
		if _, _, err := svc.Submit(ctx, p, "t", "c", "u"); err == nil {
			t.Fatalf("非法路径应拒: %q", p)
		}
	}
	if _, _, err := svc.Submit(ctx, "cases/e.md", "t", "  ", "u"); err == nil {
		t.Fatal("空内容应拒")
	}
	// 目标已存在 ⇒ 409。
	if err := os.MkdirAll(filepath.Join(dir, "cases"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cases", "dup.md"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.Submit(ctx, "cases/dup.md", "t", "c", "u"); err == nil || !strings.Contains(err.Error(), "已存在") {
		t.Fatalf("同名文档应冲突: %v", err)
	}
}

// TestReviewGet 详情读面（含全文回读）+ 不存在 404 语义。
func TestReviewGet(t *testing.T) {
	svc, _, dir, _ := reviewFixture(t)
	ctx := context.Background()
	row, _, err := svc.Submit(ctx, "cases/g1.md", "案例 g1", "# 全文内容", "expert/a")
	if err != nil {
		t.Fatalf("提交应成功: %v", err)
	}
	got, err := svc.Get(ctx, row.ID)
	if err != nil || got.ID != row.ID {
		t.Fatalf("Get 应命中: %+v %v", got, err)
	}
	if got.Content != "# 全文内容" {
		t.Fatalf("详情应含全文: %q", got.Content)
	}
	if _, err := svc.Get(ctx, 999); err == nil {
		t.Fatal("不存在的审核单应报错")
	}
	_ = dir
}
