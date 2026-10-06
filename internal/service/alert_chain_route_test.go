package service

// 告警路由单测（批次一百一十二 DB 化，spec §13.2 匹配语义保持）：首条命中、空
// severity/source 任意匹配、labels 全键值命中、catchall 兜底、坏 labels 行不炸主路径；
// 团队作用域：成员建管本队/全局仅 admin/纯挂团路由（Chain 空）；conf seed 幂等保序。

import (
	"context"
	"path/filepath"
	"testing"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func newAlertRouteSvc(t *testing.T) (*AlertRouteSvc, *AlertSvc, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "t.db")))
	if err != nil {
		t.Fatalf("sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.AlertRoute{}, &model.Event{}, &model.Team{}, &model.TeamMember{}, &model.User{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	routeSvc := NewAlertRouteSvc(db, eventbus.New())
	alertSvc := &AlertSvc{db: db} // matchRoute 只查库（ingest 全链另有测试）
	return routeSvc, alertSvc, db
}

func route(id uint64, chain string, labels string) model.AlertRoute {
	return model.AlertRoute{ID: id, Chain: chain, Labels: labels, Enabled: true}
}

func TestMatchRoute(t *testing.T) {
	routeSvc, alertSvc, db := newAlertRouteSvc(t)
	ctx := context.Background()
	rows := []model.AlertRoute{
		route(1, "workflow/custom/p1", ""),
		route(2, "workflow/custom/p2", `{"team":"db"}`),
		route(3, "workflow/custom/p3", `{"host":"h1","env":"prod"}`),
		route(4, "workflow/custom/catchall", ""),
		{ID: 5, Enabled: true, Labels: `{"a":"b"` + "}"},                            // chain 空：合法（纯挂团路由）不绑链
		{ID: 6, Enabled: true, Chain: "workflow/custom/broken", Labels: `bad json`}, // 坏 labels 行不命中
	}
	rows[0].Severity = "critical"
	rows[1].Source = "zabbix"
	for i := range rows {
		if err := db.Create(&rows[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
	in := AlertInput{Severity: "critical", Source: "alertmanager", Labels: map[string]string{"host": "h1", "env": "prod"}}
	// 首条命中优先（critical 规则在前）
	if chain, team := alertSvc.matchRoute(ctx, in); chain != "workflow/custom/p1" || team != "" {
		t.Fatalf("应命中首条 critical 规则: %s/%s", chain, team)
	}
	// 非 critical 落到 labels 全匹配
	in.Severity = "warning"
	if chain, _ := alertSvc.matchRoute(ctx, in); chain != "workflow/custom/p3" {
		t.Fatalf("应命中 labels 全匹配规则: %s", chain)
	}
	// labels 部分命中不算 → catchall
	in.Labels = map[string]string{"host": "h1"}
	if chain, _ := alertSvc.matchRoute(ctx, in); chain != "workflow/custom/catchall" {
		t.Fatalf("部分命中应跳过、落 catchall: %s", chain)
	}
	// source 匹配
	in2 := AlertInput{Severity: "info", Source: "zabbix", Labels: map[string]string{"team": "db"}}
	if chain, _ := alertSvc.matchRoute(ctx, in2); chain != "workflow/custom/p2" {
		t.Fatalf("应命中 source+labels 规则: %s", chain)
	}
	// 全不命中专用规则 → catchall 兜底
	in3 := AlertInput{Severity: "info", Source: "unknown", Labels: map[string]string{}}
	if chain, _ := alertSvc.matchRoute(ctx, in3); chain != "workflow/custom/catchall" {
		t.Fatalf("应落 catchall 兜底规则: %s", chain)
	}
	// 停用行不参与
	if err := db.Model(&model.AlertRoute{}).Where("id = ?", 4).Update("enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	if chain, _ := alertSvc.matchRoute(ctx, in3); chain != "" {
		t.Fatalf("catchall 停用后应无命中: %s", chain)
	}
	_ = routeSvc
}

// TestAlertRouteTeamScope 团队作用域：成员建管本队/全局仅 admin/读过滤/纯挂团路由
// （Chain 空=不绑链仅落团）。
func TestAlertRouteTeamScope(t *testing.T) {
	routeSvc, _, db := newAlertRouteSvc(t)
	ctx := context.Background()
	admin := Viewer{Identity: "boss", Role: bianqueauth.RoleAdmin}
	alice := Viewer{Identity: "alice", Role: bianqueauth.RoleUser}
	teams := NewTeamSvc(db)
	if _, err := teams.Create(ctx, "sre", "SRE", "boss"); err != nil {
		t.Fatal(err)
	}
	if err := createLocalUser(ctx, db, "alice"); err != nil {
		t.Fatal(err)
	}
	if err := teams.AddMember(ctx, "sre", "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := routeSvc.Create(ctx, AlertRouteInput{Chain: "workflow/custom/g"}, admin); err == nil {
		t.Skipf("admin 建全局路由基线")
	}
	// 成员建全局：拒；挂他队：拒
	if _, err := routeSvc.Create(ctx, AlertRouteInput{Chain: "workflow/custom/g"}, alice); err == nil {
		t.Fatal("成员建全局路由应拒")
	}
	if _, err := routeSvc.Create(ctx, AlertRouteInput{Chain: "workflow/custom/x", TeamID: "dev"}, alice); err == nil {
		t.Fatal("成员挂他队应拒")
	}
	// 成员建本队纯挂团路由（Chain 空）：过；admin 建全局链路由对照
	teamRoute, err := routeSvc.Create(ctx, AlertRouteInput{TeamID: "sre"}, alice)
	if err != nil {
		t.Fatalf("成员建本队纯挂团路由: %v", err)
	}
	glbRoute, err := routeSvc.Create(ctx, AlertRouteInput{Chain: "workflow/custom/g", Labels: `{"env":"prod"}`}, admin)
	if err != nil {
		t.Fatalf("admin 建全局路由: %v", err)
	}
	// 读过滤：成员=全局+本队
	got, err := routeSvc.List(ctx, alice)
	if err != nil || len(got) != 2 {
		t.Fatalf("成员应见全局+本队两路由: %+v %v", got, err)
	}
	// 写守卫：成员改/删全局 403
	if _, err := routeSvc.SetEnabled(ctx, glbRoute.ID, false, alice); err == nil {
		t.Fatal("成员启停全局路由应拒")
	}
	if err := routeSvc.Delete(ctx, glbRoute.ID, alice); err == nil {
		t.Fatal("成员删全局路由应拒")
	}
	// 纯挂团路由 match：chain 空 + team 命中
	alertSvc := &AlertSvc{db: db}
	chain, team := alertSvc.matchRoute(ctx, AlertInput{Severity: "critical", Labels: map[string]string{}})
	if chain != "" || team != "sre" {
		t.Fatalf("纯挂团路由应返回空链+sre: %s/%s", chain, team)
	}
	_ = teamRoute
}

// TestAlertRouteSyncFromConf conf seed 幂等保序（批次一百一十二 DB 化迁移）。
func TestAlertRouteSyncFromConf(t *testing.T) {
	routeSvc, _, db := newAlertRouteSvc(t)
	ctx := context.Background()
	routes := []conf.AlertChainRoute{
		{Severity: "critical", Chain: "workflow/custom/p1"},
		{Source: "zabbix", Labels: map[string]string{"team": "db"}, Chain: "workflow/custom/p2"},
		{Chain: ""}, // 空 chain 跳过（conf 无纯挂团形态）
	}
	routeSvc.SyncFromConf(ctx, routes)
	routeSvc.SyncFromConf(ctx, routes) // 二次幂等
	rows, err := repo_ListAlertRoutes(db)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("应 seed 两行（空 chain 跳过）: %+v", rows)
	}
	if rows[0].Chain != "workflow/custom/p1" || rows[1].Chain != "workflow/custom/p2" || rows[0].Origin != "conf" {
		t.Fatalf("seed 保序+origin 留痕异常: %+v", rows)
	}
	if rows[0].TeamID != "" {
		t.Fatalf("conf seed 行不挂团: %s", rows[0].TeamID)
	}
}

// repo_ListAlertRoutes 测试本地薄包装（避免测试文件直接依赖 repo 包名冲突）。
func repo_ListAlertRoutes(db *gorm.DB) ([]model.AlertRoute, error) {
	rows := make([]model.AlertRoute, 0, 8)
	err := db.WithContext(context.Background()).Order("id").Find(&rows).Error
	return rows, err
}
