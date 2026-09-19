package agents

import "testing"

func agentStep() ChainStep {
	return ChainStep{Agent: "specialists/io-analysis", Instruction: "分析 {{input}}"}
}

func TestValidateChainStepsV1Compat(t *testing.T) {
	steps := []ChainStep{agentStep(), {Agent: "specialists/memory-analysis", Instruction: "内存 {{input}}"}}
	if probs := ValidateChainSteps("workflow/custom/a", steps); len(probs) != 0 {
		t.Fatalf("v1 兼容链（无 type）被判非法: %v", probs)
	}
}

func TestValidateChainStepsAllTypes(t *testing.T) {
	steps := []ChainStep{
		agentStep(),
		{Type: "tool", Tool: "get_performance_snapshot", Args: map[string]any{"host": "{{host}}"}},
		{Type: "approval", Prompt: "继续？"},
		{Type: "notify", Message: "完成 {{summary}}"},
		{Type: "execute", Reason: "清理归档", Steps: []string{"echo ok"}, Rollback: "无需回退"},
	}
	if probs := ValidateChainSteps("workflow/custom/a", steps); len(probs) != 0 {
		t.Fatalf("六类节点合法链被判非法: %v", probs)
	}
}

func TestValidateChainStepsExecuteRules(t *testing.T) {
	cases := map[string]ChainStep{
		"缺reason": {Type: "execute", Steps: []string{"echo ok"}},
		"缺steps":  {Type: "execute", Reason: "r"},
		"空命令":     {Type: "execute", Reason: "r", Steps: []string{"echo ok", "  "}},
	}
	for name, st := range cases {
		if probs := ValidateChainSteps("workflow/custom/a", []ChainStep{st}); len(probs) == 0 {
			t.Errorf("%s: 未被拒绝", name)
		}
	}
}

func TestValidateChainStepsRejects(t *testing.T) {
	cases := map[string][]ChainStep{
		"非法type":           {{Type: "loop"}},
		"缺agent":           {{Type: "agent", Instruction: "x"}},
		"engine前缀":         {{Agent: "ops-scheduler", Instruction: "x"}},
		"workflow前缀":       {{Agent: "workflow/heal-plan", Instruction: "x"}},
		"缺instruction":     {{Agent: "specialists/io-analysis"}},
		"缺tool":            {{Type: "tool"}},
		"缺prompt":          {{Type: "approval"}},
		"缺message":         {{Type: "notify"}},
		"缺when":            {cond(nil, []ChainStep{agentStep()}, nil)},
		"缺then":            {cond(&ChainWhen{Field: "confidence", Op: "eq", Value: "low"}, nil, nil)},
		"非法field":          {cond(&ChainWhen{Field: "foo", Op: "eq", Value: "x"}, []ChainStep{agentStep()}, nil)},
		"非法op":             {cond(&ChainWhen{Field: "confidence", Op: "contains", Value: "low"}, []ChainStep{agentStep()}, nil)},
		"advice含contains":  {cond(&ChainWhen{Field: "has_exec_advice", Op: "contains", Value: true}, []ChainStep{agentStep()}, nil)},
		"keyword非contains": {cond(&ChainWhen{Field: "keyword", Op: "eq", Value: "x"}, []ChainStep{agentStep()}, nil)},
	}
	for name, steps := range cases {
		if probs := ValidateChainSteps("workflow/custom/a", steps); len(probs) == 0 {
			t.Errorf("%s: 未被拒绝", name)
		}
	}
}

func TestValidateChainStepsNestedConditionRejected(t *testing.T) {
	inner := cond(&ChainWhen{Field: "keyword", Op: "contains", Value: []string{"x"}}, []ChainStep{agentStep()}, nil)
	outer := cond(&ChainWhen{Field: "confidence", Op: "eq", Value: "low"}, []ChainStep{inner}, nil)
	probs := ValidateChainSteps("workflow/custom/a", []ChainStep{outer})
	if len(probs) == 0 {
		t.Fatal("分支内嵌套 condition 未被拒绝")
	}
}

func TestValidateChainStepsNodeBudget(t *testing.T) {
	var ok []ChainStep
	for i := 0; i < ChainNodeMax; i++ {
		ok = append(ok, agentStep())
	}
	if probs := ValidateChainSteps("workflow/custom/a", ok); len(probs) != 0 {
		t.Fatalf("%d 节点被判非法: %v", ChainNodeMax, probs)
	}
	ok = append(ok, agentStep())
	if probs := ValidateChainSteps("workflow/custom/a", ok); len(probs) == 0 {
		t.Fatalf("%d 节点未被拒绝", ChainNodeMax+1)
	}
	// 分支内节点计入预算：外层 1 + then 12 = 13 超
	over := cond(&ChainWhen{Field: "confidence", Op: "eq", Value: "low"}, ok[:ChainNodeMax], nil)
	if probs := ValidateChainSteps("workflow/custom/a", []ChainStep{over}); len(probs) == 0 {
		t.Fatal("分支内节点未计入预算")
	}
}

func TestValidCustomChainSlug(t *testing.T) {
	for _, s := range []string{"workflow/custom/disk-triage", "workflow/custom/a-1"} {
		if !ValidCustomChainSlug(s) {
			t.Errorf("%s 应合法", s)
		}
	}
	for _, s := range []string{"workflow/other/x", "workflow/custom/", "workflow/custom/A", "custom/x", "workflow/custom/a/b"} {
		if ValidCustomChainSlug(s) {
			t.Errorf("%s 应非法", s)
		}
	}
}

func cond(w *ChainWhen, then, els []ChainStep) ChainStep {
	return ChainStep{Type: "condition", When: w, Then: then, Else: els}
}
