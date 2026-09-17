// 平台灵魂段 + 环境事实速查的 assemble 注入语义：灵魂前置（身份先于角色）、
// env-notes 段尾追加、纯注释模板不注入。
package runner

import (
	"strings"
	"testing"
)

// TestAssembleSoulAndEnvNotes seed 装配（env-notes 模板纯注释）下的系统提示结构。
func TestAssembleSoulAndEnvNotes(t *testing.T) {
	r := testRunnerForTools(t)
	def, ok := r.reg.Get("specialists/io-analysis")
	if !ok {
		t.Fatal("io-analysis 未注册")
	}
	system, _, _ := r.assemble(def, RunRequest{AgentSlug: def.Slug, Host: "h1"})
	if !strings.HasPrefix(system, "## 平台灵魂（引擎注入，全专家共享）") {
		t.Fatalf("系统提示应以平台灵魂段开头: %.80q", system)
	}
	soulAt := strings.Index(system, "## 平台灵魂")
	baseAt := strings.Index(system, "注入防线")
	if soulAt < 0 || baseAt < 0 || soulAt > baseAt {
		t.Fatalf("灵魂段应前于专家 prompt/注入防线: soul=%d defense=%d", soulAt, baseAt)
	}
	if strings.Contains(system, envNotesHeader) {
		t.Fatal("seed 模板 env-notes 纯注释，不应注入")
	}
}

// TestWithEnvNotes 拼接语义：空（未配置/纯注释）原样返回；非空末尾追加段头+正文。
func TestWithEnvNotes(t *testing.T) {
	if got := withEnvNotes("base", "  \n"); got != "base" {
		t.Fatalf("空 notes 应原样返回: %q", got)
	}
	want := "base\n\n" + envNotesHeader + "\n目标机基线事实"
	if got := withEnvNotes("base", "目标机基线事实"); got != want {
		t.Fatalf("拼接不符: %q", got)
	}
}
