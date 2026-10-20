package target

// 目标簇的**最小宿主**（拆包可测性判据：机制面脱离宿主单测 = 抽取成功）。
//
// 迁移前本包的测试靠 `&Scheduler{}` 零值 + `s.targetResolver()` 驱动——
// 那要求目标簇与整个调度器同包。拆包后目标簇只认 contract.Core 契约，
// 测试因此可以用一个十几行的最小宿主驱动——**这正是包边界的价值证明**：
// 目标簇不再需要调度器就能被测。
import (
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
)

// testHost 最小宿主：只提供装配集与日志出口（nil = 静默）。
type testHost struct{ deps *contract.Deps }

func (h testHost) Deps() *contract.Deps {
	if h.deps == nil {
		return &contract.Deps{}
	}
	return h.deps
}

func (h testHost) Logf(string, ...any)    {}
func (h testHost) LogWarn(string, ...any) {}

// testResolver 零装配的目标解析器（等价迁移前的 &Scheduler{} 零值路径）。
func testResolver() *TargetResolver { return New(testHost{}) }
