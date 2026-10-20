package pressure

// 压力簇的最小宿主（拆包可测性判据：机制面脱离宿主单测 = 抽取成功）。
import (
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
)

// testHost 最小宿主：只提供装配集、日志出口与事件出口。
type testHost struct {
	deps *contract.Deps
	pub  contract.Publisher
}

func (h testHost) Deps() *contract.Deps {
	if h.deps == nil {
		return &contract.Deps{}
	}
	return h.deps
}

func (h testHost) Logf(string, ...any)    {}
func (h testHost) LogWarn(string, ...any) {}
func (h testHost) Publisher() contract.Publisher {
	return h.pub
}
