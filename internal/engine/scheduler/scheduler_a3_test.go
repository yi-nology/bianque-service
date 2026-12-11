package scheduler_test

// A3 驳回修订闭环：方案 V1 被驳回 → 修订 V2（不同 plan_hash）→ 批准 → 执行成功。

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/llm"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func planJSON(id string, step string) string {
	return `{"agent_name":"自愈方案Agent","domain":"自愈方案","symptom":"检测对象：test-target。kill。",` +
		`"conclusion":"需终止异常进程（pid=` + id + `）",` +
		`"recommendation":{"action":"kill_and_restart","steps":["` + step + `"],"requires_execution":true,"requires_approval":true},` +
		`"request_type":"kill","risk":"短时中断","rollback":"重启恢复","rollback_steps":["restart"],` +
		`"confidence":"medium","summary":"方案` + id + `","decision":"pending_approval","scope":"in"}`
}

func TestA3ReviseFlow(t *testing.T) {
	// TTL 5min + 两阶段批准窗口 80s（800×100ms）：满载 -race 下链路到首个审批步
	// 可达数十秒，原 60s TTL/6s 窗口会先于批准过期（2026-12-11 全量 race 门禁实弹：
	// 隔离复跑 3s PASS、满载 92s 超时红——本测试验修订流程不验 TTL，TTL 语义归 A4）。
	f := newFixture(t, 5*time.Minute)

	// 动态 mock：自愈方案类调用按计数返回 V1/V2（不同步骤→不同 plan_hash）；其余返回只读报告。
	mock := llm.NewMockChatModel()
	var planCalls int32
	mock.Reply = func(last string) string {
		if strings.Contains(last, "自愈方案") {
			n := atomic.AddInt32(&planCalls, 1)
			if n == 1 {
				return planJSON("111", "kill -9 111")
			}
			return planJSON("222", "kill -9 222 && systemctl restart app")
		}
		return llm.MockReplyText()
	}
	f.sched = f.newSchedWithMock(t, mock)

	sess := newSession(t, f, "需要 kill 占内存进程X，给修复方案")

	// 两阶段审批者：第 1 个审批单驳回，第 2 个批准。
	var rejected int32
	go func() {
		for i := 0; i < 800; i++ {
			var as []model.Approval
			f.db.Where("case_id = ? AND status = ?", sess.CaseID, "pending").Order("id").Find(&as)
			for _, a := range as {
				if atomic.LoadInt32(&rejected) == 0 {
					if atomic.AddInt32(&rejected, 1) == 1 {
						_, _ = f.gate.Decide(context.Background(), a.ApprovalID, "rejected", "tester", "证据不足，先补进程级证据", "", nil)
					}
				} else {
					_, _ = f.gate.Decide(context.Background(), a.ApprovalID, "approved", "tester", "修订后同意", "", nil)
					return
				}
			}
			time.Sleep(100 * time.Millisecond)
		}
	}()

	status, err := f.sched.HandleTask(context.Background(), sess)
	if err != nil || status != "succeeded" {
		for _, s := range func() []model.CaseStep {
			var out []model.CaseStep
			f.db.Where("session_id = ?", sess.SessionID).Order("id").Find(&out)
			return out
		}() {
			t.Logf("DEBUG step %s [%s] %s", s.AgentSlug, s.Status, s.Error)
		}
		for _, e := range func() []model.Event {
			var out []model.Event
			f.db.Where("session_id = ?", sess.SessionID).Order("id").Find(&out)
			return out
		}() {
			t.Logf("DEBUG event %s %s", e.Type, string(e.Payload))
		}
		var as []model.Approval
		f.db.Where("case_id = ?", sess.CaseID).Order("id").Find(&as)
		for _, a := range as {
			t.Logf("DEBUG approval %s [%s] hash=%s", a.ApprovalID, a.Status, a.PlanHash[:12])
		}
		t.Fatalf("期望修订后 succeeded, got %s err=%v", status, err)
	}

	var approvals []model.Approval
	f.db.Where("case_id = ?", sess.CaseID).Order("id").Find(&approvals)
	if len(approvals) != 2 {
		t.Fatalf("期望两次审批（驳回+批准）, got %d", len(approvals))
	}
	if approvals[0].Status != "rejected" || approvals[1].Status != "approved" {
		t.Fatalf("审批序列异常: %s → %s", approvals[0].Status, approvals[1].Status)
	}
	if approvals[0].PlanHash == approvals[1].PlanHash {
		t.Fatal("修订方案与原方案 plan_hash 相同——原样重提未被拦截")
	}
	var exec model.CaseStep
	f.db.Where("session_id = ? AND agent_slug = ?", sess.SessionID, "workflow/heal-execute").First(&exec)
	if exec.Status != "succeeded" {
		t.Fatalf("执行环节状态 %s", exec.Status)
	}
}
