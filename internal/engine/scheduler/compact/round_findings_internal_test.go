package compact

// 压缩面「本轮工具关键发现」精选单测（批次二百八十六）：轮次锚点过滤（turn_started
// 之前的事件不入槽）、异常标记命中/良性排除、条数上限取最新、无锚点宁可不折。
//
// 拆包纪律：跨包的 _test.go 不可互相 import，故开库夹具与根包 compact 夹具**同源
// 复制**（被测行为仍只有一份——模型表结构；复制的是开库动作）。

import (
	"context"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/oagentkit/goagent-kernel/eventbus"
)

// findingsTestDB 压缩面单测的内存库（与根包 compact 夹具同源）。
func findingsTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("打开内存库失败: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.Session{}, &model.FinalizeOutbox{}, &model.SessionCompact{}, &model.CaseStep{}, &model.Event{}); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	return db
}

// insertFindingsEvent 按序落一条事件（id 自增=时序锚点语义与生产一致）。
func insertFindingsEvent(t *testing.T, db *gorm.DB, sessionID, typ, payload string) {
	t.Helper()
	row := &model.Event{SessionID: sessionID, CaseID: "c1", Type: typ, Level: "info",
		Payload: repo.MustPayload(map[string]any{})}
	if payload != "" {
		row.Payload = []byte(payload)
	}
	if err := repo.InsertEvent(context.Background(), db, row); err != nil {
		t.Fatal(err)
	}
}

func TestRoundToolFindingsSelection(t *testing.T) {
	db := findingsTestDB(t)
	cx := New(fakeCore{deps: &contract.Deps{DB: db}})
	ctx := context.Background()

	// 锚点前事件（上一轮）：异常也不入槽——宁可不折不可错折。
	insertFindingsEvent(t, db, "s1", eventbus.EventToolResult, `{"tool":"get_logs","result":"old error before anchor"}`)
	insertFindingsEvent(t, db, "s1", eventbus.EventTurnStarted, "")
	// 本轮：异常命中（refused/超时）入槽；良性输出不入槽。
	insertFindingsEvent(t, db, "s1", eventbus.EventToolResult, `{"tool":"get_logs","result":"connection refused on 10.0.0.1:5432"}`)
	insertFindingsEvent(t, db, "s1", eventbus.EventToolResult, `{"tool":"get_processes","result":"ps aux 正常进程清单若干行"}`)
	insertFindingsEvent(t, db, "s1", eventbus.EventToolResult, `{"tool":"run_readonly_command","result":"命令超时（timeout 30s）"}`)

	f := cx.roundToolFindings(ctx, db, "s1")
	if len(f) != 2 {
		t.Fatalf("应精选 2 条异常片段，得 %d: %v", len(f), f)
	}
	if !strings.HasPrefix(f[0], "get_logs=") || !strings.Contains(f[0], "refused") {
		t.Errorf("首条应为 get_logs 异常: %q", f[0])
	}
	if !strings.Contains(f[1], "超时") {
		t.Errorf("次条应含超时片段: %q", f[1])
	}
	for _, x := range f {
		if strings.Contains(x, "before anchor") || strings.Contains(x, "正常进程清单") {
			t.Errorf("锚点前/良性输出不得入槽: %q", x)
		}
	}

	// 无锚点（无 turn_started）：宁可不折。
	if got := cx.roundToolFindings(ctx, db, "s2"); got != nil {
		t.Errorf("无轮次锚点应返回空: %v", got)
	}
}

func TestRoundToolFindingsCapTakesLatest(t *testing.T) {
	db := findingsTestDB(t)
	cx := New(fakeCore{deps: &contract.Deps{DB: db}})
	insertFindingsEvent(t, db, "s1", eventbus.EventTurnStarted, "")
	for i := 0; i < contract.MaxToolFindings+4; i++ {
		insertFindingsEvent(t, db, "s1", eventbus.EventToolResult,
			`{"tool":"get_logs","result":"error line `+string(rune('A'+i))+`"}`)
	}
	f := cx.roundToolFindings(context.Background(), db, "s1")
	if len(f) != contract.MaxToolFindings {
		t.Fatalf("应钳在 %d 条，得 %d", contract.MaxToolFindings, len(f))
	}
	// 取最新：最旧的 A~D 被裁掉（12 条留后 8 条=E..L）。
	if strings.Contains(f[0], "line A") {
		t.Fatalf("应取最新（裁最旧）: %q", f[0])
	}
	if !strings.Contains(f[len(f)-1], "line L") {
		t.Fatalf("末条应为最新: %q", f[len(f)-1])
	}
}
