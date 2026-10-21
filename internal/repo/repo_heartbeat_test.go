package repo

// 实例心跳租约的行为判定（覆盖率补齐批次）：
//
// 钉的是**租约语义**：
//  1. BeatInstance 是 upsert：同一 instance_id 重复打点只刷新 last_beat（幂等，
//     行数不变 = 副本数）；
//  2. ListInstanceBeats 返回 instance_id → last_beat 映射；无行 ⇒ 空映射（非 nil
//     错误）——调用方按「存量副本未打点」回落语义处理。

import (
	"testing"
	"time"
)

func TestBeatInstanceUpsertsLease(t *testing.T) {
	db, ctx := repoFixture(t)
	first := time.Now().Truncate(time.Second)
	if err := BeatInstance(ctx, db, "inst-1", first); err != nil {
		t.Fatal(err)
	}
	beats, err := ListInstanceBeats(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if len(beats) != 1 {
		t.Fatalf("应只有一条心跳: %+v", beats)
	}
	if !beats["inst-1"].Equal(first) {
		t.Fatalf("心跳时刻应如实返回: %v", beats["inst-1"])
	}

	// 重复打点 ⇒ 只刷新 last_beat，行数不变
	second := first.Add(time.Minute)
	if err := BeatInstance(ctx, db, "inst-1", second); err != nil {
		t.Fatal(err)
	}
	beats, err = ListInstanceBeats(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if len(beats) != 1 {
		t.Fatalf("重复打点不得增行（行数=副本数）: %d", len(beats))
	}
	if !beats["inst-1"].Equal(second) {
		t.Fatalf("重复打点应刷新时刻: %v", beats["inst-1"])
	}

	// 第二个副本
	if err := BeatInstance(ctx, db, "inst-2", second); err != nil {
		t.Fatal(err)
	}
	beats, err = ListInstanceBeats(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if len(beats) != 2 {
		t.Fatalf("两副本应两条心跳: %+v", beats)
	}
}

// 判据 2：无心跳行 ⇒ 空映射（不是错误）。
func TestListInstanceBeatsEmptyMap(t *testing.T) {
	db, ctx := repoFixture(t)
	beats, err := ListInstanceBeats(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if beats == nil {
		t.Fatal("无心跳应返空映射（非 nil 错误）")
	}
	if len(beats) != 0 {
		t.Fatalf("无心跳应为空映射: %+v", beats)
	}
}
