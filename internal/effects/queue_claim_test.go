package effects

import (
	"context"
	"errors"
	"reflect"
	"sync/atomic"
	"testing"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// ===== 批次五百四十一：认领失败必须进治理面 =====

// 缺口形态：repo.ClaimDueEffects 失败时此前只写一行 WARN。库挂掉的整段时间里队列
// 静默停摆，而 effect_alert 事件面一无所知；诊断面上的 consecutive_failures 也恒为 0
// （压根没执行）——**故障越严重，指标越正常**，这是最难被发现的一种失效。

// effectReadFault 只让「读副作用行」的查询报错（模拟库不可用），其余查询不受影响。
// 按 Dest 类型判而不是按表名：Before("gorm:query") 阶段 Statement.Table 可能还没定
// 下来，按表名判会静默不命中——用例于是假绿（同款注入在批次五百三十九踩过）。
type effectReadFault struct{ on atomic.Bool }

func (f *effectReadFault) enable()  { f.on.Store(true) }
func (f *effectReadFault) disable() { f.on.Store(false) }

func injectEffectReadFault(t *testing.T, db *gorm.DB) *effectReadFault {
	t.Helper()
	f := &effectReadFault{}
	f.enable()
	want := reflect.TypeOf(&[]model.Effect{})
	if err := db.Callback().Query().Before("gorm:query").Register("test:effect-read-fault", func(d *gorm.DB) {
		if d.Statement != nil && reflect.TypeOf(d.Statement.Dest) == want && f.on.Load() {
			d.AddError(errors.New("注入的读故障: connection refused"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	return f
}

// 连续认领失败达阈值 ⇒ 恰好一次 claim_failed；Key 为空（无单条可归因）；之后继续
// 失败不刷屏，但 ClaimAlerting 持续为真——持续可见性落在状态列上，不靠反复发事件。
func TestClaimFailureAlertsOnceAtThreshold(t *testing.T) {
	db := effectDB(t)
	var alerts []Alert
	q := New(Options{DB: db, AlertAfter: 3, OnAlert: func(a Alert) { alerts = append(alerts, a) }})
	if err := q.Register(KindPush, func(context.Context, Effect) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := q.Enqueue(context.Background(), KindPush, "session:s1:final", map[string]string{"m": "卡"}); err != nil {
		t.Fatal(err)
	}
	fault := injectEffectReadFault(t, db)

	for i := 1; i <= 3; i++ {
		if n, err := q.RunOnce(context.Background(), KindPush, 1); err == nil {
			t.Fatalf("第 %d 次认领应报错，实得 n=%d err=nil", i, n)
		}
	}
	if len(alerts) != 1 {
		t.Fatalf("达阈值应恰好告警一次，实际 %d 次: %+v", len(alerts), alerts)
	}
	a := alerts[0]
	if a.Reason != AlertClaimFailed || a.Failures != 3 {
		t.Fatalf("告警形态不符: %+v", a)
	}
	if a.Kind != KindPush || a.Key != "" {
		t.Fatalf("认领失败应归到 kind 且无单条 key（队列级故障）: %+v", a)
	}
	h := healthOf(t, q, KindPush)
	if h.ClaimFailures != 3 || !h.ClaimAlerting {
		t.Fatalf("连续认领失败应记 3 次且处于告警态: %+v", h)
	}
	// 关键：handler 的 streak 不得被认领失败污染（两者不是同一主体的失败）。
	if h.ConsecutiveFailures != 0 || h.Alerting {
		t.Fatalf("认领失败不得计入 handler 连续失败: %+v", h)
	}

	// 继续失败：不重复告警，计数照涨。
	if _, err := q.RunOnce(context.Background(), KindPush, 1); err == nil {
		t.Fatal("第 4 次认领应报错")
	}
	if len(alerts) != 1 {
		t.Fatalf("持续故障不应刷屏，实际 %d 次: %+v", len(alerts), alerts)
	}
	if h := healthOf(t, q, KindPush); h.ClaimFailures != 4 || !h.ClaimAlerting {
		t.Fatalf("第 4 次失败应记 4 且仍在告警态: %+v", h)
	}
	_ = fault
}

// 两种 streak 必须各归各，**双向**都成立：
//
//	认领失败不得累加 handler 的 streak（否则「库抖一下」会让推送的失败数虚高，
//	一次假告警）；认领成功也不得清零 handler 的 streak（否则「库恢复了」会把
//	「刚连续失败三次的推送」一起洗白——恢复判定就成了假的）。
func TestClaimFailureStreakIsSeparateFromHandlerStreak(t *testing.T) {
	db := effectDB(t)
	var alerts []Alert
	var failHandler atomic.Bool
	failHandler.Store(true)
	q := New(Options{DB: db, AlertAfter: 3, OnAlert: func(a Alert) { alerts = append(alerts, a) }})
	if err := q.Register(KindNotice, func(context.Context, Effect) error {
		if failHandler.Load() {
			return errors.New("网关 502")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := q.Enqueue(context.Background(), KindNotice, "k1", map[string]string{"m": "通知"}); err != nil {
		t.Fatal(err)
	}

	// 先攒 2 次 handler 失败（未达阈值）。
	for i := 0; i < 2; i++ {
		makeDue(t, db)
		mustRunOnce(t, q, KindNotice)
	}
	if h := healthOf(t, q, KindNotice); h.ConsecutiveFailures != 2 {
		t.Fatalf("应已攒 2 次 handler 失败: %+v", h)
	}

	// 认领失败 3 次：只该触发 claim_failed，不该把 handler 的 streak 推到阈值。
	fault := injectEffectReadFault(t, db)
	for i := 1; i <= 3; i++ {
		if _, err := q.RunOnce(context.Background(), KindNotice, 1); err == nil {
			t.Fatalf("第 %d 次认领应报错", i)
		}
	}
	if len(alerts) != 1 || alerts[0].Reason != AlertClaimFailed {
		t.Fatalf("只该有 claim_failed 一条告警，实际: %+v", alerts)
	}
	h := healthOf(t, q, KindNotice)
	if h.ConsecutiveFailures != 2 {
		t.Fatalf("认领失败不得累加 handler 的连续失败: %+v", h)
	}
	if !h.ClaimAlerting || h.Alerting {
		t.Fatalf("两种告警态必须各归各: %+v", h)
	}

	// 库恢复：认领成功只清认领 streak。下一次 handler 失败必须**正好**到达阈值——
	// 若两者混在一个 streak 里，这里会变成「认领成功把 handler 计数也清了」而差一次。
	fault.disable()
	makeDue(t, db)
	mustRunOnce(t, q, KindNotice)
	if h := healthOf(t, q, KindNotice); h.ClaimFailures != 0 || h.ClaimAlerting {
		t.Fatalf("认领成功应清零认领 streak: %+v", h)
	}
	if len(alerts) != 2 {
		t.Fatalf("认领恢复后 handler 第 3 次失败应触发 consecutive_failures，实际告警 %d 条: %+v", len(alerts), alerts)
	}
	if alerts[1].Reason != AlertConsecutiveFailures || alerts[1].Failures != 3 {
		t.Fatalf("consecutive_failures 形态不符（streak 被认领失败污染过吗）: %+v", alerts[1])
	}
}

// 停机/取消期间的认领失败不是故障。不做这个豁免，每次滚动重启都会在事件面留一条
// claim_failed，把真正的库故障埋进部署噪声里。
func TestClaimFailureIgnoresCanceledContext(t *testing.T) {
	db := effectDB(t)
	var alerts []Alert
	q := New(Options{DB: db, AlertAfter: 2, OnAlert: func(a Alert) { alerts = append(alerts, a) }})
	if err := q.Register(KindPush, func(context.Context, Effect) error { return nil }); err != nil {
		t.Fatal(err)
	}
	injectEffectReadFault(t, db)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for i := 0; i < 5; i++ {
		if _, err := q.RunOnce(ctx, KindPush, 1); err == nil {
			t.Fatal("库读不出来时应报错")
		}
	}
	if h := healthOf(t, q, KindPush); h.ClaimFailures != 0 || h.ClaimAlerting {
		t.Fatalf("停机期间的认领失败不得计入: %+v", h)
	}
	if len(alerts) != 0 {
		t.Fatalf("停机期间不得告警: %+v", alerts)
	}

	// 反向：同样开着故障、换成长寿命 ctx 就必须记账——否则「从不记账」也能让上面全绿。
	for i := 0; i < 2; i++ {
		if _, err := q.RunOnce(context.Background(), KindPush, 1); err == nil {
			t.Fatal("库读不出来时应报错")
		}
	}
	if h := healthOf(t, q, KindPush); h.ClaimFailures != 2 || !h.ClaimAlerting {
		t.Fatalf("非停机期间必须记账并告警: %+v", h)
	}
	if len(alerts) != 1 || alerts[0].Reason != AlertClaimFailed {
		t.Fatalf("应触发一次 claim_failed: %+v", alerts)
	}
}

// 认领到 0 条也算恢复：0 条证明队列空闲，不证明库坏了。若只在「认领到行」时清零，
// 空闲队列会永远停在「刚失败过」的状态上，而它其实早就好了。
func TestClaimSuccessWithZeroRowsClearsStreak(t *testing.T) {
	db := effectDB(t)
	q := New(Options{DB: db, AlertAfter: 5})
	if err := q.Register(KindPush, func(context.Context, Effect) error { return nil }); err != nil {
		t.Fatal(err)
	}
	fault := injectEffectReadFault(t, db)
	for i := 0; i < 3; i++ {
		if _, err := q.RunOnce(context.Background(), KindPush, 1); err == nil {
			t.Fatal("库读不出来时应报错")
		}
	}
	if h := healthOf(t, q, KindPush); h.ClaimFailures != 3 {
		t.Fatalf("应记 3 次认领失败: %+v", h)
	}
	fault.disable()
	n, err := q.RunOnce(context.Background(), KindPush, 1)
	if err != nil || n != 0 {
		t.Fatalf("空队列应认领 0 条且无错: n=%d err=%v", n, err)
	}
	if h := healthOf(t, q, KindPush); h.ClaimFailures != 0 || h.ClaimAlerting {
		t.Fatalf("认领到 0 条也算恢复: %+v", h)
	}
}
