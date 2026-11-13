package scheduler_test

import (
	"context"
	"strings"

	"sync"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/llm"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// 输入标准化层·会话流测试（spec 2026-09-14-input-standardization §5/§7）：
// 反问挂起（@term: 前缀，携带原决策点）→ 序数/选项词消解回填+恢复原路由 →
// @done: 同词命中期间持续抑制、不再命中即解除 → 逃生选项。
// 正例输入经硬规则（执行）落故障链前被 maybeTermClarify 拦为反问，全程不触审批面。

func lastIntentEvent(t *testing.T, db *gorm.DB, sessionID string) string {
	t.Helper()
	var ev model.Event
	if err := db.Where("session_id = ? AND type = ?", sessionID, "intent_routed").
		Order("id DESC").First(&ev).Error; err != nil {
		t.Fatalf("intent_routed 事件缺失: %v", err)
	}
	return string(ev.Payload)
}

func TestTermClarifyRoundTrip(t *testing.T) {
	f := newFixture(t, time.Minute)
	sess := &model.Session{SessionID: "sess-term1-" + randHex(4), CaseID: "0914-std1",
		Entry: "incident", Host: "localhost", Status: "created"}
	if err := f.db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}

	// 轮 1：负载（vague）+ 执行（硬规则→故障链）→ 反问拦截。
	mustAdmit(t, f.db, sess.SessionID, "服务器负载很高，帮我执行修复")
	if status, err := f.sched.HandleTask(context.Background(), sess); err != nil || status != "succeeded" {
		t.Fatalf("反问轮应成功: %s %v", status, err)
	}
	var after1 model.Session
	if err := f.db.Where("session_id = ?", sess.SessionID).First(&after1).Error; err != nil {
		t.Fatal(err)
	}
	// 挂起态携带被中断的原决策点（word|origTarget|wantPlan）——消解轮据此恢复故障链。
	ps1 := scheduler.ParsePendingState(after1.PendingClarify)
	if ps1.Kind != "term" || ps1.Word != "负载" || ps1.Orig != "workflow/fault-diagnosis" {
		t.Fatalf("应挂起标准化反问标记（含原决策点）, got %q", after1.PendingClarify)
	}
	p := lastIntentEvent(t, f.db, sess.SessionID)
	for _, want := range []string{"负载高具体指哪类资源紧张", "不清楚，全面查", "standard_symptom", "system_load"} {
		if !strings.Contains(p, want) {
			t.Fatalf("反问事件缺 %q: %s", want, p)
		}
	}

	// 轮 2：序数回答「第一个」→ 回填 CPU 细分，挂起转 @done。
	if err := f.db.Model(&model.Session{}).Where("session_id = ?", sess.SessionID).
		Update("status", "created").Error; err != nil {
		t.Fatal(err)
	}
	row, _ := repo.GetSession(context.Background(), f.db, sess.SessionID)
	mustAdmit(t, f.db, row.SessionID, "第一个")
	if status, err := f.sched.HandleTask(context.Background(), row); err != nil || status != "succeeded" {
		t.Fatalf("消解轮应成功: %s %v", status, err)
	}
	var after2 model.Session
	if err := f.db.Where("session_id = ?", sess.SessionID).First(&after2).Error; err != nil {
		t.Fatal(err)
	}
	if ps2 := scheduler.ParsePendingState(after2.PendingClarify); ps2.Kind != "done" || ps2.Word != "负载" {
		t.Fatalf("消解后应转 @done 抑制标记, got %q", after2.PendingClarify)
	}
	p = lastIntentEvent(t, f.db, sess.SessionID)
	if !strings.Contains(p, `"value":"system_load:CPU"`) || !strings.Contains(p, `"source":"clarify"`) {
		t.Fatalf("消解轮应回填细分槽位: %s", p)
	}
	// 原决策点恢复：裸回答「第一个」分类不出路由词，故障链目标必须由挂起态带回
	//（回归：曾落 P6 概念自答，反问反而中断了它想补齐的决策）。
	if !strings.Contains(p, `"target":"workflow/fault-diagnosis"`) || !strings.Contains(p, "恢复原路由") {
		t.Fatalf("消解轮应恢复故障链决策点: %s", p)
	}

	// 轮 3：@done 消费清空 + 同词抑制（负载+执行 重新满足决策点但不二次反问）。
	if err := f.db.Model(&model.Session{}).Where("session_id = ?", sess.SessionID).
		Update("status", "created").Error; err != nil {
		t.Fatal(err)
	}
	row, _ = repo.GetSession(context.Background(), f.db, sess.SessionID)
	// 抑制轮：输入仍命中同词条 → 反问不触发且抑制持续（一次性清空会让隔轮追问陷入
	// 奇偶循环）；后续链路（mock）失败也不影响本断言——只看 pending。
	mustAdmit(t, f.db, row.SessionID, "负载还是高，帮我执行修复")
	_, _ = f.sched.HandleTask(context.Background(), row)
	var after3 model.Session
	if err := f.db.Where("session_id = ?", sess.SessionID).First(&after3).Error; err != nil {
		t.Fatal(err)
	}
	if ps3 := scheduler.ParsePendingState(after3.PendingClarify); ps3.Kind != "done" || ps3.Word != "负载" {
		t.Fatalf("同词命中期间抑制应持续, pending=%q", after3.PendingClarify)
	}
	// 解除轮：输入不再命中被抑制词条（换话题）→ 挂起清空，恢复正常反问资格。
	if err := f.db.Model(&model.Session{}).Where("session_id = ?", sess.SessionID).
		Update("status", "created").Error; err != nil {
		t.Fatal(err)
	}
	row, _ = repo.GetSession(context.Background(), f.db, sess.SessionID)
	mustAdmit(t, f.db, row.SessionID, "今天天气怎么样")
	_, _ = f.sched.HandleTask(context.Background(), row)
	var after4 model.Session
	if err := f.db.Where("session_id = ?", sess.SessionID).First(&after4).Error; err != nil {
		t.Fatal(err)
	}
	if after4.PendingClarify != "" {
		t.Fatalf("不再命中应解除抑制, pending=%q", after4.PendingClarify)
	}
}

func TestTermClarifyFallbackEscape(t *testing.T) {
	f := newFixture(t, time.Minute)
	sess := &model.Session{SessionID: "sess-term2-" + randHex(4), CaseID: "0914-std2",
		Entry: "incident", Host: "localhost", Status: "created"}
	if err := f.db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	mustAdmit(t, f.db, sess.SessionID, "服务器负载很高，帮我执行修复")
	if status, err := f.sched.HandleTask(context.Background(), sess); err != nil || status != "succeeded" {
		t.Fatalf("反问轮应成功: %s %v", status, err)
	}
	if err := f.db.Model(&model.Session{}).Where("session_id = ?", sess.SessionID).
		Update("status", "created").Error; err != nil {
		t.Fatal(err)
	}
	row, _ := repo.GetSession(context.Background(), f.db, sess.SessionID)
	mustAdmit(t, f.db, row.SessionID, "不清楚，全面查")
	if status, err := f.sched.HandleTask(context.Background(), row); err != nil || status != "succeeded" {
		t.Fatalf("逃生轮应成功: %s %v", status, err)
	}
	var after model.Session
	if err := f.db.Where("session_id = ?", sess.SessionID).First(&after).Error; err != nil {
		t.Fatal(err)
	}
	if ps4 := scheduler.ParsePendingState(after.PendingClarify); ps4.Kind != "done" || ps4.Word != "负载" {
		t.Fatalf("逃生选项应转 @done, got %q", after.PendingClarify)
	}
	p := lastIntentEvent(t, f.db, sess.SessionID)
	if !strings.Contains(p, `"value":"system_load"`) || strings.Contains(p, `"value":"system_load:`) {
		t.Fatalf("逃生消解不应带细分: %s", p)
	}
}

func TestTermClarifyNegativeCases(t *testing.T) {
	f := newFixture(t, time.Minute)
	// 非 vague 词条 + 硬规则决策点：不反问（磁盘满确定性归一即可）。
	sess := &model.Session{SessionID: "sess-term3-" + randHex(4), CaseID: "0914-std3",
		Entry: "incident", Host: "localhost", Status: "created"}
	if err := f.db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	mustAdmit(t, f.db, sess.SessionID, "磁盘满了，帮我看看哪里的问题")
	if status, err := f.sched.HandleTask(context.Background(), sess); err != nil || status != "succeeded" {
		t.Fatalf("非 vague 轮应成功: %s %v", status, err)
	}
	var after model.Session
	if err := f.db.Where("session_id = ?", sess.SessionID).First(&after).Error; err != nil {
		t.Fatal(err)
	}
	if after.PendingClarify != "" {
		t.Fatalf("非 vague 不应反问, got %q", after.PendingClarify)
	}
	p := lastIntentEvent(t, f.db, sess.SessionID)
	if !strings.Contains(p, `"disk_space"`) {
		t.Fatalf("应带词表归一槽位: %s", p)
	}

	// vague 词条但无决策点（查询兜底 ask-ops，无方案意图）：不反问。
	sess2 := &model.Session{SessionID: "sess-term4-" + randHex(4), CaseID: "0914-std4",
		Entry: "incident", Host: "localhost", Status: "created"}
	if err := f.db.Create(sess2).Error; err != nil {
		t.Fatal(err)
	}
	mustAdmit(t, f.db, sess2.SessionID, "服务器负载很高帮我看看")
	if status, err := f.sched.HandleTask(context.Background(), sess2); err != nil || status != "succeeded" {
		t.Fatalf("查询轮应成功: %s %v", status, err)
	}
	var after2 model.Session
	if err := f.db.Where("session_id = ?", sess2.SessionID).First(&after2).Error; err != nil {
		t.Fatal(err)
	}
	if after2.PendingClarify != "" {
		t.Fatalf("无决策点不应反问, got %q", after2.PendingClarify)
	}
}

// flowInput 注入：归一槽位渲染的【症状标准化】段随编排输入到达专家 prompt。
func TestFlowInputStandardNoteInjection(t *testing.T) {
	f := newFixture(t, time.Minute)
	var mu sync.Mutex
	var prompts []string
	m := llm.NewMockChatModel()
	m.Reply = func(lastUser string) string {
		mu.Lock()
		prompts = append(prompts, lastUser)
		mu.Unlock()
		return llm.MockReplyText()
	}
	sched := f.newSchedWithMock(t, m)
	sess := &model.Session{SessionID: "sess-term5-" + randHex(4), CaseID: "0914-std5",
		Entry: "incident", Host: "localhost", Status: "created"}
	if err := f.db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	mustAdmit(t, f.db, sess.SessionID, "服务器磁盘满了，帮我看看哪里的问题")
	if status, err := sched.HandleTask(context.Background(), sess); err != nil || status != "succeeded" {
		t.Fatalf("编排应成功: %s %v", status, err)
	}
	mu.Lock()
	defer mu.Unlock()
	found := false
	for _, p := range prompts {
		if strings.Contains(p, "【症状标准化】") && strings.Contains(p, "维度: disk_space") && strings.Contains(p, "服务器磁盘满了") {
			found = true
		}
	}
	if !found {
		t.Fatalf("专家 prompt 应同时携带原始输入与标准化段, prompts=%d 条", len(prompts))
	}
}
