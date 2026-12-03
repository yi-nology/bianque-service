// 工作流版本面单测（M4-A）：草稿幂等/发布切换/回滚归档/漂移检测/错误面。
package chain

import (
	"context"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func versionFixture(t *testing.T) (*ChainSvc, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.ChainTemplate{}, &model.ChainRevision{}); err != nil {
		t.Fatal(err)
	}
	svc := NewChainSvc(db, nil, nil)
	svc.SetRegistered(func(slug string) bool { return slug == "specialists/io-analysis" })
	svc.SetRefresher(func() error { return nil })
	return svc, db
}

const specV1 = `slug: workflow/custom/a
name: A 链
version: 3
nodes:
  - id: n1
    type: agent
    agent: specialists/io-analysis
    instruction: "分析 {{sys.input}}"
edges: []
`

const specV2 = `slug: workflow/custom/a
name: A 链
version: 3
nodes:
  - id: n1
    type: agent
    agent: specialists/io-analysis
    instruction: "分析 {{sys.input}}（第二版）"
edges: []
`

const specLegacy = `slug: workflow/custom/a
name: A 链
version: 3
nodes:
  - id: n1
    type: agent
    agent: specialists/io-analysis
    instruction: "分析 {{sys.input}}（legacy 直改）"
edges: []
`

func seedChain(t *testing.T, svc *ChainSvc) *model.ChainTemplate {
	t.Helper()
	tpl, err := svc.Create(context.Background(), "workflow/custom/a", "A 链", "", specV1, "alice", "")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	return tpl
}

func TestSaveDraftIdempotent(t *testing.T) {
	svc, _ := versionFixture(t)
	tpl := seedChain(t, svc)
	ctx := context.Background()
	r1, created, err := svc.SaveDraft(ctx, tpl.ID, specV1, "首版", "alice")
	if err != nil || !created || r1.Rev != 1 || r1.State != model.ChainRevDraft {
		t.Fatalf("首草稿应 rev1/draft: %+v created=%v err=%v", r1, created, err)
	}
	r1b, created, err := svc.SaveDraft(ctx, tpl.ID, specV1, "重复保存", "alice")
	if err != nil || created || r1b.Rev != 1 {
		t.Fatalf("同内容应幂等不新增: %+v created=%v err=%v", r1b, created, err)
	}
	r2, created, err := svc.SaveDraft(ctx, tpl.ID, specV2, "二版", "alice")
	if err != nil || !created || r2.Rev != 2 {
		t.Fatalf("内容变更应 rev2: %+v created=%v err=%v", r2, created, err)
	}
	info, err := svc.ChainVersions(ctx, tpl.ID)
	if err != nil || len(info.Revisions) != 2 || info.Revisions[0].Rev != 2 || info.PublishedRev != 0 {
		t.Fatalf("版本清单/发布指针不符: %+v err=%v", info, err)
	}
	if info.Drifted {
		t.Fatal("从未发布不应判漂移")
	}
}

func TestPublishAndRollback(t *testing.T) {
	svc, db := versionFixture(t)
	tpl := seedChain(t, svc)
	ctx := context.Background()
	if _, _, err := svc.SaveDraft(ctx, tpl.ID, specV1, "", "alice"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.SaveDraft(ctx, tpl.ID, specV2, "", "alice"); err != nil {
		t.Fatal(err)
	}
	info, err := svc.PublishRevision(ctx, tpl.ID, 0, "alice")
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	if info.PublishedRev != 2 || info.Drifted {
		t.Fatalf("发布后指针应=2 且不漂移: %+v", info)
	}
	var row model.ChainTemplate
	if err := db.First(&row, "id = ?", tpl.ID).Error; err != nil {
		t.Fatal(err)
	}
	if string(row.Spec) != specV2 || row.PublishedRev != 2 {
		t.Fatalf("发布应切换运行时 Spec: rev=%d spec=%.30q", row.PublishedRev, string(row.Spec))
	}
	// 重复发布幂等：仍只一条 published
	if _, err := svc.PublishRevision(ctx, tpl.ID, 2, "alice"); err != nil {
		t.Fatalf("重复发布: %v", err)
	}
	var published int64
	db.Model(&model.ChainRevision{}).Where("chain_id = ? AND state = ?", tpl.ID, model.ChainRevPublished).Count(&published)
	if published != 1 {
		t.Fatalf("published 应唯一: %d", published)
	}
	// 回滚到 rev1
	info, err = svc.RollbackRevision(ctx, tpl.ID, 1, "alice")
	if err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if info.PublishedRev != 1 || info.Drifted {
		t.Fatalf("回滚后指针=1 且不漂移: %+v", info)
	}
	if err := db.First(&row, "id = ?", tpl.ID).Error; err != nil {
		t.Fatal(err)
	}
	if string(row.Spec) != specV1 {
		t.Fatalf("回滚应写回 rev1 内容: %.30q", string(row.Spec))
	}
	var rev2 model.ChainRevision
	if err := db.First(&rev2, "chain_id = ? AND rev = ?", tpl.ID, 2).Error; err != nil {
		t.Fatal(err)
	}
	if rev2.State != model.ChainRevArchived {
		t.Fatalf("被取代的发布应归档: %s", rev2.State)
	}
}

func TestDriftDetection(t *testing.T) {
	svc, _ := versionFixture(t)
	tpl := seedChain(t, svc)
	ctx := context.Background()
	if _, _, err := svc.SaveDraft(ctx, tpl.ID, specV1, "", "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PublishRevision(ctx, tpl.ID, 0, "alice"); err != nil {
		t.Fatal(err)
	}
	info, err := svc.ChainVersions(ctx, tpl.ID)
	if err != nil || info.Drifted {
		t.Fatalf("刚发布不应漂移: %+v err=%v", info, err)
	}
	// legacy Update 直改 template.Spec（绕过版本面）⇒ drifted 必须显形
	if _, err := svc.Update(ctx, tpl.ID, "", "", specLegacy); err != nil {
		t.Fatalf("legacy update: %v", err)
	}
	info, err = svc.ChainVersions(ctx, tpl.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !info.Drifted || info.PublishedHash == info.LiveHash {
		t.Fatalf("直改后应判漂移: %+v", info)
	}
}

func TestPublishErrors(t *testing.T) {
	svc, _ := versionFixture(t)
	tpl := seedChain(t, svc)
	ctx := context.Background()
	if _, err := svc.PublishRevision(ctx, tpl.ID, 0, "alice"); err == nil || !strings.Contains(err.Error(), "没有可发布的修订") {
		t.Fatalf("空修订发布应 400: %v", err)
	}
	if _, err := svc.PublishRevision(ctx, tpl.ID, 99, "alice"); err == nil || !strings.Contains(err.Error(), "修订不存在") {
		t.Fatalf("不存在修订应 400: %v", err)
	}
	if _, err := svc.RollbackRevision(ctx, tpl.ID, 0, "alice"); err == nil || !strings.Contains(err.Error(), "目标修订号") {
		t.Fatalf("回滚缺 rev 应 400: %v", err)
	}
}
