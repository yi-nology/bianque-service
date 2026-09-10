// 引擎快照持有点（平台化热替换，spec §4/§7）：注册表+路由表+插拔视图+包元数据的
// 只读切片。读无锁，换整体原子——reload/启停构建新快照后整体 Store，运行中会话继续
// 用旧快照跑完，新意图即时用新快照。
package agents

import (
	"sync/atomic"

	"git.enjoye.top/enjoydream/bianque/internal/skills"
)

// Snapshot 引擎可热替换的只读切片。
type Snapshot struct {
	Reg    *Registry
	Table  *RoutingTable
	Plug   *Plugboard
	Metas  []PackMeta
	Skills *skills.Library // 技能库（reload 随包热替换；nil=无技能）
}

// SnapshotStore 全局唯一快照持有点。
type SnapshotStore struct {
	v atomic.Pointer[Snapshot]
}

// Load 当前快照（可能为 nil——启动装配完成前）。
func (s *SnapshotStore) Load() *Snapshot { return s.v.Load() }

// Store 原子换新。Plug 为 nil 时按全启用兜底（未接插拔的装配路径零成本兼容）。
func (s *SnapshotStore) Store(snap *Snapshot) {
	if snap.Plug == nil {
		snap.Plug = NewPlugboard(snap.Reg.Slugs(), nil)
	}
	s.v.Store(snap)
}
