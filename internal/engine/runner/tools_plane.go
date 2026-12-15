// 工具绑定面（自 runner.go 拆出）：MCP grants 解析/装饰链（观测→并发治理→身份守卫→
// 超时→审计门→输出预算→掩码）/内置工具授予/编排面直调 InvokeTool 与可用性探测。
package runner

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/compose"
	"github.com/oagentkit/agent/agentrun"
	"github.com/oagentkit/guardx/logredact"
	agentkitmcp "github.com/oagentkit/mcpkit/mcp"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/mcpclient"
	"github.com/oagentkit/toolgate/policy"

	slicex "github.com/oekit/pkg/slicex"
	"github.com/yi-nology/goagent-kernel/ptc"
)

// defaultToolTimeout 单次 MCP 工具调用缺省超时（实弹教训：stdio server 串行处理 + 请求层
// 无超时，远端命令挂起会冻结整个 agent——采集类 120s 足够覆盖跳板两跳 + 慢命令）。
// 可经 mcp.tool_timeout 配置覆盖（WithToolTimeout）。
const defaultToolTimeout = 120 * time.Second

// timeoutTool MCP 工具调用超时包装：超时返回错误（agent 可如实降级），不永久阻塞。
type timeoutTool struct {
	timeout time.Duration
	tool.InvokableTool
}

func (t timeoutTool) InvokableRun(ctx context.Context, args string, opts ...tool.Option) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, t.timeout)
	defer cancel()
	return t.InvokableTool.InvokableRun(ctx, args, opts...)
}

// WithTimeoutFor 给工具套指定超时（≤0 回落默认）。
func WithTimeoutFor(d time.Duration, t tool.InvokableTool) tool.InvokableTool {
	if d <= 0 {
		d = defaultToolTimeout
	}
	return timeoutTool{timeout: d, InvokableTool: t}
}

// toolsSchemaChars 工具面 schema 总字符数（构成条的 tools 段）：逐工具取 Info 的
// InputSchema JSON 长度；单工具失败记 0 不拖累（best-effort 测量，非正确性面）。
func toolsSchemaChars(ctx context.Context, tools []tool.BaseTool) int {
	total := 0
	for _, t := range tools {
		info, err := t.Info(ctx)
		if err != nil || info == nil || info.ParamsOneOf == nil {
			continue // 无参工具（ParamsOneOf nil）不占 schema 体积
		}
		js, err := info.ToJSONSchema()
		if err != nil || js == nil {
			continue
		}
		if data, err := json.Marshal(js); err == nil {
			total += len(string(data))
		}
	}
	return total
}

// toolsFor 按 def.Tools 白名单从 MCP 池取工具；池未装配或无授予时返回空。
// 装配了操作审计门时，每个 MCP 工具调用外包审计装饰器（裁决留痕 + deny 拒绝）。
// toolsFor 绑定专家工具面（MCP grants + 内置工具）。第二返回值 readonlyTools 是
// 注解显式只读（serverkit.ReadOnly → 目录 hints）的 MCP 工具名集合——重试守卫与
// 审计门 Mutating 判定同口径消费（动词段启发式对 run_readonly_commands/run_analyzers
// 类「run*」只读执行器误报，注解只降不升）。第三返回值 mcpMissing 是「声明了 grant
// 但一个工具都没绑上」的 server 名单（池未装配 / server 被剔除或禁用 / 建连失败 /
// 白名单全 miss）——prompt-tools 一致性守卫消费（诚实性声明注入 + warns 留痕），
// 防空工具面下 LLM 编造调用与数据。逐 server 请求而非合并：拿到细粒度缺失名单，
// 部分失败时可用工具照常返回（既有容忍语义不变）。
// clusterVariantSep 集群变体 server 命名约定分隔符（批次三百四十）：`<base>@<集群凭证名>`
// （如 k8sgpt@cluster-b）。站点配置注册变体即在册，无需代码/包面变更。
const clusterVariantSep = "@"

// resolveClusterVariant 会话绑定集群的 server 变体解析（LLM 面与编排面共用）：
//   - 未绑定集群 / 池未装配 / server 名本身已是变体形态 → 原样返回；
//   - 池中注册了 `<server>@<cluster>` → 返回变体（工具面切到绑定集群）；
//   - 变体被页面显式禁用 → ok=false（**不回退基础面**——回退=拿别的集群工具面
//     诊断绑定集群，正是本机制要根治的错集群形态；如实报工具面缺失）；
//   - 变体未配置（conf 无此 server 或 enabled:false）→ 返回基础名（存量语义，
//     诚实性由 os-basics 1.9.2 集群身份硬证据规则兜底）。
//
// mcpDisabledFor 本轮生效的 MCP 禁用集：全局（页面启停=静态注入 ∪ 活读快照，
// 批718）∪ 本人作用域（批次六百二十六）。无叠加时返回原 map（零拷贝，存量路径
// 零开销）；返回值只读（活读面=快照 map，不得改写）。
func (r *Runner) mcpDisabledFor(ctx context.Context) map[string]bool {
	base := r.mcpDisabledGlobal()
	sc := agents.AssetScopeFrom(ctx)
	if sc == nil || len(sc.MCPs) == 0 {
		return base
	}
	out := make(map[string]bool, len(base)+len(sc.MCPs))
	for k, v := range base {
		out[k] = v
	}
	for k := range sc.MCPs {
		out[k] = true
	}
	return out
}

// mcpDisabledGlobal 全局禁用集（静态注入 ∪ 活读快照；批718 丢失接线补齐——
// bq_mcp_toggle → snapStore.MCPDisabled 此前只到 scheduler Deps/展示面，
// 授予面/直调面从未消费）。两者皆空返回原静态 map（零拷贝）。
func (r *Runner) mcpDisabledGlobal() map[string]bool {
	if r.mcpDisabledOf == nil {
		return r.mcpDisabled
	}
	live := r.mcpDisabledOf()
	if len(live) == 0 {
		return r.mcpDisabled
	}
	if len(r.mcpDisabled) == 0 {
		return live
	}
	merged := make(map[string]bool, len(r.mcpDisabled)+len(live))
	for k, v := range r.mcpDisabled {
		merged[k] = v
	}
	for k, v := range live {
		merged[k] = v
	}
	return merged
}

// mcpOff 单 server 是否禁用（全局 ∪ 本人；集群变体按基名命中——作用域侧）。
func (r *Runner) mcpOff(ctx context.Context, server string) bool {
	if r.mcpDisabledGlobal()[server] {
		return true
	}
	return agents.AssetScopeFrom(ctx).MCPDisabled(server)
}

func (r *Runner) resolveClusterVariant(ctx context.Context, server, cluster string) (string, bool) {
	if r.pool == nil {
		return server, true
	}
	return resolveClusterVariantOf(r.pool.Servers(), r.mcpDisabledFor(ctx), server, cluster)
}

// clusterVariantServers 授予面按绑定集群实际会切换到的变体 server 清单（批次三百
// 四十一，委派段背书声明的判定源）：与 resolveClusterVariantOf 同口径——变体在册
// 才入列，禁用/未配置不入列（声明必须与工具面实况一致，虚声明=包侧背书通道被污染）。
func clusterVariantServers(servers []string, disabled map[string]bool, grants []agents.ToolGrant, cluster string) []string {
	if cluster == "" {
		return nil
	}
	var out []string
	for _, g := range grants {
		if v, ok := resolveClusterVariantOf(servers, disabled, g.Server, cluster); ok && v != g.Server {
			out = append(out, v)
		}
	}
	return out
}

// resolveClusterVariantOf 变体解析纯函数（单测钉这里；servers=池注册名单）。
func resolveClusterVariantOf(servers []string, disabled map[string]bool, server, cluster string) (string, bool) {
	if cluster == "" || strings.Contains(server, clusterVariantSep) {
		return server, true
	}
	variant := server + clusterVariantSep + cluster
	// 禁用判定先于在册判定：变体在池但被页面停用时不得启用、更不得回退基础面
	//（回退=拿别的集群工具面诊断绑定集群；钉测「禁用变体不应入列」抓出的次序 bug）。
	if disabled[variant] {
		return "", false
	}
	if slices.Contains(servers, variant) {
		return variant, true
	}
	return server, true
}

func (r *Runner) toolsFor(ctx context.Context, def *agents.AgentDef, req RunRequest) ([]tool.BaseTool, map[string]bool, []string, error) {
	var mcpMissing []string
	if len(def.Tools) == 0 {
		return r.finishTools(req, nil), nil, nil, nil
	}
	// 运行时禁用的 MCP server：spec 直接剔除（agent 会话内如实告知工具缺失，不失败）。
	// 注意：def 是 Registry 共享指针——严禁回写（此前 def.Tools = filtered 曾致禁用一次
	// 后共享定义被永久截短，重新启用也无法恢复），过滤结果只走局部变量。
	active := def.Tools
	if disabled := r.mcpDisabledFor(ctx); len(disabled) > 0 {
		filtered := make([]agents.ToolGrant, 0, len(active))
		for _, t := range active {
			if !disabled[t.Server] {
				filtered = append(filtered, t)
			}
		}
		active = filtered
	}
	// platform 保留 server 拆分（批次五十三续）：授予驱动的内置工具，不经 MCP 池。
	// 按 slug 的 legacy 注入通道已删（2026-10-07 兼容清扫）——内置工具唯一来源=
	// agent.yaml `tools: [{server: platform, allow:[...]}]` 授予。
	var mcpGrants []agents.ToolGrant
	var grantBuiltins []tool.BaseTool
	for _, g := range active {
		if g.Server != agents.BuiltinServerName {
			mcpGrants = append(mcpGrants, g)
			continue
		}
		for _, name := range g.Allow {
			if t, ok := r.builtinRegistry[name]; ok {
				grantBuiltins = append(grantBuiltins, t)
			} else {
				mcpMissing = append(mcpMissing, agents.BuiltinServerName+"/"+name)
			}
		}
	}
	builtins := dedupTools(grantBuiltins)
	// read_spill 授予探测（批次二百八十五）：budgetTool 的截断提示只在取回工具对本
	// agent 真实可见时才引导分页取回——未授予的专家看到「read_spill」会去调不存在
	// 的工具（提示与能力面同构纪律，同授权面与 prompt 承诺同构的既有原则）。
	canReadSpill := false
	for _, bt := range builtins {
		if toolName(bt) == "read_spill" {
			canReadSpill = true
			break
		}
	}
	if len(mcpGrants) == 0 {
		// 缺失名单按未过滤的 MCP 授予报（被禁用的 server 也要如实告知——toolsurface 纪律）；
		// platform 授予不是 MCP，不入名单。
		var allMcp []string
		for _, g := range def.Tools {
			if g.Server != agents.BuiltinServerName {
				allMcp = append(allMcp, g.Server)
			}
		}
		return r.finishTools(req, builtins), nil, slicex.Unique(append(mcpMissing, allMcp...)), nil
	}
	if r.pool == nil {
		// 池未装配（server 全禁用/未配置）：声明了的 MCP 工具不可用——降级为仅内置工具继续
		// 运行（实弹语义：工具缺失由 agent 会话内如实告知，不让整个环节失败）。
		// 此前这里对"builtin 与 def.Tools 同时存在"的形态会 nil 解引用 panic。
		return r.finishTools(req, builtins), nil, append(mcpMissing, grantServers(mcpGrants)...), nil
	}
	var mcpTools []tool.BaseTool
	readonlyTools := map[string]bool{}
	missingSeen := map[string]bool{}
	markMissing := func(server string) {
		if !missingSeen[server] {
			missingSeen[server] = true
			mcpMissing = append(mcpMissing, server)
		}
	}
	for _, t := range mcpGrants {
		// 集群变体解析（批次三百四十）：会话绑定了集群且池中注册了 `<base>@<集群>`
		// 变体时，整个授予面切到变体——工具名不变、pack 授予面零改动，K8s 单集群
		// sidecar 类工具从此消费会话集群绑定（此前绑定只是意图锚点，错集群诊断
		// 实弹两轮在案；批339 硬证据规则是诚实性兜底，本机制是能力补齐）。
		srv, ok := r.resolveClusterVariant(ctx, t.Server, req.Cluster)
		if !ok {
			markMissing(t.Server) // 变体被显式禁用：如实报工具面缺失，不回退基础面
			continue
		}
		// agentkit v0.11：Pool.Tools 返回 ToolsResult{Tools; Failed}——被容忍的
		// server 级失败程序化可见（旧口径靠 len==0 间接推断）。
		res, err := r.pool.Tools(ctx, []agentkitmcp.ToolSpec{mcpclient.ToolSpecFor(srv, t.Allow)})
		// 池出口已含 errorAsObservation + 自愈双层（agentkit v0.10.19 目录缓存），
		// 这里不再二次包裹——bianque 旧副本双层包装已摘除。
		if err != nil {
			markMissing(t.Server)
			continue
		}
		for name := range res.Failed {
			markMissing(name)
		}
		if len(res.Tools) == 0 {
			markMissing(t.Server)
			continue
		}
		st := res.Tools
		hints := r.pool.Hints(srv) // 目录注解快照（并发档与风险分级共用；v0.10.19）
		for i, mt := range st {
			if it, ok := mt.(tool.InvokableTool); ok {
				name := toolName(mt)
				h := hintsFor(hints, name)
				if h.ReadOnly {
					markReadonlyTool(readonlyTools, name)
				}
				st[i] = r.wrapMCPTool(req, srv, name, h.ConcurrentSafe(), h.ReadOnly, canReadSpill, it)
			}
		}
		mcpTools = append(mcpTools, st...)
	}
	return r.finishTools(req, append(mcpTools, builtins...)), readonlyTools, mcpMissing, nil
}

// hintsFor/hintsForOk 目录注解查找（键形态单源）：Pool.Hints 返回的 map 键是
// MCP server 声明的**裸名**（catalog 入表用 e.tool.Name；qualifiedName 的暴露名
// 是宿主侧拼的）——用暴露名直接查恒 MISS ⇒ ReadOnly/并发档注解整体失效（批671
// 回归实弹：ask-ops 采集面 run_readonly_command 被动词启发式误拒，
// mutating_tool_guard）。判据必须按裸名查（与 stepToolsetMutating 同一批四百五
// 十六口径）。单源成函数是为了可单测——键形态错配就是「线上恒 false」的静默劣化。
func hintsFor(hints map[string]agentkitmcp.ToolHints, exposed string) agentkitmcp.ToolHints {
	h, _ := hintsForOk(hints, exposed)
	return h
}

func hintsForOk(hints map[string]agentkitmcp.ToolHints, exposed string) (agentkitmcp.ToolHints, bool) {
	h, ok := hints[mcpclient.RawToolName(exposed)]
	return h, ok
}

// wrapMCPTool 单个 MCP 工具的装饰链（toolsFor 主循环体拆出，次序即语义）：
//  1. 调用观测最内层（批次五十六 B：计真实调用时长，排队在锁外）；
//  2. url server 并发治理（批次五十六）：serial 整 server 互斥 / annotations 读读
//     并行 / concurrent 直通；
//  3. 身份守卫（先于一切包装——输出被截断/落盘/掩码后 checksum 校验即失效；非
//     use_skill 工具在守卫内部原样透传）；
//  4. 请求级超时兜底（Pool.Timeout 只管建连）；
//  5. 操作审计门：Mutating 判定（批次五十六）注解显式只读 → 覆盖动词启发式（根治
//     「run_analyzers」类「run*」误报）；注解缺失/非只读回落动词启发——注解只降不升，
//     第三方无注解工具不因缺注解升风险；
//  6. 输出预算（per-server 覆盖全局；负=关，0=跟全局）；
//  7. 注入嫌疑扫描（最外层：模型见面=预算截断后的最终文本）。
//
// # 链上判定面分类（批次五百八十四实读核对；改这条链前先读这张表）
//
//	层        位次   性质
//	identity  后置   判**出参**（requested vs resolved 的自证名/checksum）——会拒绝
//	schema    后置   判**出参**（结构化契约）——**不拒绝**，只追加 schemaDriftNote
//	audit     前置   唯一前置判定；**带副作用**（onAudit 落审计事件 + need_human 等人）
//	timeout / budget / scan  后置  变换，无判定面
//
// ⇒ **前置纯判定 = 0 个** ⇒ kernel 的 `guardset`（「多个纯判定一并求值、拒绝合成一条」）
// 在本仓**没有适用面**，硬接等于把带副作用的审计判定塞进无副作用契约（判定与依据
// 见 AGENTS.md 的 guardset 条）。两条次序不变量：identity 必须在 budget **之内**
// （截断后 checksum 校验必然失效）、audit 必须在执行**之前**（它负责的就是放不放行）。
func (r *Runner) wrapMCPTool(req RunRequest, server, name string, safe, readOnly, retrievable bool,
	it tool.InvokableTool) tool.InvokableTool {
	// 图表规则（最内层）：解析 bq-structured 标记、产出 ChartSpec、剥离标记；
	// 无规则/无标记时原样透传。必须在预算/掩码/标注之前，拿到原始文本。
	if req.render != nil {
		it = withRenderCollector(name, req.render, it)
	}
	it = withMCPMetrics(server, name, it)
	it = mcpclient.WithURLConcurrency(server, r.urlMode(server), safe, it).(tool.InvokableTool)
	if r.guardEnabled && req.OnViolation != nil {
		it = WithIdentityGate(it, r.skills, req.OnViolation)
	}
	// 契约校验（批次二百九十五）：identity 之外（checksum 打原文）、预算/掩码/标注
	// 层之内（校验打原始输出，截断后校验=假漂移）。
	it = WithSchemaGuard(server, name, it)
	wrapped := WithTimeoutFor(r.toolTimeout, it)
	if r.auditGate != nil && r.auditEmitter != nil {
		mutating := agentrun.IsMutatingTool(name)
		if readOnly {
			mutating = false
		}
		op := policy.Op{Type: policy.OpToolCall, Mode: policy.Normalize(req.PolicyMode),
			Tool: name, Mutating: policy.Mutating(mutating)}
		wrapped = WithAuditGate(r.auditGate, op,
			func(_ policy.Op, dec policy.Decision) { r.auditEmitter(req, name, dec) }, wrapped)
	}
	budget := r.outputBudget
	if b, ok := r.serverBudgets[server]; ok && b != 0 {
		budget = b // per-server 覆盖（负=关；0=跟全局）
	}
	if budget > 0 {
		wrapped = WithOutputBudget(budget, r.spillRoot, r.spillTTL, req, retrievable, wrapped)
	}
	// 注入嫌疑扫描+advisory（批次二百九十五补 LLM 主路径——此前只链直调路径有扫）：
	// 最外层（预算截断/掩码后的最终文本才是进上下文的文本，扫面=模型见面）。
	wrapped = WithInjectionScan(server, name, wrapped)
	return wrapped
}

// grantServers grant 列表的 server 名（去重保序）。
func grantServers(grants []agents.ToolGrant) []string {
	seen := map[string]bool{}
	names := make([]string, 0, len(grants))
	for _, g := range grants {
		if !seen[g.Server] {
			seen[g.Server] = true
			names = append(names, g.Server)
		}
	}
	return names
}

// missingToolsNotice prompt-tools 一致性守卫的诚实性声明段（注入系统提示尾段）。
// 无数据口径的纪律：宁可报告「不可用」，不可编造——占位数据是评测与实弹共同钉死的
// 红线（2026-09-14/09-20 两轮真 LLM 评测的挂因即此）。
func missingToolsNotice(missing []string) string {
	return "【工具面缺失声明（系统级纪律）】以下声明的 MCP 采集工具当前不可用：" +
		strings.Join(missing, "、") +
		"。原因是工具面未装配或不可达，属环境事实，不是需要你弥补的空缺。因此你必须：" +
		"1) 绝不虚构工具调用记录（executed_steps）或任何采集数据；" +
		"2) 无法采集的证据项在 evidence 中如实写「工具不可用，未能采集」，不得用占位内容填充；" +
		"3) 置信度按无实测数据口径下调；" +
		"4) 小结中明确提示需修复工具面后重新诊断。"
}

// applyGuard 内建工具的身份守卫覆盖（MCP 工具在 toolsFor 主循环已就地包裹）。
// 守卫关闭或未回调时原样返回；非 use_skill 工具在守卫内部零成本透传。
func (r *Runner) applyGuard(req RunRequest, tools []tool.BaseTool) []tool.BaseTool {
	if !r.guardEnabled || req.OnViolation == nil {
		return tools
	}
	out := make([]tool.BaseTool, len(tools))
	for i, t := range tools {
		if it, ok := t.(tool.InvokableTool); ok {
			out[i] = WithIdentityGate(it, r.skills, req.OnViolation)
		} else {
			out[i] = t
		}
	}
	return out
}

// dedupTools 按工具注册名去重（保序）：重复 allow 授予防双注入。
func dedupTools(tools []tool.BaseTool) []tool.BaseTool {
	seen := map[string]bool{}
	out := make([]tool.BaseTool, 0, len(tools))
	for _, t := range tools {
		name := toolName(t)
		if name == "" { // 无注册名（测试假体等）不参与去重，直接保留
			out = append(out, t)
			continue
		}
		if !seen[name] {
			seen[name] = true
			out = append(out, t)
		}
	}
	return out
}

// toolName 从工具元信息取名（Info 失败回退空串——留痕的 tool 字段允许空，裁决不受影响）。
func toolName(t tool.BaseTool) string {
	if info, err := t.Info(context.Background()); err == nil && info != nil {
		return info.Name
	}
	return ""
}

// InvokeTool 供编排面直调单个 MCP 工具（不经 LLM——A1 确定性巡检采集，spec
// 2026-09-14-aiops-uplift-design §1）：与采集面同一装饰链（并发治理+超时+审计门+
// 输出预算+掩码，批次五十六对齐——此前直调缺预算/掩码可无界炸上下文），调用方
// 只传只读工具名；server 被页面禁用或池不可达即报错，由调度器回落存量路径。
func (r *Runner) InvokeTool(ctx context.Context, req RunRequest, server, name, argsJSON string) (string, error) {
	if r.pool == nil {
		return "", ekiterrors.New("MCP 池未装配")
	}
	if r.mcpDisabledGlobal()[server] {
		return "", ekiterrors.Newf("MCP server %s 已被禁用", server)
	}
	// 本人可用面（批次六百二十六）：与全局停用同语义（编排面直调也受限——链 tool
	// 节点不能绕过用户开关）。
	if agents.AssetScopeFrom(ctx).MCPDisabled(server) {
		return "", ekiterrors.Newf("MCP server %s 已被本人可用面关闭", server)
	}
	// 集群变体解析（批次三百四十）：编排面直调与 LLM 面同一解析语义——巡检/链节点
	// 在集群绑定会话里同样打到绑定集群的工具面。
	server, ok := r.resolveClusterVariant(ctx, server, req.Cluster)
	if !ok {
		return "", ekiterrors.Newf("MCP server %s 的集群变体（@%s）已被禁用，不回退基础面", server, req.Cluster)
	}
	specs := []agentkitmcp.ToolSpec{{Server: server, Allow: []string{name}}}
	res, err := r.pool.Tools(ctx, specs) // 池出口已含 errorAsObservation，不再二次包裹
	if err != nil {
		return "", ekiterrors.Wrapf(err, "取工具 %s/%s 失败", server, name)
	}
	if ferr, ok := res.Failed[server]; ok {
		return "", ekiterrors.Wrapf(ferr, "取工具 %s/%s 失败", server, name)
	}
	var found tool.InvokableTool
	for _, t := range res.Tools {
		// ⭐ 按「server + 裸名」精确比较（批次四百五十六）：mcpkit v0.9.0 起
		// Info().Name 是**暴露名**（server.裸名）⇒ 拿裸名直接比**永不成立**
		// ⇒ 编排面直调恒「工具不可用」（实测）。
		if it, ok := t.(tool.InvokableTool); ok && toolIsRaw(toolName(t), server, name) {
			found = it
			break
		}
	}
	if found == nil {
		return "", ekiterrors.Newf("工具不可用: %s/%s", server, name)
	}
	hints := r.pool.Hints(server)
	inner := withMCPMetrics(server, name, found) // 调用观测最内层（批次五十六 B）
	// 契约校验（批次二百九十五）：打原始输出（预算截断后校验=假漂移）。
	inner = WithSchemaGuard(server, name, inner)
	if mode := r.urlMode(server); mode != "" && mode != "concurrent" {
		inner = mcpclient.WithURLConcurrency(server, mode, hintsFor(hints, name).ConcurrentSafe(), inner).(tool.InvokableTool)
	}
	wrapped := WithTimeoutFor(r.toolTimeout, inner)
	if r.auditGate != nil && r.auditEmitter != nil {
		// 编排面直调工具白名单（curated 只读集，代码评审管控）+ 注解只读覆盖（批次
		// 五十六）：动词启发式对 run_analyzers/healthcheck 类「run*」命名误报变异，
		// 白名单与注解显式只读双重豁免——审计门语义不变（照常留痕，readonly →
		// auto_proceed）。
		mutating := agentrun.IsMutatingTool(name) && !schedulerReadonlyTools[name]
		if h, ok := hintsForOk(hints, name); ok && h.ReadOnly {
			mutating = false
		}
		op := policy.Op{Type: policy.OpToolCall, Mode: policy.Normalize(req.PolicyMode),
			Tool: name, Mutating: policy.Mutating(mutating)}
		wrapped = WithAuditGate(r.auditGate, op,
			func(_ policy.Op, dec policy.Decision) { r.auditEmitter(req, name, dec) }, wrapped)
	}
	budget := r.outputBudget
	if b, ok := r.serverBudgets[server]; ok && b != 0 {
		budget = b // per-server 覆盖（负=关；0=跟全局）
	}
	if budget > 0 {
		// 编排面直调（链 tool 节点/A1 确定性采集）：无 agent 授予语境，截断提示保持
		// 存量落盘路径形态（retrievable=false）。
		wrapped = WithOutputBudget(budget, r.spillRoot, r.spillTTL, req, false, wrapped)
	}
	if r.maskEnabled {
		masker := logredact.NewMasker()
		masker.AddSecret(req.Host)
		wrapped = WithRedactMask(masker, wrapped)
	}
	// 注入嫌疑扫描+advisory（批次一百九十一 R13/二百九十五升级）：装饰链最外层——
	// 预算/掩码后的最终文本才是进上下文的文本；命中计数+数据边界尾注。
	wrapped = WithInjectionScan(server, name, wrapped)
	ctx = mcpclient.WithRequestMeta(ctx, map[string]any{
		mcpclient.MetaSessionID: req.SessionID,
		mcpclient.MetaCaller:    "chain", // 编排面确定性直调（链 tool 节点）
	})
	out, err := wrapped.InvokableRun(ctx, argsJSON)
	// 注入计数与契约校验已收编进装饰器（批次二百九十五）：此前 inline 二次计数
	//（与 WithInjectionScan 双算，指标×2 虚高）+校验打在截断后文本（大输出假漂移）。
	return out, err
}

// ToolAvailable 工具在当前 MCP 面是否可用（池装配+页面未禁用+真名存在；不发起调用）。
// 链模板保存期「工具存在性」校验（chain_svc ⚠ 级警告）与试调前置提示的数据源。
func (r *Runner) ToolAvailable(server, name string) bool {
	if r.pool == nil || r.mcpDisabledGlobal()[server] {
		return false
	}
	res, err := r.pool.Tools(context.Background(), []agentkitmcp.ToolSpec{{Server: server, Allow: []string{name}}})
	if err != nil || len(res.Failed) > 0 {
		return false
	}
	for _, t := range res.Tools {
		// ⭐ 同上：按「server + 裸名」精确比较（暴露名 ≠ 裸名，批次四百五十六）。
		if _, ok := t.(tool.InvokableTool); ok && toolIsRaw(toolName(t), server, name) {
			return true
		}
	}
	return false
}

// toolIsRaw 工具的暴露名是否就是「该 server 的裸名」。
//
// ⭐ 形态：暴露名 = server + "." + 裸名（mcpkit v0.9.0 起）。server 已知时
// **精确比较**最准（不依赖后缀猜测，工具名本身含点时也不误判）。
// 兼容旧形态（暴露名 == 裸名，无命名空间）⇒ 两种都认。
func toolIsRaw(exposed, server, raw string) bool {
	if exposed == "" || raw == "" {
		return false
	}
	if exposed == raw {
		return true
	}
	return exposed == server+"."+raw
}

// schedulerReadonlyTools 编排面可直调的只读工具白名单（A1 sysprobe / A5 datasources /
// A7 k8sgpt analyze——explain:false 纯诊断数据，无 AI 调用）。
var schedulerReadonlyTools = map[string]bool{
	"run_analyzers": true, "list_analyzers": true,
	"prom_query": true, "am_alerts": true, "nms_alerts": true,
	"loki_query_range": true, "loki_labels": true, "es_search": true, // 批次九十 datasources 五源扩面
	"analyze": true,
}

// ptcTableFrom 本环节工具表→PTC 绑定表（批三百零五）：name→InvokableRun 直通（工具
// 自身的装饰链在包装层已就位，绑定调用走同一链——审计门/超时/预算+spill/掩码）。
func ptcTableFrom(tools []tool.BaseTool) []ptc.ToolTableEntry {
	var out []ptc.ToolTableEntry
	for _, t := range tools {
		it, ok := t.(tool.InvokableTool)
		if !ok {
			continue
		}
		out = append(out, ptc.ToolTableEntry{
			Name: toolName(t),
			Run:  func(ctx context.Context, args string) (string, error) { return it.InvokableRun(ctx, args) },
		})
	}
	return out
}

// toolAliasesFor 工具名别名表：把 MCP 工具的**裸名**注册为「带 server 前缀的规范名」的别名。
//
// # 为什么需要（2026-10-30 实弹，生产环境）
//
// 暴露给模型的名字 = `server + "." + 裸名`（mcpkit v0.9.0 起 = `tool.Info().Name`，
// 见 mcpkit/mcp/catalog.go `qualifiedName`）。模型有时用**裸名**调用
// （如 `run_readonly_commands` 而非 `ask-ops.run_readonly_commands`）⇒
// eino 的 ToolNode 索引里只有全名 ⇒ 报
// `[NodeRunError] tool run_readonly_commands not found in toolsNode indexes`
// ⇒ **整步失败**（不是单次调用失败）⇒ 链降级、报告少一环
// （实弹：变体链第 3 步 `imports/obs-analyst` 失败；模型随后用全名自我纠正成功，
// 但第一步已把步骤打成 failed，且变更类工具在场时整步重试会被跳过）。
//
// 修法：agent v0.12.0 起暴露 `Config.ToolAliases`（eino 原生能力）⇒ 本层把裸名注册为别名。
//
// # 推导**精确不猜**
//
// 只剥「**本专家实际会用的 server 前缀**」（server 名来自 `def.Tools` 授予面，
// 集群变体名一并计入——变体下暴露名是 `server@cluster.裸名`）：
// `ask-ops.foo.bar` ⇒ 裸名 `foo.bar`（工具名本身含点也不误判，因为只剥一层已知前缀）。
// 平台内置工具（暴露名即裸名，如 `todo_plan`）不产生候选。
//
// # ⚠️ 冲突必须避开（上游硬警告）
//
// eino 的 `applyAliasConfigs` 在**别名与另一个工具的规范名或另一个别名冲突**时会让
// **整个 ToolsNode 构造失败** ⇒ 该 agent 一个工具都调不了（比原缺陷更糟）。
// ⇒ 冲突候选**跳过不注册**：裸名撞上别的工具规范名 ⇒ 跳过；同名裸名来自两个 server
// ⇒ 只取第一个（上游口径「只能择一」）。
func (r *Runner) toolAliasesFor(ctx context.Context, def *agents.AgentDef, req RunRequest, tools []tool.BaseTool) map[string]compose.ToolAliasConfig {
	if len(tools) == 0 || len(def.Tools) == 0 {
		return nil
	}
	// 前缀集合 = 本专家实际会用的 server 名（基础名 + 集群变体名）。
	prefixes := map[string]bool{}
	for _, g := range def.Tools {
		if g.Server == agents.BuiltinServerName {
			continue // 平台内置工具暴露名即裸名，不产生候选
		}
		prefixes[g.Server] = true
		if v, ok := r.resolveClusterVariant(ctx, g.Server, req.Cluster); ok && v != g.Server {
			prefixes[v] = true
		}
	}
	// 规范名集合（冲突判定的基准）：含 MCP 工具与平台内置工具。
	canonical := make(map[string]bool, len(tools))
	for _, t := range tools {
		canonical[toolName(t)] = true
	}
	out := make(map[string]compose.ToolAliasConfig)
	used := make(map[string]bool, len(tools))
	for _, t := range tools {
		exposed := toolName(t)
		for p := range prefixes {
			if !strings.HasPrefix(exposed, p+".") {
				continue
			}
			bare := strings.TrimPrefix(exposed, p+".")
			if bare == "" {
				continue
			}
			if canonical[bare] {
				continue // 与另一个工具的规范名冲突 ⇒ 跳过（注册会让整个 ToolsNode 构造失败）
			}
			if used[bare] {
				continue // 同名裸名来自两个 server ⇒ 只取第一个
			}
			out[exposed] = compose.ToolAliasConfig{NameAliases: []string{bare}}
			used[bare] = true
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// markReadonlyTool 只读工具白名单登记：双形态键（暴露名 ask-ops.run_readonly_commands
// + 裸名 run_readonly_commands）。
//
// 两侧查表形态不同，必须都登记（r6 实弹根修）：
//   - stepToolsetMutating 先 RawToolName(toolName(t)) 再查表 ⇒ 查裸名；
//   - sideEffectObserver 直接查事件里的 ev.Tool——该字段来自模型 tool call 的
//     call.Name，模型可经别名调裸名（r6 Qwen4 实弹 381/386 次裸名），也可调暴露名
//     ⇒ 两种形态都要命中。
//
// 此前只登记暴露名：裸名调用在 observer 查表 MISS ⇒ run_readonly_commands 被动词
// 启发式误判变更类 ⇒ tracker 置位 ⇒ 协议重试被守卫拒绝（「已执行变更类工具」）——
// r6 五份协议违规里的四份因此丧失自纠机会；同源地 stepToolsetMutating 也算不出
// 「纯只读工具集」，loopReconcile 缝不会装配。
func markReadonlyTool(readonlyTools map[string]bool, exposed string) {
	if readonlyTools == nil || exposed == "" {
		return
	}
	readonlyTools[exposed] = true
	if raw := mcpclient.RawToolName(exposed); raw != "" && raw != exposed {
		readonlyTools[raw] = true
	}
}
