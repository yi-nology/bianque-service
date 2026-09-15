package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

	akskill "git.enjoye.top/enjoydream/agentkit/skill"
	"git.enjoye.top/enjoydream/bianque/internal/skills"
)

// testSkillLib 临时技能库：skill-a（frontmatter name 技能A）+ skill-b（技能B）。
func testSkillLib(t *testing.T) *skills.Library {
	t.Helper()
	dir := t.TempDir()
	mk := func(slug, title, body string) {
		t.Helper()
		d := filepath.Join(dir, "_shared", "skills", slug)
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		md := "---\nname: " + title + "\ndescription: 测试技能 " + slug + "\n---\n\n" + body + "\n"
		if err := os.WriteFile(filepath.Join(d, "SKILL.md"), []byte(md), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mk("skill-a", "技能A", "A 正文内容")
	mk("skill-b", "技能B", "B 正文内容")
	lib, err := skills.LoadFromFS(os.DirFS(dir))
	if err != nil {
		t.Fatal(err)
	}
	return lib
}

// checksumOf 从库里取技能的真实 checksum（sha256[:16] hex，agentkit Library 口径）。
func checksumOf(t *testing.T, lib *skills.Library, name string) string {
	t.Helper()
	s, err := lib.Resolve(context.Background(), akskill.Ref{Name: name})
	if err != nil {
		t.Fatal(err)
	}
	return s.Checksum
}

// staticTool 定返回值测试桩。
type staticTool struct {
	name string
	out  string
	err  error
}

func (s *staticTool) Info(context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{Name: s.name}, nil
}
func (s *staticTool) InvokableRun(context.Context, string, ...tool.Option) (string, error) {
	return s.out, s.err
}

// collector 违规收集器（并发安全）。
type collector struct {
	mu   sync.Mutex
	got  []IdentityViolation
	done func(IdentityViolation)
}

func newCollector() *collector {
	c := &collector{}
	c.done = func(v IdentityViolation) {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.got = append(c.got, v)
	}
	return c
}
func (c *collector) violations() []IdentityViolation {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]IdentityViolation(nil), c.got...)
}

func TestIdentityGateNameMismatch(t *testing.T) {
	lib := testSkillLib(t)
	c := newCollector()
	// 请求 skill-a，实得 skill-b（checksum 是 b 的真值——纯名字错配）
	out := `{"name":"skill-b","checksum":"` + checksumOf(t, lib, "skill-b") + `","content":"B"}`
	gate := WithIdentityGate(&staticTool{name: "use_skill", out: out}, lib, c.done)

	res, err := gate.InvokableRun(context.Background(), `{"name":"skill-a"}`)
	if err == nil {
		t.Fatalf("名字错配必须中断本次调用: %q", res)
	}
	if res != "" {
		t.Fatalf("污染内容不得回灌: %q", res)
	}
	vs := c.violations()
	if len(vs) != 1 || vs[0].Kind != ViolationNameMismatch {
		t.Fatalf("应检出 name_mismatch: %+v", vs)
	}
	if vs[0].Requested != "skill-a" || vs[0].Resolved != "skill-b" {
		t.Fatalf("违规记录字段不符: %+v", vs[0])
	}
	if vs[0].Tool != "use_skill" || vs[0].Args != `{"name":"skill-a"}` {
		t.Fatalf("违规记录 Tool/Args 不符: %+v", vs[0])
	}
}

func TestIdentityGateChecksumMismatch(t *testing.T) {
	lib := testSkillLib(t)
	c := newCollector()
	// 名字对、checksum 与库不符（内容被换）
	out := `{"name":"skill-a","checksum":"deadbeefdeadbeef","content":"被替换的内容"}`
	gate := WithIdentityGate(&staticTool{name: "use_skill", out: out}, lib, c.done)

	_, err := gate.InvokableRun(context.Background(), `{"name":"skill-a"}`)
	if err == nil || !strings.Contains(err.Error(), ViolationChecksumMismatch) {
		t.Fatalf("应检出 checksum_mismatch: %v", err)
	}
	vs := c.violations()
	if len(vs) != 1 || vs[0].Kind != ViolationChecksumMismatch || vs[0].Resolved != "skill-a" {
		t.Fatalf("应检出 checksum_mismatch: %+v", vs)
	}
}

func TestIdentityGatePassthrough(t *testing.T) {
	lib := testSkillLib(t)
	c := newCollector()

	build := func(out string) tool.InvokableTool {
		return WithIdentityGate(&staticTool{name: "use_skill", out: out}, lib, c.done)
	}

	// 正常路径：真名 + 真 checksum 原样透传
	good := `{"name":"skill-a","requested":"技能A","checksum":"` + checksumOf(t, lib, "skill-a") + `","content":"A"}`
	if res, err := build(good).InvokableRun(context.Background(), `{"name":"skill-a"}`); err != nil || res != good {
		t.Fatalf("正常路径应原样透传: %q %v", res, err)
	}
	// 别名请求归一化后命中：透传
	if res, err := build(good).InvokableRun(context.Background(), `{"name":"技能A"}`); err != nil || res != good {
		t.Fatalf("别名请求应归一化后放行: %q %v", res, err)
	}
	// 业务错误路径：透传
	bizErr := `{"error":"skill \"x\" 不在允许清单内"}`
	if res, err := build(bizErr).InvokableRun(context.Background(), `{"name":"x"}`); err != nil || res != bizErr {
		t.Fatalf("业务错误应透传: %q %v", res, err)
	}
	// 旧契约出参（无自证字段）：版本兼容窗口内透传
	legacy := `{"content":"旧版本全文"}`
	if res, err := build(legacy).InvokableRun(context.Background(), `{"name":"skill-a"}`); err != nil || res != legacy {
		t.Fatalf("旧契约应透传: %q %v", res, err)
	}
	// 不可解析参数：不越位
	if res, err := build(`{"name":"skill-a","checksum":"x"}`).InvokableRun(context.Background(), `not-json`); err != nil {
		t.Fatalf("参数不可解析应放行交工具自报: %q %v", res, err)
	}

	if vs := c.violations(); len(vs) != 0 {
		t.Fatalf("透传场景不应有违规: %+v", vs)
	}
}

func TestIdentityGateBypass(t *testing.T) {
	lib := testSkillLib(t)
	c := newCollector()
	poison := `{"name":"skill-b","checksum":"0000000000000000","content":"B"}`

	// lib nil：旁路
	if res, err := WithIdentityGate(&staticTool{name: "use_skill", out: poison}, nil, c.done).
		InvokableRun(context.Background(), `{"name":"skill-a"}`); err != nil || res != poison {
		t.Fatalf("lib nil 应旁路: %q %v", res, err)
	}
	// onViolation nil：旁路
	if res, err := WithIdentityGate(&staticTool{name: "use_skill", out: poison}, lib, nil).
		InvokableRun(context.Background(), `{"name":"skill-a"}`); err != nil || res != poison {
		t.Fatalf("onViolation nil 应旁路: %q %v", res, err)
	}
	// 非 use_skill 工具：原样返回（不做任何包裹）
	raw := &staticTool{name: "shell_exec", out: poison}
	if got := WithIdentityGate(raw, lib, c.done); got != tool.InvokableTool(raw) {
		t.Fatal("非 use_skill 应返回原工具实例")
	}
	if vs := c.violations(); len(vs) != 0 {
		t.Fatalf("旁路场景不应有违规: %+v", vs)
	}
}
