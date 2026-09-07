// Package service 业务逻辑层。
package service

import (
	"context"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/repo"

	"gorm.io/gorm"
)

// Dispatcher 会话派发循环（worker 拉起语义，PHASE3_PLAN WP-C1）：
// 仅 leader 调用 Loop——轮询待编排会话（status=created），认领后触发 HandleTask。
// standalone 模式 isLeader 恒 true。follower 上创建的会话由 leader 认领编排。
type Dispatcher struct {
	db         *gorm.DB
	sched      *scheduler.Scheduler
	instanceID string
	isLeader   func() bool
	interval   time.Duration
}

func NewDispatcher(db *gorm.DB, sched *scheduler.Scheduler, instanceID string, isLeader func() bool) *Dispatcher {
	return &Dispatcher{db: db, sched: sched, instanceID: instanceID, isLeader: isLeader, interval: 300 * time.Millisecond}
}

// Loop 阻塞派发循环（ctx 取消退出）。
func (d *Dispatcher) Loop(ctx context.Context) {
	ticker := time.NewTicker(d.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if !d.isLeader() {
			continue
		}
		claimed, err := repo.ClaimPendingSessions(ctx, d.db, d.instanceID, 10)
		if err != nil {
			continue
		}
		for i := range claimed {
			sess := claimed[i]
			input := sess.PendingInput
			go func() {
				_, _ = d.sched.HandleTask(ctx, &sess, input)
			}()
		}
	}
}
