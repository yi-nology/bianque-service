package service

// ChainSvc 单测：缝注式（registered/packChains/refresher/sessionCreator 假实现），
// 覆盖 slug 规则、DSL 校验清单、注册/冲突校验、启停视图刷新、删除前置裁决、手动触发参数。

import (
	"context"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gopkg.in/yaml.v3"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func chainSvcFixture(t *testing.T) (*ChainSvc, *[]string) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.ChainTemplate{}, &model.Automation{}, &model.Event{}); err != nil {
		t.Fatal(err)
	}
	svc := NewChainSvc(db, nil, nil)
	refreshed := []string{}
	svc.SetRegistered(func(slug string) bool { return slug == "specialists/io-analysis" })
	svc.SetPackChains(func() map[string]*agents.ChainDef {
		return map[string]*agents.ChainDef{"workflow/system-patrol": {Slug: "workflow/system-patrol"}}
	})
	svc.SetRefresher(func() error { refreshed = append(refreshed, "resync"); return nil })
	return svc, &refreshed
}

const chainSpecOK = `slug: workflow/custom/a
name: A 链
steps:
  - agent: specialists/io-analysis
    instruction: "分析 {{input}}"
`

func TestChainSvcCreateValidation(t *testing.T) {
	svc, _ := chainSvcFixture(t)
	ctx := context.Background()
	// 非法 slug
	if _, err := svc.Create(ctx, "workflow/other/x", "", "", chainSpecOK, "u1"); err == nil || !strings.Contains(err.Error(), "非法") && !strings.Contains(err.Error(), "校验失败") {
		t.Fatalf("非法 slug 应拒绝: %v", err)
	}
	// DSL 问题清单（缺 instruction）
	if _, err := svc.Create(ctx, "workflow/custom/a", "", "", "slug: workflow/custom/a\nsteps:\n  - agent: specialists/io-analysis\n", "u1"); err == nil || !strings.Contains(err.Error(), "缺 instruction") {
		t.Fatalf("坏 DSL 应 400 带清单: %v", err)
	}
	// 步骤专家未注册
	if _, err := svc.Create(ctx, "workflow/custom/a", "", "", "slug: workflow/custom/a\nsteps:\n  - agent: specialists/ghost\n    instruction: x\n", "u1"); err == nil || !strings.Contains(err.Error(), "未注册") {
		t.Fatalf("未注册专家应拒绝: %v", err)
	}
	// 包链 slug 冲突
	if _, err := svc.Create(ctx, "workflow/system-patrol", "", "", "slug: workflow/system-patrol\nsteps:\n  - agent: specialists/io-analysis\n    instruction: x\n", "u1"); err == nil || !strings.Contains(err.Error(), "冲突") {
		t.Fatalf("包链冲突应拒绝: %v", err)
	}
}

func TestChainSvcLifecycle(t *testing.T) {
	svc, refreshed := chainSvcFixture(t)
	ctx := context.Background()
	tpl, err := svc.Create(ctx, "workflow/custom/a", "A", "d", chainSpecOK, "u1")
	if err != nil {
		t.Fatal(err)
	}
	if tpl.Enabled {
		t.Fatal("新建默认停用")
	}
	// 未启用不在视图
	if got := svc.EnabledChainDefs(ctx); len(got) != 0 {
		t.Fatalf("停用模板不应进视图: %d", len(got))
	}
	// 启用 → 视图有 + refresher 被调
	if _, err := svc.SetEnabled(ctx, tpl.ID, true); err != nil {
		t.Fatal(err)
	}
	got := svc.EnabledChainDefs(ctx)
	if len(got) != 1 || got["workflow/custom/a"] == nil || len(got["workflow/custom/a"].Steps) != 1 {
		t.Fatalf("启用后视图缺链: %+v", got)
	}
	if len(*refreshed) != 1 {
		t.Fatalf("启用应触发视图刷新: %v", *refreshed)
	}
	// 启用中删除 → 409
	if err := svc.Delete(ctx, tpl.ID); err == nil || !strings.Contains(err.Error(), "停用") {
		t.Fatalf("启用中删除应拒绝: %v", err)
	}
	// automation 绑定 → 删除 409
	if err := svc.db.Create(&model.Automation{ID: "am1", Entry: "chain", ExpertSlug: "workflow/custom/a", Title: "x"}).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetEnabled(ctx, tpl.ID, false); err != nil {
		t.Fatal(err)
	}
	if err := svc.Delete(ctx, tpl.ID); err == nil || !strings.Contains(err.Error(), "绑定") {
		t.Fatalf("有绑定删除应拒绝: %v", err)
	}
	// 停用后视图摘除
	if got := svc.EnabledChainDefs(ctx); len(got) != 0 {
		t.Fatalf("停用后视图应空: %d", len(got))
	}
}

func TestChainSvcRun(t *testing.T) {
	svc, _ := chainSvcFixture(t)
	ctx := context.Background()
	tpl, err := svc.Create(ctx, "workflow/custom/a", "A", "", chainSpecOK, "u1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Run(ctx, tpl.ID, "查 IO", "", "u1"); err == nil || !strings.Contains(err.Error(), "停用") {
		t.Fatalf("停用触发应拒绝: %v", err)
	}
	if _, err := svc.SetEnabled(ctx, tpl.ID, true); err != nil {
		t.Fatal(err)
	}
	var gotEntry, gotPinned, gotCreator, gotInput string
	svc.sessionCreator = func(ctx context.Context, entry, input, host, cluster, expertSlug, policyMode, creator string) (*model.Session, error) {
		gotEntry, gotInput, gotPinned, gotCreator = entry, input, expertSlug, creator
		return &model.Session{SessionID: "s1"}, nil
	}
	if _, err := svc.Run(ctx, tpl.ID, "查 IO", "", "u1"); err != nil {
		t.Fatal(err)
	}
	if gotEntry != "chain" || gotPinned != "workflow/custom/a" || gotCreator != "user:u1" || gotInput != "查 IO" {
		t.Fatalf("触发参数不对: entry=%s pinned=%s creator=%s input=%s", gotEntry, gotPinned, gotCreator, gotInput)
	}
}

func TestParseChainSpec(t *testing.T) {
	if _, err := ParseChainSpec("workflow/custom/a", []byte("slug: workflow/custom/b\nsteps:\n  - agent: x\n    instruction: y\n")); err == nil || !strings.Contains(err.Error(), "不一致") {
		t.Fatalf("slug 漂移应拒绝: %v", err)
	}
	def, err := ParseChainSpec("workflow/custom/a", []byte(chainSpecOK))
	if err != nil || def.Slug != "workflow/custom/a" || len(def.Steps) != 1 {
		t.Fatalf("合法 spec 解析失败: %v %+v", err, def)
	}
	// spec 内 v2 节点 YAML 往返（then/else 嵌套结构）
	v2 := "slug: workflow/custom/a\nsteps:\n  - type: condition\n    when: {field: confidence, op: eq, value: low}\n    then:\n      - type: approval\n        prompt: 继续？\n"
	var rt agents.ChainDef
	if err := yaml.Unmarshal([]byte(v2), &rt); err != nil {
		t.Fatal(err)
	}
	if len(rt.Steps) != 1 || rt.Steps[0].Then == nil || len(rt.Steps[0].Then) != 1 || rt.Steps[0].Then[0].Prompt != "继续？" {
		t.Fatalf("v2 嵌套 YAML 往返失真: %+v", rt)
	}
}
