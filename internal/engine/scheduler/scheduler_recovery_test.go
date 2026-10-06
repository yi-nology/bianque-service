package scheduler_test

// 审批中断恢复测试（实弹缺口 2026-09-08）：approved 未核销 + 会话卡 waiting_approval → 恢复重入收敛。

import (
	"context"
	"strings"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

func recoveryFixture(t *testing.T, f fixture, tokenUsed bool) *model.Approval {
	t.Helper()
	now := time.Now()
	_ = now
	sess := &model.Session{SessionID: "sess-rec-" + randHex(4), CaseID: "0908-rec1",
		Entry: "incident", Host: "localhost", Status: "waiting_approval"}
	if err := f.db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	planStep := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID,
		AgentSlug: "workflow/heal-plan", StepType: "plan", Depth: 1, Status: "succeeded"}
	if err := f.db.Create(planStep).Error; err != nil {
		t.Fatal(err)
	}
	apStep := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID,
		ParentStepID: &planStep.ID, AgentSlug: "compliance/change-control",
		StepType: "approval", Depth: 1, Status: "waiting_approval"}
	if err := f.db.Create(apStep).Error; err != nil {
		t.Fatal(err)
	}
	plan := protocol.Report{
		AgentName: "自愈方案Agent", Domain: "自愈方案", Symptom: "检测对象：localhost。恢复测试。",
		Recommendation: &protocol.Rec{Action: protocol.ActionTune, Steps: protocol.StringList{"echo RECOVER-OK"},
			RequiresApproval: true, RequiresExecution: true},
		RequestType: "tune", Rollback: "无需回退", Confidence: protocol.ConfidenceHigh,
		Summary: "恢复测试方案", Decision: protocol.DecisionPending, Scope: "in",
	}
	// 走真实 Submit→Decide 产生搁浅单：decide_token_hash 由决策路径写入（与生产一致）。
	aid, err := f.gate.Submit(context.Background(), sess, apStep, &plan, 2, nil)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := f.gate.Decide(context.Background(), aid, "approved", "tester", "", ""); err != nil || !ok {
		t.Fatalf("批准失败: ok=%v err=%v", ok, err)
	}
	if tokenUsed {
		if err := f.db.Model(&model.Approval{}).Where("approval_id = ?", aid).
			Update("token_used_at", now).Error; err != nil {
			t.Fatal(err)
		}
	}
	// 回填决策时间到宽限期（30s）之外：模拟"中断已有一段时间"的搁浅单。
	if err := f.db.Model(&model.Approval{}).Where("approval_id = ?", aid).
		Update("decided_at", now.Add(-time.Minute)).Error; err != nil {
		t.Fatal(err)
	}
	a, err := f.gate.Get(context.Background(), aid)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// 恢复主线：approved 未核销 → 重入执行尾段 → 会话 succeeded + 执行/验证环节齐 + 补 decided 事件。
func TestRecoverApprovedResumesExecution(t *testing.T) {
	f := newFixture(t, time.Minute)
	a := recoveryFixture(t, f, false)

	if err := f.sched.RecoverApproved(context.Background()); err != nil {
		t.Fatal(err)
	}

	// 重入执行已并行化（resumeApproved 在独立 goroutine 跑完执行+验证尾段，不再阻塞
	// 恢复循环饿死其余搁浅会话）：RecoverApproved 返回只代表认领完成，收敛按最终一致轮询。
	var sess model.Session
	deadline := time.Now().Add(5 * time.Second)
	for {
		if err := f.db.Where("session_id = ?", a.SessionID).First(&sess).Error; err != nil {
			t.Fatal(err)
		}
		if sess.Status == "succeeded" || time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if sess.Status != "succeeded" {
		t.Fatalf("恢复后会话应 succeeded: %s（final=%q）", sess.Status, sess.FinalReport)
	}
	steps, err := repo.ListStepsBySession(context.Background(), f.db, a.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	kind := map[string]string{}
	for _, s := range steps {
		kind[s.AgentSlug] = s.Status
	}
	if kind["workflow/heal-execute"] != "succeeded" || kind["compliance/post-verify"] != "failed" {
		// 测试环境无 MCP 池 → 降级 dry-run：验证环节刻意落 failed（未真实执行=未验证，
		// Low 置信接 needs_review 链），执行环节本身成功。
		t.Fatalf("执行应成功、验证应 failed（dry-run 未真实执行）: %v", kind)
	}
	var evCount int64
	f.db.Model(&model.Event{}).Where("session_id = ? AND type = ?", a.SessionID, "approval_decided").Count(&evCount)
	if evCount == 0 {
		t.Fatal("恢复应补发 approval_decided 事件（审计连续）")
	}
}

// 恢复边界：token 已核销（执行中被打断）不自动重跑——会话保持 waiting_approval 留人工。
func TestRecoverApprovedSkipsConsumed(t *testing.T) {
	f := newFixture(t, time.Minute)
	a := recoveryFixture(t, f, true)

	if err := f.sched.RecoverApproved(context.Background()); err != nil {
		t.Fatal(err)
	}
	var sess model.Session
	if err := f.db.Where("session_id = ?", a.SessionID).First(&sess).Error; err != nil {
		t.Fatal(err)
	}
	if sess.Status != "waiting_approval" {
		t.Fatalf("token 已核销的会话不应自动重跑: %s", sess.Status)
	}
}

// 恢复边界：plan 模式批准后进程中断的窗口（批准已落库、状态未切换）——恢复路径必须
// 与活流程同语义：方案获批不执行（spec 2026-09-14-policy-modes-audit-gate §6）。回归：
// 恢复路径曾直接重入 executeAndVerify，「只出计划」承诺被一次重启击穿。
func TestRecoverApprovedPlanModeSkipsExecution(t *testing.T) {
	f := newFixture(t, time.Minute)
	a := recoveryFixture(t, f, false)
	if err := f.db.Model(&model.Session{}).Where("session_id = ?", a.SessionID).
		Update("policy_mode", "plan").Error; err != nil {
		t.Fatal(err)
	}

	if err := f.sched.RecoverApproved(context.Background()); err != nil {
		t.Fatal(err)
	}
	var sess model.Session
	deadline := time.Now().Add(5 * time.Second)
	for {
		if err := f.db.Where("session_id = ?", a.SessionID).First(&sess).Error; err != nil {
			t.Fatal(err)
		}
		if sess.Status == "succeeded" || time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if sess.Status != "succeeded" {
		t.Fatalf("plan 模式恢复应照常收尾 succeeded: %s", sess.Status)
	}
	steps, err := repo.ListStepsBySession(context.Background(), f.db, a.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range steps {
		if s.AgentSlug == "workflow/heal-execute" {
			t.Fatalf("plan 模式恢复不得执行: 发现 heal-execute 环节（%s）", s.Status)
		}
	}
	if !strings.Contains(sess.FinalReport, "【计划模式】") {
		t.Fatalf("终报应标注获批未执行: %q", sess.FinalReport)
	}
}

// 恢复边界：审批 expired 后编排进程死亡 → 会话按 deny by default 收敛 failed（不再永久搁浅）。
func TestRecoverApprovedExpiredConverges(t *testing.T) {
	f := newFixture(t, time.Minute)
	now := time.Now()
	sess := &model.Session{SessionID: "sess-rec-exp-" + randHex(4), CaseID: "0908-rec2",
		Entry: "incident", Host: "localhost", Status: "waiting_approval"}
	if err := f.db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	planStep := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID,
		AgentSlug: "workflow/heal-plan", StepType: "plan", Depth: 1, Status: "succeeded"}
	if err := f.db.Create(planStep).Error; err != nil {
		t.Fatal(err)
	}
	apStep := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID,
		ParentStepID: &planStep.ID, AgentSlug: "compliance/change-control",
		StepType: "approval", Depth: 1, Status: "waiting_approval"}
	if err := f.db.Create(apStep).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.db.Create(&model.Approval{ApprovalID: "appr-rec-exp-" + randHex(4),
		CaseID: sess.CaseID, SessionID: sess.SessionID, StepID: apStep.ID,
		PlanReport: []byte(`{}`), PlanHash: "x", RequestType: "tune", RiskLevel: 2,
		Status: "expired", ExpiresAt: now.Add(-time.Minute), CreatedAt: now.Add(-31 * time.Minute)}).Error; err != nil {
		t.Fatal(err)
	}

	if err := f.sched.RecoverApproved(context.Background()); err != nil {
		t.Fatal(err)
	}
	var after model.Session
	if err := f.db.Where("session_id = ?", sess.SessionID).First(&after).Error; err != nil {
		t.Fatal(err)
	}
	if after.Status != "failed" {
		t.Fatalf("过期搁浅会话应 deny by default 收敛 failed: %s", after.Status)
	}
}

// running 搁浅回收回归（实弹 2026-09-10）：MAX(created_at) 聚合以字符串返回，
// LastEventAt 直接 Scan *time.Time 报 unsupported Scan → 恢复循环永远 continue 跳过，
// 搁浅会话永不收敛（存量 2 小时+ 僵尸会话的根因）。
func TestRecoverInterruptedConvergesStalledSession(t *testing.T) {
	f := newFixture(t, 30*time.Second)
	sess := newSession(t, f, "内存OOM")
	if ok, err := repo.UpdateSessionStatus(context.Background(), f.db, sess.SessionID, "created", "running"); !ok || err != nil {
		t.Fatalf("迁移失败: %v %v", ok, err)
	}
	stale := model.Event{SessionID: sess.SessionID, CaseID: sess.CaseID, Type: "session_created",
		Level: "info", Payload: repo.MustPayload(map[string]any{"entry": "incident"}),
		CreatedAt: time.Now().Add(-15 * time.Minute)} // > recoverStall(10m)
	if err := f.db.Create(&stale).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.sched.RecoverInterrupted(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetSession(context.Background(), f.db, sess.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "failed" {
		t.Fatalf("搁浅会话应收敛 failed, got %s", got.Status)
	}
	if !strings.Contains(got.FinalReport, "编排中断") {
		t.Fatalf("失败报告应写明恢复路径: %s", got.FinalReport)
	}
}

// 跨副本死主回收：owner=他副本 的 running 会话，静默 <30m 不碰、>30m 收敛（两档阈值）。
func TestRecoverInterruptedDeadOwnerThreshold(t *testing.T) {
	f := newFixture(t, 30*time.Second)
	ctx := context.Background()
	// 给本副本一个身份（owner 判定用）
	deps := f.sched.Deps()
	deps.InstanceID = "replica-self"
	f.sched.Swap(deps)

	mk := func(id, owner string, silent time.Duration) {
		if err := f.db.Create(&model.Session{
			SessionID: id, CaseID: "dead-owner", Entry: "incident",
			Host: "localhost", Status: "running", Owner: owner,
		}).Error; err != nil {
			t.Fatal(err)
		}
		if err := f.db.Create(&model.Event{
			SessionID: id, CaseID: "dead-owner", Type: "session_created", Level: "info",
			Payload:   repo.MustPayload(map[string]any{"entry": "incident"}),
			CreatedAt: time.Now().Add(-silent),
		}).Error; err != nil {
			t.Fatal(err)
		}
	}
	// 静默 15m：本副本回收阈值内会收，他副本 30m 阈值内不收
	mk("sess-dead-fresh", "replica-other", 15*time.Minute)
	// 静默 35m：超过两档阈值，他副本死主也应收敛
	mk("sess-dead-stale", "replica-other", 35*time.Minute)

	if err := f.sched.RecoverInterrupted(ctx); err != nil {
		t.Fatal(err)
	}

	var fresh, stale model.Session
	if err := f.db.Where("session_id = ?", "sess-dead-fresh").First(&fresh).Error; err != nil {
		t.Fatal(err)
	}
	if fresh.Status != "running" {
		t.Fatalf("他副本静默 15m 不应被回收（<30m 死主阈值）: %s", fresh.Status)
	}
	if err := f.db.Where("session_id = ?", "sess-dead-stale").First(&stale).Error; err != nil {
		t.Fatal(err)
	}
	if stale.Status != "failed" {
		t.Fatalf("他副本静默 35m 应收敛 failed: %s", stale.Status)
	}
	if !strings.Contains(stale.FinalReport, "编排中断") {
		t.Fatalf("失败报告应写明恢复路径: %s", stale.FinalReport)
	}
}

// 心跳租约·活副本免检（批次一百三十三关键修复）：owner=他副本且心跳新鲜，即便事件
// 长期静默（长 LLM 调用/慢工具期间无事件）也不得被他副本按死主阈值误收——此前
// TestRecoverInterruptedDeadOwnerThreshold 的静默近似存活口径会在 30m 静默后误收。
func TestRecoverInterruptedLeaseAliveSkips(t *testing.T) {
	f := newFixture(t, 30*time.Second)
	deps := f.sched.Deps()
	deps.InstanceID = "replica-self"
	f.sched.Swap(deps)

	if err := f.db.Create(&model.Session{
		SessionID: "sess-lease-live", CaseID: "lease-alive", Entry: "incident",
		Host: "localhost", Status: "running", Owner: "replica-other",
	}).Error; err != nil {
		t.Fatal(err)
	}
	// 心跳 30s 前（租约 60s 内=新鲜）；事件静默 40m（远超 30m 死主阈值）
	if err := f.db.Create(&model.InstanceHeartbeat{InstanceID: "replica-other",
		LastBeat: time.Now().Add(-30 * time.Second)}).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.db.Create(&model.Event{
		SessionID: "sess-lease-live", CaseID: "lease-alive", Type: "session_created", Level: "info",
		Payload:   repo.MustPayload(map[string]any{"entry": "incident"}),
		CreatedAt: time.Now().Add(-40 * time.Minute),
	}).Error; err != nil {
		t.Fatal(err)
	}

	if err := f.sched.RecoverInterrupted(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetSession(context.Background(), f.db, "sess-lease-live")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "running" {
		t.Fatalf("心跳新鲜的活副本名下会话不得被回收: %s", got.Status)
	}
}

// 心跳租约·死主快速回收：owner=他副本租约过期（超过 TTL+宽限），不等事件静默立即收敛，
// 失败报告写明心跳口径、by 标记 dead-lease。
func TestRecoverInterruptedLeaseDeadConverges(t *testing.T) {
	f := newFixture(t, 30*time.Second)
	deps := f.sched.Deps()
	deps.InstanceID = "replica-self"
	f.sched.Swap(deps)

	if err := f.db.Create(&model.Session{
		SessionID: "sess-lease-dead", CaseID: "lease-dead", Entry: "incident",
		Host: "localhost", Status: "running", Owner: "replica-other",
	}).Error; err != nil {
		t.Fatal(err)
	}
	// 心跳 5m 前（租约 60s+宽限 30s 之外）；事件仅 1m 前（远未到任何静默阈值）——
	// 证明回收由租约驱动而非静默。
	if err := f.db.Create(&model.InstanceHeartbeat{InstanceID: "replica-other",
		LastBeat: time.Now().Add(-5 * time.Minute)}).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.db.Create(&model.Event{
		SessionID: "sess-lease-dead", CaseID: "lease-dead", Type: "session_created", Level: "info",
		Payload:   repo.MustPayload(map[string]any{"entry": "incident"}),
		CreatedAt: time.Now().Add(-time.Minute),
	}).Error; err != nil {
		t.Fatal(err)
	}

	if err := f.sched.RecoverInterrupted(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetSession(context.Background(), f.db, "sess-lease-dead")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "failed" {
		t.Fatalf("租约过期的死主会话应立即收敛 failed: %s", got.Status)
	}
	if !strings.Contains(got.FinalReport, "心跳丢失") {
		t.Fatalf("失败报告应写明心跳租约口径: %s", got.FinalReport)
	}
}

// 心跳租约·刚过期宽限窗：租约过期但在重启重打宽限窗（TTL+30s）内不收——避免与快速
// 重启的副本竞态。
func TestRecoverInterruptedLeaseGraceWindow(t *testing.T) {
	f := newFixture(t, 30*time.Second)
	deps := f.sched.Deps()
	deps.InstanceID = "replica-self"
	f.sched.Swap(deps)

	if err := f.db.Create(&model.Session{
		SessionID: "sess-lease-grace", CaseID: "lease-grace", Entry: "incident",
		Host: "localhost", Status: "running", Owner: "replica-other",
	}).Error; err != nil {
		t.Fatal(err)
	}
	// 心跳 70s 前：租约 60s 已过、但 90s（60+30 宽限）内
	if err := f.db.Create(&model.InstanceHeartbeat{InstanceID: "replica-other",
		LastBeat: time.Now().Add(-70 * time.Second)}).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.sched.RecoverInterrupted(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetSession(context.Background(), f.db, "sess-lease-grace")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "running" {
		t.Fatalf("租约刚过期（宽限窗内）不应回收: %s", got.Status)
	}
}

// 工具产出抢救（批次一百三十三追加）：被中断环节（interrupted）与恢复清算的孤儿环节
// （running，清算前置）的已完成 tool_result 事件按 step_id 点名进失败报告——次数+末次
// 产出片段；续跑轮据此判断证据已采到，不再一律「无产出」。
func TestRecoverInterruptedSalvagesToolTrail(t *testing.T) {
	f := newFixture(t, 30*time.Second)
	deps := f.sched.Deps()
	deps.InstanceID = "replica-self"
	f.sched.Swap(deps)
	ctx := context.Background()

	// owner 留空：走自副本 stall 阈值（10m），同一恢复收敛路径。
	sess := &model.Session{SessionID: "sess-trail", CaseID: "trail", Entry: "incident",
		Host: "localhost", Status: "running"}
	if err := f.db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	// interrupted 环节（优雅中断态）+ running 环节（恢复清算前置态）各一。
	itStep := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID,
		AgentSlug: "diagnose/resource", StepType: "diagnosis", Depth: 1, Seq: 1, Status: "interrupted"}
	if err := f.db.Create(itStep).Error; err != nil {
		t.Fatal(err)
	}
	runStep := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID,
		AgentSlug: "diagnose/network", StepType: "diagnosis", Depth: 1, Seq: 2, Status: "running"}
	if err := f.db.Create(runStep).Error; err != nil {
		t.Fatal(err)
	}
	// 事件静默超阈（10m）驱动收敛。
	if err := f.db.Create(&model.Event{SessionID: sess.SessionID, CaseID: sess.CaseID,
		Type: "session_created", Level: "info",
		Payload:   repo.MustPayload(map[string]any{"entry": "incident"}),
		CreatedAt: time.Now().Add(-15 * time.Minute)}).Error; err != nil {
		t.Fatal(err)
	}
	// 两环节各挂两条 tool_result（running 环节 3 条验「末尾 3 条」截取），step_id 关联。
	mkTool := func(stepID uint64, tool, result string, offset time.Duration) {
		if err := f.db.Create(&model.Event{SessionID: sess.SessionID, CaseID: sess.CaseID,
			StepID: &stepID, Type: "tool_result", Level: "info",
			Payload:   repo.MustPayload(map[string]any{"tool": tool, "result": result}),
			CreatedAt: time.Now().Add(offset)}).Error; err != nil {
			t.Fatal(err)
		}
	}
	mkTool(itStep.ID, "cpu_info", "load=8.9 OOM 嫌疑", -14*time.Minute)
	mkTool(runStep.ID, "net_stat", "retrans=31%", -13*time.Minute)
	mkTool(runStep.ID, "net_stat", "retrans=45%", -12*time.Minute)
	mkTool(runStep.ID, "conn_track", "nf_conntrack_count=65535 满", -11*time.Minute)
	mkTool(runStep.ID, "disk_io", "await=820ms 打满", -10*time.Minute)

	if err := f.sched.RecoverInterrupted(ctx); err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetSession(ctx, f.db, sess.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "failed" {
		t.Fatalf("应收敛 failed: %s", got.Status)
	}
	rep := got.FinalReport
	for _, want := range []string{
		"diagnose/resource", "已完成 1 次工具调用", "cpu_info=load=8.9",
		"diagnose/network", "已完成 4 次工具调用", "conn_track=nf_conntrack_count=65535",
	} {
		if !strings.Contains(rep, want) {
			t.Fatalf("失败报告缺工具产出抢救 [%s]:\n%s", want, rep)
		}
	}
	// 末尾 3 条截取：running 环节最早的一条（net_stat retrans=31%）不应出现。
	if strings.Contains(rep, "retrans=31%") {
		t.Fatalf("应只展示末尾 %d 条产出:\n%s", 3, rep)
	}
	// 清算后环节行已 failed，报告清单不依赖清算后状态（回归：清算前置抓取）。
	var stillListed int64
	f.db.Model(&model.CaseStep{}).Where("session_id = ? AND agent_slug = ?", sess.SessionID, "diagnose/network").
		Count(&stillListed)
	if stillListed != 1 {
		t.Fatalf("环节行应存在: %d", stillListed)
	}
}
