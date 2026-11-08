package effects

import (
	"errors"
	"testing"
	"time"
)

// errPlain 普通失败（与 Later 相对）。
var errPlain = errors.New("普通错误")

// TestSpecTableCoversAllKinds specTable 与 kind 常量必须一一对应：
// 新增常量忘了进表 ⇒ 没有并发/退避规格 ⇒ 永远没有 worker 认领（静默积压）。
func TestSpecTableCoversAllKinds(t *testing.T) {
	want := []string{KindNotice, KindRelay, KindDelivery, KindWriteback, KindPush}
	got := Kinds()
	if len(got) != len(want) {
		t.Fatalf("kind 数量: got %v want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("kind 顺序/取值: got %v want %v", got, want)
		}
	}
	for _, s := range Specs() {
		if s.Concurrency < 1 {
			t.Fatalf("%s 并发必须 >=1: %d", s.Kind, s.Concurrency)
		}
		if s.Base <= 0 || s.Max < s.Base {
			t.Fatalf("%s 退避区间非法: base=%s max=%s", s.Kind, s.Base, s.Max)
		}
		if s.MaxAttempts < 1 {
			t.Fatalf("%s 重试上限必须 >=1: %d", s.Kind, s.MaxAttempts)
		}
	}
	// 保序的类别必须 concurrency=1（方案：通知乱序比慢更糟）。
	for _, k := range []string{KindNotice, KindRelay} {
		s, _ := SpecOf(k)
		if s.Concurrency != 1 {
			t.Fatalf("%s 必须保序（concurrency=1），实得 %d", k, s.Concurrency)
		}
	}
}

func TestSpecOfUnknown(t *testing.T) {
	if _, ok := SpecOf("nope"); ok {
		t.Fatal("未登记 kind 必须查不到")
	}
	if _, ok := SpecOf(""); ok {
		t.Fatal("空 kind 必须查不到")
	}
}

func TestBackoff(t *testing.T) {
	push, _ := SpecOf(KindPush) // 2s → 60s
	got := []time.Duration{Backoff(push, 1), Backoff(push, 2), Backoff(push, 3), Backoff(push, 4)}
	want := []time.Duration{2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("第 %d 次退避: got %s want %s", i+1, got[i], want[i])
		}
	}
	if d := Backoff(push, 0); d != push.Base {
		t.Fatalf("attempts<=0 应取 Base: got %s", d)
	}
	if d := Backoff(push, 100); d != push.Max {
		t.Fatalf("退避必须封顶 Max: got %s want %s", d, push.Max)
	}
	if d := Backoff(push, 1<<20); d != push.Max {
		t.Fatalf("极大 attempts 必须直接封顶（不要白跑左移循环）: got %s", d)
	}
	// writeback 是方案里唯一钉了上限的类别：5s→300s ×3。
	wb, _ := SpecOf(KindWriteback)
	if wb.MaxAttempts != 3 {
		t.Fatalf("writeback 重试上限应为 3（方案 §4.2）: got %d", wb.MaxAttempts)
	}
	if d := Backoff(wb, 1); d != 5*time.Second {
		t.Fatalf("writeback 首次退避应为 5s: got %s", d)
	}
}

func TestLaterSemantics(t *testing.T) {
	err := Later(-time.Second) // 负值归一为 0，不许把到期时刻算到过去
	d, ok := IsLater(err)
	if !ok || d != 0 {
		t.Fatalf("Later(-1s) 应归一为 0: got %s ok=%v", d, ok)
	}
	d, ok = IsLater(Later(250 * time.Millisecond))
	if !ok || d != 250*time.Millisecond {
		t.Fatalf("Later 取值: got %s ok=%v", d, ok)
	}
	if _, ok := IsLater(nil); ok {
		t.Fatal("nil 不是 Later")
	}
	if _, ok := IsLater(errPlain); ok {
		t.Fatal("普通错误不是 Later（判定必须走类型，不走文本）")
	}
}
