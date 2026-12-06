package chain

// ChainSvc 单测：缝注式（registered/packChains/refresher/sessionCreator 假实现），
// 覆盖 slug 规则、DSL 校验清单、注册/冲突校验、启停视图刷新、删除前置裁决、手动触发参数。

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gopkg.in/yaml.v3"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	identity "git.enjoye.top/enjoydream/bianque/internal/service/identity"
)

func chainSvcFixture(t *testing.T) (*ChainSvc, *[]string) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.ChainTemplate{}, &model.Automation{}, &model.Event{}, &model.AlertRoute{}); err != nil {
		t.Fatal(err)
	}
	svc := NewChainSvc(db, nil, nil)
	refreshed := []string{}
	svc.SetRegistered(func(slug string) bool { return slug == "specialists/io-analysis" })
	svc.SetPackChains(func() map[string]*agents.ChainDef {
		return map[string]*agents.ChainDef{"workflow/system-patrol": {Slug: "workflow/system-patrol", Name: "系统巡检", Steps: []agents.ChainStep{{Agent: "specialists/io-analysis", Instruction: "{{input}}"}}}}
	})
	svc.SetRefresher(func() error { refreshed = append(refreshed, "resync"); return nil })
	return svc, &refreshed
}

// chainSpecOK **v3 图模型**（spec 2026-10-22 §5.9：v2 树模型已退役，新建模板
// 必须是 v3——「存得进、跑不了」是最坏的形态）。
const chainSpecOK = `slug: workflow/custom/a
name: A 链
version: 3
nodes:
  - id: n1
    type: agent
    agent: specialists/io-analysis
    instruction: "分析 {{sys.input}}"
edges: []
`

// TestChainSvcPinnedSkillCheck 钉技能校验缝（spec 2026-09-30-chain-skill-pin §2.2）：
// 阻断文案拒绝创建；⚠ 前缀建议级不阻断（blockingProbs 过滤约定）。
func TestChainSvcPinnedSkillCheck(t *testing.T) {
	svc, _ := chainSvcFixture(t)
	ctx := context.Background()
	pinnedSpec := "slug: workflow/custom/pin\nname: 钉技能链\nversion: 3\nnodes:\n  - id: n1\n    type: agent\n    agent: specialists/io-analysis\n    skill: disk-sop\n    instruction: 可选补充\nedges: []\n"

	// 缝未装配：仅结构层把门（可创建）
	if _, err := svc.Create(ctx, "workflow/custom/pin", "", "", pinnedSpec, "u1", ""); err != nil {
		t.Fatalf("缝未装配应跳过库校验: %v", err)
	}
	// 阻断：技能不存在 → 400
	svc.SetSkillCheck(func(slug string, ref agents.SkillRef) string {
		return "钉扎技能 ghost 不存在（包未加载或已下线）"
	})
	if _, err := svc.Create(ctx, "workflow/custom/pin2", "", "", "slug: workflow/custom/pin2\nversion: 3\nnodes:\n  - id: n1\n    type: agent\n    agent: specialists/io-analysis\n    skill: disk-sop\nedges: []\n", "u1", ""); err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("缺失技能应拒绝: %v", err)
	}
	// 建议级（⚠ 前缀）：不阻断创建
	svc.SetSkillCheck(func(slug string, ref agents.SkillRef) string {
		return "⚠ 钉扎技能 disk-sop 未挂在该专家技能集"
	})
	if _, err := svc.Create(ctx, "workflow/custom/pin2", "", "", "slug: workflow/custom/pin2\nversion: 3\nnodes:\n  - id: n1\n    type: agent\n    agent: specialists/io-analysis\n    skill: disk-sop\nedges: []\n", "u1", ""); err != nil {
		t.Fatalf("⚠ 建议级不应阻断: %v", err)
	}
	// Outline：agent 行显示钉扎技能（缝放行态）
	svc.SetSkillCheck(func(string, agents.SkillRef) string { return "" })
	ok, outline, _ := svc.PreviewSpec("workflow/custom/pin", pinnedSpec)
	if !ok || !strings.Contains(outline, "技能: disk-sop") {
		t.Fatalf("outline 应显示钉扎技能: ok=%v %q", ok, outline)
	}
}

func TestChainSvcCreateValidation(t *testing.T) {
	svc, _ := chainSvcFixture(t)
	ctx := context.Background()
	// 非法 slug
	if _, err := svc.Create(ctx, "workflow/other/x", "", "", chainSpecOK, "u1", ""); err == nil || !strings.Contains(err.Error(), "非法") && !strings.Contains(err.Error(), "校验失败") {
		t.Fatalf("非法 slug 应拒绝: %v", err)
	}
	// DSL 问题清单（缺 instruction）
	if _, err := svc.Create(ctx, "workflow/custom/a", "", "", "slug: workflow/custom/a\nsteps:\n  - agent: specialists/io-analysis\n", "u1", ""); err == nil || !strings.Contains(err.Error(), "缺 instruction") {
		t.Fatalf("坏 DSL 应 400 带清单: %v", err)
	}
	// 步骤专家未注册
	if _, err := svc.Create(ctx, "workflow/custom/a", "", "", "slug: workflow/custom/a\nsteps:\n  - agent: specialists/ghost\n    instruction: x\n", "u1", ""); err == nil || !strings.Contains(err.Error(), "未注册") {
		t.Fatalf("未注册专家应拒绝: %v", err)
	}
	// 包链 slug 冲突
	if _, err := svc.Create(ctx, "workflow/system-patrol", "", "", "slug: workflow/system-patrol\nsteps:\n  - agent: specialists/io-analysis\n    instruction: x\n", "u1", ""); err == nil || !strings.Contains(err.Error(), "冲突") {
		t.Fatalf("包链冲突应拒绝: %v", err)
	}
}

func TestChainSvcLifecycle(t *testing.T) {
	svc, refreshed := chainSvcFixture(t)
	ctx := context.Background()
	tpl, err := svc.Create(ctx, "workflow/custom/a", "A", "d", chainSpecOK, "u1", "")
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
	// 节点数走单源（v3 图=顶点数，v2 树=扁平节点数）——别查 Steps（图模型下为空）。
	if len(got) != 1 || got["workflow/custom/a"] == nil || agents.ChainNodeCount(got["workflow/custom/a"]) != 1 {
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
	tpl, err := svc.Create(ctx, "workflow/custom/a", "A", "", chainSpecOK, "u1", "")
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
	if gotEntry != "chain" || gotPinned != "workflow/custom/a" || gotCreator != "u1" || gotInput != "查 IO" {
		t.Fatalf("触发参数不对: entry=%s pinned=%s creator=%s input=%s", gotEntry, gotPinned, gotCreator, gotInput)
	}
	// creator 必须与**普通建会话**同源（2026-10-20 实弹修复）：
	// 普通建会话传 `viewer.Identity`（= OperatorContextKey 的值，无前缀），
	// 链触发此前传 `"user:"+by` → 形态不同 → 归属判定
	// `sess.Creator == v.Identity`（session_svc.go:118,158）恒不成立
	// → **触发链的人自己都读不到自己触发的会话**（403）。
	//
	// 这条断言钉的是「同源」这个不变量，而不是某个字面量——
	// 字面量钉死的话，改身份前缀体系时会再次悄悄漂移。
	if gotCreator != "u1" || strings.HasPrefix(gotCreator, "user:") {
		t.Fatalf("creator 须与 viewer.Identity 同源（无 user: 前缀），实得 %q", gotCreator)
	}
}

func TestParseChainSpec(t *testing.T) {
	if _, err := ParseChainSpec("workflow/custom/a", []byte("slug: workflow/custom/b\nsteps:\n  - agent: x\n    instruction: y\n")); err == nil || !strings.Contains(err.Error(), "不一致") {
		t.Fatalf("slug 漂移应拒绝: %v", err)
	}
	def, err := ParseChainSpec("workflow/custom/a", []byte(chainSpecOK))
	if err != nil || def.Slug != "workflow/custom/a" || agents.ChainNodeCount(def) != 1 {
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

func TestChainSvcSlugRuleAndExpertCollision(t *testing.T) {
	svc, _ := chainSvcFixture(t)
	ctx := context.Background()
	// 非 custom 前缀（冲突审计真冲突 2）：可解析可过 DSL，也必须 400 且指明 slug 规则
	spec := "slug: plain-slug\nsteps:\n  - agent: specialists/io-analysis\n    instruction: x {{input}}\n"
	if _, err := svc.Create(ctx, "plain-slug", "", "", spec, "u1", ""); err == nil || !strings.Contains(err.Error(), "workflow/custom") {
		t.Fatalf("非 custom slug 应拒绝并指明规则: %v", err)
	}
	// 专家撞名（真冲突 1）：注册缝对 custom 形态 slug 也返回 true → 拒绝（劫持派发）
	svc.SetRegistered(func(slug string) bool { return slug == "specialists/io-analysis" || slug == "workflow/custom/hijack" })
	hijack := "slug: workflow/custom/hijack\nsteps:\n  - agent: specialists/io-analysis\n    instruction: x {{input}}\n"
	if _, err := svc.Create(ctx, "workflow/custom/hijack", "", "", hijack, "u1", ""); err == nil || !strings.Contains(err.Error(), "劫持") {
		t.Fatalf("撞名专家的 slug 应拒绝: %v", err)
	}
}

func TestChainSvcAlertRoutes(t *testing.T) {
	svc, _ := chainSvcFixture(t)
	ctx := context.Background()
	if got, _ := svc.AlertRoutes(ctx, identity.Viewer{Identity: "boss", Role: bianqueauth.RoleAdmin}); got != nil {
		t.Fatalf("无路由 DB 行应返回 nil")
	}
	// 建一条启用链 + 一条停用链；路由行指向 启用/停用/包链/缺失 四态（批次二百零三 DB 形态）
	ok, err := svc.Create(ctx, "workflow/custom/on", "", "", "slug: workflow/custom/on\nversion: 3\nnodes:\n  - id: n1\n    type: agent\n    agent: specialists/io-analysis\n    instruction: x {{sys.input}}\nedges: []\n", "u1", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetEnabled(ctx, ok.ID, true); err != nil {
		t.Fatal(err)
	}
	off, _ := svc.Create(ctx, "workflow/custom/off", "", "", "slug: workflow/custom/off\nversion: 3\nnodes:\n  - id: n1\n    type: agent\n    agent: specialists/io-analysis\n    instruction: x {{sys.input}}\nedges: []\n", "u1", "")
	_ = off
	rows := []model.AlertRoute{
		{Name: "r1", Severity: "critical", Labels: `{"host":"db-01"}`, Chain: "workflow/custom/on", Enabled: true},
		{Name: "r2", Source: "prometheus", Chain: "workflow/custom/off", Enabled: true},
		{Name: "r3", Severity: "warning", Chain: "workflow/system-patrol", Enabled: true},
		{Name: "r4", Chain: "workflow/custom/ghost", Enabled: true},
		{Name: "r5", Severity: "info", Chain: "workflow/custom/on", Enabled: false},
	}
	for i := range rows {
		rows[i].Origin = "user"
		if err := svc.db.Create(&rows[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
	routes, err := svc.AlertRoutes(ctx, identity.Viewer{Identity: "boss", Role: bianqueauth.RoleAdmin})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"workflow/custom/on":     "enabled",
		"workflow/custom/off":    "disabled",
		"workflow/system-patrol": "pack",
		"workflow/custom/ghost":  "missing",
	}
	if len(routes) != 5 {
		t.Fatalf("应 5 条规则，得 %d", len(routes))
	}
	for _, r := range routes {
		if r.Chain == "workflow/custom/on" && r.Severity == "info" {
			if r.Status != "disabled" {
				t.Fatalf("停用规则应 disabled: %+v", r)
			}
			continue
		}
		if want[r.Chain] != r.Status {
			t.Fatalf("链 %s 状态应 %s，得 %s", r.Chain, want[r.Chain], r.Status)
		}
	}
	// 匹配条件原样透出（labels JSON 反序列化）
	for _, r := range routes {
		if r.Severity == "critical" {
			if r.Labels["host"] != "db-01" {
				t.Fatalf("匹配条件透出失真: %+v", r)
			}
			break
		}
	}
}

func TestChainSvcToolWarnNonBlocking(t *testing.T) {
	svc, _ := chainSvcFixture(t)
	ctx := context.Background()
	svc.SetToolExists(func(server, tool string) bool { return server == "sysprobe" })
	spec := "slug: workflow/custom/tw\nversion: 3\nnodes:\n  - id: n1\n    type: tool\n    tool: sysprobe.disk_usage\n  - id: n2\n    type: tool\n    tool: ghost.nothing\nedges:\n  - {from: n1, to: n2}\n"
	_, probs := svc.ValidateSpec("workflow/custom/tw", []byte(spec))
	warn, block := 0, 0
	for _, p := range probs {
		if strings.HasPrefix(p, "⚠ ") {
			warn++
		} else {
			block++
		}
	}
	if warn != 1 || block != 0 {
		t.Fatalf("应 1 警告 0 硬问题，得 warn=%d block=%d: %v", warn, block, probs)
	}
	// ⚠ 不阻断创建（工具面是动态面）；硬问题（引用非法）仍阻断
	if _, err := svc.Create(ctx, "workflow/custom/tw", "", "", spec, "u1", ""); err != nil {
		t.Fatalf("⚠ 警告不应阻断创建: %v", err)
	}
	badRef := "slug: workflow/custom/tb\nsteps:\n  - type: tool\n    tool: no-dot-ref\n"
	if _, err := svc.Create(ctx, "workflow/custom/tb", "", "", badRef, "u1", ""); err == nil || !strings.Contains(err.Error(), "server.tool") {
		t.Fatalf("非法引用应硬阻断: %v", err)
	}
}

func TestChainSvcToolProbe(t *testing.T) {
	svc, _ := chainSvcFixture(t)
	ctx := context.Background()
	// 未装配缝 → 400
	if _, err := svc.ToolProbe(ctx, "sysprobe.x", "{}", "", "u"); err == nil {
		t.Fatal("未装配应 400")
	}
	svc.SetToolInvoker(func(_ context.Context, server, name, argsJSON, host string) (string, error) {
		return "out:" + server + "/" + name + " args=" + argsJSON + " host=" + host, nil
	})
	out, err := svc.ToolProbe(ctx, " sysprobe.disk_usage ", `{"top":5}`, "web-01", "u")
	if err != nil || out != "out:sysprobe/disk_usage args={\"top\":5} host=web-01" {
		t.Fatalf("试调透传失真: out=%q err=%v", out, err)
	}
	// 失败也是诊断信息（200 带 output），不升 4xx
	svc.SetToolInvoker(func(_ context.Context, _, _, _, _ string) (string, error) {
		return "", fmt.Errorf("server 未装配")
	})
	out, err = svc.ToolProbe(ctx, "ghost.x", "{}", "", "u")
	if err != nil || !strings.Contains(out, "试调失败") {
		t.Fatalf("失败应 200 带文案: out=%q err=%v", out, err)
	}
	if _, err := svc.ToolProbe(ctx, "badref", "{}", "", "u"); err == nil {
		t.Fatal("非法引用应 400")
	}
}

// TestChainSvcListMergesPackChains 包链进名册（2026-10-01 cluster-a/106 实弹：装了包链在
// 控制台不可见=能力黑洞）：List 合并 packChains（id=slug、created_by="pack:<包>"、
// 恒启用）；DB 无行故启停/编辑/删除自然 404，Run 以 slug 兜底可触发。
func TestChainSvcListMergesPackChains(t *testing.T) {
	svc, _ := chainSvcFixture(t)
	ctx := context.Background()

	list, err := svc.List(ctx, adminViewerOf())
	if err != nil {
		t.Fatal(err)
	}
	var pack *model.ChainTemplate
	for i := range list {
		if list[i].ID == "workflow/system-patrol" {
			pack = &list[i]
		}
	}
	if pack == nil {
		t.Fatal("名册应含包链 workflow/system-patrol")
	}
	if pack.CreatedBy != "pack:" || pack.Enabled != true || len(pack.Spec) == 0 {
		t.Fatalf("包链视图字段异常: %+v", pack)
	}
	// spec 可被编辑器同口径解析（YAML → ChainDef）。
	if _, err := ParseChainSpec(pack.Slug, pack.Spec); err != nil {
		t.Fatalf("包链 spec 解析失败: %v", err)
	}
}

// TestChainRunsGlobalAcrossSlugs 空 slug=全工作流运行统一视图（批次一百七十四）：
// 跨链 entry=chain 会话全量返回，非 chain 不串；非空 slug 保持单链查询键语义。
func TestChainRunsGlobalAcrossSlugs(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Session{}); err != nil {
		t.Fatal(err)
	}
	rows := []model.Session{
		{SessionID: "s1", CaseID: "c1", Entry: "chain", PinnedExpert: "workflow/custom/a", Status: "succeeded", Creator: "user:tester"},
		{SessionID: "s2", CaseID: "c2", Entry: "chain", PinnedExpert: "workflow/custom/b", Status: "failed", Creator: "automation:auto-1"},
		{SessionID: "s3", CaseID: "c3", Entry: "incident", Status: "succeeded"},
	}
	if err := db.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}
	svc := NewChainSvc(db, nil, nil)
	ctx := context.Background()

	// admin 视角：全量（链运行视图是管理面读，归属过滤在非 admin 侧生效——
	// 2026-10-23 安全评测补的跨租户读缺口）。
	got, total, counts, err := svc.ChainRuns(ctx, identity.Viewer{Identity: "boss", Role: bianqueauth.RoleAdmin}, "", "", "", 20, 0)
	if err != nil {
		t.Fatalf("全局链运行: %v", err)
	}
	if total != 2 || counts["succeeded"] != 1 || counts["failed"] != 1 {
		t.Fatalf("total/状态计数异常: total=%d counts=%v", total, counts)
	}
	if len(got) != 2 {
		t.Fatalf("空 slug 应返回全部 entry=chain 会话（2 条），got %d", len(got))
	}
	// 非 admin：只见自己建的链运行（此前该端点零过滤 ⇒ 任意登录用户读到全平台历史）。
	mine, _, _, err := svc.ChainRuns(ctx, identity.Viewer{Identity: "alice", Role: bianqueauth.RoleUser}, "", "", "", 20, 0)
	if err != nil {
		t.Fatalf("非 admin 链运行: %v", err)
	}
	for _, r := range mine {
		if r.Creator != "" && r.Creator != "alice" {
			t.Fatalf("非 admin 不应看到他人链运行: %+v", r)
		}
	}
	if got[0].SessionID != "s2" || got[1].SessionID != "s1" {
		t.Fatalf("应按 id 倒序: %v, %v", got[0], got[1])
	}
	if got[0].PinnedExpert != "workflow/custom/b" {
		t.Fatalf("全局视图应透出所属工作流 slug: %q", got[0].PinnedExpert)
	}
	if got[0].Creator != "automation:auto-1" {
		t.Fatalf("全局视图应透出触发来源 Creator: %q", got[0].Creator)
	}

	single, _, _, err := svc.ChainRuns(ctx, identity.Viewer{Identity: "boss", Role: bianqueauth.RoleAdmin}, "workflow/custom/a", "", "", 20, 0)
	if err != nil {
		t.Fatalf("单链运行: %v", err)
	}
	if len(single) != 1 || single[0].SessionID != "s1" {
		t.Fatalf("非空 slug 应保持 pinned_expert 过滤: %+v", single)
	}

	// 状态筛选（多值逗号）与 offset 分页：failed 单条；每页 1 条时第二页应取到较旧行。
	failed, failedTotal, failedCounts, err := svc.ChainRuns(ctx, identity.Viewer{Identity: "boss", Role: bianqueauth.RoleAdmin}, "", "failed,timed_out", "", 20, 0)
	if err != nil {
		t.Fatalf("状态筛选: %v", err)
	}
	if len(failed) != 1 || failed[0].SessionID != "s2" || failedTotal != 1 || failedCounts["failed"] != 1 {
		t.Fatalf("状态筛选结果异常: runs=%v total=%d counts=%v", failed, failedTotal, failedCounts)
	}
	page2, pageTotal, _, err := svc.ChainRuns(ctx, identity.Viewer{Identity: "boss", Role: bianqueauth.RoleAdmin}, "", "", "", 1, 1)
	if err != nil {
		t.Fatalf("分页: %v", err)
	}
	if pageTotal != 2 || len(page2) != 1 || page2[0].SessionID != "s1" {
		t.Fatalf("offset 分页异常: runs=%v total=%d", page2, pageTotal)
	}
	// 搜索：q 命中标题/会话号/工作流/主机（s2 的 case_id=c2）。
	searched, searchTotal, _, err := svc.ChainRuns(ctx, identity.Viewer{Identity: "boss", Role: bianqueauth.RoleAdmin}, "", "", "c2", 20, 0)
	if err != nil {
		t.Fatalf("搜索: %v", err)
	}
	if searchTotal != 1 || len(searched) != 1 || searched[0].SessionID != "s2" {
		t.Fatalf("搜索异常: runs=%v total=%d", searched, searchTotal)
	}
}

func adminViewerOf() identity.Viewer {
	return identity.Viewer{Identity: "tester", Role: bianqueauth.RoleAdmin}
}

// TestChainSvcPackChainGraphSpecNotEmpty 包链（图模型）在链列表里**不能是空壳**。
//
// 回归本体：ChainDef.Graph 带 `yaml:"-"`（不进 YAML）⇒ 直接 Marshal 图模型链得到
// 「steps: []」⇒ 控制台链页显示空链、node_count=0、编辑面拿不到任何节点。
// 症状是「装了包链在链页找不到内容」——能力黑洞的另一种形态。
func TestChainSvcPackChainGraphSpecNotEmpty(t *testing.T) {
	svc, _ := chainSvcFixture(t)
	ctx := context.Background()
	g := &agents.GraphDef{
		Slug: "workflow/graph-pack-chain", Name: "图包链", Version: agents.GraphVersion,
		Nodes: []agents.GraphNode{{ID: "n1", Type: agents.GraphNodeAgent, Agent: "specialists/io-analysis", Instruction: "分析 {{sys.input}}"}},
	}
	svc.SetPackChains(func() map[string]*agents.ChainDef {
		return map[string]*agents.ChainDef{
			"workflow/system-patrol": {Slug: "workflow/system-patrol", Name: "系统巡检",
				Steps: []agents.ChainStep{{Agent: "specialists/io-analysis", Instruction: "{{input}}"}}},
			"workflow/graph-pack-chain": {Slug: "workflow/graph-pack-chain", Name: "图包链", Graph: g},
		}
	})
	rows, err := svc.List(ctx, identity.Viewer{Identity: "boss", Role: bianqueauth.RoleAdmin})
	if err != nil {
		t.Fatalf("列链失败: %v", err)
	}
	var found *model.ChainTemplate
	for i := range rows {
		if rows[i].Slug == "workflow/graph-pack-chain" {
			found = &rows[i]
		}
	}
	if found == nil {
		t.Fatalf("包链未出现在链列表: %+v", rows)
	}
	spec := string(found.Spec)
	if !strings.Contains(spec, "version: 3") {
		t.Fatalf("包链 spec 应是 v3 图模型（含 version: 3），实际: %s", spec)
	}
	if !strings.Contains(spec, "id: n1") {
		t.Fatalf("包链 spec 应含节点（不能是空壳），实际: %s", spec)
	}
	// 节点数也必须非零（列表页直显规模）。
	if n := agents.ChainNodeCount(&agents.ChainDef{Slug: "workflow/graph-pack-chain", Graph: g}); n != 1 {
		t.Fatalf("图包链节点数应为 1，实际 %d", n)
	}
}

// ── v2 树模型退役判据（spec 2026-10-22 §5.9）────────────────────────────────

// TestValidateSpecV2Retired v2 spec ⇒ 清单同时含「结构问题」与「已退役」。
//
// **退役 ≠ 不再校验**：用户写的 v2 若同时有结构缺陷，两条都要看见——
// 让「已退役」把结构问题盖掉，用户迁移完才发现还有别的问题，来回两轮。
func TestValidateSpecV2Retired(t *testing.T) {
	svc, _ := chainSvcFixture(t)
	v2Bad := "slug: workflow/custom/old\nsteps:\n  - agent: specialists/io-analysis\n"
	_, issues := svc.ValidateSpec("workflow/custom/old", []byte(v2Bad))
	joined := strings.Join(issues, "\n")
	if !strings.Contains(joined, "已退役") {
		t.Fatalf("v2 spec 清单应含「已退役」: %v", issues)
	}
	if !strings.Contains(joined, "缺 instruction") {
		t.Fatalf("v2 spec 的结构问题仍要报（退役 ≠ 不再校验）: %v", issues)
	}
}

// TestMigrateSpecStillAcceptsV2 **退役不能把迁移器废掉**。
//
// 迁移器要读 v2 才能把存量模板转成图——若退役时把 v2 的解析面一起删了，
// 存量模板就永远迁不了 ⇒ 变成死结（模板跑不了、也迁不了）。
func TestMigrateSpecStillAcceptsV2(t *testing.T) {
	svc, _ := chainSvcFixture(t)
	v2Spec := "slug: workflow/custom/old\nsteps:\n  - agent: specialists/io-analysis\n    instruction: \"分析 {{input}}\"\n"
	out, issues := svc.MigrateSpec("workflow/custom/old", v2Spec)
	if len(issues) > 0 {
		t.Fatalf("v2 spec 应能迁移: %v", issues)
	}
	if !strings.Contains(out, "version: 3") {
		t.Fatalf("迁移结果应是 v3 图模型: %s", out)
	}
	if !strings.Contains(out, "id: n1") {
		t.Fatalf("迁移结果应含节点: %s", out)
	}
	// 迁移产出应是**人读形态**（零值字段不写出去）——控制台链页/编辑面直接用它。
	if strings.Contains(out, `tool: ""`) || strings.Contains(out, "cases: []") {
		t.Fatalf("迁移产出应是人读形态（零值省略）: %s", out)
	}
}

// TestEnabledChainDefsSkipsV2 存量 v2 模板不进引擎视图（它跑不了）。
func TestEnabledChainDefsSkipsV2(t *testing.T) {
	svc, _ := chainSvcFixture(t)
	ctx := context.Background()
	if _, err := svc.Create(ctx, "workflow/custom/v2", "", "", "slug: workflow/custom/v2\nversion: 3\nnodes:\n  - {id: n1, type: agent, agent: specialists/io-analysis, instruction: x}\nedges: []\n", "u1", ""); err != nil {
		t.Fatalf("建 v3 模板失败: %v", err)
	}
	// 直接把 spec 改成 v2（模拟退役前留下的存量行）。
	if err := svc.db.Model(&model.ChainTemplate{}).Where("slug = ?", "workflow/custom/v2").
		Update("spec", "slug: workflow/custom/v2\nsteps:\n  - agent: specialists/io-analysis\n    instruction: x\n").Error; err != nil {
		t.Fatalf("改 spec 失败: %v", err)
	}
	got := svc.EnabledChainDefs(ctx)
	if _, ok := got["workflow/custom/v2"]; ok {
		t.Fatalf("v2 模板不应进引擎视图（它跑不了）: %+v", got)
	}
}
