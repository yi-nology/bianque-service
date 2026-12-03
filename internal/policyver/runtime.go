package policyver

import "sync/atomic"

// Snapshot 装配期登记的策略快照（版本 + 产生它的面）。
//
// Surface 只读：登记后调用方不得再改其 map/slice（Current 返回的是同一份）。
type Snapshot struct {
	Version Version
	Surface Surface
}

var current atomic.Pointer[Snapshot]

// Set 装配期登记当前策略面。返回版本便于装配日志一行留痕——
// 「这次启动按哪一版授权规则跑」应当能在日志里直接看到，而不是只有出问题时
// 才去诊断包里翻。
func Set(s Surface) Version {
	snap := &Snapshot{Version: s.Version(), Surface: s}
	current.Store(snap)
	return snap.Version
}

// Current 当前策略快照。未装配时 Version 为空（=「没有登记过策略面」，
// 不是某一版策略——调用方用 Version.IsZero 区分）。
func Current() Snapshot {
	if p := current.Load(); p != nil {
		return *p
	}
	return Snapshot{}
}

// Reset 清空登记（用例隔离用；生产路径不调）。
func Reset() { current.Store(nil) }
