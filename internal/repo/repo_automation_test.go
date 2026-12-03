package repo

// 自动化域数据访问的行为判定（覆盖率补齐批次）：
//
// 钉的是**锚点 CAS、幂等键与口径过滤**：
//  1. UpdateAutomationSpec 必须同列更新 expert_slug / policy_mode
//     （漏列 ⇒ API 返回新值而库里留旧值：改绑静默丢弃、策略模式走样）；
//  2. withAutomationAnchor 锚点 CAS：仅当库中 next_run_at 仍等于本拍持有的
//     expect 才落库；锚点漂移 ⇒ false（不改锚点）；锚点为空 ⇒ false；
//     锚点按 **Unix 秒**比较（存储表示/时区差异不构成漂移）；
//  3. CompleteAutomationIfAnchor 完结同样必须持有锚点（一次性规则被改期时，
//     旧拍的完结不得误杀新排期）；
//  4. CreateAutomationRun 的 (automation_id, fire_ts) 唯一约束裁定唯一 winner：
//     后到方 created=false（插入失败后复查命中行即「他方已建」）；
//  5. ListAutomationRuns / ListAutomationRunsGlobal 的 limit 走**回落型**钳制
//     （非正或越上限 → 50），offset 负值 → 0；global 的 ids=nil ⇒ 不过滤；
//  6. HasLiveRunForAutomation：run.status=created 且会话处于未终态；
//  7. ExistsSimilarAutomation 的 host 归一化：查询 localhost 族才匹配 localhost 族，
//     **查询真实主机不得命中 localhost 规则**（否则跨机建议被错杀）；
//  8. TouchAutomationLastRun 只刷速览，**不消耗 run_count 配额**；
//  9. GetAutomationRun / GetAutomationForSession 无行 ⇒ (nil, nil)（降级口径）。

import (
	"errors"
	"testing"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func seedAutomation(t *testing.T, db *gorm.DB, id string, enabled bool, status string, next *time.Time) *model.Automation {
	t.Helper()
	a := &model.Automation{
		ID:            id,
		Title:         "巡检 " + id,
		Enabled:       enabled,
		TriggerType:   "cron",
		CronExpr:      "*/5 * * * *",
		Entry:         "patrol",
		Input:         "检查磁盘",
		Status:        status,
		OverlapPolicy: "skip",
		NextRunAt:     next,
	}
	if err := CreateAutomation(t.Context(), db, a); err != nil {
		t.Fatalf("落自动化 %s 失败: %v", id, err)
	}
	return a
}

// 判据 1：UpdateAutomationSpec 必须同列更新 expert_slug / policy_mode。
func TestUpdateAutomationSpecUpdatesExpertAndPolicy(t *testing.T) {
	db, ctx := repoFixture(t)
	seedAutomation(t, db, "auto-1", true, "active", nil)

	a := &model.Automation{
		ID:            "auto-1",
		Title:         "新标题",
		TriggerType:   "cron",
		CronExpr:      "0 * * * *",
		Entry:         "incident",
		Input:         "新输入",
		Host:          "10.0.0.1",
		OverlapPolicy: "parallel",
		MaxRuns:       5,
		ExpertSlug:    "k8sgpt",
		PolicyMode:    "auto",
	}
	if err := UpdateAutomationSpec(ctx, db, a); err != nil {
		t.Fatal(err)
	}
	got, err := GetAutomation(ctx, db, "auto-1")
	if err != nil {
		t.Fatal(err)
	}
	if got.ExpertSlug != "k8sgpt" {
		t.Fatalf("expert_slug 必须随行更新（漏列=改绑静默丢弃）: %q", got.ExpertSlug)
	}
	if got.PolicyMode != "auto" {
		t.Fatalf("policy_mode 必须随行更新（漏列=策略走样）: %q", got.PolicyMode)
	}
	if got.Title != "新标题" || got.ExpertSlug != "k8sgpt" || got.OverlapPolicy != "parallel" || got.MaxRuns != 5 {
		t.Fatalf("可编辑字段应整体更新: %+v", got)
	}
}

// 判据 2：锚点 CAS——漂移则不落库；锚点为空则不落库；Unix 秒比较。
func TestAdvanceAutomationNextAnchorCAS(t *testing.T) {
	db, ctx := repoFixture(t)
	anchor := time.Now().Truncate(time.Second)
	seedAutomation(t, db, "auto-1", true, "active", &anchor)

	// 锚点匹配 ⇒ 命中并推进
	next := anchor.Add(5 * time.Minute)
	ok, err := AdvanceAutomationNext(ctx, db, "auto-1", anchor, next)
	if err != nil || !ok {
		t.Fatalf("锚点匹配应命中: ok=%v err=%v", ok, err)
	}
	got, err := GetAutomation(ctx, db, "auto-1")
	if err != nil {
		t.Fatal(err)
	}
	if got.NextRunAt == nil || !got.NextRunAt.Equal(next) {
		t.Fatalf("锚点应推进到新值: %v", got.NextRunAt)
	}

	// 锚点漂移（旧拍再续约）⇒ false 且不改锚点
	ok, err = AdvanceAutomationNext(ctx, db, "auto-1", anchor, anchor.Add(time.Hour))
	if err != nil || ok {
		t.Fatalf("锚点漂移应返回 false: ok=%v err=%v", ok, err)
	}
	got, err = GetAutomation(ctx, db, "auto-1")
	if err != nil {
		t.Fatal(err)
	}
	if got.NextRunAt == nil || !got.NextRunAt.Equal(next) {
		t.Fatalf("锚点漂移时不得改写锚点: %v", got.NextRunAt)
	}

	// Unix 秒比较：同秒内纳秒差不算漂移（当前库中锚点为 next）
	sameSecond := next.Add(500 * time.Millisecond)
	ok, err = AdvanceAutomationNext(ctx, db, "auto-1", sameSecond, next.Add(time.Minute))
	if err != nil || !ok {
		t.Fatalf("同 Unix 秒的 expect 应命中: ok=%v err=%v", ok, err)
	}

	// 锚点为空 ⇒ false
	seedAutomation(t, db, "auto-noanchor", true, "active", nil)
	ok, err = AdvanceAutomationNext(ctx, db, "auto-noanchor", anchor, next)
	if err != nil || ok {
		t.Fatalf("锚点为空应返回 false: ok=%v err=%v", ok, err)
	}

	// 规则不存在 ⇒ 真实错误（不是 false）
	ok, err = AdvanceAutomationNext(ctx, db, "ghost", anchor, next)
	if err == nil {
		t.Fatal("规则不存在应报错")
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("规则不存在应返回 ErrRecordNotFound: %v", err)
	}
	if ok {
		t.Fatal("规则不存在不得返回命中")
	}
}

// 判据 3：完结也必须持有锚点。
func TestCompleteAutomationIfAnchorRequiresAnchor(t *testing.T) {
	db, ctx := repoFixture(t)
	anchor := time.Now().Truncate(time.Second)
	seedAutomation(t, db, "auto-1", true, "active", &anchor)

	// 锚点漂移 ⇒ 不得完结（一次性规则被改期时旧拍不得误杀新排期）
	ok, err := CompleteAutomationIfAnchor(ctx, db, "auto-1", anchor.Add(time.Hour))
	if err != nil || ok {
		t.Fatalf("锚点漂移不得完结: ok=%v err=%v", ok, err)
	}
	got, err := GetAutomation(ctx, db, "auto-1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "active" {
		t.Fatalf("锚点漂移时规则应保持 active: %s", got.Status)
	}

	// 锚点匹配 ⇒ 完结并清锚点
	ok, err = CompleteAutomationIfAnchor(ctx, db, "auto-1", anchor)
	if err != nil || !ok {
		t.Fatalf("锚点匹配应完结: ok=%v err=%v", ok, err)
	}
	got, err = GetAutomation(ctx, db, "auto-1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "completed" {
		t.Fatalf("状态应置 completed: %s", got.Status)
	}
	if got.NextRunAt != nil {
		t.Fatalf("完结应清锚点: %v", got.NextRunAt)
	}
}

// 判据 4：(automation_id, fire_ts) 唯一约束裁定唯一 winner。
func TestCreateAutomationRunIdempotencyKey(t *testing.T) {
	db, ctx := repoFixture(t)
	seedAutomation(t, db, "auto-1", true, "active", nil)

	created, err := CreateAutomationRun(ctx, db, &model.AutomationRun{
		AutomationID: "auto-1", FireTS: 1700000000, Status: model.AutomationRunCreated,
	})
	if err != nil || !created {
		t.Fatalf("首拍应创建成功: created=%v err=%v", created, err)
	}
	// 同一拍再来 ⇒ 他方已建（created=false，不报错）
	created, err = CreateAutomationRun(ctx, db, &model.AutomationRun{
		AutomationID: "auto-1", FireTS: 1700000000, Status: model.AutomationRunCreated,
	})
	if err != nil {
		t.Fatalf("重复拍应判为他方已建而非报错: %v", err)
	}
	if created {
		t.Fatal("同一拍不得产生第二个 winner")
	}
	// 不同拍 ⇒ 新建
	created, err = CreateAutomationRun(ctx, db, &model.AutomationRun{
		AutomationID: "auto-1", FireTS: 1700000060, Status: model.AutomationRunCreated,
	})
	if err != nil || !created {
		t.Fatalf("不同拍应新建: created=%v err=%v", created, err)
	}
}

// 判据 5：运行历史分页——回落型 limit 钳制、负 offset 归零、id 倒序。
func TestListAutomationRunsClampsAndOrders(t *testing.T) {
	db, ctx := repoFixture(t)
	seedAutomation(t, db, "auto-1", true, "active", nil)
	for i := 1; i <= 5; i++ {
		if _, err := CreateAutomationRun(ctx, db, &model.AutomationRun{
			AutomationID: "auto-1", FireTS: int64(1700000000 + i), Status: model.AutomationRunCreated,
		}); err != nil {
			t.Fatal(err)
		}
	}
	runs, err := ListAutomationRuns(ctx, db, "auto-1", 3, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 3 {
		t.Fatalf("limit 应生效: %d", len(runs))
	}
	if runs[0].FireTS <= runs[1].FireTS {
		t.Fatalf("应按 id 倒序（新拍在前）: %+v", runs)
	}
	// 负 offset ⇒ 0
	runs, err = ListAutomationRuns(ctx, db, "auto-1", 3, -5)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 3 {
		t.Fatalf("负 offset 应归零: %d", len(runs))
	}
	// 非正 limit ⇒ 回落 50（不报错、不返空）
	runs, err = ListAutomationRuns(ctx, db, "auto-1", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 5 {
		t.Fatalf("非正 limit 应回落 50（返全部 5 条）: %d", len(runs))
	}
}

// 判据 6：全局运行簿记——ids=nil 不过滤；ids 非空只返可见规则集。
func TestListAutomationRunsGlobalFiltersByIDs(t *testing.T) {
	db, ctx := repoFixture(t)
	seedAutomation(t, db, "auto-1", true, "active", nil)
	seedAutomation(t, db, "auto-2", true, "active", nil)
	for _, id := range []string{"auto-1", "auto-2"} {
		if _, err := CreateAutomationRun(ctx, db, &model.AutomationRun{
			AutomationID: id, FireTS: 1700000000, Status: model.AutomationRunCreated,
		}); err != nil {
			t.Fatal(err)
		}
	}
	all, err := ListAutomationRunsGlobal(ctx, db, nil, 50, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 {
		t.Fatalf("ids=nil 应不过滤: %d", len(all))
	}
	scoped, err := ListAutomationRunsGlobal(ctx, db, []string{"auto-1"}, 50, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(scoped) != 1 || scoped[0].AutomationID != "auto-1" {
		t.Fatalf("ids 非空应只返可见规则集: %+v", scoped)
	}
}

// 判据 7：重叠判据——run 为 created 且会话未终态。
func TestHasLiveRunForAutomation(t *testing.T) {
	db, ctx := repoFixture(t)
	seedAutomation(t, db, "auto-1", true, "active", nil)
	if err := db.Create(&model.Session{SessionID: "s-live", CaseID: "c", Status: model.SessionRunning}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.Session{SessionID: "s-done", CaseID: "c", Status: model.SessionSucceeded}).Error; err != nil {
		t.Fatal(err)
	}
	live, err := HasLiveRunForAutomation(ctx, db, "auto-1")
	if err != nil {
		t.Fatal(err)
	}
	if live {
		t.Fatal("无关联 run 时不得判为有活跑")
	}
	// run 关联未终态会话 ⇒ 有活跑
	if _, err := CreateAutomationRun(ctx, db, &model.AutomationRun{
		AutomationID: "auto-1", FireTS: 1700000000, Status: model.AutomationRunCreated, SessionID: "s-live",
	}); err != nil {
		t.Fatal(err)
	}
	live, err = HasLiveRunForAutomation(ctx, db, "auto-1")
	if err != nil {
		t.Fatal(err)
	}
	if !live {
		t.Fatal("run 关联未终态会话应判为有活跑")
	}
	// 换终态会话 ⇒ 无活跑
	if err := db.Model(&model.Session{}).Where("session_id = ?", "s-live").UpdateColumn("status", model.SessionSucceeded).Error; err != nil {
		t.Fatal(err)
	}
	live, err = HasLiveRunForAutomation(ctx, db, "auto-1")
	if err != nil {
		t.Fatal(err)
	}
	if live {
		t.Fatal("会话已终态时不得判为有活跑")
	}
}

// 判据 8：host 归一化——查询真实主机不得命中 localhost 规则。
func TestExistsSimilarAutomationHostNormalization(t *testing.T) {
	db, ctx := repoFixture(t)
	seedAutomation(t, db, "auto-local", true, "active", nil) // host 空（=localhost 族）
	seedAutomation(t, db, "auto-remote", true, "active", nil)
	if err := db.Model(&model.Automation{}).Where("id = ?", "auto-remote").UpdateColumn("host", "10.0.0.9").Error; err != nil {
		t.Fatal(err)
	}
	seedAutomation(t, db, "auto-off", false, "active", nil)
	if err := db.Model(&model.Automation{}).Where("id = ?", "auto-off").UpdateColumn("host", "10.0.0.9").Error; err != nil {
		t.Fatal(err)
	}

	// 查询 localhost 族 ⇒ 命中 host 空 的规则
	same, err := ExistsSimilarAutomation(ctx, db, "patrol", "检查磁盘", "localhost")
	if err != nil {
		t.Fatal(err)
	}
	if !same {
		t.Fatal("同输入同入口的 localhost 规则应判重")
	}
	// 查询真实主机 ⇒ 不得命中 localhost 规则（直判：查一台**没有任何规则**的机器）
	same, err = ExistsSimilarAutomation(ctx, db, "patrol", "检查磁盘", "10.0.0.99")
	if err != nil {
		t.Fatal(err)
	}
	if same {
		t.Fatal("查询真实主机不得命中 localhost 规则（跨机错杀）")
	}
	// 同机同输入应判重
	same, err = ExistsSimilarAutomation(ctx, db, "patrol", "检查磁盘", "10.0.0.9")
	if err != nil {
		t.Fatal(err)
	}
	if !same {
		t.Fatal("同机同输入应判重")
	}
	// 停用规则不参与判重
	seedAutomation(t, db, "auto-off2", false, "active", nil)
	if err := db.Model(&model.Automation{}).Where("id = ?", "auto-off2").UpdateColumn("host", "10.0.0.8").Error; err != nil {
		t.Fatal(err)
	}
	same, err = ExistsSimilarAutomation(ctx, db, "patrol", "检查磁盘", "10.0.0.8")
	if err != nil {
		t.Fatal(err)
	}
	if same {
		t.Fatal("停用规则不得参与判重")
	}
	// 输入不同 ⇒ 不判重
	same, err = ExistsSimilarAutomation(ctx, db, "patrol", "别的输入", "10.0.0.9")
	if err != nil {
		t.Fatal(err)
	}
	if same {
		t.Fatal("输入不同不得判重")
	}
}

// 判据 9：实跑落账自增 run_count；手动触发只刷速览不消耗配额。
func TestBumpAndTouchAutomationRunCount(t *testing.T) {
	db, ctx := repoFixture(t)
	seedAutomation(t, db, "auto-1", true, "active", nil)

	if err := BumpAutomationFired(ctx, db, "auto-1", "sess-1", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := BumpAutomationFired(ctx, db, "auto-1", "sess-2", time.Now()); err != nil {
		t.Fatal(err)
	}
	got, err := GetAutomation(ctx, db, "auto-1")
	if err != nil {
		t.Fatal(err)
	}
	if got.RunCount != 2 {
		t.Fatalf("run_count 应原子自增到 2: %d", got.RunCount)
	}
	if got.LastSessionID != "sess-2" {
		t.Fatalf("最近会话应被刷新: %q", got.LastSessionID)
	}
	// 手动触发：只刷速览，run_count 不变
	if err := TouchAutomationLastRun(ctx, db, "auto-1", "sess-manual"); err != nil {
		t.Fatal(err)
	}
	got, err = GetAutomation(ctx, db, "auto-1")
	if err != nil {
		t.Fatal(err)
	}
	if got.RunCount != 2 {
		t.Fatalf("手动触发不得消耗 run_count 配额: %d", got.RunCount)
	}
	if got.LastSessionID != "sess-manual" {
		t.Fatalf("手动触发应刷新最近会话: %q", got.LastSessionID)
	}
}

// 判据 10：启用态/到期扫描口径。
func TestListActiveAndDueAutomations(t *testing.T) {
	db, ctx := repoFixture(t)
	now := time.Now()
	past := now.Add(-time.Hour)
	future := now.Add(time.Hour)
	seedAutomation(t, db, "auto-due", true, "active", &past)
	seedAutomation(t, db, "auto-future", true, "active", &future)
	seedAutomation(t, db, "auto-off", false, "active", &past)
	seedAutomation(t, db, "auto-done", true, "completed", &past)

	active, err := ListActiveAutomations(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if len(active) != 2 {
		t.Fatalf("启用且未完结应两条: %d", len(active))
	}
	due, err := ListDueAutomations(ctx, db, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 1 || due[0].ID != "auto-due" {
		t.Fatalf("到期扫描应只命中到期且启用的 active 规则: %+v", due)
	}
}

// 判据 11：启停/删除/计数/列表序；删除规则保留 run 历史。
func TestAutomationLifecycleAndOrdering(t *testing.T) {
	db, ctx := repoFixture(t)
	seedAutomation(t, db, "auto-1", true, "active", nil)
	seedAutomation(t, db, "auto-2", true, "active", nil)

	n, err := CountAutomations(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("规则总数应为 2: %d", n)
	}
	all, err := ListAutomations(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 {
		t.Fatalf("全量规则应有 2 条: %d", len(all))
	}
	if all[0].ID != "auto-2" {
		t.Fatalf("应按 created_at DESC + id DESC（新建在前）: %+v", all)
	}

	ok, err := SetAutomationEnabled(ctx, db, "auto-1", false)
	if err != nil || !ok {
		t.Fatalf("停用应命中: ok=%v err=%v", ok, err)
	}
	got, err := GetAutomation(ctx, db, "auto-1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Enabled {
		t.Fatal("应已停用")
	}
	if ok, err := SetAutomationEnabled(ctx, db, "ghost", true); err != nil || ok {
		t.Fatalf("停用不存在规则应返回 false: ok=%v err=%v", ok, err)
	}

	// 删除规则但保留 run 历史
	if _, err := CreateAutomationRun(ctx, db, &model.AutomationRun{
		AutomationID: "auto-2", FireTS: 1700000000, Status: model.AutomationRunCreated,
	}); err != nil {
		t.Fatal(err)
	}
	ok, err = DeleteAutomation(ctx, db, "auto-2")
	if err != nil || !ok {
		t.Fatalf("删除应命中: ok=%v err=%v", ok, err)
	}
	if ok, err := DeleteAutomation(ctx, db, "auto-2"); err != nil || ok {
		t.Fatalf("重复删除应返回 false: ok=%v err=%v", ok, err)
	}
	runs, err := ListAutomationRuns(ctx, db, "auto-2", 50, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 {
		t.Fatalf("run 历史应保留供追溯: %d", len(runs))
	}
}

// 判据 12：单拍反查与按会话反查规则；无行 ⇒ (nil, nil)。
func TestGetAutomationRunAndForSession(t *testing.T) {
	db, ctx := repoFixture(t)
	seedAutomation(t, db, "auto-1", true, "active", nil)

	got, err := GetAutomationRun(ctx, db, "auto-1", 1700000000)
	if err != nil || got != nil {
		t.Fatalf("不存在的拍应返 (nil, nil): %+v %v", got, err)
	}
	if _, err := CreateAutomationRun(ctx, db, &model.AutomationRun{
		AutomationID: "auto-1", FireTS: 1700000000, Status: model.AutomationRunCreated, SessionID: "sess-1",
	}); err != nil {
		t.Fatal(err)
	}
	got, err = GetAutomationRun(ctx, db, "auto-1", 1700000000)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.SessionID != "sess-1" {
		t.Fatalf("应取到该拍: %+v", got)
	}
	// 按会话反查规则
	auto, err := GetAutomationForSession(ctx, db, "sess-1")
	if err != nil {
		t.Fatal(err)
	}
	if auto == nil || auto.ID != "auto-1" {
		t.Fatalf("应反查到所属自动化: %+v", auto)
	}
	// 非自动化会话 ⇒ (nil, nil)
	auto, err = GetAutomationForSession(ctx, db, "sess-plain")
	if err != nil || auto != nil {
		t.Fatalf("非自动化会话应返 (nil, nil): %+v %v", auto, err)
	}
}

// 判据 13：运行终态推进落 status/session/error 三列。
func TestUpdateAutomationRunTerminalState(t *testing.T) {
	db, ctx := repoFixture(t)
	seedAutomation(t, db, "auto-1", true, "active", nil)
	created, err := CreateAutomationRun(ctx, db, &model.AutomationRun{
		AutomationID: "auto-1", FireTS: 1700000000, Status: model.AutomationRunCreated,
	})
	if err != nil || !created {
		t.Fatalf("建拍失败: created=%v err=%v", created, err)
	}
	var run model.AutomationRun
	if err := db.Where("automation_id = ?", "auto-1").First(&run).Error; err != nil {
		t.Fatal(err)
	}
	if err := UpdateAutomationRun(ctx, db, run.ID, "failed_enqueue", "", "入队失败"); err != nil {
		t.Fatal(err)
	}
	got, err := GetAutomationRun(ctx, db, "auto-1", 1700000000)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "failed_enqueue" || got.Error != "入队失败" {
		t.Fatalf("终态应落库: %+v", got)
	}
}

// ─── 批608 状态迁移原语（SetAutomationStatus / FailAutomationIfActive / SetRunOutcomeBySession）───
// 判据：CAS 谓词防复活（from 不符=0 行不动）；enabled 与 status 写通（status 单源，
// enabled 是兼容读面）；outcome 只写一次不覆盖。

func TestSetAutomationStatus(t *testing.T) {
	db, ctx := repoFixture(t)
	now := time.Now()
	next := now.Add(time.Hour)
	a := seedAutomation(t, db, "auto-s1", true, model.AutomationStatusActive, &next)
	_ = a

	// active→paused：成功，enabled 写 false，锚点清空。
	ok, err := TransitionAutomationStatus(ctx, db, "auto-s1", model.AutomationStatusActive, model.AutomationStatusPaused, true)
	if err != nil || !ok {
		t.Fatalf("active→paused 应成功: ok=%v err=%v", ok, err)
	}
	got, _ := GetAutomation(ctx, db, "auto-s1")
	if got.Status != model.AutomationStatusPaused || got.Enabled || got.NextRunAt != nil {
		t.Fatalf("paused 态应 enabled=false+锚点空: status=%s enabled=%v next=%v", got.Status, got.Enabled, got.NextRunAt)
	}

	// paused→active：成功，enabled 写 true，锚点不清（重锚由调用方 scheduleNext 落）。
	ok, err = TransitionAutomationStatus(ctx, db, "auto-s1", model.AutomationStatusPaused, model.AutomationStatusActive, false)
	if err != nil || !ok {
		t.Fatalf("paused→active 应成功: ok=%v err=%v", ok, err)
	}
	got, _ = GetAutomation(ctx, db, "auto-s1")
	if got.Status != model.AutomationStatusActive || !got.Enabled {
		t.Fatalf("active 态应 enabled=true: status=%s enabled=%v", got.Status, got.Enabled)
	}

	// completed→active 用 from=completed 允许（restart 路径）；from=paused 则 CAS 拒（防复活）。
	seedAutomation(t, db, "auto-s2", false, model.AutomationStatusCompleted, nil)
	ok, err = TransitionAutomationStatus(ctx, db, "auto-s2", model.AutomationStatusCompleted, model.AutomationStatusActive, false)
	if err != nil || !ok {
		t.Fatalf("completed→active(restart) 应成功: ok=%v err=%v", ok, err)
	}
	got, _ = GetAutomation(ctx, db, "auto-s2")
	if got.Status != model.AutomationStatusActive || !got.Enabled {
		t.Fatalf("restart 应 enabled=true: status=%s enabled=%v", got.Status, got.Enabled)
	}
	// 已是 active 再用 from=completed 判 → CAS 拒（0 行，当前态不被覆盖）。
	ok, err = TransitionAutomationStatus(ctx, db, "auto-s2", model.AutomationStatusCompleted, model.AutomationStatusPaused, true)
	if err != nil || ok {
		t.Fatalf("from=completed 对 active 行应 CAS 拒: ok=%v err=%v", ok, err)
	}
	got, _ = GetAutomation(ctx, db, "auto-s2")
	if got.Status != model.AutomationStatusActive {
		t.Fatalf("CAS 拒后状态不应被改: %s", got.Status)
	}
}

func TestFailAutomationIfActive(t *testing.T) {
	db, ctx := repoFixture(t)
	seedAutomation(t, db, "auto-f1", true, model.AutomationStatusActive, nil)

	// active→failed：落 last_error。
	ok, err := FailAutomationIfActive(ctx, db, "auto-f1", "配额耗尽")
	if err != nil || !ok {
		t.Fatalf("active→failed 应成功: ok=%v err=%v", ok, err)
	}
	got, _ := GetAutomation(ctx, db, "auto-f1")
	if got.Status != model.AutomationStatusFailed || got.LastError != "配额耗尽" || got.Enabled {
		t.Fatalf("failed 态应 last_error+enabled=false: status=%s err=%q enabled=%v", got.Status, got.LastError, got.Enabled)
	}

	// 已 failed 再调 → CAS 拒（只对 active）。
	ok, err = FailAutomationIfActive(ctx, db, "auto-f1", "二次")
	if err != nil || ok {
		t.Fatalf("对已 failed 应 CAS 拒: ok=%v err=%v", ok, err)
	}
	got, _ = GetAutomation(ctx, db, "auto-f1")
	if got.LastError != "配额耗尽" {
		t.Fatalf("last_error 不应被二次覆盖: %q", got.LastError)
	}
}

func TestSetRunOutcomeBySession(t *testing.T) {
	db, ctx := repoFixture(t)
	seedAutomation(t, db, "auto-o1", true, model.AutomationStatusActive, nil)
	created, err := CreateAutomationRun(ctx, db, &model.AutomationRun{
		AutomationID: "auto-o1", FireTS: 1700000001, Status: model.AutomationRunCreated, SessionID: "sess-1",
	})
	if err != nil || !created {
		t.Fatalf("建拍失败: created=%v err=%v", created, err)
	}

	// 首写成功。
	n, err := SetRunOutcomeBySession(ctx, db, "sess-1", model.AutomationRunOutcomeSucceeded)
	if err != nil || n != 1 {
		t.Fatalf("首写应 1 行: n=%d err=%v", n, err)
	}
	// 二次写不覆盖（outcome 非空才更新）。
	n, err = SetRunOutcomeBySession(ctx, db, "sess-1", model.AutomationRunOutcomeFailed)
	if err != nil || n != 0 {
		t.Fatalf("二次写应 0 行(不覆盖): n=%d err=%v", n, err)
	}
	got, _ := GetAutomationRun(ctx, db, "auto-o1", 1700000001)
	if got.Outcome != model.AutomationRunOutcomeSucceeded {
		t.Fatalf("outcome 应保留首写值: %q", got.Outcome)
	}

	// 无关会话：0 行。
	n, _ = SetRunOutcomeBySession(ctx, db, "sess-other", model.AutomationRunOutcomeFailed)
	if n != 0 {
		t.Fatalf("无关会话应 0 行: %d", n)
	}
}

// 判据 10（M6）：每规则运行历史保留最近 keep 条——旧拍被剪，其他规则不受影响。
func TestPruneAutomationRunsKeepsNewest(t *testing.T) {
	db, ctx := repoFixture(t)
	seedAutomation(t, db, "auto-prune", true, "active", nil)
	seedAutomation(t, db, "auto-other", true, "active", nil)

	for i := 0; i < 205; i++ {
		if err := db.WithContext(ctx).Create(&model.AutomationRun{
			AutomationID: "auto-prune", FireTS: int64(1700000000 + i), Status: model.AutomationRunCreated,
		}).Error; err != nil {
			t.Fatal(err)
		}
	}
	// 另一规则的行不应被本规则的剪枝波及
	if err := db.WithContext(ctx).Create(&model.AutomationRun{
		AutomationID: "auto-other", FireTS: 1700000000, Status: model.AutomationRunCreated,
	}).Error; err != nil {
		t.Fatal(err)
	}

	if err := PruneAutomationRuns(ctx, db, "auto-prune", 200); err != nil {
		t.Fatalf("prune: %v", err)
	}
	var n int64
	if err := db.WithContext(ctx).Model(&model.AutomationRun{}).
		Where("automation_id = ?", "auto-prune").Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	if n != 200 {
		t.Fatalf("剪枝后应保留 200 条，实际 %d", n)
	}
	// 保留的是最新 200 拍（fire_ts 1700000005..1700000204）
	var oldest model.AutomationRun
	if err := db.WithContext(ctx).
		Where("automation_id = ?", "auto-prune").Order("fire_ts asc").First(&oldest).Error; err != nil {
		t.Fatal(err)
	}
	if oldest.FireTS != 1700000005 {
		t.Fatalf("最旧保留拍应为 1700000005，实际 %d", oldest.FireTS)
	}
	var other int64
	if err := db.WithContext(ctx).Model(&model.AutomationRun{}).
		Where("automation_id = ?", "auto-other").Count(&other).Error; err != nil {
		t.Fatal(err)
	}
	if other != 1 {
		t.Fatalf("其他规则的行不得被误删（期望 1，实际 %d）", other)
	}
}

// 判据 11（M6）：trace 列随 run 插入落库、可按 trace 反查（排障入口）。
func TestAutomationRunTracePersisted(t *testing.T) {
	db, ctx := repoFixture(t)
	seedAutomation(t, db, "auto-trace", true, "active", nil)
	run := &model.AutomationRun{
		AutomationID: "auto-trace", FireTS: 1700000000, Status: model.AutomationRunPending,
		TraceID: "0123456789abcdef0123456789abcdef",
	}
	if created, err := CreateAutomationRun(ctx, db, run); err != nil || !created {
		t.Fatalf("create: created=%v err=%v", created, err)
	}
	got, err := GetAutomationRun(ctx, db, "auto-trace", 1700000000)
	if err != nil || got == nil {
		t.Fatalf("get: %v", err)
	}
	if got.TraceID != run.TraceID {
		t.Fatalf("trace 未落库: %q", got.TraceID)
	}
	if err := SetAutomationRunTrace(ctx, db, got.ID, "ffffffffffffffffffffffffffffffff"); err != nil {
		t.Fatal(err)
	}
	got, _ = GetAutomationRun(ctx, db, "auto-trace", 1700000000)
	if got.TraceID != "ffffffffffffffffffffffffffffffff" {
		t.Fatalf("trace 补写失败: %q", got.TraceID)
	}
}
