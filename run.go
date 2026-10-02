// run.go — 服务装配主流程（批次二十七自 main.go 拆出）：存储/凭证/领域包/引擎/服务/HTTP
// 依序装配，后台任务统一交 background.go。装配顺序即正确性的注释原样保留（停机顺序、
// boot 首扫先于 MCP 装配等约束见各段）。boot 与 reload-rebuild 的 Runner/IntentRouter
// 构造收敛为 buildRunner/buildIntentRouter 唯一出口——双链漂移此前是最大的隐性同步负担。
package main

import (
	"context"
	cryptorand "crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"git.enjoye.top/enjoydream/ekit/data/timertask"
	hmetrics "git.enjoye.top/enjoydream/ekit/hertz/metrics"
	"github.com/cloudwego/eino/callbacks"
	einomodel "github.com/cloudwego/eino/components/model"
	"github.com/nats-io/nats.go"
	"github.com/redis/go-redis/v9"

	"git.enjoye.top/enjoydream/agentkit/knowledge/rag"
	agentkitmcp "git.enjoye.top/enjoydream/agentkit/mcp"
	"git.enjoye.top/enjoydream/agentkit/obsx"
	routerkit "git.enjoye.top/enjoydream/agentkit/router"
	"git.enjoye.top/enjoydream/ekit/bootstrap"
	"git.enjoye.top/enjoydream/ekit/hertz/health"
	mw "git.enjoye.top/enjoydream/ekit/middleware"
	"git.enjoye.top/enjoydream/ekit/observability/logx"
	"github.com/mark3labs/mcp-go/client/transport"

	"git.enjoye.top/enjoydream/agentkit/logredact"
	agentkitworker "git.enjoye.top/enjoydream/agentkit/worker"
	bianquehandlers "git.enjoye.top/enjoydream/bianque/biz/handler/bianque"
	bianqueapi "git.enjoye.top/enjoydream/bianque/biz/router"
	"git.enjoye.top/enjoydream/bianque/internal/accesslog"
	"git.enjoye.top/enjoydream/bianque/internal/agents"
	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	mcpserver "git.enjoye.top/enjoydream/bianque/internal/mcpserver"
	"git.enjoye.top/enjoydream/bianque/internal/cluster"
	"git.enjoye.top/enjoydream/bianque/internal/conf"
	bianqueconsole "git.enjoye.top/enjoydream/bianque/internal/console"
	"git.enjoye.top/enjoydream/bianque/internal/credentials"
	"git.enjoye.top/enjoydream/bianque/internal/engine/dispatch"
	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/engine/policy"
	"git.enjoye.top/enjoydream/bianque/internal/engine/runner"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	enginetools "git.enjoye.top/enjoydream/bianque/internal/engine/tools"
	"git.enjoye.top/enjoydream/bianque/internal/im"
	"git.enjoye.top/enjoydream/bianque/internal/llm"
	"git.enjoye.top/enjoydream/bianque/internal/mcpclient"
	"git.enjoye.top/enjoydream/bianque/internal/metrics"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/obs"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/search"
	"git.enjoye.top/enjoydream/bianque/internal/service"
	"git.enjoye.top/enjoydream/bianque/internal/skills"
	"gorm.io/gorm"

	"github.com/cloudwego/eino/components/tool"
	hertzapp "github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/app/server"
)

// buildRunner Runner 构造唯一出口（boot 与 reload-rebuild 共用）。overrides 在 boot 时
// 为 nil——WithSkillOverrides 直存字段，nil 与「不调」等价（runner.go 直存语义）。
// todoStore nil=进程内缺省实现（单副本）；cluster 模式传 DB 后端（跨副本认领共享）。
func buildRunner(reg *agents.Registry, pool *agentkitmcp.Pool, models *llm.ModelRouter,
	skillsLib *skills.Library, overrides map[string][]string, cfg *conf.Config,
	builtin map[string][]tool.BaseTool, builtinRegistry map[string]tool.BaseTool,
	urlServers map[string]bool, policyGate *policy.Gate,
	auditEmit func(runner.RunRequest, string, policy.Decision), todoStore runner.TodoStore,
	memoryRecall func(host, cluster string) string) *runner.Runner {
	return runner.NewRunner(reg, pool, models).WithSkills(skillsLib).WithSkillOverrides(overrides).
		WithToolTimeout(cfg.MCP.ToolTimeout.Std()).WithBuiltinTools(builtin).WithBuiltinRegistry(builtinRegistry).WithURLServers(urlServers). // 内置工具：slug 兼容路径 + platform 授予注册表
		WithURLConcurrencyModes(urlConcurrencyModes(cfg.MCP.Servers, cfg.MCP.Concurrency, urlServers)).                                       // 批次五十六：url 并发档（serial|annotations|concurrent 可切换）
		WithBudgetConf(cfg.MCP.OutputBudget, cfg.MCP.SpillDir).WithOutputMasking(cfg.MCP.MaskOutput).                                         // A3/A4 输出治理
		WithServerBudgets(serverBudgets(cfg.MCP.Servers)).                                                                                    // 批次五十六 B：per-server 预算覆盖
		WithSkillBudget(cfg.Skills.ListBudget, cfg.Skills.ContentCap).                                                                        // 批次五十三：技能清单预算/全文上限
		WithGuardEnabled(cfg.GuardOn()).                                                                                                      // 身份守卫（spec 2026-09-15-tool-identity-otel-guard-design P2；reload 重建不丢开关）
		WithTodoStore(todoStore).                                                                                                             // 批次四十九：跨副本任务清单（nil=缺省进程内）
		WithMemoryRecall(memoryRecall).                                                                                                       // 批次八十：分层记忆召回（nil=未装配；db 闭包组合根注入保依赖方向）
		WithAudit(policyGate, auditEmit)
}

// serverBudgets 提取 per-server 输出预算覆盖（0=跟全局不进表；负=该 server 关预算）。
func serverBudgets(servers map[string]conf.MCPServer) map[string]int {
	out := map[string]int{}
	for name, s := range servers {
		if s.OutputBudget != 0 {
			out[name] = s.OutputBudget
		}
	}
	return out
}

// urlConcurrencyModes 解析各 url server 生效并发档（per-server 覆盖全局，缺省 serial；
// 非法值已在 conf 装载期拒载）。
func urlConcurrencyModes(servers map[string]conf.MCPServer, global string, urlServers map[string]bool) map[string]string {
	out := make(map[string]string, len(urlServers))
	for name := range urlServers {
		out[name] = conf.EffectiveMCPConcurrency(servers, global, name)
	}
	return out
}

// builtinURLServers 从有效 MCP 配置提取 url 模式且启用的 server 集（并发治理判定）。
func builtinURLServers(servers map[string]conf.MCPServer) map[string]bool {
	out := map[string]bool{}
	for name, s := range servers {
		if s.IsEnabled() && s.URL != "" {
			out[name] = true
		}
	}
	return out
}

// buildIntentRouter 意图路由构造唯一出口（boot 与 reload-rebuild 共用）：构造 + 插拔视图
// 注入（路由各层闸门 + LLM 候选面）。
func buildIntentRouter(models *llm.ModelRouter, tbl *agents.RoutingTable,
	plug *agents.Plugboard) (*scheduler.IntentRouter, error) {
	intent, err := scheduler.NewIntentRouter(intentModel(models), tbl)
	if err != nil {
		return nil, fmt.Errorf("意图路由装配失败: %w", err)
	}
	if err := intent.SetPlug(plug); err != nil {
		return nil, fmt.Errorf("意图路由插拔视图注入失败: %w", err)
	}
	return intent, nil
}

// setupCredentialPlane 凭证平面装配（spec 2026-09-11-credential-plane-design §2）：
// 类型注册 → 主密钥 → 存储 → 注入器。主密钥与 staging 根都从 sqlite 路径的目录派生——
// e2e 用 BQ_SQLITE_PATH 隔离数据时随之隔离（此前 staging 根硬编码 data/run，e2e 的
// NewStager boot 清扫会波及本机实例的同目录 staging 产物——2026-09-14 实弹踩坑）。
func setupCredentialPlane(cfg *conf.Config, app *bootstrap.App, db *gorm.DB,
	log logx.Logger) (*credentials.Registry, *credentials.Store, *credentials.Stager, *credentials.MasterKey, error) {
	credReg, credWarns := credentials.NewRegistry()
	for _, w := range credWarns {
		log.Warnf("凭证类型加载告警: %v", w)
	}
	dataDir := filepath.Dir(cfg.Storage.SQLite.Path)
	credKey, err := credentials.LoadMasterKey(os.Getenv(cfg.Credentials.MasterKeyEnv), dataDir)
	if err != nil {
		return nil, nil, nil, nil, fmt.Errorf("凭证主密钥装配失败: %w", err)
	}
	if os.Getenv(cfg.Credentials.MasterKeyEnv) == "" {
		log.Warnf("未配置 %s：主密钥已生成于 %s/credentials.key（跨部署迁移请显式配置，双副本必须一致）", cfg.Credentials.MasterKeyEnv, dataDir)
	}
	credStore := credentials.NewStore(db, credKey, credReg)
	credStager := credentials.NewStager(credReg, credStore, filepath.Join(dataDir, "run", "credentials"), cfg.Cluster.InstanceID)
	app.AddResource("credential-staging", func(ctx context.Context) error {
		credStager.Cleanup()
		return nil
	})
	return credReg, credStore, credStager, credKey, nil
}

// setupDomainPacks 领域包装配（平台化：文件管定义、DB 管状态；spec §3/§4）：种子落盘 →
// 技能库/名册/路由表/链/元数据/MCP 声明加载 → 初始插拔视图以 DB 为准（启停状态跨重启
// 持久，spec §4；残留已卸载 slug 的行顺手清理）→ 写入快照持有点。返回加载容器（批次
// 五十三：MCPDecls 供池装配合并）与包警告。
func setupDomainPacks(ctx context.Context, cfg *conf.Config, db *gorm.DB,
	log logx.Logger) (*agents.LoadOutcome, []string, error) {
	if err := seedExperts(cfg.Experts.Dir, initExpertsFlag(), log); err != nil {
		return nil, nil, fmt.Errorf("seed 专家包落盘失败: %w", err)
	}
	// 技能库随领域包外置（<包>/skills/ + _shared/skills/；reload 热替换）——批次五十三起
	// 随 LoadExperts 单点装配（容器字段），不再独立扫描。包级禁用（bq_plugin）整包跳过。
	disabledPacks, err := repo.ListDisabledPlugins(ctx, db)
	if err != nil {
		return nil, nil, err
	}
	packOff := make(map[string]bool, len(disabledPacks))
	for _, n := range disabledPacks {
		packOff[n] = true
	}
	out, err := agents.LoadExperts(os.DirFS(cfg.Experts.Dir), cfg.Scheduler.MaxDepth,
		agents.WithDisabledPacks(packOff))
	if err != nil {
		return nil, nil, err
	}
	reg, tbl, metas, chains, skillLib, warns := out.Reg, out.Table, out.Metas, out.Chains, out.Skills, out.Warnings()
	toggles, err := repo.ListExpertToggles(ctx, db)
	if err != nil {
		return nil, nil, err
	}
	disabled := map[string]bool{}
	for _, t := range toggles {
		if t.Disabled {
			disabled[t.Slug] = true
		}
	}
	_ = repo.DeleteExpertTogglesNotIn(ctx, db, reg.Slugs())
	mcpToggles, err := repo.ListMcpToggles(ctx, db)
	if err != nil {
		return nil, nil, err
	}
	mcpOff := map[string]bool{}
	for _, t := range mcpToggles {
		if t.Disabled {
			mcpOff[t.Server] = true
		}
	}
	snapStore.Store(&agents.Snapshot{Reg: reg, Table: tbl, Metas: metas, Chains: chains, Skills: skillLib,
		Plug: agents.NewPlugboard(reg.Slugs(), disabled), MCPDisabled: mcpOff})
	return out, warns, nil
}

// setupMCPPool MCP 池装配：boot 首扫凭证 pack 类型（必须先于 pool 组装——conf 绑定
// pack 分发类型的 fail-fast 校验与 staging 都发生在 pool 组装，晚注册会把合法绑定误判
// 为配置错误，自挖 bug ①）→ conf 凭证引用 fail-fast → url 传输校验 → staging（密钥文件
// 落盘 + env 追加）→ ServerConfig 构建。servers=有效配置视图（批次五十三：conf ⊕ 包声明，
// EffectiveMCPServers 产出）。返回补发 credentials_staged 事件所需的装载账。
func setupMCPPool(ctx context.Context, servers map[string]conf.MCPServer, expertsDir string,
	idleReap time.Duration, connectTimeout time.Duration, credReg *credentials.Registry,
	credStager *credentials.Stager, log logx.Logger, oauth mcpclient.OAuthHooks,
	approvalSecret string) (*agentkitmcp.Pool,
	map[string][]string, map[string]*credentials.Staged, error) {
	for _, w := range credReg.ReloadPacks(expertsDir) {
		log.Warnf("凭证类型加载告警: %v", w)
	}
	var pool *agentkitmcp.Pool
	stagedRefs := map[string][]string{}           // server→conf 引用（补发 credentials_staged 事件用）
	stagedOut := map[string]*credentials.Staged{} // server→装载结果
	if len(servers) == 0 {
		return pool, stagedRefs, stagedOut, nil
	}
	// conf 凭证引用 fail-fast：类型未声明属配置错误（spec §7.1），启动即败
	for name, sc := range servers {
		for _, ref := range sc.Credentials {
			typ, _, _ := strings.Cut(ref, ":")
			if _, ok := credReg.Get(typ); !ok {
				return nil, nil, nil, fmt.Errorf("MCP server %s 凭证引用 %q 类型未声明", name, ref)
			}
		}
	}
	var cfgs []agentkitmcp.ServerConfig
	for name, srv := range servers {
		if !srv.IsEnabled() {
			if srv.FromPack == "" { // 包条目未激活是常态（装包≠开洞），不噪音
				log.Warnf("MCP server %s 已禁用（enabled=false），相关 agent 将走降级路径", name)
			}
			continue
		}
		// url 模式 fail-fast：凭证平面不覆盖 HTTP 传输（密钥走 headers 的 $ENV 引用）；
		// 置于 staging 之前，避免凭证白装载一场后才报配置错误。
		if srv.URL != "" && len(srv.Credentials) > 0 {
			return nil, nil, nil, fmt.Errorf("MCP server %s: url 传输不支持凭证引用", name)
		}
		// staging：密钥文件落盘 + env 追加（agentkit 对含 = 条目按字面注入，白名单不外泄）
		var envExtra []string
		if len(srv.Credentials) > 0 {
			staged, err := credStager.Stage(ctx, name, srv.Credentials)
			if err != nil {
				return nil, nil, nil, fmt.Errorf("MCP server %s 凭证装载失败: %w", name, err)
			}
			envExtra = staged.Env
			stagedRefs[name] = srv.Credentials
			stagedOut[name] = staged
			for _, sk := range staged.Skipped {
				log.Warnf("凭证 %s 未装载: %s（%s）", name, sk.Name, sk.Reason)
			}
		}
		// 受审变更执行通道密钥（批次九十四）：ask-ops 子进程校验执行凭据（BQ_APPROVAL_SECRET）
		// 与审批签发同源；密钥经 env 注入不进 LLM 上下文（BQ_SSH_CONFIG_DIR 同例）。
		// secret 缺省随机但组合根预生成后此处必非空——空值会让工具侧 fail-closed。
		if name == "ask-ops" && approvalSecret != "" {
			envExtra = append(envExtra, "BQ_APPROVAL_SECRET="+approvalSecret)
		}
		sc, err := mcpclient.BuildServerConfig(name, srv, envExtra, oauth)
		if err != nil {
			return nil, nil, nil, err
		}
		if sc.Timeout == 0 && connectTimeout > 0 {
			// 超时分层（批次五十六 B）：per-server timeout 缺省时回落 mcp.connect_timeout
			// 全局连接/列工具预算（调用超时仍走 mcp.tool_timeout，互不相干）。
			sc.Timeout = connectTimeout
		}
		cfgs = append(cfgs, sc)
	}
	if len(cfgs) > 0 {
		pool = agentkitmcp.NewPool(cfgs...)
		if idleReap > 0 { // 连接闲置回收（agentkit 租约面；Close 随停机停止）
			pool.StartIdleReaper(idleReap, idleReap)
		}
		// 请求侧上下文透传（批次五十六 B）：session/trace/caller 经 ctx 注入每笔
		// MCP 调用 _meta（agentkit v0.10.20 metaClient），serverkit 侧进审计。
		pool.RequestMeta = mcpclient.RequestMetaFromCtx
	}
	return pool, stagedRefs, stagedOut, nil
}

func runApp(cfg *conf.Config, app *bootstrap.App, log logx.Logger) error {
	rootCtx := app.Context()

	// OTel 被动观测面（spec 2026-09-15-tool-identity-otel-guard-design P3）：
	// enable=false 或 endpoint 空 = noop（零开销）；span 属性词表见 scheduler/observe.go。
	otelShutdown, err := obs.InitOTel(rootCtx, cfg.OTel)
	if err != nil {
		log.Warnf("OTel 初始化失败（观测面降级 noop）: %v", err)
	} else {
		app.AddResource("otel", otelShutdown)
		if cfg.OTel.Enable && cfg.OTel.Endpoint != "" {
			log.Infof("OTel 已启用: endpoint=%s sample=%v", cfg.OTel.Endpoint, cfg.OTel.SampleRatio)
		}
	}

	// ── 存储层 ──
	db, err := repo.Open(cfg)
	if err != nil {
		return fmt.Errorf("open db: %w", err)
	}
	if err := repo.Migrate(rootCtx, db); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		return fmt.Errorf("acquire sql.DB: %w", err)
	}

	credReg, credStore, credStager, credKey, err := setupCredentialPlane(cfg, app, db, log)
	if err != nil {
		return err
	}

	// ── 领域包装配（平台化：文件管定义、DB 管状态；spec §3/§4）──
	outcome, packWarns, err := setupDomainPacks(rootCtx, cfg, db, log)
	if err != nil {
		return err
	}
	skillLib := outcome.Skills
	// 有效 MCP 配置视图（批次五十三）：conf ⊕ 包声明——定义随包（版本化/升级不丢），
	// 激活归 conf（同名覆盖；未激活的包 server 硬关并在池装配日志中静默）。
	effectiveMCP := agents.EffectiveMCPServers(cfg.MCP.Servers, outcome.MCPDecls)
	for _, w := range packWarns {
		log.Warnf("领域包警告: %s", w)
	}
	snap := snapStore.Load()
	reg := snap.Reg

	// 控制台自定义诊断链服务（spec 2026-09-18-chain-v2-workflow）：须先于 Guard 建立——
	// 启用模板的合成链顶 def 在 Guard 构建点并入（可派发不可路由：只喂 Guard，不动
	// 路由表/名册/插拔视图）；Run 缝待 sessions 就绪回填，bus 就绪后补挂广播。
	chainsSvc := service.NewChainSvc(db, nil, nil)
	chainsSvc.SetRegistered(func(slug string) bool {
		_, ok := snapStore.Load().Reg.Get(slug)
		return ok
	})
	chainsSvc.SetPackChains(func() map[string]*agents.ChainDef { return snapStore.Load().Chains })
	chainsSvc.SetLog(log)
	// mergeReg 链顶派发边合并（fail-open）：模板引用了已下线专家等异常时以包链基座
	// 运行并告警——引擎永不因坏模板拒绝启动/热替换，坏链步骤在运行期按 Guard-deny 降级留痕。
	mergeReg := func(base *agents.Registry) *agents.Registry {
		merged, err := base.WithExtraDefs(chainsSvc.ChainTopDefs(rootCtx))
		if err != nil {
			log.Warnf("自定义链注册失败（模板引用未注册专家？），以包链基座运行: %v", err)
			return base
		}
		return merged
	}
	// 路由词表并入（spec 2026-09-18-chain-v2-workflow §13.1）：声明 route_priority 的启用
	// 链可选路由；与全局词表同优先级冲突 fail-open 回包链词表（与 Guard 合并同韧性口径）。
	mergeTable := func(base *agents.RoutingTable) *agents.RoutingTable {
		merged, warns, err := base.WithExtraEntries(chainsSvc.ChainRouteEntries(rootCtx))
		if err != nil {
			log.Warnf("自定义链路由条目并入失败（与既有词表冲突？），以包链词表运行: %v", err)
			return base
		}
		for _, w := range warns {
			log.Warnf("自定义链路由词表警告: %s", w)
		}
		return merged
	}

	// ── 引擎装配 ──
	grd := dispatch.NewGuard(mergeReg(reg), cfg.Scheduler.MaxDepth)

	// 设置页模型配置（多档案+角色）→ 模型链装配；无档案存档时回落文件基座单档
	// （保留 strong/fallback 语义）。路由器随后注入回 settingsSvc，设置页保存即热换装。
	settingsSvc := service.NewSettingsSvc(db, cfg, credKey)
	models, err := settingsSvc.BuildRouter(rootCtx)
	if err != nil {
		return fmt.Errorf("模型链装配失败: %w", err)
	}
	settingsSvc.AttachRouter(models)
	if models.Mock() {
		log.Warnf("LLM 处于 mock 模式（%s=1 或未配置 API Key/模型）：意图走关键词表，agent 回复为占位报告", llm.MockEnv)
	}

	// OAuth 装配钩子（批次五十六 C）：TokenStore 走密封 DB；redirect base 复用
	// notify.base_url（控制台外网前缀），空=本机回退。授权单 manager 构造于 bus
	// 之后（事件钩子需要）。
	oauthHooks := mcpclient.OAuthHooks{
		RedirectURI: strings.TrimSuffix(cfg.Notify.BaseURL, "/") + "/api/v1/mcp/oauth/callback",
		Tokens: func(server string) transport.TokenStore {
			return mcpclient.NewSealedTokenStore(db, credKey, server)
		},
	}

	// 审批密钥单源（批次九十四）：standalone 缺省随机密钥在组合根预生成——同源喂给
	// NewApprovalSvc（签发）与 ask-ops 子进程 env（校验），受审执行凭据两端共享；
	// 此前随机密钥只在 NewApprovalSvc 内部生成，子进程无从知晓（受审通道 fail-closed）。
	if cfg.Approval.Secret == "" {
		cfg.Approval.Secret = service.NewApprovalSecret()
	}
	pool, stagedRefs, stagedOut, err := setupMCPPool(rootCtx, effectiveMCP, cfg.Experts.Dir,
		cfg.MCP.IdleReap.Std(), cfg.MCP.ConnectTimeout.Std(), credReg, credStager, log, oauthHooks,
		cfg.Approval.Secret)
	if err != nil {
		return err
	}

	// bus 只做进程内实时扇出（SSE/NATS/指标）；事件持久化在发布点同步落库（scheduler.pub /
	// service.publishEvent），SSE after 游标即 bq_event 自增 ID 单调空间——不再需要启动播种。
	bus := eventbus.New()
	chainsSvc.SetBus(bus)

	// OAuth 授权单管理（批次五十六 C）：required/authorized 两事件入系统事件流。
	oauthMgr := mcpclient.NewOAuthManager(func(typ string, payload map[string]any) {
		service.EmitSystemEvent(rootCtx, db, bus, typ, "info", payload)
	})

	if pool != nil {
		// OnError 接线（agentkit v0.9.3 起提供但一直未赋值）：建连失败/列举失败/白名单
		// 全 miss 此前只进池内静默跳过，运维侧完全不可见——统一落 mcp_pool_error 审计。
		pool.OnError = func(server string, err error) {
			log.Warnf("MCP server %s 异常: %v", server, err)
			service.EmitSystemEvent(rootCtx, db, bus, eventbus.EventMCPPoolError, "warn",
				map[string]any{"server": server, "error": err.Error()})
		}
	}

	// 凭证 API 服务层（pool 已定型，测试走其连接）；spawn 装载留痕在此补发（spec §9.1）。
	credSvc := service.NewCredentialSvc(db, bus, credReg, credStore, credKey, pool)
	credSvc.SetStager(credStager)
	credSvc.SetWarn(func(format string, args ...any) { log.Errorf(format, args...) })
	for name, refs := range stagedRefs {
		credSvc.EmitStaged(name, refs, stagedOut[name], "system", "boot")
	}
	scriptValidate, err := enginetools.NewScriptValidate()
	if err != nil {
		return fmt.Errorf("script_validate 装配失败: %w", err)
	}
	// 平台内置工具注册表（批次五十三续：授予驱动——agent.yaml `tools: [{server: platform,
	// allow: [...]}]` 按名解析；键=工具注册名）。builtin（按 slug）为存量包兼容路径，
	// 两种来源在 Runner 侧按工具名去重，新种子双路径并存不双注入。
	builtinRegistry := map[string]tool.BaseTool{"script_validate": scriptValidate}
	builtin := map[string][]tool.BaseTool{"platform/script-assistant": {scriptValidate}}

	// 知识检索（rag.backend 选择：local=TF-IDF 零依赖 / milvus=向量语义检索）。
	// milvus 配置不全或连接失败 → 回退 local 并告警——检索面永不因向量面缺失而禁用
	//（2026-09-28 Milvus 解禁批；此前 pending 关账由用户拍板解禁）。
	var kb rag.KnowledgeService
	var kbMilvus *rag.MilvusStore
	var kbLocal *rag.Local
	embedCfg := cfg.RAG.Embedding
	embedReady := embedCfg.BaseURL != "" && embedCfg.APIKeyEnv != "" && embedCfg.Model != "" && embedCfg.Dim > 0
	if strings.EqualFold(cfg.RAG.Backend, "milvus") {
		if !embedReady {
			log.Warnf("rag.backend=milvus 但 rag.embedding 配置不全（base_url/api_key_env/model/dim），回退 local TF-IDF")
		} else if ms, err := rag.NewMilvusStore(context.Background(), rag.MilvusConfig{
			Address:    cfg.RAG.Milvus.Address,
			Collection: cfg.RAG.Milvus.Collection,
		}, rag.NewOpenAIEmbedder(embedCfg.BaseURL, os.Getenv(embedCfg.APIKeyEnv), embedCfg.Model, embedCfg.Dim)); err != nil {
			log.Warnf("Milvus 连接失败（%s），回退 local TF-IDF: %v", cfg.RAG.Milvus.Address, err)
		} else {
			kbMilvus = ms
			kb = ms
			log.Infof("知识检索后端: milvus addr=%s collection=%s dim=%d", cfg.RAG.Milvus.Address, cfg.RAG.Milvus.Collection, embedCfg.Dim)
		}
	}
	if kb == nil {
		if l, err := rag.NewLocal(cfg.Knowledge.Dir); err == nil {
			kb = l
			kbLocal = l
			log.Infof("知识检索后端: local dir=%s", cfg.Knowledge.Dir)
		} else {
			log.Warnf("知识库初始化失败（检索面禁用）: dir=%s err=%v", cfg.Knowledge.Dir, err)
		}
	}
	if kb != nil {
		kbTool := kb.AsTool()
		if kbTool != nil {
			builtinRegistry["search_knowledge"] = kbTool
			builtin["platform/knowledge-base"] = []tool.BaseTool{kbTool}
		}
	}
	// milvus 首轮全量索引：异步不阻塞启动（embedding 逐文件网络调用，量随知识面增长）
	// local 后端的飞轮重扫接线（修 2026-10-01）：此前 kbRescanFn 只在 milvus 分支装配，
	// local 归档后仅靠检索期 10 分钟惰性重扫——新文档最长 10 分钟不可检索，K2 类
	// 「归档→立即可检」契约在缺省后端下形同虚设。
	kbRescanFn := func() {}
	var kbIndexFilesFn func(files []string) // nil=local（走 Rescan 全量重建）；注释契约见 background.go rescan 闭包
	if kbLocal != nil {
		kbRescanFn = kbLocal.Rescan
	}
	if kbMilvus != nil {
		kbRescanFn = func() { rescanMilvusIndex(kbMilvus, cfg.Knowledge.Dir, log) }
		kbIndexFilesFn = func(files []string) {
			for _, f := range files {
				content, err := os.ReadFile(filepath.Join(cfg.Knowledge.Dir, filepath.FromSlash(f)))
				if err != nil {
					continue
				}
				if ierr := kbMilvus.Index(context.Background(), f, string(content)); ierr != nil {
					log.Warnf("milvus 增量索引失败: file=%s err=%v", f, ierr)
				}
			}
		}
		go kbRescanFn()
	}
	// P5 概念类兜底检索（SearXNG 自建实例；base_url 空=关闭，概念类走引导话术降级——
	// 不注入工具、不派发节点）。必须在 WithBuiltinTools 之前装配。
	var websearchSvc search.Service
	if cfg.WebSearch.BaseURL != "" {
		ws := search.NewSearxng(cfg.WebSearch.BaseURL, cfg.WebSearch.Timeout.Std())
		ws.DefaultTopK = cfg.WebSearch.TopK
		wsTool := ws.AsTool()
		builtinRegistry["web_search"] = wsTool
		builtin["platform/websearch"] = []tool.BaseTool{wsTool}
		websearchSvc = ws
		log.Infof("公开资料检索已启用: %s（top_k=%d）——P5 概念类走 websearch 调研", cfg.WebSearch.BaseURL, cfg.WebSearch.TopK)
	}
	// 分层记忆平面（批次八十，对标 Octop octop-memory）：管理/召回/蒸馏同一服务；
	// memory_search 平台工具无条件注册（库空时返回未检索到，不构成噪音面），授予面
	// 由 seed 声明控制哪些专家可见。
	memorySvc := service.NewMemorySvc(db, models)
	{
		memTool := memorySvc.SearchTool()
		builtinRegistry["memory_search"] = memTool
		builtin["platform/memory"] = []tool.BaseTool{memTool}
	}
	// 召回闭包：runner assemble 经此取档案正文（engine 不依赖 repo；组合根注入）。
	memoryRecall := func(host, cluster string) string {
		return memorySvc.Recall(context.Background(), host, cluster)
	}

	// 操作审计门（spec 2026-09-14-policy-modes-audit-gate-design）：策略外置 experts/_shared/
	// operation_policy.yaml（seed 首启落盘；缺文件=内置基座），阈值 clamp 只降不升；
	// 解析失败 fail-fast——宁拒不启动不带错跑。
	auditPolicy, err := policy.LoadOverrides(os.DirFS(cfg.Experts.Dir))
	if err != nil {
		return fmt.Errorf("操作审计门策略加载失败: %w", err)
	}
	var auditArbiter policy.Arbiter // 灰区仲裁插件（可选）：v1 仅契约+fail-safe，LLM 适配器随首个真实灰区需求接线
	if cfg.Approval.LLMArbiter.Enabled {
		log.Warnf("approval.llm_arbiter.enabled=true 但仲裁适配器未接线（v1）：灰区规则将 fail-safe 升人审")
	}
	policyGate := policy.NewGate(auditPolicy, auditArbiter)
	log.Infof("操作审计门已装配: auto_max_risk=%d full_max_risk=%d rules=%d default_mode=%s",
		auditPolicy.AutoMaxRisk, auditPolicy.FullMaxRisk, len(auditPolicy.Rules), cfg.Approval.DefaultMode)

	// 工具面审计留痕回调（采集面逐次 operation_audited；spec §5 插点二）。sched 前置声明、
	// 闭包捕获变量——audit 事件仅在派发期触发，届时 sched 必已赋值；boot 与 reload-rebuild
	// 走同一条 buildRunner 链（批次二十七去双链）。
	var sched *scheduler.Scheduler
	auditEmit := func(req runner.RunRequest, toolName string, dec policy.Decision) {
		sched.PublishOperationAudited(req.SessionID, req.CaseID, req.StepID, toolName, dec, policy.Normalize(req.PolicyMode))
	}
	// 会话任务清单跨副本后端（批次四十九）：多副本认领模型下轮次可能落在任一副本，
	// todo 单行落库让任一副本的认领轮读到同一份计划；单副本保留进程内实现。
	// （曾因适配器签名与接口不符 + `_ = todoStore` 掩盖，装配实际从未生效。）
	var todoStore runner.TodoStore
	if cfg.Mode == "cluster" {
		todoStore = newDBTodoStore(db)
		log.Infof("跨副本任务清单后端已启用（cluster 模式，单行落库共享）")
	}
	// 流式用量出口（agentrun 开流专用通道，与下方 callbacks 用量面板互斥不双计）：
	// sched 前置声明、闭包捕获——PublishUsage 仅在派发期触发，届时必已赋值。
	usageSink := func(rec llm.UsageRecord) {
		log.Infof("llm usage: model=%s stage=%s prompt=%d completion=%d",
			rec.Model, rec.Agent, rec.PromptTokens, rec.CompletionTokens)
		metrics.ObserveLLM(rec.Model, rec.Agent, rec.PromptTokens, rec.CompletionTokens) // E2: tokens 指标（单案例成本可核算）
		sched.PublishUsage(rec)
	}
	rnr := buildRunner(reg, pool, models, skillLib, nil, cfg, builtin, builtinRegistry, builtinURLServers(effectiveMCP), policyGate, auditEmit, todoStore, memoryRecall).
		WithUsageSink(usageSink) // 流式用量面（agentrun 专用通道，与 callbacks 面板互斥不双计）

	intent, err := buildIntentRouter(models, mergeTable(reg.Routing()), snap.Plug)
	if err != nil {
		return err
	}

	// NATS 事件外发（可选）：cluster 模式配置 nats.url 时，bq_event 全量镜像到 NATS。
	var nc *nats.Conn
	if cfg.NATS.URL != "" {
		var err error
		// 无限重连：镜像是有损总线之外的可靠外发面，连接闪断（重连窗耗尽即永久 CLOSED、
		// 外发静默全灭，实弹审计）后必须自愈。
		nc, err = nats.Connect(cfg.NATS.URL, nats.Timeout(5*time.Second), nats.MaxReconnects(-1))
		if err != nil {
			return fmt.Errorf("NATS 连接失败: %w", err)
		}
		app.AddResource("nats", func(ctx context.Context) error {
			_ = nc.Flush()
			nc.Close()
			return nil
		})
		log.Infof("NATS 已连接: %s（事件外发启用）", logredact.Redact(cfg.NATS.URL))
	}

	// 通知器单实例共享（审批/自动化/身份违规/链 notify 同一 url/channel 配置；Notifier
	// 无状态——url/channel/baseURL/client 只读）。url 空=Notifier.send 内部空操作。
	notify := service.NewNotifier(cfg.Notify.URL, cfg.Notify.Channel, cfg.Notify.BaseURL)
	notify.SetSessionReports(cfg.Notify.SessionReportsOn()) // 终态报告卡开关（settings 页可热改）
	approvals := service.NewApprovalSvc(db, bus, cfg.Approval.Timeout.Std(), cfg.Approval.Secret).
		WithNotifier(notify)
	approvals.SetRequireSeparateApprover(cfg.Approval.RequireSeparateApprover)
	if cfg.Approval.FastTrack.Enabled { // N2：低风险短超时档；关闭时保持 Phase② 语义
		approvals = approvals.WithFastTrack(cfg.Approval.FastTrack.Timeout.Std(), cfg.Approval.FastTrack.MaxRisk)
		log.Infof("审批快速通道已启用: max_risk=%d timeout=%s",
			cfg.Approval.FastTrack.MaxRisk, cfg.Approval.FastTrack.Timeout.Std())
	}
	if cfg.Notify.URL != "" {
		log.Infof("审批 IM 推送已启用: channel=%s", cfg.Notify.Channel)
	}
	// ── 集群装配（worker 拉起语义：副本写库，leader 轮询认领编排）──
	instanceID := cfg.Cluster.InstanceID
	if instanceID == "" {
		instanceID, _ = os.Hostname()
	}
	if cfg.Approval.Secret == "bianque-cluster-secret" {
		log.Warnf("approval.secret 使用仓库示例值：仅限本机联调；生产部署必须经 BQ_APPROVAL_SECRET 环境变量注入真实密钥")
	}
	// 其余示例密钥同源告警（2026-09-22 安全批：仓库里的 e2e 示例值被原样带上生产，
	// 等于把 JWT 伪造/告警伪造能力公开）。
	if strings.HasPrefix(cfg.Auth.JWTSecret, "e2e-only-") {
		log.Warnf("auth.jwt_secret 使用仓库 e2e 示例值：任何拿到仓库的人可自签 admin token；生产必须经 BQ_JWT_SECRET 注入真实密钥")
	}
	if cfg.Alert.WebhookToken == "e2e-local-alert-token" {
		log.Warnf("alert.webhook_token 使用仓库 e2e 示例值：任何拿到仓库的人可伪造告警触发诊断链；生产必须注入真实 token")
	}
	// 定价表（可选）：conf llm.pricing → llm_usage 落库时计价并累加会话 cost_usd。
	pricing := make(map[string]scheduler.ModelPricing, len(cfg.LLM.Pricing))
	for name, p := range cfg.LLM.Pricing {
		pricing[name] = scheduler.ModelPricing{InputPerM: p.InputPerM, OutputPerM: p.OutputPerM}
	}
	// 结论合议层按流开关（spec 2026-09-15-verdict-judge-design）：flows 列表 → 集合门。
	judgeFlows := map[string]bool{}
	for _, f := range cfg.VerdictJudge.Flows {
		judgeFlows[f] = true
	}

	// 会话附件面（批次八十三，spec COMPETENCE_UPLIFT_SPEC §2）：conf 翻译为装配参数
	//（service 不上溯 conf——依赖方向红线）；调度器注入面 + 会话服务绑定面共用同一实例。
	attSvc := service.NewAttachmentSvc(db, service.AttachmentConfig{
		Dir:            cfg.Attachments.Dir,
		MaxFileBytes:   int64(cfg.Attachments.MaxFileMB) * 1024 * 1024,
		MaxFiles:       cfg.Attachments.MaxFilesPerMessage,
		InjectMaxBytes: cfg.Attachments.InjectMaxKB * 1024,
		Enabled:        cfg.AttachmentsOn(),
	})

	sched = scheduler.New(scheduler.Deps{
		DB: db, Reg: reg, Guard: grd, Runner: rnr, Bus: bus, Intent: intent, Gate: approvals, Pool: pool,
		Attachments: attSvc,
		PolicyGate: policyGate,
		CuratedOnly: cfg.Approval.CuratedOnly, // 编目强制门（批次九十四）：仅编目处方可执行
		Search:     websearchSvc, Plug: snap.Plug,
		Chains:            agents.MergeChainDefs(snap.Chains, chainsSvc.EnabledChainDefs(rootCtx)), // 包链+启用自定义链（包链优先）
		ChainNotify:       notify.ChainNotify,                                                      // 链 notify 节点推送缝
		ChainAllowExecute: cfg.Chain.AllowExecute,                                                  // 链内 execute 节点总闸（缺省关，spec §14）
		Log:               log, InstanceID: instanceID, Pricing: pricing, IntentModel: models.ModelName("intent"),
		StepTimeout:            time.Duration(cfg.Scheduler.StepTimeout),
		RecoverStall:           time.Duration(cfg.Cluster.RecoverStall),
		RecoverDeadOwner:       time.Duration(cfg.Cluster.RecoverDeadOwner),
		SessionTimeout:         time.Duration(cfg.Scheduler.SessionTimeout),
		MaxAutoContinues:       budgetConf(cfg.Scheduler.MaxAutoContinues), // P1-4 续跑预算（nil=缺省 5；显式 0=禁用→-1 哨兵）
		SessionTokenBudget:     cfg.Scheduler.SessionTokenBudget,           // P1-4 token 预算（0=不限）
		FailoverSameDomain:     cfg.Scheduler.FailoverSameDomain,           // 改派策略全局旋钮（专家调度设计阶段一）
		FailoverCrossDomain:    cfg.Scheduler.FailoverCrossDomain,
		SupervisorEnabled:      cfg.Scheduler.SupervisorEnabled,                      // Supervisor-lite 总门（缺省关）
		SupervisorModel:        intentModel(models),                                  // 调度员决策模型（复用意图面同款档）
		SharedWallClock:        cfg.Scheduler.ContinuationWallClock == "shared",      // P1-4 续跑墙钟模式
		RetryQueuedOnFailure:   cfg.Scheduler.RetryQueuedOnFailure,                   // P1-2 失败路径排队自动重试（缺省关）
		CompactThresholdTokens: cfg.Scheduler.CompactThresholdTokens,                 // 批次三十六跨轮压缩压力阈值（0=缺省 2200，负=关）
		AnalyzerFirst:          cfg.Patrol.AnalyzerFirst,                             // A1 巡检分析器灰度门
		GuardChecksumAbort:     cfg.IdentityGuard.OnChecksumMismatch == "abort_step", // 身份守卫分级策略（checksum 违规整环收敛）
		JudgeEnabled:           cfg.VerdictJudge.JudgeOn(),
		JudgeFlows:             judgeFlows,
		JudgeMaxArtifacts:      cfg.VerdictJudge.MaxArtifacts,
	})
	// 链视图探针接线：意图出域层与 classifyFor 直派同语义判定「锚点是链」（包链直派修复件）。
	intent.SetChainProbe(sched.IsChainInView)

	// 会话产物面（批次八十六，spec COMPETENCE_UPLIFT_SPEC §5）：登记即发布
	// artifact_registered（时间线产物卡与 SSE 实时刷新同一事件源）。
	artifactSvc := service.NewArtifactSvc(db)
	artifactSvc.SetPublisher(func(sessionID, caseID string, payload map[string]any) {
		sched.Publish(sessionID, caseID, nil, eventbus.EventArtifactRegistered, "info", payload)
	})

	// 治理与通知组：执行侧就绪后推一遍「文件基座⊕DB 覆盖」（settings 页保存过则重启保持；
	// 无覆盖时幂等重推文件值）。此后设置页保存经各 setter 热生效（spec 2026-09-20-console-settings-page）。
	settingsSvc.AttachGovernance(approvals, sched, notify)
	settingsSvc.ApplyGovernance(rootCtx)
	// 定价/超时热更执行侧（settings 页保存即经闭包换 scheduler 类型并热生效）。
	settingsSvc.AttachRuntimeAppliers(
		func(pm map[string]service.ModelPrice) {
			sp := make(map[string]scheduler.ModelPricing, len(pm))
			for name, e := range pm {
				sp[name] = scheduler.ModelPricing{InputPerM: e.InputPerM, OutputPerM: e.OutputPerM}
			}
			sched.SetPricing(sp)
		},
		func(session, step time.Duration) { sched.SetTimeouts(session, step) },
	)
	// 意图链热跟随：模型换装时以新路由器重建意图 LLM 面（mock=确定性关键词模式），
	// 并同步调度器的意图模型名（llm_usage 归因/定价键）。
	settingsSvc.AttachIntentChain(func(r *llm.ModelRouter) error {
		var m einomodel.BaseChatModel
		if !r.Mock() { // mock 链不给意图——回落确定性关键词路径（原语义）
			m = r.For("intent")
		}
		if err := intent.SetChatModel(m); err != nil {
			return fmt.Errorf("意图链重建失败: %w", err)
		}
		sched.SetIntentModel(r.ModelName("intent"))
		return nil
	})

	// ── 专家插拔服务（页面启停/重载；rebuild 钩子重建 Guard/Runner/Intent 并原子 Swap）──
	// 血缘中枢：装配图单源（experts/skills/mcp 反查字段与 lineage 端点共用），reload/Resync 重建。
	lineageHub := service.NewLineageHub()
	experts := service.NewExpertSvc(db, bus, &snapStore, cfg.Experts.Dir, cfg.Scheduler.MaxDepth)
	// 凭证类型前提检查（凭证平面 P2）：reload 时对包 requires_credentials 做「无 enabled 实例」警告。
	experts.SetCredentialCheck(func(types []string) []string { return credStore.MissingTypes(rootCtx, types) })
	// 凭证 pack 类型热替换（P3）：reload 时重扫 <pack>/credentials/ 原子换 pack 面。
	experts.SetCredentialReload(func() []string { return credReg.ReloadPacks(cfg.Experts.Dir) })
	// used_by 血缘（P3）：凭证页展示哪些包 requires_credentials 引用了该类型。
	credSvc.SetPackRequires(experts.PackRequiresCredentials)
	// boot 首扫已由 setupMCPPool 完成（幂等原子换面；此前此处重复扫描致告警双份）。
	experts.SetMCPConf(effectiveMCP)
	experts.SetLineageHub(lineageHub)
	experts.SetRebuild(func(next *agents.Snapshot) error {
		ngrd := dispatch.NewGuard(mergeReg(next.Reg), cfg.Scheduler.MaxDepth)
		nrnr := buildRunner(next.Reg, pool, models, next.Skills, next.SkillsOverride, cfg, builtin, builtinRegistry, builtinURLServers(effectiveMCP), policyGate, auditEmit, todoStore, memoryRecall).WithUsageSink(usageSink)
		nintent, err := buildIntentRouter(models, mergeTable(next.Table), next.Plug)
		if err != nil {
			return err
		}
		old := sched.Deps()
		old.Reg, old.Guard, old.Runner, old.Intent, old.Plug, old.MCPDisabled = next.Reg, ngrd, nrnr, nintent, next.Plug, next.MCPDisabled
		// 链视图合并（包链优先）：每次热替换都以「文件包链 + DB 启用模板」重建——
		// 启用模板的启停/改版经 Resync 走同一条回调，无第二装配路径。
		old.Chains = agents.MergeChainDefs(next.Chains, chainsSvc.EnabledChainDefs(rootCtx))
		sched.Swap(old)
		log.Infof("引擎已热替换：experts=%d packs=%d", len(next.Reg.Slugs()), len(next.Metas))
		return nil
	})

	// ── 资产盘点（技能/MCP 独立管理页；mode 写回后走 experts.Reload 热生效）──
	inventory := service.NewInventorySvc(&snapStore, effectiveMCP, cfg.Experts.Dir, db, bus)
	inventory.SetLineageHub(lineageHub)
	if pool != nil {
		// MCP 连接态探针（批次五十六 B 状态面）：惰性协议 ping（5s 预算），
		// 未建连=unknown 不强拉建连；清单页即时返回不阻塞。
		// OAuth（批次五十六 C）：探活 401 → 授权单挂 URL，状态转 authorization_required。
		inventory.SetMCPStatusProvider(func(ctx context.Context, server string) mcpclient.ServerStatus {
			// OAuth server 走真实建连探测（授权必需态只有 Initialize 撞 401 才暴露）；
			// 其余 server 惰性 ping（未建连=unknown 不强拉建连）。
			var st mcpclient.ServerStatus
			if effectiveMCP[server].Auth != nil {
				st = mcpclient.ProbeServerStatusDial(ctx, pool, server)
			} else {
				st = mcpclient.ProbeServerStatus(ctx, pool, server)
			}
			if st.Status == "failed" && oauthMgr != nil {
				if url, ok := oauthMgr.HandleAuthRequired(server, st.Err); ok {
					st.Status = "authorization_required"
					st.AuthURL = url
					st.LastError = ""
					st.FailureKind = ""
				}
			}
			return st
		})
	}
	inventory.SetReload(func() error { _, _, err := experts.Reload(rootCtx); return err })
	// MCP 工具指标启动预播种（批次五十六 C 收尾）：带 label 的 Vec 指标首样本前
	// 不出现在 /metrics（client_golang 语义）——按血缘授予面（确定部署清单）播 0 值
	// 序列，t0 即完整可见（告警 absent()/看板无空窗）。
	inventory.PreseedMCPToolMetrics()
	// 插件总览（插件化可视化页）：包凭证类型归属 + requires_credentials 满足态。
	inventory.SetPackCredentialTypes(credReg.PackTypes)
	inventory.SetCredentialMissing(func(types []string) []string { return credStore.MissingTypes(rootCtx, types) })
	inventory.SetResync(experts.Resync)

	// ── 插件市场运行时（批次五十三：安装/升级/卸载/包级启停 + 市场浏览）──
	// reload 直连 experts.Reload（校验矩阵+引擎热替换单点；安装失败由 PluginSvc 回滚目录）。
	plugins := service.NewPluginSvc(db, &snapStore, cfg.Experts.Dir)
	plugins.SetReload(func(ctx context.Context) error { _, _, err := experts.Reload(ctx); return err })
	plugins.SetMirrorDir(filepath.Join("market", "mirror"))
	if err := plugins.SeedCore(rootCtx); err != nil {
		return fmt.Errorf("core 插件播种失败: %w", err)
	}
	// 可观测 callbacks（单次注册，InitCallbacks 会整体替换 ctx 上的 handler 集）：
	// ① UsageHandler——单次 LLM 调用完整用量（含 cached/reasoning tokens、finish_reason、耗时），
	//    汇总日志 + E2 指标 + llm_usage 事件 + 会话汇总列同走一个 sink（agentkit v0.10.12 起
	//    obsx.OnUsage 五数字回调退役，记账统一出口在 callbacks 侧；stage 口径=agent slug）；
	//    非 agentrun 的直连调用（意图/合议/压缩等）走本路；
	// ② obsx TracingHandler——纯调用日志/慢调用告警（v0.10.12 后不再承担记账）。
	// agentrun（ReAct）开流后走 runner 的 OnUsage 通道（WithUsageSink 同一 sink）——
	// 流式 OnEnd 拿不到 StreamReader 用量，两路互斥不双计（agentkit v0.10.36）。
	obsCtx := callbacks.InitCallbacks(rootCtx, nil,
		llm.NewUsageHandler(usageSink),
		obsx.NewTracingHandler(log, obsx.Options{SlowThreshold: 30 * time.Second}))
	var elector *agentkitworker.LeaderElector
	isLeader := func() bool { return true }
	if cfg.Mode == "cluster" {
		ls := cluster.NewPGLeaseStore(sqlDB)
		if err := ls.Migrate(rootCtx); err != nil {
			return fmt.Errorf("租约表迁移失败: %w", err)
		}
		elector = agentkitworker.NewLeaderElector(ls, "bianque-leader", instanceID, 10*time.Second, 3*time.Second,
			agentkitworker.WithOnGained(func() { log.Infof("已获得 leader（instance=%s）", instanceID) }),
			agentkitworker.WithOnLost(func() { log.Warnf("leader 失去（instance=%s）", instanceID) }),
		)
		elector.Start(rootCtx)
		app.AddResource("leader-elector", func(ctx context.Context) error { elector.Stop(); return nil })
		isLeader = elector.IsLeader
	}

	// 身份面（spec 2026-09-21）：登录/注册签发依赖 JWT 全局态。未配置 jwt_secret 时
	// 每次启动随机生成——密钥不可伪造（防匿名面伪造 admin token 越权），代价是重启后
	// 已签发 token 失效（匿名身份锚 client_id 不受影响，登录用户重登即可）。
	// 2026-09-22 安全批：auth.enabled 缺省翻转为 true（三态），standalone 缺密钥不再
	// 拒启（随机密钥兜底），cluster 模式仍要求显式共享密钥（conf.validate）。
	jwtSecret := cfg.Auth.JWTSecret
	if jwtSecret == "" {
		buf := make([]byte, 32)
		if _, err := cryptorand.Read(buf); err != nil {
			return fmt.Errorf("随机 jwt 密钥生成失败: %w", err)
		}
		jwtSecret = hex.EncodeToString(buf)
		if cfg.AuthEnabled() {
			log.Warnf("auth.enabled=true 且 jwt_secret 未配置：已生成本次进程随机密钥，重启后登录态将失效（生产建议配置以保持登录态）")
		}
	}
	if !cfg.AuthEnabled() {
		log.Warnf("auth.enabled=false：API 无鉴权（含凭证/设置/链执行等管理面），仅限本机或受信网络使用")
	}
	// XFF 可信反代网段：clientIP/accesslog 共用（缺省空=不信任 X-Forwarded-For，
	// 直连场景伪造 XFF 可重置匿名 IP 配额；反代部署在 conf security.trusted_proxies
	// 声明反代地址，如 openresty 前置：trusted_proxies: ["10.0.0.2/32"]）。
	trustedNets := cfg.TrustedProxyNets()
	authCfg := bianqueauth.Config{
		Enabled: cfg.AuthEnabled(), JWTSecret: jwtSecret,
		TokenTTL: cfg.Auth.TokenTTL.Std(), User: cfg.Auth.User,
	}
	authn := bianqueauth.New(authCfg)

	sessions := service.NewSessionSvc(db, sched, approvals).WithDefaultMode(cfg.Approval.DefaultMode)
	sessions.SetAttachments(attSvc)
	// 未绑定附件清扫（先传后绑的孤儿面：上传后未随会话提交的行+盘上文件，超期即清）。
	app.GoBackground("attachment-sweep", func(ctx context.Context) {
		if n, err := attSvc.SweepUnbound(ctx, time.Duration(cfg.Attachments.UnboundRetentionHours)*time.Hour); err != nil {
			log.Warnf("附件清扫失败: %v", err)
		} else if n > 0 {
			log.Infof("附件清扫：回收未绑定孤儿 %d 个", n)
		}
	})
	// 凭证 per-use 归因（凭证平面 P2）：会话 host 命中凭证实例名 → 会话级 credential_used 留痕。
	sessions.SetCredentialAudit(credSvc.EmitUsed)
	// 通用 webhook 事件源（批次八十四，spec COMPETENCE_UPLIFT_SPEC §3）：接入管道与
	// 源管理共用一实例；留痕 7 天启动清扫（管理面「最近触发」不无限堆积）。
	webhookSvc := service.NewWebhookSvc(db, sessions)
	webhookSvc.SetMemory(memorySvc) // sink=memory 事件→事实卡候选（批次九十一；memorySvc 519 行先于本行装配）
	app.GoBackground("webhook-event-prune", func(ctx context.Context) {
		if n, err := webhookSvc.PruneEvents(ctx); err != nil {
			log.Warnf("事件源留痕清扫失败: %v", err)
		} else if n > 0 {
			log.Infof("事件源留痕清扫：回收 %d 条", n)
		}
	})
	// 分离的两半：决策面拦自批（approval_svc.Decide）+ 策略面钳制（人为会话强制 confirm，
	// 堵「自选 auto/full 让系统代批」的绕行——实弹审计 Critical）。机器身份会话不受钳制。
	sessions.SetEnforceHumanConfirm(cfg.Approval.RequireSeparateApprover)
	// dispatcher 的 ctx 需携带 obsx 可观测 callbacks（编排内的 LLM usage/trace 依赖它），
	// 见 background.go startAll 的 dispatcher 传入 obsCtx。
	dispatcher := service.NewDispatcher(db, sched, instanceID, isLeader, log)

	// ── 定时自动化（spec 2026-09-11-automation）：ekit timertask 双后端按模式装配 ──
	// standalone=LocalBackend（单机定时器，内存预约，boot re-arm 重建）；
	// cluster=RedisBackend（集群定时器，ZSet 分片 + Lua 原子 claim 多副本单触发）。
	autoSvc := service.NewAutomationSvc(db, bus, sessions, notify)
	alertSvc := service.NewAlertSvc(db, sessions, bus, cfg.Alert.WebhookToken, time.Duration(cfg.Alert.MergeWindow), cfg.Alert.MergeMax)
	alertSvc.SetChainRoutes(cfg.Alert.ChainRoutes) // 告警→链 conf 路由表（spec §13.2；重启生效）
	alertSvc.SetCorrelation(time.Duration(cfg.Alert.CorrelateWindow), cfg.Alert.ChangeSources) // 关联降噪+变更关联（批次九十一；窗口 0/名单空=关）
	alertSvc.SetLog(log)
	// 链服务补装配（sessions/experts 此刻就绪）：Run 缝回填 + 启停/改版触发 Resync 重建视图。
	chainsSvc.SetSessions(sessions)
	chainsSvc.SetRefresher(experts.Resync)
	// 专家名册链反向血缘（spec 2026-09-30-chain-skill-pin §4.2）：包链（快照）+ 启用
	// 自定义链（模板表）两源聚合 expert slug → 引用链清单；停用链自动出列。
	experts.SetChainRefs(func() map[string][]string {
		out := map[string][]string{}
		for slug, ch := range snapStore.Load().Chains {
			agents.WalkChainSteps(ch.Steps, func(st agents.ChainStep) {
				if agents.ChainStepType(st) == "agent" && st.Agent != "" {
					out[st.Agent] = append(out[st.Agent], slug)
				}
			})
		}
		for slug, ch := range chainsSvc.EnabledChainDefs(rootCtx) {
			agents.WalkChainSteps(ch.Steps, func(st agents.ChainStep) {
				if agents.ChainStepType(st) == "agent" && st.Agent != "" {
					out[st.Agent] = append(out[st.Agent], slug)
				}
			})
		}
		for k := range out {
			sort.Strings(out[k])
		}
		return out
	})
	// 告警→链路由只读面数据源（conf 快照；改规则重启生效——DB 化热更另批）。
	chainsSvc.SetAlertRoutes(func() []conf.AlertChainRoute { return cfg.Alert.ChainRoutes })
	// 工具存在性（⚠ 级警告）与试调（单节点 dry-run）：合成请求走 InvokeTool 单点出口
	// ——禁用检查/超时/审计门全继承；confirm 策略下变异工具被拦成待批文案（不执行）。
	chainsSvc.SetToolExists(rnr.ToolAvailable)
	// 钉技能校验缝（spec 2026-09-30-chain-skill-pin）：快照技能库做存在性/版本（阻断），
	// 专家有效技能集（文件基座 ⊕ 页面挂摘覆盖）做未挂提示（⚠ 建议）。
	chainsSvc.SetSkillCheck(func(agentSlug string, ref agents.SkillRef) string {
		snap := snapStore.Load()
		if snap == nil || snap.Skills == nil {
			return ""
		}
		var attached []string
		if def, ok := snap.Reg.Get(agentSlug); ok {
			attached = def.Skills
			if attached == nil {
				attached = []string{} // 在册零技能=空集检查（nil 哨兵=不在册跳过）
			}
			if list, o := snap.SkillsOverride[agentSlug]; o {
				attached = list
			}
		}
		return agents.ChainSkillProblem(snap.Skills, attached, ref)
	})
	chainsSvc.SetToolInvoker(func(ctx context.Context, server, name, argsJSON, host string) (string, error) {
		return rnr.InvokeTool(ctx, runner.RunRequest{
			AgentSlug: "workflow/custom/tool-probe", SessionID: "probe-" + time.Now().Format("0102150405"),
			Host: host, PolicyMode: "confirm",
		}, server, name, argsJSON)
	})
	autoSvc.SetLog(log)
	autoSvc.SetMaxTotal(cfg.Automation.MaxTotal)
	autoSvc.SetOutcomeHook(func(a *model.Automation, sessionID, status, reason string, needsReview bool) {
		notify.AutomationOutcome(a, sessionID, status, reason, needsReview, fmt.Sprintf("%s/console#session=%s", cfg.Notify.BaseURL, sessionID))
	})
	// 手工会话终态报告卡（闭环第一公里）：notify.session_reports 开关（缺省开；url 空=不推）。
	// 开关走 notifier 实例（settings 页热改；初值由上方 SetSessionReports 随文件配置）。
	autoSvc.SetManualOutcomeHook(func(sessionID, title, entry, status, reason string, needsReview bool) {
		if notify.SessionReportsEnabled() {
			notify.SessionFinished(sessionID, title, entry, status, reason, needsReview)
		}
	})
	onAutoFailure := func(t *timertask.Task, err error) {
		notify.AutomationFailed(&model.Automation{ID: t.Param}, fmt.Sprintf("%v", err))
	}
	if cfg.Mode == "cluster" {
		rdb := redis.NewUniversalClient(&redis.UniversalOptions{Addrs: []string{cfg.Redis.Addr}})
		app.AddResource("automation-redis", func(ctx context.Context) error { _ = rdb.Close(); return nil })
		autoSvc.SetBackend(timertask.NewRedisBackend("bianque.auto", rdb, autoSvc.HandleFire,
			timertask.WithOnFailure(onAutoFailure)))
		log.Infof("自动化调度已启用（集群定时器）: redis=%s", logredact.Redact(cfg.Redis.Addr))
	} else {
		autoSvc.SetBackend(timertask.NewLocalBackend(autoSvc.HandleFire, timertask.WithOnFailure(onAutoFailure)))
		log.Infof("自动化调度已启用（单机定时器）")
	}

	// ── HTTP ──
	// 读超时/空闲超时/头部上限（慢速请求资源耗尽守卫；2026-09-22 安全批）。不设
	// WriteTimeout：SSE 事件流是长响应，按响应起点计的写超时会掐断心跳正常的流。
	h := server.Default(
		server.WithHostPorts(fmt.Sprintf("%s:%d", cfg.Server.Host, cfg.Server.Port)),
		server.WithReadTimeout(30*time.Second),
		server.WithIdleTimeout(120*time.Second),
		server.WithMaxHeaderBytes(1<<20),
	)
	for _, m := range mw.DefaultMiddleware(mw.StackConfig{
		ServiceName: "bianque",
		SkipPaths:   []string{"/metrics", "/ping", "/health", "/console"},
	}) {
		h.Use(m)
	}
	// 安全响应头（全局）：nosniff/防点击劫持/引用策略 + 基础 CSP。API 响应上 CSP 无效
	// 但无害（浏览器只在 HTML 导航时执行）。
	h.Use(func(ctx context.Context, c *hertzapp.RequestContext) {
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("X-Frame-Options", "DENY")
		c.Header("Referrer-Policy", "strict-origin-when-cross-origin")
		c.Header("Content-Security-Policy",
			"default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; "+
				"img-src 'self' data: blob:; connect-src 'self'; font-src 'self' data:")
		c.Next(ctx)
	})
	// D2 鉴权：enabled 时 API 强制 Bearer JWT（console 页面/探活/metrics 匿名放行，见 auth 包）。
	h.Use(authn.Middleware())
	// 访问行为日志（spec 2026-09-21-identity-isolation-accesslog §6）：须挂 auth 之后
	//（身份取自其上下文注入）；异步批量落库。AddResource 注册在下方 hertz/db 之后——
	// 逆序关停 = hertz 排空在途请求 → flush 尾批 → 才关 DB。
	var accessLogger *accesslog.Logger
	if cfg.AccessLogOn() {
		accessLogger = accesslog.New(db, trustedNets)
		accessLogger.RunCleaner(rootCtx, cfg.AccessLog.RetentionDays)
		h.Use(accessLogger.Middleware())
		log.Infof("访问行为日志已启用（保留 %d 天）", cfg.AccessLog.RetentionDays)
	}
	bianqueconsole.Register(h, webDist())
	// 健康检查：db 基础项 + 工具面（mcp-tools：command 模式 server 逐个跑本地 selfcheck，
	// TTL 缓存；url 模式/disabled 跳过）——工具面坏了在 /health 直接显形，不必等首次诊断调用踩雷。
	// selfcheck:false（第三方 MCP 二进制如 k8sgpt serve --mcp 无 selfcheck 子命令）在此
	// 预过滤——可用性降级为首次 tools/list 懒探测，不判死 /health。
	selfcheckCfgs := make(map[string]conf.MCPServer, len(cfg.MCP.Servers))
	for name, sc := range cfg.MCP.Servers {
		if sc.DoSelfcheck() {
			selfcheckCfgs[name] = sc
		}
	}
	healthCheckers := []*health.Checker{health.NamedDBChecker("db", sqlDB)}
	// url 模式 server 探活（批次五十三续，接 agentkit PingHealth）：selfcheck 子命令
	// 仅限本地二进制，url server（k8sgpt 等）此前完全无健康检查——崩溃后 /health
	// 依旧全绿（无声死亡），靠首次诊断踩雷才暴露。强制建连+tools/list 实测。
	var urlServers []string
	for name, sc := range effectiveMCP {
		if sc.IsEnabled() && sc.URL != "" {
			urlServers = append(urlServers, name)
		}
	}
	if len(urlServers) > 0 && pool != nil {
		healthCheckers = append(healthCheckers, health.NamedChecker("mcp-url",
			mcpclient.PingHealth(pool, urlServers, time.Minute, time.Now)))
	}
	if len(selfcheckCfgs) > 0 {
		healthCheckers = append(healthCheckers, health.NamedChecker("mcp-tools",
			mcpclient.SelfcheckHealth(selfcheckCfgs, time.Minute, time.Now)))
	} else if len(cfg.MCP.Dropped) > 0 {
		// 工具面「整体剔除」是最坏形态：不注册检查项时 /health 只剩 db 全绿，恰恰掩盖
		// 故障（2026-09-20 真 LLM 评测三连挂的根因）——显式注册恒失败项，让缺失在探活
		// 直接显形，等首次诊断踩雷才暴露。
		dropped := strings.Join(cfg.MCP.Dropped, "、")
		healthCheckers = append(healthCheckers, health.NamedChecker("mcp-tools",
			func(ctx context.Context) error {
				return fmt.Errorf("0 个 MCP server 可用（启动时 env 展开为空被剔除: %s）；修复: export BQ_TOOLS_BIN=<bianque-tools> 等引用变量后重启", dropped)
			}))
	}
	health.RegisterHealthRoutes(h, health.WithCheckers(healthCheckers...))
	// 总览页 LLM 形态动态查询：模型链热换装后总览页即时跟随（不再吃构造期快照）。
	overviewSvc := service.NewOverviewSvc(db, experts, inventory, credSvc, autoSvc,
		service.OverviewLLM{Mock: models.Mock(), Model: models.ModelName("")})
	overviewSvc.SetLLMFunc(func() service.OverviewLLM {
		return service.OverviewLLM{Mock: models.Mock(), Model: models.ModelName("")}
	})

	// API 路由：idl/bianque.thrift → hz 生成 biz/router（handler 依赖先注入）。
	// 身份面（spec 2026-09-21-identity-isolation-accesslog）：UserSvc 构造+首启播种；
	// 会话隔离与配额闸门在此注入（conf auth.isolation / anon_quota / user_quota）。
	users := service.NewUserSvc(db, cfg.Auth.TokenTTL.Std()).
		SetSeed(cfg.Auth.AdminUser, cfg.Auth.AdminPassword).
		SetQuotas(cfg.AnonDailyQuota(), cfg.AnonIPQuota(), cfg.UserDailyQuota(), cfg.RegIPDailyQuota()).
		SetUserTokenBudget(int64(cfg.Auth.UserTokenBudget)).
		SetOidc(cfg.Auth.Oidc.AutoLink == nil || *cfg.Auth.Oidc.AutoLink)
	// 团队域（批次九十四，G2b）：CRUD/成员/可见性判定单源；会话与凭证两面挂团队过滤
	//（SetTeams 恒装配——无团队数据时过滤天然为空集，存量语义零漂移）。
	evalsSvc := service.NewEvalSvc(db, sessions)
	teamsSvc := service.NewTeamSvc(db)
	sessions.SetTeams(teamsSvc)
	credSvc.SetTeams(teamsSvc)

	// MCP Server 形态（批次九十六，G6）：缺省硬关；enabled 而 token 空=启动失败
	//（裸奔 MCP=任意内网进程可建会话烧 token）。工具全走 service 治理链（机器身份）。
	var mcpSrv *mcpserver.Server
	if cfg.McpServer.Enabled {
		if cfg.McpServer.Token == "" {
			return fmt.Errorf("mcp_server.enabled 但 token 为空（裸奔 MCP 拒绝启动；配置 mcp_server.token 或 BQ_MCP_SERVER_TOKEN）")
		}
		addr := cfg.McpServer.Addr
		if addr == "" {
			addr = "127.0.0.1:8976"
		}
		mcpSrv = mcpserver.New(sessions, memorySvc, mcpserver.Config{Token: cfg.McpServer.Token, Addr: addr})
		mcpAddr := addr
		app.GoBackground("mcp-server", func(ctx context.Context) {
			log.Warnf("MCP Server 形态已开启，监听 %s（工具 6 个，token 鉴权）", mcpAddr)
			if err := mcpSrv.Start(); err != nil {
				log.Errorf("MCP Server 退出: %v（端口占用/配置变化后需重启）", err)
			}
		})
	}

	// OIDC 登录客户端（批次九十二；三要素缺一=零行为）。AutoLink 指针三态：nil=缺省开。
	oidcClient := bianqueauth.NewOidcClient(bianqueauth.OidcConfig{
		Issuer: cfg.Auth.Oidc.Issuer, ClientID: cfg.Auth.Oidc.ClientID,
		ClientSecret:   cfg.Auth.Oidc.ClientSecret,
		Scopes:         cfg.Auth.Oidc.Scopes,
		UsernameClaim:  cfg.Auth.Oidc.UsernameClaim,
		AutoLink:       cfg.Auth.Oidc.AutoLink == nil || *cfg.Auth.Oidc.AutoLink,
		ConsoleRedirect: cfg.Auth.Oidc.ConsoleRedirect,
	})
	if err := users.SeedAdmin(rootCtx); err != nil {
		return fmt.Errorf("admin 播种失败: %w", err)
	}
	// 随机播种口令的唯一披露渠道：启动日志一次性打印。只在「真的新建了管理员」时
	// 披露——存量部署（表非空跳过播种）不再误打一个从未使用的口令。
	if users.SeededNew() && users.SeedGenerated() {
		log.Warnf("首启播种管理员 %s，随机口令：%s（仅此次启动打印，请立即登录并修改密码）",
			cfg.Auth.AdminUser, users.SeedPassword())
	}
	sessions.SetIsolation(cfg.IsolationEnabled())
	sessions.SetAnonForceFast(cfg.AnonForceFastOn())
	sessions.SetQuotaGate(func(v service.Viewer) error { return users.CheckQuestionQuota(rootCtx, v) })
	// IM 入站通道平面（批次八十二出站连接型；批次九十三 DB 化）：回环调试件走
	// conf/env 装配（BQ_IM_LOOPBACK=1），真实通道（lark）以 bq_im_channel 表单源——
	// 启动时 yaml im.channels 一次性幂等 seed（env 凭证顺手密封搬家），控制台 IM 页
	// 增删改启停，写后 Resync 动态生效。装包≠开洞：全空时不拉起平面。
	var imLoop *im.LoopbackChannel
	var imMgr *im.Manager
	imSvc := service.NewImSvc(db, nil, nil, credStore, bus)
	imDBRows, _ := repo.ListImChannels(rootCtx, db)
	if cfg.IM.Loopback || cfg.IM.Enabled || cfg.IM.LoopbackMember || len(cfg.IM.Channels) > 0 || len(imDBRows) > 0 {
		imMgr = im.NewManager(db, service.NewSessionAPI(sessions, db, attSvc))
		if cfg.IM.Loopback {
			imLoop = im.NewLoopback("loopback")
			imMgr.Register(imLoop, im.ChannelDefaults{Entry: "incident", Host: "localhost"})
			log.Infof("IM 回环通道已启用（im.loopback）：POST /api/v1/im/loopback/inject")
		}
		if cfg.IM.LoopbackMember {
			// 群路由 member 档回环（批次八十五）：与 loopback 同实例并存，e2e 双态验证。
			imLoopM := im.NewLoopback("loopback-m")
			imMgr.Register(imLoopM, im.ChannelDefaults{Entry: "incident", Host: "localhost", GroupRouting: "member"})
			log.Infof("IM 回环通道（member 档）已启用：通道 loopback-m")
		}
		imSvc = service.NewImSvc(db, imMgr, imLoop, credStore, bus)
		for _, imch := range cfg.IM.Channels {
			switch imch.Kind {
			case "loopback":
				if !imch.Enabled {
					continue
				}
				imMgr.Register(im.NewLoopback(imch.ID), im.ChannelDefaults{
					Entry: imch.Entry, Host: imch.Host, Expert: imch.Expert,
					GroupRouting: imch.GroupRouting,
				})
				log.Infof("IM 回环通道（配置驱动）已装配: %s（群路由 %s）", imch.ID, imch.GroupRouting)
			default:
				// lark 等真实通道走 DB seed+Resync（下方）；其余 kind 由 DesiredSpecs
				// 以占位失败通道显形，不再 conf 直装配（批次九十三）。
			}
		}
		imSvc.SetResync(func() error {
			specs, err := imSvc.DesiredSpecs(rootCtx)
			if err != nil {
				return err
			}
			imMgr.Resync(rootCtx, specs)
			return nil
		})
		if len(cfg.IM.Channels) > 0 {
			imSvc.SyncFromConf(rootCtx, cfg.IM.Channels) // yaml 一次性 seed（幂等）
		}
		if err := imSvc.ResyncNow(); err != nil {
			log.Errorf("IM 通道首拉对账失败: %v", err)
		}
		app.GoBackground("im-channels", func(ctx context.Context) {
			if err := imMgr.Run(ctx); err != nil && ctx.Err() == nil {
				log.Errorf("IM 通道平面退出: %v", err)
			}
		})
	}

	bianquehandlers.Init(bianquehandlers.Deps{
		DB: db, Sessions: sessions, Approvals: approvals,
		Hosts:   service.NewHostSvc(pool),
		Experts: experts, Inventory: inventory, Plugins: plugins,
		Runbook:     service.NewRunbookSvc(db, models),
		Memory:      memorySvc,
		IM:          imSvc,
		Credentials: credSvc, Automations: autoSvc, Chains: chainsSvc,
		Overview: overviewSvc,
		Alerts:   alertSvc, Settings: settingsSvc, Users: users, Feedback: service.NewFeedbackSvc(db), KB: kb, KBDir: cfg.Knowledge.Dir, Bus: bus, Log: log,
		Files: attSvc, Webhooks: webhookSvc, Artifacts: artifactSvc,
		Teams: teamsSvc, Evals: evalsSvc,
		OAuth: oauthMgr, Oidc: oidcClient,
		Authn: authn, TrustedProxies: trustedNets,
	})
	bianqueapi.GeneratedRegister(h)

	// E2 Prometheus 抓取端点：ekit 统一 registry（HTTP 中间件指标 + internal/metrics
	// 业务指标 + Init 注册的 Go/Process 运行时指标同源暴露；SkipPaths 已对其免日志免鉴权）。
	hmetrics.InitAndRegister("bianque", h)

	// 停机顺序即正确性（实弹审计 Critical）：bootstrap 按注册逆序关闭——hertz 必须注册
	// 在 db **之后**，逆序先关 HTTP 停止接入流量、最后关 DB；反序则 drain 窗口内所有
	// 在途 API 请求打在已关闭的 DB 上（审批/注入/建会话全部 500）。
	app.AddResource("db", func(ctx context.Context) error { return sqlDB.Close() })
	app.AddResource("hertz", func(ctx context.Context) error { return h.Shutdown(ctx) })
	// 访问日志收尾必须在 hertz（drain 完不再产生新日志）之后、db 关闭之前——注册顺序
	// 即逆序关停顺序。曾因注册在 hertz 之前，flush 打在已关闭的 DB 上被静默丢弃。
	if accessLogger != nil {
		app.AddResource("accesslog", func(ctx context.Context) error { accessLogger.Stop(); return nil })
	}
	app.AddResource("mcp-pool", func(ctx context.Context) error {
		if pool != nil {
			pool.Close()
		}
		return nil
	})

	// 决策质量面钩子：否定守门作废（agentkit/router v0.9.4）与 LLM 主备切换（见 metrics）。
	routerkit.OnNegationHit = metrics.ObserveNegationHit
	llm.OnModelFailover = metrics.ObserveLLMFailover
	llm.OnModelBreakerOpen = func(modelName, lastErr string) {
		log.Errorf("模型熔断打开（冷却期内直接切备）: model=%s lastErr=%s", modelName, lastErr)
		metrics.ObserveLLMBreakerOpen(modelName)
	}

	// 后台任务统一注册（dispatcher/自动化/审批/恢复/飞轮/镜像/指标，见 background.go）。
	(&bgDeps{
		cfg: cfg, db: db, bus: bus, log: log, sched: sched,
		approvals: approvals, dispatcher: dispatcher, autoSvc: autoSvc, alerts: alertSvc, notify: notify,
		kbRescan: kbRescanFn, kbIndexFiles: kbIndexFilesFn, nc: nc, accessLog: accessLogger, obsCtx: obsCtx,
		memory: memorySvc,
	}).startAll(app)

	log.Infof("bianque ready: version=%s mode=%s storage=%s agents=%d addr=%s:%d mock=%v",
		version, cfg.Mode, cfg.Storage.Mode, len(reg.Slugs()), cfg.Server.Host, cfg.Server.Port, models.Mock())
	h.Spin()
	return nil
}

// budgetConf 续跑预算 conf → Deps 翻译（P1-4 三态：nil=缺省 5；0=禁用→-1 哨兵；正=上限）。
// Deps 零值语义=不限（tests 直构免配），禁用须显式经哨兵表达。
func budgetConf(p *int) int {
	if p == nil {
		return 5
	}
	if *p == 0 {
		return -1
	}
	return *p
}

// milvusIndexMaxFiles 单轮重索引文件上限（按修改时间取最近）。
const milvusIndexMaxFiles = 500

// rescanMilvusIndex Milvus 后端的知识目录全量重索引（对标 Local.Rescan 语义）：
// 遍历 knowledge 目录全部 .md（含 cases/），逐文件 Index（幂等：文件内先删后写）。
// 文件名语义与 Local 对齐（相对 knowledge 根的路径，检索结果 Metadata["file"] 同形）。
// embedding 是逐文件网络调用——文件多时耗时线性增长，调用方自行决定同步/异步。
func rescanMilvusIndex(ms *rag.MilvusStore, dir string, log logx.Logger) {
	if ms == nil || dir == "" {
		return
	}
	// 上限保护（pending「案例量>500 再启」同阈值语义）：embedding 是逐文件网络调用，
	// 知识面无限增长会把全量重索引拖成小时级+真金成本——超限按修改时间取最近 N 个，
	// 更旧的不入向量面（Local TF-IDF 仍全量覆盖，两面互补）。
	type candidate struct {
		rel string
		mod time.Time
	}
	var cands []candidate
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".md") {
			return nil //nolint:nilerr // 单文件不可读跳过继续（与 Local.Rescan 同语义）
		}
		rel, rerr := filepath.Rel(dir, path)
		if rerr != nil {
			return nil //nolint:nilerr
		}
		if info, ierr := d.Info(); ierr == nil {
			cands = append(cands, candidate{rel: filepath.ToSlash(rel), mod: info.ModTime()})
		} else {
			cands = append(cands, candidate{rel: filepath.ToSlash(rel)})
		}
		return nil //nolint:nilerr
	})
	if err != nil {
		log.Warnf("milvus 全量重索引遍历失败: dir=%s err=%v", dir, err)
		return
	}
	if len(cands) > milvusIndexMaxFiles {
		sort.Slice(cands, func(i, j int) bool { return cands[i].mod.After(cands[j].mod) })
		log.Warnf("milvus 索引面截断: 共 %d 个文档，按修改时间取最近 %d 个（其余由 Local TF-IDF 覆盖）",
			len(cands), milvusIndexMaxFiles)
		cands = cands[:milvusIndexMaxFiles]
	}
	// 并发 2（实测 8 路触发 Milvus gRPC RateLimiter 拒绝 Flush）：摊总时长又不触限；
	// 失败退避重试 3 次（限流是瞬时拒绝，retry 即成功）。
	var mu sync.Mutex
	n, fail := 0, 0
	sem := make(chan struct{}, 2)
	var wg sync.WaitGroup
	for _, c := range cands {
		wg.Add(1)
		go func(c struct {
			rel string
			mod time.Time
		}) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			content, rerr := os.ReadFile(filepath.Join(dir, filepath.FromSlash(c.rel)))
			if rerr != nil {
				mu.Lock()
				fail++
				mu.Unlock()
				return
			}
			var ierr error
			for attempt := 0; attempt < 3; attempt++ {
				if attempt > 0 {
					time.Sleep(time.Duration(500*(1<<attempt)) * time.Millisecond) // 1s/2s 退避
				}
				ierr = ms.Index(context.Background(), c.rel, string(content))
				if ierr == nil {
					break
				}
				if !strings.Contains(ierr.Error(), "rate limit") {
					break // 非限流错误不重试
				}
			}
			if ierr != nil {
				log.Warnf("milvus 重索引失败: file=%s err=%v", c.rel, ierr)
				mu.Lock()
				fail++
				mu.Unlock()
				return
			}
			mu.Lock()
			n++
			mu.Unlock()
		}(c)
	}
	wg.Wait()
	log.Infof("milvus 全量重索引完成: dir=%s ok=%d fail=%d", dir, n, fail)
}
