package scheduler_test

// 通用评估流（批次一百八十三，双轨对话决策·通用轨）：路由改派判定 + HandleTask 级
// 三棱镜勘探流集成。确定性模式（无 LLM）可重放；评估构式改派不得劫持既有确定性路由
// （处置词/域词/方案词恒优先）。

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

func TestGeneralistRoutingDeterministic(t *testing.T) {
	r := testRouter(t)
	cases := []struct {
		name  string
		input string
		want  string
	}{
		{"强构式·灰区咨询（用户实弹句原型）", "能不能通过自然语言对话让系统帮我配置gitlab智能体的账号凭证", "platform/generalist"},
		{"强构式·可行性评估", "评估一下把现有日志系统迁移到 ClickHouse 的可行性", "platform/generalist"},
		{"强构式·办法征询", "服务器证书快过期了，有没有办法自动轮换", "platform/generalist"},
		{"处置意图优先于评估构式", "能不能帮我kill掉占用内存最高的进程", "workflow/fault-diagnosis"},
		{"域词优先于评估构式", "磁盘满了怎么清理", "specialists/io-analysis"},
	}
	for _, c := range cases {
		dec := r.Classify(context.Background(), c.input)
		if dec.Target != c.want {
			t.Errorf("%s: target=%s 期望 %s（source=%s reason=%s）", c.name, dec.Target, c.want, dec.Source, dec.Reason)
		}
	}
}

func TestGeneralistRoutingCarriesTaskSlot(t *testing.T) {
	r := testRouter(t)
	dec := r.Classify(context.Background(), "看看有没有办法把 gitlab 的访问凭证配置到平台里")
	if dec.Target != "platform/generalist" {
		t.Fatalf("target=%s 期望 platform/contract.Generalist（reason=%s）", dec.Target, dec.Reason)
	}
	ts := dec.Slots["task_nature"]
	if ts.Value != "assess" || ts.Source != "keyword" || ts.Evidence == "" {
		t.Fatalf("task_nature 槽位不符: %+v", ts)
	}
	// 决策树留痕：改派必须以 dispatch 节点显形（路由台账可复盘）
	found := false
	for _, n := range dec.Trace {
		if n.Layer == "dispatch" && n.Winner && n.Target == "platform/generalist" {
			found = true
		}
	}
	if !found {
		t.Fatalf("决策树缺改派节点: %+v", dec.Trace)
	}
}

func TestGeneralistFlowEndToEnd(t *testing.T) {
	f := newFixture(t, time.Minute)
	sess := newSession(t, f, "看看有没有办法把 gitlab 的访问凭证配置到平台里")
	status, err := f.sched.HandleTask(context.Background(), sess)
	if err != nil {
		t.Fatalf("HandleTask: %v", err)
	}
	if status != model.SessionSucceeded {
		t.Fatalf("评估流应 succeeded 收口: %s", status)
	}
	p := lastIntentEvent(t, f.db, sess.SessionID)
	if !strings.Contains(p, "platform/generalist") {
		t.Fatalf("意图事件应指向通用顾问: %s", p)
	}
	if !strings.Contains(p, `"task_nature"`) {
		t.Fatalf("意图事件应携带任务性质槽位: %s", p)
	}
	steps, err := repo.ListStepsBySession(context.Background(), f.db, sess.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	depth1, depth2 := 0, 0
	for _, st := range steps {
		switch st.Depth {
		case 1:
			depth1++
		case 2:
			depth2++
		}
	}
	if depth1 != 1 {
		t.Fatalf("评估流应有 1 个顶层环节: %d", depth1)
	}
	// 三棱镜勘探 + 综合 = 4 个子环节
	if depth2 != 4 {
		t.Fatalf("评估流应有 4 个子环节（3 勘探+1 综合）: %d", depth2)
	}
	// 环节语义标签（批次一百八十四）：step_started 随载荷下发，前端子任务卡副标题数据源
	var evs []model.Event
	if err := f.db.Where("session_id = ? AND type = ?", sess.SessionID, "step_started").
		Order("id ASC").Find(&evs).Error; err != nil {
		t.Fatal(err)
	}
	labels := map[string]bool{}
	for _, e := range evs {
		var payload struct {
			Label string `json:"label"`
		}
		if json.Unmarshal(e.Payload, &payload) == nil && payload.Label != "" {
			labels[payload.Label] = true
		}
	}
	for _, want := range []string{"评估流", "勘探·站内", "勘探·外部", "勘探·方案", "综合评估"} {
		if !labels[want] {
			t.Fatalf("step_started 缺标签 %q（实收 %v）", want, labels)
		}
	}
	row, err := repo.GetSession(context.Background(), f.db, sess.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(row.FinalReport) == "" {
		t.Fatal("评估流应产出终报")
	}
	// 直答大纲（批次二百一十七）：通用轨终报落 answer 档——结论先行，诊断空壳段
	// （现象/未决项与置信度）不出现；profile 随 FinalReportJSON 落库，受众投影
	// （view=summary 重渲染）据此自动按档分支。
	if !strings.Contains(row.FinalReport, "**结论**：") ||
		strings.Contains(row.FinalReport, "**现象**") ||
		strings.Contains(row.FinalReport, "未决项与置信度") {
		t.Fatalf("通用轨终报应走直答大纲: %q", row.FinalReport)
	}
	if !strings.Contains(row.FinalReportJSON, `"profile":"answer"`) {
		t.Fatalf("FinalReportJSON 应落 answer 档: %q", row.FinalReportJSON)
	}
}

// TestGeneralistFollowupConverges 追问收敛（批次二百）：跨轮追问不再重跑三棱镜——
// 同会话第二轮只加 1 个顶层环节+1 个单环节（追问直答），成本面从 4 次 LLM 环节收敛
// 到 1 次（215 实弹：追问重跑扇出一轮 10 分钟+，单环节分钟级）。
func TestGeneralistFollowupConverges(t *testing.T) {
	f := newFixture(t, time.Minute)
	sess := newSession(t, f, "看看有没有办法把 gitlab 的访问凭证配置到平台里")
	if _, err := f.sched.HandleTask(context.Background(), sess); err != nil {
		t.Fatalf("首轮 HandleTask: %v", err)
	}
	mustAdmit(t, f.db, sess.SessionID, "那第一步应该做什么？给我一个分阶段的路径")
	// 重开会话（service 层 InjectInput 的重开语义在直调测试里手动等价：succeeded→created，
	// HandleTask 认领条件是 created 状态）。
	if _, err := repo.UpdateSessionStatus(context.Background(), f.db, sess.SessionID, model.SessionSucceeded, model.SessionCreated); err != nil {
		t.Fatal(err)
	}
	sess2, err := repo.GetSession(context.Background(), f.db, sess.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	status, err := f.sched.HandleTask(context.Background(), sess2)
	if err != nil {
		t.Fatalf("追问轮 HandleTask: %v", err)
	}
	if status != model.SessionSucceeded {
		t.Fatalf("追问轮应 succeeded: %s", status)
	}
	steps, err := repo.ListStepsBySession(context.Background(), f.db, sess.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 1+4+2 {
		t.Fatalf("追问轮应只加 2 个环节（顶层+追问直答），实有 %d", len(steps))
	}
	// 收敛标签显形（事件流跨轮混装，环节总数 7 已证未重跑扇出）
	var evs []model.Event
	if err := f.db.Where("session_id = ? AND type = ?", sess.SessionID, "step_started").
		Order("id ASC").Find(&evs).Error; err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, e := range evs {
		var payload struct {
			Label string `json:"label"`
		}
		if json.Unmarshal(e.Payload, &payload) == nil {
			seen[payload.Label] = true
		}
	}
	if !seen["顾问追问"] || !seen["追问直答"] {
		t.Fatalf("追问轮缺收敛标签（实收 %v）", seen)
	}
}
