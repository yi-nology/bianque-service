package inventory

// 角色定义编辑单测：读取可编辑角色、写回热生效、reload 失败回滚、身份字段不可变、
// 平台治理/锁定/非 LLM 角色拒编辑。

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

// writeFixture 把最小可加载的 experts 目录写入临时目录（真实加载器建快照，
// baseDir 等字段由加载器填充——与生产路径同源）。
func writeFixture(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for rel, content := range files {
		abs := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func editFixtureFiles() map[string]string {
	sreYAML := `slug: specialists/sre
name: SRE 运维工程师
layer: expert
kind: llm
temperature: 0.2
max_iterations: 24
prompt_file: prompt.md
pluggable: true
route_priority: P6
route_group: system
route_keywords: ["SRE 值班"]
route_desc: "可靠性"
`
	return map[string]string{
		"_shared/agents.yaml":              "api_version: 1\nroute_groups: [storage, container, system, security, tooling, knowledge, consulting]\n",
		"_shared/scheduler.yaml":           "slug: workflow/ops-scheduler\nname: 调度\nlayer: primary\nkind: engine\ndispatch_allow: []\n",
		"_shared/fault-diagnosis.yaml":     "slug: workflow/fault-diagnosis\nname: 故障诊断\nlayer: flow\nkind: engine\npluggable: false\n",
		"_shared/heal-plan.yaml":           "slug: workflow/heal-plan\nname: 方案\nlayer: flow\nkind: engine\npluggable: false\n",
		"_shared/heal-execute.yaml":        "slug: workflow/heal-execute\nname: 执行器\nlayer: flow\nkind: engine\npluggable: false\n",
		"_shared/change-control.yaml":      "slug: compliance/change-control\nname: 变更管控\nlayer: governance\nkind: engine\npluggable: false\n",
		"_shared/post-verify.yaml":         "slug: compliance/post-verify\nname: 处置验证\nlayer: governance\nkind: engine\npluggable: false\n",
		"_shared/ask-ops.yaml":             "slug: platform/ask-ops\nname: 采集问答\nlayer: support\nkind: engine\npluggable: false\n",
		"_shared/security-guard.yaml":      "slug: specialists/security-guard\nname: 安全\nlayer: expert\nkind: engine\npluggable: false\nroute_priority: P0\nroute_group: security\nroute_keywords: [入侵检测]\n",
		"_shared/sre/agent.yaml":           sreYAML,
		"_shared/sre/prompt.md":            "你是 SRE。",
		"_shared/locked-shared/agent.yaml": "slug: specialists/locked-shared\nname: 锁定共享角色\nlayer: expert\nkind: llm\ntemperature: 0.2\nmax_iterations: 24\nprompt_file: prompt.md\npluggable: false\nroute_priority: P6\nroute_group: consulting\nroute_keywords: [锁定共享触发]\n",
		"_shared/locked-shared/prompt.md":  "锁定共享。",
		"fixture-pack/pack.yaml":           "api_version: 1\nname: fixture-pack\nversion: 1.0.0\n",
		"fixture-pack/patrol/agent.yaml":   "slug: workflow/system-patrol\nname: 巡检\nlayer: flow\nkind: engine\npluggable: false\nroute_priority: P1\nroute_group: system\nroute_keywords: [全身体检]\n",
		"fixture-pack/tune/agent.yaml":     "slug: specialists/tune\nname: 调优\nlayer: expert\nkind: engine\nroute_priority: P2\nroute_group: system\nroute_keywords: [性能调优]\n",
		"fixture-pack/plan/agent.yaml":     "slug: specialists/plan\nname: 方案\nlayer: expert\nkind: engine\nroute_priority: P3\nroute_group: tooling\nroute_keywords: [修复方案]\n",
		"fixture-pack/kb/agent.yaml":       "slug: specialists/kb\nname: 知识\nlayer: expert\nkind: engine\nroute_priority: P4\nroute_group: knowledge\nroute_keywords: [知识库检索]\n",
		"fixture-pack/stub/agent.yaml":     "slug: specialists/stub-role\nname: 桩\nlayer: expert\nkind: stub\nroute_priority: P6\nroute_group: consulting\nroute_keywords: [桩角色触发]\n",
		"fixture-pack/locked/agent.yaml":   "slug: specialists/locked-role\nname: 锁定角色\nlayer: expert\nkind: llm\ntemperature: 0.2\nmax_iterations: 24\nprompt_file: prompt.md\npluggable: false\nroute_priority: P6\nroute_group: consulting\nroute_keywords: [锁定角色触发]\n",
		"fixture-pack/locked/prompt.md":    "锁定。",
		"fixture-pack/redis/agent.yaml":    "slug: specialists/redis-check\nname: Redis 检查\nlayer: expert\nkind: llm\ntemperature: 0.2\nmax_iterations: 24\nprompt_file: prompt.md\npluggable: true\nroute_priority: P6\nroute_group: storage\nroute_keywords: [redis慢查询]\n",
		"fixture-pack/redis/prompt.md":     "你是 Redis 检查。",
	}
}

func newEditFixture(t *testing.T, reload func() error) (*InventorySvc, string) {
	t.Helper()
	dir := writeFixture(t, editFixtureFiles())
	out, err := agents.LoadExperts(os.DirFS(dir), 8)
	if err != nil {
		t.Fatalf("fixture 加载失败: %v", err)
	}
	store := &agents.SnapshotStore{}
	store.Store(&agents.Snapshot{Reg: out.Reg, Table: out.Table})
	inv := NewInventorySvc(store, nil, dir, nil, nil)
	if reload != nil {
		inv.SetReload(reload)
	}
	return inv, dir
}

func TestExpertContentReadsEditableRole(t *testing.T) {
	inv, _ := newEditFixture(t, nil)
	got, err := inv.ExpertContent("specialists/sre")
	if err != nil {
		t.Fatal(err)
	}
	if !got.Editable || got.EditableReason != "" {
		t.Fatalf("应可编辑: %+v", got)
	}
	if got.Pack != "_shared" || got.Dir != "sre" || got.Name != "SRE 运维工程师" {
		t.Fatalf("元信息不符: %+v", got)
	}
	if !strings.Contains(got.Content, "slug: specialists/sre") || got.Prompt != "你是 SRE。" {
		t.Fatalf("内容不符: content=%q prompt=%q", got.Content, got.Prompt)
	}
}

func TestExpertContentNonEditableReasons(t *testing.T) {
	inv, _ := newEditFixture(t, nil)
	cases := map[string]string{
		"workflow/ops-scheduler":  "平台治理",
		"specialists/locked-role": "基座锁定",
		"specialists/stub-role":   "仅 LLM",
	}
	for slug, wantReason := range cases {
		got, err := inv.ExpertContent(slug)
		if err != nil {
			t.Fatalf("%s: %v", slug, err)
		}
		if got.Editable || !strings.Contains(got.EditableReason, wantReason) {
			t.Fatalf("%s 应不可编辑且原因含 %q: %+v", slug, wantReason, got)
		}
	}
	if _, err := inv.ExpertContent("specialists/ghost"); err == nil {
		t.Fatal("未知 slug 应报错")
	}
}

func TestSetExpertContentUpdatesAndReloads(t *testing.T) {
	reloads := 0
	inv, dir := newEditFixture(t, func() error { reloads++; return nil })
	got, err := inv.ExpertContent("specialists/sre")
	if err != nil {
		t.Fatal(err)
	}
	updated := strings.Replace(got.Content, "name: SRE 运维工程师", "name: SRE 专家", 1)
	updated = strings.Replace(updated, `route_keywords: ["SRE 值班"]`, `route_keywords: ["SRE 值班", "新词"]`, 1)
	path, err := inv.SetExpertContent("specialists/sre", updated, "新的提示词。", "tester")
	if err != nil {
		t.Fatal(err)
	}
	if path != "_shared/sre/agent.yaml" {
		t.Fatalf("path=%q", path)
	}
	if reloads != 1 {
		t.Fatalf("应触发一次 reload: %d", reloads)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "_shared", "sre", "agent.yaml"))
	if !strings.Contains(string(raw), "name: SRE 专家") {
		t.Fatalf("agent.yaml 未写回: %s", raw)
	}
	prompt, _ := os.ReadFile(filepath.Join(dir, "_shared", "sre", "prompt.md"))
	if string(prompt) != "新的提示词。" {
		t.Fatalf("prompt 未写回: %q", prompt)
	}
	after, _ := inv.ExpertContent("specialists/sre")
	if after.Prompt != "新的提示词。" || !strings.Contains(after.Content, "SRE 专家") {
		t.Fatalf("回读未更新: %+v", after)
	}
}

func TestSetExpertContentRollsBackOnReloadFailure(t *testing.T) {
	calls := 0
	inv, dir := newEditFixture(t, func() error {
		calls++
		if calls == 1 {
			return errors.New("装载失败：关键词跨包重复")
		}
		return nil
	})
	got, _ := inv.ExpertContent("specialists/sre")
	updated := strings.Replace(got.Content, "name: SRE 运维工程师", "name: 坏定义", 1)
	_, err := inv.SetExpertContent("specialists/sre", updated, "坏提示词", "tester")
	var be *ekiterrors.BizError
	if !errors.As(err, &be) || be.HTTPCode != 400 {
		t.Fatalf("reload 失败应 400: %T %v", err, err)
	}
	if calls != 2 {
		t.Fatalf("应 reload 两次（写后 + 回滚后）: %d", calls)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "_shared", "sre", "agent.yaml"))
	if strings.Contains(string(raw), "坏定义") {
		t.Fatalf("agent.yaml 未回滚: %s", raw)
	}
	prompt, _ := os.ReadFile(filepath.Join(dir, "_shared", "sre", "prompt.md"))
	if string(prompt) != "你是 SRE。" {
		t.Fatalf("prompt 未回滚: %q", prompt)
	}
}

func TestSetExpertContentRejectsIdentityChange(t *testing.T) {
	inv, dir := newEditFixture(t, nil)
	got, _ := inv.ExpertContent("specialists/sre")
	badSlug := strings.Replace(got.Content, "slug: specialists/sre", "slug: specialists/other", 1)
	if _, err := inv.SetExpertContent("specialists/sre", badSlug, got.Prompt, "tester"); err == nil || !strings.Contains(err.Error(), "slug 不可修改") {
		t.Fatalf("改 slug 应拒: %v", err)
	}
	badKind := strings.Replace(got.Content, "kind: llm", "kind: stub", 1)
	if _, err := inv.SetExpertContent("specialists/sre", badKind, got.Prompt, "tester"); err == nil || !strings.Contains(err.Error(), "kind 不可修改") {
		t.Fatalf("改 kind 应拒: %v", err)
	}
	badLayer := strings.Replace(got.Content, "layer: expert", "layer: flow", 1)
	if _, err := inv.SetExpertContent("specialists/sre", badLayer, got.Prompt, "tester"); err == nil || !strings.Contains(err.Error(), "layer 不可修改") {
		t.Fatalf("改 layer 应拒: %v", err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "_shared", "sre", "agent.yaml"))
	if !strings.Contains(string(raw), "slug: specialists/sre") || !strings.Contains(string(raw), "kind: llm") {
		t.Fatalf("拒绝后文件不应变化: %s", raw)
	}
}

func TestSetExpertContentRejectsNonEditable(t *testing.T) {
	inv, _ := newEditFixture(t, nil)
	for _, slug := range []string{"workflow/ops-scheduler", "specialists/locked-role", "specialists/stub-role"} {
		if _, err := inv.SetExpertContent(slug, "slug: x", "p", "tester"); err == nil {
			t.Fatalf("%s 应拒绝编辑", slug)
		}
	}
}

func TestSetExpertContentPackExpert(t *testing.T) {
	inv, _ := newEditFixture(t, nil)
	got, err := inv.ExpertContent("specialists/redis-check")
	if err != nil || !got.Editable || got.Pack != "fixture-pack" || got.Dir != "redis" {
		t.Fatalf("包内专家读取不符: %+v err=%v", got, err)
	}
	updated := strings.Replace(got.Content, "name: Redis 检查", "name: Redis 深查", 1)
	path, err := inv.SetExpertContent("specialists/redis-check", updated, "新提示", "tester")
	if err != nil {
		t.Fatal(err)
	}
	if path != "fixture-pack/redis/agent.yaml" {
		t.Fatalf("path=%q", path)
	}
}

func TestDeleteExpertMovesToTrash(t *testing.T) {
	reloads := 0
	inv, dir := newEditFixture(t, func() error { reloads++; return nil })
	trashPath, err := inv.DeleteExpert("specialists/sre", "tester")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(trashPath, "_trash/expert-sre-") {
		t.Fatalf("trashPath=%q", trashPath)
	}
	if reloads != 1 {
		t.Fatalf("应触发一次 reload: %d", reloads)
	}
	if _, err := os.Stat(filepath.Join(dir, "_shared", "sre")); !os.IsNotExist(err) {
		t.Fatalf("原目录应已移走: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(trashPath), "agent.yaml")); err != nil {
		t.Fatalf("回收目录应保留 agent.yaml: %v", err)
	}
}

func TestDeleteExpertRejectsNonSharedAndLocked(t *testing.T) {
	inv, dir := newEditFixture(t, nil)
	for _, slug := range []string{
		"specialists/redis-check",   // 领域包内专家
		"workflow/ops-scheduler",    // 平台治理平铺定义
		"specialists/locked-shared", // 平台级但基座锁定
	} {
		if _, err := inv.DeleteExpert(slug, "tester"); err == nil {
			t.Fatalf("%s 应拒绝删除", slug)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "_shared", "sre", "agent.yaml")); err != nil {
		t.Fatalf("拒绝删除不应影响其他角色: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "_shared", "locked-shared", "agent.yaml")); err != nil {
		t.Fatalf("锁定角色目录应保留: %v", err)
	}
}

func TestDeleteExpertRollsBackOnReloadFailure(t *testing.T) {
	calls := 0
	inv, dir := newEditFixture(t, func() error {
		calls++
		if calls == 1 {
			return errors.New("重载失败")
		}
		return nil
	})
	_, err := inv.DeleteExpert("specialists/sre", "tester")
	var be *ekiterrors.BizError
	if !errors.As(err, &be) || be.HTTPCode != 400 {
		t.Fatalf("reload 失败应 400: %T %v", err, err)
	}
	if calls != 2 {
		t.Fatalf("应 reload 两次（删除后 + 回滚后）: %d", calls)
	}
	if _, err := os.Stat(filepath.Join(dir, "_shared", "sre", "agent.yaml")); err != nil {
		t.Fatalf("回滚后目录应恢复: %v", err)
	}
}

func TestExpertRevisionsArchivedOnUpdate(t *testing.T) {
	inv, _ := newEditFixture(t, nil)
	got, err := inv.ExpertContent("specialists/sre")
	if err != nil {
		t.Fatal(err)
	}
	updated := strings.Replace(got.Content, "name: SRE 运维工程师", "name: SRE v2", 1)
	if _, err := inv.SetExpertContent("specialists/sre", updated, "提示词 v2", "tester"); err != nil {
		t.Fatal(err)
	}
	revs, err := inv.ListExpertRevisions("specialists/sre")
	if err != nil {
		t.Fatal(err)
	}
	if len(revs) != 1 {
		t.Fatalf("应有一个历史版本: %d", len(revs))
	}
	if !strings.Contains(revs[0].Content, "name: SRE 运维工程师") || revs[0].Prompt != "你是 SRE。" {
		t.Fatalf("历史内容不符: %+v", revs[0])
	}
	if revs[0].CreatedAt == "" {
		t.Fatal("created_at 为空")
	}

	updated2 := strings.Replace(updated, "name: SRE v2", "name: SRE v3", 1)
	if _, err := inv.SetExpertContent("specialists/sre", updated2, "提示词 v3", "tester"); err != nil {
		t.Fatal(err)
	}
	revs2, err := inv.ListExpertRevisions("specialists/sre")
	if err != nil {
		t.Fatal(err)
	}
	if len(revs2) != 2 {
		t.Fatalf("应有两个历史版本: %d", len(revs2))
	}
	if !strings.Contains(revs2[0].Content, "name: SRE v2") || revs2[0].Prompt != "提示词 v2" {
		t.Fatalf("最新历史应为 v2: %+v", revs2[0])
	}
	if !strings.Contains(revs2[1].Content, "name: SRE 运维工程师") {
		t.Fatalf("次新历史应为原版: %+v", revs2[1])
	}

	empty, err := inv.ListExpertRevisions("specialists/redis-check")
	if err != nil || len(empty) != 0 {
		t.Fatalf("无历史应返回空列表: %v %v", empty, err)
	}
	if _, err := inv.ListExpertRevisions("specialists/ghost"); err == nil {
		t.Fatal("未知角色应报错")
	}
}
