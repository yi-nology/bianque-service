// 会话任务清单跨副本后端（批次四十九）：TodoStore 的 DB 实现——多副本水平扩展下
// 轮次可能被任一副本认领，进程内清单会随副本漂移丢失；单行落库让任一副本的
// 认领轮读到同一份计划。组合根适配器：把 repo 的行存取翻译成 runner.TodoStore 接口。
// （曾带 ctx 签名与接口不符 + 装配线 `_ = todoStore` 掩盖，跨副本后端实际从未生效——
// 2026-09-24 优化批修正接线并加编译期断言。）
package main

import (
	"context"
	"encoding/json"
	"log"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/engine/runner"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

type dbTodoStore struct{ db *gorm.DB }

// 编译期断言：接口签名漂移立即暴露，不再依赖装配线上的哑元赋值兜底。
var _ runner.TodoStore = dbTodoStore{}

// todoIOTimeout 单行读写超时（接口无 ctx，内部自管）：任务清单是脚手架面，
// DB 抖动不该拖住编排主链路。
const todoIOTimeout = 5 * time.Second

func (s dbTodoStore) Get(sessionID string) []runner.Todo {
	ctx, cancel := context.WithTimeout(context.Background(), todoIOTimeout)
	defer cancel()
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

func (s dbTodoStore) Replace(sessionID string, todos []runner.Todo) []runner.Todo {
	raw, err := json.Marshal(todos)
	if err != nil {
		return todos
	}
	ctx, cancel := context.WithTimeout(context.Background(), todoIOTimeout)
	defer cancel()
	if err := repo.SaveSessionTodoRow(ctx, s.db, &model.SessionTodo{SessionID: sessionID, Todos: string(raw)}); err != nil {
		log.Printf("[todo] 会话 %s 任务清单落库失败（跨副本续跑可能读到旧清单）: %v", sessionID, err)
	}
	return todos
}

func newDBTodoStore(db *gorm.DB) dbTodoStore { return dbTodoStore{db: db} }
