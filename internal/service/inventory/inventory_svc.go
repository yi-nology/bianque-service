// 资产盘点服务（平台化）：技能独立管理 + MCP 工具底座清单与运行时启停。
// 技能：名册（元数据+被引用专家）+ mode 切换（写回 SKILL.md frontmatter——文件管定义，
// 页面触发写文件后自动 reload 热生效）+ 全文查看/编辑。MCP：清单（conf 配置 + 授予关系
// 反查 + 运行时启停——禁用=派发时工具不可见，Pool 进程不杀；配置层 enabled 仍是硬关）。
package inventory

import (
	"context"
	"os"
	"sync"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/service/content"
	"github.com/yi-nology/goagent-kernel/eventbus"
	"gorm.io/gorm"
)

// InventorySvc 资产盘点（只读为主；唯一写操作=技能 mode 切换写回文件）。
// MCP 工具列不建连——Pool.Tools 懒建连可能被慢 server 拖住（实测 30s+），清单页必须即时；
// 工具列从授予关系推导（allow 空=全部工具）。血缘字段读 LineageHub 单源（未接线时现场构建）。
type InventorySvc struct {
	store      *agents.SnapshotStore
	mcpServers map[string]conf.MCPServer // 配置全集（含 disabled）
	expertsDir string
	db         *gorm.DB
	bus        *eventbus.Bus
	lineage    *content.LineageHub

	mu *sync.Mutex // 写操作串行（独立锁；批次五十三曾试与 ExpertSvc 共享受挫——持锁调
	// reload/Resync 会自锁死锁；跨服务一致性由 DB 行级 upsert 保最终一致）
	reload func() error // main 注入（mode/正文写回后热生效）
	resync func() error // main 注入（= experts.Resync；MCP 启停后重建视图）
	// packCredTypes / credMissing 凭证平面归属与满足态（插件总览；main 注入，可 nil）
	packCredTypes func() map[string][]string
	credMissing   func(types []string) []string
	// statusFn MCP 连接态探针（批次五十六 B；main 注入池侧实现，可 nil）
	statusFn MCPStatusProvider
	// probeFn MCP 主动探测（批次三百二十四；main 注入池侧真实建连+工具明细实现，可 nil）
	probeFn MCPProbeProvider
	// govApply MCP 治理热生效（批次一百八十七；main 注入：重建有效视图→池换面→
	// 更新 experts/inventory 视图→预播种→Resync；可 nil=未装配组合根的测试形态）
	govApply func(ctx context.Context) error
	// credTypeOK 凭证类型存在性（批次一百八十七；main 注入 credReg.Get 投影，可 nil=全放行）
	credTypeOK func(typ string) bool
	// warmupMu / warmupDone 预热完成信号（2026-12-21）：WarmupMCPServers 每次调用重建
	// channel 并在完成时 close；dispatcher 启动前 WaitWarmup 有界等待最近一次完成——
	// 重启后首场会话不因 MCP 惰性建连未完成而拿到残缺工具面
	//（实弹 2026-12-21：pod 启动 46s 即开链 → n1 报 9 项「工具未注册」；2026-11-26 同病）。
	warmupMu   sync.Mutex
	warmupDone chan struct{}
}

// NewInventorySvc 构造。
func NewInventorySvc(store *agents.SnapshotStore,
	mcpServers map[string]conf.MCPServer, expertsDir string, db *gorm.DB, bus *eventbus.Bus) *InventorySvc {
	return &InventorySvc{store: store, mcpServers: mcpServers, expertsDir: expertsDir, db: db, bus: bus,
		mu: new(sync.Mutex)}
}

// SetLineageHub 注入血缘中枢（与 ExpertSvc 共享同一实例——反查字段单源）。
func (s *InventorySvc) SetLineageHub(h *content.LineageHub) { s.lineage = h }

// lineageView 当前血缘：Hub 未接线/未重建时从当前快照现场构建（无清单，降级路径）。
func (s *InventorySvc) lineageView() *content.Lineage {
	snap := s.store.Load()
	if snap == nil {
		return nil
	}
	if lin := s.lineage.Get(); lin != nil {
		return lin
	}
	return content.BuildLineage(snap, s.lineage.Manifests())
}

// SetReload 注入 reload 钩子（mode/正文写回后触发引擎热替换）。
func (s *InventorySvc) SetReload(fn func() error) { s.reload = fn }

// writeFileAtomic 同目录临时文件 + rename 原子替换（实弹审计 Critical）：SKILL.md 直接
// O_TRUNC 原位写，写盘中断（进程被杀/磁盘满）会留下截断文件——frontmatter 残缺时
// LoadFromFS 硬失败整服务拒启，正文截断则半截内容静默成为生效技能并被并发 reload 读到。
func writeFileAtomic(abs string, data []byte) error {
	tmp := abs + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, abs)
}

// SetResync 注入视图重建钩子（MCP 启停后重读 DB 换快照；main 绑 experts.Resync）。
func (s *InventorySvc) SetResync(fn func() error) { s.resync = fn }
