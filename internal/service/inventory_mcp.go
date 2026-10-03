// MCP 资产面（自 inventory_svc.go 拆出）：server 清单行/风险注解/连接态探针、启停
// （conf 层 vs 运行时两态）、指标预播种与工具清单视图。
package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	ekiterrors "git.enjoye.top/enjoydream/ekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/mcpclient"
	"git.enjoye.top/enjoydream/bianque/internal/metrics"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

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
