// PluginSvc 单元测试（批次五十三）：登记/安装回滚/包级启停保护/market 卸载保护。
// reload 以 stub 注入——目录原子性与登记语义在此层验证；全量校验矩阵由 reload 实装
// （experts.Reload）与 e2e 覆盖。
package plugin

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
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

	if _, err := svc.Install(context.Background(), bundle, "", false, false, "tester"); err != nil {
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

	if _, err := svc.Install(context.Background(), bundle, "", false, false, "tester"); err == nil {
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
	if _, err := svc.Install(ctx, bundle, "", false, false, "t"); err != nil {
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
	if _, err := svc.Install(context.Background(), zipPath, "", false, false, "t"); err != nil {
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

// TestPluginCoreTakeover 社区接管（bianque-hub 上游化）：core 包 Upgrade 遇带
// provenance.json 的 bundle 允许原位接管——目录换血入 _trash、登记翻 market、
// Origin 取自 provenance base_url；无来源标记的匿名 bundle 仍拒（铁律不破）。
func TestPluginCoreTakeover(t *testing.T) {
	svc, root, calls := pluginFixture(t)
	ctx := context.Background()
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
	// 内置包目录在位（Upgrade 会把它挪进 _trash）。
	if err := os.MkdirAll(filepath.Join(root, "os-basics"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "os-basics", "pack.yaml"), []byte("api_version: 1\nname: os-basics\nversion: 1.2.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 匿名 bundle（无 provenance）：拒绝——stagePack 同名冲突闸门或 ErrCorePlugin
	// 均为合法拦截（铁律=匿名 bundle 不得动 core 包）。
	anon := mkBundle(t, t.TempDir(), "os-basics")
	if _, err := svc.Upgrade(ctx, "os-basics", filepath.Join(anon, "demo"), "", false, false, "t"); err == nil {
		t.Fatal("无 provenance 的 core 升级应被拒绝")
	} else if err != ErrCorePlugin && !strings.Contains(err.Error(), "core 包冲突") {
		t.Fatalf("拦截错误应为 ErrCorePlugin 或同名冲突闸门，得到 %v", err)
	}

	// 带 provenance 的社区 bundle：接管成功。
	comm := mkBundle(t, t.TempDir(), "os-basics")
	if err := os.WriteFile(filepath.Join(comm, "demo", "provenance.json"),
		[]byte(`{"base_url":"https://github.com/yi-nology/bianque-hub","pack":"os-basics"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	view, err := svc.Upgrade(ctx, "os-basics", filepath.Join(comm, "demo"), "", false, false, "t")
	if err != nil {
		t.Fatal(err)
	}
	if view.Source != agents.PackSourceMarket {
		t.Fatalf("接管后 source 应翻 market，得到 %s", view.Source)
	}
	if view.Origin != "github.com" {
		t.Fatalf("接管后 origin 应取 provenance 域名，得到 %q", view.Origin)
	}
	if _, err := os.Stat(filepath.Join(root, "os-basics", "provenance.json")); err != nil {
		t.Fatal("接管后目标目录应为社区版（provenance.json 在位）")
	}
	trash, _ := filepath.Glob(filepath.Join(root, "_trash", "os-basics-*"))
	if len(trash) != 1 {
		t.Fatalf("旧内置版应入 _trash 恰一份，得到 %v", trash)
	}
	row, err := repo.GetPlugin(ctx, svc.db, "os-basics")
	if err != nil || row == nil {
		t.Fatalf("登记行应保留: %v", err)
	}
	if row.Source != agents.PackSourceMarket || row.Origin != "github.com" {
		t.Fatalf("登记行应翻 market/github.com，得到 %s/%s", row.Source, row.Origin)
	}
	if len(*calls) != 1 {
		t.Fatalf("接管应触发一次 reload，得到 %d", len(*calls))
	}
}

// TestSeedCoreRegistersMarketSource 落盘式 market 包（harvest/install --dest/手工拷贝，
// 目录带 provenance.json）重启后按快照声明的 market 登记——此前硬编码 core 导致
// 插件页错档、卸载/禁用保护语义与目录事实不一致。
func TestSeedCoreRegistersMarketSource(t *testing.T) {
	svc, _, _ := pluginFixture(t)
	ctx := context.Background()
	reg, err := agents.NewRegistry([]*agents.AgentDef{
		{Slug: "specialists/x", Name: "X", Layer: "expert", Kind: agents.KindEngine},
	}, 4)
	if err != nil {
		t.Fatal(err)
	}
	svc.store.Store(&agents.Snapshot{Reg: reg, Metas: []agents.PackMeta{
		{Name: "os-basics", Source: agents.PackSourceCore},
		{Name: "oo-devops", Source: agents.PackSourceMarket, Origin: "openocta.com"},
	}})
	if err := svc.SeedCore(ctx); err != nil {
		t.Fatal(err)
	}
	core, err := repo.GetPlugin(ctx, svc.db, "os-basics")
	if err != nil || core == nil || core.Source != agents.PackSourceCore {
		t.Fatalf("seed 包应登记 core: %+v %v", core, err)
	}
	market, err := repo.GetPlugin(ctx, svc.db, "oo-devops")
	if err != nil || market == nil || market.Source != agents.PackSourceMarket {
		t.Fatalf("落盘 market 包应登记 market: %+v %v", market, err)
	}
	if market.Origin != "openocta.com" {
		t.Fatalf("market 登记应带 Origin，得到 %q", market.Origin)
	}
	// 幂等：已有行（含接管后的 market os-basics）不被 boot 重置回 core。
	if err := repo.UpsertPlugin(ctx, svc.db, &model.Plugin{Name: "os-basics", Source: agents.PackSourceMarket,
		Origin: "github.com", Version: "1.3.0", APIVersion: 1}); err != nil {
		t.Fatal(err)
	}
	if err := svc.SeedCore(ctx); err != nil {
		t.Fatal(err)
	}
	row, _ := repo.GetPlugin(ctx, svc.db, "os-basics")
	if row.Source != agents.PackSourceMarket || row.Version != "1.3.0" {
		t.Fatalf("boot 播种不得覆盖已有 market 行: %+v", row)
	}
}

// 血缘装配（2026-10-05 专家级子集安装批次）：迷你包 provenance.json 的
// derived_from 进插件视图；源包在位且版本不一致 = derived_stale 提示。
func TestPluginListDerivedFrom(t *testing.T) {
	svc, root, _ := pluginFixture(t)
	ctx := context.Background()
	// 迷你包目录（派生形态：provenance.json 带 derived_from）
	write := func(rel, content string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("os-basics.system-patrol/pack.yaml", "api_version: 1\nname: os-basics.system-patrol\nversion: 1.3.0\n")
	write("os-basics.system-patrol/provenance.json", `{"base_url":"https://github.com/yi-nology/bianque-hub",`+
		`"derived_from":{"pack":"os-basics","version":"1.3.0","expert":"system-patrol"}}`)
	write("os-basics.system-patrol/patrol/agent.yaml", "slug: specialists/system-patrol\nname: Patrol\nkind: stub\n")
	// 整包对照（无血缘）
	write("plain/pack.yaml", "api_version: 1\nname: plain\nversion: 2.0.0\n")
	write("plain/provenance.json", `{"base_url":"https://github.com/yi-nology/bianque-hub"}`)

	reg, err := agents.NewRegistry([]*agents.AgentDef{
		{Slug: "specialists/system-patrol", Name: "Patrol", Layer: "expert", Kind: agents.KindStub},
	}, 4)
	if err != nil {
		t.Fatal(err)
	}
	svc.store.Store(&agents.Snapshot{Reg: reg, Metas: []agents.PackMeta{
		{Name: "os-basics", Source: agents.PackSourceCore, Version: "1.3.2"}, // 源包已前进
		{Name: "os-basics.system-patrol", Source: agents.PackSourceMarket, Version: "1.3.0"},
		{Name: "plain", Source: agents.PackSourceMarket, Version: "2.0.0"},
	}})
	if err := svc.SeedCore(ctx); err != nil {
		t.Fatal(err)
	}
	rows, err := svc.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]PluginAdminView{}
	for _, r := range rows {
		byName[r.Name] = r
	}
	mini := byName["os-basics.system-patrol"]
	if mini.Name == "" || mini.DerivedFrom == nil {
		t.Fatalf("迷你包应带血缘: %+v", mini)
	}
	if mini.DerivedFrom.Pack != "os-basics" || mini.DerivedFrom.Version != "1.3.0" || mini.DerivedFrom.Expert != "system-patrol" {
		t.Fatalf("血缘字段不符: %+v", mini.DerivedFrom)
	}
	if mini.DerivedStale == nil || !*mini.DerivedStale {
		t.Fatalf("源包 1.3.0→1.3.2 应标 stale: %+v", mini.DerivedStale)
	}
	plain := byName["plain"]
	if plain.DerivedFrom != nil || plain.DerivedStale != nil {
		t.Fatalf("整包不得误标血缘: %+v", plain)
	}
}

// TestPluginKnowledgeSyncHook 包生命周期触发知识同步：安装/启用=物化，禁用/卸载=清理；
// 同步失败只告警，不影响安装/启停结果。
func TestPluginKnowledgeSyncHook(t *testing.T) {
	svc, _, _ := pluginFixture(t)
	var calls []string
	svc.SetPackKnowledgeSync(func(_ context.Context, pack, _ string, enabled bool) error {
		calls = append(calls, pack+":"+map[bool]string{true: "on", false: "off"}[enabled])
		return nil
	})
	bundle := mkBundle(t, filepath.Join(os.TempDir(), "bqtest-kb", time.Now().Format("150405.000000000")), "demo")
	defer func() { _ = os.RemoveAll(filepath.Dir(bundle)) }()
	ctx := context.Background()
	if _, err := svc.Install(ctx, bundle, "", false, false, "tester"); err != nil {
		t.Fatalf("install: %v", err)
	}
	if err := svc.SetEnabled(ctx, "demo", false, "tester"); err != nil {
		t.Fatalf("disable: %v", err)
	}
	if err := svc.SetEnabled(ctx, "demo", true, "tester"); err != nil {
		t.Fatalf("enable: %v", err)
	}
	if err := svc.Uninstall(ctx, "demo", "tester"); err != nil {
		t.Fatalf("uninstall: %v", err)
	}
	want := []string{"demo:on", "demo:off", "demo:on", "demo:off"}
	if len(calls) != len(want) {
		t.Fatalf("calls=%v want=%v", calls, want)
	}
	for i := range want {
		if calls[i] != want[i] {
			t.Fatalf("calls=%v want=%v", calls, want)
		}
	}

	// 同步失败不阻断安装。
	svc.SetPackKnowledgeSync(func(context.Context, string, string, bool) error { return errReloadDenied{} })
	bundle2 := mkBundle(t, filepath.Join(os.TempDir(), "bqtest-kb2", time.Now().Format("150405.000000000")), "demo2")
	defer func() { _ = os.RemoveAll(filepath.Dir(bundle2)) }()
	if _, err := svc.Install(ctx, bundle2, "", false, false, "tester"); err != nil {
		t.Fatalf("同步失败不应阻断安装: %v", err)
	}
}

// TestPluginKnowledgeSyncErrorExposed 同步失败进管理视图；启动补同步只处理带知识资产的包。
func TestPluginKnowledgeSyncErrorExposed(t *testing.T) {
	svc, root, _ := pluginFixture(t)
	svc.SetPackKnowledgeSync(func(context.Context, string, string, bool) error { return errReloadDenied{} })
	svc.syncKnowledge(context.Background(), "demo", root, true)
	if svc.knowledgeError("demo") == "" {
		t.Fatal("同步失败应记录错误")
	}
	svc.SetPackKnowledgeSync(func(context.Context, string, string, bool) error { return nil })
	svc.syncKnowledge(context.Background(), "demo", root, true)
	if svc.knowledgeError("demo") != "" {
		t.Fatalf("成功应清空错误: %q", svc.knowledgeError("demo"))
	}

	var calls []string
	svc.SetPackKnowledgeSync(func(_ context.Context, pack, _ string, enabled bool) error {
		calls = append(calls, pack)
		return nil
	})
	svc.store.Store(&agents.Snapshot{
		Metas: []agents.PackMeta{{Name: "with-kb", KnowledgeDocs: 1}, {Name: "no-kb"}},
		Plug:  agents.NewPlugboard(nil, nil),
	})
	svc.SyncAllKnowledge(context.Background())
	if len(calls) != 1 || calls[0] != "with-kb" {
		t.Fatalf("启动补同步 calls=%v", calls)
	}
}

// TestPluginInstallKnowledgeErrorVisible 安装时同步失败不阻断，但视图可见原因。
func TestPluginInstallKnowledgeErrorVisible(t *testing.T) {
	svc, _, _ := pluginFixture(t)
	svc.SetPackKnowledgeSync(func(context.Context, string, string, bool) error { return errReloadDenied{} })
	bundle := mkBundle(t, filepath.Join(os.TempDir(), "bqtest-kberr", time.Now().Format("150405.000000000")), "demo")
	defer func() { _ = os.RemoveAll(filepath.Dir(bundle)) }()
	view, err := svc.Install(context.Background(), bundle, "", false, false, "tester")
	if err != nil {
		t.Fatalf("同步失败不应阻断安装: %v", err)
	}
	if view.KnowledgeSyncError == "" {
		t.Fatal("管理视图应显示知识同步失败原因")
	}
}
