package mcpclient

// 工具名的暴露名/裸名判据（批次四百五十六）。
//
// ⭐ mcpkit v0.9.0 起 `Info().Name` 是**暴露名**（`server.裸名`），而本仓多处
// 判据要按裸名语义跑（动词启发式、只读白名单键）⇒ 暴露名直接判 ⇒ 静默失配。

import (
	"testing"

	"github.com/oagentkit/agent/agentrun"
)

func TestRawToolName剥掉server命名空间(t *testing.T) {
	cases := []struct{ exposed, want string }{
		{"ask-ops.run_approved_command", "run_approved_command"},
		{"run_approved_command", "run_approved_command"}, // 无命名空间（平台自建工具）
		{"ask-ops.foo.bar", "foo.bar"},                   // 工具名本身含点：点在后，不受影响
		{"", ""},
		{".", "."},
	}
	for _, c := range cases {
		if got := RawToolName(c.exposed); got != c.want {
			t.Fatalf("RawToolName(%q)=%q，期望 %q", c.exposed, got, c.want)
		}
	}
}

func TestRawToolName还原后动词启发式仍命中(t *testing.T) {
	// ⭐ 判据钉的是**决策点**：还原后的裸名必须能被动词启发式判成变更类
	// （暴露名直接判恒 false ⇒ 重试守卫放行 ⇒ 破坏性命令可被重跑）。
	raw := RawToolName("ask-ops.run_approved_command")
	if raw != "run_approved_command" {
		t.Fatalf("还原错：%q", raw)
	}
	if !agentrun.IsMutatingTool(raw) {
		t.Fatal("还原后的裸名必须判为变更类工具")
	}
	// agent#56/#45 修复后（v0.14.8）：分段按下划线/点/连字符全集切分，
	// 暴露名也能正确判出变更类——它本来就是变更类（run_approved_command 跑命令）。
	// 旧断言「暴露名直接判恒 false」钉的是旧分段缺陷的对照面，随上游修复翻转。
	if !agentrun.IsMutatingTool("ask-ops.run_approved_command") {
		t.Fatal("暴露名（server 前缀+变更动词）应判变更类——agent#45/#56 修复后的新语义")
	}
}
