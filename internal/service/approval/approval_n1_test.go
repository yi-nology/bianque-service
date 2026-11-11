package approval

// N1/N2 单测：快速通道分级超时 + IM webhook 卡片推送（PHASE3_PLAN WP-N1/N2）。

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/service/common"
	"github.com/yi-nology/goagent-kernel/eventbus"
	"github.com/yi-nology/goagent-kernel/protocol"
)

func n1Fixture(t *testing.T, timeout time.Duration, build func(*ApprovalSvc) *ApprovalSvc) (*ApprovalSvc, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.Session{}, &model.SessionInput{}, &model.SessionTarget{}, &model.CaseStep{}, &model.Approval{}, &model.Event{}); err != nil {
		t.Fatal(err)
	}
	svc := NewApprovalSvc(db, eventbus.New(), timeout, "test-secret")
	if build != nil {
		svc = build(svc)
	}
	return svc, db
}

func submitN1(t *testing.T, svc *ApprovalSvc, db *gorm.DB, risk int) *model.Approval {
	t.Helper()
	sess := &model.Session{SessionID: fmt.Sprintf("sess-n1-%d-%d", risk, time.Now().UnixNano()),
		CaseID: fmt.Sprintf("0908-n1%d", risk), Entry: "incident", Status: "running"}
	if err := db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	step := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID,
		AgentSlug: "compliance/change-control", StepType: "approval", Depth: 1, Status: "waiting_approval"}
	if err := db.Create(step).Error; err != nil {
		t.Fatal(err)
	}
	plan := &protocol.Report{
		AgentName: "自愈方案Agent", Domain: "自愈方案", Symptom: "检测对象：localhost。服务异常。",
		Recommendation: &protocol.Rec{Action: "restart", RequiresApproval: true},
		RequestType:    "restart", Rollback: "回退到上一版本", Confidence: protocol.ConfidenceHigh,
		Summary: "重启方案", Scope: "in",
	}
	aid, err := svc.Submit(context.Background(), sess, step, plan, risk, nil)
	if err != nil {
		t.Fatal(err)
	}
	a, err := svc.Get(context.Background(), aid)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// N2-1 快速通道启用：LOW 走短档且先于中风险超时；超时仍 deny by default（语义不回退）。
func TestFastTrackTier(t *testing.T) {
	svc, db := n1Fixture(t, time.Hour, func(s *ApprovalSvc) *ApprovalSvc {
		return s.WithFastTrack(80*time.Millisecond, 1)
	})
	low := submitN1(t, svc, db, 1)
	mid := submitN1(t, svc, db, 2)

	lowWin := low.ExpiresAt.Sub(low.CreatedAt)
	midWin := mid.ExpiresAt.Sub(mid.CreatedAt)
	if lowWin > 2*time.Second {
		t.Fatalf("L1 应走快速档 80ms，实际 %v", lowWin)
	}
	if midWin < 55*time.Minute {
		t.Fatalf("L2 应走默认档 1h，实际 %v", midWin)
	}

	time.Sleep(300 * time.Millisecond) // 快速档 AfterFunc 到期
	var lowAfter, midAfter model.Approval
	db.Where("approval_id = ?", low.ApprovalID).First(&lowAfter)
	db.Where("approval_id = ?", mid.ApprovalID).First(&midAfter)
	if lowAfter.Status != "expired" {
		t.Fatalf("L1 到期应 expired（deny by default）: %s", lowAfter.Status)
	}
	if midAfter.Status != "pending" {
		t.Fatalf("L2 未到期待批: %s", midAfter.Status)
	}
}

// N2-2 快速通道关闭：所有风险同档，行为与 Phase② 一致。
func TestFastTrackDisabled(t *testing.T) {
	svc, db := n1Fixture(t, 200*time.Millisecond, nil)
	low := submitN1(t, svc, db, 1)
	mid := submitN1(t, svc, db, 2)

	if lowWin, midWin := low.ExpiresAt.Sub(low.CreatedAt), mid.ExpiresAt.Sub(mid.CreatedAt); lowWin != midWin {
		t.Fatalf("关闭时两档应一致: %v vs %v", lowWin, midWin)
	}
	time.Sleep(400 * time.Millisecond)
	var lowAfter model.Approval
	db.Where("approval_id = ?", low.ApprovalID).First(&lowAfter)
	if lowAfter.Status != "expired" {
		t.Fatalf("默认档到期应 expired: %s", lowAfter.Status)
	}
}

// N1-1 webhook 推送：审批单卡片含审批号/风险/回退/决策链接；决策后再推结果卡。
func TestNotifierPushesCard(t *testing.T) {
	var mu sync.Mutex
	var bodies []map[string]any
	got := make(chan struct{}, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		mu.Lock()
		bodies = append(bodies, b)
		mu.Unlock()
		got <- struct{}{}
	}))
	defer srv.Close()

	n := common.NewNotifier(srv.URL, "wecom", "https://bq.example.com")
	n.SkipOutboundGuard = true // httptest 回环夹具（生产路径恒过出站守卫）
	svc, db := n1Fixture(t, time.Minute, func(s *ApprovalSvc) *ApprovalSvc {
		return s.WithNotifier(n)
	})
	a := submitN1(t, svc, db, 3)
	waitCard(t, got)
	if ok, err := svc.Decide(context.Background(), a.ApprovalID, "approved", "op1", "", ""); err != nil || !ok {
		t.Fatalf("决策失败: ok=%v err=%v", ok, err)
	}
	waitCard(t, got)

	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 2 {
		t.Fatalf("应推送 2 张卡片（创建+决策），实际 %d", len(bodies))
	}
	content := bodies[0]["markdown"].(map[string]any)["content"].(string)
	for _, want := range []string{a.ApprovalID, "L3", "回退到上一版本", "https://bq.example.com/console#approval="} {
		if !strings.Contains(content, want) {
			t.Fatalf("创建卡片缺 %q: %s", want, content)
		}
	}
	decided := bodies[1]["markdown"].(map[string]any)["content"].(string)
	if !strings.Contains(decided, "approved") || !strings.Contains(decided, "op1") {
		t.Fatalf("决策卡片缺结果/操作者: %s", decided)
	}
}

// N1-2 raw 通道：octopus 网关透传格式（title/markdown/text 三键）。
func TestNotifierRawChannel(t *testing.T) {
	var mu sync.Mutex
	var bodies []map[string]any
	got := make(chan struct{}, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		mu.Lock()
		bodies = append(bodies, b)
		mu.Unlock()
		got <- struct{}{}
	}))
	defer srv.Close()

	svc, db := n1Fixture(t, time.Minute, func(s *ApprovalSvc) *ApprovalSvc {
		n := common.NewNotifier(srv.URL, "raw", "")
		n.SkipOutboundGuard = true // httptest 回环夹具（生产路径恒过出站守卫）
		return s.WithNotifier(n)
	})
	submitN1(t, svc, db, 1)
	waitCard(t, got)

	mu.Lock()
	defer mu.Unlock()
	b := bodies[0]
	for _, key := range []string{"title", "markdown", "text"} {
		if _, ok := b[key]; !ok {
			t.Fatalf("raw 卡片缺 %q 键: %v", key, b)
		}
	}
}

func waitCard(t *testing.T, got chan struct{}) {
	t.Helper()
	select {
	case <-got:
	case <-time.After(2 * time.Second):
		t.Fatal("2s 内未收到 webhook 卡片推送")
	}
}
