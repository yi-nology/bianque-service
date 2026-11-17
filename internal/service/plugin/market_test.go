// 市场浏览/安装服务层单测（批598 A 段）：假 hub=临时目录（本地路径透传不 clone），
// reload 以 stub 注入（目录原子性与登记语义在本层验证；校验矩阵由 experts.Reload
// 实装与 e2e 覆盖）。覆盖：目录合并登记态（已装徽标/版本过时）、按名安装全链
// （repo 行 source=market + 审计 source 记 hub + reload 调用 + staging 清扫）、
// 「已存在」拒绝路径、未知包可判别错误、来源缺省补官方 hub。
package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/markettool"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/audit"
)

// writeFakeHub 造一个最小 hub（demo-pack 一个包）+ 根 index.json，版本可指定。
func writeFakeHub(t *testing.T, version string) string {
	t.Helper()
	root := t.TempDir()
	packDir := filepath.Join(root, "packs", "demo-pack")
	if err := os.MkdirAll(packDir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := "api_version: 1\nname: demo-pack\nversion: " + version + "\ndescription: 演示包\n"
	if err := os.WriteFile(filepath.Join(packDir, "pack.yaml"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	index := `{"generated_at":"2026-11-18","tool":"bq-markettool index-gen","packs":[` +
		`{"name":"demo-pack","version":"` + version + `","api_version":1,"description":"演示包",` +
		`"path":"packs/demo-pack","experts":[],"skills":0,"changes":0,"chain":false}]}`
	if err := os.WriteFile(filepath.Join(root, "index.json"), []byte(index), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

// marketFixture 带审计面的市场夹具：db 保留供断言（bq_plugin 行 + bq_audit_log 行）。
func marketFixture(t *testing.T) (svc *PluginSvc, hub string, db *gorm.DB, calls *[]string) {
	t.Helper()
	database, err := gorm.Open(sqlite.Open(":memory:"))
	if err != nil {
		t.Fatal(err)
	}
	if err := database.AutoMigrate(&model.Plugin{}, &model.ExpertToggle{}, &model.McpToggle{}, &model.AuditLog{}); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	svc = NewPluginSvc(database, &agents.SnapshotStore{}, root)
	calls = &[]string{}
	svc.SetReload(func(ctx context.Context) error {
		*calls = append(*calls, "reload")
		return nil
	})
	svc.SetAudit(audit.NewAuditSvc(database, 0, audit.AuditForwardConfig{}))
	hub = writeFakeHub(t, "1.0.0")
	svc.SetMarketSource(hub, "")
	return svc, hub, database, calls
}

func TestSetMarketSourceDefaultsToOfficialHub(t *testing.T) {
	svc := NewPluginSvc(nil, &agents.SnapshotStore{}, t.TempDir())
	svc.SetMarketSource("", "")
	if svc.hubURL != markettool.DefaultHubURL {
		t.Fatalf("空来源应补缺省官方 hub: got %q", svc.hubURL)
	}
	local := t.TempDir()
	svc.SetMarketSource(local+" ", " main ")
	if svc.hubURL != local || svc.hubRef != "main" {
		t.Fatalf("显式来源应去空白生效: got %q ref %q", svc.hubURL, svc.hubRef)
	}
}

func TestMarketCatalogMergesInstalledState(t *testing.T) {
	svc, hub, _, _ := marketFixture(t)
	ctx := context.Background()
	// 未装：条目在、无已装徽标；展示元数据（hub 来源 + index 生成时间）齐。
	cat, err := svc.MarketCatalog(ctx)
	if err != nil {
		t.Fatalf("catalog: %v", err)
	}
	if cat.HubURL != hub || cat.GeneratedAt != "2026-11-18" {
		t.Fatalf("展示元数据错误: %+v", cat)
	}
	if len(cat.Entries) != 1 || cat.Entries[0].Name != "demo-pack" ||
		cat.Entries[0].Version != "1.0.0" || cat.Entries[0].Installed {
		t.Fatalf("未装态条目错误: %+v", cat.Entries)
	}
	// 装 hub 旧版 bundle：已装徽标 + 版本一致 → 不过时。
	bundle := mkBundle(t, filepath.Join(os.TempDir(), "bqtest-mkt-list", "v1"), "demo-pack")
	defer func() { _ = os.RemoveAll(filepath.Dir(bundle)) }()
	if _, err := svc.Install(ctx, bundle, "", false, false, "tester"); err != nil {
		t.Fatalf("install: %v", err)
	}
	cat, err = svc.MarketCatalog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	e := cat.Entries[0]
	if !e.Installed || e.InstalledVersion != "1.0.0" || e.VersionStale {
		t.Fatalf("已装同版态错误: %+v", e)
	}
	// hub 升到 2.0.0：同包不同版 → version_stale。
	fresh := writeFakeHub(t, "2.0.0")
	svc.SetMarketSource(fresh, "")
	cat, err = svc.MarketCatalog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if e := cat.Entries[0]; !e.VersionStale {
		t.Fatalf("版本过时应判真: %+v", e)
	}
}

func TestMarketInstallFullChain(t *testing.T) {
	svc, hub, db, calls := marketFixture(t)
	ctx := context.Background()
	v, err := svc.MarketInstall(ctx, "demo-pack", false, "tester")
	if err != nil {
		t.Fatalf("market install: %v", err)
	}
	if v.Name != "demo-pack" || v.Source != agents.PackSourceMarket {
		t.Fatalf("返回视图错误: %+v", v)
	}
	// 目录激活 + reload 调用一次 + bq_plugin 行 source=market。
	if _, serr := os.Stat(filepath.Join(svc.expertsDir, "demo-pack")); serr != nil {
		t.Fatal("包目录未激活")
	}
	if len(*calls) != 1 {
		t.Fatalf("应触发一次 reload: %v", *calls)
	}
	row, err := repo.GetPlugin(ctx, db, "demo-pack")
	if err != nil || row == nil {
		t.Fatalf("登记行: %v %+v", err, row)
	}
	if row.Source != agents.PackSourceMarket || row.Version != "1.0.0" || row.UpdatedBy != "tester" {
		t.Fatalf("登记错误: %+v", row)
	}
	// 审计：action=plugin.install 且 source 记 hub 来源（不是装完即清的 staging 死路径）。
	var logs []model.AuditLog
	if err := db.Where("action = ?", audit.AuditPluginInstall).Find(&logs).Error; err != nil {
		t.Fatal(err)
	}
	if len(logs) != 1 {
		t.Fatalf("应恰一条安装审计: %d", len(logs))
	}
	var detail map[string]any
	if err := json.Unmarshal(logs[0].Detail, &detail); err != nil {
		t.Fatalf("审计 detail 解析: %v", err)
	}
	if detail["source"] != hub {
		t.Fatalf("审计 source 应记 hub URL: %v", detail["source"])
	}
	// staging 无残留（市场 staging 在 tmp，由 cleanup 清；包目录已在 experts/）。
	if entries, _ := os.ReadDir(filepath.Join(svc.expertsDir, "_staging")); len(entries) != 0 {
		t.Fatalf("staging 残留: %v", entries)
	}
	// 再装同名 →「已存在」拒绝（升级走既有 upgrade 端点），不产生第二条安装审计。
	if _, err := svc.MarketInstall(ctx, "demo-pack", false, "tester"); err == nil ||
		!strings.Contains(err.Error(), "已存在") {
		t.Fatalf("重复安装应拒且说明升级路径: %v", err)
	}
	var n int64
	db.Model(&model.AuditLog{}).Where("action = ?", audit.AuditPluginInstall).Count(&n)
	if n != 1 {
		t.Fatalf("拒绝路径不应追加安装审计: %d", n)
	}
}

func TestMarketInstallUnknownPackIsDiscernible(t *testing.T) {
	svc, _, _, _ := marketFixture(t)
	_, err := svc.MarketInstall(context.Background(), "no-such-pack", false, "tester")
	if !errors.Is(err, markettool.ErrPackNotFound) {
		t.Fatalf("未知包应判别为 ErrPackNotFound: %v", err)
	}
}
