package chain

// ChainSvc 控制台自定义诊断链（spec 2026-09-18-chain-v2-workflow §4/§5）。
// 定位：可派发不可路由——模板存 bq_chain_template（Spec=ChainDef 的 YAML 文本），
// 启用时经 EnabledChainDefs 并入引擎视图 Chains（main.go 装配点），不进路由表；
// 触发只有三入口：手动 Run / automation entry=chain / 告警 labels["chain"]。
// 校验两源同法（包链 chain.yaml 与模板共用 agents.ValidateChainSteps）。

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/llm"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/common"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
	"git.enjoye.top/enjoydream/bianque/internal/service/session"
	"github.com/oagentkit/textx/textutil"
	"github.com/oekit/gormx/tenant"
	ekiterrors "github.com/oekit/pkg/errors"
	"github.com/oekit/pkg/pagination"
	"github.com/yi-nology/goagent-kernel/eventbus"
)

// ChainSvc 依赖缝（照 AutomationSvc：生产接真实面，测试注假实现）。
type ChainSvc struct {
	db  *gorm.DB
	bus *eventbus.Bus
	log scheduler.Logger

	// sessionCreator 会话创建缝（生产=SessionSvc.Create；entry=chain 时 expertSlug 位携带链 slug）。
	sessionCreator func(ctx context.Context, entry, input, host, cluster, expertSlug, policyMode, creator string) (*model.Session, error)
	// registered 步骤专家注册校验缝（生产=快照 Reg；nil=跳过该项校验，仅 DSL 层把门）。
	registered func(slug string) bool
	// packChains 包链集合缝（生产=快照 Chains；slug 冲突裁决「包链优先」，custom 拒绝同名）。
	packChains func() map[string]*agents.ChainDef
	// packOf slug → 来源包名查询缝（生产=快照 Reg.PackOf）；停用包的引用影响判定用。
	packOf func(slug string) string
	// refresher 视图刷新缝（生产=experts.Resync：启停/删/改后重建引擎 Chains 视图）。
	refresher func() error
	// toolExists 工具存在性探测缝（生产=Runner.ToolAvailable；nil=跳过该警告）。
	toolExists func(server, tool string) bool

	// nlLLM/nlRoster 自然语言创建 LLM 路由与启用专家名册缝（批次一百七十九；
	// SetNlLLM/SetNlRoster 注入，任一 nil=NL 端点报未装配——名册缺失 LLM 必编 slug）。
	nlLLM    *llm.ModelRouter
	nlRoster func() []string
	// skillCheck 钉技能校验缝（spec 2026-09-30-chain-skill-pin：生产=快照技能库+专家
	// 有效技能集（挂摘感知）；nil=跳过该两项校验，仅结构层把门）。返回文案 ⚠ 前缀=
	// 建议级（blockingProbs 过滤），与 toolExists 同约定。
	skillCheck func(agentSlug string, ref agents.SkillRef) string
	// toolInvoker 工具试调缝（生产=Runner.InvokeTool 合成请求；nil=端点 400 收口）。
	// 变异工具由审计门按 confirm 策略拦截（返回待批不执行）——试调天然只读兜底。
	toolInvoker func(ctx context.Context, server, name, argsJSON, host string) (string, error)
	teams       *identity.TeamSvc // 团队域（批次一百一十六链资产团队化；可 nil=全量退化）
	// graphBudget 图模型校验预算（批次四百二十；SetGraphBudget 注入，零值=缺省）。
	//
	// ⭐ 为什么校验期也要预算（此前只有执行期有）：校验期写死常量、执行期读配置
	// ⇒ 两个上限互不知情 ⇒「配大了保存无效 / 配小了保存全绿运行腰斩 / 层数这条
	// 真正会腰斩的限制保存期完全隐形」。现在两侧**共用同一份预算** ⇒ 用户在保存期
	// 看到的上限与运行期的上限必然一致。
	graphBudget agents.GraphBudget
}

// SetGraphBudget 注入图模型校验预算（生产=conf chain.max_graph_nodes/max_graph_depth；
// 零值=用 agents 包的缺省常量）。校验期与执行期共用同一份口径。
func (s *ChainSvc) SetGraphBudget(b agents.GraphBudget) { s.graphBudget = b }

// NewChainSvc 构造；sessions 为空则 Run 不可用（400 收口）。
func NewChainSvc(db *gorm.DB, bus *eventbus.Bus, sessions *session.SessionSvc) *ChainSvc {
	s := &ChainSvc{db: db, bus: bus}
	if sessions != nil {
		s.sessionCreator = func(ctx context.Context, entry, input, host, cluster, expertSlug, policyMode, creator string) (*model.Session, error) {
			return sessions.Create(ctx, entry, input, host, cluster, expertSlug, policyMode, "", creator, identity.Viewer{})
		}
	}
	return s
}

// SetRegistered 注入步骤专家注册校验缝。
func (s *ChainSvc) SetRegistered(fn func(slug string) bool) { s.registered = fn }

// SetTeams 注入团队域（批次一百一十六；组合根装配）。
func (s *ChainSvc) SetTeams(t *identity.TeamSvc) { s.teams = t }

// SetBus 注入事件总线（装配序晚于服务建立时补挂；nil=审计只落库不广播）。
func (s *ChainSvc) SetBus(b *eventbus.Bus) { s.bus = b }

// SetSessions 注入会话服务（main.go 装配序：ChainSvc 先于 SessionSvc 建立以供引擎
// Chains 视图装配，Run 缝在 sessions 就绪后回填）。
func (s *ChainSvc) SetSessions(ss *session.SessionSvc) {
	if ss == nil {
		return
	}
	s.sessionCreator = func(ctx context.Context, entry, input, host, cluster, expertSlug, policyMode, creator string) (*model.Session, error) {
		return ss.Create(ctx, entry, input, host, cluster, expertSlug, policyMode, "", creator, identity.Viewer{})
	}
}

// SetPackChains 注入包链集合缝（slug 冲突检查用）。
func (s *ChainSvc) SetPackChains(fn func() map[string]*agents.ChainDef) { s.packChains = fn }

// SetPackOf 注入「slug → 来源包名」查询缝（生产=快照 Reg.PackOf）。
//
// 用途：停用包的引用影响判定——「本包提供哪些专家」靠注册表的 PackOf 反查
// （比解析包目录/pack.yaml 更可靠：**注册表就是装载结果的事实**）。
//
// ⚠️ 只能查**当前已注册**的专家 ⇒ 判定必须在**停用之前**做（停用后该包的
// 专家已不在注册表 ⇒ 查不到）。
func (s *ChainSvc) SetPackOf(fn func(slug string) string) { s.packOf = fn }

// SetRefresher 注入视图刷新缝（启停/删除后重建引擎 Chains）。
func (s *ChainSvc) SetRefresher(fn func() error) { s.refresher = fn }

// SetToolExists 注入工具存在性探测缝（ValidateSpec ⚠ 级警告用）。
func (s *ChainSvc) SetToolExists(fn func(server, tool string) bool) { s.toolExists = fn }

// SetSkillCheck 注入钉技能校验缝（ValidateSpec：存在性/版本=阻断，未挂专家=⚠ 建议）。
func (s *ChainSvc) SetSkillCheck(fn func(agentSlug string, ref agents.SkillRef) string) {
	s.skillCheck = fn
}

// SetToolInvoker 注入工具试调缝（编辑器「试调」按钮：server.tool + args 真调一次）。
func (s *ChainSvc) SetToolInvoker(fn func(ctx context.Context, server, name, argsJSON, host string) (string, error)) {
	s.toolInvoker = fn
}

// blockingProbs 过滤 ⚠ 前缀的建议级问题（工具面是运行时动态拉取面：server 未装配/
// 页面临时禁用不应阻断保存与启用；硬问题照旧阻断）。
func blockingProbs(probs []string) []string {
	out := make([]string, 0, len(probs))
	for _, p := range probs {
		if !strings.HasPrefix(p, "\u26a0 ") {
			out = append(out, p)
		}
	}
	return out
}

// ToolProbe 工具节点试调（单节点 dry-run · tool 面）：只读面直接返回输出；变异工具由
// 审计门按 confirm 策略拦成待批文案（不执行）——编辑器保存前验证工具引用与参数形态。
func (s *ChainSvc) ToolProbe(ctx context.Context, toolRef, argsJSON, host, by string) (string, error) {
	if s.toolInvoker == nil {
		return "", ekiterrors.NewBadRequestError("试调未装配（MCP 面不可用）")
	}
	server, name, ok := agents.SplitChainToolRef(strings.TrimSpace(toolRef))
	if !ok {
		return "", ekiterrors.NewBadRequestError("工具引用非法（须 server.tool 形式）: " + toolRef)
	}
	out, err := s.toolInvoker(ctx, server, name, argsJSON, host)
	if err != nil {
		return "试调失败: " + err.Error(), nil // 失败也是诊断信息，走 200 带 output 呈现
	}
	return out, nil
}

// ChainRouteView 告警→链路由规则的只读展示项（管理面）：匹配条件 + 指向链的可用性。
type ChainRouteView struct {
	Severity string
	Source   string
	Labels   map[string]string
	Chain    string
	Status   string // enabled=启用模板 / disabled=模板停用 / pack=包链 / missing=缺失（命中即回落缺省映射）
}

// AlertRoutes 告警→链路由规则只读清单（含链可用性校验）：批次二百零三起读
// bq_alert_route——事件源页管理为唯一规则源（conf seed 形态与 conf 只读视图已退役）。
// 此前本视图只读 conf 规则，控制台建的 DB 路由上不了工作流触发器视图=真缺口，一并修正。
// Status：disabled=规则停用 / enabled=启用模板 / pack=包链 / missing=缺失（命中回落缺省映射）。
func (s *ChainSvc) AlertRoutes(ctx context.Context, v identity.Viewer) ([]ChainRouteView, error) {
	routes, err := repo.ListAlertRoutes(ctx, s.db)
	if err != nil {
		return nil, err
	}
	// 团队过滤（2026-10-23 安全评测）：bq_alert_route 是**已登记的租户表**
	//（tenantpolicy ShapeMemberOrGlobal），本读路径此前**无过滤** ⇒ 任意登录用户
	// 读到所有团队的告警路由（severity/source/labels/chain 映射面）。
	// 与 AlertRouteSvc.List 复用同一判据（TeamRowVisible 单源）。
	if !v.Admin() && s.teams != nil {
		routes = identity.TeamRowsVisible(routes, identity.MineTeamsOf(ctx, s.teams, v),
			func(r model.AlertRoute) string { return r.TeamID })
	}
	if len(routes) == 0 {
		return nil, nil
	}
	tpls, err := repo.ListChainTemplates(ctx, s.db)
	if err != nil {
		return nil, err
	}
	tplState := make(map[string]string, len(tpls))
	for _, t := range tpls {
		if t.Enabled {
			tplState[t.Slug] = "enabled"
		} else {
			tplState[t.Slug] = "disabled"
		}
	}
	pack := map[string]bool{}
	if s.packChains != nil {
		for slug := range s.packChains() {
			pack[slug] = true
		}
	}
	out := make([]ChainRouteView, 0, len(routes))
	for _, r := range routes {
		var labels map[string]string
		if r.Labels != "" {
			_ = json.Unmarshal([]byte(r.Labels), &labels)
		}
		st, ok := tplState[r.Chain]
		if !ok {
			if pack[r.Chain] {
				st = "pack"
			} else {
				st = "missing"
			}
		}
		if !r.Enabled {
			st = "disabled"
		}
		out = append(out, ChainRouteView{Severity: r.Severity, Source: r.Source, Labels: labels, Chain: r.Chain, Status: st})
	}
	return out, nil
}

// SetLog 注入引擎侧告警出口。
func (s *ChainSvc) SetLog(l scheduler.Logger) { s.log = l }

// PackDefYAML 包声明链 def 只读面（链 yaml 原样序列化）：会话页运行时拓扑按 slug
// 寻结构（自定义链走模板表 List，包链走这里——同名时模板优先，与引擎视图合并序一致）。
// slug 不在包链集合返回空串（不报错——「没有这个包链」是合法查询结果）。
// VarKeys 变量键表（**权威**：下游可引用的产出键 + 系统变量 + v2 兼容占位）。
//
// ⭐ 单一事实源（批次四百二十一）：此前键表只有**前端手抄**的一份 ⇒ 与后端实际
// 写入面**双向漂移**（前端给的键后端不写、后端写的键前端给不出）⇒ 用户在控制台
// 插进去的变量**运行期可能恒为空**（静默空串）。
//
// 现在：执行面按 agents.GraphVarKeys 写、本方法导出它、控制台消费它 ⇒ 三处一份。
// ⭐ 本方法**只读**（不碰 DB）⇒ 可安全用于控制台加载期。
func (s *ChainSvc) VarKeys() agents.GraphVarKeysView {
	return agents.NewGraphVarKeysView()
}

func (s *ChainSvc) PackDefYAML(slug string) (string, error) {
	if s.packChains == nil {
		return "", nil
	}
	def := s.packChains()[slug]
	if def == nil {
		return "", nil
	}
	raw, err := chainSpecYAML(def)
	if err != nil {
		return "", ekiterrors.Wrapf(err, "包链 %s def 序列化失败", slug)
	}
	return string(raw), nil
}

// Create 新建模板（slug 全局唯一 + spec 全量校验，失败 400 逐条清单）。
// 新建默认停用：校验通过≠允许上生产，启用是显式治理动作（与专家 reload 同纪律）。
// Create 建链模板（批次一百一十六接 teamID：空=全局（调用方守卫 admin）；非空=本队
// 链（守卫在 handler/service 调用方——team 须存在且建者为成员）。
func (s *ChainSvc) Create(ctx context.Context, slug, name, description, specYAML, by, teamID string) (*model.ChainTemplate, error) {
	slug = strings.TrimSpace(slug)
	if _, probs := s.ValidateSpec(slug, []byte(specYAML)); len(blockingProbs(probs)) > 0 {
		return nil, ekiterrors.NewBadRequestError("链模板校验失败: " + strings.Join(blockingProbs(probs), "; "))
	}
	tpl := &model.ChainTemplate{
		ID:          newChainTemplateID(),
		Slug:        slug,
		Name:        strings.TrimSpace(name),
		Description: strings.TrimSpace(description),
		Spec:        []byte(specYAML),
		Enabled:     false,
		TeamID:      strings.TrimSpace(teamID),
		CreatedBy:   by,
	}
	if tpl.Name == "" {
		tpl.Name = slug
	}
	if err := repo.CreateChainTemplate(ctx, s.db, tpl); err != nil {
		return nil, err
	}
	s.emitAudit(ctx, eventbus.EventChainCreated, tpl, map[string]any{"by": by})
	return tpl, nil
}

// Update 更新可编辑字段（slug 不可变——automation/告警 labels 都按 slug 寻址）。
func (s *ChainSvc) Update(ctx context.Context, id, name, description, specYAML string) (*model.ChainTemplate, error) {
	tpl, err := repo.GetChainTemplate(ctx, s.db, id)
	if err != nil {
		return nil, err
	}
	if _, probs := s.ValidateSpec(tpl.Slug, []byte(specYAML)); len(blockingProbs(probs)) > 0 {
		return nil, ekiterrors.NewBadRequestError("链模板校验失败: " + strings.Join(blockingProbs(probs), "; "))
	}
	if err := repo.UpdateChainTemplateSpec(ctx, s.db, id, strings.TrimSpace(name), strings.TrimSpace(description), []byte(specYAML)); err != nil {
		return nil, err
	}
	updated, err := repo.GetChainTemplate(ctx, s.db, id)
	if err != nil {
		return nil, err
	}
	// 启用中的模板改了 spec：立即刷新视图（运行中会话不受影响——快照语义）。
	if updated.Enabled && s.refresher != nil {
		if err := s.refresher(); err != nil {
			s.warnf("链模板更新后刷新视图失败: slug=%s err=%v", updated.Slug, err)
		}
	}
	s.emitAudit(ctx, eventbus.EventChainUpdated, updated, nil)
	return updated, nil
}

// Delete 删除（仅停用态；有 automation 绑定拒绝——绑定列是弱外键，删链会留死绑定）。
// GetByID 单模板行（批次一百一十六写守卫取行用）。
func (s *ChainSvc) GetByID(ctx context.Context, id string) (*model.ChainTemplate, error) {
	return repo.GetChainTemplate(ctx, s.db, id)
}

func (s *ChainSvc) Delete(ctx context.Context, id string) error {
	tpl, err := repo.GetChainTemplate(ctx, s.db, id)
	if err != nil {
		return err
	}
	if tpl.Enabled {
		return ekiterrors.NewConflictError("链模板启用中，先停用再删除: " + tpl.Slug)
	}
	n, err := repo.CountChainAutomations(ctx, s.db, tpl.Slug)
	if err != nil {
		return err
	}
	if n > 0 {
		return ekiterrors.NewConflictError(fmt.Sprintf("链模板被 %d 条定时任务绑定，先解绑再删除: %s", n, tpl.Slug))
	}
	if _, err := repo.DeleteChainTemplate(ctx, s.db, id); err != nil {
		return err
	}
	s.emitAudit(ctx, eventbus.EventChainDeleted, tpl, nil)
	return nil
}

// SetEnabled 启停。启用=显式治理动作：当前 spec 必须仍然全量合法（包卸载后步骤专家
// 消失即拒绝，不让断链进视图）；停用=从引擎视图摘除，运行中会话不受影响。
func (s *ChainSvc) SetEnabled(ctx context.Context, id string, enabled bool) (*model.ChainTemplate, error) {
	tpl, err := repo.GetChainTemplate(ctx, s.db, id)
	if err != nil {
		return nil, err
	}
	if enabled {
		if _, probs := s.ValidateSpec(tpl.Slug, tpl.Spec); len(blockingProbs(probs)) > 0 {
			return nil, ekiterrors.NewBadRequestError("链模板当前不可启用（包面变化后校验未过）: " + strings.Join(blockingProbs(probs), "; "))
		}
		if s.packChains != nil {
			if pack := s.packChains(); pack != nil && pack[tpl.Slug] != nil {
				return nil, ekiterrors.NewConflictError("slug 与包声明链冲突（包链优先）: " + tpl.Slug)
			}
		}
	}
	if ok, err := repo.SetChainTemplateEnabled(ctx, s.db, id, enabled); err != nil || !ok {
		return nil, err
	}
	if s.refresher != nil {
		if err := s.refresher(); err != nil {
			return nil, ekiterrors.Wrap(err, "刷新引擎视图失败")
		}
	}
	latest, err := repo.GetChainTemplate(ctx, s.db, id)
	if err != nil {
		return nil, err
	}
	s.emitAudit(ctx, eventbus.EventChainToggled, latest, map[string]any{"enabled": enabled})
	return latest, nil
}

// List 单源合并：自定义模板（DB）+ 包声明链（快照，只读——启停归包级插件启停，
// 编辑/删除对文件定义无意义）。包链以 slug 作 id（custom id 为 32 位短码，无碰撞），
// created_by="pack:<包名>" 供前端只读标记。装了包链在控制台不可见=能力黑洞
// （2026-10-01 cluster-a/106 实弹：用户装 k8s-ops 后在链页找不到集群巡检链）。
// List 链名册（批次一百一十六接 Viewer：admin 全量；登录成员=全局+本队 custom 行；
// pack 声明链=平台内容恒显。匿名/authn 关闭由调用方传特权 Viewer）。
func (s *ChainSvc) List(ctx context.Context, v identity.Viewer) ([]model.ChainTemplate, error) {
	custom, err := repo.ListChainTemplates(ctx, s.db)
	if err != nil {
		return nil, err
	}
	if !v.Admin() && s.teams != nil {
		mine := map[string]bool{}
		for _, slug := range s.teams.SlugsOf(ctx, v.Identity) {
			mine[slug] = true
		}
		custom = identity.TeamRowsVisible(custom, mine, func(r model.ChainTemplate) string { return r.TeamID })
	}
	if s.packChains == nil {
		return custom, nil
	}
	now := time.Now()
	for slug, def := range s.packChains() {
		raw, err := chainSpecYAML(def)
		if err != nil {
			continue
		}
		custom = append(custom, model.ChainTemplate{
			ID: slug, Slug: slug, Name: def.Name, Description: def.RouteDesc,
			Spec: raw, Enabled: true, CreatedBy: "pack:" + def.Pack(),
			CreatedAt: now, UpdatedAt: now,
		})
	}
	sort.Slice(custom, func(i, j int) bool { return custom[i].Slug < custom[j].Slug })
	return custom, nil
}

// packChainTemplate 包链的只读模板视图（id=slug）。不存在返回 nil。
func (s *ChainSvc) packChainTemplate(id string) *model.ChainTemplate {
	if s.packChains == nil {
		return nil
	}
	def, ok := s.packChains()[id]
	if !ok {
		return nil
	}
	raw, err := chainSpecYAML(def)
	if err != nil {
		return nil
	}
	now := time.Now()
	return &model.ChainTemplate{ID: id, Slug: id, Name: def.Name, Description: def.RouteDesc,
		Spec: raw, Enabled: true, CreatedBy: "pack:" + def.Pack(), CreatedAt: now, UpdatedAt: now}
}

// Get 单条。
func (s *ChainSvc) Get(ctx context.Context, id string) (*model.ChainTemplate, error) {
	return repo.GetChainTemplate(ctx, s.db, id)
}

// Run 手动触发：entry=chain 建会话（粘性列携带链 slug），治理链零旁路——P0 红线/
// 审计门/输入标准化全程生效（与告警/自动化同一入口）。
//
// 缺省目标=本机、缺省策略档=平台缺省；外部接入面要指定集群目标并把策略钉在 plan
// ⇒ 那条路走 RunWith（同一份逻辑，不另开一条）。
func (s *ChainSvc) Run(ctx context.Context, id, input, host, by string) (*model.Session, error) {
	return s.RunWith(ctx, id, input, host, "", "", by)
}

// RunWith 手动触发（带目标与执行策略档）。
//
// cluster 与 host 互斥（单机目标 or 集群目标）；policyMode 空=平台缺省档
// （conf approval.default_mode），外部接入面传 "plan"（外部程序无审批面 ⇒
// confirm 类工具只出方案不执行，详见 internal/extapi 包头）。
func (s *ChainSvc) RunWith(ctx context.Context, id, input, host, cluster, policyMode, by string) (*model.Session, error) {
	tpl, err := repo.GetChainTemplate(ctx, s.db, id)
	if err != nil {
		// 标识可能是 **slug**（自定义链的 id 是 32 位短码、slug 才是用户句柄；
		// 包声明链 id==slug）⇒ 按 slug 再试一次，别让「拿 slug 触发」永远 404。
		if bySlug, slugErr := repo.GetChainTemplateBySlug(ctx, s.db, id); slugErr == nil {
			tpl, err = bySlug, nil
		}
	}
	if err != nil {
		// 包声明链不在 DB（id=slug）；文件定义即启用，无独立启停位。
		tpl = s.packChainTemplate(id)
		if tpl == nil {
			return nil, err
		}
	}
	if !tpl.Enabled {
		return nil, ekiterrors.NewConflictError("链模板已停用，启用后再触发: " + tpl.Slug)
	}
	if s.sessionCreator == nil {
		return nil, ekiterrors.NewBadRequestError("会话服务未装配，不可触发链")
	}
	// creator 口径必须与**普通建会话**同源（2026-10-20 实弹修复）：
	//
	// 此前这里传的是 `"user:"+by`。但 `by` 来自 handler 的
	// `c.GetString(auth.OperatorContextKey)`，它就是**操作者身份本身**
	//（JWT sub，如 "alice"；匿名态是 "anonymous"），
	// 而普通建会话（biz/handler/bianque/bianque_api.go:122）传的是
	// `viewer.Identity` —— 同一个 OperatorContextKey 值，无任何前缀。
	//
	// 两者形态不同 → 会话归属判定 `sess.Creator == v.Identity`
	// （internal/service/session_svc.go:118,158）恒不成立 →
	// **触发链的人自己都读不到自己触发的会话**（403）。
	//
	// 附带一处事实澄清：身份前缀是 `anon:`（见 service.AnonIdentity），
	// 全仓没有任何地方用 `user:` 前缀——那是个凭空加上的、只此一处的前缀。
	// 机器身份前缀是另一套单源（model.CreatorAlerts 等），不含 user:。
	sess, err := s.sessionCreator(ctx, "chain", input, host, cluster, tpl.Slug, policyMode, by)
	if err != nil {
		return nil, err
	}
	s.emitAudit(ctx, eventbus.EventChainTriggered, tpl, map[string]any{"session_id": sess.SessionID, "by": by})
	return sess, nil
}

// EnabledChainDefs 启用模板 → ChainDef 视图（引擎 Chains merge 数据源；解析失败的行
// 跳过并告警——坏行不上视图也不让整张视图挂掉，与快照韧性同语义）。
func (s *ChainSvc) EnabledChainDefs(ctx context.Context) map[string]*agents.ChainDef {
	rows, err := repo.ListEnabledChainTemplates(ctx, s.db)
	if err != nil {
		s.warnf("读启用链模板失败: %v", err)
		return nil
	}
	if len(rows) == 0 {
		return nil
	}
	out := make(map[string]*agents.ChainDef, len(rows))
	for _, r := range rows {
		def, err := ParseChainSpec(r.Slug, r.Spec)
		if err != nil {
			s.warnf("链模板 %s 解析失败，跳过: %v", r.Slug, err)
			continue
		}
		if !def.IsGraph() {
			// v2 树模型模板：**显式告警**而不是无声跳过——它跑不了（执行面已退役），
			// 用户需要知道「这个工作流待迁移」而不是「它怎么不见了」。
			s.warnf("链模板 %s 是 v2 树模型（已退役，待迁移）：该模板不进入引擎视图，运行时会报「请先迁移」", r.Slug)
			continue
		}
		out[r.Slug] = def
	}
	return out
}

// ChainTopDefs 启用模板 → 合成链顶 def（Guard 派发边注册源，spec §4）。排序稳定：
// 按模板创建序（ListEnabledChainTemplates ASC），克隆注册表逐次一致。
func (s *ChainSvc) ChainTopDefs(ctx context.Context) []*agents.AgentDef {
	defs := s.EnabledChainDefs(ctx)
	if len(defs) == 0 {
		return nil
	}
	out := make([]*agents.AgentDef, 0, len(defs))
	for _, def := range defs {
		out = append(out, agents.ChainTopDef(def))
	}
	return out
}

// ChainRouteEntries 启用模板中声明了 route_priority 的 → 路由条目（路由词表并入数据源，
// spec §13.1；无 priority 的模板不参与路由，三入口直连语义不变）。
func (s *ChainSvc) ChainRouteEntries(ctx context.Context) []*agents.RouteEntry {
	defs := s.EnabledChainDefs(ctx)
	if len(defs) == 0 {
		return nil
	}
	out := make([]*agents.RouteEntry, 0, len(defs))
	for _, def := range defs {
		if def.RoutePriority == "" {
			continue
		}
		out = append(out, agents.CustomChainRouteEntry(def))
	}
	return out
}

// ValidateSpec 模板 spec 全量校验：slug 规则 → YAML 解析 → DSL 规则 → 步骤专家注册 →
// 路由字段 → 包链 slug 冲突。返回解析后的 def 与问题清单（空=合法）。
// tool 节点的「工具在 MCP 面内」一期不保存期校验（工具清单是运行时动态拉取面），
// 由引擎 tool 节点失败降级留痕兜底（spec §3 规则 5 的落地偏差，已在交付记录注明）。
// 路由词表并入（spec §13.1）：声明 route_priority 即可选路由——P0 永拒（红线是专家域）、
// 有 priority 必有非空 keywords（词表/LLM 菜单双面可发现）；与全局词表的冲突不在保存期
// 查（表在引擎侧），启用期 WithExtraEntries 暴露 400。无 priority 不入表（三入口直连不变）。
func (s *ChainSvc) ValidateSpec(slug string, specYAML []byte) (*agents.ChainDef, []string) {
	def, err := ParseChainSpec(slug, specYAML)
	if err != nil {
		return nil, []string{err.Error()}
	}
	var probs []string
	// slug 规则 + 专家撞名（2026-09-28 冲突审计真冲突 1/2 收口）：非 custom 格式或与注册
	// 专家同名时，链仍能进 Chains 视图且派发优先于专家直派——等于无告警劫持该专家的
	// 路由与粘性直派；非 custom 格式还会 Run 400/告警静默回落。四处入口
	//（Create/Update/SetEnabled/PreviewSpec）都经本函数，一处收口。
	if !agents.ValidCustomChainSlug(slug) {
		probs = append(probs, "slug 必须为 workflow/custom/<名字>（小写字母/数字/连字符）：其他格式可建不可跑，且会劫持同名对象的派发")
	}
	if s.registered != nil && s.registered(slug) {
		probs = append(probs, "slug 与已注册专家同名：该专家的路由与粘性直派会被本链劫持，请换 slug")
	}
	if def.IsGraph() {
		// 图模型：图级校验（环/悬空边/多入口/变量引用/预算…，spec 2026-10-22 §5.2）
		// + 节点字段规则（agents.ValidateGraph 内含，与 v2 同款逐字文案）。
		probs = append(probs, agents.ValidateGraphWithBudget(def.Graph, s.graphBudget)...)
		// 子链引用（M4-C）：自环/跨链环/深度/未装配全部保存期阻断。
		probs = append(probs, agents.ValidateChainRefs(def.Graph, s.resolveChainGraphRef, agents.GraphSubChainMaxDepth)...)
	} else {
		// v2 树模型：**结构问题照报**（退役 ≠ 不再校验——用户写的 v2 若同时有结构
		// 缺陷，两条都要看见，不能让「已退役」把结构问题盖掉），**另加退役闸门**：
		// 执行面只剩图模型，新建/保存 v2 模板 = 造一个「存得进、跑不了」的工作流。
		//
		// 存量 v2 模板的迁移走**迁移接口**（/api/v1/chains/migrate）或
		// `bianque tool chain-migrate`——它们不走本函数（故不受此闸门拦）。
		probs = append(probs, agents.ValidateChainSteps(slug, def.Steps)...)
		probs = append(probs, "v2 树模型已退役：请先迁移为 v3 图模型（/api/v1/chains/migrate 或 bianque tool chain-migrate）")
	}
	// 专家注册 / 钉技能 / 工具存在性：v2 树与 v3 图**同一套规则**（见 validateServiceRules）。
	probs = append(probs, s.validateServiceRules(def)...)
	if def.RoutePriority != "" {
		if def.RoutePriority == "P0" {
			probs = append(probs, "route_priority 禁用 P0（红线是专家域，链入口从 P1 起）")
		} else if !agents.ValidRoutePriority(def.RoutePriority) {
			probs = append(probs, fmt.Sprintf("route_priority 非法: %q（P1-P6 或留空=不入路由表）", def.RoutePriority))
		}
		if len(def.RouteKeywords) == 0 {
			probs = append(probs, "声明 route_priority 必须有非空 route_keywords（否则词表与 LLM 菜单均不可发现）")
		}
	}
	if s.packChains != nil {
		if pack := s.packChains(); pack != nil && pack[def.Slug] != nil {
			probs = append(probs, "slug 与包声明链冲突（包链优先，请换 slug）: "+def.Slug)
		}
	}
	return def, probs
}

// validateServiceRules 服务层的三套节点规则：**专家注册 / 钉技能 / 工具存在性**。
//
// 抽成独立方法的原因：这三个检查对 **v2 树模型、v3 图模型、v2→v3 迁移后的结果**
// 是**同一套规则**——分三处写必然漂。用统一遍历面（agents.WalkChainNodes）走，
// 一次实现三处复用。
//
// 工具存在性是 ⚠ 建议级（不阻断）：工具面是运行时动态拉取面，server 未装配/页面
// 禁用/工具名漂移只警告——运行期降级留痕兜底（审计 D2 欠账）。
// resolveChainGraphRef 子链引用解析（M4-C 保存期校验）：包链优先（与运行期
// Chains merge 同序），其次**启用**模板的已发布 Spec；非图模型/解析失败=不可见。
func (s *ChainSvc) resolveChainGraphRef(slug string) (*agents.GraphDef, bool) {
	if s.packChains != nil {
		if m := s.packChains(); m != nil {
			if def := m[slug]; def != nil && def.Graph != nil {
				return def.Graph, true
			}
		}
	}
	if s.db == nil {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	tpl, err := repo.GetChainTemplateBySlug(ctx, s.db, slug)
	if err != nil || tpl == nil || !tpl.Enabled {
		return nil, false
	}
	def, err := ParseChainSpec(slug, tpl.Spec)
	if err != nil || !def.IsGraph() {
		return nil, false
	}
	return def.Graph, true
}

func (s *ChainSvc) validateServiceRules(def *agents.ChainDef) []string {
	var probs []string
	if s.registered != nil {
		agents.WalkChainNodes(def, func(v agents.ChainNodeView) {
			if v.Type == "agent" && !s.registered(v.Agent) {
				probs = append(probs, "步骤专家未注册（包未加载或已下线）: "+v.Agent)
			}
		})
	}
	// 钉技能库联动（spec 2026-09-30-chain-skill-pin §2.2）：存在性/版本区间=阻断（坏
	// 引用不让进视图）；未挂专家技能集=⚠ 建议（钉扎执行注入不依赖挂摘，页面可对齐）。
	if s.skillCheck != nil {
		agents.WalkChainNodes(def, func(v agents.ChainNodeView) {
			if v.Type != "agent" || v.Skill == nil {
				return
			}
			if p := s.skillCheck(v.Agent, *v.Skill); p != "" {
				probs = append(probs, p)
			}
		})
	}
	if s.toolExists != nil {
		seen := map[string]bool{}
		agents.WalkChainNodes(def, func(v agents.ChainNodeView) {
			if v.Type != "tool" || seen[v.Tool] {
				return
			}
			seen[v.Tool] = true
			if server, name, ok := agents.SplitChainToolRef(v.Tool); !ok {
				// 引用形态非法是硬问题（与运行期同判）
				probs = append(probs, "tool 节点引用非法（须 server.tool 形式）: "+v.Tool)
			} else if !s.toolExists(server, name) {
				probs = append(probs, "\u26a0 工具未在 MCP 面发现（server 未装配/被禁用或工具名漂移）: "+v.Tool)
			}
		})
	}
	return probs
}

// chainSpecYAML 链定义 → spec YAML 文本（v2 树按 steps；v3 图按 nodes/edges）。
//
// **必须分派**：ChainDef.Graph 带 `yaml:"-"`（不进 YAML）⇒ 直接 Marshal 一个图模型
// 链会得到「steps: []」的空壳 ⇒ 控制台链页显示空链、node_count=0、编辑面拿不到
// 任何节点（「双表示」的典型坑：内存里是图，序列化出来是树）。
func chainSpecYAML(def *agents.ChainDef) ([]byte, error) {
	if def == nil {
		return nil, ekiterrors.New("链定义为空")
	}
	if def.IsGraph() {
		return yaml.Marshal(def.Graph)
	}
	return yaml.Marshal(def)
}

// MigrateSpec v2 树模型 spec → v3 图模型 spec（**不落库**；控制台的「升级为图模型」走这里）。
//
// **为什么在线迁移要有一个端点**：迁移规则必须**单源**（internal/agents 的
// MigrateChainToGraph）。前端若自己再实现一份本地迁移，两份规则必然漂——而迁移
// 规则漂的后果是「用户改了一版图，引擎跑的是另一版语义」，且极难发现。
//
// 返回（迁移后的 v3 YAML, 问题清单）：清单非空 ⇒ 迁移未通过（不产出 YAML）。
// 迁移后**再跑一遍服务层三套规则**（专家注册/钉技能/工具存在性）：v2 spec 通过
// 不代表 v3 结果通过（迁移会摊平结构，节点集合与引用面都会变）。
func (s *ChainSvc) MigrateSpec(slug, specYAML string) (string, []string) {
	def, err := ParseChainSpec(slug, []byte(specYAML))
	if err != nil {
		return "", []string{err.Error()}
	}
	if def.IsGraph() {
		return "", []string{"已是 v3 图模型，无需迁移"}
	}
	g, probs := agents.MigrateChainToGraph(def)
	if len(probs) > 0 {
		return "", probs
	}
	// 服务层三套规则在**迁移后的图**上再跑一次（与 ValidateSpec 同一份实现）。
	graphDef := &agents.ChainDef{Slug: slug, Graph: g}
	if extra := s.validateServiceRules(graphDef); len(extra) > 0 {
		return "", extra
	}
	raw, err := yaml.Marshal(g)
	if err != nil {
		return "", []string{"迁移结果序列化失败: " + err.Error()}
	}
	return string(raw), nil
}

// ParseChainSpec YAML 文本 → ChainDef（slug 一致性在解析层兜住：spec 内 slug 与模板行
// 不一致直接拒绝，防「改了模板 slug 忘改 spec」的漂移）。
//
// 版本分派在 agents.ParseChainDefYAML：顶层 version ≥ 3 ⇒ 图模型（nodes/edges），
// 否则 v2 树模型（steps）。分派单源于模型层——服务层只管「解析出来的东西对不对」。
func ParseChainSpec(expectSlug string, specYAML []byte) (*agents.ChainDef, error) {
	def, err := agents.ParseChainDefYAML(specYAML)
	if err != nil {
		return nil, err
	}
	if def.Slug == "" {
		def.Slug = expectSlug
	}
	if def.Slug != expectSlug {
		return nil, ekiterrors.Newf("spec 内 slug %q 与模板 slug %q 不一致", def.Slug, expectSlug)
	}
	if def.IsGraph() {
		if len(def.Graph.Nodes) == 0 {
			return nil, ekiterrors.Newf("链 %s 无节点", expectSlug)
		}
		return def, nil
	}
	if len(def.Steps) == 0 {
		return nil, ekiterrors.Newf("链 %s 无步骤", expectSlug)
	}
	return def, nil
}

// newChainTemplateID 模板主键（照 newAutomationID 惯例）。
func newChainTemplateID() string { return "cht-" + common.RandChars(10) }

func (s *ChainSvc) warnf(format string, args ...any) {
	if s.log != nil {
		s.log.Errorf(format, args...)
	}
}

// emitAudit 模板级留痕（bq_event + 总线；无会话归属，/audit?type=chain_ 前缀可见）。
// 委托 PublishEvent 唯一出口——此前本处漏 logredact 脱敏、且用请求 ctx，批次二十七
// §3 与 automation emitAudit 同款收敛修复。
func (s *ChainSvc) emitAudit(ctx context.Context, typ string, t *model.ChainTemplate, extra map[string]any) {
	payload := map[string]any{"id": t.ID, "slug": t.Slug, "name": t.Name, "enabled": t.Enabled}
	maps.Copy(payload, extra)
	common.PublishEvent(s.db, s.bus, "", "", nil, typ, "info", payload, func(err error) {
		s.warnf("链模板审计落库失败: type=%s slug=%s err=%v", typ, t.Slug, err)
	})
}

// ChainRuns 链运行历史（entry=chain 会话，新→旧；limit 缺省 20 上限 100，offset 分页，
// status 精确筛选）。返回值附带「当前筛选总条数」与「当前 slug 下各状态计数」，
// 运行记录页据此做真分页与筛选标签（不再拉 50 条在内存里假装全量）。
func (s *ChainSvc) ChainRuns(ctx context.Context, v identity.Viewer, slug, status, q string, limit, offset int) ([]repo.SessionSummary, int64, map[string]int64, error) {
	limit = pagination.Policy{DefaultPageSize: 20, MaxPageSize: 100, OverMax: pagination.OverMaxFallback}.NormalizeLimit(limit)
	if offset < 0 {
		offset = 0
	}
	// 归属过滤（2026-10-23 安全评测补）：非 admin 一律按归属收口（creator=本人 OR
	// 本队），**即使团队域未注入也仍按 creator 收**（fail-closed：teams=nil 时不
	// 退化为全量）；admin 全量。
	owner, teamSlugs := "", []string(nil)
	if !v.Admin() {
		owner = v.Identity
		if s.teams != nil && v.LoggedIn() {
			teamSlugs = s.teams.SlugsOf(ctx, v.Identity)
		}
	}
	// 批733 豁免：团队共享 OR 面（同 ListSessionSummaries 口径）。
	rows, err := repo.ListChainRunSummaries(tenant.WithoutScope(ctx), s.db, slug, status, q, limit, offset, owner, teamSlugs)
	if err != nil {
		return nil, 0, nil, err
	}
	total, err := repo.CountChainRunSummaries(tenant.WithoutScope(ctx), s.db, slug, status, q, owner, teamSlugs)
	if err != nil {
		return nil, 0, nil, err
	}
	counts, err := repo.CountChainRunStatuses(tenant.WithoutScope(ctx), s.db, slug, q, owner, teamSlugs)
	if err != nil {
		return nil, 0, nil, err
	}
	return rows, total, counts, nil
}

// PreviewSpec 保存前校验+结构回显（不落库）：复用 ValidateSpec 全量校验（含专家注册/
// 路由字段/包链冲突），通过则产出只读缩进 outline——编辑抽屉「校验并预览」，不用画布
// 也能看懂链的形状。slug 由前端带当前表单值（新建=表单 slug；编辑=模板行 slug），
// 否则 spec 内 slug 与占位不一致会误报。
func (s *ChainSvc) PreviewSpec(slug, specYAML string) (bool, string, []string) {
	def, issues := s.ValidateSpec(slug, []byte(specYAML))
	if len(issues) > 0 {
		return false, "", issues
	}
	if def.IsGraph() {
		return true, graphOutline(def.Graph), nil
	}
	return true, chainOutline(def.Steps, 0), nil
}

// graphOutline 图模型只读结构回显（保存前预览；与 chainOutline 同一用途的两种形态）。
//
// 形态：每行一个节点（id + 类型 + 标题 + 专属摘要），边单列成 "边" 段——
// 树的缩进表达不了「谁指向谁」。
func graphOutline(g *agents.GraphDef) string {
	var b strings.Builder
	for _, n := range g.Nodes {
		b.WriteString(n.ID)
		b.WriteString(" [")
		b.WriteString(n.GraphNodeType())
		b.WriteString("]")
		if n.Title != "" {
			b.WriteString(" ")
			b.WriteString(n.Title)
		}
		switch n.GraphNodeType() {
		case agents.GraphNodeAgent:
			b.WriteString(" → " + n.Agent)
			if n.Skill != nil && n.Skill.Name != "" {
				b.WriteString(" · 技能: " + n.Skill.Name)
			}
		case agents.GraphNodeTool:
			b.WriteString(" → " + n.Tool)
		case agents.GraphNodeCondition:
			var ids []string
			for _, c := range n.Cases {
				ids = append(ids, c.ID)
			}
			b.WriteString(" cases: " + strings.Join(ids, ", "))
		case agents.GraphNodeApproval:
			b.WriteString(" prompt: " + chainOutlineSummary(n.Prompt))
		case agents.GraphNodeNotify:
			b.WriteString(" message: " + chainOutlineSummary(n.Message))
		case agents.GraphNodeExecute:
			b.WriteString(" reason: " + chainOutlineSummary(n.Reason))
		}
		if p := n.EffectiveOnError(); p != agents.ErrPolicyContinueOnError {
			b.WriteString(" on_error=" + p)
		}
		b.WriteString("\n")
	}
	if len(g.Edges) > 0 {
		b.WriteString("边:\n")
		for _, e := range g.Edges {
			b.WriteString("  " + e.From)
			if e.Port != "" && e.Port != agents.GraphPortOut {
				b.WriteString(" [" + e.Port + "]")
			}
			b.WriteString(" → " + e.To + "\n")
		}
	}
	return b.String()
}

// chainOutlineSummary 摘要化长文本（outline 用；截断单源在 chainOutline 内）。
func chainOutlineSummary(s string) string {
	return textutil.TruncEllipsis(strings.TrimSpace(s), 40)
}

// chainOutline 只读缩进结构（condition/parallel 分支缩进一层；approval/execute 摘要化）。
func chainOutline(steps []agents.ChainStep, depth int) string {
	pad := strings.Repeat("  ", depth)
	var b strings.Builder
	trunc := textutil.TruncEllipsis // 截断口径单源 = textutil（批次四百七十九收编）
	var walk func(nodes []agents.ChainStep)
	walk = func(nodes []agents.ChainStep) {
		for _, n := range nodes {
			switch agents.ChainStepType(n) {
			case "agent":
				b.WriteString(pad + "- agent: " + n.Agent)
				if n.Skill != nil && n.Skill.Name != "" {
					b.WriteString(" · 技能: " + n.Skill.Name)
				}
				b.WriteString("\n")
			case "tool":
				b.WriteString(pad + "- tool: " + n.Tool + "\n")
			case "condition":
				b.WriteString(pad + fmt.Sprintf("- condition: %s %s %v\n", n.When.Field, n.When.Op, n.When.Value))
				if len(n.Then) > 0 {
					b.WriteString(pad + "  then:\n")
					walk(n.Then)
				}
				if len(n.Else) > 0 {
					b.WriteString(pad + "  else:\n")
					walk(n.Else)
				}
			case "approval":
				b.WriteString(pad + "- approval: " + trunc(n.Prompt, 30) + "\n")
			case "execute":
				b.WriteString(pad + fmt.Sprintf("- execute: %d 条预置命令\n", len(n.Steps)))
			case "notify":
				b.WriteString(pad + "- notify: " + trunc(n.Message, 30) + "\n")
			case "parallel":
				b.WriteString(pad + "- parallel:\n")
				for _, br := range n.Branches {
					b.WriteString(pad + "  分支 " + br.Name + ":\n")
					walk(br.Steps)
				}
			default:
				b.WriteString(pad + "- " + agents.ChainStepType(n) + "\n")
			}
		}
	}
	walk(steps)
	return b.String()
}
