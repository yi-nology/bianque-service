package repo

// 会话首屏快照的两个取数入口（P2 快照 + 投影 reducer）：
//
// 钉的是**跨会话隔离**，不是「能不能查出来」：
//  1. MaxSessionEventID 只算本会话——用全表最大 id 会把别的会话的进度当成本会话游标
//     （前端 after=它 订阅，会把本会话快照之后的事件整段跳过）；
//  2. 无事件会话返回 0（前端据此走一次单页回填，而不是「已到尾部」）；
//  3. ListApprovalsBySession 不收他会话单据，且**不分状态**（快照要给全部审批卡，
//     过滤状态会让已决策的卡片在首屏消失）；
//  4. 升序（created_at, id）：卡片按时间先后排，同刻用 id 兜定序。
//
// 反向验证（本轮实做）：删掉 MaxSessionEventID 的 WHERE session_id ⇒ 用例 1 必须红；
// 删掉 ListApprovalsBySession 的 WHERE session_id ⇒ 用例 3 必须红。

import (
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// 判据 1+2：本会话最大 id（不是全表最大）；无事件会话 0。
func TestMaxSessionEventID(t *testing.T) {
	db, ctx := repoFixture(t)
	if n, err := MaxSessionEventID(ctx, db, "s1"); err != nil || n != 0 {
		t.Fatalf("无事件会话应返 0: n=%d err=%v", n, err)
	}

	base := time.Now()
	seedEvent(t, db, "s1", "a", base)
	last := seedEvent(t, db, "s1", "b", base.Add(time.Second))
	other := seedEvent(t, db, "s2", "c", base.Add(2*time.Second))

	n, err := MaxSessionEventID(ctx, db, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if n != last.ID {
		t.Fatalf("应取本会话最大 id: got=%d want=%d", n, last.ID)
	}
	if n >= other.ID {
		t.Fatalf("跨会话隔离被破坏：取到了他会话事件 id（got=%d other=%d）", n, other.ID)
	}
	if m, err := MaxSessionEventID(ctx, db, "s2"); err != nil || m != other.ID {
		t.Fatalf("他会话应只看到自己那条: m=%d want=%d err=%v", m, other.ID, err)
	}
	if z, err := MaxSessionEventID(ctx, db, "s-absent"); err != nil || z != 0 {
		t.Fatalf("不存在的会话应返 0: z=%d err=%v", z, err)
	}
}

// 判据 3+4：只收本会话、不分状态、按创建先后升序。
func TestListApprovalsBySession(t *testing.T) {
	db, ctx := repoFixture(t)
	exp := time.Now().Add(time.Hour)
	seedApproval(t, ctx, db, "ap-a1", "s1", "alice", model.ApprovalPending, exp)
	seedApproval(t, ctx, db, "ap-b1", "s2", "bob", model.ApprovalPending, exp)
	seedApproval(t, ctx, db, "ap-a2", "s1", "alice", model.ApprovalApproved, exp)

	got, err := ListApprovalsBySession(ctx, db, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("应只返回本会话 2 条（跨会话隔离）：got=%d %+v", len(got), got)
	}
	if got[0].ApprovalID != "ap-a1" || got[1].ApprovalID != "ap-a2" {
		t.Fatalf("应按创建先后升序: %s, %s", got[0].ApprovalID, got[1].ApprovalID)
	}
	for _, a := range got {
		if a.SessionID != "s1" {
			t.Fatalf("混入他会话单据: %+v", a)
		}
	}
	if got[1].Status != model.ApprovalApproved {
		t.Fatalf("不得按状态过滤（已决策卡片也要进快照）: %+v", got[1])
	}

	none, err := ListApprovalsBySession(ctx, db, "s-absent")
	if err != nil {
		t.Fatal(err)
	}
	if len(none) != 0 {
		t.Fatalf("无审批会话应返空: %+v", none)
	}
}
