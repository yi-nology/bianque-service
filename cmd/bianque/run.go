// run.go — 服务装配主流程（批次二十七自 main.go 拆出）：存储/凭证/领域包/引擎/服务/HTTP
// 依序装配，后台任务统一交 background.go。装配顺序即正确性的注释原样保留（停机顺序、
// boot 首扫先于 MCP 装配等约束见各段）。boot 与 reload-rebuild 的 Runner/IntentRouter
// 构造收敛为 buildRunner/buildIntentRouter 唯一出口——双链漂移此前是最大的隐性同步负担。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	hmetrics "github.com/oekit/hertz/metrics"

	"github.com/mark3labs/mcp-go/client/transport"
	routerkit "github.com/oagentkit/agent/router"
	agentkitmcp "github.com/oagentkit/mcpkit/mcp"
	"github.com/oagentkit/rag"
	"github.com/oekit/bootstrap"
	"github.com/oekit/concurrency/async"
	ekitretry "github.com/oekit/concurrency/retry"
	"github.com/oekit/logx"

	bianquehandlers "git.enjoye.top/enjoydream/bianque/biz/handler/bianque"
	bianqueapi "git.enjoye.top/enjoydream/bianque/biz/router"
	"git.enjoye.top/enjoydream/bianque/internal/agents"
	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/credentials"
	"git.enjoye.top/enjoydream/bianque/internal/egress"
	"git.enjoye.top/enjoydream/bianque/internal/engine/dispatch"
	"git.enjoye.top/enjoydream/bianque/internal/engine/events"
	"git.enjoye.top/enjoydream/bianque/internal/engine/runner"
	"git.enjoye.top/enjoydream/bianque/internal/engine/runtimeface"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	enginetools "git.enjoye.top/enjoydream/bianque/internal/engine/tools"
	"git.enjoye.top/enjoydream/bianque/internal/license"
	"git.enjoye.top/enjoydream/bianque/internal/llm"
	"git.enjoye.top/enjoydream/bianque/internal/markettool"
	"git.enjoye.top/enjoydream/bianque/internal/mcpclient"
	"git.enjoye.top/enjoydream/bianque/internal/metrics"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/obs"
	"git.enjoye.top/enjoydream/bianque/internal/policyver"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/sandbox"
	"git.enjoye.top/enjoydream/bianque/internal/service"
	knowledgesvc "git.enjoye.top/enjoydream/bianque/internal/service/knowledge"
	"git.enjoye.top/enjoydream/bianque/internal/service/mention"
	"git.enjoye.top/enjoydream/bianque/internal/service/packknowledge"
	"git.enjoye.top/enjoydream/bianque/internal/skills"
	"github.com/oagentkit/toolgate/policy"
	"github.com/oagentkit/tools/ptc"
	ekiterrors "github.com/oekit/pkg/errors"
	"github.com/oekit/pkg/pii"
	"github.com/yi-nology/goagent-kernel/eventbus"
	"github.com/yi-nology/goagent-runtime/trace"
	"gorm.io/gorm"

	"github.com/cloudwego/eino/components/tool"
)

// buildRunner Runner 构造唯一出口（boot 与 reload-rebuild 共用）。overrides 在 boot 时
// 为 nil——WithSkillOverrides 直存字段，nil 与「不调」等价（runner.go 直存语义）。
// todoStore nil=进程内缺省实现（单副本）；cluster 模式传 DB 后端（跨副本认领共享）。
func buildRunner(reg *agents.Registry, pool *agentkitmcp.Pool, models *llm.ModelRouter,
	skillsLib *skills.Library, overrides map[string][]string, cfg *conf.Config,
	builtinRegistry map[string]tool.BaseTool,
	urlServers map[string]bool, policyGate *policy.Gate,
	auditEmit func(runner.RunRequest, string, policy.Decision), todoStore runner.TodoStore,
	memoryRecall func(sessionID, host, cluster string) string,
	noWaitEmit func(runner.RunRequest, string, string, string, string)) *runner.Runner {
	r := runner.NewRunner(reg, pool, models)
	// ── 批719 A 面：装配知识按 4 组组织（个体 With* 保留为字段级原语）──
	//
	// 工具与调用面：技能/超时/内置与 URL server/预算与掩码/MCP 禁用活读/extra_body。
	r.WithTooling(runner.ToolingOptions{
		Skills:          skillsLib,
		SkillOverrides:  overrides,
		ToolTimeout:     cfg.MCP.ToolTimeout.Std(),
		BuiltinRegistry: builtinRegistry, // 内置工具：platform 授予注册表（legacy 按 slug 注入已删）
		URLServers:      urlServers,
		URLConcurrency:  urlConcurrencyModes(cfg.MCP.Servers, cfg.MCP.Concurrency, urlServers), // 批次五十六：url 并发档（serial|annotations|concurrent）
		OutputBudget:    cfg.MCP.OutputBudget,                                                  // A3/A4 输出治理
		SpillRoot:       cfg.MCP.SpillDir,
		SpillTTL:        time.Duration(cfg.MCP.SpillTTL),
		OutputMasking:   cfg.MCP.MaskOutput,
		ServerBudgets:   serverBudgets(cfg.MCP.Servers), // 批次五十六 B：per-server 预算覆盖
		SkillListBudget: cfg.Skills.ListBudget,          // 批次五十三：技能清单预算/全文上限
		SkillContentCap: cfg.Skills.ContentCap,
		ArtifactsBudget: cfg.Scheduler.ArtifactsBudget, // 批次一百二十七：上游产物注入视图总预算（分级摘要+超限降级）
		// MCP 页面启停活读（批718 丢失接线补齐）：bq_mcp_toggle → snapStore.MCPDisabled
		// 此前只到 scheduler Deps（k8sgpt 流闸）与展示面，授予面/直调面从未消费 ⇒
		// 全局禁用在 LLM 工具面不生效。闭包活读（专家闸同款）：启停经 Resync 换
		// 快照即刻生效，新旧 Runner 都跟活，无需重建链。
		MCPDisabledFunc: func() map[string]bool {
			if snap := snapStore.Load(); snap != nil {
				return snap.MCPDisabled
			}
			return nil
		},
		ThinkingExtraBody: cfg.LLM.ThinkingExtraBody, // 批次二百五十八：per-request extra_body（nil/空=零注入）
		FastExtraBody:     cfg.LLM.FastExtraBody,
	})
	// 闸面：身份守卫（spec 2026-09-15 P2）/专家可用闸（批 680：Run/spawn 与调度器
	// 同源判定，闭包读 snapStore 活快照——reload/启停后新旧 Runner 都跟活）/spawn
	// 容量/操作审计门/路由角色等待留痕（方案 §5.4）。
	r.WithGuards(runner.GuardOptions{
		GuardEnabled: cfg.GuardOn(),
		ExpertGate: func(ctx context.Context, slug string) bool {
			var plug *agents.Plugboard
			if snap := snapStore.Load(); snap != nil {
				plug = snap.Plug
			}
			return agents.ExpertEnabled(ctx, plug, slug)
		},
		SpawnCapacity: spawnCapacityLimit(cfg), // 批次五百五十（0=缺省 8；负=不限）
		AuditGate:     policyGate,
		AuditEmit:     auditEmit,
		NoWaitEmit:    noWaitEmit,
	})
	// 注入/持久面：跨副本任务清单（批次四十九）/分层记忆召回（批次八十，nil=未装配）。
	// 会话引擎与 BYO 凭证链在调用点尾链装配（Observability/Persistence 组承接）。
	r.WithPersistence(runner.PersistenceOptions{
		TodoStore:    todoStore,
		MemoryRecall: memoryRecall,
	})
	return r
}

// withSpawnQuota 装配跨副本 spawn 配额账本（批次五百八十八，kernel scheduling.QuotaStore）。
//
// 开关缺省关（generalist.spawn_quota_global）——**不改变既有行为**：关着就是进程内
// 计数（多副本实际合计上限 = N × max_concurrent_spawns），开着才走 DB 账本。
// 开启后装配期 EnsureLimit 失败 ⇒ 记 ERROR 并退回进程内闸（**不是**静默：日志留痕），
// 因为启动期 DB 抖一下就拒绝装配会把整个进程带下去。
func withSpawnQuota(r *runner.Runner, db *gorm.DB, cfg *conf.Config, log logx.Logger) *runner.Runner {
	if r == nil || db == nil || cfg == nil || !cfg.Generalist.SpawnQuotaGlobal {
		return r
	}
	limit := runner.EffectiveSpawnLimit(cfg.Generalist.MaxConcurrentSpawns)
	if limit <= 0 { // 不限档：没有上限可共享，账本无意义
		return r
	}
	store := repo.NewQuotaStore(db)
	if err := store.EnsureLimit(context.Background(), "spawn", int64(limit)); err != nil {
		if log != nil {
			log.Errorf("spawn 跨副本配额账本初始化失败（退回进程内闸）: %v", err)
		}
		return r
	}
	return r.WithGuards(runner.GuardOptions{SpawnQuotaStore: store, SpawnQuotaResource: "spawn", SpawnQuotaLimit: limit})
}

// withInvocationJournal 装配工具调用账本（批691，kernel invocation.Store 契约）。
//
// 只对 loop 路径生效（agentrun 路径的恢复面是 SideEffectTracker，两根轴不混）；
// db 为 nil 时零注入，行为与旧版逐字一致。表由 repo.Migrate 的 AutoMigrate 统一
// 建（migrateAll 已登记 model.Invocation），这里只做依赖注入。
func withInvocationJournal(r *runner.Runner, db *gorm.DB) *runner.Runner {
	if r == nil || db == nil {
		return r
	}
	return r.WithGuards(runner.GuardOptions{InvocationJournal: repo.NewInvocationStore(db)})
}

// withEffectGate 装配持久副作用闸（批694，kernel sideeffect.Store 契约）。
//
// 与账本配对闭合崩溃窗口：账本保调用身份跨进程存活，闸保施加至多一次。
// 只对 loop 路径生效；db 为 nil 时零注入（内存 effect store，旧行为）。
// 表由 repo.Migrate 的 AutoMigrate 统一建（migrateAll 已登记两表）。
func withEffectGate(r *runner.Runner, db *gorm.DB) *runner.Runner {
	if r == nil || db == nil {
		return r
	}
	return r.WithGuards(runner.GuardOptions{EffectGate: repo.NewEffectStore(db)})
}

// newEngineSessions 装配持久会话引擎（批714，runtimeface.Engine）。
//
// loop 路径会话升级为持久形态：四面全注宿主 GORM 店——快照/事件落主库
// （bq_engine_snapshot / bq_engine_event），账本/副作用闸沿用宿主 GORM 面
// （withInvocationJournal/withEffectGate 同源注入——裁决续跑读的是宿主闸表，
// 换面会把它架空）。db 为 nil ⇒ 零注入（惰性内存引擎，旧行为逐字不变）。
// 失败上抛：引擎装不上=loop 路径少持久面，不静默降级。
func newEngineSessions(cfg *conf.Config, db *gorm.DB, log logx.Logger) (*runtimeface.Engine, error) {
	if db == nil || cfg == nil {
		return nil, nil
	}
	eng, err := runtimeface.NewEngine(context.Background(), runtimeface.EngineConfig{
		Snapshots: repo.NewEngineSnapshotStore(db),
		Events:    repo.NewEngineEventStore(db),
		Effects:   repo.NewEffectStore(db),
		Journal:   repo.NewInvocationStore(db),
	})
	if err != nil {
		return nil, err
	}
	log.Infof("持久会话引擎已装配（快照/事件落主库 bq_engine_snapshot / bq_engine_event）")
	return eng, nil
}

// spawnCapacityLimit 从配置解析 spawn 全局并发容量上限（批次五百五十）。
//
// 口径：conf generalist.max_concurrent_spawns
//
//	0  = 缺省（8，与 dsh maxActiveSubagents 同款）⇒ 交回 0，让 runner 走缺省；
//	<0 = 不限（显式豁免，兼容旧行为）；
//	>0 = 硬上限（满即拒，准入不排队）。
//
// ⚠️ 缺省**保留闸**（8）而不是缺省不限：无界并发是缺陷面而非特性。
func spawnCapacityLimit(cfg *conf.Config) int {
	if cfg == nil {
		return 0
	}
	return cfg.Generalist.MaxConcurrentSpawns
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
// 注入（路由各层闸门 + LLM 候选面）+ embedding 语义层装配（批次一百一十八 A 项；embedding
// 未配置=层旁路，构建失败=告警不阻断——语义层是覆盖增益件不是正确性依赖件）。
func buildIntentRouter(ctx context.Context, models *llm.ModelRouter, tbl *agents.RoutingTable,
	plug *agents.Plugboard, cfg *conf.Config, log logx.Logger) (*scheduler.IntentRouter, error) {
	intent, err := scheduler.NewIntentRouter(intentModel(models), tbl)
	if err != nil {
		return nil, ekiterrors.Wrap(err, "意图路由装配失败")
	}
	if err := intent.SetPlug(plug); err != nil {
		return nil, ekiterrors.Wrap(err, "意图路由插拔视图注入失败")
	}
	if emb := semanticEmbedder(cfg); emb != nil {
		minScore := cfg.Intent.Semantic.MinScore
		instr := cfg.Intent.Semantic.QueryInstruction
		if err := setSemanticFaceRetry(ctx, func() error { return intent.SetSemanticFace(emb, minScore, instr) }, log); err != nil {
			log.Warnf("意图语义层装配失败（旁路兜底，不影响路由正确性）: %v", err)
			metrics.SetIntentSemanticState("failed") // 配置在但构建失败=静默降级（生产实弹：514-token 条目 413 打死 boot，层关数日仅 WARN）
		} else if minScore <= 0 {
			// 未显式配置阈值=未走校准（SetSemanticFace 以缺省 0.5 兜底）。端点向量质量
			// 未知时语义层会乱接管（2026-10-04 假 embedding 实弹：调试假服务致 e2e 23 红）。
			log.Warnf("意图语义层已装配但 intent.semantic.min_score 未配置（缺省 %.2f 兜底）——"+
				"请 go run ./cmd/tool routecheck -semantic 校准后显式配置，或 intent.semantic.enabled=false 关闸",
				scheduler.DefaultSemanticMinScore)
			metrics.SetIntentSemanticState("uncalibrated")
		} else {
			log.Infof("意图语义层已装配: embedder=%s min_score=%.2f query_instruction=%t", emb, minScore, instr != "")
			metrics.SetIntentSemanticState("ok")
			// 装配即自审：语义面里近邻过阈的条目对=查询在两专家间会摇摆的冲突对，
			// 启动时显形（假 embedding 事故若有此告警当日即知）。
			if conf := intent.SemanticConfusables(minScore); len(conf) > 0 {
				names := make([]string, 0, len(conf))
				for _, c := range conf {
					names = append(names, fmt.Sprintf("%.2f %s↔%s", c.Score, c.A, c.B))
				}
				log.Warnf("语义面自混淆审计: %d 对条目近邻过阈，查询在下列专家间可能摇摆（建议词表消歧或改写 route_desc）: %s",
					len(conf), strings.Join(names, "；"))
			}
		}
	} else {
		// 未配置/关闸也显式落态：gauge 承诺四态互斥恒一为 1——不落 off 则与
		// 「无指标/旧二进制」不可分辨，值班无法确认「层在但有意关掉」。
		metrics.SetIntentSemanticState("off")
	}
	if mc := cfg.Intent.MinConfidence; mc > 0 && mc < 1 {
		_ = intent.SetMinConfidence(mc) // 阈值已过范围闸，set 恒成功（错误无处置面）
	}
	setDecisionFace(intent, cfg, log)
	return intent, nil
}

// semanticEmbedder 意图语义层的 embedding 客户端（intent.semantic.embedding 覆盖段
// 优先，配置不全回落 rag.embedding 三主共用——批次二百二十九解耦语义路由换模型侧车与
// 知识索引；总闸关闭或配置不全=返回 nil，语义层静默旁路）。
func semanticEmbedder(cfg *conf.Config) rag.Embedder {
	if cfg.Intent.Semantic.Enabled != nil && !*cfg.Intent.Semantic.Enabled {
		return nil
	}
	return newSemanticEmbedder(cfg)
}

// newSemanticEmbedder 纯构造（不看总闸——治理热更走自己的 enabled 语义；批次二百）。
func newSemanticEmbedder(cfg *conf.Config) rag.Embedder {
	ec := cfg.Intent.Semantic.Embedding
	if ec.BaseURL == "" || ec.APIKeyEnv == "" || ec.Model == "" || ec.Dim <= 0 {
		ec = cfg.RAG.Embedding // 覆盖段缺省回落三主共用（现状语义）
	}
	if ec.BaseURL == "" || ec.APIKeyEnv == "" || ec.Model == "" || ec.Dim <= 0 {
		return nil
	}
	return rag.NewOpenAIEmbedder(ec.BaseURL, os.Getenv(ec.APIKeyEnv), ec.Model, ec.Dim)
}

// applySemanticGov 语义路由层治理热更（设置页保存/boot 重放/reload 重放三路共用）：
// enabled=false 或 embedding 配置不全 → 卸载语义面（旁路）；否则以新阈值重建（含候选
// 批量向量化，管理动作低频可接受）。经稳定的 *Scheduler 实例调用——reload 换 Deps 不换
// 实例，落点恒为当前路由器。装配带瞬态退避重试（setSemanticFaceRetry，批次二百四十九），
// 终态落 gauge（与 boot 同口径四态——此前 gov 路径不写 state，gauge 只反映 boot 终值，
// 热更失败静默）。
func applySemanticGov(ctx context.Context, cfg *conf.Config, sched *scheduler.Scheduler, enabled bool, minScore float64, log logx.Logger) {
	if sched == nil {
		return
	}
	var emb rag.Embedder
	if enabled {
		emb = newSemanticEmbedder(cfg)
	}
	instr := cfg.Intent.Semantic.QueryInstruction
	if emb == nil {
		_ = sched.ApplySemanticFace(nil, 0, "") // 卸载语义面（旁路）——恒成功路径
		metrics.SetIntentSemanticState("off")
		return
	}
	if err := setSemanticFaceRetry(ctx, func() error { return sched.ApplySemanticFace(emb, minScore, instr) }, log); err != nil {
		log.Warnf("语义面治理热更失败（旁路兜底，不影响路由正确性）: %v", err)
		metrics.SetIntentSemanticState("failed")
	} else if minScore <= 0 {
		metrics.SetIntentSemanticState("uncalibrated")
	} else {
		metrics.SetIntentSemanticState("ok")
	}
}

// setSemanticFaceRetry 语义面装配带退避重试（批次二百四十九）：候选批量向量化是单次
// 网络调用，TEI 瞬断（EOF/连接被拒/超时）会整批打死装配致层静默关闭——生产两回实弹
// （10-08 514-token 413 属永久错、10-09 TEI 重启撞 EOF 属瞬态错后者本可自愈但当时无重试）。
// 瞬态错误退避 2s/4s 共 3 次尝试（与 milvus 重索引同款纪律）；永久错误（413 超长/维度
// 条数不符）不重试直接上抛——重试只拖慢启动且结论不变。返回末次错误（nil=成功）。
//
// 退避骨架走 oekit/concurrency/retry（与本仓 crypto.go / retry_model.go / busyRetry
// 同一原语）：手写循环此前是本仓第四份重试实现，且退避用 time.Sleep 不感知 ctx——
// 关停窗口内的重试会拖住进程退出。
//
// 注：退避节奏由指数退避给出（Delay×2^(attempt-1) ⇒ 2s/4s），与注释与测试断言一致；
// 手写版的 time.Duration(2*(1<<attempt)) 实际是 4s/8s（与注释不符）。
func setSemanticFaceRetry(ctx context.Context, set func() error, log logx.Logger) error {
	return ekitretry.Do(ctx, ekitretry.Config{
		Attempts:    3,
		Delay:       2 * time.Second,
		Exponential: true,
		Retryable:   isTransientEmbedErr,
	}, func(attempt int) error {
		err := set()
		if err == nil {
			if attempt > 1 {
				log.Infof("意图语义层退避重试后装配成功（第 %d 次尝试）", attempt)
			}
			return nil
		}
		if !isTransientEmbedErr(err) {
			// 永久错：不重试，直接上抛（由 Config.Retryable 门控兑现）。
			return err
		}
		log.Warnf("语义面向量化瞬态失败（第 %d 次尝试，退避重试）: %v", attempt, err)
		return err
	})
}

// embedPermanentRe 装配失败的**永久**形态（否决自愈重试）：413 超长校验与端点侧的
// 512 tokens 上限。
//
// 413 只用 \b 词边界，**不要求邻接 http/status/code 上下文词**——这是本批反复踩过的
// 同一个坑（isThrottled 曾因此漏判裸 429，被既有测试打红后回退）：网关/nginx 的标准
// 写法是裸 `413 Request Entity Too Large`，没有任何上下文词，加了限制就漏判。词边界
// 已足够拒掉「413 作为更长数字的一部分」（4138 tokens / 4130 行），那才是真实高频
// 误伤源。此处是**否决项**，漏判方向 = 把永久失败当瞬态白重试一轮。
var embedPermanentRe = regexp.MustCompile(`(?i)(?:\b413\b|payload too large|512 tokens)`)

// isTransientEmbedErr 装配失败的瞬态判定：网络抖态（EOF/拒连/超时/重置）可自愈重试；
// 其余（413 超长校验、维度/条数不符=端点或配置故障的确定性形态）不属瞬态。
func isTransientEmbedErr(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	if embedPermanentRe.MatchString(msg) {
		return false
	}
	for _, m := range []string{"EOF", "connection refused", "timeout", "i/o timeout", "connection reset", "Temporary"} {
		if strings.Contains(msg, m) {
			return true
		}
	}
	return false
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
	credKey, err := credentials.LoadMasterKeyChain(context.Background(),
		os.Getenv(cfg.Credentials.MasterKeyEnv), cfg.Credentials.KeyCommand, dataDir)
	if err != nil {
		return nil, nil, nil, nil, ekiterrors.Wrap(err, "凭证主密钥装配失败")
	}
	if os.Getenv(cfg.Credentials.MasterKeyEnv) == "" && cfg.Credentials.KeyCommand == "" {
		log.Warnf("未配置 %s：主密钥已生成于 %s/credentials.key（跨部署迁移请显式配置，双副本必须一致）", cfg.Credentials.MasterKeyEnv, dataDir)
	}
	credStore := credentials.NewStore(db, credKey, credReg)
	// 旧无前缀密文一次性迁移（批次 593）：迁移后运行期 Open 只认 v1 信封。
	// 失败即拒绝启动——fallback 已移除，迁移不了的凭证静默带病比失败更坏。
	if n, merr := credStore.MigrateLegacyCiphertexts(context.Background()); merr != nil {
		return nil, nil, nil, nil, ekiterrors.Wrap(merr, "凭证旧密文迁移失败")
	} else if n > 0 {
		log.Infof("凭证旧密文已迁移 %d 条到 v1 信封", n)
	}
	// 设定行旧密文迁移（批600）：llm.profile_key.* 档案密钥行同用主密钥密封，593
	// 迁移器只扫 bq_credential——覆盖缺口在 215 发版实弹坐实（模型链装配 fail-closed）。
	if n2, serr := credStore.MigrateLegacySettings(context.Background()); serr != nil {
		return nil, nil, nil, nil, ekiterrors.Wrap(serr, "设定行旧密文迁移失败")
	} else if n2 > 0 {
		log.Infof("设定行旧密文已迁移 %d 条到 v1 信封", n2)
	}
	credStager, err := credentials.NewStager(credReg, credStore, filepath.Join(dataDir, "run", "credentials"), cfg.Cluster.InstanceID)
	if err != nil {
		return nil, nil, nil, nil, ekiterrors.Wrap(err, "凭证 staging 装配失败")
	}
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
		return nil, nil, ekiterrors.Wrap(err, "seed 专家包落盘失败")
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
		agents.WithDisabledPacks(packOff),
		// 图模型校验预算（批次四百二十）：包链装载期与控制台保存期、引擎执行期
		// 共用同一份口径（conf chain.max_graph_nodes/max_graph_depth）。
		agents.WithGraphBudget(agents.GraphBudget{
			MaxNodes: cfg.Chain.MaxGraphNodes,
			MaxDepth: cfg.Chain.MaxGraphDepth,
		}))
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

// mcpRuntime MCP 有效面持有者（批次一百八十七治理热生效）：包声明/池/有效配置三件
// 随治理写面热换，消费方各按其机制读取——Runner/sched.Deps 经 SetRebuild 热替换回调
// 重建时读取；inventory 探针/凭证测试/主机探测经 provider 每次调用读取。热换面换下的
// 旧池走**退役收口**（retire，批次五百零四）：mcpkit v0.12.0 起有确定性断连 API
// （Pool.Drain/CloseServer，oagentkit/mcpkit#63），此前只能漏着等闲置回收——而回收
// 时机取决于对端空闲行为，不受本方控制。停机统一收口在
// app.AddResource("mcp-pool")（现役池 Close + 退役池 drainRetired）。
type mcpRuntime struct {
	decls   atomic.Value // map[string]agents.MCPDecl（boot 装配；包 reload 随快照刷新）
	pool    atomic.Pointer[agentkitmcp.Pool]
	eff     atomic.Value // map[string]conf.MCPServer（覆盖后有效配置视图）
	retired poolRetirement
}

var mcpState mcpRuntime

// 退役池宽限期与 Drain 等待上限（批次五百零四）。
//
// 为什么需要宽限期（不能换下即 Drain）：Drain 第一步就置池 closed = 拒新取连，而
// **在飞轮次仍持有旧 Runner**（Runner 把 pool 拷进实例；flow 每个环节重读
// Deps().Runner，故「旧池仍被引用」的窗口 = 当前在飞环节，不是整个会话）。立即
// Drain 会把在飞环节后续的 MCP 调用全打成「池已关闭」——这是把资源泄漏换成功能故障。
// 宽限期给该窗口留足余量；到点 Drain（再等 mcpPoolDrainWait 让残余在飞调用自然收尾，
// 超时硬断），拒不收口的泄漏有界。
const (
	mcpPoolRetireGrace = 10 * time.Minute
	mcpPoolDrainWait   = 30 * time.Second
)

// poolRetirement 退役池登记（原子性由 mu 护；每个退役池一枚宽限定时器）。
type poolRetirement struct {
	mu   sync.Mutex
	list []*retiredPool
}

type retiredPool struct {
	pool *agentkitmcp.Pool
	t    *time.Timer
}

// retire 登记热换面换下的旧池并起宽限定时器（非阻塞：govApply 在 inventory 写锁内，
// 不得在此等待 Drain）。定时器到点 Drain 收口并从登记表摘除。
func (m *mcpRuntime) retire(old *agentkitmcp.Pool) {
	m.retireAfter(mcpPoolRetireGrace, old)
}

// retireAfter 同 retire，宽限期显式传入（生产走常量；用例用毫秒级宽限期验证
// 「到点即 Drain 并摘除」这一决策点，避免为测试把它抽成可写全局量）。
func (m *mcpRuntime) retireAfter(grace time.Duration, old *agentkitmcp.Pool) {
	if old == nil {
		return
	}
	entry := &retiredPool{pool: old}
	r := &m.retired
	r.mu.Lock()
	// 顺带清理已收口条目（表长度=未收口退役池数，长期运行不留垃圾）。
	live := r.list[:0]
	for _, e := range r.list {
		if e.t != nil {
			live = append(live, e)
		}
	}
	r.list = append(live, entry)
	r.mu.Unlock()
	entry.t = time.AfterFunc(grace, func() {
		// 排空窗口由 ctx 编码（mcpkit v0.15 Close/Drain 生命周期契约统一）：
		// 旧 Drain(mcpPoolDrainWait) 的同义形态。宽限期到期仍在飞的调用给
		// 30s 自然收尾，期满硬断——此路径无调用方可上报，错误只用于自止。
		dctx, cancel := context.WithTimeout(context.Background(), mcpPoolDrainWait)
		_ = old.Drain(dctx)
		cancel()
		r.mu.Lock()
		for i, e := range r.list {
			if e == entry {
				r.list = append(r.list[:i], r.list[i+1:]...)
				break
			}
		}
		r.mu.Unlock()
	})
}

// drainRetired 停机收口退役池（停定时器 + Drain 等在飞收尾）。与「mcp-pool」资源
// 同批调用：turn-drain 已排在它之前（逆序关停首个），此刻在飞轮次已收口，Drain 通常
// 立即返回；仍统一走 Drain 而非 Close，语义上与「持有旧池工具引用」的收口方式一致。
//
// 排空窗口由 ctx 编码（mcpkit v0.15）：timeout<=0 = context.Background()
// （旧「不等待立即硬断」语义）。窗口期满仍有在飞调用 ⇒ Drain 返回
// mcpkit.ErrDrainIncomplete（v0.15 起可见）——汇总上抛给资源收口面留痕，
// 不再像旧版那样静默硬断。
func (m *mcpRuntime) drainRetired(timeout time.Duration) error {
	r := &m.retired
	r.mu.Lock()
	list := r.list
	r.list = nil
	r.mu.Unlock()
	var errs []error
	for _, e := range list {
		if e.t != nil {
			e.t.Stop()
		}
		ctx := context.Background()
		cancel := func() {}
		if timeout > 0 {
			ctx, cancel = context.WithTimeout(ctx, timeout)
		}
		if err := e.pool.Drain(ctx); err != nil {
			errs = append(errs, err)
		}
		cancel()
	}
	return errors.Join(errs...)
}

// effView 当前有效配置视图（未装配=nil）。
func (m *mcpRuntime) effView() map[string]conf.MCPServer {
	v, _ := m.eff.Load().(map[string]conf.MCPServer)
	return v
}

func (m *mcpRuntime) declsView() map[string]agents.MCPDecl {
	v, _ := m.decls.Load().(map[string]agents.MCPDecl)
	return v
}

// userConfigRoot 包用户配置落盘根（SetUserConfigDir 与 ${cfg:key} 注入共用单源——
// 两处各自拼接路径即漂移：注入读 A 目录、管理页写 B 目录，配置「保存了但不生效」）。
func userConfigRoot(cfg *conf.Config) string {
	return filepath.Join(filepath.Dir(cfg.Storage.SQLite.Path), "plugins")
}

// resolveEffectiveMCP 有效配置视图解析（批次一百八十七）：EffectiveMCPServers（conf ⊕
// 包声明，声明源=mcpState.decls 持有者，随包 reload 刷新）⊕ bq_mcp_toggle 治理覆盖层
// （激活位/绑定覆盖）。返回 soft 集=绑定覆盖来源 server（池装配对其未声明类型引用走
// 温和降级而非 fail-fast——DB 行生命周期比 conf 宽，坏行不杀进程）。
func resolveEffectiveMCP(ctx context.Context, cfg *conf.Config, db *gorm.DB) (map[string]conf.MCPServer, map[string]bool, error) {
	base := agents.EffectiveMCPServers(cfg.MCP.Servers, mcpState.declsView())
	// ${cfg:key} 包用户配置注入（批598E 挂账清偿；kylin-insight v0.5.2 首个真包）：
	// 包声明条目的 url/headers/env 从 <root>/<pack>/config.yaml 取实际值替换，
	// 装包后管理页补配即生效（保存后经 reload 走本函数重解析）。
	base = agents.ExpandPackUserConfigFromDir(base, userConfigRoot(cfg))
	rows, err := repo.ListMcpToggles(ctx, db)
	if err != nil {
		return nil, nil, ekiterrors.Wrap(err, "读 MCP 治理覆盖失败")
	}
	overlay := map[string]agents.McpOverlay{}
	soft := map[string]bool{}
	for _, t := range rows {
		o := agents.McpOverlay{PackActivated: t.PackActivated}
		if t.CredsOverride != "" {
			var refs []string
			if json.Unmarshal([]byte(t.CredsOverride), &refs) == nil && len(refs) > 0 {
				o.CredsOverride, soft[t.Server] = refs, true
			}
		}
		overlay[t.Server] = o
	}
	return agents.ApplyMCPOverlay(base, overlay), soft, nil
}

// setupMCPPool MCP 池装配：boot 首扫凭证 pack 类型（必须先于 pool 组装——conf 绑定
// pack 分发类型的 fail-fast 校验与 staging 都发生在 pool 组装，晚注册会把合法绑定误判
// 为配置错误，自挖 bug ①）→ conf 凭证引用 fail-fast（soft 集内的 DB 覆盖引用改温和
// 降级，批次一百八十七）→ url 传输校验 → staging（密钥文件落盘 + env 追加）→
// ServerConfig 构建。servers=有效配置视图（批次五十三：conf ⊕ 包声明 ⊕ DB 覆盖层，
// EffectiveMCPServers+ApplyMCPOverlay 产出）。返回补发 credentials_staged 事件所需的装载账。
func setupMCPPool(ctx context.Context, servers map[string]conf.MCPServer, expertsDir string,
	idleReap time.Duration, connectTimeout time.Duration, credReg *credentials.Registry,
	credStager *credentials.Stager, log logx.Logger, oauth mcpclient.OAuthHooks,
	approvalSecret string, soft map[string]bool, workspaceArchiveDir string) (*agentkitmcp.Pool,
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
	// DB 覆盖引用软化（批次一百八十七）：soft 集（绑定覆盖来源）内类型未声明的引用
	// WARN+剔除不杀进程；conf 原生与包声明引用不在 soft 集，fail-fast 语义不变。
	if len(soft) > 0 {
		for _, note := range agents.StripUndeclaredRefs(servers, soft, func(typ string) bool {
			_, ok := credReg.Get(typ)
			return ok
		}) {
			log.Warnf("DB 覆盖引用软化: %s", note)
		}
	}
	// conf 凭证引用 fail-fast：类型未声明属配置错误（spec §7.1），启动即败
	for name, sc := range servers {
		for _, ref := range sc.Credentials {
			typ, _, _ := strings.Cut(ref, ":")
			if _, ok := credReg.Get(typ); !ok {
				return nil, nil, nil, ekiterrors.Newf("MCP server %s 凭证引用 %q 类型未声明", name, ref)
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
		// staging：密钥文件落盘 + env 追加（agentkit 对含 = 条目按字面注入，白名单不外泄）。
		// url 模式凭证=files-only 物化（批次三百四十，原 fail-fast 硬闸放行文件面）：
		// env 到不了远端进程（这仍是配置错误，BuildServerConfig 拦截），但落盘文件
		// 本身是合法消费面——宿主 sidecar（k8sgpt 集群变体）直指 staging 产物
		// kubeconfig，轮转/禁用生命周期随凭证平面自动收敛（kubeconfig 类型 def
		// 「端到端消费待 k8s MCP server 落地」的收口形态）。
		var envExtra []string
		if len(srv.Credentials) > 0 {
			staged, err := credStager.Stage(ctx, name, srv.Credentials)
			if err != nil {
				return nil, nil, nil, ekiterrors.Wrapf(err, "MCP server %s 凭证装载失败", name)
			}
			if srv.URL == "" {
				envExtra = staged.Env
			} else if len(staged.Env) > 0 {
				log.Warnf("MCP server %s: url 传输无法注入 env，凭证 env 丢弃（files-only 物化 %d 件，供外部进程消费）", name, len(staged.Files))
			}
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
		// 目标主机文件改动归档目录（批次四百五十五，阶段六）：注入给
		// terminal-assistant 工具进程（它写前捕获「改前内容」落盘，控制台据此算
		// 改动 diff）。⭐ **绝对路径**：工具进程的 cwd 可能与服务器不同，相对路径
		// 会落到不同目录 ⇒ 归档与读取对不上。⭐ 缺省空 = 该能力关闭（不注入）。
		if name == "terminal-assistant" && workspaceArchiveDir != "" {
			abs, aerr := filepath.Abs(workspaceArchiveDir)
			if aerr != nil {
				log.Warnf("工作区改动归档目录归一失败（该能力关闭）：%v", aerr)
			} else {
				envExtra = append(envExtra, "BQ_WORKSPACE_ARCHIVE_DIR="+abs)
			}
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
		// 工具调用结果剥壳（oagentkit/mcpkit#39 修复，批次五百一十九收编）：
		// InvokableRun 返回剥壳后的文本内容（content[].text 优先，回落 structuredContent）
		// 而非完整 CallToolResult JSON 信封——本仓全部 11 处消费点此前各自调
		// protocol.UnwrapMCPText 剥同一层壳，收编后剥壳面收进池内单源；isError 业务
		// 失败两档同型（ToolResultError 上抛），observe/审计不受影响。必须在首次
		// Tools() 之前置定（装配期），改不追溯已装配工具。
		pool.TextResult = true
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

	// ── 授权档位（商业化前置 §2.7）────────────────────────────────────────
	// 无 license = community edition（现状延续，不阻塞启动）；装了但验签失败 /
	// 已过期 = 降级 community + **明确原因**（不静默：静默会让「买了 license
	// 却没生效」无从察觉）。防篡改靠的是「无效 license 拿不到企业能力」。
	licStatus := license.Load(cfg.License.File)
	if licStatus.Valid && licStatus.Edition == license.EditionEnterprise {
		log.Infof("授权档位：enterprise（客户 %s，能力 %d 项%s）",
			licStatus.Customer, len(licStatus.Features), expirySuffix(licStatus))
	} else {
		log.Infof("授权档位：community edition（%s）", licStatus.Reason)
	}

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
		return ekiterrors.Wrap(err, "open db")
	}
	if err := repo.Migrate(rootCtx, db); err != nil {
		return ekiterrors.Wrap(err, "migrate")
	}
	// creator 行级隔离强制面（批733）：服务进程装配处使能（不进 repo.Open——CLI
	// 子命令/独立工具必须裸跑）。此后带 creator 列的表由 gormx/tenant 谓词罩，
	// 身份 ctx 由 auth 中间件注入（admit 尾部）。
	repo.EnableCreatorScope(db)
	sqlDB, err := db.DB()
	if err != nil {
		return ekiterrors.Wrap(err, "acquire sql.DB")
	}
	// 连接池生效值留痕（2026-10-20）：缺省不限流是首日事故源（打满 PG
	// max_connections → 全站 too many clients），而「实际生效的是多少」只看
	// conf 是不够的——装配路径上任何一处漏传/传反参数都只在这里现形。
	// 打印的是 **DB 实际生效值**（sql.DB 的 Stats），不是 conf 里写的值。
	if st := sqlDB.Stats(); st.MaxOpenConnections > 0 {
		idle := 0
		if cfg.Storage.Pool.MaxIdleConns != nil {
			idle = *cfg.Storage.Pool.MaxIdleConns
		}
		log.Infof("数据库连接池：max_open=%d max_idle=%d max_lifetime=%s（分摊公式：副本数 × max_open ≤ PG max_connections 的 80%%）",
			st.MaxOpenConnections, idle, cfg.Storage.Pool.ConnMaxLifetime.Std())
	} else {
		log.Warnf("数据库连接池未设上限（max_open=0=不限）——PG 场景会打满 max_connections，检查 repo.Open 是否漏传 WithConnectionPool")
	}

	// PII 价值面脱敏开关（批次二百七十八，internal/pii 单源）：缺省开；显式关闭
	// 启动 WARN 显性化——审计链/事件面/外发文案的手机号与身份证不再打码，
	// logredact 凭据模式与审计键名脱敏不受影响（纵深其余层仍在）。
	pii.SetEnabled(cfg.PIIValueMaskOn())
	if !cfg.PIIValueMaskOn() {
		log.Warnf("PII 价值面脱敏已显式关闭（security.pii_value_mask=false）：审计链/事件面/外发文案中的手机号与身份证号将原文留存")
	}

	// 授权策略指纹（批次五百一十八）：装配期登记一次——会话诞生点（repo.CreateSession）
	// 与会话诊断面（policy 段）读同一份。装配日志一行留痕：「这次启动按哪一版授权规则
	// 跑」应当能直接看到，而不是只有出问题时才去诊断包里翻。
	policySurface := policyver.FromConf(cfg)
	policyVersion := policyver.Set(policySurface)
	effAdmission := policySurface.EffectiveAdmission()
	log.Infof("授权策略版本 %s（角色矩阵 %d 档 / 租户策略 %d 条 / 准入 unlisted_addressed=%s）",
		policyVersion, len(policySurface.Roles), len(policySurface.Tenancy), effAdmission.UnlistedAddressed)

	// 一键诊断包（批次二百七十五）：售后/支持取证单 JSON。配置摘要白名单手工收
	//（脱敏红线：不整配置序列化——URL/密钥引用一律不进包）。
	diagSvc := service.NewDiagSvc(db, version)
	diagSvc.SetConfigSummary(map[string]any{
		"mode": cfg.Mode, "storage_mode": cfg.Storage.Mode,
		"auth_enabled": cfg.AuthEnabled(), "isolation_enabled": cfg.IsolationEnabled(),
		"access_log_enabled": cfg.AccessLogOn(), "audit_enabled": cfg.AuditOn(),
		"pii_value_mask":        cfg.PIIValueMaskOn(),
		"llm_aux_hourly_calls":  cfg.LLMAuxHourlyCalls(),
		"audit_forward_webhook": cfg.Audit.Forward.WebhookURL != "", "audit_forward_syslog": cfg.Audit.Forward.SyslogAddr != "",
		"mcp_servers": len(cfg.MCP.Servers), "register_disabled": cfg.Auth.RegisterDisabled,
		"events_retention_days": cfg.Events.RetentionDays, "audit_retention_days": cfg.Audit.RetentionDays,
	})

	// 管理操作审计面（批次二百六十六）：bq_audit_log 防篡改哈希链+SIEM 外发。
	// audit.enable=false → nil（各 svc SetAudit 注入 nil-safe no-op，端点 403 明示）。
	var auditSvc *service.AuditSvc
	if cfg.AuditOn() {
		auditSvc = service.NewAuditSvc(db, cfg.Audit.RetentionDays, service.AuditForwardConfig{
			BatchSize:     cfg.Audit.Forward.BatchSize,
			WebhookURL:    cfg.Audit.Forward.WebhookURL,
			WebhookSecret: cfg.Audit.Forward.WebhookSecret,
			SyslogAddr:    cfg.Audit.Forward.SyslogAddr,
			SyslogNetwork: cfg.Audit.Forward.SyslogNetwork,
		}).SetWarn(log.Warnf)
	}
	diagSvc.SetAudit(auditSvc)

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
	// 有效 MCP 配置视图（批次五十三 conf ⊕ 包声明；批次一百八十七 ⊕ DB 治理覆盖层）：
	// 定义随包（版本化/升级不丢），激活归 conf/治理面（同名覆盖；未激活的包 server 硬关
	// 并在池装配日志中静默）。三视图进 mcpState 持有者——治理写面热换，消费方按机制读取。
	mcpState.decls.Store(outcome.MCPDecls)
	effectiveMCP, softRefs, err := resolveEffectiveMCP(rootCtx, cfg, db)
	if err != nil {
		return err
	}
	mcpState.eff.Store(effectiveMCP)
	for _, w := range packWarns {
		log.Warnf("领域包警告: %s", w)
	}
	snap := snapStore.Load()
	reg := snap.Reg
	// 专家工具面 × 有效 MCP server 对账（批613 对接实弹）:授予了但未启用的 server 面
	// 在运行期只表现为 LLM 的缺失声明,启动日志此前零痕迹——「静默退化」形态显性化。
	for _, w := range agents.AuditGrantedMCPServers(reg, effectiveMCP) {
		log.Warnf("专家工具面对账: %s", w)
	}

	// 控制台自定义诊断链服务（spec 2026-09-18-chain-v2-workflow）：须先于 Guard 建立——
	// 启用模板的合成链顶 def 在 Guard 构建点并入（可派发不可路由：只喂 Guard，不动
	// 路由表/名册/插拔视图）；Run 缝待 sessions 就绪回填，bus 就绪后补挂广播。
	chainsSvc := service.NewChainSvc(db, nil, nil)
	// 图模型校验预算（批次四百二十）：校验期与执行期**共用同一份**（conf 驱动）。
	// 此前校验期写死常量 20、执行期读配置 ⇒ 配大了保存无效、配小了保存全绿运行腰斩。
	chainsSvc.SetGraphBudget(agents.GraphBudget{
		MaxNodes: cfg.Chain.MaxGraphNodes,
		MaxDepth: cfg.Chain.MaxGraphDepth,
	})
	chainsSvc.SetRegistered(func(slug string) bool {
		_, ok := snapStore.Load().Reg.Get(slug)
		return ok
	})
	chainsSvc.SetPackChains(func() map[string]*agents.ChainDef { return snapStore.Load().Chains })
	// 「slug → 来源包」查询缝（生产=快照 Reg.PackOf）：停用包的引用影响判定用
	// （批次四百六十八）——注册表就是装载结果的事实，比解析包目录可靠。
	chainsSvc.SetPackOf(func(slug string) string {
		snap := snapStore.Load()
		if snap == nil || snap.Reg == nil {
			return ""
		}
		return snap.Reg.PackOf(slug)
	})
	chainsSvc.SetLog(log)
	// mergeReg 链顶派发边合并（**逐条容错**）：模板引用了已下线/已停用包的专家等异常时，
	// **只跳过那一条链顶**并显式告警，其余链照常拿到派发边。
	//
	// ⭐ 2026-10-30 实弹修正（此前是「一坏全塌」）：合并原先走严格版 WithExtraDefs，
	// 而 `NewRegistry` 的悬空 allow 校验是**全表级**的 ⇒ 一条链顶引用了未注册专家
	// （本例：chain-starter 包被管理员停用 ⇒ 其专家 imports/starter-analyst 不注册
	// ⇒ workflow/custom/host-patrol 的合成链顶 allow 边悬空）⇒ 整个注册表构建失败
	// ⇒ 本函数 fail-open 回落基座 ⇒ **一条链顶 def 都没进 Guard** ⇒
	// **所有**自定义链的 agent 节点派发全被拒（reason=not_allowed），
	// 症状是每条链第 2 步都「派发被拒绝」——故障域从「一条坏链」放大成「全体自定义链」。
	//
	// 现在：坏 def 跳过自己（该链运行期仍被 Guard 拒 = 如实反馈它引用了不存在的专家），
	// 别的链不受牵连；且跳过项**显式告警**（此前是静默塌陷，没人知道哪条链坏了）。
	mergeReg := func(base *agents.Registry) *agents.Registry {
		merged, skipped := base.WithExtraDefsLenient(chainsSvc.ChainTopDefs(rootCtx))
		for _, s := range skipped {
			log.Warnf("自定义链 %s 未并入派发边：%s（该链运行期将被 Guard 拒绝并降级留痕；其余链不受影响）", s.Slug, s.Reason)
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
	settingsSvc.SetAudit(auditSvc)
	models, err := settingsSvc.BuildRouter(rootCtx)
	if err != nil {
		return ekiterrors.Wrap(err, "模型链装配失败")
	}
	settingsSvc.AttachRouter(models)
	// LLM 单模型并发闸「未设限」的启动显性化（生产就绪阻塞项 Top10 #10）：
	// llm.call_concurrency 缺省 0 = **不限**——扇出高峰（故障链 4 路并行 / 巡检多域 /
	// 并行链分支）会直打上游端点，批次二百二十九已实证（阿里 token plan 突发 429）。
	//
	// 为什么是 WARN 而不是改缺省值：限流档是**运维决策**（取决于上游配额与本机扇出量），
	// 擅自改缺省等于替用户拍板；且仓库跟踪的配置里 8/9 份带 llm 段的已显式设了 3，
	// 说明「设限」是本仓的既成实践——**缺的是「漏配时没人知道」这件事，不是缺省值本身**。
	// 故不静默：把它从「看不见的无限」变成「启动即知」，
	// 与 llm.aux_hourly_calls=0 的显性化范式同款。
	if cfg.LLMCallConcurrencyUnlimited() {
		log.Warnf("LLM 单模型并发闸未设限（llm.call_concurrency 未配或显式 0）：扇出高峰会直打上游端点" +
			"（批次二百二十九实测：阿里 token plan 突发 429）——建议按模型设限（如 3）")
	}
	// 自然语言创建接线（批次一百七十九）：工作流 NL 草稿与名册同快照源——LLM 不知道
	// 平台专家名册，缺名册必编 slug 且 ValidateSpec 必炸。
	chainsSvc.SetNlLLM(models)
	chainsSvc.SetNlRoster(func() []string {
		// 只喂叶子领域专家（engine/workflow 前缀=引擎编排面禁入链步骤，ValidateSpec 同口径
		// 会拒——生产实弹：LLM 见名册含 workflow/heal-plan 即选用，全量名册必产废稿）。
		lines := make([]string, 0, 64)
		for _, slug := range snapStore.Load().Reg.Slugs() {
			if strings.HasPrefix(slug, "workflow/") || strings.HasPrefix(slug, "engine/") {
				continue
			}
			if def, ok := snapStore.Load().Reg.Get(slug); ok {
				lines = append(lines, slug+" — "+def.Name)
			}
		}
		return lines
	})

	// 一句话创建资产接线（批次四百六十三）：四类资产（skill/expert/pack/chain）统一草稿口。
	// 名册缝与链侧同源（snapStore.Load()）——LLM 不知道平台有哪些包，缺名册必编名且落盘必炸。
	assetSvc := service.NewAssetSvc(cfg.Experts.Dir)
	assetSvc.SetNlLLM(models)
	assetSvc.SetNlPacks(func() []string {
		snap := snapStore.Load()
		if snap == nil {
			return nil
		}
		names := make([]string, 0, len(snap.Metas))
		for _, m := range snap.Metas {
			names = append(names, m.Name)
		}
		return names
	})
	// 路由关键词占用表：跨包同优先级重复在**加载期是整包加载失败**⇒平台起不来，
	// 草稿期必须提前避开（判据单源在加载期 registerRouteKeyword，此处只提供可查视图）。
	assetSvc.SetNlRoutes(func() map[string]agents.RouteOwner {
		snap := snapStore.Load()
		if snap == nil {
			return nil
		}
		return agents.RouteKeywordOwners(snap.Table)
	})
	// 合法 route_group 清单（读运行时 _shared/agents.yaml）——非法值在加载期是
	// **整包加载失败**⇒平台起不来，草稿期就得说清合法值（cfg.Experts.Dir 已含
	// BQ_EXPERTS_DIR 环境覆盖 ⇒ 沙箱/e2e 下读到的是沙箱那一份）。
	assetSvc.SetNlGroups(func() []string {
		return agents.RouteGroups(cfg.Experts.Dir)
	})
	// 链侧转调：工作流链已有 nl-draft + 自修 + 校验 + 查重全套，不重造。
	assetSvc.SetChainDraft(func(ctx context.Context, text string) (string, []string, string, error) {
		d, err := chainsSvc.NlDraft(ctx, text)
		if err != nil {
			return "", nil, "", err
		}
		return d.SpecYAML, d.Issues, d.Message, nil
	})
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
		cfg.Approval.Secret, softRefs, cfg.MCP.WorkspaceArchiveDir)
	if err != nil {
		return err
	}
	mcpState.pool.Store(pool)

	// bus 只做进程内实时扇出（SSE/NATS/指标）；事件持久化在发布点同步落库（scheduler.pub /
	// service.publishEvent），SSE after 游标即 bq_event 自增 ID 单调空间——不再需要启动播种。
	bus := eventbus.New()
	hub := eventbus.NewHub() // 按会话键控分发（SSE 单路桥接；跨副本由 event-tail 补灌）
	chainsSvc.SetBus(bus)

	// OAuth 授权单管理（批次五十六 C）：required/authorized 两事件入系统事件流。
	oauthMgr := mcpclient.NewOAuthManager(func(typ string, payload map[string]any) {
		service.EmitSystemEvent(rootCtx, db, bus, typ, "info", payload)
	})

	// 池 OnError 接线（boot 与治理热换面共用同一闭包——换面后新池必须重接，否则建连
	// 失败重回池内静默）。wirePoolOnError
	wirePoolOnError := func(p *agentkitmcp.Pool) {
		if p == nil {
			return
		}
		// OnError 接线（agentkit v0.9.3 起提供但一直未赋值）：建连失败/列举失败/白名单
		// 全 miss 此前只进池内静默跳过，运维侧完全不可见——统一落 mcp_pool_error 审计。
		p.OnError = func(server string, err error) {
			log.Warnf("MCP server %s 异常: %v", server, err)
			service.EmitSystemEvent(rootCtx, db, bus, eventbus.EventMCPPoolError, "warn",
				map[string]any{"server": server, "error": err.Error()})
		}
	}
	wirePoolOnError(mcpState.pool.Load())

	// 凭证 API 服务层（pool 已定型，测试走其连接）；spawn 装载留痕在此补发（spec §9.1）。
	credSvc := service.NewCredentialSvc(db, bus, credReg, credStore, credKey, pool)
	credSvc.SetAudit(auditSvc)
	// 用户自带 LLM 端点（批次二百五十七，spec dialog-zcode-alignment §6 挂账清偿）：
	// llm_api 凭证=一组自带端点，会话选模值 "cred:<实例名>" 执行期经解析缝现场装链
	// （BYOCache 键含更新位点+字段摘要——轮换密钥重装；使用作用域 CredentialUsageAllowed
	// 单源、出站守卫复核在缝内）。engine 不 import credentials——解析闭包在组合根。
	byoCache := llm.NewBYOCache(cfg.LLM)
	byoResolver := func(ctx context.Context, credName, sessionID string) (runner.BYOSpec, error) {
		t, err := credSvc.ResolveLLMCredential(ctx, credName, sessionID)
		if err != nil {
			return runner.BYOSpec{}, err
		}
		return runner.BYOSpec{Key: t.Key, Spec: t.Spec}, nil
	}
	// 凭证连通性测试走活池（批次一百八十七：治理激活新 server 后测试立即可用，不用等重启）
	credSvc.SetPoolProvider(mcpState.pool.Load)
	// 凭证 OAuth2 授权流引擎（批次一百九十七 R8）：实例键（MCP 面授权 server，本面
	// 授权凭证实例）；回调 URI=Notify.BaseURL 固定端点（MCP callback 同款匿名+state 对账）。
	oauthFlow := credentials.NewFlow()
	credSvc.SetOAuthFlow(oauthFlow)
	credSvc.SetOAuthRedirect(func() string {
		return strings.TrimSuffix(cfg.Notify.BaseURL, "/") + "/api/v1/credentials/oauth/callback"
	})
	credSvc.SetStager(credStager)
	credSvc.SetWarn(func(format string, args ...any) { log.Errorf(format, args...) })
	// 自然语言配置凭证（批次一百八十三）：名册即注册表 live 视图（credSvc 自持），
	// 只需 LLM 路由——包分发热装的新类型自动进名册，NL 面零改动。
	credSvc.SetNlLLM(models)
	for name, refs := range stagedRefs {
		credSvc.EmitStaged(name, refs, stagedOut[name], "system", "boot")
	}
	scriptValidate, err := enginetools.NewScriptValidate()
	if err != nil {
		return ekiterrors.Wrap(err, "script_validate 装配失败")
	}
	// 平台内置工具注册表（批次五十三续：授予驱动——agent.yaml `tools: [{server: platform,
	// allow: [...]}]` 按名解析；键=工具注册名）。按 slug 的 legacy 注入通道已删
	//（2026-10-07 兼容清扫）：内置工具唯一来源=platform 授予，未声明的专家不可见。
	builtinRegistry := map[string]tool.BaseTool{"script_validate": scriptValidate}

	// 知识检索（rag.backend 选型/回退语义/重扫飞轮接线见 run_knowledge.go）。
	// sessionTeam 闭包（批次二百三十九团队分片）：工具执行 ctx 只带会话身份，团队归属
	// 由组合根查 bq_session.team_id（与 memoryRecall 同模式，engine 不感知团队）。
	kbp := setupKnowledgeBackend(cfg, log, func(ctx context.Context, sessionID string) string {
		if sess, err := repo.GetSession(ctx, db, sessionID); err == nil {
			return sess.TeamID
		}
		return ""
	})
	kb := kbp.KB
	registerKnowledgeTool(kb, builtinRegistry)
	kbRescanFn := kbp.Rescan
	kbIndexFilesFn := kbp.IndexFiles // nil=local（走 Rescan 全量重建）；注释契约见 background.go rescan 闭包
	// P5 概念类兜底检索（SearXNG；装配见 run_knowledge.go，须在 buildRunner 之前）。
	websearchSvc := setupWebSearch(cfg, log, builtinRegistry)
	// 分层记忆平面（批次八十，对标 Octop octop-memory）：管理/召回/蒸馏同一服务；
	// memory_search 平台工具无条件注册（库空时返回未检索到，不构成噪音面），授予面
	// 由 seed 声明控制哪些专家可见。
	memorySvc := service.NewMemorySvc(db, models)
	if kbp.Embedder != nil {
		memorySvc.SetEmbedder(kbp.Embedder) // 记忆语义检索（批次一百九十五 R1；rag.embedding 第三主）
	}
	// 蒸馏族辅助 LLM 调用预算闸（批次二百八十三，octop-harness 1.0.2 反面教训）：
	// 记忆蒸馏/画像重生成/runbook 提炼按 slug 独立每小时滑窗，打满即跳过（fail-
	// soft）。串行锁只防并发不防总量——会话风暴/恢复环重放会烧掉主对话配额。
	// 显式关闭（llm.aux_hourly_calls=0）启动 WARN 显性化。
	auxBudget := llm.NewAuxBudget(cfg.LLMAuxHourlyCalls())
	if auxBudget == nil {
		log.Warnf("LLM 辅助调用预算闸已显式关闭（llm.aux_hourly_calls=0）：蒸馏族调用仅受串行锁与单次超时约束")
	}
	memorySvc.SetAuxBudget(auxBudget)
	builtinRegistry["memory_search"] = memorySvc.SearchTool()
	// 会话标题自动生成（批次二百九十七，dsh session-title provider 对标）：成功终稿后
	// 异步起 ≤20 字标题（只覆盖创建时自动形态，用户改名/fork 不碰）；辅助调用预算闸
	// 与蒸馏族共享（批次二百八十三同池）。
	titleSvc := service.NewTitleSvc(db, models)
	titleSvc.SetAuxBudget(auxBudget)
	// http_query 只读查询工具（批次一百八十六消费轴）：凭证平面配置完的 HTTP 服务立即可
	// 被对话使用——专家拿实例名查 API，不再每系统一个专属 server（datasources 六源硬编码
	// 的泛化面）。凭证解密/类型判定/鉴权装配闭包在组合根（engine 不依赖 credentials——
	// policy 红线）；目标 URL 钉死实例 base_url（工具只能追加 path=变不成开放代理）；
	// 出站守卫 = egress.UserDriven（**公网only**）：本面目标 URL 出自用户填的
	// base_url 字段且响应体原样回灌模型，故私网与回环都拒（云元数据恒拒由上游保证）。
	// 与凭证连通性测试**不同面**（那个是盲探测、私网自建是正当目的，用
	// egress.PrivateNoLoopback）——此前两者混用 egress.Probe，是口径漂移的根源。
	// 授予面：seed experts/_shared/generalist.yaml（server: platform allow: [http_query]）。
	// 凭证使用面闸（批次二百四十一，评估拍板 P1）：http_query 是 LLM 可点名实例的
	// 入口——team 档须会话挂同队、user 档须会话创建者本人（判定单源
	// service.CredentialUsageAllowed）；global 恒放行=存量实例零感知。staging 进程级
	// 装配无身份维度不设闸（models.go 契约注释同语义——静态引用面由入口资产团队守卫
	// 间接约束）。会话身份取工具执行 ctx 的 RequestMeta（与 teamScopeKB 同通道）。
	credUsageGate := func(ctx context.Context, row *model.Credential) error {
		if row.Scope == "" || row.Scope == model.CredentialScopeGlobal {
			return nil
		}
		sid := ""
		if meta := mcpclient.RequestMetaFromCtx(ctx); meta != nil {
			sid, _ = meta[mcpclient.MetaSessionID].(string)
		}
		if sid == "" {
			return ekiterrors.Newf("凭证实例 %q 为 %s 作用域，仅限会话上下文使用", row.Name, row.Scope)
		}
		sess, err := repo.GetSession(ctx, db, sid)
		if err != nil {
			return ekiterrors.Newf("凭证实例 %q 作用域校验失败（会话不可读）", row.Name)
		}
		if !service.CredentialUsageAllowed(row.Scope, row.TeamID, row.Creator, sess.TeamID, sess.Creator) {
			return ekiterrors.Newf("凭证实例 %q 为 %s 作用域，本会话无权使用（team 档限挂同队会话，user 档限属主会话）", row.Name, row.Scope)
		}
		return nil
	}
	httpQueryTool, err := enginetools.NewHTTPQuery(
		func(ctx context.Context, instance string) (enginetools.HTTPQueryTarget, error) {
			row, err := credStore.Get(ctx, instance)
			if err != nil || !row.Enabled {
				return enginetools.HTTPQueryTarget{}, ekiterrors.Newf("凭证实例 %q 不存在或未启用", instance)
			}
			if gerr := credUsageGate(ctx, row); gerr != nil {
				return enginetools.HTTPQueryTarget{}, gerr
			}
			t, ok := credReg.Get(row.Type)
			if !ok {
				return enginetools.HTTPQueryTarget{}, ekiterrors.Newf("凭证 %s 的类型 %q 未注册", instance, row.Type)
			}
			fields, err := credStore.DecryptFields(ctx, row)
			if err != nil {
				return enginetools.HTTPQueryTarget{}, ekiterrors.Wrapf(err, "凭证 %s 解密失败", instance)
			}
			base := strings.TrimSpace(fields["base_url"])
			if base == "" {
				return enginetools.HTTPQueryTarget{}, ekiterrors.Newf("凭证 %s（%s）未配置 base_url 字段，不能作 HTTP 查询源", instance, row.Type)
			}
			target := enginetools.HTTPQueryTarget{Label: instance, BaseURL: base}
			switch row.Type {
			case "http_api":
				switch fields["auth_type"] {
				case "bearer":
					target.Auth = func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+fields["token"]) }
				case "basic":
					target.Auth = func(r *http.Request) { r.SetBasicAuth(fields["username"], fields["token"]) }
				case "header":
					name := strings.TrimSpace(fields["header_name"])
					if name == "" {
						name = "PRIVATE-TOKEN"
					}
					target.Auth = func(r *http.Request) { r.Header.Set(name, fields["token"]) }
				default:
					// none=匿名即正确形态；query=参数名无约定，明拒（提示改 header 形态）。
					if fields["auth_type"] == "query" {
						return enginetools.HTTPQueryTarget{}, ekiterrors.Newf("凭证 %s 为 query 认证形态，http_query 暂不支持（请改用 header 形态录入）", instance)
					}
				}
			case "oauth2":
				// OAuth2 类型（批次一百九十七 R8）：bearer access_token（授权流回填字段；
				// 过期由刷新 sweep 续期，401 语义由响应体如实回传提示重授权）。
				target.Auth = func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+fields["access_token"]) }
			default:
				// 包分发/领域类型声明式鉴权（批次二百零五）：def query_auth 声明怎么带
				// 凭证（gitlab=PRIVATE-TOKEN 头、jira=basic…）——此前此类一律匿名，
				// membership 空表+401 混报的实弹根因。
				if qa := t.Spec.QueryAuth; qa != nil {
					target.Auth = qa.Compose(fields)
				}
			}
			// 无 query_auth 且非泛型的类型（rag 等含 base_url 字段）：匿名 GET，401 语义由响应体如实回传。
			return target, nil
		},
		// 出站守卫面 = **用户可写目标**（base_url 出自用户填的凭证字段）⇒
		// 公网only：私网与回环都拒（响应体原样回灌模型，回环/私网可读即等于
		// 把平台变成任意登录者的内网读取器）。
		// ⚠️ 口径漂移教训：本行此前写的是 egress.Probe（放行私网+回环），
		// 而同文件注释却写「拒回环」——注释与接线分叉，评测据此差点误判。
		egress.UserDriven,
	)
	if err != nil {
		return ekiterrors.Wrap(err, "http_query 装配失败")
	}
	builtinRegistry["http_query"] = httpQueryTool
	// 召回闭包：runner assemble 经此取档案正文（engine 不依赖 repo；组合根注入）。
	// 批次一百一十五团队分层：按会话 team 召回 global+本队 两层（sessionID 泛型参数，
	// engine 不感知团队语义；会话行查不到/未挂团=仅 global）。
	// 批次二百二十：画像摘要随段注入——同段共享 memoryRecallHeader 防回声标记与
	// memory_recalled 观测回调，runner/蒸馏器零触碰；无画像时零噪声。
	memoryRecall := func(sessionID, host, cluster string) string {
		teamID := ""
		if sess, err := repo.GetSession(context.Background(), db, sessionID); err == nil {
			teamID = sess.TeamID
		}
		// 事实卡 + 患者画像摘要，整段由 service 裹成数据区（记忆是不可信内容，
		// 裸注入等于把控制权交给记忆里的一行字——见 service.MemoryBlock）。
		return memorySvc.MemoryBlock(context.Background(), host, cluster, teamID)
	}

	// @ 引用标记检索渲染面（M1b-2，service issue #17）：三检索面=平台技能库+知识
	// 检索+会话附件（目录与 attSvc 配置同源）。nil 检索面在适配器内逐类型降级占位；
	// 附件目录随 cfg 注入防两处配置漂移。
	mentionSvc := mention.New(db, skillLib, kb, cfg.Attachments.Dir)

	// 操作审计门（spec 2026-09-14-policy-modes-audit-gate-design）：策略外置 experts/_shared/
	// operation_policy.yaml（seed 首启落盘；缺文件=内置基座），阈值 clamp 只降不升；
	// 解析失败 fail-fast——宁拒不启动不带错跑。
	auditPolicy, err := policy.LoadOverrides(os.DirFS(cfg.Experts.Dir), "_shared/operation_policy.yaml")
	if err != nil {
		return ekiterrors.Wrap(err, "操作审计门策略加载失败")
	}
	var auditArbiter policy.Arbiter // 灰区仲裁插件（可选）：v1 仅契约+fail-safe，LLM 适配器随首个真实灰区需求接线
	if cfg.Approval.LLMArbiter.Enabled {
		log.Warnf("approval.llm_arbiter.enabled=true 但仲裁适配器未接线（v1）：灰区规则将 fail-safe 升人审")
	}
	policyGate := policy.NewGate(auditPolicy, auditArbiter)
	log.Infof("操作审计门已装配: auto_max_risk=%d full_max_risk=%d rules=%d default_mode=%s",
		auditPolicy.AutoMaxRisk, auditPolicy.FullMaxRisk, len(auditPolicy.Rules), cfg.Approval.DefaultMode)
	// 路由角色阻塞等待闸（方案 §5.4）：**行为面默认开启**，故激活时必须留一行账
	// （AGENTS.md「配置齐即激活须显性化」）——否则「为什么我的 sleep 被拒了」只能靠读源码。
	log.Infof("路由角色阻塞等待闸已装配: 路由角色=%s；阈值 sleep≥1s / timeout>30s / wait>5s（工具层拒绝，专家角色不受限）",
		strings.Join(agents.RoutingSlugList(), "、"))

	// 工具面审计留痕回调（采集面逐次 operation_audited；spec §5 插点二）。sched 前置声明、
	// 闭包捕获变量——audit 事件仅在派发期触发，届时 sched 必已赋值；boot 与 reload-rebuild
	// 走同一条 buildRunner 链（批次二十七去双链）。
	var sched *scheduler.Scheduler
	auditEmit := func(req runner.RunRequest, toolName string, dec policy.Decision) {
		sched.PublishOperationAudited(req.SessionID, req.CaseID, req.StepID, toolName, dec, policy.Normalize(req.PolicyMode))
	}
	// 路由角色阻塞等待闸留痕（方案 §5.4）：闸在**工具层**拒绝 sleep / 长超时，拒绝本身
	// 以文本观察回给模型（可当场自纠），此事件是给人看的观测面。sched 前置声明、闭包
	// 捕获——拒绝只发生在派发期，届时 sched 必已赋值（与 auditEmit 同纪律）。
	noWaitEmit := func(req runner.RunRequest, toolName, kind, param, value string) {
		ev := events.NoWaitBlocked(req.AgentSlug, toolName, kind, param, value)
		var stepID *uint64
		if req.StepID > 0 {
			s := req.StepID
			stepID = &s
		}
		sched.Publish(req.SessionID, req.CaseID, stepID, ev.Type, ev.Level, ev.Payload)
	}
	// 会话任务清单跨副本后端（批次四十九）：多副本认领模型下轮次可能落在任一副本，
	// todo 单行落库让任一副本的认领轮读到同一份计划；单副本保留进程内实现。
	// （曾因适配器签名与接口不符 + `_ = todoStore` 掩盖，装配实际从未生效。）
	var todoStore runner.TodoStore
	if cfg.Mode == "cluster" {
		todoStore = newDBTodoStore(db)
		log.Infof("跨副本任务清单后端已启用（cluster 模式，单行落库共享）")
	}
	// Trace 读模型投影器（批713，runtime v0.9.0 trace 包）：进程级单例——
	// boot 与 reload 重建的 Runner 共用同一实例（八问按会话聚合跨重建存续）；
	// 纯内存读模型不落库，进程退出即失（长期留存宿主自行落库，本层不越权）。
	traceC := trace.NewCollector()
	// 持久会话引擎（批714，runtimeface.Engine）：进程级单例——boot 与 reload
	// 重建的 Runner 共用（sessions/binds 登记表跨重建存续；快照/事件落 engine
	// 库）。装配失败上抛（loop 路径少持久面不静默）；nil=零注入（惰性内存
	// 兼容形态）。
	eng, engErr := newEngineSessions(cfg, db, log)
	if engErr != nil {
		return engErr
	}
	// 用量出口（2026-12-21 单源化）：组合根把它挂给 llm.NewUsageHandler（eino callbacks
	// 唯一记账源）；runner 侧 UsageSink 的 loop 映射器见 ctx 标记（llm.WithCallbacksUsage）
	// 即静默，不再与 callbacks 双计（实弹 3 次调用 6 条 llm_usage 的修复）。
	// sched 前置声明、闭包捕获——PublishUsage 仅在派发期触发，届时必已赋值。
	usageSink := func(rec llm.UsageRecord) {
		log.Infof("llm usage: model=%s stage=%s prompt=%d completion=%d",
			rec.Model, rec.Agent, rec.PromptTokens, rec.CompletionTokens)
		metrics.ObserveLLM(rec.Model, rec.Agent, rec.PromptTokens, rec.CompletionTokens) // E2: tokens 指标（单案例成本可核算）
		sched.PublishUsage(rec)
	}
	// spawn 生命周期事件出口（批次二百四十一 R4 笼子四）：dispatch_agent/dispatch_explore
	// 子任务起止经调度器 Publish 单源（脱敏→落库拿自增 ID 作 SSE 游标→广播+Hub 直投）。
	// sched 前置声明、闭包捕获——派发期才触发届时必已赋值（与 auditEmit/usageSink 同纪律）。
	spawnSink := func(sessionID string, stepID *uint64, typ, level string, payload map[string]any) {
		sched.Publish(sessionID, "", stepID, typ, level, payload)
	}
	// 注入样采留痕（批三百一十六）：命中样本（构式序号+上下文片段）落 WARN 日志
	// 供回灌评审——只计数不留样=词表演进无源；片段是潜在敌意文本，日志即评审面。
	runner.OnInjectionSample = func(server, tool string, pattern int, snippet string) {
		log.Warnf("[注入样采] server=%s tool=%s pattern=%d snippet=%q", server, tool, pattern, snippet)
	}
	// LLM 调用级重试留痕（批三百零七，挂账清偿轮）：429 退避重试此前在 RetryModel 内
	// 静默——attempt_retried 只覆盖协议级，排障误读为模型重复劳动。归因从 ctx 读
	//（Attribution），旁路调用无归因静默不发。
	llm.OnRetryAttempt = func(a llm.Attribution, attempt int, lastErr error) {
		if a.SessionID == "" {
			return
		}
		sched.Publish(a.SessionID, a.CaseID, a.StepID, "attempt_retried", "warn", map[string]any{
			"agent": a.Agent, "model": a.Model, "level": "model_call",
			"attempt": attempt, "error": lastErr.Error(),
		})
	}
	rnr := withEffectGate(withInvocationJournal(withSpawnQuota(buildRunner(reg, pool, models, skillLib, nil, cfg, builtinRegistry, builtinURLServers(effectiveMCP), policyGate, auditEmit, todoStore, memoryRecall, noWaitEmit), db, cfg, log), db), db)
	// 观测面 + 注入/持久面尾链（批719 4 组装配）。
	rnr.WithObservability(runner.ObservabilityOptions{
		UsageSink:      usageSink, // 兼容装配面：callbacks 在场时 loop 映射器静默（单源=callbacks）
		SpawnSink:      spawnSink, // spawn 生命周期事件面（批次二百四十一）
		TraceCollector: traceC,    // Trace 读模型投影（批713；单例跨 boot/reload 共享）
	}).WithPersistence(runner.PersistenceOptions{
		BYOResolver: byoResolver, // 自带端点执行期装配（批次二百五十七）
		BYOCache:    byoCache,
		BYOWarn:     log.Warnf,
		Engine:      eng, // 持久会话引擎（批714；单例跨 boot/reload 共享）
	})

	intent, err := buildIntentRouter(rootCtx, models, mergeTable(reg.Routing()), snap.Plug, cfg, log)
	if err != nil {
		return err
	}

	// NATS 事件外发（可选；重连语义见 run_services.go connectNATS）。
	nc, err := connectNATS(cfg, app, log)
	if err != nil {
		return err
	}

	// 通知器+审批（装配见 run_services.go setupNotifyApprovals）。
	notify, approvals := setupNotifyApprovals(cfg, db, bus, log)
	// 统一副作用队列（方案 §4.2，批次五百二十八）：终态报告卡先落库再执行。
	effectsQ := setupEffects(db, bus, notify, log)
	diagSvc.SetEffects(effectsQ)
	approvals.SetAudit(auditSvc)
	// ── 集群装配（worker 拉起语义：副本写库，leader 轮询认领编排）──
	instanceID := cfg.Cluster.InstanceID
	if instanceID == "" {
		instanceID, _ = os.Hostname()
	}
	if err := checkInsecureSecrets(cfg, log); err != nil {
		return err
	}
	warnMemoryHint(cfg, log)
	warnEvalAuto(cfg, log)
	pricing := buildPricing(cfg)       // 定价表：llm_usage 计价并累加会话 cost_usd（run_services.go）
	judgeFlows := buildJudgeFlows(cfg) // 结论合议层按流开关集合门（run_services.go）
	// 会话附件面（批次八十三；conf 翻译见 run_services.go newAttachmentSvc）。
	attSvc := newAttachmentSvc(cfg, db)

	// 用户资产作用域（批次六百二十六）：按用户启停插件（包/专家/MCP/技能）。
	// 解析缝在调度器与 runner：每轮按 Session.Creator 读一次 DB（多副本天然一致）。
	// 包目录/MCP 有效视图 provider 在插件与 MCP 装配之后回填（下方）。
	assetScopes := service.NewAssetScopeSvc(db, &snapStore)
	assetScopes.SetAudit(auditSvc)

	sched = scheduler.New(scheduler.Deps{
		DB: db, Reg: reg, Guard: grd, Runner: rnr, Bus: bus, Hub: hub, Intent: intent, Gate: approvals, Pool: pool,
		Mentions:    mentionSvc,
		Attachments: attSvc,
		PolicyGate:  policyGate,
		// 用户可用面解析缝（批次六百二十六）：解析失败 fail-open（WARN）——偏好存储
		// 抖动不得掐死会话；本能力是测试隔离面，安全边界仍由全局开关 + RBAC 守。
		AssetScopeFor: func(ctx context.Context, creator string) *agents.AssetScope {
			sc, err := assetScopes.Resolve(ctx, creator)
			if err != nil {
				log.Warnf("用户可用面解析失败（按全可用继续）: user=%s err=%v", creator, err)
				return nil
			}
			return sc
		},
		CuratedOnly: cfg.Approval.CuratedOnly, // 编目强制门（批次九十四）：仅编目处方可执行
		// 选模悬空探针（批次二百五十二）：档案在册性=路由器快照；回落的缺省链模型名
		// 随 model_fallback 事件上报（空 slug=缺省链口径与 ModelName 单源一致）。
		ModelProbe: func(p string) (bool, string) {
			if strings.HasPrefix(p, llm.CredProfilePrefix) {
				return credSvc.LLMCredentialExists(context.Background(), strings.TrimPrefix(p, llm.CredProfilePrefix)), models.ModelName("")
			}
			return models.HasProfile(p), models.ModelName("")
		},
		// 记忆先读路由提示面（批次一百六十一，conf intent.memory_hint）：缺省关；开启
		// 时上方 warnMemoryHint 已提示——经验接管属非标准分诊，上线后盯 intent_memory_hint 指标。
		MemoryHint:            cfg.Intent.MemoryHint.Enabled,
		MemoryHintMinSessions: cfg.Intent.MemoryHint.MinSessions,
		Search:                websearchSvc, Plug: snap.Plug,
		// 凭证类型名册缝（批次一百八十六接入引导卡）：注册表 live 投影，包分发热装自动进名册。
		CredentialTypes: func() []scheduler.CredentialTypeMeta {
			out := make([]scheduler.CredentialTypeMeta, 0, 16)
			for _, t := range credReg.List() {
				out = append(out, scheduler.CredentialTypeMeta{Name: t.Metadata.Name, Title: t.Metadata.Title, Category: t.Category()})
			}
			return out
		},
		Chains:             agents.MergeChainDefs(snap.Chains, chainsSvc.EnabledChainDefs(rootCtx)), // 包链+启用自定义链（包链优先）
		ChainNotify:        notify.ChainNotify,                                                      // 链 notify 节点推送缝
		ChainAllowExecute:  cfg.Chain.AllowExecute,                                                  // 链内 execute 节点总闸（缺省关，spec §14）
		ChainMaxGraphNodes: cfg.Chain.MaxGraphNodes,                                                 // 图模型节点预算（0=缺省 64，spec 2026-10-22 §5.6）
		ChainMaxGraphDepth: cfg.Chain.MaxGraphDepth,                                                 // 图模型层数预算（0=缺省 16）
		ChainWFEngine:      cfg.Chain.WFEngine,                                                      // 只读巡检链引擎路由（M1：""/off|readonly，缺省 off）
		ChainWFStore:       cfg.Chain.WFStore,                                                       // 只读链 wf 快照存储（M1 深水区：""/memory|mysql，缺省 memory）
		Log:                log, InstanceID: instanceID, Pricing: pricing, IntentModel: models.ModelName("intent"),
		StepTimeout:                time.Duration(cfg.Scheduler.StepTimeout),
		StepTimeoutOverrides:       schedulerStepTimeoutOverrides(cfg.Scheduler.StepTimeoutOverrides),
		RecoverStall:               time.Duration(cfg.Cluster.RecoverStall),
		RecoverDeadOwner:           time.Duration(cfg.Cluster.RecoverDeadOwner),
		RecoverBootGrace:           time.Duration(cfg.Cluster.RecoverBootGrace), // 批次二百八十四启动孤儿对账（负=关）
		LeaseTTL:                   time.Duration(cfg.Cluster.LeaseTTL),         // 批次一百三十三实例心跳租约（0=缺省 60s，负=关）
		SessionTimeout:             time.Duration(cfg.Scheduler.SessionTimeout),
		MaxAutoContinues:           budgetConf(cfg.Scheduler.MaxAutoContinues), // P1-4 续跑预算（nil=缺省 5；显式 0=禁用→-1 哨兵）
		SessionTokenBudget:         cfg.Scheduler.SessionTokenBudget,           // P1-4 token 预算（0=不限）
		TurnTokenBudget:            cfg.Scheduler.TurnTokenBudget,              // 单轮 token 预算（0=不限；轮内早停）
		TurnTokenBudgetByChain:     cfg.Scheduler.TurnTokenBudgetByChain,       // 按链覆盖单轮预算（精确 slug；M2 长链分档，<=0 回落全局）
		FailoverSameDomain:         cfg.Scheduler.FailoverSameDomain,           // 改派策略全局旋钮（专家调度设计阶段一）
		FailoverCrossDomain:        cfg.Scheduler.FailoverCrossDomain,
		SupervisorEnabled:          cfg.Scheduler.SupervisorEnabled,                      // Supervisor-lite 总门（缺省关）
		SupervisorModel:            intentModel(models),                                  // 调度员决策模型（复用意图面同款档）
		SharedWallClock:            cfg.Scheduler.ContinuationWallClock == "shared",      // P1-4 续跑墙钟模式
		RetryQueuedOnFailure:       cfg.Scheduler.RetryQueuedOnFailure,                   // P1-2 失败路径排队自动重试（缺省关）
		CompactThresholdTokens:     cfg.Scheduler.CompactThresholdTokens,                 // 批次三十六跨轮压缩压力阈值（0=缺省 2200，负=关）
		RequestSnapshot:            cfg.Scheduler.RequestSnapshot,                        // 批次二百八十六模型可见请求存档（缺省关=显式开关）
		ContextWindowTokens:        cfg.Scheduler.ContextWindowTokens,                    // 批次二百八十七请求压力计窗口口径（0=缺省 128K，负=压力面关）
		DrainTimeout:               cfg.Scheduler.DrainTimeout.Std(),                     // 批次二百九十四轮次排水预算（0=缺省 60s，负=关）
		ResumeInterrupted:          cfg.Cluster.ResumeInterrupted,                        // 批695 中断自动续跑（缺省关=存量 deny-by-default）
		OTelCaptureContent:         cfg.OTel.CaptureContentOn(),                          // 批次五百九十三观测面正文采集（缺省关=trace 只有元数据）
		OTelContentMaxChars:        cfg.OTel.ContentCapChars(),                           // 单条正文上限（rune；≤0 已在 conf 归一到 4000）
		AnalyzerFirst:              cfg.Patrol.AnalyzerFirst,                             // A1 巡检分析器灰度门
		GeneralistIterativeExplore: cfg.Generalist.IterativeExplore,                      // GE2 迭代勘探开关（缺省关=一次性三棱镜）
		GeneralistMaxExploreRounds: cfg.Generalist.MaxExploreRounds,                      // 续轮上限（≤0 缺省 2，钳 ≤3）
		GuardChecksumAbort:         cfg.IdentityGuard.OnChecksumMismatch == "abort_step", // 身份守卫分级策略（checksum 违规整环收敛）
		JudgeEnabled:               cfg.VerdictJudge.JudgeOn(),
		JudgeFlows:                 judgeFlows,
		JudgeMaxArtifacts:          cfg.VerdictJudge.MaxArtifacts,
	})
	// dispatch_explore 受限并行勘探工具（批次一百九十二 R4/B2 一期）：授予
	// platform/generalist（seed），执行缝取 sched 现役 Runner——Resync 热替换后
	// 勘探永远走新 Runner（不捕获 boot 实例）。笼子（≤3 路/只读成员/深度 1/预算）
	// 在 Runner.DispatchExplore 代码钉死；engine 不感知会话语义，session 由工具面
	// 从请求 ctx 读取。
	{
		exploreTool, terr := enginetools.NewDispatchExplore(func(ctx context.Context, sessionID, host, cluster string, aspects []string) (string, error) {
			rn := sched.Deps().Runner
			if rn == nil {
				return "", ekiterrors.New("引擎未就绪")
			}
			return rn.DispatchExplore(ctx, sessionID, host, cluster, aspects)
		})
		if terr != nil {
			return ekiterrors.Wrap(terr, "dispatch_explore 装配失败")
		}
		builtinRegistry["dispatch_explore"] = exploreTool
	}
	// dispatch_agent 拓扑内通用化 spawn（批次二百零九 R4 二期/GE 二期）：授予 platform/
	// generalist（seed）；笼子（spawnable_by 声明制/深度 1/预算）在 Runner.DispatchAgent
	// 代码钉死，caller 从请求 ctx 的 MetaCaller 读（引擎组装非 LLM 可控）。执行缝同款
	// 现役 Runner 缝——Resync 热替换后派工永远走新 Runner。
	{
		agentTool, aerr := enginetools.NewDispatchAgent(func(ctx context.Context, sessionID, caller, host, cluster, target, instruction string) (string, error) {
			rn := sched.Deps().Runner
			if rn == nil {
				return "", ekiterrors.New("引擎未就绪")
			}
			return rn.DispatchAgent(ctx, sessionID, caller, host, cluster, target, instruction)
		})
		if aerr != nil {
			return ekiterrors.Wrap(aerr, "dispatch_agent 装配失败")
		}
		builtinRegistry["dispatch_agent"] = agentTool
	}
	// ask_user 通用提问卡（批次二百五十一，spec dialog-zcode-alignment §2）：授予对话型
	// 入口（seed generalist/ask-ops 的 platform allow）；挂起=审批闸同管道（scheduler.
	// AskUserBySession），窗口 conf approval.ask_user_timeout（缺省 5m），超窗/拒答按
	// 声明假设继续——提问永不无限烧预算（与 ZCode 无限等待的关键差异）。内置工具不经
	// 审计门装饰（applyGuard 只套身份守卫），confirm 档不会被拦成审批。
	{
		askTool, uerr := enginetools.NewAskUser(func(ctx context.Context, sessionID, question, assumption string, options []string) (string, string, error) {
			return sched.AskUserBySession(ctx, sessionID, question, assumption, options)
		})
		if uerr != nil {
			return ekiterrors.Wrap(uerr, "ask_user 装配失败")
		}
		builtinRegistry["ask_user"] = askTool
	}
	// read_spill 工具输出溢出取回（批次二百八十五，对标 deepseek-harness spill seam 检索
	// 闭环）：budgetTool 超预算落盘的全文此前是模型够不着的本地路径死胡同——本工具按
	// 会话隔离（ctx 归属+定位符单段净化+前缀守卫）分页取回。授予面=agent.yaml platform
	// allow 显式声明（seed _shared generalist/explore + hub os-basics 各专家）；spill 根
	// 目录与 budgetTool 落盘同源（mcp.spill_dir，归一化后恒非空）。只读无副作用不经审计门。
	{
		spillTool, serr := enginetools.NewReadSpill(cfg.MCP.SpillDir)
		if serr != nil {
			return ekiterrors.Wrap(serr, "read_spill 装配失败")
		}
		builtinRegistry["read_spill"] = spillTool
	}
	// run_program 程序化工具编排（批三百零五，PTC P1 试点）：模型写 JS 程序在进程内
	// goja VM 执行，
	// 经 host.<工具名> 绑定调用本环节已授予工具，N 次采集归并成一个小结果回上下文。
	// 三预算闸=conf ptc.*（deadline/调用次数/输出字节）；授予面=agent.yaml allow 显式
	// 声明（P1 试点只授 generalist/explore——只读面零变更风险）。
	{
		progTool, perr := enginetools.NewRunProgram(ptc.Options{
			Timeout:  time.Duration(cfg.PTC.Timeout),
			MaxCalls: cfg.PTC.MaxCalls,
			MaxBytes: cfg.PTC.MaxOutputBytes,
		})
		if perr != nil {
			return ekiterrors.Wrap(perr, "run_program 装配失败")
		}
		builtinRegistry["run_program"] = progTool
	}
	// 链视图探针接线：意图出域层与 classifyFor 直派同语义判定「锚点是链」（包链直派修复件）。
	intent.SetChainProbe(sched.IsChainInView)
	// 追问轮选路的链候选目录（批次一百一十八 F 项）：provider 现取现建——链启停运行时
	// 经 sched.ReloadDeps 生效，IntentRouter 不随链变更重建。
	intent.SetChainCatalog(func() []scheduler.ChainRoute {
		chains := sched.Deps().Chains
		if len(chains) == 0 {
			return nil
		}
		out := make([]scheduler.ChainRoute, 0, len(chains))
		for slug, cd := range chains {
			desc := cd.RouteDesc
			if desc == "" {
				desc = cd.Name + "（诊断链）"
			}
			if len(cd.RouteKeywords) > 0 {
				desc += "\n触发词：" + strings.Join(cd.RouteKeywords, "、")
			}
			out = append(out, scheduler.ChainRoute{Slug: slug, Desc: desc, Priority: cd.RoutePriority})
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Slug < out[j].Slug })
		return out
	})

	// 会话产物面（批次八十六，spec COMPETENCE_UPLIFT_SPEC §5）：登记即发布
	// artifact_registered（时间线产物卡与 SSE 实时刷新同一事件源）。
	artifactSvc := service.NewArtifactSvc(db)
	artifactSvc.SetPublisher(func(sessionID, caseID string, payload map[string]any) {
		sched.Publish(sessionID, caseID, nil, eventbus.EventArtifactRegistered, "info", payload)
	})

	// 治理/定价/超时/意图链热更接线（spec 2026-09-20-console-settings-page；见
	// run_services.go attachSettingsRuntime）。
	attachSettingsRuntime(rootCtx, settingsSvc, approvals, sched, notify, intent, cfg, websearchSvc, log)
	// 定价完备性提示（台账 §4.3 #19 成本完备性）：接线完成后判——此时生效定价
	// 已含 DB 覆盖层（attachSettingsRuntime 内的启动重放），判据面与运行期一致。
	warnLLMPricing(rootCtx, settingsSvc, log)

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
	// 包声明 MCP 汇缝（批次一百八十七）：reload 重扫的新 server 声明进持有者——
	// 装包后治理面即刻可激活，无需重启。
	experts.SetMCPDeclsSink(func(d map[string]agents.MCPDecl) { mcpState.decls.Store(d) })
	experts.SetLineageHub(lineageHub)
	// MCP 治理视图引用前向声明（批次一百八十七）：SetRebuild 装配早于 inventory——
	// 闭包捕获变量本身，setupInventory 后回填，触发时非 nil。
	var inventoryRef *service.InventorySvc
	experts.SetRebuild(func(next *agents.Snapshot) error {
		ngrd := dispatch.NewGuard(mergeReg(next.Reg), cfg.Scheduler.MaxDepth)
		nrnr := withEffectGate(withInvocationJournal(withSpawnQuota(buildRunner(next.Reg, mcpState.pool.Load(), models, next.Skills, next.SkillsOverride, cfg, builtinRegistry, builtinURLServers(mcpState.effView()), policyGate, auditEmit, todoStore, memoryRecall, noWaitEmit), db, cfg, log), db), db)
		// 观测面 + 注入/持久面尾链（批719 4 组装配；与 boot 初始链同形）。
		nrnr.WithObservability(runner.ObservabilityOptions{
			UsageSink: usageSink, SpawnSink: spawnSink, TraceCollector: traceC,
		}).WithPersistence(runner.PersistenceOptions{
			BYOResolver: byoResolver, BYOCache: byoCache, BYOWarn: log.Warnf, Engine: eng,
		})
		nintent, err := buildIntentRouter(rootCtx, models, mergeTable(next.Table), next.Plug, cfg, log)
		if err != nil {
			return err
		}
		// 依赖热替换走 CAS（ReloadDeps）：与 settings 治理热更并发时不互相回滚
		//（先 Deps() 改字段再 Swap 是 last-write-wins，实测会丢治理开关）。
		sched.ReloadDeps(func(d *scheduler.Deps) {
			d.Reg, d.Guard, d.Runner, d.Intent, d.Plug, d.MCPDisabled = next.Reg, ngrd, nrnr, nintent, next.Plug, next.MCPDisabled
			d.Pool = mcpState.pool.Load() // 治理热换面后 sched.Deps.Pool（k8sgpt 流直调）跟活
			// 链视图合并（包链优先）：每次热替换都以「文件包链 + DB 启用模板」重建——
			// 启用模板的启停/改版经 Resync 走同一条回调，无第二装配路径。
			d.Chains = agents.MergeChainDefs(next.Chains, chainsSvc.EnabledChainDefs(rootCtx))
		})
		// 包声明 MCP 视图跟活（批次一百八十七）：reload 重扫的新声明即刻进治理清单
		//（否则新包 server 无从激活——激活校验以该清单为门）。只刷视图不重建池：
		// 未激活声明不进池，池换面是 governance→govApply 的专属动作。
		if eff, _, err := resolveEffectiveMCP(rootCtx, cfg, db); err == nil {
			mcpState.eff.Store(eff)
			experts.SetMCPConf(eff)
			if inventoryRef != nil {
				inventoryRef.SetMCPConf(eff)
			}
		} else {
			log.Warnf("reload 后 MCP 有效视图刷新失败（沿用旧视图）: %v", err)
		}
		// 治理覆盖层重放（批次二百）：reload 把 Deps 换成按 conf 重建的新执行侧——不重放
		// 则 DB 覆盖（语义面/链开关/超时/通知端点等）整体回落文件基座。ApplyGovernance
		// 幂等全量推送；语义面重建含批量向量化（低频管理动作，成本可接受）。
		settingsSvc.ApplyGovernance(rootCtx)
		log.Infof("引擎已热替换：experts=%d packs=%d", len(next.Reg.Slugs()), len(next.Metas))
		return nil
	})

	// ── 资产盘点（技能/MCP 独立管理页；探针/预播种细节见 run_services.go setupInventory）──
	inventory := setupInventory(rootCtx, cfg, db, bus, effectiveMCP, mcpState.pool.Load, oauthMgr, lineageHub, experts, credReg, credStore)

	// MCP 治理热生效闭包（批次一百八十七）：覆盖重放→池换面→视图回写→预播种→Resync
	//（引擎热替换回调读持有者新池重建 Runner→sched.ReloadDeps）。inventory.SetGovApply 注入；
	// SetMCPServerGovernance 在其 s.mu 锁内调用本闭包——不得再取 inventory 写锁
	//（SetMCPConf 为无锁赋值，锁序注释两端呼应）。失败不回滚覆盖行：boot/reload 重放收敛。
	govApply := func(ctx context.Context) error {
		eff, soft, err := resolveEffectiveMCP(ctx, cfg, db)
		if err != nil {
			return err
		}
		hasType := func(typ string) bool { _, ok := credReg.Get(typ); return ok }
		for _, note := range agents.StripUndeclaredRefs(eff, soft, hasType) {
			log.Warnf("DB 覆盖引用软化: %s", note)
		}
		newPool, _, _, err := setupMCPPool(ctx, eff, cfg.Experts.Dir,
			cfg.MCP.IdleReap.Std(), cfg.MCP.ConnectTimeout.Std(), credReg, credStager, log, oauthHooks,
			cfg.Approval.Secret, soft, cfg.MCP.WorkspaceArchiveDir)
		if err != nil {
			return err
		}
		if old := mcpState.pool.Swap(newPool); old != nil {
			// 旧池退役收口（批次五百零四，mcpkit v0.12.0 Pool.Drain）：宽限期覆盖在飞
			// 环节对旧池的引用窗口，到点 Drain（拒新→等在飞→断连）；此前是「不 Close，
			// 等闲置回收」——回收时机取决于对端空闲行为，确定性泄漏。
			mcpState.retire(old)
			log.Infof("MCP 池已热换面（旧池进入退役收口：%s 宽限期后 Drain）", mcpPoolRetireGrace)
		}
		wirePoolOnError(newPool)
		mcpState.eff.Store(eff)
		experts.SetMCPConf(eff)   // requires_mcp 警告数据源跟活
		inventory.SetMCPConf(eff) // 无锁赋值：本闭包在 inventory s.mu 锁内被调
		inventory.PreseedMCPToolMetrics()
		// MCP 预热（批七百零七）：新池惰性建连，首个会话不该付冷启动代价
		go inventory.WarmupMCPServers(context.Background())
		return experts.Resync()
	}
	inventory.SetGovApply(govApply)
	inventory.SetCredTypeOK(func(typ string) bool { _, ok := credReg.Get(typ); return ok })
	inventoryRef = inventory // SetRebuild 视图刷新缝回填（前向声明见上）

	// ── 插件市场运行时（批次五十三：安装/升级/卸载/包级启停 + 市场浏览）──
	// reload 直连 experts.Reload（校验矩阵+引擎热替换单点；安装失败由 PluginSvc 回滚目录）。
	plugins := service.NewPluginSvc(db, &snapStore, cfg.Experts.Dir)
	plugins.SetAudit(auditSvc)
	plugins.SetTrashRetention(cfg.Plugin.TrashRetentionDays)
	// 市场来源（批598 A 段）：conf market.hub_url/market.ref 注入（service 不 import
	// conf）；hub_url 空=缺省官方 hub（缺省常量单源在 markettool.DefaultHubURL，
	// setter 内补缺省——conf 是配置形状层，不引 markettool）。
	plugins.SetMarketSource(cfg.Market.HubURL, cfg.Market.Ref)
	// 取件 TTL 缓存（批599 B）：market.cache_ttl 显式配置才启用（缺省 0=禁用，
	// per-request clone 行为与批598 一致——「配置齐即激活须显性化」纪律）；缓存目录
	// 挂 data 根（与上面 userConfig 目录同推导：SQLite 库文件父目录，BQ_SQLITE_PATH
	// 环境隔离随之生效）。dir 空/ttl<=0 时 SetCache 内部归禁用，无需装配侧分叉。
	markettool.SetCache(filepath.Join(filepath.Dir(cfg.Storage.SQLite.Path), "market-cache"),
		cfg.Market.CacheTTL.Std())
	// 包用户配置落盘面（批598E）：data/plugins/<pack>/config.yaml。目录推导依据=
	// SQLite 库文件父目录（conf 缺省 storage.sqlite.path=data/bianque.db ⇒ data/；
	// BQ_SQLITE_PATH 环境隔离随之生效）——与凭证面 setupCredentialPlane 的 dataDir
	// 同一推导（本文件 setupCredentialPlane 内 filepath.Dir(cfg.Storage.SQLite.Path)
	// 前例）。刻意**不走** filepath.Dir(expertsDir)+"/data"：experts/ 与 data/ 的相对
	// 位置不是契约（conf 可把两者指到任意根），跨界假设会在分离部署下静默写错地方。
	// 注入而非新配置键：目录是纯派生物（跟数据根走），不值得占一个 conf 键（YAGNI）。
	plugins.SetUserConfigDir(userConfigRoot(cfg))
	plugins.SetReload(func(ctx context.Context) error { _, _, err := experts.Reload(ctx); return err })
	// 包知识同步（P1 通用能力）：knowledge/ → knowledge/packs/<pack>/ → RAG 索引；
	// 卸载/禁用删除缓存并清理 Milvus 向量。失败只告警，不回滚包生命周期。
	plugins.SetPackKnowledgeSync(func(ctx context.Context, pack, packDir string, enabled bool) error {
		if strings.TrimSpace(cfg.Knowledge.Dir) == "" {
			return ekiterrors.New("knowledge.dir 未配置，跳过包知识同步")
		}
		if enabled {
			files, err := packknowledge.Sync(packDir, cfg.Knowledge.Dir, pack)
			if err != nil {
				return err
			}
			if len(files) > 0 && kbp.IndexFiles != nil {
				kbp.IndexFiles(files)
			}
			kbp.Rescan()
			return nil
		}
		files, err := packknowledge.Remove(cfg.Knowledge.Dir, pack)
		if err != nil {
			return err
		}
		if kbp.Milvus != nil {
			for _, file := range files {
				if derr := kbp.Milvus.DeleteFile(ctx, file); derr != nil {
					log.Warnf("包知识向量清理失败 %s: %v", file, derr)
				}
			}
		}
		kbp.Rescan()
		return nil
	})
	// 启动补同步：已装且启用的包若自带 knowledge/，安装时 KB 不可用/同步失败会在
	// 进程重启后收敛；异步执行，避免 Rescan 拖慢启动。
	go plugins.SyncAllKnowledge(context.Background())
	// 用户可用面（批次六百二十六）provider 回填：包目录=PluginSvc.List（登记×磁盘的
	// 真相，含全局停用的包）；MCP=有效配置视图 × 声明来源包（只读快照，治理热换后
	// 自然跟活）。service 不 import conf/插件服务，只经这两个缝拿目录。
	assetScopes.SetPackProvider(func(ctx context.Context) ([]service.AssetScopePackInfo, error) {
		views, err := plugins.List(ctx)
		if err != nil {
			return nil, err
		}
		out := make([]service.AssetScopePackInfo, 0, len(views))
		for _, v := range views {
			out = append(out, service.AssetScopePackInfo{Name: v.Name, Description: v.Description, Disabled: v.Disabled})
		}
		return out, nil
	})
	assetScopes.SetMCPProvider(func(ctx context.Context) ([]service.AssetScopeMCPInfo, error) {
		_ = ctx
		eff, _ := mcpState.eff.Load().(map[string]conf.MCPServer)
		decls, _ := mcpState.decls.Load().(map[string]agents.MCPDecl)
		out := make([]service.AssetScopeMCPInfo, 0, len(eff))
		for name, srv := range eff {
			pack := ""
			if d, ok := decls[name]; ok {
				pack = d.Pack
			}
			out = append(out, service.AssetScopeMCPInfo{Name: name, Pack: pack, Enabled: srv.IsEnabled()})
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
		return out, nil
	})
	// 环境前提判定面（批次四百四十二）：装包前核 depends_on（技能 + MCP）。
	// ⚠️ **判定面在装配根注入**——插件服务不直接引技能库/MCP 配置（依赖方向：service
	// 不上探装配面；本服务只负责「读出声明 → 问判定面 → 放行或拒绝」）。
	plugins.SetDependencyChecker(func(deps *agents.PackDepends) []string {
		var missing []string
		snap := snapStore.Load()
		if snap == nil {
			return nil // 快照未就绪 ⇒ 不可核验 ⇒ 不拦（不是「依赖不满足」）
		}
		for _, ref := range deps.Skills {
			if snap.Skills == nil {
				missing = append(missing, fmt.Sprintf("技能 %s 不可用（技能库为空）", ref.Name))
				continue
			}
			if msg := agents.PackSkillDepProblem(snap.Skills, ref); msg != "" {
				missing = append(missing, msg)
			}
		}
		for _, d := range deps.MCP {
			sc, ok := effectiveMCP[d.Name]
			switch {
			case !ok:
				missing = append(missing, fmt.Sprintf("MCP server %s 未配置", d.Name))
			case !sc.IsEnabled():
				missing = append(missing, fmt.Sprintf("MCP server %s 未启用", d.Name))
			}
			// ⚠️ min_version **不拦**：conf.MCPServer 无版本源 ⇒ 不可核验 ⇒
			// 不可核验不拦路（与「判据不可得时 fail-open」同纪律）。
		}
		return missing
	})
	// 停用包的**引用影响**判定面（批次四百六十八）：停用会让本包提供的专家不再注册
	// ⇒ 引用了它们的已启用链模板运行期会瘫（派发被 Guard 拒，not_allowed）⇒
	// 停用前查出来并**拒绝**，把「停用即瘫」从运行期事故前移到操作时点。
	//
	// ⚠️ 判定面在**装配根**注入（同依赖判定面的纪律：service 子包不互相 import）。
	// 链侧实现用注册表的 PackOf 反查「本包提供哪些专家」⇒ 必须在**停用之前**调用。
	plugins.SetChainImpactChecker(chainsSvc.PackDisableImpact)
	if err := plugins.SeedCore(rootCtx); err != nil {
		return ekiterrors.Wrap(err, "core 插件播种失败")
	}
	// 历史版本清扫（批次四百三十八）：升级/卸载把旧版留在 experts/_trash/（可回滚找回），
	// 此前**无任何清理路径** ⇒ 每次升级留一份完整包 ⇒ 磁盘泄漏。启动时清一次
	// （保留期默认 7 天，conf plugin.trash_retention_days 可调；负数=永保留）。
	// ⚠️ 清扫失败**不阻启动**（ housekeeping 失败不该拖垮平台）——只记日志。
	if n, gcErr := plugins.GCTrash(rootCtx); gcErr != nil {
		log.Warnf("插件历史版本清扫失败（不阻启动）: %v", gcErr)
	} else if n > 0 {
		log.Infof("插件历史版本清扫：清理 %d 个过期条目（保留期 %d 天）", n, cfg.Plugin.TrashRetentionDays)
	}
	// 安装管线暂存面清扫（批598 D）：崩溃/中断安装的孤儿 staging（experts/_staging/，
	// stagePack 物化到 rename 之间进程死亡 ⇒ UnixNano 命名跨进程无人认领 ⇒ 永久残留）
	// mtime 超 1h 即清（在途安装的暂存必然是新的 ⇒ 不会误删）。⚠️ 失败**不阻启动**
	// ——housekeeping 失败不该拖垮平台（与上行 GCTrash 同纪律）。
	if n, gcErr := plugins.GCStaging(rootCtx, time.Hour); gcErr != nil {
		log.Warnf("插件暂存面清扫失败（不阻启动）: %v", gcErr)
	} else if n > 0 {
		log.Infof("插件暂存面清扫：清理 %d 个孤儿 staging", n)
	}
	// 可观测 callbacks + cluster leader 选举（见 run_services.go setupObservability）。
	obsCtx, isLeader, err := setupObservability(rootCtx, cfg, app, log, sqlDB, instanceID, usageSink)
	if err != nil {
		return err
	}

	// 身份面 + XFF 可信网段（见 run_services.go setupAuthn）。
	authn, trustedCIDRs, err := setupAuthn(cfg, log)
	if err != nil {
		return err
	}

	// 会话平面：会话服务/附件清扫/webhook 事件源/dispatcher（见 run_services.go
	// setupSessionsPlane）。
	sessions, webhookSvc, dispatcher := setupSessionsPlane(rootCtx, cfg, app, db, sched, approvals, attSvc,
		credSvc, memorySvc, instanceID, isLeader, log)
	// 绑定专家的用户可用面校验（批次六百二十六）：本人关闭的专家不可绑定（错误前移到
	// 操作时点并指路「我的插件」；运行期闸门仍兜底）。
	sessions.SetAssetScopeProvider(func(ctx context.Context, username string) (*agents.AssetScope, error) {
		return assetScopes.Resolve(ctx, username)
	})

	// 审批分离·策略面接缝（决策面 approvals 已在 attachSettingsRuntime 接上）：会话服务
	// 此刻才存在 ⇒ 此处补接并推送生效值（文件基座 ⊕ DB 覆盖）。
	// 缺这一步 ⇒ DB 覆盖层里开了 require_separate_approver 时，决策面生效而策略面
	// 仍是文件基座（默认关）⇒ 自提自批从决策面绕到策略面（auto/full 由
	// system_policy 代批直接执行）——正是审批分离要堵的洞。
	settingsSvc.AttachApprovalSeparation(rootCtx, sessions)

	// 审批分离闸的**部署规模自检**（「配置齐即激活须显性化」纪律）：分离闸开启时，
	// 一单的可决策人 = admin 集合 \ {提审人} ⇒ 可用 admin ≤1 时，人为会话的审批单
	// 极可能无人可批（提审人本人被分离闸拒、其余 admin 不存在）⇒ 开机就说清楚，
	// 别让人卡满审批窗才发现「这个部署根本没第二个能批的人」。
	if g, gerr := settingsSvc.GetGovernance(rootCtx); gerr == nil && g.RequireSeparateApprover {
		if n, cerr := approvals.AdminDeciderCount(rootCtx); cerr == nil && n <= 1 {
			log.Warnf("审批分离闸已开启，但当前部署只有 %d 个可用管理员：该闸要求「提审人≠决策人」，"+
				"管理员不足时人为会话的审批单将无人可批（提审即被拒或卡到超时）——"+
				"请补一名管理员，或关闭 approval.require_separate_approver", n)
		}
	}

	// ── 定时自动化 + 告警面（spec 2026-09-11-automation；双后端装配见 run_services.go
	// setupAutomationAndAlerts）──
	autoSvc, alertSvc, alertRouteSvc := setupAutomationAndAlerts(cfg, app, db, bus, sessions, notify, log)
	autoSvc.SetNlLLM(models) // 自然语言创建（批次一百七十九）：定时任务抽取同 router
	// 自动化运行期可用面（批 680）：规则作者/手动触发者的天花板要在到点触发时生效
	// （只在配置面校验挡不住「先建规则后设天花板」）。assetscope 服务在本段之前已装配。
	autoSvc.SetAssetScopeProvider(assetScopes.Resolve)
	// 会话侧定时任务五工具（批609，对标 ZCode CronCreate/List/Update/Delete/PauseSelf）：
	// 注册进 platform 内置工具表（server:platform 授予按名解析）；须在 autoSvc 构造之后
	// ——adapter 需 autoSvc（builtinRegistry 主装配段在 1040 行，早于本处，故 cron 工具单独在此挂）。
	cronPort := service.NewCronPortAdapter(autoSvc)
	if cronTools, cerr := enginetools.NewCronTools(cronPort); cerr != nil {
		log.Warnf("cron 五工具装配失败（授予面无 cron 工具）: %v", cerr)
	} else {
		// 工具名=注册键(server:platform 授予按名解析);InferTool 的 Name 是构造常量,钉死同序。
		cronNames := []string{"cron_create", "cron_list", "cron_update", "cron_delete", "cron_pause_self"}
		for i, ct := range cronTools {
			if i < len(cronNames) {
				builtinRegistry[cronNames[i]] = ct
			}
		}
		log.Infof("cron 五工具已装配进 platform 注册表: %v", cronNames)
	}
	// 链服务补装配（sessions/experts 此刻就绪）：Run 缝回填 + 启停/改版触发 Resync 重建视图。
	chainsSvc.SetSessions(sessions)
	chainsSvc.SetRefresher(experts.Resync)
	// 专家名册链反向血缘（spec 2026-09-30-chain-skill-pin §4.2）：包链（快照）+ 启用
	// 自定义链（模板表）两源聚合 expert slug → 引用链清单；停用链自动出列。
	experts.SetChainRefs(chainRefsFunc(rootCtx, chainsSvc))
	// 工具存在性（⚠ 级警告）与试调（单节点 dry-run）：合成请求走 InvokeTool 单点出口
	// ——禁用检查/超时/审计门全继承；confirm 策略下变异工具被拦成待批文案（不执行）。
	chainsSvc.SetToolExists(rnr.ToolAvailable)
	// 钉技能校验缝（spec 2026-09-30-chain-skill-pin）：快照技能库做存在性/版本（阻断），
	// 专家有效技能集（文件基座 ⊕ 页面挂摘覆盖）做未挂提示（⚠ 建议）。
	chainsSvc.SetSkillCheck(skillCheckFunc())
	chainsSvc.SetToolInvoker(func(ctx context.Context, server, name, argsJSON, host string) (string, error) {
		return rnr.InvokeTool(ctx, runner.RunRequest{
			AgentSlug: "workflow/custom/tool-probe", SessionID: "probe-" + time.Now().Format("0102150405"),
			Host: host, PolicyMode: "confirm",
		}, server, name, argsJSON)
	})

	// ── HTTP ──（hertz 构造/中间件栈/安全头/鉴权/访问日志/健康检查见 run_http.go；
	// 逆序关停契约的 AddResource 注册仍在下方原位。）
	h, accessLogger := buildHTTPServer(rootCtx, cfg, log, authn, trustedCIDRs, db, sqlDB, effectiveMCP, pool, sessions)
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
		SetOidc(cfg.Auth.Oidc.AutoLink == nil || *cfg.Auth.Oidc.AutoLink).
		SetRegisterDisabled(cfg.Auth.RegisterDisabled).
		// 口令策略（批次四百四十二）：注册与改密**同源**校验（conf auth.password_policy；
		// 缺省 8/64，硬封顶 72=bcrypt 语义上限）。
		SetPasswordPolicy(cfg.Auth.PasswordPolicy.MinLength, cfg.Auth.PasswordPolicy.MaxLength).
		// 初始口令治理（批次四百四十三）：播种账号强制改密（conf auth.force_password_change；
		// 缺省关——开发形态 admin/admin 会被整个挡住）。
		SetForcePasswordChange(cfg.Auth.ForcePasswordChange).
		SetAudit(auditSvc)
	// 数据主体删除的附件文件闭包（批次二百六十八）：行删除在 repo，磁盘文件
	// best-effort（孤儿文件由 unbound 清扫与备份策略兜底，不阻塞删除主语义）。
	{
		attDir := cfg.Attachments.Dir
		users.SetAttachmentEraser(func(relPaths []string) {
			for _, rp := range relPaths {
				if rp == "" {
					continue
				}
				if err := os.Remove(filepath.Join(attDir, rp)); err != nil && !os.IsNotExist(err) {
					log.Warnf("用户数据删除：附件文件移除失败（行已删）: path=%s err=%v", rp, err)
				}
			}
		})
	}
	if cfg.Auth.RegisterDisabled {
		log.Warnf("注册面已关闭（auth.register_disabled）：新账户只能由 admin 邀请码之外的管理路径开通")
	}
	// 团队域（批次九十四，G2b）：CRUD/成员/可见性判定单源；会话与凭证两面挂团队过滤
	//（SetTeams 恒装配——无团队数据时过滤天然为空集，存量语义零漂移）。
	// 角色对账（批次二百七十二 即时吊销面）：authn 的 JWT claim 角色自此被 DB 真相源
	// 覆盖——SetRole 后旧 token 不再吃 TTL 窗口（本副本即刻失效，跨副本 ≤ roleCacheTTL）。
	authn.SetRoleOverride(users.ResolveRole)
	// creator 隔离的 ctx 注入面（批733）：isolation 开关同源 conf auth.isolation；
	// 匿名锚点与 viewerOf 兜底同一单源（service.AnonIdentity）——auth 不 import
	// service，经装配层组合注入。
	authn.SetTenantIsolation(cfg.IsolationEnabled())
	authn.SetAnonScope(service.AnonIdentity)
	// 令牌代次对账（批次四百四十三：全量吊销面）：改密/停用/恢复启用递增代次 ⇒ 该
	// 账号**所有**存量 JWT 一次性作废（不等 TTL；企业标准：改密后其它设备须重新登录）。
	authn.SetTokenRevokedChecker(users.IsTokenRevoked)
	// 初始口令治理（批次四百四十三）：账号仍持**众所周知默认口令**时，除改密面外一律
	// 403——此前只是前端提示（登录响应的 default_password 标记），API 侧不强制。
	authn.SetMustChangeChecker(users.MustChangePassword)
	// 个人访问密钥（0.14.0）：`Authorization: Bearer bqpat_…` 走独立解析器（不解析成
	// JWT）；权限按当前 DB 角色，改密/停用随 token_epoch 一并作废。
	accessSvc := service.NewAccessTokenSvc(db, users)
	authn.SetAccessTokenResolver(accessSvc.Resolve)

	evalsSvc := service.NewEvalSvc(db, sessions)
	teamsSvc := service.NewTeamSvc(db)
	teamsSvc.SetAudit(auditSvc)
	sessions.SetTeams(teamsSvc)
	credSvc.SetTeams(teamsSvc)

	// 需求域（M1b，spec 2026-12-02-loopforge-full-lifecycle §4.1）：手动 Web 通道 +
	// 来源三通道自动建档（webhook/ticket/im 摄取钩子，各自 nil=关闭）。
	reqSvc := service.NewRequirementSvc(db, cfg.IsolationEnabled())
	// 需求↔工作流模板（M4 模板市场 + 新需求自动派发 LOOP，spec §6.3）：
	// 绑定即派发（entry=chain 建会话，治理链零旁路）；可见性校验与列表同源
	// （平台/本队/包声明链；他人团队链不可绑）。派发失败不回滚需求（返回 dispatch_error）。
	reqSvc.SetChainDispatch(
		func(ctx context.Context, slug, input, host, by string) (string, error) {
			sess, err := chainsSvc.RunWith(ctx, slug, input, host, "", "", by)
			if err != nil {
				return "", err
			}
			return sess.SessionID, nil
		},
		func(ctx context.Context, slug string, v service.Viewer) error {
			list, err := chainsSvc.List(ctx, v)
			if err != nil {
				return err
			}
			for i := range list {
				if list[i].Slug == slug {
					if !list[i].Enabled {
						return ekiterrors.NewConflictError("工作流模板已停用: " + slug)
					}
					return nil
				}
			}
			return ekiterrors.NewNotFoundError("工作流模板不存在或不可见: " + slug)
		},
	)
	// 执行机器登记面（M3-A，spec §5.1/§5A.6）：注册/心跳/负载/自动分配选择。
	runnerSvc := service.NewRunnerSvc(db)
	// per-run 沙箱（M3-B1，spec §5.2/§5A.5）：缺省关闭；启用态 fail-fast 校验并构造
	// runtime 后端（docker|k8s-job）。B2 工具面接线消费本服务。
	sandboxSvc, serr := sandbox.New(sandbox.Config{
		Enabled:           cfg.Sandbox.Enabled,
		Backend:           cfg.Sandbox.Backend,
		Image:             cfg.Sandbox.Image,
		WorkDir:           cfg.Sandbox.WorkDir,
		TTL:               time.Duration(cfg.Sandbox.TTL),
		DockerEndpoint:    cfg.Sandbox.DockerEndpoint,
		K8sNamespace:      cfg.Sandbox.K8sNamespace,
		K8sServiceAccount: cfg.Sandbox.K8sServiceAccount,
	}, nil)
	if serr != nil {
		return ekiterrors.Wrap(serr, "沙箱装配")
	}
	// 沙箱生命周期回收（#19 残留）：run 结束（session_finished）立即 Destroy；闲置
	// 超 TTL 由每分钟 reaper 兜底；进程退出 Close 全部。此前 ReapIdle/Close/Destroy
	// 只有定义无调用点 ⇒ 沙箱会话泄漏到后端 TTL，run 结束不回收。
	if sandboxSvc.Enabled() {
		sandboxCtx, stopSandbox := context.WithCancel(context.Background())
		async.GoSafeLabeled("bootstrap.sandbox.reaper", func() {
			ticker := time.NewTicker(time.Minute)
			defer ticker.Stop()
			for {
				select {
				case <-sandboxCtx.Done():
					return
				case <-ticker.C:
					n, err := sandboxSvc.ReapIdle(sandboxCtx)
					if err != nil {
						log.Warnf("沙箱闲置回收部分失败（已回收 %d）: %v", n, err)
					} else if n > 0 {
						log.Infof("沙箱闲置回收 %d 个会话", n)
					}
				}
			}
		})
		async.GoSafeLabeled("bootstrap.sandbox.subscriber", func() {
			ch, unsub := bus.Subscribe(sandboxCtx)
			defer unsub()
			for {
				select {
				case <-sandboxCtx.Done():
					return
				case ev, ok := <-ch:
					if !ok {
						return
					}
					if ev.Type != eventbus.EventSessionFinished || ev.SessionID == "" {
						continue
					}
					dctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
					if err := sandboxSvc.Destroy(dctx, ev.SessionID); err != nil {
						log.Warnf("沙箱会话回收失败（run 已结束，TTL 兜底）: session=%s err=%v", ev.SessionID, err)
					}
					cancel()
				}
			}
		})
		app.AddResource("sandbox-lifecycle", func(ctx context.Context) error {
			stopSandbox()
			return sandboxSvc.Close(ctx)
		})
	}

	// 工具面接线（M3-B2）：仅沙箱启用时注册 platform 内置 sandbox_exec（未启用=工具
	// 不存在，专家 grant 按名解析自然缺失，不产生「工具在但必失败」的空壳）。授予由
	// 专家 `server: platform allow: [sandbox_exec]` 显式声明——默认无授予=全站零变化。
	if sandboxSvc.Enabled() {
		if st, terr := enginetools.NewSandboxExec(sandboxSvc); terr != nil {
			log.Warnf("sandbox_exec 工具装配失败: %v", terr)
		} else {
			builtinRegistry["sandbox_exec"] = st
		}
	}

	// 工单双向取单（批次一百零二，G8 闭环末段）：定时搜 Jira 新工单建会话，
	// 会话终态后结论评论回写（PostComment）。源行启用才参与；ticketSvc 供 admin 面。
	ticketSvc := service.NewTicketSvc()
	ticketSrcSvc := service.NewTicketSourceSvc(db, sessions, credStore)
	ticketSrcSvc.SetTickets(ticketSvc)
	ticketSrcSvc.SetRequirements(reqSvc)
	async.GoSafeLabeled("bootstrap.ticket.poll", func() {
		ticker := time.NewTicker(60 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-rootCtx.Done():
				return
			case <-ticker.C:
				if err := ticketSrcSvc.PollSources(rootCtx); err != nil {
					log.Warnf("工单取单轮询失败: %v", err)
				}
			}
		}
	})

	// MCP Server 形态（批次九十六，G6；拉起细节见 run_http.go startMCPServerForm）。
	if _, err := startMCPServerForm(cfg, app, log, sessions, memorySvc); err != nil {
		return err
	}

	// OpenAI 兼容 chat/completions 形态（批次二百八十二；mcpserver 同治理口径=缺省
	// 硬关+token 必填+机器身份+policy 钉 plan，缺省零监听零行为）。
	if _, err := startOpenAICompatForm(cfg, app, log, sessions, hub, db); err != nil {
		return err
	}

	// 外部接入面（批次四百四十九）：工作流以「可嵌入聊天挂件 + REST」暴露给别的
	// 程序——挂件右下角小气泡，右侧对话面板，背后是工作流运行与同工作流二次提问。
	// 同治理口径：缺省硬关+token 必填+机器身份+policy 钉 plan。
	if _, err := startExtAPIForm(cfg, app, log, sessions, chainsSvc, hub, db, traceC); err != nil {
		return err
	}

	// OIDC 登录客户端（批次九十二；三要素缺一=零行为）。AutoLink 指针三态：nil=缺省开。
	oidcClient := bianqueauth.NewOidcClient(bianqueauth.OidcConfig{
		Issuer: cfg.Auth.Oidc.Issuer, ClientID: cfg.Auth.Oidc.ClientID,
		ClientSecret:    cfg.Auth.Oidc.ClientSecret,
		Scopes:          cfg.Auth.Oidc.Scopes,
		UsernameClaim:   cfg.Auth.Oidc.UsernameClaim,
		AutoLink:        cfg.Auth.Oidc.AutoLink == nil || *cfg.Auth.Oidc.AutoLink,
		ConsoleRedirect: cfg.Auth.Oidc.ConsoleRedirect,
	}, bianqueauth.WithOidcStateStore(repo.NewOidcFlowStore(db)))
	// ↑ flow state 落 DB（批次五百八十二，gopkg v0.3.0 的 StateStore seam）：
	//   多副本下「A 发起登录、回调落 B」不再判 ErrFlowInvalid。单机同样是这条路
	//   （行为等价，只是多一次 upsert/delete）——**不按副本数分叉**，避免「单机跑通、
	//   扩容才炸」的形态。
	if err := users.SeedAdmin(rootCtx); err != nil {
		return ekiterrors.Wrap(err, "admin 播种失败")
	}
	// 随机播种口令的唯一披露渠道：启动日志一次性打印。只在「真的新建了管理员」时
	// 披露——存量部署（表非空跳过播种）不再误打一个从未使用的口令。
	if users.SeededNew() && users.SeedGenerated() {
		log.Warnf("首启播种管理员 %s，随机口令：%s（仅此次启动打印，请立即登录并修改密码）",
			cfg.Auth.AdminUser, users.SeedPassword())
	}
	// 初始口令治理的**启动 WARN**（批次四百四十三）：播种口令若是**众所周知默认值**
	// （admin/admin）且未开启强制改密 ⇒ 显性提示（否则「默认口令可一直用」这件事只有
	// 登录响应里的一个标记，运维看不到）。
	if users.SeededNew() && cfg.Auth.AdminPassword == "admin" && !cfg.Auth.ForcePasswordChange {
		log.Warnf("⚠️ 播种口令为众所周知默认值（%s/%s）且未开启 auth.force_password_change——"+
			"该口令可一直使用；建议开启强制改密（改密前除改密面外一律 403）",
			cfg.Auth.AdminUser, "admin")
	}
	sessions.SetIsolation(cfg.IsolationEnabled())
	sessions.SetAnonForceFast(cfg.AnonForceFastOn())
	sessions.SetQuotaGate(func(v service.Viewer) error { return users.CheckQuestionQuota(rootCtx, v) })
	// 主机探测走活池（批次一百八十七：治理激活后 probe_host 立即可用）
	hostsSvc := service.NewHostSvc(mcpState.pool.Load())
	hostsSvc.SetPoolProvider(mcpState.pool.Load)
	// 主机建议源（表单下拉：会话目标+记忆锚点+凭证实例名册；凭据源闭包按查看者可见性收口）
	hostsSvc.SetDB(db)
	hostsSvc.SetCredSource(credSvc.SuggestTargetNames)
	// 工作区面（批次四百五十五）：会话目标主机的远端只读文件视图；走活池
	// （治理热换面后立即用新池——与 HostSvc 同款）。
	workspaceSvc := service.NewWorkspaceSvc(sessions, mcpState.pool.Load, log, cfg.MCP.WorkspaceArchiveDir)
	// IM 入站通道平面（批次八十二出站连接型；批次九十三 DB 化；装配细节见 run_im.go）。
	// 团队域注入（批次一百零四入口平面团队化）：通道/取单源挂团队+守卫单源 TeamSvc。
	imSvc := setupIMPlane(rootCtx, cfg, app, db, sessions, attSvc, credStore, bus, reqSvc, log)
	imSvc.SetTeams(teamsSvc)
	ticketSrcSvc.SetTeams(teamsSvc)
	// 资产引用校验缝（下拉化配套）：入口资产钉专家/链写路径单源校验（ValidateExpertSlug
	// 兼链视图——非法 slug 此前只会在投递期静默失败）。
	imSvc.SetExpertValidator(sessions.ValidateExpertSlug)
	alertRouteSvc.SetChainValidator(sessions.ValidateExpertSlug)
	// 自动化/巡检 cron 同平面团队化（批次一百零六）：规则挂团队+产出落团同款 stamp 缝。
	autoSvc.SetTeams(teamsSvc)
	// 记忆团队维度（批次一百一十五）：事实卡挂团+召回分层（global+本队）。
	memorySvc.SetTeams(teamsSvc)
	// 链模板+评测集团队作用域（批次一百一十六，拍板「按资产」）。
	chainsSvc.SetTeams(teamsSvc)
	evalsSvc.SetTeams(teamsSvc)
	// 团队每日挂团配额（批次一百二十；0=不限）。
	sessions.SetTeamSessionQuota(cfg.Teams.DailySessionQuota)
	// OIDC groups→team 同步配置（批次一百一十七；缺省关，conf 显式开才生效）。
	teamsSvc.SyncConfigure(
		cfg.Auth.Oidc.TeamSync.Enabled != nil && *cfg.Auth.Oidc.TeamSync.Enabled,
		cfg.Auth.Oidc.TeamSync.GroupPrefix,
		cfg.Auth.Oidc.TeamSync.AutoCreate != nil && *cfg.Auth.Oidc.TeamSync.AutoCreate,
		cfg.Auth.Oidc.TeamSync.Prune != nil && *cfg.Auth.Oidc.TeamSync.Prune)
	// 入口平面团队化收官（批次一百一十二）：告警路由/webhook 源挂团+产出落团。
	alertRouteSvc.SetTeams(teamsSvc)
	webhookSvc.SetTeams(teamsSvc)
	webhookSvc.SetRequirements(reqSvc)

	brainSvc := service.NewBrainSvc(db)
	brainSvc.SetLLM(models) // 病灶链 AI 叙述（二百二十四；models=平台 LLM 路由单源）
	// 知识文档管理面元信息（批次二百三十四）：从 kbPlane 装配产物透传操作缝——
	// 后端形态字符串按装配分支对齐 run_knowledge.go 的 boot 日志口径。
	kbBackend := "local"
	switch {
	case kbp.KB == nil:
		kbBackend = "disabled"
	case kbp.Milvus != nil && kbp.Local != nil:
		kbBackend = "hybrid"
	case kbp.Milvus != nil:
		kbBackend = "milvus"
	}
	kbPlane := &bianquehandlers.KBMeta{
		Backend:    kbBackend,
		Milvus:     kbp.Milvus,
		Local:      kbp.Local,
		Rescan:     kbp.Rescan,
		IndexFiles: kbp.IndexFiles,
		EmbedModel: cfg.RAG.Embedding.Model,
		EmbedDim:   cfg.RAG.Embedding.Dim,
	}
	if kbp.Local != nil {
		kbPlane.LocalRescan = kbp.Local.Rescan
	}
	if cfg.Knowledge.FlywheelGroupCap != nil {
		kbPlane.FlywheelCap = *cfg.Knowledge.FlywheelGroupCap
	} else {
		kbPlane.FlywheelCap = 5 // 与 background.go 飞轮闸缺省一致（单源挂账=拆常量共享）
	}
	// M5-D 知识审核流：审核页（handler）与飞轮分流（background）同一服务形态。
	// 批准后的索引回调与 handler.indexKnowledgeDoc 同义：增量优先、无增量面回落全量。
	reviewIndexOne := func(rel string) {
		if kbIndexFilesFn != nil {
			kbIndexFilesFn([]string{rel})
			return
		}
		if kbRescanFn != nil {
			kbRescanFn()
		}
	}
	reviewSvc := knowledgesvc.NewReviewSvc(db, cfg.Knowledge.Dir, reviewIndexOne)
	rsiSvc := service.NewRSISvc(db)
	bianquehandlers.Init(bianquehandlers.Deps{
		DB: db, Sessions: sessions, Approvals: approvals, Audit: auditSvc, Diag: diagSvc,
		Hosts:   hostsSvc,
		Experts: experts, Inventory: inventory, Plugins: plugins,
		AssetScopes: assetScopes,
		// 被诊断资源知识图谱（批次四百四十八）：从诊断行为里长出来的资源视图。
		ResourceGraph: service.NewResourceGraphSvc(db),
		Runbook:       newRunbookSvcWithBudget(db, models, auxBudget),
		Assets:        assetSvc,
		Memory:        memorySvc,
		Brain:         brainSvc,
		IM:            imSvc,
		Credentials:   credSvc, Automations: autoSvc, Chains: chainsSvc,
		Overview: overviewSvc,
		Alerts:   alertSvc, Settings: settingsSvc, Users: users, Feedback: service.NewFeedbackSvc(db), KB: kb, KBDir: cfg.Knowledge.Dir, KBPlane: kbPlane, KnowledgeReviews: reviewSvc, Bus: bus, Hub: hub, Log: log,
		Files: attSvc, Webhooks: webhookSvc, Artifacts: artifactSvc, SpillDir: cfg.MCP.SpillDir,
		Requirements: reqSvc,
		Runners:      runnerSvc,
		Sandbox:      sandboxSvc,
		RSI:          rsiSvc,
		AccessTokens: accessSvc,
		Prefs:        service.NewPrefSvc(db),
		Projects:     service.NewProjectSvc(db),
		Workspace:    workspaceSvc,
		Teams:        teamsSvc, Evals: evalsSvc, TicketSources: ticketSrcSvc, AlertRoutes: alertRouteSvc,
		OAuth: oauthMgr, Oidc: oidcClient,
		Authn: authn, TrustedProxies: trustedCIDRs,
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
		var closeErr error
		if p := mcpState.pool.Load(); p != nil { // 读持有者：治理热换后关的是现役池
			// v0.15 起连接关闭错误经返回值聚合（此前只走 OnError 隐式信号）——
			// 上抛给资源收口面，别让「有连接没收干净」重新变成静默。
			closeErr = p.Close(ctx)
		}
		// 退役旧池同批收口（宽限期未到的也不留）；排空窗口期满在飞硬断时
		// Drain 返回 ErrDrainIncomplete，一并上抛留痕。
		return errors.Join(closeErr, mcpState.drainRetired(mcpPoolDrainWait))
	})
	// 轮次排水（批次二百九十四，差距审计 P0-2）：注册在**最后**=逆序首个关停——
	// mcp-pool/访问日志/HTTP/DB 全程在供，在途轮跑完（工具调用/事件落库/用户可见
	// 收尾）再逐层关；预算耗尽强制中断留启动对账（DrainTurns 头注）。存量顺序纪律
	// 不变：hertz 在 db 之后注册（逆序先关 HTTP 后关 DB）。
	app.AddResource("turn-drain", func(ctx context.Context) error {
		return sched.DrainTurns(ctx)
	})
	// 持久会话引擎收尾（批714）：注册在 turn-drain 之后=逆序紧随排水——轮次
	// 自然收场后关 Runtime 与 engine 库；幂等 Close，nil 引擎零动作。
	app.AddResource("engine-sessions", func(ctx context.Context) error {
		if eng == nil {
			return nil
		}
		return eng.Close()
	})

	// 决策质量面钩子：否定守门作废（agentkit/router v0.9.4）与 LLM 主备切换（见 metrics）。
	routerkit.SetOnNegationHit(metrics.ObserveNegationHit) // v0.14.9 起改 setter（旧 var 赋值是死写，deprecated）
	llm.OnModelFailover = metrics.ObserveLLMFailover
	llm.OnModelBreakerOpen = func(modelName, lastErr string) {
		log.Errorf("模型熔断打开（冷却期内直接切备）: model=%s lastErr=%s", modelName, lastErr)
		metrics.ObserveLLMBreakerOpen(modelName)
	}
	// 熔断全三态迁移（批次五百八十二，concurrency v0.38.0 的 WithBreakerStateChangeHandler）：
	// 只打点不写日志——半开探测每次冷却期满都会往返一次，日志面会被淹掉；
	// 「half-open→closed」正是 opens 指标看不到的那一半（恢复信号）。
	llm.OnModelBreakerTransition = metrics.ObserveLLMBreakerTransition
	// spawn 跨副本配额账本交互失败（批次五百八十八）：reserve 失败走 fail-open
	// （本次放行，本地闸仍生效），release 失败靠租约 TTL sweep 回收——两者都打日志，
	// 因为「全局配额悄悄退回 N×limit」在指标上看不出来（除新加的 counter）。
	runner.OnSpawnQuotaError = func(err error) {
		log.Errorf("spawn 跨副本配额账本交互失败（本地闸仍生效）: %v", err)
	}
	// LLM 限流重试耗尽（2026-10-22 生产实弹补）：耗尽 = 失败**定型**。
	// 此前这条面在事件/指标/告警三处都看不见 ⇒ 生产上「LLM 凭证失效 ⇒ 每个域降级 ⇒
	// 会话仍 succeeded」整场故障静默了约 10 小时（llm_calls 一次都没成功、单一模型
	// 无主备切换、告警无 Prometheus 抓取）⇒ 这里补一条直接信号 + 一条日志。
	llm.OnLLMRetryExhausted = func(model string, attempts int) {
		log.Errorf("LLM 限流重试耗尽（该模型本次调用失败）: model=%s attempts=%d", model, attempts)
		metrics.ObserveLLMRetryExhausted(model)
	}

	// 后台任务统一注册（dispatcher/自动化/审批/恢复/飞轮/镜像/指标，见 background.go）。
	(&bgDeps{
		cfg: cfg, db: db, bus: bus, hub: hub, log: log, sched: sched,
		approvals: approvals, dispatcher: dispatcher, autoSvc: autoSvc, alerts: alertSvc, notify: notify,
		reqSvc:   reqSvc,
		kbRescan: kbRescanFn, kbIndexFiles: kbIndexFilesFn, nc: nc, accessLog: accessLogger, obsCtx: obsCtx,
		memory: memorySvc, titleSvc: titleSvc, evalSvc: evalsSvc, credSvc: credSvc, audit: auditSvc,
		inventory: inventory,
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

// warnMemoryHint 记忆先读面开启提示（批次一百六十一；AGENTS.md 配置显性化纪律——
// 显式开关+激活 WARN 双保险）：经验接管属非标准分诊，建议上线后观察
// bianque_intent_memory_hint_total 与 golden/eval 回归再决定是否常开。
func warnMemoryHint(cfg *conf.Config, log logx.Logger) {
	if cfg.Intent.MemoryHint.Enabled {
		log.Warnf("intent.memory_hint.enabled 已开启：机器身份会话首轮无路由命中时将沿用同主机历史专家（经验接管，非标准分诊）")
	}
}

// warnEvalAuto 定期在线评测开启提示（批次一百八十八 R6c；配置显性化纪律）：interval
// 到点自动发起真实 LLM 评测运行（逐案回放，单轮消耗=案例数×每案完整会话额度）。
func warnEvalAuto(cfg *conf.Config, log logx.Logger) {
	if cfg.EvalAuto.Enabled {
		log.Warnf("eval_auto.enabled 已开启：每 %s 对案例集 %d 自动发起真实 LLM 评测（额度消耗面，盯 bianque_eval_auto_total 与 bq_eval_run 趋势）",
			cfg.EvalAuto.Interval.Std(), cfg.EvalAuto.SetID)
	}
}

// warnLLMPricing 定价完备性提示（台账 §4.3 #19 成本完备性）。
//
// 生效定价未覆盖在用模型时启动 WARN：「价格未知」此前**静默记 0**，运维在控制台
// 看到的是「成本 0」，无从知道是「没花钱」还是「没计价」。启动期点名，比等账单
// 出来发现是空的早一个数量级。
//
// 判据面与运行期计价同源（scheduler.UnpricedModels = 「只认运维显式配过的键」+
// 上游归一化查价）：两处口径漂移过一次，就足以让运维对着两个互相矛盾的结论排查。
//
// mock 模式跳过：mock 调用不计真实成本，提示是噪声。
func warnLLMPricing(ctx context.Context, settingsSvc *service.SettingsSvc, log logx.Logger) {
	st, err := settingsSvc.GetLLM(ctx)
	if err != nil || st == nil || st.Mock {
		return
	}
	var models []string
	for _, p := range st.Profiles {
		models = append(models, p.Model, p.FallbackModel)
	}
	if len(models) == 0 {
		return
	}
	pricing := make(map[string]scheduler.ModelPricing, len(st.Pricing))
	for name, p := range st.Pricing {
		pricing[name] = scheduler.ModelPricing{InputPerM: p.InputPerM, OutputPerM: p.OutputPerM}
	}
	missing := scheduler.UnpricedModels(pricing, models)
	if len(missing) == 0 {
		return
	}
	log.Warnf("llm 定价未覆盖在用模型 %v：这些模型的调用成本将记 0（价格未知≠免费）——补 llm.pricing 键或设置页「模型定价」", missing)
}

// checkInsecureSecrets 示例密钥同源闸（2026-09-22 安全批 → 2026-10-23 升级为**阻断**）。
//
// 此前只 WARN：仓库里的 e2e 示例值被原样带上生产，等于把「自签 admin token / 伪造告警」
// 的能力公开。而角色对账对「查无此人」是 fail-open（角色照 JWT claim 走）⇒ 密钥一旦
// 公开，伪造者自签 {"sub":"nobody","role":"admin"} 即完全接管，**没有第二道闸**。
//
// 处置：**cluster 模式（部署形态）拒启**；standalone（本地单机/零依赖）保留告警
// ——本地联调合法地用示例值。明知故犯可显式开 security.allow_example_secrets。
func checkInsecureSecrets(cfg *conf.Config, log logx.Logger) error {
	leaks := cfg.ExampleSecretLeaks()
	if len(leaks) == 0 {
		return nil
	}
	msg := "配置沿用了仓库内的示例密钥：" + strings.Join(leaks, "；") +
		" —— 任何拿到仓库的人都能自签 admin token / 伪造告警（生产须经环境变量注入真实密钥）"
	// 拒启条件 = **auth 启用**（此时密钥是承重的）：auth 关着时签名密钥不参与任何
	// 校验（本地单机形态 API 全放行），示例值不构成风险面，只告警。
	// auth 开着 + 沿用示例密钥 = 任何拿到仓库的人可自签 admin token ⇒ 拒启。
	if cfg.AuthEnabled() && !cfg.Security.AllowExampleSecrets {
		return errors.New(msg + "；鉴权开启时拒绝启动（确认要用可显式置 security.allow_example_secrets=true）")
	}
	log.Warnf("%s", msg+"（当前仅告警）")
	return nil
}

// schedulerStepTimeoutOverrides conf 时长映射 → 引擎 Deps 时长（批次一百八十动态超时）。
func schedulerStepTimeoutOverrides(m map[string]conf.Duration) map[string]time.Duration {
	out := make(map[string]time.Duration, len(m))
	for k, v := range m {
		out[k] = time.Duration(v)
	}
	return out
}

// newRunbookSvcWithBudget runbook 提炼服务构造+辅助调用预算闸装配（批次二百八十三；
// Deps 字面量内不便多行装配，抽薄构造）。
func newRunbookSvcWithBudget(db *gorm.DB, models *llm.ModelRouter, b *llm.AuxBudget) *service.RunbookSvc {
	svc := service.NewRunbookSvc(db, models)
	svc.SetAuxBudget(b)
	return svc
}

// expirySuffix 授权到期提示后缀（永久授权为空串）——启动日志里一眼看出
// 「这份授权还剩多久」，不必再去翻 license 文件。
func expirySuffix(st license.Status) string {
	if st.ExpiresAt == nil || st.ExpiresAt.IsZero() {
		return "，永久授权"
	}
	return "，到期 " + st.ExpiresAt.Format("2006-01-02")
}
