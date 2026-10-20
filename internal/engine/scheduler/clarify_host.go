package scheduler

// 澄清簇（clarify 子包）的宿主接线。
//
// 门面只给**窄接口**（contract.Clarifier）——编排面（路由决策段 + 模式短路 +
// 督导续跑）看不到澄清簇的具体类型，澄清簇也看不到编排面的具体类型
// （只经 contract.Dispatcher / contract.Generalist / contract.Publisher）。

import (
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/clarify"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
)

// Clarifier 澄清面惰性访问器：零值 Scheduler 也可用（sync.Once 零值即就绪）。
func (s *Scheduler) Clarifier() contract.Clarifier {
	s.clOnce.Do(func() { s.cl = clarify.New(host{s}) })
	return s.cl
}
