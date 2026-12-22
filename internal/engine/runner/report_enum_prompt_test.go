package runner

// 报告枚举字段词表对模型可见性（批六百零五；43 实弹 sess-1118-jhrz3cb7 的修复批）：
//
// 43 实弹：qwen3.8-flash-2 把 decision 写成整句、scope 造词 in_scope ⇒ schema 白名单
// 拒（重试 1 次仍拒）⇒ **实质正确的答案（df -h / 40.2G / 78% 全对）被降级占位整份
// 替换**。根因=词表值从未出现在模型可见的任何面（scaffold/包 prompt/重试回喂三腿
// 全缺）；kernel #321/#361 之后词表外不再被静默改写，拒是**对的**，错在模型侧没人
// 告诉它合法值。修复=契约点显式枚举 + 重试回喂带词表 + 本文件的漂移钉。
//
// 反向验证（漂移钉的牙）：断言读 protocol.AllScopes()/AllDecisions()——内核扩词表
// 而 prompt 未跟 ⇒ 本用例红，手抄漂移当场暴露。

import (
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"github.com/oagentkit/agent/agentrun"
	"github.com/yi-nology/goagent-kernel/protocol"
)

// TestDefensePromptEnumVocabPinned 防线段必须枚举 scope/decision 的全部合法值——
// 内核扩词表而 prompt 未跟 ⇒ 红（手抄词表漂移的门禁形态）。
func TestDefensePromptEnumVocabPinned(t *testing.T) {
	for _, v := range protocol.AllScopes() {
		if !strings.Contains(defensePrompt, v) {
			t.Errorf("防线段缺 scope 词表值 %q（内核词表扩张后 prompt 未跟）", v)
		}
	}
	for _, v := range protocol.AllDecisions() {
		if !strings.Contains(defensePrompt, v) {
			t.Errorf("防线段缺 decision 词表值 %q（内核词表扩张后 prompt 未跟）", v)
		}
	}
	// 「省略字段」出路必须显式给出：否则小模型在没有合适取值时会编一个。
	if !strings.Contains(defensePrompt, "省略整字段") {
		t.Error("防线段缺「枚举字段不确定时省略整字段」纪律")
	}
	// request_type 是提审必填字段（批次六百三十五实弹 sess-1120-vc2ezmxx）：
	// 报告缺它 + requires_approval=true ⇒ 审批 Submit 400「case_id/request_type 不能为空」
	// ⇒ 整轮 failed。故词表 + 必填例外必须对模型可见。
	if !strings.Contains(defensePrompt, "request_type 限 diagnosis|tune|plan") {
		t.Error("防线段缺 request_type 词表（diagnosis|tune|plan）")
	}
	if !strings.Contains(defensePrompt, "requires_approval=true 时**必填**") {
		t.Error("防线段缺「request_type 在 requires_approval=true 时必填」例外声明")
	}
	if !strings.Contains(defensePrompt, "除 request_type 外") && !strings.Contains(defensePrompt, "除上述两处条件必填外") {
		t.Error("防线段「省略整字段」未排除条件必填字段——两处纪律自相矛盾")
	}
	// 同族第二形态（同批实弹 sess-1120-8v6zuwsf）：approval_subject 专家给出可执行动作
	// 却漏 decision ⇒ schema 白名单拦在提审之前。条件必填必须对模型可见。
	if !strings.Contains(defensePrompt, "requires_approval=true 时**必须显式 pending_approval**") {
		t.Error("防线段缺「requires_approval=true 时 decision 必须显式 pending_approval」")
	}
	// steps 执行契约（批739 实弹 sess-1201-jsqt7xau）：评估类建议曾被教进 recommendation.steps
	// ⇒ kernel steps 契约判 critical ⇒ 实质成立的评估结论被降级占位整份替换（批727
	// 「报告空壳」病相根因）。契约必须对模型可见——防线段若失此句，漂移当场红。
	if !strings.Contains(defensePrompt, "recommendation.steps 仅收可执行 shell 命令") {
		t.Error("防线段缺 steps 执行契约（仅收可执行命令，说明性内容放 conclusion/needs_followup）")
	}
	// impact 形态漂移（2026-12-21 43 实弹 sess-1221-kxj85asa）：模型把顶层 impact_scopes
	// 嵌进 impact={"impact_scopes":[...]} ⇒ Impact 是 string 字段，整份 ErrNotReport。
	// 容错归一在 report_shape.go；源头提示词也必须声明两字段类型，降低同形复发。
	if !strings.Contains(defensePrompt, "impact/rollback 是字符串字段") ||
		!strings.Contains(defensePrompt, "impact_scopes 是顶层字符串数组") {
		t.Error("防线段缺 impact/impact_scopes 类型声明（防嵌套对象漂移）")
	}
}

// TestRetryFeedbackCarriesEnumVocab 重试回喂必须带词表合法值——只回喂「不在白名单」
// 不回喂合法值时，43 实弹形态（重试仍拒）会复现。
func TestRetryFeedbackCarriesEnumVocab(t *testing.T) {
	def := &agents.AgentDef{Slug: "test/agent"}
	// 首跑：decision/scope 双词表外（43 实弹形态）；重跑：回喂后模型自纠为合法形态。
	bad := `{"agent_name":"a","domain":"d","conclusion":"c","confidence":"high","decision":"只读回答，不产生变更方案","scope":"in_scope"}`
	good := `{"agent_name":"a","domain":"d","conclusion":"c","confidence":"high","scope":"in"}`
	var queries []string
	calls := 0
	run := func(q string) (string, error) {
		calls++
		queries = append(queries, q)
		if calls == 1 {
			return bad, nil
		}
		return good, nil
	}
	var tracker agentrun.SideEffectTracker
	r := &Runner{}
	req := RunRequest{}
	rep, err := r.runWithProtocolRetry(&tracker, def, run, "q", req, nil)
	if err != nil || rep == nil {
		t.Fatalf("重试后应成功: %v", err)
	}
	if len(queries) != 2 {
		t.Fatalf("应恰好两次调用，实际 %d", len(queries))
	}
	// 回喂面必须含 scope 与 decision 的**全部**合法值（读词表单源断言）。
	for _, v := range protocol.AllScopes() {
		if !strings.Contains(queries[1], v) {
			t.Errorf("重试回喂缺 scope 词表值 %q: %q", v, queries[1])
		}
	}
	for _, v := range protocol.AllDecisions() {
		if !strings.Contains(queries[1], v) {
			t.Errorf("重试回喂缺 decision 词表值 %q: %q", v, queries[1])
		}
	}
	if !strings.Contains(queries[1], "省略该字段") {
		t.Errorf("重试回喂缺「省略该字段」出路: %q", queries[1])
	}
}

// 空正文重试回喂（2026-12-22 43 实弹 zentao-defect-audit n2/n3）：模型思考吃满输出
// 上限被截断 → 正文为空 → ErrNotReport；通用反馈不点破截断，重试照旧被截断。回喂
// 必须明说「上次输出为空/输出长度上限/直接输出最终报告 JSON」。
func TestRetryFeedbackEmptyOutputMentionsLengthTruncation(t *testing.T) {
	def := &agents.AgentDef{Slug: "test/agent"}
	good := `{"agent_name":"a","domain":"d","conclusion":"c","confidence":"high"}`
	var queries []string
	calls := 0
	run := func(q string) (string, error) {
		calls++
		queries = append(queries, q)
		if calls == 1 {
			return "   \n\n  ", nil
		}
		return good, nil
	}
	var tracker agentrun.SideEffectTracker
	r := &Runner{}
	rep, err := r.runWithProtocolRetry(&tracker, def, run, "q", RunRequest{}, nil)
	if err != nil || rep == nil {
		t.Fatalf("空正文重试后应成功: %v", err)
	}
	if len(queries) != 2 {
		t.Fatalf("应恰好两次调用，实际 %d", len(queries))
	}
	for _, want := range []string{"上次输出为空", "输出长度上限", "直接输出最终统一报告", "scope 限 in|out"} {
		if !strings.Contains(queries[1], want) {
			t.Errorf("空正文重试回喂缺 %q: %q", want, queries[1])
		}
	}
}
