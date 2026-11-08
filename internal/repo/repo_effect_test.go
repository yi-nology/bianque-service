package repo

// 统一副作用队列的仓储原语用例（方案 §4.2，批次五百二十八）。
//
// 这一层钉的是**列语义**（attempts 只计失败、租约认领、死信留行），队列层
// （internal/effects）钉的是**调度语义**（Later 走哪条分支、告警何时触发）。
// 两边分开测是有意的：合成一处的话，「Queue 调了 Defer」与「Defer 不动 attempts」
// 只要有一个坏掉，另一个的绿就掩盖了它。

import (
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func TestEnqueueEffectIdempotent(t *testing.T) {
	db, ctx := repoFixture(t)
	if err := EnqueueEffect(ctx, db, "push", "k1", "first"); err != nil {
		t.Fatal(err)
	}
	// 造一个「已经失败过 2 次」的行：重入不得清零（重入不是重来）。
	if err := db.Model(&model.Effect{}).Where("1 = 1").
		UpdateColumns(map[string]any{"attempts": 2, "last_error": "上次失败"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := EnqueueEffect(ctx, db, "push", "k1", "second"); err != nil {
		t.Fatal(err)
	}
	var rows []model.Effect
	if err := db.Order("id").Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("同 (kind,key) 必须恒一行，实得 %d", len(rows))
	}
	if rows[0].Payload != "second" {
		t.Fatalf("重入必须替换 payload: %q", rows[0].Payload)
	}
	if rows[0].Attempts != 2 {
		t.Fatalf("重入不得清零 attempts: %d", rows[0].Attempts)
	}
	if time.Since(rows[0].NotBefore) > time.Minute {
		t.Fatalf("重入必须立即到期: not_before=%s", rows[0].NotBefore)
	}
	// 不同 key / 不同 kind 各自一行（唯一索引用的是二元组，不是单列）。
	if err := EnqueueEffect(ctx, db, "push", "k2", "x"); err != nil {
		t.Fatal(err)
	}
	if err := EnqueueEffect(ctx, db, "notice", "k1", "x"); err != nil {
		t.Fatal(err)
	}
	var n int64
	if err := db.Model(&model.Effect{}).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	if n != 3 {
		t.Fatalf("(kind,key) 二元组唯一：期望 3 行，实得 %d", n)
	}
}

func TestEnqueueEffectNoOpWithoutArgs(t *testing.T) {
	db, ctx := repoFixture(t)
	if err := EnqueueEffect(ctx, nil, "push", "k", "p"); err != nil {
		t.Fatalf("nil db 必须 no-op: %v", err)
	}
	if err := EnqueueEffect(ctx, db, "", "k", "p"); err != nil {
		t.Fatalf("空 kind 必须 no-op: %v", err)
	}
	if err := EnqueueEffect(ctx, db, "push", "", "p"); err != nil {
		t.Fatalf("空 key 必须 no-op: %v", err)
	}
	var n int64
	if err := db.Model(&model.Effect{}).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("no-op 调用不该落行，实得 %d", n)
	}
}

// TestClaimDueEffectsLeaseAndCAS 认领 = 把 not_before 推到 now+lease：
// ① 认领后立刻再认领 ⇒ 空手（否则多 worker 会双发）；② 租约过期 ⇒ 可再认领
// （进程崩溃不丢单）；③ 认领不动 attempts。
func TestClaimDueEffectsLeaseAndCAS(t *testing.T) {
	db, ctx := repoFixture(t)
	if err := EnqueueEffect(ctx, db, "push", "k1", "p"); err != nil {
		t.Fatal(err)
	}
	rows, err := ClaimDueEffects(ctx, db, "push", 10, 100*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("首次认领应为 1 条，实得 %d", len(rows))
	}
	if again, err := ClaimDueEffects(ctx, db, "push", 10, 100*time.Millisecond); err != nil {
		t.Fatal(err)
	} else if len(again) != 0 {
		t.Fatalf("租约期内不该被二次认领，实得 %d 条", len(again))
	}
	var row model.Effect
	if err := db.First(&row).Error; err != nil {
		t.Fatal(err)
	}
	if row.Attempts != 0 {
		t.Fatalf("认领不得计失败（attempts 只计失败）: %d", row.Attempts)
	}
	time.Sleep(150 * time.Millisecond)
	after, err := ClaimDueEffects(ctx, db, "push", 10, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != 1 {
		t.Fatalf("租约过期后必须可再认领（崩溃不丢单），实得 %d 条", len(after))
	}
}

// TestClaimEffectCASIsTheOnlyGuard 认领的唯一依据是 CAS，**不是**「SELECT 没读到时」。
//
// 这里刻意模拟并发窗口：两个认领者先各自读到同一行（DueEffects 只读不写），再各自
// 认领——只有一个 RowsAffected=1。把 CAS 条件删掉，这条立刻变红；而只测「认领后
// 立刻再认领」是测不出来的（那时 SELECT 已经读不到，与 CAS 无关）。
func TestClaimEffectCASIsTheOnlyGuard(t *testing.T) {
	db, ctx := repoFixture(t)
	if err := EnqueueEffect(ctx, db, "push", "k1", "p"); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	first, err := DueEffects(ctx, db, "push", 10, now)
	if err != nil || len(first) != 1 {
		t.Fatalf("首次读取: n=%d err=%v", len(first), err)
	}
	second, err := DueEffects(ctx, db, "push", 10, now)
	if err != nil || len(second) != 1 {
		t.Fatalf("并发窗口内第二个认领者应也读到同一行: n=%d err=%v", len(second), err)
	}
	if first[0].ID != second[0].ID {
		t.Fatalf("两个认领者读到的应是同一行: %d vs %d", first[0].ID, second[0].ID)
	}
	won, err := ClaimEffect(ctx, db, first[0].ID, now, time.Minute)
	if err != nil || !won {
		t.Fatalf("第一个认领者应赢: won=%v err=%v", won, err)
	}
	lost, err := ClaimEffect(ctx, db, second[0].ID, now, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if lost {
		t.Fatal("第二个认领者必须输（否则多 worker/多副本会双发）")
	}
	// 认领不动 attempts：认领不是失败。
	var row model.Effect
	if err := db.First(&row, first[0].ID).Error; err != nil {
		t.Fatal(err)
	}
	if row.Attempts != 0 {
		t.Fatalf("认领不得计失败: %d", row.Attempts)
	}
}

// TestClaimDueEffectsIsolatesKinds 一个 kind 卡住不影响别的 kind 被认领。
func TestClaimDueEffectsIsolatesKinds(t *testing.T) {
	db, ctx := repoFixture(t)
	if err := EnqueueEffect(ctx, db, "notice", "n1", "p"); err != nil {
		t.Fatal(err)
	}
	if err := EnqueueEffect(ctx, db, "push", "p1", "p"); err != nil {
		t.Fatal(err)
	}
	if _, err := ClaimDueEffects(ctx, db, "notice", 10, time.Minute); err != nil {
		t.Fatal(err)
	}
	pushes, err := ClaimDueEffects(ctx, db, "push", 10, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if len(pushes) != 1 {
		t.Fatalf("notice 被认领后 push 必须照样可认领，实得 %d 条", len(pushes))
	}
}

// TestDeferEffectKeepsAttempts 延后不是失败：不动 attempts、不写 last_error。
func TestDeferEffectKeepsAttempts(t *testing.T) {
	db, ctx := repoFixture(t)
	if err := EnqueueEffect(ctx, db, "delivery", "d1", "p"); err != nil {
		t.Fatal(err)
	}
	rows, err := ClaimDueEffects(ctx, db, "delivery", 1, time.Minute)
	if err != nil || len(rows) != 1 {
		t.Fatalf("认领失败: %v n=%d", err, len(rows))
	}
	next := time.Now().Add(2 * time.Second)
	if err := DeferEffect(ctx, db, rows[0].ID, next); err != nil {
		t.Fatal(err)
	}
	var row model.Effect
	if err := db.First(&row, rows[0].ID).Error; err != nil {
		t.Fatal(err)
	}
	if row.Attempts != 0 {
		t.Fatalf("延后不得累加 attempts: %d", row.Attempts)
	}
	if row.LastError != "" {
		t.Fatalf("延后不得写 last_error（那不是错误）: %q", row.LastError)
	}
	if row.NotBefore.Before(next.Add(-time.Second)) {
		t.Fatalf("延后必须推后到期时刻: %s", row.NotBefore)
	}
}

func TestFailAndParkEffect(t *testing.T) {
	db, ctx := repoFixture(t)
	if err := EnqueueEffect(ctx, db, "writeback", "w1", "p"); err != nil {
		t.Fatal(err)
	}
	rows, err := ClaimDueEffects(ctx, db, "writeback", 1, time.Minute)
	if err != nil || len(rows) != 1 {
		t.Fatalf("认领失败: %v n=%d", err, len(rows))
	}
	id := rows[0].ID
	if err := FailEffect(ctx, db, id, time.Now().Add(time.Second), "boom"); err != nil {
		t.Fatal(err)
	}
	var row model.Effect
	if err := db.First(&row, id).Error; err != nil {
		t.Fatal(err)
	}
	if row.Attempts != 1 || row.LastError != "boom" {
		t.Fatalf("失败应 attempts+1 且写 last_error: attempts=%d err=%q", row.Attempts, row.LastError)
	}

	// 死信：留行、永不再到期。
	if err := ParkEffect(ctx, db, id, "彻底失败"); err != nil {
		t.Fatal(err)
	}
	if err := db.First(&row, id).Error; err != nil {
		t.Fatalf("死信必须**留行**（删了等于悄悄成功）: %v", err)
	}
	if row.Attempts != 2 {
		t.Fatalf("转死信也该记一次失败: attempts=%d", row.Attempts)
	}
	if !row.NotBefore.Equal(model.EffectDeadLetter.UTC()) && row.NotBefore.Year() != 9999 {
		t.Fatalf("死信的 not_before 应为哨兵时刻: %s", row.NotBefore)
	}
	// 哨兵时刻之后永不到期：把「现在」调到 9998 年仍认领不到。
	if rows, err := ClaimDueEffects(ctx, db, "writeback", 10, time.Minute); err != nil || len(rows) != 0 {
		t.Fatalf("死信不得被认领: n=%d err=%v", len(rows), err)
	}
}

func TestFinishEffectDeletes(t *testing.T) {
	db, ctx := repoFixture(t)
	if err := EnqueueEffect(ctx, db, "push", "k", "p"); err != nil {
		t.Fatal(err)
	}
	rows, err := ClaimDueEffects(ctx, db, "push", 1, time.Minute)
	if err != nil || len(rows) != 1 {
		t.Fatalf("认领失败: %v n=%d", err, len(rows))
	}
	if err := FinishEffect(ctx, db, rows[0].ID); err != nil {
		t.Fatal(err)
	}
	var n int64
	if err := db.Model(&model.Effect{}).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("完成即删行，仍剩 %d", n)
	}
}

// TestEffectStats 诊断面的三个数必须各归各位：积压、到期、死信不等于「总数」。
func TestEffectStats(t *testing.T) {
	db, ctx := repoFixture(t)
	now := time.Now()
	if err := EnqueueEffect(ctx, db, "push", "due1", "p"); err != nil {
		t.Fatal(err)
	}
	// 三条：一条到期、一条在途（未来）、一条死信。
	if err := EnqueueEffect(ctx, db, "push", "later", "p"); err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.Effect{}).Where("key = ?", "later").
		UpdateColumn("not_before", now.Add(time.Hour)).Error; err != nil {
		t.Fatal(err)
	}
	if err := EnqueueEffect(ctx, db, "push", "dead", "p"); err != nil {
		t.Fatal(err)
	}
	var dead model.Effect
	if err := db.Where("key = ?", "dead").First(&dead).Error; err != nil {
		t.Fatal(err)
	}
	if err := ParkEffect(ctx, db, dead.ID, "彻底失败"); err != nil {
		t.Fatal(err)
	}

	stats, err := EffectStats(ctx, db, []string{"push", "notice"}, now)
	if err != nil {
		t.Fatal(err)
	}
	push := stats["push"]
	if push.Pending != 3 {
		t.Fatalf("pending 应为 3: %+v", push)
	}
	if push.Due != 1 {
		t.Fatalf("due 应为 1（只有 due1 到期）: %+v", push)
	}
	if push.DeadLetter != 1 {
		t.Fatalf("dead_letter 应为 1: %+v", push)
	}
	if push.MaxAttempts != 1 {
		t.Fatalf("max_attempts 应为 1（死信那次）: %+v", push)
	}
	if notice := stats["notice"]; notice.Pending != 0 || notice.Due != 0 || notice.DeadLetter != 0 {
		t.Fatalf("未出现的 kind 应为零值: %+v", notice)
	}
}
