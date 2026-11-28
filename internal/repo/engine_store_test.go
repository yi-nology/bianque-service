package repo

// 引擎快照/事件存储（批714）：kernel checkpoint.StoreCAS 与 eventbus.Store
// 的 GORM 实现合规判据。
//
// # 为什么自写判据而不是跑内核套件
//
// checkpoint/eventbus 没有共享套件包（不像 invocationtest/sidetest），判据
// 照契约源码自写（goagent-kernel/checkpoint/cas.go）：
//
//   - SaveIfNewer 仅当已持久化 seq **严格小于**新 seq 才写——首写视作已持久化
//     序号 0，seq>0 的首写总是通过；
//   - Seq==0 一律 ErrStaleSeq 且**不得写入**（v0.33.0 起：seq=0 不是一次真实
//     提交，写成 = 恢复点静默回退）；
//   - Load 无记录 ⇒ ErrNotFound，不得返回 (零值, nil)；
//   - 事件 Insert 返回**存储铸造**的权威游标（自增 ID），单调唯一。
//
// # 夹具
//
// glebarez 内存库 + 两表迁移（与 invocation/effect 夹具同范式；本组用例
// 串行、无并发档，单库单连接语义足够）。

import (
	"context"
	"encoding/json"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/oekit/pkg/errors"

	"github.com/yi-nology/goagent-kernel/checkpoint"
	"github.com/yi-nology/goagent-kernel/contract"
	"github.com/yi-nology/goagent-kernel/eventbus"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// engineStoreDBCounter 内存库名去重计数（DSN 名不能用子测试名）。
var engineStoreDBCounter atomic.Int64

// engineStoreFixture 独立内存库 + 快照/事件两店（每个用例一份，互不污染）。
func engineStoreFixture(t *testing.T) (*gorm.DB, *EngineSnapshotStore, *EngineEventStore) {
	t.Helper()
	dsn := fmt.Sprintf("file:enginestore_%d?mode=memory&cache=shared", engineStoreDBCounter.Add(1))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("开库失败: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("取底层连接失败: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&model.EngineSnapshot{}, &model.EngineEvent{}); err != nil {
		t.Fatalf("建表失败: %v", err)
	}
	return db, NewEngineSnapshotStore(db), NewEngineEventStore(db)
}

// TestEngineSnapshotStoreCAS kernel checkpoint.StoreCAS 契约判据（cas.go 语义）。
func TestEngineSnapshotStoreCAS(t *testing.T) {
	ctx := context.Background()
	_, snaps, _ := engineStoreFixture(t)

	// 首写成功（首写视作已持久化序号 0 ⇒ seq>0 总是通过）。
	if err := snaps.SaveIfNewer(ctx, checkpoint.Snapshot{RunID: "r", Seq: 1, Status: "running"}); err != nil {
		t.Fatalf("首写应成功: %v", err)
	}
	s, err := snaps.Load(ctx, "r")
	if err != nil {
		t.Fatalf("首写后 Load 失败: %v", err)
	}
	if s.RunID != "r" || s.Seq != 1 || s.Status != "running" {
		t.Fatalf("首写内容不符: %+v", s)
	}

	// Seq==0 必拒且不得写入（有记录与无记录两形态都拒——v0.33.0 契约）。
	if err := snaps.SaveIfNewer(ctx, checkpoint.Snapshot{RunID: "r", Seq: 0, Status: "zero"}); !errors.Is(err, checkpoint.ErrStaleSeq) {
		t.Fatalf("Seq==0 应 ErrStaleSeq, got %v", err)
	}
	if err := snaps.SaveIfNewer(ctx, checkpoint.Snapshot{RunID: "r-zero", Seq: 0, Status: "zero"}); !errors.Is(err, checkpoint.ErrStaleSeq) {
		t.Fatalf("无记录 Seq==0 也应 ErrStaleSeq, got %v", err)
	}
	if _, err := snaps.Load(ctx, "r-zero"); !errors.Is(err, checkpoint.ErrNotFound) {
		t.Fatalf("Seq==0 不得落行, got %v", err)
	}

	// 同 seq 重写拒（同键同结果挡不住的陈旧覆盖，CAS 判它陈旧），内容不变。
	if err := snaps.SaveIfNewer(ctx, checkpoint.Snapshot{RunID: "r", Seq: 1, Status: "stale"}); !errors.Is(err, checkpoint.ErrStaleSeq) {
		t.Fatalf("同 seq 重写应 ErrStaleSeq, got %v", err)
	}
	if s, _ := snaps.Load(ctx, "r"); s.Status != "running" {
		t.Fatalf("同 seq 重写不得覆盖, got %+v", s)
	}

	// 低 seq 拒（旧视图慢写的陈旧快照不得盖掉新状态）。
	if err := snaps.SaveIfNewer(ctx, checkpoint.Snapshot{RunID: "r", Seq: 1, Status: "old"}); !errors.Is(err, checkpoint.ErrStaleSeq) {
		t.Fatalf("低 seq 应 ErrStaleSeq, got %v", err)
	}

	// 高 seq 覆盖成功。
	if err := snaps.SaveIfNewer(ctx, checkpoint.Snapshot{RunID: "r", Seq: 2, Status: contract.StatusSucceeded}); err != nil {
		t.Fatalf("高 seq 覆盖应成功: %v", err)
	}
	if s, _ := snaps.Load(ctx, "r"); s.Seq != 2 || s.Status != contract.StatusSucceeded {
		t.Fatalf("覆盖后内容不符: %+v", s)
	}

	// Load 无记录 ⇒ ErrNotFound（不得返回 (零值, nil)）。
	if _, err := snaps.Load(ctx, "r-missing"); !errors.Is(err, checkpoint.ErrNotFound) {
		t.Fatalf("无记录应 ErrNotFound, got %v", err)
	}

	// Done/Fields 开放键 JSON 往返。
	if err := snaps.SaveIfNewer(ctx, checkpoint.Snapshot{
		RunID: "r-open", Seq: 1, Status: "running",
		Done:   []string{"a"},
		Fields: map[string]string{"k": "v"},
	}); err != nil {
		t.Fatalf("开放键首写应成功: %v", err)
	}
	s, err = snaps.Load(ctx, "r-open")
	if err != nil {
		t.Fatalf("开放键 Load 失败: %v", err)
	}
	if len(s.Done) != 1 || s.Done[0] != "a" || s.Fields["k"] != "v" {
		t.Fatalf("Done/Fields 往返不符: done=%v fields=%v", s.Done, s.Fields)
	}
}

// TestEngineSnapshotStorePersistReopen 落行后同库新店实例可读（宿主重启后
// 重开引擎，存储事实跨实例存活——Engine 跨引擎续跑的存储侧前提）。
func TestEngineSnapshotStorePersistReopen(t *testing.T) {
	ctx := context.Background()
	db, snaps, _ := engineStoreFixture(t)
	in := checkpoint.Snapshot{
		RunID: "r-reopen", Seq: 7, Status: contract.StatusSucceeded,
		Done:   []string{"step-1"},
		Fields: map[string]string{"tenant": "t1"},
	}
	if err := snaps.SaveIfNewer(ctx, in); err != nil {
		t.Fatalf("落行失败: %v", err)
	}
	reopened := NewEngineSnapshotStore(db)
	got, err := reopened.Load(ctx, "r-reopen")
	if err != nil {
		t.Fatalf("重开 Load 失败: %v", err)
	}
	if got.RunID != in.RunID || got.Seq != in.Seq || got.Status != in.Status {
		t.Fatalf("重开读回不符: got %+v want %+v", got, in)
	}
	if len(got.Done) != 1 || got.Done[0] != "step-1" || got.Fields["tenant"] != "t1" {
		t.Fatalf("重开开放键读回不符: done=%v fields=%v", got.Done, got.Fields)
	}
}

// TestEngineEventStoreInsert kernel eventbus.Store 写侧判据：Insert 返回
// 权威游标（自增 ID 单调递增），字段原文往返（StepID nil/非 nil 两形态）。
func TestEngineEventStoreInsert(t *testing.T) {
	ctx := context.Background()
	db, _, events := engineStoreFixture(t)
	step := uint64(3)
	in := eventbus.Event{
		SessionID: "sess-e", CaseID: "case-e", StepID: &step,
		Type: "tool_call", Level: "info",
		Payload:    map[string]any{"tool": "echo", "text": "hi"},
		OccurredAt: time.Now(),
	}
	id1, err := events.Insert(ctx, in)
	if err != nil {
		t.Fatalf("Insert 失败: %v", err)
	}
	if id1 == 0 {
		t.Fatal("Insert 应回填权威游标（自增 ID），不得返回 0")
	}
	id2, err := events.Insert(ctx, eventbus.Event{
		SessionID: "sess-e2", Type: "delta", OccurredAt: time.Now(),
	})
	if err != nil {
		t.Fatalf("第二次 Insert 失败: %v", err)
	}
	if id2 <= id1 {
		t.Fatalf("自增 ID 应单调递增: id1=%d id2=%d", id1, id2)
	}

	var row1, row2 model.EngineEvent
	if err := db.Where("id = ?", id1).First(&row1).Error; err != nil {
		t.Fatalf("读回事件 1 失败: %v", err)
	}
	if err := db.Where("id = ?", id2).First(&row2).Error; err != nil {
		t.Fatalf("读回事件 2 失败: %v", err)
	}
	if row1.SessionID != in.SessionID || row1.CaseID != in.CaseID || row1.Type != in.Type || row1.Level != in.Level {
		t.Fatalf("事件 1 字段往返不符: %+v", row1)
	}
	if row1.StepID == nil || *row1.StepID != step {
		t.Fatalf("StepID 非 nil 往返不符: %+v", row1.StepID)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(row1.Payload), &got); err != nil {
		t.Fatalf("Payload 应为 JSON 文本: %v (raw=%q)", err, row1.Payload)
	}
	if got["tool"] != "echo" || got["text"] != "hi" {
		t.Fatalf("Payload 往返不符: %v", got)
	}
	if row2.SessionID != "sess-e2" || row2.Type != "delta" {
		t.Fatalf("事件 2 字段往返不符: %+v", row2)
	}
	if row2.StepID != nil {
		t.Fatalf("StepID 应存 nil: %+v", row2.StepID)
	}
}
