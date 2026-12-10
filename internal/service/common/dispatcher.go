// Package service 业务逻辑层。
package common

import (
	"context"
	"time"

	"github.com/oekit/concurrency/async"
	"github.com/yi-nology/goagent-kernel/scheduling"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/repo"

	"gorm.io/gorm"
)

// DefaultInflight 单副本在飞编排缺省上限（conf scheduler.max_inflight 未配时）：
// 深度诊断单会话可达两位数 LLM 并发，8 个在飞会话已能打满供应商并发配额。
const DefaultInflight = 8

// Dispatcher 会话派发循环（worker 拉起语义，Phase③ WP-C1）：
// 仅 leader 调用 Loop——轮询待编排会话（status=created 且有 admitted 队列行），认领后
// 触发 HandleTask。standalone 模式 isLeader 恒 true。follower 上创建的会话由 leader
// 认领编排。双跑安全：Create 不再直起编排协程，HandleTask 入口的 created→running
// 条件迁移结果被检查（零行即退出）——认领与迁移构成两道互斥。
// 并发闸（max_inflight）：在飞槽位信号量，认领量不超过空闲槽位——告警风暴/自动化
// 批量触发不再无界并发烧 LLM/DB（2026-10-03 会话平面审计）。maxInflight 负数=不限
// （旧行为，tests 直构）。
type Dispatcher struct {
	db         *gorm.DB
	sched      *scheduler.Scheduler
	instanceID string
	isLeader   func() bool
	interval   time.Duration
	log        scheduler.Logger
	slots      chan struct{} // 在飞槽位；nil=不限
}

func NewDispatcher(db *gorm.DB, sched *scheduler.Scheduler, instanceID string, isLeader func() bool, log scheduler.Logger, maxInflight int) *Dispatcher {
	d := &Dispatcher{db: db, sched: sched, instanceID: instanceID, isLeader: isLeader,
		interval: 300 * time.Millisecond, log: log}
	if maxInflight >= 0 {
		if maxInflight == 0 {
			maxInflight = DefaultInflight
		}
		d.slots = make(chan struct{}, maxInflight)
	}
	return d
}

// Loop 阻塞派发循环（ctx 取消退出）。ctx 应携带可观测 callbacks（obsx 注入的 obsCtx），
// 编排内的 LLM usage/trace 依赖它——调用方负责传入。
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
		free := 64 // 不限流形态的单拍认领批量
		if d.slots != nil {
			// 判定面收编 kernel scheduling（批次五百八十五）：与 spawn 容量闸、
			// 排队准入闸共用同一套 Decision/Reason。这里**不落拒绝指标**——它不是
			// 「拒绝一次请求」，而是「本拍不认领」，饱和时每拍都会命中，落指标会把
			// 信号淹成噪音（在途量看 slots 占用即可）。
			if dec := (scheduling.Policy{MaxInFlight: cap(d.slots)}).Decide(0, len(d.slots)); !dec.Admit {
				continue // 在飞已满：本轮不认领，排队会话等下一拍
			}
			free = cap(d.slots) - len(d.slots)
		}
		// 在飞租约续期（M1d 派发站闸，认领前执行）：本副本 running/waiting_approval
		// 行的 lease_until 延长——租约列本批只记录不仲裁（资格判定不动），续期维持
		// 「活持有」语义，为摘 leader 门裁定预留活判据（LeaseUntil 过期=可接管）。
		if err := repo.RenewSessionLeases(ctx, d.db, d.instanceID, repo.ClaimLeaseTTL); err != nil && d.log != nil {
			d.log.Warnf("在飞租约续期失败（下一拍重试）: %v", err)
		}
		claimed, err := repo.ClaimPendingSessions(ctx, d.db, d.instanceID, free)
		if err != nil {
			// 认领失败此前静默 continue：派发停摆（如 DB 抖动）完全不可见。
			if d.log != nil {
				d.log.Errorf("会话认领失败: %v", err)
			}
			continue
		}
	fill:
		for i := range claimed {
			sess := claimed[i]
			if d.slots != nil {
				select {
				case d.slots <- struct{}{}:
				default:
					// 槽位被占（防御：free 计算与填充间引入并发时）。已认领未处理的
					// 会话 owner=本副本，下一拍认领条件（owner='' OR owner=本副本）
					// 仍命中，不会卡死。
					break fill
				}
			}
			async.GoSafeLabeled("dispatcher.handleTask", func() {
				defer func() {
					if d.slots != nil {
						<-d.slots
					}
				}()
				_, _ = d.sched.HandleTask(ctx, &sess)
			})
		}
	}
}
