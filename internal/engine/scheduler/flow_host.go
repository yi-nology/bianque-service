package scheduler

// 编排簇（flow 子包）的宿主接线。
//
// 门面只给**窄接口**（contract.Flow）——其余簇（治理闭环、裁决、通用顾问、上下文
// 打包、后验校验）都经它取，看不到本簇的具体类型。

import (
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/flow"
)

// flow 惰性访问器：零值 Scheduler 也可用（sync.Once 零值即就绪）。
func (s *Scheduler) flow() *flow.Engine {
	s.flOnce.Do(func() { s.fl = flow.New(host{s}) })
	return s.fl
}
