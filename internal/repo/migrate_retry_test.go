// retryMigrate 行为测试：双副本并发首启撞 PG 建表唯一约束的收敛语义（pending 账本
// 2026-09-19 登记）——首败重试一次成功/重试仍败返回真实错误/ctx 取消即时中断/首成零重试。
// 并发触发本身有概率性，PG 实弹复验走部署侧双副本首启（杀主实测步骤在 pending 条目）。
package repo

import (
	"context"
	"errors"
	"testing"
	"time"
)

func withFastBackoff(t *testing.T) {
	t.Helper()
	old := migrateRetryBackoff
	migrateRetryBackoff = 5 * time.Millisecond
	t.Cleanup(func() { migrateRetryBackoff = old })
}

func TestRetryMigrate_FirstFailsSecondSucceeds(t *testing.T) {
	withFastBackoff(t)
	calls := 0
	boom := errors.New("duplicate_table: relation already exists")
	err := retryMigrate(context.Background(), func() error {
		calls++
		if calls == 1 {
			return boom
		}
		return nil
	})
	if err != nil {
		t.Fatalf("重试后应成功, got %v", err)
	}
	if calls != 2 {
		t.Fatalf("应恰好调用 2 次, got %d", calls)
	}
}

func TestRetryMigrate_BothFailReturnsLastError(t *testing.T) {
	withFastBackoff(t)
	calls := 0
	first := errors.New("duplicate_table")
	second := errors.New("still broken")
	err := retryMigrate(context.Background(), func() error {
		calls++
		if calls == 1 {
			return first
		}
		return second
	})
	if !errors.Is(err, second) {
		t.Fatalf("应返回第二次的真实错误, got %v", err)
	}
	if calls != 2 {
		t.Fatalf("应恰好调用 2 次不无限重试, got %d", calls)
	}
}

func TestRetryMigrate_FirstSuccessNoRetry(t *testing.T) {
	withFastBackoff(t)
	calls := 0
	err := retryMigrate(context.Background(), func() error {
		calls++
		return nil
	})
	if err != nil || calls != 1 {
		t.Fatalf("首次成功不应重试: err=%v calls=%d", err, calls)
	}
}

func TestRetryMigrate_ContextCanceledDuringBackoff(t *testing.T) {
	withFastBackoff(t)
	migrateRetryBackoff = 5 * time.Second // 长退避，ctx 取消必须即时打断
	calls := 0
	ctx, cancel := context.WithCancel(context.Background())
	err := retryMigrate(ctx, func() error {
		calls++
		if calls == 1 {
			cancel() // 首败后立刻取消，退避等待应返回 ctx.Err()
		}
		return errors.New("duplicate_table")
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("退避中取消应返回 ctx.Err(), got %v", err)
	}
	if calls != 1 {
		t.Fatalf("取消后不应再重试, calls=%d", calls)
	}
}
