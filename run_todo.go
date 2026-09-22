// 会话任务清单跨副本后端（批次四十九）：TodoStore 的 PG 实现——多副本水平扩展下
// 轮次可能被任一副本认领，进程内清单会随副本漂移丢失；单行落 PG 让任一副本的
// 认领轮读到同一份计划。组合根适配器：把 repo 的行存取翻译成 runner.TodoStore 接口。
package main

import (
	"context"
	"encoding/json"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/engine/runner"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

type dbTodoStore struct{ db *gorm.DB }

func (s dbTodoStore) Get(ctx context.Context, sessionID string) []runner.Todo {
	row, err := repo.GetSessionTodoRow(ctx, s.db, sessionID)
	if err != nil || row == nil {
		return nil
	}
	var out []runner.Todo
	if err := json.Unmarshal([]byte(row.Todos), &out); err != nil {
		return nil // 畸形数据按空清单降级（与 tools 侧读取语义一致）
	}
	return out
}

func (s dbTodoStore) Replace(ctx context.Context, sessionID string, todos []runner.Todo) []runner.Todo {
	raw, err := json.Marshal(todos)
	if err != nil {
		return todos
	}
	_ = repo.SaveSessionTodoRow(ctx, s.db, &model.SessionTodo{SessionID: sessionID, Todos: string(raw)})
	return todos
}

func newDBTodoStore(db *gorm.DB) dbTodoStore { return dbTodoStore{db: db} }
