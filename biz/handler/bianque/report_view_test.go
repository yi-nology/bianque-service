package bianque

// applyReportView 回归（批次一百四十三）：summary 分档渲染/无投影回退/损坏投影回退。

import (
	"strings"
	"testing"

	session "git.enjoye.top/enjoydream/bianque/biz/model/session"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func TestApplyReportView(t *testing.T) {
	sess := &model.Session{
		FinalReport:     "## 完整档",
		FinalReportJSON: `{"agent_name":"workflow/fault-diagnosis","domain":"故障诊断","conclusion":"内存泄漏","confidence":"medium","evidence":[{"tool":"free","interpretation":"i","snippet":"pid 1"},{"tool":"ps","interpretation":"i2"}],"risk":"r"}`,
	}
	view := &session.SessionView{FinalReport: sess.FinalReport}

	applyReportView(view, sess, "summary")
	for _, want := range []string{"证据要点", "2 条"} {
		if !strings.Contains(view.FinalReport, want) {
			t.Fatalf("摘要档缺 %q: %q", want, view.FinalReport)
		}
	}
	if strings.Contains(view.FinalReport, "关键行") {
		t.Fatalf("摘要档不应含证据明细: %q", view.FinalReport)
	}

	// 非 summary：零改动。
	keep := &session.SessionView{FinalReport: sess.FinalReport}
	applyReportView(keep, sess, "")
	if keep.FinalReport != sess.FinalReport {
		t.Fatalf("非 summary 应零改动: %q", keep.FinalReport)
	}

	// 无投影（文案轮）：保持完整档。
	textOnly := &model.Session{FinalReport: "## 会话已取消"}
	fallback := &session.SessionView{FinalReport: textOnly.FinalReport}
	applyReportView(fallback, textOnly, "summary")
	if fallback.FinalReport != "## 会话已取消" {
		t.Fatalf("无投影应回退完整档: %q", fallback.FinalReport)
	}

	// 投影损坏：保持完整档不炸面。
	broken := &model.Session{FinalReport: "## 完整档", FinalReportJSON: `{not-json`}
	brokenView := &session.SessionView{FinalReport: broken.FinalReport}
	applyReportView(brokenView, broken, "summary")
	if brokenView.FinalReport != "## 完整档" {
		t.Fatalf("损坏投影应回退完整档: %q", brokenView.FinalReport)
	}
}
