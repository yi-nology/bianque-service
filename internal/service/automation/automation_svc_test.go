package automation

import (
	"context"
	"fmt"
	servicetest "git.enjoye.top/enjoydream/bianque/internal/service/servicetest"
	"git.enjoye.top/enjoydream/bianque/internal/service/session"
	"strings"
	"sync"
	"testing"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"
	"github.com/oekit/timertask"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/engine/tools"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	identity "git.enjoye.top/enjoydream/bianque/internal/service/identity"
	"github.com/glebarez/sqlite"
	"github.com/yi-nology/goagent-kernel/eventbus"
)

// ─── 测试装配 ───

// AutoFixture 内存库 + 空规则表 + 可编程会话缝/后端替身。
type AutoFixture struct {
	svc      *AutomationSvc
	db       *gorm.DB
	sent     []*timertask.Task // fakeQueue 收到的预约（按序）
	fired    []string          // sessionCreator 收到的 input（按序）
	sessFail error             // 非空时 fireSession 返回该错误（模拟建会话失败）
	mu       sync.Mutex
}

// fakeQueue 记录式替身（不真触发——触发路径由测试显式调 HandleFire）。
type fakeQueue struct{ f *AutoFixture }

func (q *fakeQueue) Send(_ context.Context, t *timertask.Task) error {
	q.f.mu.Lock()
	defer q.f.mu.Unlock()
	// 幂等复现 ekit 语义：同 ID 重复 Send 只保留一条（RedisBackend 靠 member 去重 / Local 靠 taskMap）
	for _, e := range q.f.sent {
		if e.ID == t.ID {
			return nil
		}
	}
	q.f.sent = append(q.f.sent, t)
	return nil
}
func (q *fakeQueue) Start(context.Context) error                 { return nil }
func (q *fakeQueue) PendingCount(context.Context) (int64, error) { return int64(len(q.f.sent)), nil }

func NewAutoFixture(t *testing.T) *AutoFixture {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Automation{}, &model.AutomationRun{}, &model.Event{}, &model.Session{}, &model.User{}); err != nil {
		t.Fatal(err)
	}
	f := &AutoFixture{db: db}
	svc := NewAutomationSvc(db, nil, nil, nil)
	svc.sessionCreator = func(_ context.Context, _, input, _, _, _, _, _ string) (*model.Session, error) {
		f.mu.Lock()
		fail := f.sessFail
		f.mu.Unlock()
		if fail != nil {
			return nil, fail
		}
		f.mu.Lock()
		f.fired = append(f.fired, input)
		f.mu.Unlock()
		return &model.Session{SessionID: fmt.Sprintf("sess-%d", len(f.fired)), CaseID: "case-x", Status: "created"}, nil
	}
	svc.SetBackend(&fakeQueue{f})
	f.svc = svc
	return f
}

// autoSpec 合法巡检规则基线（每分钟）。
func autoSpec() *model.Automation {
	return &model.Automation{
		Title: "每天早上9点巡检", TriggerType: "cron", CronExpr: "0 9 * * *",
		Entry: "patrol", Input: "执行例行巡检", Host: "", OverlapPolicy: "skip",
	}
}

func (f *AutoFixture) create(t *testing.T, a *model.Automation) *model.Automation {
	t.Helper()
	got, err := f.svc.Create(context.Background(), a, adminViewerOf())
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	return got
}

func (f *AutoFixture) fireDue(t *testing.T, a *model.Automation) error {
	t.Helper()
	fresh, err := repo.GetAutomation(context.Background(), f.db, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if fresh.NextRunAt == nil {
		t.Fatal("next_run_at 为空：规则未排期")
	}
	fireTS := fresh.NextRunAt.Unix()
	return f.svc.HandleFire(context.Background(), &timertask.Task{
		ID: taskID(a.ID, fireTS), EndTime: fireTS, Action: fireTaskAction, Param: a.ID,
	})
}

func (f *AutoFixture) runs(t *testing.T, id string) []model.AutomationRun {
	t.Helper()
	runs, err := repo.ListAutomationRuns(context.Background(), f.db, id, 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	return runs
}

// ─── CRUD 与校验 ───

func TestAutomationCreateRejectsBadSpec(t *testing.T) {
	f := NewAutoFixture(t)
	cases := []struct {
		name   string
		mutate func(*model.Automation)
	}{
		{"空标题", func(a *model.Automation) { a.Title = "" }},
		{"空输入", func(a *model.Automation) { a.Input = "" }},
		{"秒级 6 字段 cron", func(a *model.Automation) { a.CronExpr = "0 * * * * *" }},
		{"非法 cron", func(a *model.Automation) { a.CronExpr = "99 9 * * *" }},
		{"非法入口", func(a *model.Automation) { a.Entry = "hack" }},
		{"非法 host", func(a *model.Automation) { a.Host = "a b;rm" }},
		{"非法 overlap", func(a *model.Automation) { a.OverlapPolicy = "maybe" }},
		{"负 max_runs", func(a *model.Automation) { a.MaxRuns = -1 }},
		{"过去式 run_at", func(a *model.Automation) {
			a.TriggerType, a.CronExpr = "run_at", ""
			a.RunAt = ptrTime(time.Now().Add(-time.Hour))
		}},
	}
	for _, tc := range cases {
		spec := autoSpec()
		tc.mutate(spec)
		if _, err := f.svc.Create(context.Background(), spec, adminViewerOf()); err == nil {
			t.Errorf("%s: 期望拒绝，实际通过", tc.name)
		}
	}
}

func TestAutomationCreateArmsFirstBeat(t *testing.T) {
	f := NewAutoFixture(t)
	a := f.create(t, autoSpec())
	if a.Status != "active" || !a.Enabled || a.ID == "" {
		t.Fatalf("新规则应 active/enabled/有 ID: %+v", a)
	}
	if len(f.sent) != 1 || f.sent[0].Param != a.ID {
		t.Fatalf("创建即预约首拍: sent=%v", f.sent)
	}
	// 幂等键（spec §4.4）：CreateTime 必须显式固定为 EndTime，保证同拍任务 JSON 字节级一致
	if f.sent[0].CreateTime != f.sent[0].EndTime {
		t.Fatalf("CreateTime=%d 未固定为 EndTime=%d（Redis member 幂等前提被破坏）",
			f.sent[0].CreateTime, f.sent[0].EndTime)
	}
	if f.sent[0].ID != taskID(a.ID, f.sent[0].EndTime) {
		t.Fatalf("任务 ID 非规范形式: %s", f.sent[0].ID)
	}
}

func TestAutomationQuota(t *testing.T) {
	f := NewAutoFixture(t)
	f.svc.SetMaxTotal(1)
	f.create(t, autoSpec())
	err := func() error {
		_, e := f.svc.Create(context.Background(), autoSpec(), adminViewerOf())
		return e
	}()
	if e, ok := ekiterrors.AsBizError(err); !ok || e.HTTPCode != 409 {
		t.Fatalf("配额超限应 409: %v", err)
	}
}

func TestAutomationPreviewCron(t *testing.T) {
	f := NewAutoFixture(t)
	times, err := f.svc.PreviewCron("0 9 * * *")
	if err != nil || len(times) != 5 {
		t.Fatalf("preview: %v %v", times, err)
	}
	if _, err := f.svc.PreviewCron("* * * * * *"); err == nil {
		t.Fatal("秒级表达式应被拒绝")
	}
}

// ─── 到点触发语义 ───

func TestAutomationFireCreatesSessionAndAdvances(t *testing.T) {
	f := NewAutoFixture(t)
	a := f.create(t, autoSpec())
	if err := f.fireDue(t, a); err != nil {
		t.Fatalf("fire: %v", err)
	}
	if len(f.fired) != 1 || f.fired[0] != "执行例行巡检" {
		t.Fatalf("应建会话且输入原样: %v", f.fired)
	}
	runs := f.runs(t, a.ID)
	if len(runs) != 1 || runs[0].Status != "created" || runs[0].SessionID == "" {
		t.Fatalf("run 应 created+session: %+v", runs)
	}
	fresh, _ := repo.GetAutomation(context.Background(), f.db, a.ID)
	if fresh.RunCount != 1 || fresh.LastSessionID == "" {
		t.Fatalf("落账: %+v", fresh)
	}
	// 链式续约：下一拍已预约
	if fresh.NextRunAt == nil || !fresh.NextRunAt.After(time.Now()) {
		t.Fatalf("应推进 next_run_at: %+v", fresh.NextRunAt)
	}
	if len(f.sent) != 2 {
		t.Fatalf("应续约下一拍: %d", len(f.sent))
	}
}

func TestAutomationRunAtCompletes(t *testing.T) {
	f := NewAutoFixture(t)
	spec := autoSpec()
	spec.TriggerType = "run_at"
	spec.CronExpr = ""
	spec.RunAt = ptrTime(time.Now().Add(time.Hour))
	a := f.create(t, spec)
	if err := f.fireDue(t, a); err != nil {
		t.Fatalf("fire: %v", err)
	}
	fresh, _ := repo.GetAutomation(context.Background(), f.db, a.ID)
	if fresh.Status != "completed" || fresh.NextRunAt != nil {
		t.Fatalf("一次性触发后应 completed: %+v", fresh)
	}
	if len(f.sent) != 1 {
		t.Fatalf("一次性不应续约: %d", len(f.sent))
	}
}

func TestAutomationMaxRunsCompletes(t *testing.T) {
	f := NewAutoFixture(t)
	spec := autoSpec()
	spec.MaxRuns = 2
	a := f.create(t, spec)
	if err := f.fireDue(t, a); err != nil {
		t.Fatal(err)
	}
	if err := f.fireDue(t, a); err != nil {
		t.Fatal(err)
	}
	fresh, _ := repo.GetAutomation(context.Background(), f.db, a.ID)
	if fresh.Status != "completed" || fresh.RunCount != 2 {
		t.Fatalf("两拍后应 completed: run_count=%d status=%s", fresh.RunCount, fresh.Status)
	}
}

func TestAutomationDisabledSelfHeals(t *testing.T) {
	f := NewAutoFixture(t)
	a := f.create(t, autoSpec())
	// 场景 4（spec §10）：停用后已挂任务仍会到点投递 → 必须丢弃且不建会话不续约
	if _, err := f.svc.SetEnabled(context.Background(), a.ID, false, adminViewerOf()); err != nil {
		t.Fatal(err)
	}
	fireTS := f.sent[len(f.sent)-1].EndTime
	if err := f.svc.HandleFire(context.Background(), &timertask.Task{
		ID: taskID(a.ID, fireTS), EndTime: fireTS, Param: a.ID,
	}); err != nil {
		t.Fatal(err)
	}
	if len(f.fired) != 0 {
		t.Fatalf("停用后不应建会话: %v", f.fired)
	}
	if runs := f.runs(t, a.ID); len(runs) != 0 {
		t.Fatalf("停用后不应有 run 记录: %+v", runs)
	}
}

func TestAutomationDeletedTaskDropped(t *testing.T) {
	f := NewAutoFixture(t)
	if err := f.svc.HandleFire(context.Background(), &timertask.Task{
		ID: taskID("auto-gone", 1234), EndTime: 1234, Param: "auto-gone",
	}); err != nil {
		t.Fatalf("已删规则的残留任务应静默丢弃: %v", err)
	}
}

func TestAutomationOverlapSkip(t *testing.T) {
	f := NewAutoFixture(t)
	a := f.create(t, autoSpec())
	// 场景 5（spec §10）：预置一条仍活着的上一拍
	prev := &model.Session{SessionID: "sess-live", Status: "running", Entry: "patrol"}
	if err := f.db.Create(prev).Error; err != nil {
		t.Fatal(err)
	}
	live := &model.AutomationRun{AutomationID: a.ID, FireTS: time.Now().Add(-time.Minute).Unix(), Status: "created", SessionID: "sess-live"}
	if err := f.db.Create(live).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.fireDue(t, a); err != nil {
		t.Fatal(err)
	}
	if len(f.fired) != 0 {
		t.Fatalf("重叠拍不应建会话: %v", f.fired)
	}
	runs := f.runs(t, a.ID)
	found := false
	for _, r := range runs {
		if r.Status == model.AutomationRunSkippedOverlap {
			found = true
		}
	}
	if !found {
		t.Fatalf("应有 skipped_overlap 留痕: %+v", runs)
	}
	// 锚点照常推进（下一拍在队列）
	if len(f.sent) != 2 {
		t.Fatalf("跳过后仍应续约: %d", len(f.sent))
	}
}

func TestAutomationParallelOverlapFires(t *testing.T) {
	f := NewAutoFixture(t)
	spec := autoSpec()
	spec.OverlapPolicy = "parallel"
	a := f.create(t, spec)
	prev := &model.Session{SessionID: "sess-live", Status: "running"}
	_ = f.db.Create(prev).Error
	_ = f.db.Create(&model.AutomationRun{AutomationID: a.ID, FireTS: 1, Status: "created", SessionID: "sess-live"}).Error
	if err := f.fireDue(t, a); err != nil {
		t.Fatal(err)
	}
	if len(f.fired) != 1 {
		t.Fatalf("parallel 策略应照常建会话: %v", f.fired)
	}
}

func TestAutomationFireFailureRetriesThenRecovers(t *testing.T) {
	f := NewAutoFixture(t)
	a := f.create(t, autoSpec())
	// 场景：建会话瞬时失败 → 返回 error 交给 timertask 重试；run 落 failed_enqueue
	f.mu.Lock()
	f.sessFail = fmt.Errorf("db down")
	f.mu.Unlock()
	if err := f.fireDue(t, a); err == nil {
		t.Fatal("建会话失败应上抛触发重试")
	}
	// timertask 重投递：同一拍（created=false）→ failed_enqueue 可接管 → 成功后落 created
	f.mu.Lock()
	f.sessFail = nil
	f.mu.Unlock()
	if err := f.fireDue(t, a); err != nil {
		t.Fatalf("重试应成功: %v", err)
	}
	if len(f.fired) != 1 {
		t.Fatalf("重试只应建一次会话: %v", f.fired)
	}
	fresh, _ := repo.GetAutomation(context.Background(), f.db, a.ID)
	if fresh.RunCount != 1 {
		t.Fatalf("重试成功应只落账一次: %d", fresh.RunCount)
	}
}

func TestAutomationRunPendingSwallowWithinWindow(t *testing.T) {
	f := NewAutoFixture(t)
	a := f.create(t, autoSpec())
	fireTS := f.sent[len(f.sent)-1].EndTime
	// 模拟并发 winner 已登记且仍在存活窗口内：落败方必须吞没（防双建会话）
	if err := f.db.Create(&model.AutomationRun{AutomationID: a.ID, FireTS: fireTS,
		Status: model.AutomationRunPending, CreatedAt: time.Now()}).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.svc.HandleFire(context.Background(), &timertask.Task{
		ID: taskID(a.ID, fireTS), EndTime: fireTS, Param: a.ID,
	}); err != nil {
		t.Fatal(err)
	}
	if len(f.fired) != 0 {
		t.Fatalf("存活窗口内 run_pending 不得触发: %v", f.fired)
	}
	// 超窗（crash 残留）→ 接管
	if err := f.db.Model(&model.AutomationRun{}).
		Where("automation_id = ? AND fire_ts = ?", a.ID, fireTS).
		Update("created_at", time.Now().Add(-runPendingTakeoverAfter)).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.svc.HandleFire(context.Background(), &timertask.Task{
		ID: taskID(a.ID, fireTS), EndTime: fireTS, Param: a.ID,
	}); err != nil {
		t.Fatal(err)
	}
	if len(f.fired) != 1 {
		t.Fatalf("超窗 run_pending 应接管重试: %v", f.fired)
	}
}

func TestAutomationSweepDueFiresAndReArms(t *testing.T) {
	f := NewAutoFixture(t)
	a := f.create(t, autoSpec())
	// 场景 6（spec §10）变体：把锚点拨到过去（模拟停机跨拍），扫描兜底应触发且错拍向前锚定
	past := time.Now().Add(-2 * time.Hour)
	if err := f.db.Model(&model.Automation{}).Where("id = ?", a.ID).
		Update("next_run_at", past).Error; err != nil {
		t.Fatal(err)
	}
	f.svc.SweepDue(context.Background())
	if len(f.fired) != 1 {
		t.Fatalf("扫描应触发到期拍: %v", f.fired)
	}
	fresh, _ := repo.GetAutomation(context.Background(), f.db, a.ID)
	if !fresh.NextRunAt.After(time.Now()) {
		t.Fatalf("错拍应向前锚定: %+v", fresh.NextRunAt)
	}
}

func TestAutomationTriggerNowManual(t *testing.T) {
	f := NewAutoFixture(t)
	a := f.create(t, autoSpec())
	sess, err := f.svc.TriggerNow(context.Background(), a.ID, adminViewerOf())
	if err != nil {
		t.Fatal(err)
	}
	if sess.SessionID == "" {
		t.Fatal("手动触发应返回会话")
	}
	runs := f.runs(t, a.ID)
	if len(runs) != 1 || runs[0].FireTS >= 0 {
		t.Fatalf("手动触发 run 应落在负时刻空间: %+v", runs)
	}
	fresh, _ := repo.GetAutomation(context.Background(), f.db, a.ID)
	if fresh.RunCount != 0 {
		t.Fatalf("手动触发不消耗 max_runs 配额: %d", fresh.RunCount)
	}
}

func TestAutomationArmAllIsIdempotent(t *testing.T) {
	f := NewAutoFixture(t)
	f.create(t, autoSpec())
	n := len(f.sent)
	if err := f.svc.ArmAll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(f.sent) != n {
		t.Fatalf("同锚点重复 re-arm 应幂等（同 ID 去重）: %d → %d", n, len(f.sent))
	}
	// 场景 6（spec §10）：任务全量丢失（standalone 重启）后 re-arm 重建同一锚点
	f.sent = nil
	if err := f.svc.ArmAll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(f.sent) != n {
		t.Fatalf("丢失后 re-arm 应重建预约: %d", len(f.sent))
	}
}

func ptrTime(t time.Time) *time.Time { return &t }

// ─── 优化批次回归（销点校验 / Update 复活语义）───

// 锚点漂移：改期后在途的旧锚点任务必须死亡——不建会话、不落 run、不续约（防双链并行）。
func TestAutomationStaleAnchorDropped(t *testing.T) {
	f := NewAutoFixture(t)
	a := f.create(t, autoSpec())
	oldFire := f.sent[len(f.sent)-1].EndTime
	// 模拟改期：锚点推进到明天 10 点（Update 的 triggerChanged 路径同效）
	newAnchor := time.Now().Add(time.Hour)
	if err := f.db.Model(&model.Automation{}).Where("id = ?", a.ID).
		Updates(map[string]any{"cron_expr": "0 10 * * *", "next_run_at": newAnchor}).Error; err != nil {
		t.Fatal(err)
	}
	f.sent = nil
	// 旧锚点任务到点投递
	if err := f.svc.HandleFire(context.Background(), &timertask.Task{
		ID: taskID(a.ID, oldFire), EndTime: oldFire, Param: a.ID,
	}); err != nil {
		t.Fatal(err)
	}
	if len(f.fired) != 0 {
		t.Fatalf("旧锚点拍不应建会话: %v", f.fired)
	}
	if runs := f.runs(t, a.ID); len(runs) != 0 {
		t.Fatalf("旧锚点拍不应留 run: %+v", runs)
	}
	if len(f.sent) != 0 {
		t.Fatalf("旧锚点拍不得续约（否则双链并行）: %d", len(f.sent))
	}
	// 新锚点拍照常执行
	if err := f.svc.HandleFire(context.Background(), &timertask.Task{
		ID: taskID(a.ID, newAnchor.Unix()), EndTime: newAnchor.Unix(), Param: a.ID,
	}); err != nil {
		t.Fatal(err)
	}
	if len(f.fired) != 1 {
		t.Fatalf("新锚点拍应执行: %v", f.fired)
	}
}

// completed 一次性规则被普通编辑（input）不得复活重触发。
func TestAutomationCompletedStaysCompletedOnPlainEdit(t *testing.T) {
	f := NewAutoFixture(t)
	spec := autoSpec()
	spec.TriggerType, spec.CronExpr = "run_at", ""
	spec.RunAt = ptrTime(time.Now().Add(time.Hour))
	a := f.create(t, spec)
	if err := f.fireDue(t, a); err != nil {
		t.Fatal(err)
	}
	fresh, _ := repo.GetAutomation(context.Background(), f.db, a.ID)
	if fresh.Status != "completed" {
		t.Fatalf("前置：应已 completed: %s", fresh.Status)
	}
	n := len(f.sent)
	upd, err := f.svc.Update(context.Background(), a.ID, &model.Automation{Input: "改一下输入"}, adminViewerOf())
	if err != nil {
		t.Fatal(err)
	}
	if upd.Status != "completed" || upd.NextRunAt != nil {
		t.Fatalf("普通编辑不应复活: status=%s next=%v", upd.Status, upd.NextRunAt)
	}
	if len(f.sent) != n {
		t.Fatalf("普通编辑不应挂任务: %d → %d", n, len(f.sent))
	}
}

// completed 一次性规则改触发面（新 run_at）→ 复活并按新时刻排期。
func TestAutomationCompletedRevivesOnTriggerChange(t *testing.T) {
	f := NewAutoFixture(t)
	spec := autoSpec()
	spec.TriggerType, spec.CronExpr = "run_at", ""
	spec.RunAt = ptrTime(time.Now().Add(time.Hour))
	a := f.create(t, spec)
	if err := f.fireDue(t, a); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Hour)
	upd, err := f.svc.Update(context.Background(), a.ID,
		&model.Automation{RunAt: ptrTime(future)}, adminViewerOf())
	if err != nil {
		t.Fatal(err)
	}
	if upd.Status != "active" || upd.NextRunAt == nil || upd.NextRunAt.Unix() != future.Unix() { // RFC3339 秒级往返
		t.Fatalf("改触发面应复活并指向新时刻: status=%s next=%v", upd.Status, upd.NextRunAt)
	}
	if len(f.sent) == 0 || f.sent[len(f.sent)-1].EndTime != future.Unix() {
		t.Fatalf("应挂新锚点任务: %+v", f.sent)
	}
}

// 绑定执行专家（专家粘性会话 spec §3）：创建时校验拒绝；触发透传；触发时专家
// 不可用降级自动路由（slug 置空）不 fail 整拍。
func TestAutomationExpertSlug(t *testing.T) {
	f := NewAutoFixture(t)
	reject := func(string) error { return fmt.Errorf("绑定校验失败") }
	accept := func(slug string) error {
		if slug == "specialists/security-assistant" {
			return nil
		}
		return fmt.Errorf("未知/停用专家: %s", slug)
	}
	f.svc.SetValidateExpert(accept)
	// 校验不过：创建被拒
	bad := autoSpec()
	bad.ExpertSlug = "specialists/gone"
	if _, err := f.svc.Create(context.Background(), bad, adminViewerOf()); err == nil {
		t.Fatal("绑定校验失败应拒绝创建")
	}
	// 校验通过：创建落库 + 触发透传
	var gotSlug string
	f.svc.sessionCreator = func(_ context.Context, _, _, _, _, slug, _, _ string) (*model.Session, error) {
		gotSlug = slug
		return &model.Session{SessionID: "sess-x", Status: "created"}, nil
	}
	good := autoSpec()
	good.ExpertSlug = "specialists/security-assistant"
	a := f.create(t, good)
	if a.ExpertSlug != "specialists/security-assistant" {
		t.Fatalf("expert_slug 未落库: %q", a.ExpertSlug)
	}
	if err := f.fireDue(t, a); err != nil {
		t.Fatal(err)
	}
	if gotSlug != "specialists/security-assistant" {
		t.Fatalf("触发未透传 expert_slug: %q", gotSlug)
	}
	// 触发时专家已不可用：降级自动路由（slug 置空），会话照常创建
	f.svc.SetValidateExpert(reject)
	if err := f.fireDue(t, a); err != nil {
		t.Fatalf("停用降级触发不应失败: %v", err)
	}
	if gotSlug != "" {
		t.Fatalf("绑定专家停用后触发应降级空 slug: %q", gotSlug)
	}
}

// 编辑改绑执行专家必须落库并生效（回归：UpdateAutomationSpec 列清单曾漏 expert_slug——
// API 返回新值而库中留旧值，下一拍仍派旧专家，改绑静默丢弃）。
func TestAutomationExpertSlugUpdatePersists(t *testing.T) {
	f := NewAutoFixture(t)
	f.svc.SetValidateExpert(func(s string) error {
		switch s {
		case "specialists/security-assistant", "specialists/memory-analysis":
			return nil
		}
		return fmt.Errorf("未知/停用专家: %s", s)
	})
	var firedSlug string
	f.svc.sessionCreator = func(_ context.Context, _, _, _, _, slug, _, _ string) (*model.Session, error) {
		firedSlug = slug
		return &model.Session{SessionID: "sess-x", Status: "created"}, nil
	}
	spec := autoSpec()
	spec.ExpertSlug = "specialists/security-assistant"
	a := f.create(t, spec)
	if _, err := f.svc.Update(context.Background(), a.ID,
		&model.Automation{ExpertSlug: "specialists/memory-analysis"}, adminViewerOf()); err != nil {
		t.Fatal(err)
	}
	fresh, err := repo.GetAutomation(context.Background(), f.db, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if fresh.ExpertSlug != "specialists/memory-analysis" {
		t.Fatalf("改绑未落库: %q", fresh.ExpertSlug)
	}
	if err := f.fireDue(t, fresh); err != nil {
		t.Fatal(err)
	}
	if firedSlug != "specialists/memory-analysis" {
		t.Fatalf("下一拍仍派旧专家: %q", firedSlug)
	}
}

// 编辑改执行策略模式必须落库（回归：UpdateAutomationSpec 列清单曾漏 policy_mode——
// API 返回新值而库中留旧值：把规则从 full 改回 confirm 的用户以为恢复了人审，
// 下一拍实际仍按旧模式无人值守代批，权限语义走样）。
func TestAutomationPolicyModeUpdatePersists(t *testing.T) {
	f := NewAutoFixture(t)
	spec := autoSpec()
	spec.PolicyMode = "full"
	a := f.create(t, spec)
	if _, err := f.svc.Update(context.Background(), a.ID,
		&model.Automation{PolicyMode: "confirm"}, adminViewerOf()); err != nil {
		t.Fatal(err)
	}
	fresh, err := repo.GetAutomation(context.Background(), f.db, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if fresh.PolicyMode != "confirm" {
		t.Fatalf("policy_mode 未落库: %q", fresh.PolicyMode)
	}
}

// 续约失败自锁的补偿续约（回归）：winner 完成本拍（run 行终态）但锚点未推进时，重复
// 触发不得永久吞没——SweepDue 每拍扫到该规则、撞唯一键、原实现每拍吞没，规则静默
// 停摆到重启。现实现由落败方补偿续约：锚点前移、不重复建会话。
func TestAutomationRenewalSelfLockRescued(t *testing.T) {
	f := NewAutoFixture(t)
	a := f.create(t, autoSpec())
	if err := f.fireDue(t, a); err != nil {
		t.Fatal(err)
	}
	runs := f.runs(t, a.ID)
	if len(runs) != 1 || runs[0].Status != "created" {
		t.Fatalf("前置：本拍应已登记 created: %+v", runs)
	}
	// 模拟「实跑成功但续约失败」残局：锚点回拨到本拍
	stuckAnchor := runs[0].FireTS
	if err := f.db.Model(&model.Automation{}).Where("id = ?", a.ID).
		Update("next_run_at", time.Unix(stuckAnchor, 0)).Error; err != nil {
		t.Fatal(err)
	}
	n := len(f.fired)
	if err := f.svc.HandleFire(context.Background(), &timertask.Task{
		ID: taskID(a.ID, stuckAnchor), EndTime: stuckAnchor, Action: fireTaskAction, Param: a.ID,
	}); err != nil {
		t.Fatal(err)
	}
	if got := len(f.fired); got != n {
		t.Fatalf("补偿续约不得重复建会话: %d → %d", n, got)
	}
	after, err := repo.GetAutomation(context.Background(), f.db, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.NextRunAt == nil || after.NextRunAt.Unix() <= stuckAnchor {
		t.Fatalf("锚点应已前移: %v", after.NextRunAt)
	}
}

// TestAutomationTeamScope 团队作用域（批次一百零六）：成员建管本队规则/全局仅 admin/
// 读过滤/到点产出会话随入口落团（真实 SessionSvc 走生产 sessionCreator 闭包，同票
// TestTicketSourceTeamScope 的 stamp 断言口径）。
func TestAutomationTeamScope(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Automation{}, &model.AutomationRun{}, &model.Event{},
		&model.Session{}, &model.SessionInput{}, &model.SessionTarget{},
		&model.Team{}, &model.TeamMember{}, &model.User{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	admin := identity.Viewer{Identity: "boss", Role: bianqueauth.RoleAdmin}
	alice := identity.Viewer{Identity: "alice", Role: bianqueauth.RoleUser}
	teams := identity.NewTeamSvc(db)
	if _, err := teams.Create(ctx, "sre", "SRE", "boss"); err != nil {
		t.Fatal(err)
	}
	if err := servicetest.CreateLocalUser(ctx, db, "alice"); err != nil {
		t.Fatal(err)
	}
	if err := teams.AddMember(ctx, "sre", "alice", model.TeamRoleMember); err != nil {
		t.Fatal(err)
	}
	sessions := session.NewSessionSvc(db, scheduler.New(scheduler.Deps{DB: db, Bus: eventbus.New()}), nil)
	svc := NewAutomationSvc(db, nil, sessions, nil)
	svc.SetTeams(teams)

	spec := func(teamID string) *model.Automation {
		return &model.Automation{Title: "每天巡检", TriggerType: "cron", CronExpr: "0 9 * * *",
			Entry: "query", Input: "例行巡检探针", OverlapPolicy: "skip", TeamID: teamID}
	}
	// 成员建全局规则：拒；挂他队：拒；团队不存在：拒
	if _, err := svc.Create(ctx, spec(""), alice); err == nil {
		t.Fatal("成员建全局规则应拒")
	}
	if _, err := svc.Create(ctx, spec("dev"), alice); err == nil {
		t.Fatal("成员挂他队应拒")
	}
	if _, err := svc.Create(ctx, spec("nope"), alice); err == nil {
		t.Fatal("团队不存在应拒")
	}
	// 成员建本队规则：过；admin 建全局规则对照
	teamRule, err := svc.Create(ctx, spec("sre"), alice)
	if err != nil {
		t.Fatalf("成员建本队规则: %v", err)
	}
	glbRule, err := svc.Create(ctx, spec(""), admin)
	if err != nil {
		t.Fatalf("admin 建全局规则: %v", err)
	}
	// 读过滤：admin 全量；成员=全局+本队
	got, err := svc.List(ctx, alice)
	if err != nil || len(got) != 2 {
		t.Fatalf("成员应见全局+本队两规则: %+v %v", got, err)
	}
	got, _ = svc.List(ctx, admin)
	if len(got) != 2 {
		t.Fatalf("admin 应见两规则: %+v", got)
	}
	// 写守卫：alice 改/删 admin 全局规则 403
	if _, err := svc.SetEnabled(ctx, glbRule.ID, false, alice); err == nil {
		t.Fatal("成员启停全局规则应拒")
	}
	if err := svc.Delete(ctx, glbRule.ID, alice); err == nil {
		t.Fatal("成员删全局规则应拒")
	}
	// 到点产出会话随入口落团：TriggerNow 本队规则 → 会话 team_id=sre；全局规则 → 空
	sess, err := svc.TriggerNow(ctx, teamRule.ID, alice)
	if err != nil {
		t.Fatalf("成员触发本队规则: %v", err)
	}
	row, err := repo.GetSession(ctx, db, sess.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if row.TeamID != "sre" {
		t.Fatalf("产出会话应落团队 sre: %q", row.TeamID)
	}
	sess2, err := svc.TriggerNow(ctx, glbRule.ID, admin)
	if err != nil {
		t.Fatalf("admin 触发全局规则: %v", err)
	}
	row2, _ := repo.GetSession(ctx, db, sess2.SessionID)
	if row2.TeamID != "" {
		t.Fatalf("全局规则产出会话不挂团: %q", row2.TeamID)
	}
}

// TestAutomationRunsGlobalTeamScope 空 automation_id=全局簿记模式（批次一百七十四）：
// admin 跨规则全量；成员仅可见规则集（全局规则，无 TeamSvc 缝=本队为空）——
// 定时触发 skipped/failed 簿记在统一运行面按作用域显形。
func TestAutomationRunsGlobalTeamScope(t *testing.T) {
	f := NewAutoFixture(t)
	aGlobal := f.create(t, &model.Automation{Title: "全局规则", TriggerType: "cron", CronExpr: "0 9 * * *", Entry: "patrol", Input: "x", OverlapPolicy: "skip"})
	// 挂团规则直接落库（本测 Runs 作用域，不走 Create 的团队存在性校验——夹具无 TeamSvc 缝）。
	aTeam := &model.Automation{ID: "auto-test-team", Title: "本队规则", TriggerType: "cron", CronExpr: "0 9 * * *", Entry: "chain", Input: "x", OverlapPolicy: "skip", TeamID: "team-a"}
	if err := f.db.Create(aTeam).Error; err != nil {
		t.Fatal(err)
	}
	runs := []model.AutomationRun{
		{AutomationID: aGlobal.ID, FireTS: 100, Status: "created"},
		{AutomationID: aTeam.ID, FireTS: 200, Status: "skipped_overlap"},
	}
	if err := f.db.Create(&runs).Error; err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	adminGot, err := f.svc.Runs(ctx, "", 50, 0, adminViewerOf())
	if err != nil {
		t.Fatalf("admin 全局簿记: %v", err)
	}
	if len(adminGot) != 2 {
		t.Fatalf("admin 应见跨规则 2 条，got %d", len(adminGot))
	}
	if adminGot[0].AutomationID != aTeam.ID {
		t.Fatalf("应按 id 倒序（新拍在前）: %+v", adminGot[0])
	}

	memberGot, err := f.svc.Runs(ctx, "", 50, 0, identity.Viewer{Identity: "alice", Role: bianqueauth.RoleUser})
	if err != nil {
		t.Fatalf("成员全局簿记: %v", err)
	}
	if len(memberGot) != 1 || memberGot[0].AutomationID != aGlobal.ID {
		t.Fatalf("成员（无本队缝）应仅见全局规则 1 条: %+v", memberGot)
	}

	single, err := f.svc.Runs(ctx, aTeam.ID, 50, 0, adminViewerOf())
	if err != nil {
		t.Fatalf("单规则历史: %v", err)
	}
	if len(single) != 1 {
		t.Fatalf("非空 id 应保持单规则语义: %+v", single)
	}
}

// ─── 批608 T3:scheduleRule 接入 CRUD/调度桥 + 四态生命周期语义 ───
// 判据:scheduleRule 权威(每61分钟 cron 表达不了的形态可建且首拍=锚点+interval);
// SetEnabled 映射 pause/resume/restart(status 单源);存量 cron-only 规则逐字兼容。

// TestCreateWithScheduleRule 每 61 分钟:scheduleRule 权威,CronExpr 退化为兼容展示,
// 首拍锚点+61min(锚点语义——不按墙钟 cron 刻度)。
func TestCreateWithScheduleRule(t *testing.T) {
	f := NewAutoFixture(t)
	anchor := time.Now().Unix()
	a := autoSpec()
	a.TriggerType = "cron"
	a.CronExpr = "" // scheduleRule 权威下 cron_expr 由 CompatCron 生成
	a.ScheduleRule = fmt.Sprintf(`{"unit":"minute","interval":61,"anchor_at":%d}`, anchor)
	got := f.create(t, a)
	// Create 返回的是请求载体(scheduleNext 落库不回填返回体);锚点断言读库(fireDue 同款基线)。
	fresh, err := repo.GetAutomation(context.Background(), f.db, got.ID)
	if err != nil {
		t.Fatal(err)
	}
	if fresh.ScheduleRule == "" {
		t.Fatal("schedule_rule 应落库")
	}
	if fresh.CronExpr != "" {
		t.Fatalf("minute 单位的兼容 cron 不可表达,应为空,得到 %q", fresh.CronExpr)
	}
	if fresh.NextRunAt == nil {
		t.Fatal("首拍锚点应已计算")
	}
	want := time.Unix(anchor, 0).Add(61 * time.Minute)
	if !fresh.NextRunAt.Equal(want) {
		t.Fatalf("首拍 = %v,期望 锚点+61min = %v", fresh.NextRunAt, want)
	}
}

// TestSetEnabledLifecycle 四态语义:pause(清锚点+停约)/resume(重锚)/completed 拒 resume。
func TestSetEnabledLifecycle(t *testing.T) {
	f := NewAutoFixture(t)
	a := f.create(t, autoSpec())

	// pause:active→paused,enabled=false,锚点清空。
	paused, err := f.svc.SetEnabled(context.Background(), a.ID, false, adminViewerOf())
	if err != nil {
		t.Fatalf("pause: %v", err)
	}
	if paused.Status != model.AutomationStatusPaused || paused.Enabled || paused.NextRunAt != nil {
		t.Fatalf("paused 应 status=paused enabled=false next=nil: %+v", paused)
	}

	// resume:paused→active,enabled=true,重锚(now 起算下一拍)。
	resumed, err := f.svc.SetEnabled(context.Background(), a.ID, true, adminViewerOf())
	if err != nil {
		t.Fatalf("resume: %v", err)
	}
	if resumed.Status != model.AutomationStatusActive || !resumed.Enabled {
		t.Fatalf("resumed 应 status=active enabled=true: %+v", resumed)
	}
	if resumed.NextRunAt == nil || !resumed.NextRunAt.After(time.Now().Add(-time.Minute)) {
		t.Fatalf("resume 应重锚到未来: next=%v", resumed.NextRunAt)
	}

	// 完结(改 max_runs=1 后触发一次)后 resume → 409 明确错误。
	done := f.create(t, autoSpec())
	_, err = f.svc.Update(context.Background(), done.ID, &model.Automation{MaxRuns: 1}, adminViewerOf())
	if err != nil {
		t.Fatalf("update max_runs: %v", err)
	}
	if err := f.fireDue(t, done); err != nil {
		t.Fatalf("fire: %v", err)
	}
	fresh, _ := repo.GetAutomation(context.Background(), f.db, done.ID)
	if fresh.Status != model.AutomationStatusCompleted {
		t.Fatalf("max_runs=1 触发后应 completed: %s", fresh.Status)
	}
	_, err = f.svc.SetEnabled(context.Background(), done.ID, true, adminViewerOf())
	if err == nil {
		t.Fatal("completed 规则 resume 应 409")
	}
}

// TestLegacyCronOnlyUnchanged 存量兼容:无 schedule_rule 的 cron-only 规则,行为与批608 前
// 逐字一致(cron 权威调度、首拍=cron 下一拍、pause/resume 语义等价)。
func TestLegacyCronOnlyUnchanged(t *testing.T) {
	f := NewAutoFixture(t)
	a := f.create(t, autoSpec()) // autoSpec 无 ScheduleRule
	// Create 返回请求载体:首拍读库断言(fireDue 同款基线)。
	fresh, err := repo.GetAutomation(context.Background(), f.db, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if fresh.ScheduleRule != "" {
		t.Fatal("存量规则不应带 schedule_rule")
	}
	if fresh.NextRunAt == nil {
		t.Fatal("cron-only 规则首拍应已计算(cron 权威)")
	}
	// 首拍=「0 9 * * *」的下一次 09:00(本地墙钟)。
	if fresh.NextRunAt.Hour() != 9 || fresh.NextRunAt.Minute() != 0 {
		t.Fatalf("cron-only 首拍应是 09:00: %v", fresh.NextRunAt)
	}
	// pause/resume 语义等价(enabled 端点仍工作,状态落 paused/active)。
	paused, err := f.svc.SetEnabled(context.Background(), a.ID, false, adminViewerOf())
	if err != nil || paused.Status != model.AutomationStatusPaused {
		t.Fatalf("存量规则 pause: status=%v err=%v", paused.Status, err)
	}
}

// ─── 批609 T8:CronPortAdapter 身份反解/防递归/PauseSelf ───
// 判据:automation 执行轮 Create 拒(防递归);普通用户会话 Create 落库+TeamID 随会话;
// PauseSelf 仅 automation 会话可调;机器身份(alerts/webhook)mutation 拒。

func seedSessionForCron(t *testing.T, f *AutoFixture, id, creator, teamID string) {
	t.Helper()
	sess := &model.Session{SessionID: id, Creator: creator, TeamID: teamID, Status: "running"}
	if err := f.db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
}

func TestCronAdapterCreateBlocksAutomationTurn(t *testing.T) {
	f := NewAutoFixture(t)
	seedSessionForCron(t, f, "sess-auto-turn", model.CreatorAutomation+"auto-1", "")
	ad := NewCronPortAdapter(f.svc)
	_, err := ad.Create(context.Background(), "sess-auto-turn", tools.CronCreateSpec{
		Title: "x", TriggerType: "cron", CronExpr: "0 9 * * *", Input: "y",
	})
	if err == nil || !strings.Contains(err.Error(), "防递归") {
		t.Fatalf("automation 执行轮 Create 应拒(防递归): %v", err)
	}
}

func TestCronAdapterCreateSuccessUserSession(t *testing.T) {
	f := NewAutoFixture(t)
	seedUser(t, f, "alice", bianqueauth.RoleAdmin)
	seedSessionForCron(t, f, "sess-user", "alice", "")
	ad := NewCronPortAdapter(f.svc)
	created, err := ad.Create(context.Background(), "sess-user", tools.CronCreateSpec{
		Title: "早巡", TriggerType: "cron", CronExpr: "0 9 * * *", Input: "巡检",
	})
	if err != nil {
		t.Fatalf("用户会话 Create 应成功: %v", err)
	}
	if created.AutomationID == "" || created.Status != "active" {
		t.Fatalf("出参缺 automation_id/status: %+v", created)
	}
	fresh, _ := repo.GetAutomation(context.Background(), f.db, created.AutomationID)
	if fresh.CreatedBy != "alice" {
		t.Fatalf("CreatedBy 应=会话 creator(alice): %q", fresh.CreatedBy)
	}
}

func TestCronAdapterCreateBlocksMachineIdentity(t *testing.T) {
	f := NewAutoFixture(t)
	seedSessionForCron(t, f, "sess-webhook", model.CreatorWebhook+"srv", "")
	ad := NewCronPortAdapter(f.svc)
	_, err := ad.Create(context.Background(), "sess-webhook", tools.CronCreateSpec{
		Title: "x", TriggerType: "cron", CronExpr: "0 9 * * *", Input: "y",
	})
	if err == nil || !strings.Contains(err.Error(), "机器身份") {
		t.Fatalf("webhook 会话 Create 应拒(机器身份): %v", err)
	}
}

func TestCronAdapterPauseSelfOnlyAutomationTurn(t *testing.T) {
	f := NewAutoFixture(t)
	// automation 派生会话:creator=automation:<id>,PauseSelf 应停掉该规则。
	a := f.create(t, autoSpec())
	seedUser(t, f, "tester", bianqueauth.RoleAdmin)
	seedSessionForCron(t, f, "sess-pause", model.CreatorAutomation+a.ID, "")
	ad := NewCronPortAdapter(f.svc)
	if err := ad.PauseSelf(context.Background(), "sess-pause"); err != nil {
		t.Fatalf("automation 会话 PauseSelf 应成功: %v", err)
	}
	fresh, _ := repo.GetAutomation(context.Background(), f.db, a.ID)
	if fresh.Status != model.AutomationStatusPaused {
		t.Fatalf("PauseSelf 后规则应 paused: %s", fresh.Status)
	}

	// 普通用户会话 PauseSelf 应拒。
	seedSessionForCron(t, f, "sess-plain", "alice", "")
	if err := ad.PauseSelf(context.Background(), "sess-plain"); err == nil {
		t.Fatal("普通会话 PauseSelf 应拒")
	}
}

func TestCronAdapterListAndUpdate(t *testing.T) {
	f := NewAutoFixture(t)
	seedUser(t, f, "alice", bianqueauth.RoleAdmin)
	seedSessionForCron(t, f, "sess-list", "alice", "")
	ad := NewCronPortAdapter(f.svc)
	created, err := ad.Create(context.Background(), "sess-list", tools.CronCreateSpec{
		Title: "早巡", TriggerType: "cron", CronExpr: "0 9 * * *", Input: "巡检",
	})
	if err != nil {
		t.Fatal(err)
	}
	rows, err := ad.List(context.Background(), "sess-list")
	if err != nil || len(rows) != 1 || rows[0].AutomationID != created.AutomationID {
		t.Fatalf("List 应含新建规则: rows=%v err=%v", rows, err)
	}
	// Update 改标题。
	if err := ad.Update(context.Background(), "sess-list", tools.CronUpdateSpec{
		AutomationID: created.AutomationID, Title: "改名",
	}); err != nil {
		t.Fatalf("Update 应成功: %v", err)
	}
	fresh, _ := repo.GetAutomation(context.Background(), f.db, created.AutomationID)
	if fresh.Title != "改名" {
		t.Fatalf("标题应被改: %q", fresh.Title)
	}
	// Delete。
	if err := ad.Delete(context.Background(), "sess-list", created.AutomationID); err != nil {
		t.Fatalf("Delete 应成功: %v", err)
	}
}

func seedUser(t *testing.T, f *AutoFixture, username, role string) {
	t.Helper()
	if err := f.db.Create(&model.User{Username: username, Role: role}).Error; err != nil {
		t.Fatal(err)
	}
}

// 批613 实弹修复：automation 执行轮 cron_list 只读面保留（返回自身摘要，非 403）。
func TestCronAdapterListOnAutomationTurn(t *testing.T) {
	f := NewAutoFixture(t)
	a := f.create(t, autoSpec())
	seedSessionForCron(t, f, "sess-auto-list", model.CreatorAutomation+a.ID, "")
	ad := NewCronPortAdapter(f.svc)
	rows, err := ad.List(context.Background(), "sess-auto-list")
	if err != nil {
		t.Fatalf("automation 轮 List 应成功(只读面保留): %v", err)
	}
	if len(rows) != 1 || rows[0].AutomationID != a.ID {
		t.Fatalf("应只返回自身任务: %+v", rows)
	}
	// 删除后 List 明确报错（不 500）。
	seedSessionForCron(t, f, "sess-auto-gone", model.CreatorAutomation+"auto-nonexistent", "")
	if _, err := ad.List(context.Background(), "sess-auto-gone"); err == nil {
		t.Fatal("任务不存在应明确报错")
	}
}

// TestCreateRejectsExpertDisabledForOperator 配置保存面必须按**操作者**查可用面：
// 此前 automation/webhook 为避免机器豁免传 creator=""，把团队闸与可用面闸一起跳过
// ⇒ 用户可给定时任务绑定自己被管理员禁用（或自己关闭）的专家。
func TestCreateRejectsExpertDisabledForOperator(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Automation{}, &model.AutomationRun{}, &model.Event{},
		&model.Session{}, &model.SessionInput{}, &model.SessionTarget{},
		&model.Team{}, &model.TeamMember{}, &model.User{}); err != nil {
		t.Fatal(err)
	}
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	if err != nil {
		t.Fatal(err)
	}
	sessions := session.NewSessionSvc(db, scheduler.New(scheduler.Deps{DB: db, Bus: eventbus.New(), Reg: out.Reg}), nil)
	sessions.SetAssetScopeProvider(func(_ context.Context, username string) (*agents.AssetScope, error) {
		if username == "boss" {
			return &agents.AssetScope{Experts: map[string]bool{"specialists/security-assistant": true}}, nil
		}
		return nil, nil
	})
	svc := NewAutomationSvc(db, nil, sessions, nil)
	_, err = svc.Create(context.Background(), &model.Automation{
		Title: "定时安全评估", TriggerType: "cron", CronExpr: "0 9 * * *",
		Entry: "query", Input: "例行安全评估", ExpertSlug: "specialists/security-assistant",
	}, identity.Viewer{Identity: "boss", Role: bianqueauth.RoleAdmin})
	if err == nil || !strings.Contains(err.Error(), "可用面") {
		t.Fatalf("操作者被禁用的专家不得写入规则: %v", err)
	}
}

// TestFireSessionDegradesExpertDisabledForScopeUser 运行期不能只查全局插拔：规则作者
// 或手动触发者的本人可用面同样要生效（否则「先建规则，后设天花板」与团队规则触发
// 两条时序都绕过）。不可用即降级自动路由（与全局停用同款韧性语义）。
func TestFireSessionDegradesExpertDisabledForScopeUser(t *testing.T) {
	f := NewAutoFixture(t)
	f.svc.validateExpert = func(string) error { return nil }
	var got []string
	f.svc.sessionCreator = func(_ context.Context, _, _, _, _, expert, _, _ string) (*model.Session, error) {
		got = append(got, expert)
		return &model.Session{SessionID: "sess-x", CaseID: "case-x", Status: "created"}, nil
	}
	f.svc.SetAssetScopeProvider(func(_ context.Context, username string) (*agents.AssetScope, error) {
		if username == "alice" || username == "bob" {
			return &agents.AssetScope{Experts: map[string]bool{"x/expert": true}}, nil
		}
		return nil, nil
	})
	// ① 规则作者被禁用 → 降级
	a := &model.Automation{ID: "auto-1", Entry: "query", Input: "x", ExpertSlug: "x/expert", CreatedBy: "alice", Enabled: true, Status: "active"}
	if _, err := f.svc.fireSession(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != "" {
		t.Fatalf("作者作用域禁用应降级为空 slug: %v", got)
	}
	// ② 作者可用、手动触发者被禁用 → 也降级（团队规则被他人触发）
	got = nil
	a2 := &model.Automation{ID: "auto-2", Entry: "query", Input: "x", ExpertSlug: "x/expert", CreatedBy: "carol", Enabled: true, Status: "active"}
	if _, err := f.svc.fireSession(context.Background(), a2, "bob"); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != "" {
		t.Fatalf("触发者作用域禁用应降级为空 slug: %v", got)
	}
	// ③ 都可用 → 保留绑定（证明不是一律清空）
	got = nil
	a3 := &model.Automation{ID: "auto-3", Entry: "query", Input: "x", ExpertSlug: "x/expert", CreatedBy: "carol", Enabled: true, Status: "active"}
	if _, err := f.svc.fireSession(context.Background(), a3, "carol"); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != "x/expert" {
		t.Fatalf("未禁用时应保留绑定: %v", got)
	}
}
