package repo

// 链模板域的**缺口面**与分页钳制单源的行为判定（覆盖率补齐批次）：
//
// chain_template_test.go 已覆盖 slug 冲突/启停/spec 更新/绑定计数的基本路径；
// 本文件只补既有文件**未触及**的判定点，避免重复覆盖：
//  1. GetChainTemplateBySlug 无行 ⇒ 返回**原始 gorm 错误**（不是 404）——调用方按
//     「包声明链不落本表」回落放行，误当 404 直出即断链；
//  2. ListChainTemplates 全量次序：新建在前（created_at DESC, id DESC）；
//  3. SetChainTemplateEnabled / DeleteChainTemplate 行不存在 ⇒ false；
//  4. **两套分页钳制刻意并存**（repo.go）：回落型（非正或越上限 → 50）与
//     钳制型（非正 → 50，越上限 → 200）——历史流水走前者，idl 契约列表走后者。

import (
	"errors"
	"testing"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// seedChainTemplate 落一条链模板行。
func seedChainTemplate(t *testing.T, db *gorm.DB, id, slug string, enabled bool) *model.ChainTemplate {
	t.Helper()
	c := &model.ChainTemplate{ID: id, Slug: slug, Name: "链 " + slug, Description: "d", Enabled: enabled}
	if err := db.Create(c).Error; err != nil {
		t.Fatalf("建链模板失败: %v", err)
	}
	return c
}

// 判据 1：按 slug 取链——不存在返原始 gorm 错误（**不是** 404）。
func TestGetChainTemplateBySlugReturnsRawNotFound(t *testing.T) {
	db, ctx := repoFixture(t)
	seedChainTemplate(t, db, "ct-1", "workflow/custom/a", true)

	got, err := GetChainTemplateBySlug(ctx, db, "workflow/custom/a")
	if err != nil {
		t.Fatal(err)
	}
	if got.Slug != "workflow/custom/a" {
		t.Fatalf("链模板应如实返回: %+v", got)
	}
	// 无行 ⇒ 原始错误（调用方按「包声明链不落本表」回落放行）
	_, err = GetChainTemplateBySlug(ctx, db, "workflow/custom/ghost")
	if err == nil {
		t.Fatal("不存在应报错")
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("应返原始 ErrRecordNotFound: %v", err)
	}
}

// 判据 2：全量列表次序——新建在前。
func TestListChainTemplatesNewestFirst(t *testing.T) {
	db, ctx := repoFixture(t)
	seedChainTemplate(t, db, "ct-1", "workflow/custom/a", true)
	seedChainTemplate(t, db, "ct-2", "workflow/custom/b", false)

	all, err := ListChainTemplates(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 {
		t.Fatalf("全量应 2 条: %d", len(all))
	}
	if all[0].ID != "ct-2" {
		t.Fatalf("应新建在前（created_at DESC, id DESC）: %+v", all)
	}
}

// 判据 3：启停/删除对不存在的行 ⇒ false（不报错）。
func TestChainTemplateMissedRowReturnsFalse(t *testing.T) {
	db, ctx := repoFixture(t)
	if ok, err := SetChainTemplateEnabled(ctx, db, "ghost", true); err != nil || ok {
		t.Fatalf("启停不存在应返 false: ok=%v err=%v", ok, err)
	}
	if ok, err := DeleteChainTemplate(ctx, db, "ghost"); err != nil || ok {
		t.Fatalf("删除不存在应返 false: ok=%v err=%v", ok, err)
	}
}

// 判据 4：两套分页钳制并存——回落型 vs 钳制型，越界处理不同。
func TestPageClampTwoVariants(t *testing.T) {
	// 回落型：非正或越上限 → 50
	fallbackCases := map[int]int{0: 50, -1: 50, 201: 50, 1000: 50, 1: 1, 200: 200, 50: 50}
	for in, want := range fallbackCases {
		if got := ClampLimitFallback(in); got != want {
			t.Fatalf("ClampLimitFallback(%d)=%d，期望 %d", in, got, want)
		}
	}
	// 钳制型：非正 → 50；越上限 → 200（不是回落 50）
	capCases := map[int]int{0: 50, -1: 50, 201: 200, 1000: 200, 1: 1, 200: 200, 50: 50}
	for in, want := range capCases {
		if got := ClampLimitCap(in); got != want {
			t.Fatalf("ClampLimitCap(%d)=%d，期望 %d", in, got, want)
		}
	}
	// offset：负值 → 0
	if got := ClampOffset(-5); got != 0 {
		t.Fatalf("ClampOffset(-5)=%d，期望 0", got)
	}
	if got := ClampOffset(7); got != 7 {
		t.Fatalf("ClampOffset(7)=%d，期望 7", got)
	}
	if got := ClampOffset(0); got != 0 {
		t.Fatalf("ClampOffset(0)=%d，期望 0", got)
	}
}
