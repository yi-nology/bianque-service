package effects

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// ===== 批次五百四十三：记账写失败不许谎报死信，也不许静默 =====

// 缺口形态：四个落库点（删行 / 记失败 / 延后 / 转死信）失败时各自只打一行 WARN。
// 其中最坏的是转死信：`ParkEffect` 失败之后仍然 `recordParked` 并**发 dead_letter
// 事件**——事件面说「这条效果已永久放弃、报告卡永远发不出去」，而它其实还在队列里，
// 下一个租约到期就会被重试。谎报让排障停在错误结论上。

// injectUpdateFault 只让满足 match 的 UPDATE 失败（模拟库只写不进去）。按 Dest 的
// 赋值表判而不是按表名：`UpdateColumns(map)` 会把 map 放进 Statement.Dest，据此能精确
// 分辨是哪一个落库点（转死信的 not_before 是 9999 哨兵，记失败/延后都不是）。
func injectUpdateFault(t *testing.T, db *gorm.DB, name string, match func(map[string]any) bool) *atomic.Bool {
	t.Helper()
	on := &atomic.Bool{}
	on.Store(true)
	if err := db.Callback().Update().Before("gorm:update").Register(name, func(d *gorm.DB) {
		if !on.Load() || d.Statement == nil {
			return
		}
		m, ok := d.Statement.Dest.(map[string]any)
		if !ok || !match(m) {
			return
		}
		d.AddError(errors.New("注入的写故障: database is locked"))
	}); err != nil {
		t.Fatal(err)
	}
	return on
}

// injectDeleteFault 只让 DELETE 失败。删除组只有 FinishEffect 用，不必再判别。
func injectDeleteFault(t *testing.T, db *gorm.DB, name string) *atomic.Bool {
	t.Helper()
	on := &atomic.Bool{}
	on.Store(true)
	if err := db.Callback().Delete().Before("gorm:delete").Register(name, func(d *gorm.DB) {
		if on.Load() {
			d.AddError(errors.New("注入的写故障: database is locked"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	return on
}

func isParkUpdate(m map[string]any) bool {
	nb, ok := m["not_before"].(time.Time)
	return ok && nb.Equal(model.EffectDeadLetter)
}

// isFailUpdate 认「记失败」这一笔：它写 attempts 且 not_before 是**退避时刻**（普通时间）。
// 认领不写 attempts，延后不写 attempts，转死信的 not_before 是 9999 哨兵——三者都不命中。
func isFailUpdate(m map[string]any) bool {
	if _, hasAttempts := m["attempts"]; !hasAttempts {
		return false
	}
	nb, ok := m["not_before"].(time.Time)
	return ok && !nb.Equal(model.EffectDeadLetter)
}

// 转死信写失败 ⇒ **不许**记 parked、**不许**发 dead_letter 事件（它还没被放弃）。
// 下一轮重试转死信，成功那一次才发事件——于是「已放弃」这句话永远只在真放弃后出现。
func TestParkWriteFailureDoesNotClaimDeadLetter(t *testing.T) {
	db := effectDB(t)
	var alerts []Alert
	q := New(Options{DB: db, AlertAfter: 3, OnAlert: func(a Alert) { alerts = append(alerts, a) }})
	if err := q.Register(KindNotice, func(context.Context, Effect) error {
		return errors.New("网关 502")
	}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := q.Enqueue(ctx, KindNotice, "k1", map[string]string{"m": "通知"}); err != nil {
		t.Fatal(err)
	}
	spec, _ := SpecOf(KindNotice)
	// 把 attempts 拨到「下一次失败就转死信」，省掉五次重试。
	if err := db.Model(&model.Effect{}).Where("1 = 1").
		UpdateColumn("attempts", spec.MaxAttempts-1).Error; err != nil {
		t.Fatal(err)
	}
	fault := injectUpdateFault(t, db, "test:park-fault", isParkUpdate)

	mustRunOnce(t, q, KindNotice)
	if len(alerts) != 0 {
		t.Fatalf("转死信没落库就不许发 dead_letter 事件，实际: %+v", alerts)
	}
	h := healthOf(t, q, KindNotice)
	if h.Parked != 0 {
		t.Fatalf("没落库就不许记 parked: %+v", h)
	}
	if h.StateWriteFailures != 1 {
		t.Fatalf("记账写失败应计 1 次: %+v", h)
	}
	if h.LastStateError == "" {
		t.Fatalf("必须留下最近一次记账失败原因: %+v", h)
	}
	// 结构证据：这一行**没有**变成死信（not_before 仍是租约时刻），所以「已放弃」
	// 这句话当时确实是假的。
	row := onlyRow(t, db)
	if row.NotBefore.Equal(model.EffectDeadLetter) {
		t.Fatalf("注入命中了吗？行已转死信，本用例失去意义: %+v", row)
	}

	// 写恢复：下一轮转死信成功，事件才出现，计数清零。
	fault.Store(false)
	makeDue(t, db)
	mustRunOnce(t, q, KindNotice)
	if len(alerts) != 1 || alerts[0].Reason != AlertDeadLetter {
		t.Fatalf("落库成功后才该发一次 dead_letter: %+v", alerts)
	}
	if alerts[0].Key != "k1" {
		t.Fatalf("死信事件必须带效果键: %+v", alerts[0])
	}
	if h := healthOf(t, q, KindNotice); h.Parked != 1 || h.StateWriteFailures != 0 {
		t.Fatalf("转死信成功后 parked=1 且计数清零: %+v", h)
	}
}

// 送达成功但删行写不进去 ⇒ 每轮重跑（重复送达是「至少一次」的真实代价）。此时
// delivered 照涨是对的，而记账失败必须单独可见——否则「同一张卡发三次」永远查不到原因。
func TestFinishWriteFailureAlertsOnceAndKeepsDelivered(t *testing.T) {
	db := effectDB(t)
	var alerts []Alert
	q := New(Options{DB: db, AlertAfter: 3, OnAlert: func(a Alert) { alerts = append(alerts, a) }})
	if err := q.Register(KindPush, func(context.Context, Effect) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := q.Enqueue(context.Background(), KindPush, "session:s1:final", map[string]string{"m": "卡"}); err != nil {
		t.Fatal(err)
	}
	fault := injectDeleteFault(t, db, "test:finish-fault")
	// 跑到 **4** 次（不是 3 次）：只跑到阈值那一次时，「>= 就告警」与「== 才告警」
	// 产出的告警条数一样多——去重判据得看阈值之后那一轮才分辨得出来。
	for i := 1; i <= 4; i++ {
		makeDue(t, db)
		mustRunOnce(t, q, KindPush)
	}
	if len(alerts) != 1 {
		t.Fatalf("连续 4 次记账写失败应恰好告警一次（阈值那一轮），实际 %d 次: %+v", len(alerts), alerts)
	}
	if alerts[0].Reason != AlertStateWriteFailed || alerts[0].Failures != 3 {
		t.Fatalf("告警形态不符: %+v", alerts[0])
	}
	if alerts[0].Key != "session:s1:final" {
		t.Fatalf("记账失败的告警要带得住是哪条效果: %+v", alerts[0])
	}
	h := healthOf(t, q, KindPush)
	if h.StateWriteFailures != 4 {
		t.Fatalf("记账写失败应计 4 次: %+v", h)
	}
	// 关键对照：**送达是真的发生了三次**。把它记成「没送到」会让收件人明明收到却
	// 被平台当成没发出去，进而触发补推——重复发送的另一种来源。
	if h.Delivered != 4 {
		t.Fatalf("四次 handler 都成功，delivered 应为 4（送达与记账是两件事）: %+v", h)
	}
	if h.ConsecutiveFailures != 0 || h.Alerting {
		t.Fatalf("记账写失败不得计入执行失败: %+v", h)
	}

	// 写恢复：行被删掉，计数清零。
	fault.Store(false)
	makeDue(t, db)
	mustRunOnce(t, q, KindPush)
	var left int64
	if err := db.Model(&model.Effect{}).Count(&left).Error; err != nil {
		t.Fatal(err)
	}
	if left != 0 {
		t.Fatalf("删行成功后队列应清空，实得 %d 行", left)
	}
	if h := healthOf(t, q, KindPush); h.StateWriteFailures != 0 || h.LastStateError == "" {
		t.Fatalf("成功写应清零计数、但保留最近一次原因（历史不是状态）: %+v", h)
	}
}

// 「记失败」这一笔写不进去 ⇒ attempts 不增长，于是**退避与死信判定全部失准**：这一行
// 下个租约到期仍按 attempts=0 重试，永远到不了上限。handler 的失败照样要记（内存面），
// 两者不是一回事——把它记成「没失败」会让连续失败告警也失灵。
func TestFailWriteFailureIsAccounted(t *testing.T) {
	db := effectDB(t)
	var alerts []Alert
	q := New(Options{DB: db, AlertAfter: 3, OnAlert: func(a Alert) { alerts = append(alerts, a) }})
	if err := q.Register(KindNotice, func(context.Context, Effect) error {
		return errors.New("网关 502")
	}); err != nil {
		t.Fatal(err)
	}
	if err := q.Enqueue(context.Background(), KindNotice, "k1", map[string]string{"m": "通知"}); err != nil {
		t.Fatal(err)
	}
	fault := injectUpdateFault(t, db, "test:fail-fault", isFailUpdate)

	mustRunOnce(t, q, KindNotice)
	h := healthOf(t, q, KindNotice)
	if h.StateWriteFailures != 1 {
		t.Fatalf("记失败写不进去也必须计账: %+v", h)
	}
	if h.ConsecutiveFailures != 1 {
		t.Fatalf("handler 确实失败了，执行侧计数照记（与记账失败分开）: %+v", h)
	}
	// 结构后果：attempts 停在 0。这正是「永远到不了死信上限」的来源。
	if row := onlyRow(t, db); row.Attempts != 0 {
		t.Fatalf("注入命中了吗？写失败时 attempts 不该变: %+v", row)
	}
	if len(alerts) != 0 {
		t.Fatalf("单次记账失败不该告警: %+v", alerts)
	}
	fault.Store(false)
}
