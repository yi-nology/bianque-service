// 路由 golden 回归门禁（批次一百一十八 B 项）：../testdata/golden_routing.yaml 的历史事故
// 用例在**确定性模式**（无 LLM）下全量重放——词面/路由 YAML/pack 变更破坏任何一条已拍板
// 的路由行为即红。用例语义见 YAML 头注；LLM 面与语义层的在线行为由 e2e 与
// cmd/tool routecheck 补充，此处只锁确定性契约（可重放、零外部依赖）。
package intent_test

import (
	"context"
	"fmt"
	"os"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"

	"gopkg.in/yaml.v3"
)

type goldenCase struct {
	Name       string   `yaml:"name"`
	Input      string   `yaml:"input"`
	WantTarget string   `yaml:"want_target"`
	WantPlan   *bool    `yaml:"want_plan,omitempty"`
	WantSource string   `yaml:"want_source,omitempty"`
	WantAction string   `yaml:"want_action,omitempty"`
	WantNot    []string `yaml:"want_not,omitempty"`
	Comment    string   `yaml:"comment,omitempty"`
}

type goldenFile struct {
	Cases []goldenCase `yaml:"cases"`
}

// TestGoldenRouting 金标准路由回归：每条 case 独立断言，失败逐条列出（不短路——
// 一次跑出全部回归面，修词面的人不用反复跑）。
func TestGoldenRouting(t *testing.T) {
	raw, err := os.ReadFile("../testdata/golden_routing.yaml")
	if err != nil {
		t.Fatalf("golden 用例读取失败: %v", err)
	}
	var gf goldenFile
	if err := yaml.Unmarshal(raw, &gf); err != nil {
		t.Fatalf("golden 用例解析失败: %v", err)
	}
	if len(gf.Cases) == 0 {
		t.Fatal("golden 用例为空（文件被清空？）")
	}
	r := testRouter(t)
	ctx := context.Background()
	failed := 0
	for _, c := range gf.Cases {
		dec := r.Classify(ctx, c.Input)
		ok := true
		check := func(cond bool, format string, args ...any) {
			if !cond {
				ok = false
				t.Errorf("  ✗ %s: %s", c.Name, fmt.Sprintf(format, args...))
			}
		}
		if c.WantTarget != "" {
			check(dec.Target == c.WantTarget, "target=%s 期望 %s（source=%s）", dec.Target, c.WantTarget, dec.Source)
		}
		for _, bad := range c.WantNot {
			check(dec.Target != bad, "target=%s 命中禁入 %s", dec.Target, bad)
		}
		if c.WantPlan != nil {
			check(dec.WantPlan == *c.WantPlan, "want_plan=%v 期望 %v", dec.WantPlan, *c.WantPlan)
		}
		if c.WantSource != "" {
			check(dec.Source == c.WantSource, "source=%s 期望 %s", dec.Source, c.WantSource)
		}
		if c.WantAction != "" {
			check(dec.Action == c.WantAction, "action=%q 期望 %q", dec.Action, c.WantAction)
		}
		if !ok {
			failed++
			t.Logf("  case=%s input=%q reason=%s", c.Name, c.Input, dec.Reason)
		}
	}
	if failed > 0 {
		t.Fatalf("golden 路由回归 %d/%d 失败（词面/路由变更破坏了已拍板行为，先修路由再收期望）", failed, len(gf.Cases))
	}
	t.Logf("golden 路由回归全绿：%d cases", len(gf.Cases))
}

// 编译期契约：contract.Decision 形态即台账消费契约（意图卡/决策树），字段漂移此处即断。
var _ = contract.Decision{}
