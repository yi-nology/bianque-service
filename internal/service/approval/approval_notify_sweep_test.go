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
	mu     sync.Mutex
	bodies []map[string]any
}

func (c *sweepCounter) server() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		c.mu.Lock()
		c.bodies = append(c.bodies, b)
		c.mu.Unlock()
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
