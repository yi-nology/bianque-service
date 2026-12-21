// MCP 资产面（自 inventory_svc.go 拆出）：server 清单行/风险注解/连接态探针、启停
// （conf 层 vs 运行时两态）、指标预播种与工具清单视图。
package inventory

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/oekit/concurrency/syncx"
	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/logging"
	"git.enjoye.top/enjoydream/bianque/internal/mcpclient"
	"git.enjoye.top/enjoydream/bianque/internal/metrics"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/common"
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
	// 治理面（批次一百八十七）：包声明溯源+激活位+凭证绑定（生效视图=定义或 DB 覆盖后）。
	FromPack        string   // 声明来源包（空=conf 原生条目，激活归 conf）
	PackActivated   bool     // 包声明 server 激活位（DB 覆盖层 bq_mcp_toggle.pack_activated）
	Credentials     []string // 生效凭证绑定（定义内引用或 DB 覆盖后）
	CredsOverridden bool     // 绑定被 DB 覆盖中（creds_override 非空）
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
var ErrConfDisabled = ekiterrors.New("mcp server conf-disabled")

// SetMCPStatusProvider 注入 MCP 连接态探针（批次五十六 B 状态面；run.go 提供池侧
// 实现。nil=清单状态列全 unknown——测试与未装配池的部署形态）。
func (s *InventorySvc) SetMCPStatusProvider(fn MCPStatusProvider) {
	s.statusFn = fn
}

// McpToolDetail 工具明细（探测面，批次三百二十四）：描述/风险级/输入 schema——
// 清单页目录面只有名字+风险色，明细随主动探测（真实建连）取回。
type McpToolDetail struct {
	Name        string
	Description string
	Risk        string // low|medium|high（注解推导；空=未注解）
	InputSchema string // JSON Schema 原文（eino ToJSONSchema；空=取不到）
}

// McpProbeResult 主动探测结果（ProbeMCPServer → handler 映射 wire 视图）。
type McpProbeResult struct {
	Status      string // connected|failed|unknown|authorization_required
	LastError   string
	FailureKind string
	ToolCount   int
	AuthURL     string
	ElapsedMs   int64
	Tools       []McpToolDetail // connected 且目录列举成功才非空
}

// MCPProbeProvider 主动探测注入（run_services 提供池侧实现：ProbeServerStatusDial
// 真实建连 + pool.Tools 目录明细；nil=探测面未接线，返回 unknown 不报错）。
type MCPProbeProvider func(ctx context.Context, server string) McpProbeResult

// SetMCPProbeProvider 注入主动探测实现（批次三百二十四）。
func (s *InventorySvc) SetMCPProbeProvider(fn MCPProbeProvider) { s.probeFn = fn }

// ProbeMCPServer 主动探测（清单页「探测」按钮，批次三百二十四，对标 octop probe
// 调试闭环）：未知 server 404 语义（名字打错是用户错误，与 SkillParts 同口径）；
// 未接线探测=unknown 不报错（诊断面降级不阻断）。真实建连的预算由调用方 ctx 承担
// （handler 包 20s 超时）——探测路径不自设内层超时，保持 ctx 直通语义。
func (s *InventorySvc) ProbeMCPServer(ctx context.Context, server string) (McpProbeResult, error) {
	if _, ok := s.mcpServers[server]; !ok {
		return McpProbeResult{}, ekiterrors.NewNotFoundError("MCP server \"" + server + "\" 不存在")
	}
	if s.probeFn == nil {
		return McpProbeResult{Status: "unknown"}, nil
	}
	return s.probeFn(ctx, server), nil
}

// WarmupMCPServers 启动/热换面后台预热（批七百零七）：池是新装的，url/stdio server
// 首用才建连（Pool 惰性）——首个诊断会话把「连不上/工具面空」的代价付在用户头上
// （实弹 2026-11-26 43：重启后 kylin-insight 一直 unknown，首场会话拿不到 Kylin 面）。
// 对 enabled server 逐个跑 probeFn（真实建连+tools/list，目录有缓存=重复探测廉价）；
// 单 server 失败只记 Warn 不阻塞（预热是尽力而为，面还是惰性兜底）。4 并发封顶，
// 整体 45s 封顶——预热不挡启动。
func (s *InventorySvc) WarmupMCPServers(ctx context.Context) {
	// 完成信号（先立先 close：probeFn nil 的极简形态也要放行 WaitWarmup 等待者）。
	done := make(chan struct{})
	s.warmupMu.Lock()
	s.warmupDone = done
	s.warmupMu.Unlock()
	defer close(done)
	if s.probeFn == nil {
		return
	}
	names := make([]string, 0, len(s.mcpServers))
	for name, cfg := range s.mcpServers {
		if cfg.IsEnabled() {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	// FanInLimitCtx：受限并发扇出 + panic 收编进槽（替代手写 sem/wg/done 四件套）。
	// 单探针 30s 上界保留；整体 45s 收口窗保留（超时后惰性兜底照旧）。
	probes := make([]string, len(names))
	copy(probes, names)
	slots := syncx.FanInLimitCtx(ctx, len(probes), 4, func(pctx context.Context, i int) (struct{}, error) {
		pctx, cancel := context.WithTimeout(pctx, 30*time.Second)
		defer cancel()
		res := s.probeFn(pctx, probes[i])
		if res.Status == "connected" {
			logging.For("inventory").Infof("MCP 预热 connected: %s（%d 工具）", probes[i], res.ToolCount)
		} else {
			logging.For("inventory").Warnf("MCP 预热未连上: %s status=%s err=%s", probes[i], res.Status, res.LastError)
		}
		return struct{}{}, nil
	})
	_ = slots
}

// WaitWarmup 等待最近一次 MCP 预热完成（或 ctx 截止）。dispatcher 启动前调用
// （有界：context.WithTimeout 50s 由调用方给）：预热是尽力而为——等不到就照旧
// 惰性兜底，不让启动被拖死。
func (s *InventorySvc) WaitWarmup(ctx context.Context) {
	s.warmupMu.Lock()
	ch := s.warmupDone
	s.warmupMu.Unlock()
	if ch == nil {
		return // 预热从未启动（无 probeFn 的极简装配）：无需等待
	}
	select {
	case <-ch:
	case <-ctx.Done():
	}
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
		return ekiterrors.Wrap(err, "写启停状态失败")
	}
	if s.resync != nil {
		// lock-callback: safe 组合根装配为 `experts.Resync`（专家面独立锁）——不取
		// inventory.mu；批次五十三撤销共享互斥后两服务锁互不相干（跨服务一致性由
		// DB 行级 upsert + 快照原子换新保证）。
		if err := s.resync(); err != nil {
			return err
		}
	}
	s.emit("mcp_toggled", "info", map[string]any{
		"server": server, "enabled": enabled, "operator": operator,
	})
	return nil
}

// emit 系统级审计事件（无会话归属；与 ExpertSvc.emit 同语义）——委托系统级统一出口 common.EmitSystemEvent。
func (s *InventorySvc) emit(typ, level string, payload map[string]any) {
	common.EmitSystemEvent(context.Background(), s.db, s.bus, typ, level, payload)
}

// McpGovernanceUpdate MCP 治理变更请求（批次一百八十七）：三轴可选——Activated 仅对
// FromPack 条目有意义（conf 原生条目激活归 conf，拒绝）；Credentials 非 nil=整体替换
// 绑定覆盖；ClearCredentials=true=撤覆盖回定义（与 Credentials 互斥，同传以 Clear 优先）。
type McpGovernanceUpdate struct {
	Activated        *bool
	Credentials      *[]string
	ClearCredentials bool
}

// SetGovApply 注入治理热生效闭包（main 组合根：重建有效视图→池换面→Resync；可 nil=测试形态）。
func (s *InventorySvc) SetGovApply(fn func(ctx context.Context) error) { s.govApply = fn }

// SetCredTypeOK 注入凭证类型存在性检查（激活校验用；可 nil=全放行——未装配凭证平面的部署）。
func (s *InventorySvc) SetCredTypeOK(fn func(typ string) bool) { s.credTypeOK = fn }

// SetMCPConf 更新有效 MCP 配置视图（无锁赋值——调用方须持 s.mu（govApply 在
// SetMCPServerGovernance 锁内被调）或处于 boot 单线程期。共享锁裁定教训：本方法
// 若自取锁，govApply 锁内调用即自锁死锁）。expert_svc.SetMCPConf 同法同步调用。
func (s *InventorySvc) SetMCPConf(m map[string]conf.MCPServer) { s.mcpServers = m }

// SetMCPServerGovernance MCP 治理写面（批次一百八十七）：校验→写 bq_mcp_toggle 覆盖行
// →govApply 热生效（池重建+Resync）→审计事件。激活/绑定变更即热生效，无需重启。
func (s *InventorySvc) SetMCPServerGovernance(ctx context.Context, server string, u McpGovernanceUpdate, operator string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg, ok := s.mcpServers[server]
	if !ok {
		return ekiterrors.NewNotFoundError(fmt.Sprintf("未配置的 MCP server: %s", server))
	}
	if u.Activated != nil && cfg.FromPack == "" {
		return ekiterrors.Newf("server %s 为 conf 原生条目，激活归配置层（改 etc 后重启）", server)
	}
	if u.Credentials != nil {
		if cfg.URL != "" {
			return ekiterrors.Newf("server %s: url 传输不支持凭证引用（密钥走 headers $ENV）", server)
		}
		for _, ref := range *u.Credentials {
			typ, _, _ := strings.Cut(ref, ":")
			// lock-callback: safe 组合根装配为 `credReg.Get(typ)`（只读查类型声明）——
			// 不取 inventory.mu。
			if s.credTypeOK != nil && !s.credTypeOK(typ) {
				return ekiterrors.Newf("凭证引用 %q 类型未声明", ref)
			}
		}
	}
	row, err := repo.GetMcpToggle(ctx, s.db, server)
	if err != nil {
		return err
	}
	if row == nil {
		row = &model.McpToggle{Server: server}
	}
	if u.Activated != nil {
		row.PackActivated = *u.Activated
	}
	if u.ClearCredentials {
		row.CredsOverride = ""
	} else if u.Credentials != nil {
		b, err := json.Marshal(*u.Credentials)
		if err != nil {
			return err
		}
		row.CredsOverride = string(b)
	}
	row.UpdatedBy = operator
	row.UpdatedAt = time.Now()
	if err := repo.UpsertMcpToggle(ctx, s.db, row); err != nil {
		return ekiterrors.Wrap(err, "写治理覆盖失败")
	}
	// govApply 失败不回滚行：boot 与每次 reload 都重放覆盖层（最终一致），错误如实上抛
	if s.govApply != nil {
		// lock-callback: safe 组合根闭包 = 池换面 + `experts.Resync`（专家面独立锁）；
		// inventory 侧只做**无锁赋值** SetMCPConf（见其锁序注释）——全程不取 inventory.mu。
		if err := s.govApply(ctx); err != nil {
			return ekiterrors.Wrap(err, "治理生效失败（覆盖行已落库，reload/重启会重放收敛）")
		}
	}
	s.emit("mcp_governance", "info", map[string]any{
		"server": server, "activated": row.PackActivated,
		"creds_overridden": row.CredsOverride != "", "operator": operator,
	})
	return nil
}

// McpToolUnlimited 授予关系里 allow 空的标记（该 server 全部工具对该专家可用）。
const McpToolUnlimited = "(全部工具)"

// MCPServers MCP 工具底座清单（只读，不建连）：conf 配置 + 血缘单源（授予/声明依赖/契约面）。
// 声明面 vs 授权面差集在此现算：UndeclaredTools = 显式授予 − 清单声明（灰色 Tag 数据源）。
func (s *InventorySvc) MCPServers(ctx context.Context) ([]McpRow, error) {
	snap := s.store.Load()
	if snap == nil {
		return nil, ekiterrors.New("引擎快照未就绪")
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
	// 治理覆盖行一次读入（批次一百八十七；读失败降级零覆盖——视图只读面不因 DB 抖动挂掉）
	toggBySrv := map[string]model.McpToggle{}
	if toggles, err := repo.ListMcpToggles(ctx, s.db); err == nil {
		for _, t := range toggles {
			toggBySrv[t.Server] = t
		}
	}
	var out []McpRow
	for _, n := range names {
		cfg := s.mcpServers[n]
		runtimeOff := snap.MCPDisabled[n]
		togg := toggBySrv[n]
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
			// 治理面（批次一百八十七）：s.mcpServers 已是覆盖后有效视图（govApply 回写），
			// FromPack/Credentials 直接取即生效值；覆盖位从 toggle 行辨。
			FromPack:        cfg.FromPack,
			PackActivated:   togg.PackActivated && cfg.FromPack != "",
			Credentials:     cfg.Credentials,
			CredsOverridden: togg.CredsOverride != "",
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
