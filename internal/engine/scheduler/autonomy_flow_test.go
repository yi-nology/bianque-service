package scheduler_test

// 自主压缩交互/记忆先读 HandleTask 级集成测试（批次一百六十一，对标 ZCode「自主运行
// 压缩交互环节」）：机器身份会话首轮反问改自动消解/跳过，人类会话照常反问（差分回归）。

import (
	"context"
	"strings"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// autoSess 机器身份告警会话夹具（alerts:webhook 首轮=自主轮）。
func autoSess(t *testing.T, f fixture, id, creator, host string) *model.Session {
	t.Helper()
	sess := &model.Session{SessionID: id, CaseID: "0161-autonomy", Entry: "incident",
		Host: host, Status: "created", Creator: creator}
	if err := f.db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	return sess
}

// runTurn 补输入并跑一轮编排，返回终态与会话行。
func runTurn(t *testing.T, f fixture, sess *model.Session, input string) (string, *model.Session) {
	t.Helper()
	mustAdmit(t, f.db, sess.SessionID, input)
	status, err := f.sched.HandleTask(context.Background(), sess)
	if err != nil {
		t.Fatalf("HandleTask: %v", err)
	}
	row, err := repo.GetSession(context.Background(), f.db, sess.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	return status, row
}

func TestAutonomyMachineDisambigAutoResolve(t *testing.T) {
	f := newFixture(t, time.Minute)
	status, row := runTurn(t, f,
		autoSess(t, f, "auto-audit-"+randHex(4), "alerts:webhook", "web-01"),
		"服务器出现审计告警")
	if status != model.SessionSucceeded {
		t.Fatalf("自主轮应消解直派完成: %s", status)
	}
	if row.PendingClarify != "" || row.PendingQuestion != "" {
		t.Fatalf("机器会话不应留澄清挂起/待确认卡: %q %q", row.PendingClarify, row.PendingQuestion)
	}
	p := lastIntentEvent(t, f.db, row.SessionID)
	for _, want := range []string{`"autonomy":"clarify_auto"`, "specialists/security-assistant", "自主入口压缩反问"} {
		if !strings.Contains(p, want) {
			t.Fatalf("意图事件缺 %q: %s", want, p)
		}
	}
}

func TestAutonomyHumanDisambigStillAsks(t *testing.T) {
	// 差分回归：同一输入人类会话照常反问（无 autonomy 标记、挂起与待确认卡照写）。
	f := newFixture(t, time.Minute)
	status, row := runTurn(t, f,
		autoSess(t, f, "human-audit-"+randHex(4), "zhangyi", "web-01"),
		"服务器出现审计告警")
	if status != model.SessionSucceeded {
		t.Fatalf("反问轮应引导话术收口: %s", status)
	}
	if ps := scheduler.ParsePendingState(row.PendingClarify); ps.Kind != "disambig" || ps.Word != "审计" || row.PendingQuestion == "" {
		t.Fatalf("人类会话应保留消歧反问: %q %q", row.PendingClarify, row.PendingQuestion)
	}
	p := lastIntentEvent(t, f.db, row.SessionID)
	if strings.Contains(p, "autonomy") {
		t.Fatalf("人类会话不应带自主标记: %s", p)
	}
	if !strings.Contains(p, `"question"`) {
		t.Fatalf("人类会话应含反问话术: %s", p)
	}
}

func TestAutonomyIMPlaneStillAsks(t *testing.T) {
	// IM 通道豁免（追加批）：im: 前缀属机器身份，但 IM 会话首轮输入是真人首问
	//（批次八十二/一百四十六入站平面=用户消息建会话），人在线等回复——照常反问。
	f := newFixture(t, time.Minute)
	status, row := runTurn(t, f,
		autoSess(t, f, "im-audit-"+randHex(4), "im:wecom-app", "web-03"),
		"服务器出现审计告警")
	if status != model.SessionSucceeded {
		t.Fatalf("反问轮应引导话术收口: %s", status)
	}
	if ps := scheduler.ParsePendingState(row.PendingClarify); ps.Kind != "disambig" || ps.Word != "审计" || row.PendingQuestion == "" {
		t.Fatalf("IM 会话首问应保留消歧反问: %q %q", row.PendingClarify, row.PendingQuestion)
	}
	p := lastIntentEvent(t, f.db, row.SessionID)
	if strings.Contains(p, "autonomy") {
		t.Fatalf("IM 会话不应带自主标记: %s", p)
	}
}

func TestAutonomyMachineTermClarifySkipped(t *testing.T) {
	// 「负载…执行修复」人类会话走标准化反问（TestTermClarifyRoundTrip 已证）；机器
	// 会话首轮跳过反问——硬规则故障链照常直派，仅带 term_skipped 标记。
	f := newFixture(t, time.Minute)
	status, row := runTurn(t, f,
		autoSess(t, f, "auto-load-"+randHex(4), "automation:3", "web-02"),
		"服务器负载很高，帮我执行修复")
	if status != model.SessionSucceeded {
		t.Fatalf("自主轮应直派故障链完成: %s", status)
	}
	if row.PendingClarify != "" {
		t.Fatalf("机器会话不应留标准化反问挂起: %q", row.PendingClarify)
	}
	p := lastIntentEvent(t, f.db, row.SessionID)
	for _, want := range []string{`"autonomy":"term_skipped"`, "workflow/fault-diagnosis"} {
		if !strings.Contains(p, want) {
			t.Fatalf("意图事件缺 %q: %s", want, p)
		}
	}
}

func TestMemoryHintFaceIntegration(t *testing.T) {
	f := newFixture(t, time.Minute)
	d := f.sched.Deps()
	d.MemoryHint = true
	f.sched.Swap(d)
	host := "web-09"
	for _, slug := range []string{"workflow/log-analysis", "workflow/log-analysis"} {
		if err := f.db.Create(&model.Session{SessionID: "pre-" + randHex(6),
			CaseID: "0161-mem", Host: host, Status: model.SessionSucceeded, PinnedExpert: slug,
			FinalReport: "历史诊断结论"}).Error; err != nil {
			t.Fatal(err)
		}
	}
	status, row := runTurn(t, f,
		autoSess(t, f, "mem-hint-"+randHex(4), "alerts:webhook", host),
		"什么是TCP协议")
	if status != model.SessionSucceeded {
		t.Fatalf("记忆先读轮应完成: %s", status)
	}
	p := lastIntentEvent(t, f.db, row.SessionID)
	for _, want := range []string{`"autonomy":"memory_hint"`, `"source":"memory_hint"`, "workflow/log-analysis", "记忆先读"} {
		if !strings.Contains(p, want) {
			t.Fatalf("意图事件缺 %q: %s", want, p)
		}
	}
}

func TestMemoryHintDisabledByDefault(t *testing.T) {
	// 总闸缺省关：同型场景（机器首轮+self）不接管，保持概念引导语义。
	f := newFixture(t, time.Minute)
	host := "web-10"
	if err := f.db.Create(&model.Session{SessionID: "pre-off-" + randHex(3),
		CaseID: "0161-mem", Host: host, Status: model.SessionSucceeded,
		PinnedExpert: "workflow/log-analysis"}).Error; err != nil {
		t.Fatal(err)
	}
	status, row := runTurn(t, f,
		autoSess(t, f, "mem-off-"+randHex(4), "alerts:webhook", host),
		"什么是TCP协议")
	if status != model.SessionSucceeded {
		t.Fatalf("应照常完成: %s", status)
	}
	p := lastIntentEvent(t, f.db, row.SessionID)
	if strings.Contains(p, "memory_hint") {
		t.Fatalf("总闸关闭不应接管: %s", p)
	}
	if !strings.Contains(p, `"target":"self"`) {
		t.Fatalf("关闸时应保持概念自答: %s", p)
	}
}
