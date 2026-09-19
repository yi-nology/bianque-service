// bianque —— Linux 智能运维多智能体平台（Ubuntu/CentOS/麒麟/openEuler 等，见 docs/PHASE1_PLAN.md）。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"git.enjoye.top/enjoydream/ekit/data/timertask"
	"github.com/redis/go-redis/v9"

	"github.com/nats-io/nats.go"

	hmetrics "git.enjoye.top/enjoydream/ekit/hertz/metrics"
	"github.com/cloudwego/eino/callbacks"

	"git.enjoye.top/enjoydream/agentkit/knowledge/rag"
	agentkitmcp "git.enjoye.top/enjoydream/agentkit/mcp"
	"git.enjoye.top/enjoydream/agentkit/obsx"
	routerkit "git.enjoye.top/enjoydream/agentkit/router"
	"git.enjoye.top/enjoydream/ekit/bootstrap"
	"git.enjoye.top/enjoydream/ekit/hertz/health"
	mw "git.enjoye.top/enjoydream/ekit/middleware"
	"git.enjoye.top/enjoydream/ekit/observability/logx"
	einomodel "github.com/cloudwego/eino/components/model"

	agentkitworker "git.enjoye.top/enjoydream/agentkit/worker"
	bianqueconsole "git.enjoye.top/enjoydream/bianque/internal/console"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"

	"git.enjoye.top/enjoydream/agentkit/logredact"
	bianquehandlers "git.enjoye.top/enjoydream/bianque/biz/handler/bianque"
	bianqueapi "git.enjoye.top/enjoydream/bianque/biz/router"
	"git.enjoye.top/enjoydream/bianque/internal/cluster"
	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/credentials"
	"git.enjoye.top/enjoydream/bianque/internal/engine/dispatch"
	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/engine/policy"
	"git.enjoye.top/enjoydream/bianque/internal/engine/runner"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	enginetools "git.enjoye.top/enjoydream/bianque/internal/engine/tools"
	"git.enjoye.top/enjoydream/bianque/internal/engine/watchdog"
	"git.enjoye.top/enjoydream/bianque/internal/llm"
	"git.enjoye.top/enjoydream/bianque/internal/mcpclient"
	"git.enjoye.top/enjoydream/bianque/internal/metrics"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/obs"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/search"
	"git.enjoye.top/enjoydream/bianque/internal/service"
	"git.enjoye.top/enjoydream/bianque/internal/skills"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/hertz/pkg/app/server"
)

// version 由构建注入：-ldflags "-X main.version=$(VERSION)"。
var version = "dev"

// snapStore 引擎快照持有点（专家包热替换的唯一写入点；读侧 atomic 无锁）。
var snapStore agents.SnapshotStore

// seedExperts 把内嵌种子模板落盘到 experts 目录（spec §3 init 种子）：
// 自动模式=目录缺失或为空才落盘；force（--init-experts）=非空目录也补缺（升级后找回
// 被删掉的平台文件）。任何模式都只补缺、绝不覆盖已存在的文件（用户改过的包不被冲掉）。
// 只读文件系统（容器镜像）落盘失败必须清晰报错，不静默降级为空名册。
func seedExperts(dir string, force bool, log logx.Logger) error {
	// 升级路径合并先行（A5/A7 实弹踩坑）：非空目录的补缺会早退，而既有 _shared/agents.yaml
	// 缺新组枚举会让升级后首次加载校验直接失败（route_group 非法）——每次启动都做合并。
	if err := mergeRouteGroups(dir, log); err != nil {
		return err
	}
	empty := true
	if entries, err := os.ReadDir(dir); err == nil {
		empty = len(entries) == 0
	}
	if !empty && !force {
		return nil
	}
	log.Infof("落盘内嵌种子参考包到 %s（幂等：只补缺不覆盖已有文件；force=%v）", dir, force)
	restored := 0
	err := fs.WalkDir(agents.SeedFS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(dir, p), 0o755)
		}
		target := filepath.Join(dir, p)
		if _, err := os.Stat(target); err == nil {
			return nil // 已存在：绝不覆盖
		}
		data, err := fs.ReadFile(agents.SeedFS(), p)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(target, data, 0o644); err != nil {
			return err
		}
		restored++
		return nil
	})
	if err != nil {
		return err
	}
	if restored > 0 {
		log.Infof("种子补齐 %d 个文件（read-only FS 部署请挂载可写卷或预置 experts 目录）", restored)
	}
	return nil
}

// mergeRouteGroups 升级路径合并（A5/A7 实弹踩坑）：experts/_shared/agents.yaml 是用户侧
// 既有文件（补缺永不覆盖），而新版专家 def 的 route_group 枚举可能新增组——不合并则
// 升级后加载校验直接失败（route_group 非法），平台起不来。对既有文件做**只增不改**的
// 组清单合并：种子里有而现文件缺的组追加进 route_groups 块尾部，其余字节不动。
// 无既有文件（首启）= 无需合并，补缺会写入完整种子。
func mergeRouteGroups(dir string, log logx.Logger) error {
	target := filepath.Join(dir, "_shared", "agents.yaml")
	curRaw, err := os.ReadFile(target)
	if err != nil {
		return nil
	}
	seedRaw, err := fs.ReadFile(agents.SeedFS(), "_shared/agents.yaml")
	if err != nil {
		return nil
	}
	groups := func(raw string) (blockAt int, items []string) {
		blockAt = -1
		lines := strings.Split(raw, "\n")
		for i, ln := range lines {
			if strings.TrimSpace(ln) == "route_groups:" {
				blockAt = i
				for j := i + 1; j < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[j]), "- "); j++ {
					items = append(items, strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(lines[j]), "- ")))
				}
				break
			}
		}
		return blockAt, items
	}
	curBlock, curItems := groups(string(curRaw))
	if curBlock < 0 {
		return nil // 既有文件无 route_groups 块：无法定位插入点，交由加载校验报错兜底
	}
	_, seedItems := groups(string(seedRaw))
	have := map[string]bool{}
	for _, g := range curItems {
		have[g] = true
	}
	var missing []string
	for _, g := range seedItems {
		if !have[g] {
			missing = append(missing, g)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	lines := strings.Split(string(curRaw), "\n")
	insertAt := curBlock + 1 + len(curItems)
	added := make([]string, 0, len(missing))
	for _, g := range missing {
		added = append(added, "- "+g)
	}
	out := append(lines[:insertAt], append(added, lines[insertAt:]...)...)
	if err := os.WriteFile(target, []byte(strings.Join(out, "\n")), 0o644); err != nil {
		return err
	}
	log.Infof("agents.yaml route_groups 合并 +%v（升级路径：既有文件只增不改）", missing)
	return nil
}

// initExpertsFlag 扫描 --init-experts（参数位置无关；与 -mint 同款手工扫描——flag 包归 conf.Load）：
// 强制对非空 experts 目录补缺种子文件（平台升级后找回被删的平台文件，如 _shared/scheduler.yaml）。
func initExpertsFlag() bool {
	for _, a := range os.Args[1:] {
		if a == "--init-experts" || a == "-init-experts" {
			return true
		}
	}
	return false
}

func main() {
	log := logx.NewSlogLogger("bianque")

	// --init-experts：注册进 flag 集（conf.Load 的 flag.Parse 才不会因未知参数退出）；
	// 值由 runApp 里的 initExpertsFlag() 手工扫描读取（与 -mint/-env 同款约定）。
	flag.Bool("init-experts", false, "强制补缺 experts 种子文件（不覆盖已有）")

	// -mint <user>：签发 JWT 后退出（dev 便利；生产由 passport 签发）。参数位置无关。
	if mintUser := mintFlagValue(); mintUser != "" {
		cfg, err := conf.LoadFrom(envFlagValue())
		if err != nil {
			log.Errorf("配置加载失败: %v", err)
			return
		}
		a := bianqueauth.New(bianqueauth.Config{
			Enabled: true, JWTSecret: cfg.Auth.JWTSecret, TokenTTL: cfg.Auth.TokenTTL.Std(), User: cfg.Auth.User,
		})
		tok, err := a.Mint(mintUser)
		if err != nil {
			log.Errorf("签发失败: %v", err)
			return
		}
		fmt.Println(tok)
		return
	}

	cfg, err := conf.Load()
	if err != nil {
		log.Errorf("配置加载失败: %v", err)
		return
	}

	// Nacos.ServiceName 为空 → bootstrap 跳过注册（standalone 零依赖的关键）。
	if err := bootstrap.Run(bootstrap.Config{
		ServiceName: "bianque",
		Port:        cfg.Server.Port,
		Nacos:       cfg.Nacos,
	}, func(app *bootstrap.App) error {
		return runApp(cfg, app, log)
	}); err != nil {
		log.Errorf("bootstrap failed: %v", err)
	}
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

	// ── 凭证平面装配（spec 2026-09-11-credential-plane-design §2）：类型注册 → 主密钥 → 存储 → 注入器 ──
	credReg, credWarns := credentials.NewRegistry()
	for _, w := range credWarns {
		log.Warnf("凭证类型加载告警: %v", w)
	}
	// 凭证主密钥与 staging 根都从 sqlite 路径的目录派生——e2e 用 BQ_SQLITE_PATH 隔离数据时，
	// 这两处随之隔离（此前 staging 根硬编码 data/run，e2e 的 NewStager boot 清扫会波及
	// 本机实例的同目录 staging 产物——2026-09-14 实弹踩坑）。
	dataDir := filepath.Dir(cfg.Storage.SQLite.Path)
	credKey, err := credentials.LoadMasterKey(os.Getenv(cfg.Credentials.MasterKeyEnv), dataDir)
	if err != nil {
		return fmt.Errorf("凭证主密钥装配失败: %w", err)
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

	// ── 领域包装配（平台化：文件管定义、DB 管状态；spec §3/§4）──
	if err := seedExperts(cfg.Experts.Dir, initExpertsFlag(), log); err != nil {
		return fmt.Errorf("seed 专家包落盘失败: %w", err)
	}
	// 技能库随领域包外置（<包>/skills/ + _shared/skills/；reload 热替换）
	skillLib, err := skills.LoadFromFS(os.DirFS(cfg.Experts.Dir))
	if err != nil {
		return fmt.Errorf("技能库加载失败: %w", err)
	}
	packWarns, err := func() ([]string, error) {
		reg, tbl, metas, chains, warns, err := agents.LoadExperts(os.DirFS(cfg.Experts.Dir), cfg.Scheduler.MaxDepth)
		if err != nil {
			return nil, err
		}
		// 初始插拔视图以 DB 为准（启停状态跨重启持久，spec §4）；残留已卸载 slug 的行顺手清理。
		toggles, terr := repo.ListExpertToggles(rootCtx, db)
		if terr != nil {
			return nil, terr
		}
		disabled := map[string]bool{}
		for _, t := range toggles {
			if t.Disabled {
				disabled[t.Slug] = true
			}
		}
		_ = repo.DeleteExpertTogglesNotIn(rootCtx, db, reg.Slugs())
		mcpToggles, terr := repo.ListMcpToggles(rootCtx, db)
		if terr != nil {
			return nil, terr
		}
		mcpOff := map[string]bool{}
		for _, t := range mcpToggles {
			if t.Disabled {
				mcpOff[t.Server] = true
			}
		}
		snapStore.Store(&agents.Snapshot{Reg: reg, Table: tbl, Metas: metas, Chains: chains, Skills: skillLib,
			Plug: agents.NewPlugboard(reg.Slugs(), disabled), MCPDisabled: mcpOff})
		return warns, nil
	}()
	if err != nil {
		return fmt.Errorf("领域包校验失败: %w", err)
	}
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

	models, err := llm.NewModelRouter(rootCtx, cfg)
	if err != nil {
		return fmt.Errorf("模型链装配失败: %w", err)
	}
	if models.Mock() {
		log.Warnf("LLM 处于 mock 模式（%s=1 或未配置 API Key/模型）：意图走关键词表，agent 回复为占位报告", llm.MockEnv)
	}

	// 凭证 pack 类型 boot 首扫：必须先于 MCP 装配——conf 绑定 pack 分发类型的 fail-fast
	// 校验与 staging 都发生在 pool 组装，晚注册会把合法绑定误判为配置错误（自挖 bug ①）。
	for _, w := range credReg.ReloadPacks(cfg.Experts.Dir) {
		log.Warnf("凭证类型加载告警: %v", w)
	}

	var pool *agentkitmcp.Pool
	stagedRefs := map[string][]string{}           // server→conf 引用（补发 credentials_staged 事件用）
	stagedOut := map[string]*credentials.Staged{} // server→装载结果
	if len(cfg.MCP.Servers) > 0 {
		// conf 凭证引用 fail-fast：类型未声明属配置错误（spec §7.1），启动即败
		for name, sc := range cfg.MCP.Servers {
			for _, ref := range sc.Credentials {
				typ, _, _ := strings.Cut(ref, ":")
				if _, ok := credReg.Get(typ); !ok {
					return fmt.Errorf("MCP server %s 凭证引用 %q 类型未声明", name, ref)
				}
			}
		}
		var cfgs []agentkitmcp.ServerConfig
		for name, srv := range cfg.MCP.Servers {
			if !srv.IsEnabled() {
				log.Warnf("MCP server %s 已禁用（enabled=false），相关 agent 将走降级路径", name)
				continue
			}
			// url 模式 fail-fast：凭证平面不覆盖 HTTP 传输（密钥走 headers 的 $ENV 引用）；
			// 置于 staging 之前，避免凭证白装载一场后才报配置错误。
			if srv.URL != "" && len(srv.Credentials) > 0 {
				return fmt.Errorf("MCP server %s: url 传输不支持凭证引用", name)
			}
			// staging：密钥文件落盘 + env 追加（agentkit 对含 = 条目按字面注入，白名单不外泄）
			var envExtra []string
			if len(srv.Credentials) > 0 {
				staged, err := credStager.Stage(rootCtx, name, srv.Credentials)
				if err != nil {
					return fmt.Errorf("MCP server %s 凭证装载失败: %w", name, err)
				}
				envExtra = staged.Env
				stagedRefs[name] = srv.Credentials
				stagedOut[name] = staged
				for _, sk := range staged.Skipped {
					log.Warnf("凭证 %s 未装载: %s（%s）", name, sk.Name, sk.Reason)
				}
			}
			sc, err := mcpclient.BuildServerConfig(name, srv, envExtra)
			if err != nil {
				return err
			}
			cfgs = append(cfgs, sc)
		}
		if len(cfgs) > 0 {
			pool = agentkitmcp.NewPool(cfgs...)
		}
	}

	// bus 只做进程内实时扇出（SSE/NATS/指标）；事件持久化在发布点同步落库（scheduler.pub /
	// approval_svc.emit），SSE after 游标即 bq_event 自增 ID 单调空间——不再需要启动播种。
	bus := eventbus.New()
	chainsSvc.SetBus(bus)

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
	builtin := map[string][]tool.BaseTool{"platform/script-assistant": {scriptValidate}}

	// 知识检索（本机 rag.Local，TF-IDF；无外部依赖——替代 RAGFlow，A11）。
	var kbLocal *rag.Local
	if l, err := rag.NewLocal(cfg.Knowledge.Dir); err == nil {
		kbLocal = l
		builtin["platform/knowledge-base"] = []tool.BaseTool{kbLocal.AsTool()}
		log.Infof("知识库已索引: dir=%s", cfg.Knowledge.Dir)
	} else {
		log.Warnf("知识库目录不可用（%s），knowledge-base 将走降级: %v", cfg.Knowledge.Dir, err)
	}

	// P5 概念类兜底检索（SearXNG 自建实例；base_url 空=关闭，概念类走引导话术降级——
	// 不注入工具、不派发节点）。必须在 WithBuiltinTools 之前装配。
	var websearchSvc search.Service
	if cfg.WebSearch.BaseURL != "" {
		ws := search.NewSearxng(cfg.WebSearch.BaseURL, cfg.WebSearch.Timeout.Std())
		ws.DefaultTopK = cfg.WebSearch.TopK
		builtin["platform/websearch"] = []tool.BaseTool{ws.AsTool()}
		websearchSvc = ws
		log.Infof("公开资料检索已启用: %s（top_k=%d）——P5 概念类走 websearch 调研", cfg.WebSearch.BaseURL, cfg.WebSearch.TopK)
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

	rnr := runner.NewRunner(reg, pool, models).WithSkills(skillLib).
		WithToolTimeout(cfg.MCP.ToolTimeout.Std()).WithBuiltinTools(builtin).
		WithBudgetConf(cfg.MCP.OutputBudget, cfg.MCP.SpillDir).WithOutputMasking(cfg.MCP.MaskOutput). // A3/A4 输出治理
		WithGuardEnabled(cfg.GuardOn())                                                               // 身份守卫（spec 2026-09-15-tool-identity-otel-guard-design P2）

	intent, err := scheduler.NewIntentRouter(intentModel(models), mergeTable(reg.Routing()))
	if err != nil {
		return fmt.Errorf("意图路由装配失败: %w", err)
	}
	if err := intent.SetPlug(snap.Plug); err != nil { // 启动即注入插拔视图（路由各层闸门 + LLM 候选面）
		return fmt.Errorf("意图路由插拔视图注入失败: %w", err)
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

	approvalNotifier := service.NewNotifier(cfg.Notify.URL, cfg.Notify.Channel, cfg.Notify.BaseURL)
	approvals := service.NewApprovalSvc(db, bus, cfg.Approval.Timeout.Std(), cfg.Approval.Secret).
		WithNotifier(approvalNotifier)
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
	sched := scheduler.New(scheduler.Deps{
		DB: db, Reg: reg, Guard: grd, Runner: rnr, Bus: bus, Intent: intent, Gate: approvals, Pool: pool,
		PolicyGate: policyGate,
		Search:     websearchSvc, Plug: snap.Plug,
		Chains:            agents.MergeChainDefs(snap.Chains, chainsSvc.EnabledChainDefs(rootCtx)), // 包链+启用自定义链（包链优先）
		ChainNotify:       approvalNotifier.ChainNotify,                                            // 链 notify 节点推送缝
		ChainAllowExecute: cfg.Chain.AllowExecute,                                                  // 链内 execute 节点总闸（缺省关，spec §14）
		Log:               log, InstanceID: instanceID, Pricing: pricing, IntentModel: models.ModelName("intent"),
		StepTimeout:        time.Duration(cfg.Scheduler.StepTimeout),
		RecoverStall:       time.Duration(cfg.Cluster.RecoverStall),
		RecoverDeadOwner:   time.Duration(cfg.Cluster.RecoverDeadOwner),
		SessionTimeout:     time.Duration(cfg.Scheduler.SessionTimeout),
		AnalyzerFirst:      cfg.Patrol.AnalyzerFirst,                             // A1 巡检分析器灰度门
		GuardChecksumAbort: cfg.IdentityGuard.OnChecksumMismatch == "abort_step", // 身份守卫分级策略（checksum 违规整环收敛）
		JudgeEnabled:       cfg.VerdictJudge.JudgeOn(),
		JudgeFlows:         judgeFlows,
		JudgeMaxArtifacts:  cfg.VerdictJudge.MaxArtifacts,
	})
	// 工具面审计留痕回调（采集面逐次 operation_audited；spec §5 插点二）。Runner 与
	// Deps 持同一指针，sched 建成后挂接即可（含 reload 重建的 Runner）。
	auditEmit := func(req runner.RunRequest, toolName string, dec policy.Decision) {
		sched.PublishOperationAudited(req.SessionID, req.CaseID, req.StepID, toolName, dec, policy.Normalize(req.PolicyMode))
	}
	rnr.WithAudit(policyGate, auditEmit)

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
	for _, w := range credReg.ReloadPacks(cfg.Experts.Dir) { // boot 首扫：包分发类型先于 MCP 装配 fail-fast 注册
		log.Warnf("凭证类型加载告警: %v", w)
	}
	experts.SetMCPConf(cfg.MCP.Servers)
	experts.SetLineageHub(lineageHub)
	experts.SetRebuild(func(next *agents.Snapshot) error {
		ngrd := dispatch.NewGuard(mergeReg(next.Reg), cfg.Scheduler.MaxDepth)
		nrnr := runner.NewRunner(next.Reg, pool, models).WithSkills(next.Skills).WithSkillOverrides(next.SkillsOverride).
			WithToolTimeout(cfg.MCP.ToolTimeout.Std()).WithBuiltinTools(builtin).
			WithBudgetConf(cfg.MCP.OutputBudget, cfg.MCP.SpillDir).WithOutputMasking(cfg.MCP.MaskOutput). // A3/A4 输出治理
			WithGuardEnabled(cfg.GuardOn()).                                                              // 身份守卫：reload 重建不丢开关
			WithAudit(policyGate, auditEmit)
		nintent, err := scheduler.NewIntentRouter(intentModel(models), mergeTable(next.Table))
		if err != nil {
			return err
		}
		if err := nintent.SetPlug(next.Plug); err != nil {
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
	inventory := service.NewInventorySvc(&snapStore, cfg.MCP.Servers, cfg.Experts.Dir, db, bus)
	inventory.SetLineageHub(lineageHub)
	inventory.SetReload(func() error { _, _, err := experts.Reload(rootCtx); return err })
	// 插件总览（插件化可视化页）：包凭证类型归属 + requires_credentials 满足态。
	inventory.SetPackCredentialTypes(credReg.PackTypes)
	inventory.SetCredentialMissing(func(types []string) []string { return credStore.MissingTypes(rootCtx, types) })
	inventory.SetResync(experts.Resync)
	// 可观测 callbacks（单次注册，InitCallbacks 会整体替换 ctx 上的 handler 集）：
	// ① UsageHandler——单次 LLM 调用完整用量（含 cached/reasoning tokens、finish_reason、耗时），
	//    经 sched.PublishUsage 发 llm_usage 事件并累加会话汇总列（归因 ctx 由 runner/调度链注入）；
	// ② obsx TracingHandler——调用日志 + Prometheus 指标（保留原有 E2 面）。
	obsCtx := callbacks.InitCallbacks(rootCtx, nil,
		llm.NewUsageHandler(sched.PublishUsage),
		obsx.NewTracingHandler(log, obsx.Options{
			SlowThreshold: 30 * time.Second,
			OnUsage: func(component, model, stage string, prompt, completion int) {
				log.Infof("llm usage: component=%s model=%s stage=%s prompt=%d completion=%d",
					component, model, stage, prompt, completion)
				metrics.ObserveLLM(model, stage, prompt, completion) // E2: tokens 指标（单案例成本可核算）
			},
		}))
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

	authCfg := bianqueauth.Config{
		Enabled: cfg.Auth.Enabled, JWTSecret: cfg.Auth.JWTSecret,
		TokenTTL: cfg.Auth.TokenTTL.Std(), User: cfg.Auth.User,
	}
	authn := bianqueauth.New(authCfg)

	sessions := service.NewSessionSvc(db, sched, approvals).WithDefaultMode(cfg.Approval.DefaultMode)
	// 凭证 per-use 归因（凭证平面 P2）：会话 host 命中凭证实例名 → 会话级 credential_used 留痕。
	sessions.SetCredentialAudit(credSvc.EmitUsed)
	// 分离的两半：决策面拦自批（approval_svc.Decide）+ 策略面钳制（人为会话强制 confirm，
	// 堵「自选 auto/full 让系统代批」的绕行——实弹审计 Critical）。机器身份会话不受钳制。
	sessions.SetEnforceHumanConfirm(cfg.Approval.RequireSeparateApprover)
	// dispatcher 的 ctx 需携带 obsx 可观测 callbacks（编排内的 LLM usage/trace 依赖它），
	// 见下方 GoBackground("dispatcher", ...) 处传入 obsCtx。
	dispatcher := service.NewDispatcher(db, sched, instanceID, isLeader, log)

	// ── 定时自动化（spec 2026-09-11-automation）：ekit timertask 双后端按模式装配 ──
	// standalone=LocalBackend（单机定时器，内存预约，boot re-arm 重建）；
	// cluster=RedisBackend（集群定时器，ZSet 分片 + Lua 原子 claim 多副本单触发）。
	autoNotifier := service.NewNotifier(cfg.Notify.URL, cfg.Notify.Channel, cfg.Notify.BaseURL)
	autoSvc := service.NewAutomationSvc(db, bus, sessions, autoNotifier)
	alertSvc := service.NewAlertSvc(db, sessions, bus, cfg.Alert.WebhookToken, time.Duration(cfg.Alert.MergeWindow), cfg.Alert.MergeMax)
	alertSvc.SetChainRoutes(cfg.Alert.ChainRoutes) // 告警→链 conf 路由表（spec §13.2；重启生效）
	// 链服务补装配（sessions/experts 此刻就绪）：Run 缝回填 + 启停/改版触发 Resync 重建视图。
	chainsSvc.SetSessions(sessions)
	chainsSvc.SetRefresher(experts.Resync)
	autoSvc.SetLog(log)
	autoSvc.SetMaxTotal(cfg.Automation.MaxTotal)
	autoSvc.SetOutcomeHook(func(a *model.Automation, sessionID, status, reason string, needsReview bool) {
		autoNotifier.AutomationOutcome(a, sessionID, status, reason, needsReview, fmt.Sprintf("%s/console#session=%s", cfg.Notify.BaseURL, sessionID))
	})
	// 手工会话终态报告卡（闭环第一公里）：notify.session_reports 开关（缺省开；url 空=不推）。
	autoSvc.SetManualOutcomeHook(func(sessionID, title, entry, status, reason string, needsReview bool) {
		if cfg.Notify.SessionReportsOn() {
			autoNotifier.SessionFinished(sessionID, title, entry, status, reason, needsReview)
		}
	})
	onAutoFailure := func(t *timertask.Task, err error) {
		autoNotifier.AutomationFailed(&model.Automation{ID: t.Param}, fmt.Sprintf("%v", err))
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
	h := server.Default(server.WithHostPorts(fmt.Sprintf("%s:%d", cfg.Server.Host, cfg.Server.Port)))
	for _, m := range mw.DefaultMiddleware(mw.StackConfig{
		ServiceName: "bianque",
		SkipPaths:   []string{"/metrics", "/ping", "/health", "/console"},
	}) {
		h.Use(m)
	}
	// D2 鉴权：enabled 时 API 强制 Bearer JWT（console 页面/探活/metrics 匿名放行，见 auth 包）。
	h.Use(authn.Middleware())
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
	if len(selfcheckCfgs) > 0 {
		healthCheckers = append(healthCheckers, health.NamedChecker("mcp-tools",
			mcpclient.SelfcheckHealth(selfcheckCfgs, time.Minute, time.Now)))
	}
	health.RegisterHealthRoutes(h, health.WithCheckers(healthCheckers...))
	// API 路由：idl/bianque.thrift → hz 生成 biz/router（handler 依赖先注入）。
	bianquehandlers.Init(bianquehandlers.Deps{DB: db, Sessions: sessions, Approvals: approvals, Hosts: service.NewHostSvc(pool), Experts: experts, Inventory: inventory, Runbook: service.NewRunbookSvc(db, models), Credentials: credSvc, Automations: autoSvc, Chains: chainsSvc, Overview: service.NewOverviewSvc(db, experts, inventory, credSvc, autoSvc, service.OverviewLLM{Mock: models.Mock(), Model: models.ModelName("")}), Alerts: alertSvc, KB: kbLocal, KBDir: cfg.Knowledge.Dir, Bus: bus, Log: log})
	bianqueapi.GeneratedRegister(h)

	// E2 Prometheus 抓取端点：ekit 统一 registry（HTTP 中间件指标 + internal/metrics
	// 业务指标 + Init 注册的 Go/Process 运行时指标同源暴露；SkipPaths 已对其免日志免鉴权）。
	hmetrics.InitAndRegister("bianque", h)

	// 停机顺序即正确性（实弹审计 Critical）：bootstrap 按注册逆序关闭——hertz 必须注册
	// 在 db **之后**，逆序先关 HTTP 停止接入流量、最后关 DB；反序则 drain 窗口内所有
	// 在途 API 请求打在已关闭的 DB 上（审批/注入/建会话全部 500）。
	app.AddResource("db", func(ctx context.Context) error { return sqlDB.Close() })
	app.AddResource("hertz", func(ctx context.Context) error { return h.Shutdown(ctx) })
	app.AddResource("mcp-pool", func(ctx context.Context) error {
		if pool != nil {
			pool.Close()
		}
		return nil
	})

	// 后台任务：派发（obsCtx 携带可观测 callbacks）+ 审批到期扫描 + 中断恢复。
	app.GoBackground("dispatcher", func(context.Context) { dispatcher.Loop(obsCtx) })
	// 自动化：定时任务消费（re-arm 后阻塞）+ 到期扫描兜底（补住预约丢失的一切窗口）。
	// 两者多副本可并存：run (automation_id, fire_ts) 唯一约束裁定唯一 winner（spec §4.4）。
	app.GoBackground("automation-timer", func(ctx context.Context) {
		if err := autoSvc.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
			log.Errorf("自动化定时消费退出: %v", err)
		}
	})
	// FR-11 对话式定时化建议 + FR-12 终态推送：同一订阅者双出口（均只认自动化会话）。
	app.GoBackground("automation-watch", func(ctx context.Context) {
		ch, stop := bus.Subscribe(ctx)
		defer stop()
		// select ctx.Done：Bus 取消订阅从不 close channel，range ch 会拖满停机 drain
		// 超时（实弹审计；同 nats-mirror/knowledge-flywheel）。
		for {
			select {
			case <-ctx.Done():
				return
			case ev := <-ch:
				if ev.Type != eventbus.EventSessionFinished {
					continue
				}
				autoSvc.NotifySessionOutcome(ctx, ev.SessionID, ev.Payload)
				if ev.Payload["status"] != "succeeded" {
					continue
				}
				var sess model.Session
				if err := db.WithContext(ctx).Where("session_id = ?", ev.SessionID).First(&sess).Error; err != nil {
					continue
				}
				autoSvc.MaybeSuggestAutomation(ctx, &sess)
			}
		}
	})
	// 工具身份违规 IM 推送（spec 2026-09-15-tool-identity-otel-guard-design P4）：
	// 「声明 A 实得 B」即推群；url 未配置时 Notifier.send 内部空操作。
	// 有损总线兜底（同 FR-11/12 通知兜底模式）：实时推送后落 identity_violation_notified
	// 标记事件；周期扫描补推「无标记」的违规事件——丢帧/崩溃窗口不静默漏推。
	identityNotifier := service.NewNotifier(cfg.Notify.URL, cfg.Notify.Channel, cfg.Notify.BaseURL)
	app.GoBackground("identity-watch", func(ctx context.Context) {
		ch, stop := bus.Subscribe(ctx)
		defer stop()
		push := func(sessionID string, payload map[string]any, refID uint64) {
			identityNotifier.IdentityViolationAlert(sessionID, payload)
			_ = repo.MarkEventNotified(ctx, db, refID, time.Now())
		}
		sweep := func() {
			evs, err := repo.ListUnnotifiedIdentityViolations(ctx, db, time.Now().Add(-24*time.Hour), 20)
			if err != nil {
				log.Errorf("身份违规通知扫描失败: %v", err)
				return
			}
			for _, ev := range evs {
				var payload map[string]any
				_ = json.Unmarshal(ev.Payload, &payload)
				push(ev.SessionID, payload, ev.ID)
			}
			if len(evs) > 0 {
				log.Warnf("身份违规通知兜底补推 %d 条（总线丢帧/崩溃窗口）", len(evs))
			}
		}
		sweep()
		t := time.NewTicker(2 * time.Minute)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case ev := <-ch:
				if ev.Type == eventbus.EventToolIdentityViolation {
					push(ev.SessionID, ev.Payload, ev.ID)
				}
			case <-t.C:
				sweep()
			}
		}
	})
	// 被动配对不变量监视（spec §P3 watchdog）：声明未执行/幽灵结果 → pairing_leak 告警事件
	// （经 sched.Publish 走同一脱敏落库广播路径；只告警不裁决）。
	pairWatch := watchdog.New(sched.Publish)
	app.GoBackground("pairing-watchdog", func(ctx context.Context) { pairWatch.Run(ctx, bus) })
	app.GoBackground("automation-sweep", func(ctx context.Context) {
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				autoSvc.SweepDue(ctx)
				// FR-11/12 通知扫描兜底：实时入口建在有损总线上，丢帧在此补推（幂等靠
				// outcome_notified_at）——与预约丢失的 SweepDue 兜底同构。
				autoSvc.SweepUnnotifiedOutcomes(ctx, time.Now())
			}
		}
	})
	app.GoBackground("approval-sweep", func(ctx context.Context) {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				approvals.SweepExpired(ctx)
			}
		}
	})
	// 中断恢复（实弹缺口）：①approved 未核销的单据重入执行尾段；②running 搁浅（编排进程
	// 死于执行中，重启后无人认领）按事件静默超阈收敛 failed——deny by default，不自动重跑。
	// 条件迁移防多副本双跑；执行中被打断（token 已核销）的不自动重跑。
	app.GoBackground("approval-recovery", func(ctx context.Context) {
		t := time.NewTicker(15 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if err := sched.RecoverApproved(ctx); err != nil {
					log.Errorf("审批恢复扫描失败: %v", err)
				}
				if err := sched.RecoverInterrupted(ctx); err != nil {
					log.Errorf("中断会话恢复扫描失败: %v", err)
				}
			}
		}
	})
	// K1 知识飞轮：会话 succeeded 后归档进 knowledge/cases/（rag.Rescan 增量索引）。
	if cfg.IsFlywheel() {
		if err := os.MkdirAll(cfg.Knowledge.Dir+"/cases", 0o755); err != nil {
			log.Warnf("知识 cases 目录创建失败: %v", err)
		}
		app.GoBackground("knowledge-flywheel", func(ctx context.Context) {
			archMasker := logredact.NewMasker()
			archive := func(sess *model.Session) {
				// 归档副本重新掩码（实弹审计）：FinalReport 是掩码令牌 Restore 后的人读
				// 文本，原样落盘会被 rag 索引并经 search_knowledge 无掩码回灌后续会话——
				// 跨会话回灌面必须维持 A3 掩码边界。
				masked := archMasker.Mask(sess.FinalReport)
				doc := fmt.Sprintf("# 案例 %s：%s\n\n- 会话：%s（入口 %s，主机 %s）\n- 状态：%s\n\n## 处理报告\n\n%s\n",
					sess.CaseID, sess.Title, sess.SessionID, sess.Entry, sess.Host, sess.Status, masked)
				casePath := cfg.Knowledge.Dir + "/cases/" + sess.CaseID + ".md"
				// 同目录 tmp+rename 原子写：写盘中断不留半截案例被 rag 索引。
				werr := os.WriteFile(casePath+".tmp", []byte(doc), 0o644)
				if werr == nil {
					werr = os.Rename(casePath+".tmp", casePath)
				}
				if werr != nil {
					log.Warnf("知识飞轮归档失败: case=%s err=%v", sess.CaseID, werr)
				} else if kbLocal != nil {
					kbLocal.Rescan()
					log.Infof("知识飞轮归档: knowledge/cases/%s.md", sess.CaseID)
				}
			}
			// 周期兜底（同通知兜底模式）：总线丢帧/崩溃窗口内的 succeeded 会话永久漏归档、
			// 无任何信号——扫 succeeded 且 cases 文件缺失的会话补归档（写文件天然幂等）。
			sweep := func() {
				dirs := cfg.Knowledge.Dir + "/cases"
				var sessions []model.Session
				if err := db.WithContext(ctx).
					Where("status = 'succeeded' AND case_id != '' AND final_report != '' AND updated_at >= ?",
						time.Now().Add(-24*time.Hour)).
					Order("updated_at ASC").Limit(50).Find(&sessions).Error; err != nil {
					return
				}
				for i := range sessions {
					path := dirs + "/" + sessions[i].CaseID + ".md"
					if _, err := os.Stat(path); err == nil {
						continue
					}
					archive(&sessions[i])
				}
			}
			sweep()
			t := time.NewTicker(5 * time.Minute)
			defer t.Stop()
			ch, stop := bus.Subscribe(ctx)
			defer stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					sweep()
				case ev := <-ch:
					if ev.Type != eventbus.EventSessionFinished {
						continue
					}
					if ev.Payload["status"] != "succeeded" {
						continue
					}
					var sess model.Session
					if err := db.WithContext(ctx).Where("session_id = ?", ev.SessionID).First(&sess).Error; err != nil ||
						sess.FinalReport == "" || sess.CaseID == "" {
						continue
					}
					archive(&sess)
				}
			}
		})
	}

	// NATS 外发（可选）：bq_event 的实时镜像已由发布点同步落库，这里只订阅总线转发——
	// 事件 ID 即 bq_event 自增主键，外部订阅者的顺序与回放一致。
	if nc != nil {
		app.GoBackground("nats-mirror", func(ctx context.Context) {
			ch, stop := bus.Subscribe(ctx)
			defer stop()
			for {
				select {
				case <-ctx.Done():
					return
				case ev := <-ch:
					// 系统级事件 SessionID 为空——`bianque.session.` 尾点空 token 是畸形
					// subject，NATS 服务端会直接断连（实弹审计 Critical）；系统事件走
					// 独立 subject 面。
					subject := fmt.Sprintf("bianque.session.%s", ev.SessionID)
					if ev.SessionID == "" {
						subject = fmt.Sprintf("bianque.system.%s", ev.Type)
					}
					if data, err := json.Marshal(map[string]any{
						"id": ev.ID, "type": ev.Type, "level": ev.Level,
						"case_id": ev.CaseID, "payload": ev.Payload, "occurred_at": ev.OccurredAt,
					}); err == nil {
						if perr := nc.Publish(subject, data); perr != nil {
							log.Warnf("NATS 事件外发失败: subject=%s err=%v", subject, perr)
						}
					}
				}
			}
		})
	}

	// E2 指标采集：事件订阅驱动（会话终态/审批生命周期），引擎零侵入。
	// 决策质量面钩子：否定守门作废（agentkit/router v0.9.4）与 LLM 主备切换（见 metrics）。
	routerkit.OnNegationHit = metrics.ObserveNegationHit
	llm.OnModelFailover = metrics.ObserveLLMFailover
	llm.OnModelBreakerOpen = func(modelName, lastErr string) {
		log.Errorf("模型熔断打开（冷却期内直接切备）: model=%s lastErr=%s", modelName, lastErr)
		metrics.ObserveLLMBreakerOpen(modelName)
	}
	app.GoBackground("metrics-writer", func(ctx context.Context) {
		ch, stop := bus.Subscribe(ctx)
		defer stop()
		drop := time.NewTicker(30 * time.Second)
		defer drop.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-drop.C:
				metrics.SetBusDropped(bus.Dropped()) // 慢订阅丢帧可观测（此前无消费点）
			case ev := <-ch:
				switch ev.Type {
				case eventbus.EventIntentRouted:
					source, _ := ev.Payload["source"].(string)
					priority, _ := ev.Payload["priority"].(string)
					target, _ := ev.Payload["target"].(string)
					metrics.ObserveIntent(source, priority, target)
					// 决策质量观测：LLM/词表分歧、词表仲裁、澄清衔接（trace[].target
					// 让分歧统计成为数据驱动——不解析 label 文案）。
					if _, asked := ev.Payload["clarify"]; asked {
						metrics.ObserveIntentClarify("asked")
					}
					if source == "clarify" {
						metrics.ObserveIntentClarify("resolved")
					}
					if source == "llm" {
						if trace, ok := ev.Payload["trace"].([]scheduler.TraceNode); ok {
							for _, n := range trace {
								if n.Layer == "keyword" && n.Hit && !n.Winner && n.Target != "" && n.Target != target {
									metrics.ObserveIntentDisagreement(target, n.Target)
								}
							}
						}
					}
					if _, arb := ev.Payload["arbitrated"]; arb {
						// from = 被推翻的 LLM 分类落点（trace llm 节点携带），to = 仲裁落点（payload.target）。
						if trace, ok := ev.Payload["trace"].([]scheduler.TraceNode); ok {
							for _, n := range trace {
								if n.Layer == "llm" && n.Target != "" {
									metrics.ObserveIntentArbitration(n.Target, target)
									break
								}
							}
						}
					}
				case eventbus.EventSessionFinished:
					status, _ := ev.Payload["status"].(string)
					entry := "unknown"
					var sess model.Session
					if err := db.WithContext(ctx).Select("entry").Where("session_id = ?", ev.SessionID).First(&sess).Error; err == nil {
						entry = sess.Entry
					}
					metrics.ObserveSession(entry, status)
				case eventbus.EventApprovalRequested:
					metrics.ObserveApproval("requested", "")
				case eventbus.EventApprovalDecided:
					status, _ := ev.Payload["status"].(string)
					metrics.ObserveApproval("decided", status)
				case eventbus.EventApprovalExpired:
					metrics.ObserveApproval("expired", "expired")
				}
			}
		}
	})

	log.Infof("bianque ready: version=%s mode=%s storage=%s agents=%d addr=%s:%d mock=%v",
		version, cfg.Mode, cfg.Storage.Mode, len(reg.Slugs()), cfg.Server.Host, cfg.Server.Port, models.Mock())
	h.Spin()
	return nil
}

// intentModel mock 模式下意图走关键词表（nil），真实模式用缺省链。
func intentModel(models *llm.ModelRouter) einomodel.BaseChatModel {
	if models.Mock() {
		return nil
	}
	return models.For("intent")
}

func envFlagValue() string {
	for i, a := range os.Args {
		if a == "-env" && i+1 < len(os.Args) {
			return os.Args[i+1]
		}
		if strings.HasPrefix(a, "-env=") {
			return strings.TrimPrefix(a, "-env=")
		}
	}
	return "local"
}

// mintFlagValue 扫描 -mint <user>（参数位置无关；空 = 非 mint 模式）。
func mintFlagValue() string {
	for i, a := range os.Args {
		if a == "-mint" && i+1 < len(os.Args) {
			return os.Args[i+1]
		}
		if strings.HasPrefix(a, "-mint=") {
			return strings.TrimPrefix(a, "-mint=")
		}
	}
	return ""
}
