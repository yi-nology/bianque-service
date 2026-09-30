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
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	akskill "git.enjoye.top/enjoydream/agentkit/skill"
	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/mcpclient"
	"git.enjoye.top/enjoydream/bianque/internal/metrics"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/skills"
	ekiterrors "git.enjoye.top/enjoydream/ekit/pkg/errors"
	"gorm.io/gorm"
)

// SkillRow 技能名册行（含解耦 MVP 血缘字段 + 完整版 provides）。
type SkillRow struct {
	Name        string
	Description string
	Mode        string
	Source      string // 来源（领域包名或 _shared）
	UsedBy      []string
	Path        string // SKILL.md 相对路径（内部写回用）
	Version     string
	Maturity    string
	RequiresMCP []skills.MCPDep
	Deprecated  *skills.Deprecated
	Provides    []string // 能力标签（Phase A：仅登记/展示）
}

// McpRow MCP server 清单行。
type McpRow struct {
	Name         string
	Command      string
	Enabled      bool // 有效状态 = 配置启用 ∧ 运行时未禁用
	Overridden   bool // 配置启用但被运行时禁用（页面标记"运行时禁用"）
	ToolNames    []string
	GrantedBy    []string // 授予该 server 的专家（血缘反查）
	UsedBySkills []string // requires_mcp 反查的技能名（血缘）
	// 契约面（Phase B）：声明 vs 授权差集；未声明工具页面灰色 Tag 标出。
	ManifestVersion string   // tool_manifest.version（无清单为空）
	DeclaredTools   []string // 清单声明的工具面
	UndeclaredTools []string // 显式授予但清单未声明（allow 空=全部工具，无法对账不在此列）
	// 状态面（批次五十六 B，对标 ZCode /mcp status）：两态启停外显 + 连接态探针 +
	// 风险徽标（注解推导）。探针惰性——未建连=unknown，不在清单页强拉建连。
	ConfEnabled    bool
	RuntimeEnabled bool
	Status         string // connected|failed|disabled|off|unknown
	Transport      string // stdio|http
	ToolCount      int    // 目录实列工具数（未建连=0）
	LastError      string
	FailureKind    string
	ToolRisks      []ToolRisk // 授予工具的注解风险级（无注解工具不进表）
	HasAuth        bool       // conf 配置了 OAuth2 授权（批次五十六 C）
	AuthURL        string     // authorization_required 时的在途授权 URL
}

// ToolRisk 工具风险级（server:tool → low|medium|high；注解 readOnly→low /
// destructive→high / 其余 medium，对标 ZCode 风险映射）。
type ToolRisk struct {
	Name  string `json:"name"`
	Level string `json:"level"`
}

// MCPStatusProvider 连接态探针注入（run.go 提供池侧实现；nil=状态列全 unknown）。
type MCPStatusProvider func(ctx context.Context, server string) mcpclient.ServerStatus

// InventorySvc 资产盘点（只读为主；唯一写操作=技能 mode 切换写回文件）。
// MCP 工具列不建连——Pool.Tools 懒建连可能被慢 server 拖住（实测 30s+），清单页必须即时；
// 工具列从授予关系推导（allow 空=全部工具）。血缘字段读 LineageHub 单源（未接线时现场构建）。
type InventorySvc struct {
	store      *agents.SnapshotStore
	mcpServers map[string]conf.MCPServer // 配置全集（含 disabled）
	expertsDir string
	db         *gorm.DB
	bus        *eventbus.Bus
	lineage    *LineageHub

	mu *sync.Mutex // 写操作串行（独立锁；批次五十三曾试与 ExpertSvc 共享受挫——持锁调
	// reload/Resync 会自锁死锁；跨服务一致性由 DB 行级 upsert 保最终一致）
	reload func() error // main 注入（mode/正文写回后热生效）
	resync func() error // main 注入（= experts.Resync；MCP 启停后重建视图）
	// packCredTypes / credMissing 凭证平面归属与满足态（插件总览；main 注入，可 nil）
	packCredTypes func() map[string][]string
	credMissing   func(types []string) []string
	// statusFn MCP 连接态探针（批次五十六 B；main 注入池侧实现，可 nil）
	statusFn MCPStatusProvider
}

// NewInventorySvc 构造。
func NewInventorySvc(store *agents.SnapshotStore,
	mcpServers map[string]conf.MCPServer, expertsDir string, db *gorm.DB, bus *eventbus.Bus) *InventorySvc {
	return &InventorySvc{store: store, mcpServers: mcpServers, expertsDir: expertsDir, db: db, bus: bus,
		mu: new(sync.Mutex)}
}

// SetLineageHub 注入血缘中枢（与 ExpertSvc 共享同一实例——反查字段单源）。
func (s *InventorySvc) SetLineageHub(h *LineageHub) { s.lineage = h }

// lineageView 当前血缘：Hub 未接线/未重建时从当前快照现场构建（无清单，降级路径）。
func (s *InventorySvc) lineageView() *Lineage {
	snap := s.store.Load()
	if snap == nil {
		return nil
	}
	if lin := s.lineage.Get(); lin != nil {
		return lin
	}
	return BuildLineage(snap, s.lineage.Manifests())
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

// Skills 技能名册：库元数据 + 被引用专家反查（读 Lineage 单源；覆盖感知）。
func (s *InventorySvc) Skills(ctx context.Context) ([]SkillRow, error) {
	snap := s.store.Load()
	if snap == nil || snap.Skills == nil {
		return nil, fmt.Errorf("引擎快照未就绪")
	}
	usedBy := map[string][]string{}
	if lin := s.lineageView(); lin != nil {
		for n, e := range lin.Skills {
			usedBy[n] = e.UsedBy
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
			Version: meta.Version, Maturity: meta.Maturity,
			RequiresMCP: meta.RequiresMCP, Deprecated: meta.Deprecated,
			Provides: meta.Provides,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// LineageFocus 血缘焦点查询（邻接子图；未知焦点 404 业务错误）。
func (s *InventorySvc) LineageFocus(focus string, depth int) (*LineageFocus, error) {
	lin := s.lineageView()
	if lin == nil {
		return nil, fmt.Errorf("引擎快照未就绪")
	}
	res, ok := lin.Focus(focus, depth)
	if !ok {
		return nil, ekiterrors.NewNotFoundError(fmt.Sprintf("未知血缘焦点: %s（专家 slug / 技能名 / MCP server 名）", focus))
	}
	return res, nil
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
		// 404 语义（实弹审计）：名字打错是用户错误，普通 error 会兜底成 500 + 告警日志。
		return skills.SkillMeta{}, "", ekiterrors.NewNotFoundError("技能 \"" + name + "\" 不存在")
	}
	return snap.Skills.Describe(name), body, nil
}

// writeSkill 技能资产写回公共骨架（SetSkillContent/SetSkillMode 共用，批次二十七收敛）：
// 快照就绪检查 → 定位包内文件 → 持锁（与另一写回面互斥：同文件并发写最后写赢不可接受）
// → 读原文件 → rewrite 改写 → 原子落盘 → 自动 reload 热生效。reloadErrLabel 区分两路
// 的报错文案（「已写入」/「mode 已写入」）。
func (s *InventorySvc) writeSkill(name, reloadErrLabel string, rewrite func(raw string) (string, error)) error {
	snap := s.store.Load()
	if snap == nil || snap.Skills == nil {
		return fmt.Errorf("引擎快照未就绪")
	}
	meta := snap.Skills.Describe(name)
	if meta.Path == "" {
		return fmt.Errorf("技能 %q 无路径（非包资产？）", name)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	abs := filepath.Join(s.expertsDir, filepath.FromSlash(meta.Path))
	raw, err := os.ReadFile(abs)
	if err != nil {
		return fmt.Errorf("读取 %s 失败: %w", meta.Path, err)
	}
	out, err := rewrite(string(raw))
	if err != nil {
		return fmt.Errorf("%s: %w", meta.Path, err)
	}
	if err := writeFileAtomic(abs, []byte(out)); err != nil {
		return fmt.Errorf("写回失败（文件系统只读？）: %w", err)
	}
	if s.reload != nil {
		if err := s.reload(); err != nil {
			return fmt.Errorf("%s已写入但重载失败（下次 reload 生效）: %w", reloadErrLabel, err)
		}
	}
	return nil
}

// SetSkillContent 保存技能正文：读原文件保留 frontmatter 块，替换其后正文 → 写回 → 自动
// reload 热生效。正文改动即时反映（库随快照重建）。
func (s *InventorySvc) SetSkillContent(name, body, operator string) error {
	if err := s.writeSkill(name, "", func(raw string) (string, error) {
		return skills.RewriteBody(raw, body)
	}); err != nil {
		return err
	}
	s.emit(eventbus.EventSkillUpdated, "info", map[string]any{
		"name": name, "kind": "content", "bytes": len(body), "operator": operator,
	})
	return nil
}

// SetSkillMode 切换注入模式（static|on_demand）：写回 SKILL.md frontmatter → 自动 reload。
// 只读文件系统/写失败明确报错（定义层变更，不做 DB 覆盖）。
func (s *InventorySvc) SetSkillMode(ctx context.Context, name, mode, operator string) error {
	if mode != skills.ModeStatic && mode != skills.ModeOnDemand {
		return fmt.Errorf("mode 非法 %q（static|on_demand）", mode)
	}
	if err := s.writeSkill(name, "mode ", func(raw string) (string, error) {
		return skills.RewriteMode(raw, mode)
	}); err != nil {
		return err
	}
	s.emit(eventbus.EventSkillUpdated, "info", map[string]any{
		"name": name, "kind": "mode", "mode": mode, "operator": operator,
	})
	return nil
}

// mode/正文写回已下沉 skills.RewriteMode / skills.RewriteBody（yaml 结构化，保留嵌套字段）。

// skillNameRe 技能名规范 slug（新建技能时硬校验；存量资产不回溯）。
var skillNameRe = regexp.MustCompile(`^[a-z][a-z0-9-]{1,63}$`)

// packNameRe 领域包名规范（CreateSkill 入参硬校验）：与 skillNameRe 同字符集，先于任何
// filepath.Join 做纯字符串校验——../、/、\ 等路径片段天然被拒，封堵 experts 目录外写盘。
var packNameRe = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}$`)

// CreateSkill 新建技能文件：experts/<pack>/skills/<name>/SKILL.md → 自动 reload 热生效。
// pack 为既有领域包（含 pack.yaml）或 _shared；重名/目录冲突显式 409（快照与磁盘双检）。
// description 非空时重写 frontmatter 的 description 行（前端抽屉「描述」框生效）；
// 为空则 content 原样落盘（content 需过 ParseRichFrontmatter 预检）。
func (s *InventorySvc) CreateSkill(pack, name, description, content, operator string) (string, error) {
	if !skillNameRe.MatchString(name) {
		return "", ekiterrors.NewBadRequestError("技能名需匹配 ^[a-z][a-z0-9-]{1,63}$: " + name)
	}
	// pack 格式校验（^[a-z][a-z0-9-]{0,63}$ 或字面量 _shared）：与 slug 校验同为纯参数校验、
	// 先后无语义差异，置于 name 之后仅为保持原校验序列；仍先于一切 Join/Stat，路径遍历不可达。
	if pack != "_shared" && !packNameRe.MatchString(pack) {
		return "", ekiterrors.NewBadRequestError(fmt.Sprintf("领域包名非法（^[a-z][a-z0-9-]{0,63}$ 或 _shared）: %q", pack))
	}
	meta, _, err := akskill.ParseRichFrontmatter(name, content)
	if err != nil {
		return "", ekiterrors.NewBadRequestError("SKILL.md 格式非法: " + err.Error())
	}
	if err := meta.Validate(); err != nil { // 无 frontmatter/枚举非法在此拦下（400）
		return "", ekiterrors.NewBadRequestError("SKILL.md frontmatter 校验失败: " + err.Error())
	}
	if strings.TrimSpace(description) != "" { // description 参数生效：空=沿用 content 自带 frontmatter 值
		rewritten, rerr := rewriteFrontmatterDescription(content, description)
		if rerr != nil {
			return "", ekiterrors.NewBadRequestError("SKILL.md frontmatter 形态非法: " + rerr.Error())
		}
		// 新值原样写入可能产出 YAML 非法行（如半角 ": "），而单个坏技能文件会让整个技能库
		// 加载失败（LoadFromFS 对解析错误硬失败、服务重启即不可用）——写盘前以同款解析器复检。
		if _, _, rerr = akskill.ParseRichFrontmatter(name, rewritten); rerr != nil {
			return "", ekiterrors.NewBadRequestError("description 写入后 frontmatter 非法: " + rerr.Error())
		}
		content = rewritten
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch pack {
	case "_shared":
		if _, err := os.Stat(filepath.Join(s.expertsDir, "_shared")); err != nil {
			return "", ekiterrors.NewNotFoundError("_shared 目录不存在")
		}
	default:
		if _, err := os.Stat(filepath.Join(s.expertsDir, pack, "pack.yaml")); err != nil {
			return "", ekiterrors.NewNotFoundError(fmt.Sprintf("领域包 %q 不存在（缺 pack.yaml）", pack))
		}
	}
	if snap := s.store.Load(); snap != nil && snap.Skills != nil {
		if _, ok := snap.Skills.Body(name); ok {
			return "", ekiterrors.NewConflictError(fmt.Sprintf("技能 %q 已存在", name))
		}
	}
	dir := filepath.Join(s.expertsDir, pack, "skills", name)
	if _, err := os.Stat(dir); err == nil {
		return "", ekiterrors.NewConflictError(fmt.Sprintf("目标目录已存在: %s", filepath.ToSlash(pack)+"/skills/"+name))
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("建目录失败: %w", err)
	}
	if err := writeFileAtomic(filepath.Join(dir, "SKILL.md"), []byte(content)); err != nil {
		return "", fmt.Errorf("写盘失败（文件系统只读？）: %w", err)
	}
	if s.reload != nil {
		if err := s.reload(); err != nil {
			return "", fmt.Errorf("已写入但重载失败（下次 reload 生效）: %w", err)
		}
	}
	s.emit(eventbus.EventSkillUpdated, "info", map[string]any{
		"name": name, "kind": "create", "pack": pack, "operator": operator,
	})
	return filepath.ToSlash(filepath.Join(pack, "skills", name, "SKILL.md")), nil
}

// rewriteFrontmatterDescription 重写 frontmatter 的 description 行（CreateSkill description 参数生效）：
// 定位首个 --- 与次个 --- 之间的 frontmatter 块，description: 行整行替换为 description: <新值>
// （新值含冒号/中文原样写入）；块内无 description 行则在 name: 行后插入。正文（闭栏 --- 之后）
// 原样保留。frontmatter 形态非法（无开栏/未闭合/无 name 与 description 行可落点）返回错误。
func rewriteFrontmatterDescription(content, description string) (string, error) {
	lines := strings.Split(content, "\n")
	start := -1 // 首个 --- 开栏
	for i, ln := range lines {
		if strings.TrimSpace(ln) == "---" {
			start = i
			break
		}
	}
	if start < 0 {
		return "", fmt.Errorf("frontmatter 缺失（无 --- 开栏）")
	}
	end := -1 // 次个 --- 闭栏
	for i := start + 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			end = i
			break
		}
	}
	if end < 0 {
		return "", fmt.Errorf("frontmatter 未闭合（缺 --- 闭栏）")
	}
	descIdx, nameIdx := -1, -1
	for i := start + 1; i < end; i++ {
		switch {
		case strings.HasPrefix(lines[i], "description:") && descIdx < 0:
			descIdx = i
		case strings.HasPrefix(lines[i], "name:") && nameIdx < 0:
			nameIdx = i
		}
	}
	// 描述是单行字段，换行折叠防 frontmatter 键注入：值含 \r\n、\n、\r 时原样写入会
	// 伪造出额外键行（如 "mode: static"）——统一折叠为单个空格、连续空白压成一个；
	// 写盘前仍有 ParseRichFrontmatter 复检兜底，这里闭合语义意外。
	description = strings.Join(strings.Fields(description), " ")
	newLine := "description: " + description
	switch {
	case descIdx >= 0:
		lines[descIdx] = newLine
	case nameIdx >= 0: // 块内无 description 行：紧跟 name: 行插入
		lines = append(lines, "")
		copy(lines[nameIdx+2:], lines[nameIdx+1:])
		lines[nameIdx+1] = newLine
	default:
		return "", fmt.Errorf("frontmatter 缺 name/description 行，无法写入 description")
	}
	return strings.Join(lines, "\n"), nil
}

// ErrConfDisabled server 在配置层已禁用（运行时无法启用——Pool 未装配该 server，需改配置重启）。
var ErrConfDisabled = errors.New("mcp server conf-disabled")

// SetMCPStatusProvider 注入 MCP 连接态探针（批次五十六 B 状态面；run.go 提供池侧
// 实现。nil=清单状态列全 unknown——测试与未装配池的部署形态）。
func (s *InventorySvc) SetMCPStatusProvider(fn MCPStatusProvider) {
	s.statusFn = fn
}

// PreseedMCPToolMetrics 启动期按血缘授予面预播种 MCP 工具指标 0 值序列（批次五十
// 六 C 收尾）：带 label 的 Vec 指标在首个样本前不出现在 /metrics（client_golang
// 语义），而工具面是确定部署清单——播种后 t0 即完整可见。只覆盖 enabled server 的
// 显式授予工具（Unlimited server 无法枚举，首次调用自现）；血缘未就绪时现场构建
// （与 lineageView 同兜底）。幂等，reload 后无需重播（新工具名首调自现）。
func (s *InventorySvc) PreseedMCPToolMetrics() {
	lin := s.lineageView()
	if lin == nil {
		return
	}
	for server, e := range lin.MCPS {
		if cfg, ok := s.mcpServers[server]; !ok || !cfg.IsEnabled() {
			continue
		}
		names := append([]string(nil), e.Tools...)
		sort.Strings(names)
		for _, t := range names {
			if t != "" {
				metrics.PreseedMCPTool(server, t)
			}
		}
	}
}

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

// emit 系统级审计事件（无会话归属；与 ExpertSvc.emit 同语义）——委托系统级统一出口 EmitSystemEvent。
func (s *InventorySvc) emit(typ, level string, payload map[string]any) {
	EmitSystemEvent(context.Background(), s.db, s.bus, typ, level, payload)
}

// McpToolUnlimited 授予关系里 allow 空的标记（该 server 全部工具对该专家可用）。
const McpToolUnlimited = "(全部工具)"

// MCPServers MCP 工具底座清单（只读，不建连）：conf 配置 + 血缘单源（授予/声明依赖/契约面）。
// 声明面 vs 授权面差集在此现算：UndeclaredTools = 显式授予 − 清单声明（灰色 Tag 数据源）。
func (s *InventorySvc) MCPServers(ctx context.Context) ([]McpRow, error) {
	snap := s.store.Load()
	if snap == nil {
		return nil, fmt.Errorf("引擎快照未就绪")
	}
	lin := s.lineageView()
	granted := map[string][]string{}
	toolSet := map[string]map[string]bool{}
	unlimited := map[string]bool{}
	usedBySkill := map[string][]string{}
	declared := map[string][]string{}
	manifestVer := map[string]string{}
	hasManifest := map[string]bool{}
	if lin != nil {
		for server, e := range lin.MCPS {
			granted[server] = e.GrantedBy
			usedBySkill[server] = e.UsedBySkills
			unlimited[server] = e.Unlimited
			if len(e.Tools) > 0 {
				toolSet[server] = map[string]bool{}
				for _, t := range e.Tools {
					toolSet[server][t] = true
				}
			}
			if m := e.Manifest; m != nil {
				hasManifest[server] = true
				manifestVer[server] = m.Version
				for _, t := range m.Tools {
					declared[server] = append(declared[server], t.Name)
				}
				sort.Strings(declared[server])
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
			Enabled:         cfg.IsEnabled() && !runtimeOff, // 有效=配置启用 ∧ 运行时未禁用
			Overridden:      cfg.IsEnabled() && runtimeOff,  // 运行时禁用覆盖了配置启用
			GrantedBy:       granted[n],
			UsedBySkills:    usedBySkill[n],
			ManifestVersion: manifestVer[n],
			DeclaredTools:   declared[n],
			// 状态面（批次五十六 B）：两态启停 + 传输形态。
			ConfEnabled:    cfg.IsEnabled(),
			RuntimeEnabled: !runtimeOff,
			Transport:      "stdio",
		}
		if cfg.URL != "" {
			row.Transport = "http"
		}
		// 连接态探针（惰性：未建连=unknown，不在清单页强拉建连；探活 5s 预算）。
		switch {
		case !cfg.IsEnabled():
			row.Status = "off"
		case runtimeOff:
			row.Status = "disabled"
		case s.statusFn != nil:
			st := s.statusFn(ctx, n)
			row.Status = st.Status
			row.ToolCount = st.ToolCount
			row.LastError = st.LastError
			row.FailureKind = st.FailureKind
			for toolName, level := range st.Risks {
				row.ToolRisks = append(row.ToolRisks, ToolRisk{Name: toolName, Level: level})
			}
			sort.Slice(row.ToolRisks, func(i, j int) bool { return row.ToolRisks[i].Name < row.ToolRisks[j].Name })
			row.AuthURL = st.AuthURL
		default:
			row.Status = "unknown"
		}
		row.HasAuth = cfg.Auth != nil
		for t := range toolSet[n] {
			row.ToolNames = append(row.ToolNames, t)
			if hasManifest[n] && !slices.Contains(declared[n], t) {
				// 显式授予但契约未声明——按清单存在性门控（清单存在但 0 工具声明时全量即差集）
				row.UndeclaredTools = append(row.UndeclaredTools, t)
			}
		}
		sort.Strings(row.ToolNames)
		sort.Strings(row.UndeclaredTools)
		if unlimited[n] {
			row.ToolNames = append(row.ToolNames, McpToolUnlimited)
		}
		sort.Strings(row.GrantedBy)
		out = append(out, row)
	}
	return out, nil
}

// ── 插件总览（插件化可视化页，spec 2026-09-11 插件页）──

// CredentialRequirement requires_credentials 前提的满足态。
type CredentialRequirement struct {
	Type      string `json:"type"`
	Satisfied bool   `json:"satisfied"`
}

// MCPDepView 包级 MCP 依赖。
type MCPDepView struct {
	Name       string `json:"name"`
	MinVersion string `json:"min_version,omitempty"`
}

// PluginView 以领域包为中心的插件总览条目：组成（专家/技能/MCP 清单/凭证类型）
// + 环境前提（依赖与凭证前提的满足态）+ 能力产出。只读聚合，无副作用。
type PluginView struct {
	Name                string                  `json:"name"`
	Dir                 string                  `json:"dir"`
	Version             string                  `json:"version,omitempty"`
	Description         string                  `json:"description,omitempty"`
	APIVersion          int                     `json:"api_version"`
	Experts             []string                `json:"experts"`
	Skills              []string                `json:"skills"`
	Chains              []string                `json:"chains"` // 包声明链 slug（门面第四资产，spec 2026-09-30-chain-skill-pin §4.1）
	MCPManifests        []string                `json:"mcp_manifests"`
	CredentialTypes     []string                `json:"credential_types"`
	RequiresCredentials []CredentialRequirement `json:"requires_credentials"`
	DependsSkills       []string                `json:"depends_skills"`
	DependsMCP          []MCPDepView            `json:"depends_mcp"`
	ProvidesSkills      []string                `json:"provides_skills"`
	ProvidesExperts     []string                `json:"provides_experts"`
	Changelog           string                  `json:"changelog,omitempty"`
}

// SetPackCredentialTypes 注入「包名→分发的凭证类型」读取（凭证 Registry；可 nil）。
func (s *InventorySvc) SetPackCredentialTypes(fn func() map[string][]string) { s.packCredTypes = fn }

// SetCredentialMissing 注入凭证类型缺失检查（requires_credentials 满足态；可 nil=全视为满足）。
func (s *InventorySvc) SetCredentialMissing(fn func(types []string) []string) { s.credMissing = fn }

// Plugins 插件总览聚合：快照 Metas × 技能库 × 血缘清单 × 凭证 Registry。
func (s *InventorySvc) Plugins(ctx context.Context) []PluginView {
	snap := s.store.Load()
	if snap == nil {
		return []PluginView{}
	}
	var packTypes map[string][]string
	if s.packCredTypes != nil {
		packTypes = s.packCredTypes()
	}
	var missing []string
	var allReq []string
	for _, m := range snap.Metas {
		allReq = append(allReq, m.RequiresCredentials...)
	}
	if s.credMissing != nil && len(allReq) > 0 {
		missing = s.credMissing(allReq)
	}
	// 技能按包归属（Path 首段=包目录；_shared=平台级不入插件）
	skillsByPack := map[string][]string{}
	if snap.Skills != nil {
		for _, n := range snap.Skills.Names() {
			d := snap.Skills.Describe(n)
			if i := strings.Index(d.Path, "/"); i > 0 {
				skillsByPack[d.Path[:i]] = append(skillsByPack[d.Path[:i]], n)
			}
		}
	}
	// MCP 契约清单按生效来源归属
	manifestsByPack := map[string][]string{}
	if s.lineage != nil {
		for server, m := range s.lineage.Manifests() {
			if m == nil || m.From == "" || m.From == "_shared" {
				continue
			}
			manifestsByPack[m.From] = append(manifestsByPack[m.From], server)
		}
	}
	// 包声明链按来源包聚合（门面第四资产；custom 链 pack="custom" 不入任何包）
	chainsByPack := map[string][]string{}
	for slug, ch := range snap.Chains {
		if p := ch.Pack(); p != "" && p != "custom" {
			chainsByPack[p] = append(chainsByPack[p], slug)
		}
	}
	isMissing := func(typ string) bool { return slices.Contains(missing, typ) }
	out := make([]PluginView, 0, len(snap.Metas))
	for _, m := range snap.Metas {
		v := PluginView{
			Name: m.Name, Dir: m.Dir, Version: m.Version, Description: m.Description,
			APIVersion:      m.APIVersion,
			Experts:         append([]string(nil), m.Experts...),
			Skills:          skillsByPack[m.Dir],
			Chains:          chainsByPack[m.Dir],
			MCPManifests:    manifestsByPack[m.Dir],
			CredentialTypes: packTypes[m.Dir],
			Changelog:       m.Changelog,
		}
		for _, t := range m.RequiresCredentials {
			v.RequiresCredentials = append(v.RequiresCredentials, CredentialRequirement{Type: t, Satisfied: !isMissing(t)})
		}
		if m.DependsOn != nil {
			for _, d := range m.DependsOn.Skills {
				v.DependsSkills = append(v.DependsSkills, d.Name)
			}
			for _, d := range m.DependsOn.MCP {
				v.DependsMCP = append(v.DependsMCP, MCPDepView{Name: d.Name, MinVersion: d.MinVersion})
			}
		}
		if m.Provides != nil {
			v.ProvidesSkills = append([]string(nil), m.Provides.Skills...)
			v.ProvidesExperts = append([]string(nil), m.Provides.Experts...)
		}
		sort.Strings(v.Skills)
		sort.Strings(v.Chains)
		sort.Strings(v.MCPManifests)
		sort.Strings(v.CredentialTypes)
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
