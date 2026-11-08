package approval

// 批次二百一十四：审批创建卡片扫描兜底+未决催办（SweepUnnotifiedRequests）单测。
// 夹具沿用 approval_n1_test.go（httptest webhook 计数 + 内存 sqlite）；事件行手工插入
// ——真实流程中 approval_requested 事件由 scheduler（plan.go）发布，Submit 夹具不产生。

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/service/common"
)

// sweepCounter webhook 收卡计数（send 是 goroutine，断言「恰好 N」前先等够再排空余量）。
type sweepCounter struct {
	mu       sync.Mutex
	bodies   []map[string]any
	attempts int  // 到达 webhook 的次数（含失败），用于钉「失败整轮止步」
	fail     bool // true 时回 500：模拟 webhook 抖动/不可用
}

// setFail 切换 webhook 是否拒收（500 判为未送达）。
func (c *sweepCounter) setFail(v bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.fail = v
}

// attemptsCount 已尝试推送次数（failed 也计数）。
func (c *sweepCounter) attemptsCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.attempts
}

func (c *sweepCounter) server() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		c.mu.Lock()
		defer c.mu.Unlock()
		c.attempts++
		if c.fail {
			w.WriteHeader(http.StatusInternalServerError) // 未送达：Deliver 判错
			return
		}
		c.bodies = append(c.bodies, b)
	}))
}

func (c *sweepCounter) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.bodies)
}

// waitCount 等到收卡数 ≥ want（send 异步，2s 上限）。
func waitCount(t *testing.T, c *sweepCounter, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for c.count() < want {
		if time.Now().After(deadline) {
			t.Fatalf("2s 内收卡数未到 %d（实际 %d）", want, c.count())
		}
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(150 * time.Millisecond) // 排空余量：此后断言「恰好」
}

// seedRequestEvent 手插 approval_requested 事件行（notified_at=NULL）并把审批行回拨 age
// ——真实流程中事件行与审批行同刻生成，「pending 已 11 分钟」须两行同时回拨才成立。
func seedRequestEvent(t *testing.T, db *gorm.DB, a *model.Approval, age time.Duration) model.Event {
	t.Helper()
	ev := model.Event{
		SessionID: a.SessionID,
		CaseID:    a.CaseID,
		Type:      "approval_requested",
		Level:     "info",
		Payload:   json.RawMessage(fmt.Sprintf(`{"approval_id":%q,"request_type":%q,"risk_level":%d}`, a.ApprovalID, a.RequestType, a.RiskLevel)),
		CreatedAt: time.Now().Add(-age),
	}
	if err := db.Create(&ev).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.Approval{}).Where("approval_id = ?", a.ApprovalID).
		Update("created_at", time.Now().Add(-age)).Error; err != nil {
		t.Fatal(err)
	}
	return ev
}

func sweepFixture(t *testing.T) (*ApprovalSvc, *gorm.DB, *sweepCounter) {
	t.Helper()
	counter := &sweepCounter{}
	srv := counter.server()
	t.Cleanup(srv.Close)
	n := common.NewNotifier(srv.URL, "wecom", "https://bq.example.com")
	n.SkipOutboundGuard = true // httptest 回环夹具（生产路径恒过出站守卫）
	svc, db := n1Fixture(t, time.Hour, func(s *ApprovalSvc) *ApprovalSvc {
		return s.WithNotifier(n)
	})
	return svc, db, counter
}

// 过阈值 pending 单补推一次并落标记；重复扫描幂等不再推（每单至多两卡的「至多」）。
func TestSweepUnnotifiedRequestsPushesOnceAndMarks(t *testing.T) {
	svc, db, counter := sweepFixture(t)
	a := submitN1(t, svc, db, 3)
	waitCount(t, counter, 1) // Submit 实时创建卡
	seedRequestEvent(t, db, a, 11*time.Minute)

	if got := svc.SweepUnnotifiedRequests(context.Background(), time.Now()); got != 1 {
		t.Fatalf("应补推 1 次，实际 %d", got)
	}
	waitCount(t, counter, 2)
	var ev model.Event
	if err := db.Where("type = ?", "approval_requested").First(&ev).Error; err != nil {
		t.Fatal(err)
	}
	if ev.NotifiedAt == nil {
		t.Fatal("补推后事件应落 notified_at 标记")
	}
	if got := svc.SweepUnnotifiedRequests(context.Background(), time.Now()); got != 0 {
		t.Fatalf("标记后重复扫描应 0 补推，实际 %d", got)
	}
	if counter.count() != 2 {
		t.Fatalf("幂等：不应有第三张卡，实际 %d", counter.count())
	}
}

// 未满阈值（刚创建）：不推也不标记——留给下轮过阈值时催办。
func TestSweepSkipsYoungPending(t *testing.T) {
	svc, db, counter := sweepFixture(t)
	a := submitN1(t, svc, db, 3)
	waitCount(t, counter, 1)
	seedRequestEvent(t, db, a, time.Minute)

	if got := svc.SweepUnnotifiedRequests(context.Background(), time.Now()); got != 0 {
		t.Fatalf("未过阈值不应补推，实际 %d", got)
	}
	if counter.count() != 1 {
		t.Fatalf("未过阈值不应有新卡，实际 %d", counter.count())
	}
	var ev model.Event
	if err := db.Where("type = ?", "approval_requested").First(&ev).Error; err != nil {
		t.Fatal(err)
	}
	if ev.NotifiedAt != nil {
		t.Fatal("未过阈值不应落标记（否则永远失去催办机会）")
	}
}

// 已决策单：不补推（结果卡由 settle 实时路径负责），只落标记收敛扫描集。
func TestSweepMarksDecidedWithoutPush(t *testing.T) {
	svc, db, counter := sweepFixture(t)
	a := submitN1(t, svc, db, 3)
	waitCount(t, counter, 1) // 创建卡
	if ok, err := svc.Decide(context.Background(), a.ApprovalID, "approved", "op1", "", ""); err != nil || !ok {
		t.Fatalf("决策失败: ok=%v err=%v", ok, err)
	}
	waitCount(t, counter, 2) // 决策卡
	seedRequestEvent(t, db, a, 11*time.Minute)

	if got := svc.SweepUnnotifiedRequests(context.Background(), time.Now()); got != 0 {
		t.Fatalf("已决策单不应补推，实际 %d", got)
	}
	if counter.count() != 2 {
		t.Fatalf("已决策单不应有第三张卡，实际 %d", counter.count())
	}
	var ev model.Event
	if err := db.Where("type = ?", "approval_requested").First(&ev).Error; err != nil {
		t.Fatal(err)
	}
	if ev.NotifiedAt == nil {
		t.Fatal("已决策单事件应落标记收敛")
	}
}

// 送达失败（webhook 5xx）不得落标记：此前无条件 MarkEventNotified ⇒ 抖动窗口内那张卡
// 被标成「已通知」永不重推，审批人等一张永远不来的卡而平台零痕迹。恢复后下一轮必须补推。
func TestSweepKeepsUnmarkedWhenDeliveryFails(t *testing.T) {
	svc, db, counter := sweepFixture(t)
	a := submitN1(t, svc, db, 3)
	waitCount(t, counter, 1) // 实时创建卡已送达
	seedRequestEvent(t, db, a, 11*time.Minute)

	counter.setFail(true)
	before := counter.attemptsCount()
	if got := svc.SweepUnnotifiedRequests(context.Background(), time.Now()); got != 0 {
		t.Fatalf("送达失败不应计入补推数，实际 %d", got)
	}
	if got := counter.attemptsCount() - before; got != 1 {
		t.Fatalf("应尝试推送 1 次（仅这张卡），实际 %d", got)
	}
	var ev model.Event
	if err := db.Where("type = ?", "approval_requested").First(&ev).Error; err != nil {
		t.Fatal(err)
	}
	if ev.NotifiedAt != nil {
		t.Fatal("送达失败不得落 notified_at（否则这张卡永不重推）")
	}
	if got := counter.count(); got != 1 {
		t.Fatalf("失败帧不应被计为收卡，实际 %d", got)
	}

	// 恢复：下一轮必须补推并落标记（失败只是延后，不是放弃）
	counter.setFail(false)
	if got := svc.SweepUnnotifiedRequests(context.Background(), time.Now()); got != 1 {
		t.Fatalf("恢复后应补推 1 次，实际 %d", got)
	}
	waitCount(t, counter, 2)
	var ev2 model.Event
	if err := db.Where("type = ?", "approval_requested").First(&ev2).Error; err != nil {
		t.Fatal(err)
	}
	if ev2.NotifiedAt == nil {
		t.Fatal("恢复送达后应落 notified_at")
	}
	if got := svc.SweepUnnotifiedRequests(context.Background(), time.Now()); got != 0 {
		t.Fatalf("已送达后重复扫描应 0 补推，实际 %d", got)
	}
}

// webhook 整体不可用时失败即整轮止步：否则 20 张待推单各硬等一轮超时会把 2min 扫描
// 周期占满，下一轮重试反而更晚。判据=故障期间只尝试 1 次（不是 2 次）。
func TestSweepBreaksRoundOnDeliveryFailure(t *testing.T) {
	svc, db, counter := sweepFixture(t)
	a1 := submitN1(t, svc, db, 3)
	a2 := submitN1(t, svc, db, 2)
	waitCount(t, counter, 2) // 两张实时创建卡
	seedRequestEvent(t, db, a1, 11*time.Minute)
	seedRequestEvent(t, db, a2, 11*time.Minute)

	counter.setFail(true)
	before := counter.attemptsCount()
	if got := svc.SweepUnnotifiedRequests(context.Background(), time.Now()); got != 0 {
		t.Fatalf("故障期间不应计入补推数，实际 %d", got)
	}
	if got := counter.attemptsCount() - before; got != 1 {
		t.Fatalf("故障时应在首次失败后整轮止步（只尝试 1 次），实际 %d", got)
	}
	var n int64
	if err := db.Model(&model.Event{}).Where("type = ? AND notified_at IS NOT NULL", "approval_requested").
		Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("故障期间两张单都不得落标记，实际落了 %d 张", n)
	}
}
