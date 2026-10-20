package scheduler

// 后验校验簇（后验校验与补救执行）的宿主接线。
//
// 门面只给**窄接口**（contract.Verifier）——治理闭环簇与编排面都经它取，
// 看不到本簇的具体类型。

import (
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/verify"
)

// Verifier 后验校验面惰性访问器：零值 Scheduler 也可用（sync.Once 零值即就绪）。
func (s *Scheduler) Verifier() contract.Verifier {
	s.vfOnce.Do(func() { s.vf = verify.New(host{s}) })
	return s.vf
}
