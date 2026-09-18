package repo

// ChainTemplate repo 单测：slug 唯一冲突、启停过滤、automation 绑定计数（删除前置裁决）。

import (
	"context"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func chainTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.ChainTemplate{}, &model.Automation{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestChainTemplateCRUD(t *testing.T) {
	db := chainTestDB(t)
	ctx := context.Background()
	tpl := &model.ChainTemplate{ID: "c1", Slug: "workflow/custom/a", Name: "A 链", Spec: []byte(`{"slug":"workflow/custom/a"}`), Enabled: true}
	if err := CreateChainTemplate(ctx, db, tpl); err != nil {
		t.Fatal(err)
	}
	// slug 唯一冲突 → 409 业务错误（文案含「已被占用」）
	dup := &model.ChainTemplate{ID: "c2", Slug: "workflow/custom/a", Spec: []byte("{}")}
	err := CreateChainTemplate(ctx, db, dup)
	if err == nil || !strings.Contains(err.Error(), "已被占用") {
		t.Fatalf("重复 slug 应返回冲突错误, got %v", err)
	}
	// 往返
	got, err := GetChainTemplateBySlug(ctx, db, "workflow/custom/a")
	if err != nil || got.ID != "c1" || !got.Enabled {
		t.Fatalf("按 slug 取失败: %v %+v", err, got)
	}
	// 启停 + 过滤
	if ok, err := SetChainTemplateEnabled(ctx, db, "c1", false); err != nil || !ok {
		t.Fatalf("停用失败: %v %v", ok, err)
	}
	ens, err := ListEnabledChainTemplates(ctx, db)
	if err != nil || len(ens) != 0 {
		t.Fatalf("停用后 enabled 集应空: %v %d", err, len(ens))
	}
	// 更新 spec
	if err := UpdateChainTemplateSpec(ctx, db, "c1", "A2", "改", []byte(`{"slug":"workflow/custom/a","v":2}`)); err != nil {
		t.Fatal(err)
	}
	got, _ = GetChainTemplate(ctx, db, "c1")
	if got.Name != "A2" || string(got.Spec) != `{"slug":"workflow/custom/a","v":2}` {
		t.Fatalf("更新未落库: %+v", got)
	}
	// 删除
	if ok, err := DeleteChainTemplate(ctx, db, "c1"); err != nil || !ok {
		t.Fatalf("删除失败: %v %v", ok, err)
	}
	if _, err := GetChainTemplate(ctx, db, "c1"); err == nil {
		t.Fatal("删除后应 404")
	}
}

func TestCountChainAutomations(t *testing.T) {
	db := chainTestDB(t)
	ctx := context.Background()
	if n, err := CountChainAutomations(ctx, db, "workflow/custom/a"); err != nil || n != 0 {
		t.Fatalf("初始应为 0: %d %v", n, err)
	}
	if err := db.Create(&model.Automation{ID: "am1", Entry: "chain", ExpertSlug: "workflow/custom/a", Title: "x"}).Error; err != nil {
		t.Fatal(err)
	}
	// entry!=chain 的同 slug 绑定不算（expert 粘性场景）
	if err := db.Create(&model.Automation{ID: "am2", Entry: "patrol", ExpertSlug: "workflow/custom/a", Title: "y"}).Error; err != nil {
		t.Fatal(err)
	}
	if n, err := CountChainAutomations(ctx, db, "workflow/custom/a"); err != nil || n != 1 {
		t.Fatalf("仅 entry=chain 计入: %d %v", n, err)
	}
}
