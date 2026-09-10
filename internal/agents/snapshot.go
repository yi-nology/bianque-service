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
	Chains map[string]*ChainDef // 包声明诊断链（dispatch 查表；nil=无链）
	Skills *skills.Library      // 技能库（reload 随包热替换；nil=无技能）
	// SkillsOverride 技能挂摘覆盖（页面运行时组合；key=slug，key 存在即覆盖文件基座，
	// 空数组=显式清空）。nil=无任何覆盖。
	SkillsOverride map[string][]string
	// MCPDisabled MCP server 运行时禁用集（页面启停；派发时工具不可见）。nil=无禁用。
	MCPDisabled map[string]bool
}

// SnapshotStore 全局唯一快照持有点。
type SnapshotStore struct {
	v atomic.Pointer[Snapshot]
}

// Load 当前快照（可能为 nil——启动装配完成前）。
func (s *SnapshotStore) Load() *Snapshot { return s.v.Load() }

// Store 原子换新。Plug 为 nil 时按全启用兜底；Skills 为 nil 时继承旧库
// （快照重建路径漏带字段时的兜底——技能注入不该因启停而静默丢失）。
func (s *SnapshotStore) Store(snap *Snapshot) {
	if snap.Plug == nil {
		snap.Plug = NewPlugboard(snap.Reg.Slugs(), nil)
	}
	if snap.Skills == nil {
		if prev := s.v.Load(); prev != nil {
			snap.Skills = prev.Skills
		}
	}
	if snap.SkillsOverride == nil {
		if prev := s.v.Load(); prev != nil {
			snap.SkillsOverride = prev.SkillsOverride
		}
	}
	if snap.Chains == nil {
		if prev := s.v.Load(); prev != nil {
			snap.Chains = prev.Chains
		}
	}
	if snap.MCPDisabled == nil {
		if prev := s.v.Load(); prev != nil {
			snap.MCPDisabled = prev.MCPDisabled
		}
	}
	s.v.Store(snap)
}
