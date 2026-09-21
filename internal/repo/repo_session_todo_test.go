package repo

// 会话任务清单行往返（批次四十九）：跨副本连续性的存储层证明——A 句柄写、B 句柄读，
// JSON 形状与 runner.Todo（content/status 标签）同构。

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func TestSessionTodoRowRoundtrip(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.SessionTodo{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	// 无行 = nil（调用方按空清单降级）
	row, err := GetSessionTodoRow(ctx, db, "s1")
	if err != nil || row != nil {
		t.Fatalf("无行应返回 nil,nil: %v %v", row, err)
	}

	// 写（A 句柄视角：JSON 形状与 runner.Todo 同构）
	raw := `[{"content":"采集证据","status":"done"},{"content":"定论根因","status":"in_progress"}]`
	if err := SaveSessionTodoRow(ctx, db, &model.SessionTodo{SessionID: "s1", Todos: raw}); err != nil {
		t.Fatal(err)
	}

	// B 句柄读（另一存储实例/另一副本的同语义读法）
	row2, err := GetSessionTodoRow(ctx, db, "s1")
	if err != nil || row2 == nil {
		t.Fatalf("读失败: %v %v", row2, err)
	}
	var parsed []struct {
		Content string `json:"content"`
		Status  string `json:"status"`
	}
	if err := json.Unmarshal([]byte(row2.Todos), &parsed); err != nil || len(parsed) != 2 {
		t.Fatalf("解析异常: %v %v", err, parsed)
	}
	if parsed[0].Content != "采集证据" || parsed[1].Status != "in_progress" {
		t.Fatalf("内容不符: %+v", parsed)
	}

	// 覆写（upsert 单行不增殖）
	if err := SaveSessionTodoRow(ctx, db, &model.SessionTodo{SessionID: "s1", Todos: `[{"content":"新计划","status":"pending"}]`}); err != nil {
		t.Fatal(err)
	}
	var n int64
	db.Model(&model.SessionTodo{}).Where("session_id = ?", "s1").Count(&n)
	if n != 1 {
		t.Fatalf("覆写应保持单行: %d", n)
	}

	// 删除
	if err := DeleteSessionTodoRow(ctx, db, "s1"); err != nil {
		t.Fatal(err)
	}
	if row, _ := GetSessionTodoRow(ctx, db, "s1"); row != nil {
		t.Fatal("删除后应为空")
	}
}
