package expert

import (
	"context"
	"errors"
	inventory "git.enjoye.top/enjoydream/bianque/internal/service/inventory"
	"os"
	"path/filepath"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

// svcFor 内存库 + 真实 seed 快照的 ExpertSvc 测试装配（Loader 正确性已在 agents 包测过）。
func svcFor(t *testing.T) (*ExpertSvc, *agents.SnapshotStore) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.ExpertToggle{}, &model.McpToggle{}, &model.Plugin{}, &model.Event{}); err != nil {
		t.Fatal(err)
	}
	seedDir, err := filepath.Abs(filepath.Join("..", "..", "agents", "seed"))
	if err != nil {
		t.Fatal(err)
	}
	out, err := agents.LoadExperts(os.DirFS(seedDir), 8)
	if err != nil {
		t.Fatalf("seed 加载: %v", err)
	}
	reg, tbl, metas, slib := out.Reg, out.Table, out.Metas, out.Skills
	store := &agents.SnapshotStore{}
	store.Store(&agents.Snapshot{Reg: reg, Table: tbl, Metas: metas, Skills: slib})
	return NewExpertSvc(db, nil, store, seedDir, 8), store
}

func TestSetEnabledPersistsAndSwaps(t *testing.T) {
	svc, store := svcFor(t)
	rebuilt := 0
	svc.SetRebuild(func(*agents.Snapshot) error { rebuilt++; return nil })

	if err := svc.SetEnabled(context.Background(), "specialists/io-analysis", false, "tester"); err != nil {
		t.Fatal(err)
	}
	if store.Load().Plug.Enabled("specialists/io-analysis") {
		t.Fatal("视图未换新：被禁专家仍视为启用")
	}
	if !store.Load().Plug.Enabled("specialists/memory-analysis") {
		t.Fatal("未禁用的专家不应受影响")
	}
	if rebuilt != 1 {
		t.Fatalf("rebuild 钩子应回调 1 次: %d", rebuilt)
	}
	// 重新启用。
	if err := svc.SetEnabled(context.Background(), "specialists/io-analysis", true, "tester"); err != nil {
		t.Fatal(err)
	}
	if !store.Load().Plug.Enabled("specialists/io-analysis") {
		t.Fatal("重新启用未生效")
	}
}

func TestSetEnabledLockedRejected(t *testing.T) {
	svc, store := svcFor(t)
	for _, slug := range []string{"platform/ask-ops", "workflow/fault-diagnosis", "specialists/security-assistant",
		"compliance/change-control", "compliance/post-verify", "workflow/heal-plan", "workflow/heal-execute"} {
		if err := svc.SetEnabled(context.Background(), slug, false, "tester"); !errors.Is(err, ErrLocked) {
			t.Fatalf("%s 未被锁定拦截: %v", slug, err)
		}
	}
	if !store.Load().Plug.Enabled("platform/ask-ops") {
		t.Fatal("锁定拒绝后视图不应变化")
	}
}

func TestSetEnabledUnknownSlug(t *testing.T) {
	svc, _ := svcFor(t)
	if err := svc.SetEnabled(context.Background(), "specialists/ghost", false, "tester"); err == nil {
		t.Fatal("未注册 slug 应报错")
	}
}

func TestReloadDriftCleanup(t *testing.T) {
	svc, _ := svcFor(t)
	// 伪造漂移行（包里不存在的 slug），reload 后应被清理。
	if err := svc.db.Create(&model.ExpertToggle{Slug: "specialists/ghost", Disabled: true}).Error; err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	rows, err := svc.listToggles()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.Slug == "specialists/ghost" {
			t.Fatal("漂移行未清理")
		}
	}
}

func TestListRosterShape(t *testing.T) {
	svc, _ := svcFor(t)
	rows, groups, _, err := svc.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) < 19 {
		t.Fatalf("名册行数异常: %d", len(rows))
	}
	if len(groups) == 0 {
		t.Fatal("分组清单为空")
	}
	var sec, disk *ExpertRow
	for i := range rows {
		switch rows[i].Slug {
		case "specialists/security-assistant":
			sec = &rows[i]
		case "specialists/io-analysis":
			disk = &rows[i]
		}
	}
	if sec == nil || !sec.Locked || sec.Priority != "P0" {
		t.Fatalf("security-assistant 名册行异常: %+v", sec)
	}
	if disk == nil || disk.Locked || !disk.Enabled || disk.Pack != "os-basics" {
		t.Fatalf("io-analysis 名册行异常: %+v", disk)
	}
}

// TestTogglePreservesSkills 回归（审查发现）：swapPlugLocked 漏带 Skills 曾致任何一次
// 启停后 Runner 重建为空技能库——所有专家静默失去技能注入直到重启。
func TestTogglePreservesSkills(t *testing.T) {
	svc, store := svcFor(t)
	svc.SetRebuild(func(*agents.Snapshot) error { return nil })
	if err := svc.SetEnabled(context.Background(), "specialists/io-analysis", false, "tester"); err != nil {
		t.Fatal(err)
	}
	lib := store.Load().Skills
	if lib == nil {
		t.Fatal("启停后快照 Skills 丢失")
	}
	if !lib.Has("security-ssh-attack") {
		t.Fatal("启停后技能库内容缺失")
	}
}

// TestReloadRefreshesSkills 技能内容/组合变更随 reload 生效：临时 experts 目录加技能后
// reload，新技能在快照库可见（此前 Reload 从不重载技能库）。
func TestReloadRefreshesSkills(t *testing.T) {
	root := t.TempDir()
	// 最小领域包布局：_shared（agents.yaml+执行链必需成员）+ 一个含技能的包
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(root, "_shared"), 0o755))
	must(os.MkdirAll(filepath.Join(root, "os-basics", "disk"), 0o755))
	must(os.MkdirAll(filepath.Join(root, "os-basics", "skills", "demo-skill"), 0o755))
	write := func(rel, content string) {
		must(os.WriteFile(filepath.Join(root, rel), []byte(content), 0o644))
	}
	write("_shared/agents.yaml", "api_version: 1\nroute_groups: [storage]\n")
	write("_shared/scheduler.yaml", "slug: workflow/ops-scheduler\nname: 调度\nlayer: primary\nkind: engine\ndispatch_allow: []\n")
	write("_shared/fault-diagnosis.yaml", "slug: workflow/fault-diagnosis\nname: 故障\nlayer: flow\nkind: engine\npluggable: false\n")
	write("_shared/heal-plan.yaml", "slug: workflow/heal-plan\nname: 方案\nlayer: flow\nkind: engine\npluggable: false\n")
	write("_shared/heal-execute.yaml", "slug: workflow/heal-execute\nname: 执行器\nlayer: flow\nkind: engine\npluggable: false\n")
	write("_shared/change-control.yaml", "slug: compliance/change-control\nname: 管控\nlayer: governance\nkind: engine\npluggable: false\n")
	write("_shared/post-verify.yaml", "slug: compliance/post-verify\nname: 验证\nlayer: governance\nkind: engine\npluggable: false\n")
	write("_shared/ask-ops.yaml", "slug: platform/ask-ops\nname: 采集\nlayer: support\nkind: engine\npluggable: false\n")
	write("_shared/security-guard.yaml", "slug: specialists/security-guard\nname: 安全\nlayer: expert\nkind: engine\npluggable: false\nroute_priority: P0\nroute_group: storage\nroute_keywords: [入侵检测]\n")
	write("_shared/patrol.yaml", "slug: workflow/system-patrol\nname: 巡检\nlayer: flow\nkind: engine\npluggable: false\nroute_priority: P1\nroute_group: storage\nroute_keywords: [全身体检]\n")
	write("_shared/p2.yaml", "slug: specialists/p2\nname: P2\nlayer: expert\nkind: engine\nroute_priority: P2\nroute_group: storage\nroute_keywords: [日志分析]\n")
	write("_shared/p3.yaml", "slug: specialists/p3\nname: P3\nlayer: expert\nkind: engine\nroute_priority: P3\nroute_group: storage\nroute_keywords: []\n")
	write("_shared/p4.yaml", "slug: specialists/p4\nname: P4\nlayer: expert\nkind: engine\nroute_priority: P4\nroute_group: storage\nroute_keywords: [写脚本]\n")
	write("os-basics/pack.yaml", "api_version: 1\nname: os-basics\nversion: 1.0.0\n")
	write("os-basics/disk/agent.yaml", "slug: specialists/disk\nname: 磁盘\nlayer: expert\nkind: stub\nroute_priority: P6\nroute_group: storage\nskills: [demo-skill]\nsymptoms: [磁盘满]\n")
	write("os-basics/skills/demo-skill/SKILL.md", "---\nname: demo-skill\ndescription: 演示技能\n---\n\n# 演示\n")

	db, err := gorm.Open(sqlite.Open(":memory:"))
	if err != nil {
		t.Fatal(err)
	}
	must(db.AutoMigrate(&model.ExpertToggle{}, &model.McpToggle{}, &model.Plugin{}, &model.Event{}))
	out, err := agents.LoadExperts(os.DirFS(root), 8)
	if err != nil {
		t.Fatalf("加载: %v", err)
	}
	reg, tbl, metas, lib := out.Reg, out.Table, out.Metas, out.Skills
	store := &agents.SnapshotStore{}
	store.Store(&agents.Snapshot{Reg: reg, Table: tbl, Metas: metas, Skills: lib})
	svc := NewExpertSvc(db, nil, store, root, 8)
	if !store.Load().Skills.Has("demo-skill") {
		t.Fatal("初始技能库缺 demo-skill")
	}

	// 追加一个新技能文件 → reload → 快照库可见
	must(os.MkdirAll(filepath.Join(root, "os-basics", "skills", "skill-2"), 0o755))
	write("os-basics/skills/skill-2/SKILL.md", "---\nname: skill-2\ndescription: 第二个技能\n---\n内容")
	if _, _, err := svc.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !store.Load().Skills.Has("skill-2") {
		t.Fatal("reload 未刷新技能库")
	}
	// 名册 skills 元数据可见
	rows, _, _, err := svc.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.Slug == "specialists/disk" {
			// 名册展示的是专家「引用」的技能（库里有 skill-2 但未被引用）——
			// 库刷新已由上方 Has("skill-2") 断言覆盖。
			if len(r.Skills) != 1 || r.Skills[0].Description != "演示技能" {
				t.Fatalf("名册技能元数据异常: %+v", r.Skills)
			}
			return
		}
	}
	t.Fatal("名册缺 disk 专家")
}

// TestSetExpertSkills 页面技能挂摘：覆盖生效（List 有效技能/overridden）、非法技能 400、
// reset 回文件基座、nil 覆盖行从零建（审查修复的 panic 回归）。
func TestSetExpertSkills(t *testing.T) {
	svc, store := svcFor(t)
	svc.SetRebuild(func(*agents.Snapshot) error { return nil })

	// 给 log-analysis 挂共享库的 diagnosis-sop（文件基座原本只有 log-analyzer-diag）
	if err := svc.SetExpertSkills(context.Background(), "workflow/log-analysis",
		[]string{"log-analyzer-diag", "diagnosis-sop"}, false, "tester"); err != nil {
		t.Fatal(err)
	}
	rows, _, _, _ := svc.List(context.Background())
	for _, r := range rows {
		if r.Slug == "workflow/log-analysis" {
			if !r.Overridden || len(r.Skills) != 2 || r.Skills[1].Name != "diagnosis-sop" {
				t.Fatalf("覆盖未生效: %+v", r.Skills)
			}
		}
	}
	if store.Load().SkillsOverride["workflow/log-analysis"] == nil {
		t.Fatal("快照覆盖集缺失")
	}

	// 非法技能 → ErrUnknownSkill
	if err := svc.SetExpertSkills(context.Background(), "workflow/log-analysis",
		[]string{"不存在"}, false, "tester"); !errors.Is(err, ErrUnknownSkill) {
		t.Fatalf("非法技能未拦截: %v", err)
	}

	// reset 回文件基座
	if err := svc.SetExpertSkills(context.Background(), "workflow/log-analysis", nil, true, "tester"); err != nil {
		t.Fatal(err)
	}
	rows2, _, _, _ := svc.List(context.Background())
	for _, r := range rows2 {
		if r.Slug == "workflow/log-analysis" && (r.Overridden || len(r.Skills) != 1) {
			t.Fatalf("reset 未回基座: overridden=%v skills=%d", r.Overridden, len(r.Skills))
		}
	}

	// 未注册 slug 404
	if err := svc.SetExpertSkills(context.Background(), "specialists/ghost", nil, true, "tester"); err == nil {
		t.Fatal("未注册 slug 应报错")
	}
}

// TestSetMCPServerEnabled MCP 运行时启停：写 DB→Resync 快照（MCPDisabled 视图）；
// conf 层禁用的 server 不可运行时启用；未配置 server 404。
func TestSetMCPServerEnabled(t *testing.T) {
	base, store := svcFor(t)
	db, err := gorm.Open(sqlite.Open(":memory:"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.McpToggle{}, &model.Plugin{}, &model.Event{}); err != nil {
		t.Fatal(err)
	}
	mcpConf := map[string]conf.MCPServer{
		"ask-ops": {Enabled: boolPtr(true), Command: []string{"echo"}},
		"kb":      {Enabled: boolPtr(false), Command: []string{"echo"}},
	}
	_ = base
	inv := inventory.NewInventorySvc(store, mcpConf, ".", db, nil)
	inv.SetResync(func() error { return nil })
	_ = store

	// 运行时禁用（conf 启用）
	if err := inv.SetMCPServerEnabled(context.Background(), "ask-ops", false, "tester"); err != nil {
		t.Fatal(err)
	}
	rows, _ := repo.ListMcpToggles(context.Background(), db)
	if len(rows) != 1 || !rows[0].Disabled {
		t.Fatalf("toggle 行未落库: %+v", rows)
	}
	// conf 层禁用的 server 不可运行时启用
	if err := inv.SetMCPServerEnabled(context.Background(), "kb", true, "tester"); !errors.Is(err, inventory.ErrConfDisabled) {
		t.Fatalf("conf-disabled 应拦截: %v", err)
	}
	// 未配置 server 404
	if err := inv.SetMCPServerEnabled(context.Background(), "ghost", false, "tester"); err == nil {
		t.Fatal("未配置 server 应报错")
	}
	// 重新启用
	if err := inv.SetMCPServerEnabled(context.Background(), "ask-ops", true, "tester"); err != nil {
		t.Fatal(err)
	}
	rows, _ = repo.ListMcpToggles(context.Background(), db)
	if rows[0].Disabled {
		t.Fatal("重新启用未落库")
	}
}

func boolPtr(b bool) *bool { return &b }
