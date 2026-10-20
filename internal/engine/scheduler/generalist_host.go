package scheduler

// 通用顾问簇（generalist 子包）的宿主接线。
//
// 门面只给**窄接口**（contract.Generalist）——编排面看不到顾问簇的具体类型，
// 顾问面也看不到编排面的具体类型（只经 contract.Flow / contract.Dispatcher /
// contract.Planner）。
//
// 顾问面的跨簇消费者有两处：编排面（通用轨入口）与澄清面（评估模式口径注记）。
// 两处都只认契约，换实现不动调用面。

import (
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/generalist"
)

// Generalist 通用顾问面惰性访问器：零值 Scheduler 也可用（sync.Once 零值即就绪）。
func (s *Scheduler) Generalist() contract.Generalist {
	return s.generalistImpl()
}

// generalistImpl 通用顾问簇的**具体实现**取用口。
//
// 为什么生产调用面只给窄接口（contract.Generalist）而这里给具体类型：跨簇只认契约，
// 具体类型不外泄——但簇内私有方法（如切档面 SwitchPlanToConfirm）没有跨簇调用者，
// 按纪律不进窄接口，故给宿主留一个取具体实现的入口（仓内测试钉簇内私有面时用）。
func (s *Scheduler) generalistImpl() *generalist.Generalist {
	s.gsOnce.Do(func() { s.gs = generalist.New(host{s}) })
	return s.gs
}
