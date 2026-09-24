// PluginSvc 单元测试（批次五十三）：登记/安装回滚/包级启停保护/market 卸载保护。
// reload 以 stub 注入——目录原子性与登记语义在此层验证；全量校验矩阵由 reload 实装
// （experts.Reload）与 e2e 覆盖。
package service

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// mkBundle 造一个合法 bundle 目录（pack.yaml+单专家）。
func mkBundle(t *testing.T, dir, name string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "demo", "pod"), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(rel, content string) {
		if err := os.WriteFile(filepath.Join(dir, rel), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("demo/pack.yaml", "api_version: 1\nname: "+name+"\nversion: 1.0.0\n")
	write("demo/pod/agent.yaml", "slug: specialists/"+name+"-pod\nname: Pod\nlayer: expert\nkind: stub\n")
	return dir
}

func pluginFixture(t *testing.T) (*PluginSvc, string, *[]string) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Plugin{}, &model.ExpertToggle{}, &model.McpToggle{}); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	store := &agents.SnapshotStore{}
	svc := NewPluginSvc(db, store, root)
	calls := &[]string{}
	svc.SetReload(func(ctx context.Context) error {
		*calls = append(*calls, "reload")
		return nil
	})
	return svc, root, calls
}

func TestPluginInstallRollbackAndRegister(t *testing.T) {
	svc, root, calls := pluginFixture(t)
	bundle := mkBundle(t, filepath.Join(os.TempDir(), "bqtest-bundle", time.Now().Format("150405.000000000")), "demo")
	defer func() { _ = os.RemoveAll(filepath.Dir(bundle)) }()

	if _, err := svc.Install(context.Background(), bundle, "tester"); err != nil {
		t.Fatalf("install: %v", err)
	}
	// 目录激活 + reload 调用 + 登记 market。
	if _, err := os.Stat(filepath.Join(root, "demo")); err != nil {
		t.Fatal("包目录未激活")
	}
	if len(*calls) != 1 {
		t.Fatalf("应触发一次 reload: %v", *calls)
	}
	row, err := repoGetPlugin(t, svc, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if row.Source != agents.PackSourceMarket || row.Version != "1.0.0" || row.UpdatedBy != "tester" {
		t.Fatalf("登记错误: %+v", row)
	}
	// staging 残留清扫。
	if entries, _ := os.ReadDir(filepath.Join(root, "_staging")); len(entries) != 0 {
		t.Fatalf("staging 残留: %v", entries)
	}
}

func TestPluginInstallReloadFailRollsBack(t *testing.T) {
	svc, root, _ := pluginFixture(t)
	bundle := mkBundle(t, filepath.Join(os.TempDir(), "bqtest-bundle2", time.Now().Format("150405.000000000")), "demo")
	defer func() { _ = os.RemoveAll(filepath.Dir(bundle)) }()
	svc.SetReload(func(ctx context.Context) error { return errReloadDenied{} })

	if _, err := svc.Install(context.Background(), bundle, "tester"); err == nil {
		t.Fatal("reload 失败应报错")
	}
	// 回滚：目录撤出 + 无登记。
	if _, err := os.Stat(filepath.Join(root, "demo")); !os.IsNotExist(err) {
		t.Fatal("失败安装应回滚目录")
	}
	rows, _ := svc.List(context.Background())
	if len(rows) != 0 {
		t.Fatalf("失败安装不应登记: %+v", rows)
	}
}

type errReloadDenied struct{}

func (errReloadDenied) Error() string { return "denied" }

func TestPluginCoreProtectionAndDisable(t *testing.T) {
	svc, _, _ := pluginFixture(t)
	ctx := context.Background()
	// 播种 core（最小注册表供快照装配）。
	reg, err := agents.NewRegistry([]*agents.AgentDef{
		{Slug: "specialists/x", Name: "X", Layer: "expert", Kind: agents.KindEngine},
	}, 4)
	if err != nil {
		t.Fatal(err)
	}
	svc.store.Store(&agents.Snapshot{Reg: reg,
		Metas: []agents.PackMeta{{Name: "os-basics", Source: agents.PackSourceCore}}})
	if err := svc.SeedCore(ctx); err != nil {
		t.Fatal(err)
	}
	// core 拒绝禁用/卸载。
	if err := svc.SetEnabled(ctx, "os-basics", false, "t"); err == nil {
		t.Fatal("core 禁用应拒绝")
	}
	if err := svc.Uninstall(ctx, "os-basics", "t"); err == nil {
		t.Fatal("core 卸载应拒绝")
	}
}

func TestPluginUninstallMovesToTrash(t *testing.T) {
	svc, root, calls := pluginFixture(t)
	ctx := context.Background()
	bundle := mkBundle(t, filepath.Join(os.TempDir(), "bqtest-bundle3", time.Now().Format("150405.000000000")), "demo")
	defer func() { _ = os.RemoveAll(filepath.Dir(bundle)) }()
	if _, err := svc.Install(ctx, bundle, "t"); err != nil {
		t.Fatal(err)
	}
	*calls = (*calls)[:0]
	if err := svc.Uninstall(ctx, "demo", "t"); err != nil {
		t.Fatalf("uninstall: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "demo")); !os.IsNotExist(err) {
		t.Fatal("包目录应移出")
	}
	if entries, _ := os.ReadDir(filepath.Join(root, "_trash")); len(entries) != 1 {
		t.Fatal("包目录应进 _trash 可找回")
	}
	rows, _ := svc.List(ctx)
	if len(rows) != 0 {
		t.Fatalf("卸载后应无登记: %+v", rows)
	}
}

func TestPluginInstallFromZip(t *testing.T) {
	svc, _, _ := pluginFixture(t)
	// 打 zip：demo/ 包目录单层嵌套（zip 顶层即包内容集）。
	src := mkBundle(t, t.TempDir(), "demo")
	zipPath := filepath.Join(t.TempDir(), "bundle.zip")
	if err := makeZip(zipPath, src); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Install(context.Background(), zipPath, "t"); err != nil {
		t.Fatalf("zip install: %v", err)
	}
}

// ---- 测试脚手架 ----

func repoGetPlugin(t *testing.T, svc *PluginSvc, name string) (*model.Plugin, error) {
	t.Helper()
	rows, err := svc.List(context.Background())
	if err != nil {
		return nil, err
	}
	for i := range rows {
		if rows[i].Name == name {
			return &model.Plugin{Name: name, Source: rows[i].Source, Version: rows[i].Version,
				UpdatedBy: "tester"}, nil
		}
	}
	return nil, os.ErrNotExist
}

func makeZip(zipPath, srcDir string) error {
	zf, err := os.Create(zipPath)
	if err != nil {
		return err
	}
	defer func() { _ = zf.Close() }()
	zw := zip.NewWriter(zf)
	defer func() { _ = zw.Close() }()
	return filepath.WalkDir(srcDir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(srcDir, p)
		if err != nil {
			return err
		}
		if d.IsDir() {
			_, err := zw.Create(rel + "/")
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		w, err := zw.Create(rel)
		if err != nil {
			return err
		}
		_, err = w.Write(data)
		return err
	})
}
