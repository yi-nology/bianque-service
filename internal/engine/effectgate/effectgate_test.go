package effectgate

// 未知态裁决（批695）：Source 映射 / Safe 动作放行 / 变更类不猜 / 静置窗。
//
// 端到端判据在 TestReconcileSettlesSafeUncertain：裁决落库要过内核的动作身份
// 校验（同 Key 同 Resource 同 Payload 同 RetrySafety）——若 Source 没有把 payload
// 原样带回，这一步会以 ErrActionConflict 失败。所以这条用例同时钉住了
// 「model.EffectAction.IDPayload 必须存原文」这条存储契约。

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/oagentkit/goagent-kernel/sideeffect"
	"github.com/oagentkit/goagent-runtime/adjudicate"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

var gateDBCounter atomic.Int64

func newTestStore(t *testing.T) (*repo.EffectStore, *gorm.DB) {
	t.Helper()
	dsn := fmt.Sprintf("file:effectgate_%d?mode=memory&cache=shared", gateDBCounter.Add(1))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("开库失败: %v", err)
	}
	if err := db.AutoMigrate(&model.EffectAction{}, &model.EffectResource{}); err != nil {
		t.Fatalf("建表失败: %v", err)
	}
	return repo.NewEffectStore(db), db
}

// markUnknown 走真实路径制造一条未知态：Acquire → MarkUncertain → Release
// （与 sideeffect.Runner 的失败出口一致：标未知后只放资源闸）。
// backdate>0 时把标记时刻回拨，模拟已过静置窗。
func markUnknown(t *testing.T, store *repo.EffectStore, db *gorm.DB,
	key, resource string, payload []byte, safety sideeffect.RetrySafety, backdate time.Duration) sideeffect.Action {
	t.Helper()
	ctx := context.Background()
	act := sideeffect.Action{Key: sideeffect.Key(key), Resource: resource, Payload: payload, RetrySafety: safety}
	outcome, lease, _, err := store.Acquire(ctx, act, time.Minute)
	if err != nil {
		t.Fatalf("Acquire 失败: %v", err)
	}
	if outcome != sideeffect.OutcomeApplied {
		t.Fatalf("Acquire 应授予执行权，got %s", outcome)
	}
	if err := store.MarkUncertain(ctx, act, lease, "测试：模拟施加失败且结果未知"); err != nil {
		t.Fatalf("MarkUncertain 失败: %v", err)
	}
	if err := store.Release(ctx, act, lease); err != nil {
		t.Fatalf("Release 失败: %v", err)
	}
	if backdate > 0 {
		ms := time.Now().Add(-backdate).UnixMilli()
		if err := db.Model(&model.EffectAction{}).Where("key = ?", key).
			Update("uncertain_at", ms).Error; err != nil {
			t.Fatalf("回拨标记时刻失败: %v", err)
		}
	}
	return act
}

// TestReconcileSettlesSafeUncertain 只读/幂等动作：未知 ⇒ 按未生效放行重试。
func TestReconcileSettlesSafeUncertain(t *testing.T) {
	store, db := newTestStore(t)
	act := markUnknown(t, store, db, "call-safe", "s1#step:1/echo",
		[]byte(`{"q":1}`), sideeffect.RetrySafetySafe, 10*time.Minute)

	gate, err := New(store, nil)
	if err != nil {
		t.Fatalf("装配失败: %v", err)
	}
	st, err := gate.ReconcileOnce(context.Background())
	if err != nil {
		t.Fatalf("裁决失败: %v", err)
	}
	if st.Scanned != 1 || st.Settled != 1 || st.Failures != 0 {
		t.Fatalf("裁决统计不符：scanned=%d settled=%d failures=%d", st.Scanned, st.Settled, st.Failures)
	}
	// 未知已清除 ⇒ 同一动作重新可执行（Safe 动作本来就允许重试）。
	outcome, _, _, err := store.Acquire(context.Background(), act, time.Minute)
	if err != nil || outcome != sideeffect.OutcomeApplied {
		t.Fatalf("裁决后应重新可执行：outcome=%s err=%v", outcome, err)
	}
}

// TestReconcileSkipsUnsafeUncertain 变更类动作：裁决器不猜，未知态保持阻塞。
func TestReconcileSkipsUnsafeUncertain(t *testing.T) {
	store, db := newTestStore(t)
	act := markUnknown(t, store, db, "call-mut", "s1#step:1/shell_exec",
		[]byte(`{"cmd":"rm -rf /tmp/x"}`), sideeffect.RetrySafetyUnknown, 10*time.Minute)

	gate, err := New(store, nil)
	if err != nil {
		t.Fatalf("装配失败: %v", err)
	}
	st, err := gate.ReconcileOnce(context.Background())
	if err != nil {
		t.Fatalf("裁决失败: %v", err)
	}
	if st.Scanned != 1 || st.Skipped != 1 || st.Settled != 0 {
		t.Fatalf("变更类应 skipped 不落裁决：scanned=%d skipped=%d settled=%d", st.Scanned, st.Skipped, st.Settled)
	}
	outcome, _, _, err := store.Acquire(context.Background(), act, time.Minute)
	if err != nil {
		t.Fatalf("Acquire 失败: %v", err)
	}
	if outcome != sideeffect.OutcomeUncertain {
		t.Fatalf("未知态不得被放行：outcome=%s", outcome)
	}
}

// TestGraceWindow 静置窗内的未知态不参与本轮裁决。
func TestGraceWindow(t *testing.T) {
	store, db := newTestStore(t)
	_ = markUnknown(t, store, db, "call-fresh", "s1#step:2/echo",
		[]byte(`{}`), sideeffect.RetrySafetySafe, 0) // 刚刚标记

	gate, err := New(store, nil) // 缺省 grace=5m
	if err != nil {
		t.Fatalf("装配失败: %v", err)
	}
	st, err := gate.ReconcileOnce(context.Background())
	if err != nil {
		t.Fatalf("裁决失败: %v", err)
	}
	if st.Scanned != 0 {
		t.Fatalf("静置窗内不应被枚举：scanned=%d", st.Scanned)
	}
}

// TestSafeResolverDirect 裁决器语义（不经存储）：Safe 认、Unknown/Unsafe 不认。
func TestSafeResolverDirect(t *testing.T) {
	ctx := context.Background()
	if _, ok, err := (SafeActionResolver{}).Resolve(ctx, adjudicate.Item{
		Action: sideeffect.Action{RetrySafety: sideeffect.RetrySafetySafe},
	}); !ok || err != nil {
		t.Fatalf("Safe 动作应被裁决：ok=%v err=%v", ok, err)
	}
	for _, safety := range []sideeffect.RetrySafety{sideeffect.RetrySafetyUnknown, sideeffect.RetrySafetyUnsafe} {
		if _, ok, err := (SafeActionResolver{}).Resolve(ctx, adjudicate.Item{
			Action: sideeffect.Action{RetrySafety: safety},
		}); ok || err != nil {
			t.Fatalf("变更类动作不得裁决：safety=%v ok=%v err=%v", safety, ok, err)
		}
	}
}
