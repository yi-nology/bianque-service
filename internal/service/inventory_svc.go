// 资产盘点服务（平台化）：技能独立管理 + MCP 工具底座清单与运行时启停。
// 技能：名册（元数据+被引用专家）+ mode 切换（写回 SKILL.md frontmatter——文件管定义，
// 页面触发写文件后自动 reload 热生效）+ 全文查看/编辑。MCP：清单（conf 配置 + 授予关系
// 反查 + 运行时启停——禁用=派发时工具不可见，Pool 进程不杀；配置层 enabled 仍是硬关）。
package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/logredact"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/skills"
	ekiterrors "git.enjoye.top/enjoydream/ekit/pkg/errors"
	"gorm.io/gorm"
)

// SkillRow 技能名册行。
type SkillRow struct {
	Name        string
	Description string
	Mode        string
	Source      string // 来源（领域包名或 _shared）
	UsedBy      []string
	Path        string // SKILL.md 相对路径（内部写回用）
}

// McpRow MCP server 清单行。
type McpRow struct {
	Name       string
	Command    string
	Enabled    bool   // 有效状态 = 配置启用 ∧ 运行时未禁用
	Overridden bool   // 配置启用但被运行时禁用（页面标记"运行时禁用"）
	ToolNames  []string
	GrantedBy  []string // 授予该 server 的专家（def.Tools 反查）
}

// InventorySvc 资产盘点（只读为主；唯一写操作=技能 mode 切换写回文件）。
// MCP 工具列不建连——Pool.Tools 懒建连可能被慢 server 拖住（实测 30s+），清单页必须即时；
// 工具列从 def.Tools 授予关系推导（allow 空=全部工具）。
type InventorySvc struct {
	store      *agents.SnapshotStore
	mcpServers map[string]conf.MCPServer // 配置全集（含 disabled）
	expertsDir string
	db         *gorm.DB
	bus        *eventbus.Bus

	mu       sync.Mutex    // 写操作串行（与 ExpertSvc 各自为政——跨服务并发由
	// DB 行级 upsert 保证最终一致，视图 Resync 读 DB 全量，无丢写窗口）
	reload   func() error            // main 注入（mode/正文写回后热生效）
	resync   func() error            // main 注入（= experts.Resync；MCP 启停后重建视图）
}

// NewInventorySvc 构造。
func NewInventorySvc(store *agents.SnapshotStore,
	mcpServers map[string]conf.MCPServer, expertsDir string, db *gorm.DB, bus *eventbus.Bus) *InventorySvc {
	return &InventorySvc{store: store, mcpServers: mcpServers, expertsDir: expertsDir, db: db, bus: bus}
}

// SetReload 注入 reload 钩子（mode/正文写回后触发引擎热替换）。
func (s *InventorySvc) SetReload(fn func() error) { s.reload = fn }

// SetResync 注入视图重建钩子（MCP 启停后重读 DB 换快照；main 绑 experts.Resync）。
func (s *InventorySvc) SetResync(fn func() error) { s.resync = fn }

// Skills 技能名册：库元数据 + 被引用专家反查（含页面挂摘覆盖的引用）。
func (s *InventorySvc) Skills(ctx context.Context) ([]SkillRow, error) {
	snap := s.store.Load()
	if snap == nil || snap.Skills == nil {
		return nil, fmt.Errorf("引擎快照未就绪")
	}
	usedBy := map[string][]string{}
	for _, slug := range snap.Reg.Slugs() {
		def, _ := snap.Reg.Get(slug)
		names := def.Skills
		if snap.SkillsOverride != nil {
			if list, ok := snap.SkillsOverride[slug]; ok {
				names = list // 页面覆盖也算"被引用"
			}
		}
		for _, n := range names {
			usedBy[n] = append(usedBy[n], slug)
		}
	}
	var out []SkillRow
	for _, name := range snap.Skills.Names() {
		meta := snap.Skills.Describe(name)
		refs := usedBy[name]
		sort.Strings(refs)
		out = append(out, SkillRow{
			Name: name, Description: meta.Description, Mode: meta.Mode,
			Source: meta.Source, UsedBy: refs, Path: meta.Path,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// SkillParts 技能拆解：元数据 + 可编辑正文（frontmatter 之外的 body；frontmatter 由
// mode 切换管理，编辑器不触碰）。
func (s *InventorySvc) SkillParts(name string) (skills.SkillMeta, string, error) {
	snap := s.store.Load()
	if snap == nil || snap.Skills == nil {
		return skills.SkillMeta{}, "", fmt.Errorf("引擎快照未就绪")
	}
	body, ok := snap.Skills.Body(name)
	if !ok {
		return skills.SkillMeta{}, "", fmt.Errorf("技能 %q 不存在", name)
	}
	return snap.Skills.Describe(name), body, nil
}

// SetSkillContent 保存技能正文：读原文件保留 frontmatter 块，替换其后正文 → 写回 → 自动
// reload 热生效。正文改动即时反映（库随快照重建）。
func (s *InventorySvc) SetSkillContent(name, body string) error {
	snap := s.store.Load()
	if snap == nil || snap.Skills == nil {
		return fmt.Errorf("引擎快照未就绪")
	}
	meta := snap.Skills.Describe(name)
	if meta.Path == "" {
		return fmt.Errorf("技能 %q 无路径（非包资产？）", name)
	}
	s.mu.Lock() // 与 mode 写回互斥：同文件并发写最后写赢不可接受
	defer s.mu.Unlock()
	abs := filepath.Join(s.expertsDir, filepath.FromSlash(meta.Path))
	raw, err := os.ReadFile(abs)
	if err != nil {
		return fmt.Errorf("读取 %s 失败: %w", meta.Path, err)
	}
	content := string(raw)
	var kept []string
	if strings.HasPrefix(content, "---") {
		lines := strings.Split(content, "\n")
		end := -1
		for i := 1; i < len(lines); i++ {
			if strings.TrimSpace(lines[i]) == "---" {
				end = i
				break
			}
		}
		if end < 0 {
			return fmt.Errorf("frontmatter 未闭合，拒绝编辑")
		}
		kept = lines[:end+1] // 保留 frontmatter 围栏
	}
	out := strings.Join(kept, "\n") + "\n\n" + strings.TrimRight(body, "\n") + "\n"
	if err := os.WriteFile(abs, []byte(out), 0o644); err != nil {
		return fmt.Errorf("写回失败（文件系统只读？）: %w", err)
	}
	if s.reload != nil {
		if err := s.reload(); err != nil {
			return fmt.Errorf("已写入但重载失败（下次 reload 生效）: %w", err)
		}
	}
	return nil
}

// SetSkillMode 切换注入模式（static|on_demand）：写回 SKILL.md frontmatter → 自动 reload。
// 只读文件系统/写失败明确报错（定义层变更，不做 DB 覆盖）。
func (s *InventorySvc) SetSkillMode(ctx context.Context, name, mode string) error {
	if mode != skills.ModeStatic && mode != skills.ModeOnDemand {
		return fmt.Errorf("mode 非法 %q（static|on_demand）", mode)
	}
	snap := s.store.Load()
	if snap == nil || snap.Skills == nil {
		return fmt.Errorf("引擎快照未就绪")
	}
	meta := snap.Skills.Describe(name)
	if meta.Path == "" {
		return fmt.Errorf("技能 %q 无路径（非包资产？）", name)
	}
	s.mu.Lock() // 与正文写回/MCP 启停互斥：同文件并发写最后写赢不可接受
	defer s.mu.Unlock()
	abs := filepath.Join(s.expertsDir, filepath.FromSlash(meta.Path))
	raw, err := os.ReadFile(abs)
	if err != nil {
		return fmt.Errorf("读取 %s 失败: %w", meta.Path, err)
	}
	updated, err := rewriteFrontmatterMode(string(raw), mode)
	if err != nil {
		return fmt.Errorf("%s: %w", meta.Path, err)
	}
	if err := os.WriteFile(abs, []byte(updated), 0o644); err != nil {
		return fmt.Errorf("写回失败（文件系统只读？）: %w", err)
	}
	if s.reload != nil {
		if err := s.reload(); err != nil {
			return fmt.Errorf("mode 已写入但重载失败（下次 reload 生效）: %w", err)
		}
	}
	return nil
}

// rewriteFrontmatterMode 替换 frontmatter 里的 mode 行（无则插在 description 行后；
// 无 frontmatter = 不支持，报错）。skills 包 parseFrontmatter 对非法 mode fail-fast，
// 写坏会被 reload 拦下（旧视图继续服务）。
func rewriteFrontmatterMode(content, mode string) (string, error) {
	if !strings.HasPrefix(content, "---") {
		return "", fmt.Errorf("SKILL.md 无 frontmatter，无法切换 mode")
	}
	lines := strings.Split(content, "\n")
	end := -1
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			end = i
			break
		}
	}
	if end < 0 {
		return "", fmt.Errorf("frontmatter 未闭合")
	}
	replaced := false
	for i := 1; i < end; i++ {
		if strings.HasPrefix(strings.TrimSpace(lines[i]), "mode:") {
			lines[i] = "mode: " + mode
			replaced = true
		}
	}
	if !replaced {
		insert := end
		for i := 1; i < end; i++ {
			if strings.HasPrefix(strings.TrimSpace(lines[i]), "description:") {
				insert = i + 1
			}
		}
		lines = append(lines[:insert], append([]string{"mode: " + mode}, lines[insert:]...)...)
	}
	return strings.Join(lines, "\n"), nil
}

// ErrConfDisabled server 在配置层已禁用（运行时无法启用——Pool 未装配该 server，需改配置重启）。
var ErrConfDisabled = errors.New("mcp server conf-disabled")

// SetMCPServerEnabled MCP server 运行时启停：写 DB → Resync（快照/Runner 热替换）→ 审计。
// 仅能禁用配置层已启用的 server（运行时启用 conf-disabled 不可行——Pool 未装配）。
func (s *InventorySvc) SetMCPServerEnabled(ctx context.Context, server string, enabled bool, operator string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg, ok := s.mcpServers[server]
	if !ok {
		return ekiterrors.NewNotFoundError(fmt.Sprintf("未配置的 MCP server: %s", server))
	}
	if enabled && !cfg.IsEnabled() {
		return fmt.Errorf("%w: %s 配置层 enabled=false，运行时无法启用（请改配置重启）", ErrConfDisabled, server)
	}
	row, err := repo.GetMcpToggle(ctx, s.db, server)
	if err != nil {
		return err
	}
	if row == nil {
		row = &model.McpToggle{Server: server}
	}
	row.Disabled = !enabled
	row.UpdatedBy = operator
	row.UpdatedAt = time.Now()
	if err := repo.UpsertMcpToggle(ctx, s.db, row); err != nil {
		return fmt.Errorf("写启停状态失败: %w", err)
	}
	if s.resync != nil {
		if err := s.resync(); err != nil {
			return err
		}
	}
	s.emit("mcp_toggled", "info", map[string]any{
		"server": server, "enabled": enabled, "operator": operator,
	})
	return nil
}

// emit 系统级审计事件（无会话归属；与 ExpertSvc.emit 同语义）。
func (s *InventorySvc) emit(typ, level string, payload map[string]any) {
	if s.bus == nil {
		return
	}
	payload, _ = logredact.RedactValue(payload).(map[string]any)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	row := model.Event{SessionID: "", Type: typ, Level: level,
		Payload: repo.MustPayload(payload), CreatedAt: time.Now()}
	if err := repo.InsertEvent(ctx, s.db, &row); err != nil {
		return
	}
	s.bus.Broadcast(eventbus.Event{
		ID: row.ID, Type: typ, Level: level, Payload: payload, OccurredAt: row.CreatedAt,
	})
}

// McpToolUnlimited 授予关系里 allow 空的标记（该 server 全部工具对该专家可用）。
const McpToolUnlimited = "(全部工具)"

// MCPServers MCP 工具底座清单（只读，不建连）：conf 配置 + 授予关系推导的工具列 +
// 授予专家。运行时启停不做（Pool 无断连 API——启停仍走配置重启，页面明示）。
func (s *InventorySvc) MCPServers(_ context.Context) ([]McpRow, error) {
	snap := s.store.Load()
	if snap == nil {
		return nil, fmt.Errorf("引擎快照未就绪")
	}
	granted := map[string][]string{}
	toolSet := map[string]map[string]bool{}
	unlimited := map[string]bool{}
	for _, slug := range snap.Reg.Slugs() {
		def, _ := snap.Reg.Get(slug)
		for _, g := range def.Tools {
			granted[g.Server] = append(granted[g.Server], slug)
			if toolSet[g.Server] == nil {
				toolSet[g.Server] = map[string]bool{}
			}
			if len(g.Allow) == 0 {
				unlimited[g.Server] = true // allow 空=全部工具
			}
			for _, t := range g.Allow {
				toolSet[g.Server][t] = true
			}
		}
	}
	names := make([]string, 0, len(s.mcpServers))
	for n := range s.mcpServers {
		names = append(names, n)
	}
	sort.Strings(names)
	var out []McpRow
	for _, n := range names {
		cfg := s.mcpServers[n]
		runtimeOff := snap.MCPDisabled[n]
		row := McpRow{
			Name: n, Command: strings.Join(cfg.Command, " "),
			Enabled:    cfg.IsEnabled() && !runtimeOff, // 有效=配置启用 ∧ 运行时未禁用
			Overridden: cfg.IsEnabled() && runtimeOff, // 运行时禁用覆盖了配置启用
			GrantedBy:  granted[n],
		}
		for t := range toolSet[n] {
			row.ToolNames = append(row.ToolNames, t)
		}
		sort.Strings(row.ToolNames)
		if unlimited[n] {
			row.ToolNames = append(row.ToolNames, McpToolUnlimited)
		}
		sort.Strings(row.GrantedBy)
		out = append(out, row)
	}
	return out, nil
}

