package scheduler

// 治理闭环簇（plan 子包）的宿主接线。
//
// 门面只给**窄接口**（contract.Planner）——编排面看不到治理簇的具体类型，
// 治理面也看不到编排面的具体类型（只经 contract.Flow / contract.Verifier）。

import (
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/plan"
)

// Planner 治理闭环面惰性访问器：零值 Scheduler 也可用（sync.Once 零值即就绪）。
func (s *Scheduler) Planner() contract.Planner {
	s.plOnce.Do(func() { s.pl = plan.New(host{s}) })
	return s.pl
}
