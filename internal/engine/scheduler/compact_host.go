package scheduler

// 上下文打包簇（compact 子包）的宿主接线。
//
// 门面只给**窄接口**（contract.Compactor）——编排面（历史装配 / 覆写前折叠 /
// 报告增量流）与用量面（计价）都经它取，看不到本簇的具体类型。
//
// 「用户输入事件出口」（PublishUserInput 等三个方法）留在宿主根包：它们是**宿主对外
// API**（service 层直接调用），不是上下文打包这件事的一部分。

import (
	"context"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/compact"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
)

// Compactor 上下文打包面惰性访问器：零值 Scheduler 也可用（sync.Once 零值即就绪）。
func (s *Scheduler) Compactor() contract.Compactor {
	s.cxOnce.Do(func() { s.cx = compact.New(host{s}) })
	return s.cx
}

// CompactNow 手动强制压缩一轮（页面「立即压缩」，对标 ZCode /compact 命令）。
//
// 与自动折叠的差别：用户显式动作，无视压力阈值，失败响亮返回（不静默降级不熔断计数）；
// 且无视 CompactThresholdTokens 配置（负=只关自动压力折叠，不剥夺显式操作）。
// running/waiting_approval 拒绝——与编排并发会竞写压缩面。
//
// 返回 (compacted, summary, pendingCount, error)；compacted=false=无待折叠材料。
func (s *Scheduler) CompactNow(ctx context.Context, db *gorm.DB, sessionID string) (bool, string, int, error) {
	return s.Compactor().CompactNow(ctx, db, sessionID)
}
