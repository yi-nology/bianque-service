// Supervisor-lite 单测（专家调度设计 2026-09-24 阶段二）：四选一解析 + fail-open 语义。
package clarify

import (
	"context"
	"strings"
	"testing"
	"testing/fstest"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
)

func supervisorTestScheduler(t *testing.T) *Clarifier {
	t.Helper()
	// Reg 夹具：改派目标三重校验需要路由表+名册（LLM kind）
	mf := func(s string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(s)} }
	fs := fstest.MapFS{
		"_shared/agents.yaml":          mf("api_version: 1\nroute_groups: [system, storage]\n"),
		"_shared/scheduler.yaml":       mf("slug: workflow/ops-scheduler\nname: 调度\nlayer: primary\nkind: engine\ndispatch_allow: []\n"),
		"_shared/fault-diagnosis.yaml": mf("slug: workflow/fault-diagnosis\nname: 诊断\nlayer: flow\nkind: engine\npluggable: false\n"),
		"_shared/heal-plan.yaml":       mf("slug: workflow/heal-plan\nname: 方案\nlayer: flow\nkind: engine\npluggable: false\n"),
		"_shared/heal-execute.yaml":    mf("slug: workflow/heal-execute\nname: 执行\nlayer: flow\nkind: engine\npluggable: false\n"),
		"_shared/change-control.yaml":  mf("slug: compliance/change-control\nname: 变更\nlayer: governance\nkind: engine\npluggable: false\n"),
		"_shared/post-verify.yaml":     mf("slug: compliance/post-verify\nname: 验证\nlayer: governance\nkind: engine\npluggable: false\n"),
		"_shared/ask-ops.yaml":         mf("slug: platform/ask-ops\nname: 问答\nlayer: support\nkind: engine\npluggable: false\n"),
		"_shared/security-guard.yaml":  mf("slug: specialists/security-guard\nname: 安全\nlayer: expert\nkind: engine\npluggable: false\nroute_priority: P0\nroute_group: system\nroute_keywords: [入侵检测]\n"),
		"_shared/tune.yaml":            mf("slug: specialists/tune\nname: 调优\nlayer: expert\nkind: engine\npluggable: false\nroute_priority: P2\nroute_group: system\nroute_keywords: [性能调优]\n"),
		"_shared/plan.yaml":            mf("slug: specialists/plan\nname: 方案\nlayer: expert\nkind: engine\npluggable: false\nroute_priority: P3\nroute_group: system\nroute_keywords: [修复方案]\n"),
		"_shared/kb.yaml":              mf("slug: specialists/kb\nname: 知识\nlayer: expert\nkind: engine\npluggable: false\nroute_priority: P4\nroute_group: system\nroute_keywords: [知识库检索]\n"),
		"os/pack.yaml":                 mf("api_version: 1\nname: os\nversion: 1.0.0\n"),
		"os/memory/agent.yaml":         mf("slug: specialists/memory-analysis\nname: 内存\nlayer: expert\nkind: llm\nmax_iterations: 3\nprompt_file: prompt.md\nroute_priority: P1\nroute_group: system\nroute_keywords: [内存泄漏]\n"),
		"os/memory/prompt.md":          mf("# 内存专家\n"),
		"os/io/agent.yaml":             mf("slug: specialists/io-analysis\nname: IO\nlayer: expert\nkind: llm\nmax_iterations: 3\nprompt_file: prompt.md\nroute_priority: P1\nroute_group: storage\nroute_keywords: [磁盘IO]\n"),
		"os/io/prompt.md":              mf("# IO 专家\n"),
	}
	out, err := agents.LoadExperts(fs, 5)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	return New(fakeCore{deps: &contract.Deps{Reg: out.Reg, Plug: agents.NewPlugboard(out.Reg.Slugs(), nil)}})
}

func TestParseSupervisorDecision(t *testing.T) {
	s := supervisorTestScheduler(t)
	cases := []struct {
		name, content, wantAction, wantTarget string
	}{
		{"续当前", `{"action":"continue","reason":"仍在推进"}`, "continue", ""},
		{"改派", `{"action":"reassign","target":"specialists/memory-analysis","reason":"内存线索"}`, "reassign", "specialists/memory-analysis"},
		{"升级", `{"action":"escalate","reason":"结论存疑"}`, "escalate", ""},
		{"结束", `{"action":"finish","reason":"已达成"}`, "finish", ""},
		{"栅栏包裹", "```json\n{\"action\":\"finish\"}\n```", "finish", ""},
	}
	for _, tc := range cases {
		d := parseSupervisorDecision(context.Background(), tc.content, s)
		if d.Action != tc.wantAction || d.Target != tc.wantTarget {
			t.Fatalf("%s: got %+v want %s/%s", tc.name, d, tc.wantAction, tc.wantTarget)
		}
	}
}

// 宽容解析：模型的**格式**瑕疵不该让「改派/升级」能力静默失效。
//
// 改动前用的是本仓自写的「取首个 { 到末个 }」切片 + 严格 json.Unmarshal——
// 下列形态**全部解析失败** → fail-open=continue：模型明明给了可用结论，
// 平台却只剩「继续」。接入 oekit/pkg/jsonrepair 后由一条链兜住
// （剥围栏→抽对象→语法修复）。
func TestParseSupervisorDecisionLenientFormats(t *testing.T) {
	s := supervisorTestScheduler(t)
	cases := []struct {
		name, content, wantAction, wantTarget string
	}{
		{"全角标点", `{"action"："escalate"，"reason"："结论存疑"}`, "escalate", ""},
		{"尾逗号", `{"action":"finish","reason":"已达成",}`, "finish", ""},
		{"多段JSON取首段", "{\"action\":\"finish\",\"reason\":\"已达成\"}\n{\"note\":\"补充说明\"}", "finish", ""},
		{"散文夹带", "分析如下：\n```json\n{\"action\":\"escalate\",\"reason\":\"结论存疑\"}\n```\n以上。", "escalate", ""},
	}
	for _, tc := range cases {
		d := parseSupervisorDecision(context.Background(), tc.content, s)
		if d.Action != tc.wantAction || d.Target != tc.wantTarget {
			t.Fatalf("%s: got %+v want %s/%s", tc.name, d, tc.wantAction, tc.wantTarget)
		}
	}
}

func TestParseSupervisorDecisionFailOpen(t *testing.T) {
	s := supervisorTestScheduler(t)
	for name, content := range map[string]string{
		"非JSON":    "我觉得应该继续看看",
		"非法action": `{"action":"dance"}`,
		"改派目标缺失":   `{"action":"reassign","reason":"换人"}`,
		"改派目标不可派":  `{"action":"reassign","target":"specialists/ghost"}`,
		"空输出":      "",
	} {
		d := parseSupervisorDecision(context.Background(), content, s)
		if d.Action != "continue" {
			t.Fatalf("%s 应 fail-open=continue: %+v", name, d)
		}
		if !strings.Contains(d.Reason, "fail-open") && !strings.Contains(d.Reason, "调度员") {
			t.Fatalf("%s 应带 fail-open 理由: %+v", name, d)
		}
	}
}
