package scheduler

// 收尾簇（finalize 子包）的宿主接线。
//
// 门面只给**窄接口**（contract.Finalizer）——编排面（成功/失败/超时收尾）与恢复面
// （中断路径落终态）都经它取，看不到本簇的具体类型。

import (
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/finalize"
)

// finalize 惰性访问器：零值 Scheduler 也可用（sync.Once 零值即就绪）。
func (s *Scheduler) finalize() *finalize.Finalizer {
	s.fnOnce.Do(func() { s.fn = finalize.New(host{s}) })
	return s.fn
}
