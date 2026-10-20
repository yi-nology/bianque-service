package generalist

// 通用顾问簇内部单测的最小宿主替身（fake Core）。
//
// 纪律：替身只提供「被测函数真正触及」的能力面——被测的是纯函数与判定面
// （构式判定/缺口钳制/镜头装配/天花板/空 deps 回落），触及不到的面给 nil：
// 调用即 panic，等于「这条路径不该被走到」的硬信号（比返回零值更容易发现回归）。

import (
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
)

// fakeCore 通用顾问簇的最小宿主替身。
type fakeCore struct{ deps *contract.Deps }

func (f fakeCore) Deps() *contract.Deps               { return f.deps }
func (f fakeCore) Logf(format string, args ...any)    {}
func (f fakeCore) LogWarn(format string, args ...any) {}
func (f fakeCore) Publisher() contract.Publisher      { return nil }
func (f fakeCore) Dispatcher() contract.Dispatcher    { return nil }
func (f fakeCore) Flow() contract.Flow                { return nil }
func (f fakeCore) Planner() contract.Planner          { return nil }
