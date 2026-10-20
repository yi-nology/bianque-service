package verify

// 后验校验簇内部单测的最小宿主替身（fake Core）。
//
// 纪律：替身只提供「被测函数真正触及」的能力面——触及不到的面给 nil：调用即 panic，
// 等于「这条路径不该被走到」的硬信号。

import (
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
)

// fakeCore 后验校验簇的最小宿主替身。
type fakeCore struct{ deps *contract.Deps }

func (f fakeCore) Deps() *contract.Deps               { return f.deps }
func (f fakeCore) Logf(format string, args ...any)    {}
func (f fakeCore) LogWarn(format string, args ...any) {}
func (f fakeCore) Publisher() contract.Publisher      { return nil }
func (f fakeCore) Clarifier() contract.Clarifier      { return nil }
func (f fakeCore) Flow() contract.Flow                { return nil }
func (f fakeCore) Queue() contract.Queue              { return nil }
