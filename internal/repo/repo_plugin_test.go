package repo

// 插件（领域包）登记与插拔 toggle 的行为判定（覆盖率补齐批次）：
//
// 钉的是**upsert 的列白名单**（这是本域最容易出静默 bug 的面）：
//  1. UpsertPlugin 命中同名行 ⇒ 只更新元数据列（source/origin/version/api_version/
//     fingerprint/updated_at），**Disabled 与 InstalledAt 不得被覆盖**
//     （升级须保留用户启停组合与首次安装时间）；
//  2. SetPluginDisabled 只写状态列 + 操作者；
//  3. ListDisabledPlugins 只列禁用包名；
//  4. UpsertExpertToggle / UpsertMcpToggle 同为 upsert：命中行更新状态/操作者/
//     时间/覆盖列——MCP 侧零值照写（PackActivated=false / CredsOverride="" 是
//     合法终态，禁改回 struct Updates 的跳零值形态）；
//  5. DeleteExpertTogglesNotIn 是漂移清理：包卸载后残留行（重装同名包即重置启用）；
//     slugs 非空 ⇒ 只留白名单内；slugs 空 ⇒ 全清。

import (
	"encoding/json"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// 判据 1：插件 upsert 不覆盖 Disabled / InstalledAt。
func TestUpsertPluginPreservesDisabledAndInstalledAt(t *testing.T) {
	db, ctx := repoFixture(t)
	installed := time.Now().Truncate(time.Second)
	if err := UpsertPlugin(ctx, db, &model.Plugin{
		Name: "os-basics", Source: "core", Version: "1.0.0", APIVersion: 1,
		Disabled: true, InstalledAt: installed,
	}); err != nil {
		t.Fatal(err)
	}
	got, err := GetPlugin(ctx, db, "os-basics")
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || !got.Disabled {
		t.Fatalf("插件应已登记且为禁用: %+v", got)
	}
	// 升级 upsert：新元数据落库，但 Disabled / InstalledAt 保持
	if err := UpsertPlugin(ctx, db, &model.Plugin{
		Name: "os-basics", Source: "market", Origin: "hub", Version: "2.0.0", APIVersion: 2,
		Disabled: false, InstalledAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	upgraded, err := GetPlugin(ctx, db, "os-basics")
	if err != nil {
		t.Fatal(err)
	}
	if upgraded.Version != "2.0.0" || upgraded.Source != "market" || upgraded.APIVersion != 2 {
		t.Fatalf("元数据列应被更新: %+v", upgraded)
	}
	if !upgraded.Disabled {
		t.Fatal("升级不得覆盖用户的禁用状态")
	}
	if !upgraded.InstalledAt.Equal(installed) {
		t.Fatalf("升级不得覆盖首次安装时间: %v", upgraded.InstalledAt)
	}

	// 列级禁用切换只写状态列 + 操作者
	if err := SetPluginDisabled(ctx, db, "os-basics", false, "alice"); err != nil {
		t.Fatal(err)
	}
	toggled, err := GetPlugin(ctx, db, "os-basics")
	if err != nil {
		t.Fatal(err)
	}
	if toggled.Disabled {
		t.Fatal("应已解禁")
	}
	if toggled.UpdatedBy != "alice" {
		t.Fatalf("操作者应落库: %q", toggled.UpdatedBy)
	}
	if toggled.Version != "2.0.0" {
		t.Fatalf("列级启停不得覆写元数据: %+v", toggled)
	}
}

// 判据 2：禁用名单只列禁用包；卸载删行。
func TestListDisabledPluginsAndDelete(t *testing.T) {
	db, ctx := repoFixture(t)
	if err := UpsertPlugin(ctx, db, &model.Plugin{Name: "a", Source: "core"}); err != nil {
		t.Fatal(err)
	}
	if err := UpsertPlugin(ctx, db, &model.Plugin{Name: "b", Source: "core", Disabled: true}); err != nil {
		t.Fatal(err)
	}
	disabled, err := ListDisabledPlugins(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if len(disabled) != 1 || disabled[0] != "b" {
		t.Fatalf("禁用名单应只含禁用包: %v", disabled)
	}
	all, err := ListPlugins(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 {
		t.Fatalf("全量插件应 2 条: %d", len(all))
	}
	if err := DeletePlugin(ctx, db, "b"); err != nil {
		t.Fatal(err)
	}
	gone, err := GetPlugin(ctx, db, "b")
	if err != nil {
		t.Fatal(err)
	}
	if gone != nil {
		t.Fatalf("插件应已卸载: %+v", gone)
	}
}

// 判据 3：专家 toggle upsert + 漂移清理。
func TestExpertToggleUpsertAndDriftCleanup(t *testing.T) {
	db, ctx := repoFixture(t)
	if err := UpsertExpertToggle(ctx, db, &model.ExpertToggle{
		Slug: "k8sgpt", Disabled: true, UpdatedBy: "alice",
	}); err != nil {
		t.Fatal(err)
	}
	got, err := GetExpertToggle(ctx, db, "k8sgpt")
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || !got.Disabled {
		t.Fatalf("专家 toggle 应已登记: %+v", got)
	}
	// 命中行 upsert 更新状态列
	if err := UpsertExpertToggle(ctx, db, &model.ExpertToggle{
		Slug: "k8sgpt", Disabled: false, UpdatedBy: "bob",
		SkillsOverride: json.RawMessage(`["skill-a"]`),
	}); err != nil {
		t.Fatal(err)
	}
	updated, err := GetExpertToggle(ctx, db, "k8sgpt")
	if err != nil {
		t.Fatal(err)
	}
	if updated.Disabled {
		t.Fatal("状态应被更新")
	}
	if updated.UpdatedBy != "bob" {
		t.Fatalf("操作者应被更新: %q", updated.UpdatedBy)
	}
	if string(updated.SkillsOverride) != `["skill-a"]` {
		t.Fatalf("技能覆盖应被更新: %s", updated.SkillsOverride)
	}

	// 漂移清理：白名单外的行被删
	if err := UpsertExpertToggle(ctx, db, &model.ExpertToggle{Slug: "ghost", Disabled: false}); err != nil {
		t.Fatal(err)
	}
	if err := DeleteExpertTogglesNotIn(ctx, db, []string{"k8sgpt"}); err != nil {
		t.Fatal(err)
	}
	left, err := ListExpertToggles(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 1 || left[0].Slug != "k8sgpt" {
		t.Fatalf("漂移行应被清理: %+v", left)
	}
	// 白名单为空 ⇒ 全清
	if err := DeleteExpertTogglesNotIn(ctx, db, nil); err != nil {
		t.Fatal(err)
	}
	left, err = ListExpertToggles(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 0 {
		t.Fatalf("空白名单应全清: %+v", left)
	}
}

// 判据 4：MCP toggle upsert 的治理三轴，零值照写。
func TestMcpToggleUpsertWritesZeroValues(t *testing.T) {
	db, ctx := repoFixture(t)
	if err := UpsertMcpToggle(ctx, db, &model.McpToggle{
		Server: "argus", Disabled: true, PackActivated: true, CredsOverride: `["cred-a"]`,
	}); err != nil {
		t.Fatal(err)
	}
	got, err := GetMcpToggle(ctx, db, "argus")
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || !got.Disabled || !got.PackActivated {
		t.Fatalf("MCP toggle 应已登记: %+v", got)
	}
	// 命中行 upsert：PackActivated=false 与 CredsOverride="" 是合法终态，必须写进去
	if err := UpsertMcpToggle(ctx, db, &model.McpToggle{
		Server: "argus", Disabled: false, PackActivated: false, CredsOverride: "",
	}); err != nil {
		t.Fatal(err)
	}
	updated, err := GetMcpToggle(ctx, db, "argus")
	if err != nil {
		t.Fatal(err)
	}
	if updated.PackActivated {
		t.Fatal("PackActivated=false 必须写进去（零值是合法终态）")
	}
	if updated.CredsOverride != "" {
		t.Fatalf("CredsOverride 空串必须写进去: %q", updated.CredsOverride)
	}
	if updated.Disabled {
		t.Fatal("禁用位应被更新")
	}
	all, err := ListMcpToggles(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 {
		t.Fatalf("全量 toggle 应 1 条: %d", len(all))
	}
}
