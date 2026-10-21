package repo

// 告警→链/团队路由规则的行为判定（覆盖率补齐批次）：
//
// 钉的是**匹配次序与列级写面**：
//  1. 路由行按 id 升序读取（id 升序 = 匹配次序，conf seed 保序语义）；
//  2. EnabledAlertRoutes 只取 enabled=true（匹配热路径）；
//  3. GetAlertRoute 不存在 ⇒ gorm.ErrRecordNotFound（调用方判别，不转 404）；
//  4. DeleteAlertRoute 返回是否命中；
//  5. SetAlertRouteEnabled 是**列级**更新（不得覆写同行其他列）。

import (
	"errors"
	"testing"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func seedAlertRoute(t *testing.T, db *gorm.DB, name, severity, chain string, enabled bool) *model.AlertRoute {
	t.Helper()
	row := &model.AlertRoute{
		Name: name, Severity: severity, Chain: chain,
		Enabled: enabled, Origin: "user",
	}
	if err := CreateAlertRoute(t.Context(), db, row); err != nil {
		t.Fatalf("建路由行失败: %v", err)
	}
	return row
}

// 判据 1：全量路由按 id 升序（匹配次序）。
func TestListAlertRoutesOrderAndEnabledSubset(t *testing.T) {
	db, ctx := repoFixture(t)
	r1 := seedAlertRoute(t, db, "第一条", "critical", "chain-a", true)
	r2 := seedAlertRoute(t, db, "第二条", "warning", "chain-b", false)
	r3 := seedAlertRoute(t, db, "第三条", "critical", "chain-c", true)

	all, err := ListAlertRoutes(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 3 {
		t.Fatalf("全量应 3 条: %d", len(all))
	}
	if all[0].ID != r1.ID || all[1].ID != r2.ID || all[2].ID != r3.ID {
		t.Fatalf("应按 id 升序: %+v", all)
	}
	enabled, err := EnabledAlertRoutes(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if len(enabled) != 2 {
		t.Fatalf("启用中应 2 条: %d", len(enabled))
	}
	for _, r := range enabled {
		if !r.Enabled {
			t.Fatalf("启用集不得含停用行: %+v", r)
		}
	}
}

// 判据 2：单路由读取；不存在 ⇒ ErrRecordNotFound。
func TestGetAlertRouteMissingIsNotFound(t *testing.T) {
	db, ctx := repoFixture(t)
	row := seedAlertRoute(t, db, "r1", "critical", "chain-a", true)

	got, err := GetAlertRoute(ctx, db, row.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "r1" || got.Chain != "chain-a" {
		t.Fatalf("路由行应如实返回: %+v", got)
	}
	if _, err := GetAlertRoute(ctx, db, 99999); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("不存在应返 ErrRecordNotFound: %v", err)
	}
}

// 判据 3：SaveAlertRoute 全字段更新；DeleteAlertRoute 返回命中与否。
func TestSaveAndDeleteAlertRoute(t *testing.T) {
	db, ctx := repoFixture(t)
	row := seedAlertRoute(t, db, "r1", "critical", "chain-a", true)

	row.Chain = "chain-z"
	row.Severity = "warning"
	row.TeamID = "team-1"
	if err := SaveAlertRoute(ctx, db, row); err != nil {
		t.Fatal(err)
	}
	got, err := GetAlertRoute(ctx, db, row.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Chain != "chain-z" || got.Severity != "warning" || got.TeamID != "team-1" {
		t.Fatalf("全字段更新应落库: %+v", got)
	}

	ok, err := DeleteAlertRoute(ctx, db, row.ID)
	if err != nil || !ok {
		t.Fatalf("删除应命中: ok=%v err=%v", ok, err)
	}
	if ok, err := DeleteAlertRoute(ctx, db, row.ID); err != nil || ok {
		t.Fatalf("重复删除应返回 false: ok=%v err=%v", ok, err)
	}
}

// 判据 4：启停是列级更新（不得覆写同行其他列）。
func TestSetAlertRouteEnabledIsColumnLevel(t *testing.T) {
	db, ctx := repoFixture(t)
	row := seedAlertRoute(t, db, "r1", "critical", "chain-a", true)

	if err := SetAlertRouteEnabled(ctx, db, row.ID, false); err != nil {
		t.Fatal(err)
	}
	got, err := GetAlertRoute(ctx, db, row.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Enabled {
		t.Fatal("应已停用")
	}
	if got.Name != "r1" || got.Chain != "chain-a" || got.Origin != "user" {
		t.Fatalf("启停不得覆写同行其他列: %+v", got)
	}
}
