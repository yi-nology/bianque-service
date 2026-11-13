package scheduler_test

// P5 概念自答流级形态档断言（批次二百一十七追加一）：概念题→contract.TargetSelf→Search 未配置
// 走 guidanceReport 降级路径——终报应落 answer 档直答大纲，不再是诊断大纲空壳。

import (
	"context"
	"strings"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

func TestP5GuidanceFlowAnswerProfile(t *testing.T) {
	f := newFixture(t, time.Minute)
	sess := newSession(t, f, "什么是TCP协议")
	status, err := f.sched.HandleTask(context.Background(), sess)
	if err != nil {
		t.Fatalf("HandleTask: %v", err)
	}
	if status != model.SessionSucceeded {
		t.Fatalf("P5 自答应 succeeded 收口: %s", status)
	}
	row, err := repo.GetSession(context.Background(), f.db, sess.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(row.FinalReport, "**结论**：") ||
		strings.Contains(row.FinalReport, "**现象**") ||
		strings.Contains(row.FinalReport, "未决项与置信度") {
		t.Fatalf("P5 引导终报应走直答大纲: %q", row.FinalReport)
	}
	if !strings.Contains(row.FinalReportJSON, `"profile":"answer"`) {
		t.Fatalf("FinalReportJSON 应落 answer 档: %q", row.FinalReportJSON)
	}
}
