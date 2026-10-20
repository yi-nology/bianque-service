package clarify

// 澄清簇内部单测的最小宿主替身（fake Core）。
//
// 纪律：替身只提供「被测函数真正触及」的能力面——被测的是纯词面判定、模式分诊、
// 反问改写与自主消解，触及不到的面给 nil：调用即 panic，等于「这条路径不该被走到」
// 的硬信号（比返回零值更容易发现回归）。

import (
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
)

// fakeCore 澄清簇的最小宿主替身（deps 可整体替换，用于停用/启用场景）。
type fakeCore struct{ deps *contract.Deps }

func (f fakeCore) Deps() *contract.Deps                    { return f.deps }
func (f fakeCore) Logf(format string, args ...any)         {}
func (f fakeCore) LogWarn(format string, args ...any)      {}
func (f fakeCore) Publisher() contract.Publisher           { return nil }
func (f fakeCore) Dispatcher() contract.Dispatcher         { return nil }
func (f fakeCore) Generalist() contract.Generalist         { return nil }
func (f fakeCore) TargetResolver() contract.TargetResolver { return nil }
