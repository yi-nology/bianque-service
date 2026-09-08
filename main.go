// bianque —— 麒麟智能运维多智能体平台（Phase① 骨架，见 docs/PHASE1_PLAN.md）。
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	hertzapp "github.com/cloudwego/hertz/pkg/app"
	"github.com/nats-io/nats.go"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/common/expfmt"

	"git.enjoye.top/enjoydream/agentkit/knowledge/rag"
	agentkitmcp "git.enjoye.top/enjoydream/agentkit/mcp"
	"git.enjoye.top/enjoydream/agentkit/obsx"
	"git.enjoye.top/enjoydream/ekit/bootstrap"
	"git.enjoye.top/enjoydream/ekit/hertz/health"
	mw "git.enjoye.top/enjoydream/ekit/middleware"
	"git.enjoye.top/enjoydream/ekit/observability/logx"
	einomodel "github.com/cloudwego/eino/components/model"

	agentkitworker "git.enjoye.top/enjoydream/agentkit/worker"
	bianqueconsole "git.enjoye.top/enjoydream/bianque/internal/console"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"

	"git.enjoye.top/enjoydream/bianque/internal/cluster"
	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/engine/dispatch"
	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/engine/runner"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	enginetools "git.enjoye.top/enjoydream/bianque/internal/engine/tools"
	"git.enjoye.top/enjoydream/bianque/internal/handlers"
	"git.enjoye.top/enjoydream/bianque/internal/llm"
	"git.enjoye.top/enjoydream/bianque/internal/logredact"
	"git.enjoye.top/enjoydream/bianque/internal/metrics"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service"
	"git.enjoye.top/enjoydream/bianque/internal/skills"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/hertz/pkg/app/server"
)

// version 由构建注入：-ldflags "-X main.version=$(VERSION)"。
var version = "dev"

func main() {
	log := logx.NewSlogLogger("bianque")

	// -mint <user>：签发 JWT 后退出（dev 便利；生产由 passport 签发）。
	if len(os.Args) > 2 && os.Args[1] == "-mint" {
		cfg, err := conf.LoadFrom(envFlagValue())
		if err != nil {
			log.Errorf("配置加载失败: %v", err)
			return
		}
		a := bianqueauth.New(bianqueauth.Config{
			Enabled: true, JWTSecret: cfg.Auth.JWTSecret, TokenTTL: cfg.Auth.TokenTTL.Std(), User: cfg.Auth.User,
		})
		tok, err := a.Mint(os.Args[2])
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

	// ── 引擎装配 ──
	reg, err := agents.LoadFS(cfg.Scheduler.MaxDepth)
	if err != nil {
		return fmt.Errorf("agent 注册表校验失败: %w", err)
	}
	grd := dispatch.NewGuard(reg, cfg.Scheduler.MaxDepth)

	models, err := llm.NewModelRouter(rootCtx, cfg)
	if err != nil {
		return fmt.Errorf("模型链装配失败: %w", err)
	}
	if models.Mock() {
		log.Warnf("LLM 处于 mock 模式（%s=1 或未配置 API Key/模型）：意图走关键词表，agent 回复为占位报告", llm.MockEnv)
	}

	var pool *agentkitmcp.Pool
	if len(cfg.MCP.Servers) > 0 {
		var cfgs []agentkitmcp.ServerConfig
		for name, sc := range cfg.MCP.Servers {
			if !sc.IsEnabled() {
				log.Warnf("MCP server %s 已禁用（enabled=false），相关 agent 将走降级路径", name)
				continue
			}
			command := sc.Command
			if sc.CWD != "" && len(command) > 0 { // agentkit ServerConfig 无 CWD：用 sh -c 包装
				joined := fmt.Sprintf("cd %s && exec %s", sc.CWD, joinArgs(command))
				command = []string{"/bin/sh", "-c", joined}
			}
			cfgs = append(cfgs, agentkitmcp.ServerConfig{
				Name: name, Command: command, Env: sc.Env, Timeout: sc.Timeout.Std(),
			})
		}
		if len(cfgs) > 0 {
			pool = agentkitmcp.NewPool(cfgs...)
		}
	}

	bus := eventbus.New()
	skillLib, err := skills.Load()
	if err != nil {
		return fmt.Errorf("技能库加载失败: %w", err)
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

	rnr := runner.NewRunner(reg, pool, models).WithSkills(skillLib).WithBuiltinTools(builtin)

	intent, err := scheduler.NewIntentRouter(intentModel(models), reg.Routing())
	if err != nil {
		return fmt.Errorf("意图路由装配失败: %w", err)
	}

	// NATS 事件外发（可选）：cluster 模式配置 nats.url 时，bq_event 全量镜像到 NATS。
	var nc *nats.Conn
	if cfg.NATS.URL != "" {
		var err error
		nc, err = nats.Connect(cfg.NATS.URL, nats.Timeout(5*time.Second))
		if err != nil {
			return fmt.Errorf("NATS 连接失败: %w", err)
		}
		app.AddResource("nats", func(ctx context.Context) error {
			nc.Flush()
			nc.Close()
			return nil
		})
		log.Infof("NATS 已连接: %s（事件外发启用）", logredact.Redact(cfg.NATS.URL))
	}

	approvals := service.NewApprovalSvc(db, bus, cfg.Approval.Timeout.Std(), cfg.Approval.Secret).
		WithNotifier(service.NewNotifier(cfg.Notify.URL, cfg.Notify.Channel, cfg.Notify.BaseURL))
	if cfg.Approval.FastTrack.Enabled { // N2：低风险短超时档；关闭时保持 Phase② 语义
		approvals = approvals.WithFastTrack(cfg.Approval.FastTrack.Timeout.Std(), cfg.Approval.FastTrack.MaxRisk)
		log.Infof("审批快速通道已启用: max_risk=%d timeout=%s",
			cfg.Approval.FastTrack.MaxRisk, cfg.Approval.FastTrack.Timeout.Std())
	}
	if cfg.Notify.URL != "" {
		log.Infof("审批 IM 推送已启用: channel=%s", cfg.Notify.Channel)
	}
	sched := scheduler.New(scheduler.Deps{
		DB: db, Reg: reg, Guard: grd, Runner: rnr, Bus: bus, Intent: intent, Gate: approvals, Pool: pool,
	})
	obsCtx := obsx.InitLLMObservability(rootCtx, log, obsx.Options{
		SlowThreshold: 30 * time.Second,
		OnUsage: func(component, model, stage string, prompt, completion int) {
			log.Infof("llm usage: component=%s model=%s stage=%s prompt=%d completion=%d",
				component, model, stage, prompt, completion)
			metrics.ObserveLLM(model, stage, prompt, completion) // E2: tokens 指标（单案例成本可核算）
		},
	})
	// ── 集群装配（worker 拉起语义：副本写库，leader 轮询认领编排）──
	instanceID := cfg.Cluster.InstanceID
	if instanceID == "" {
		instanceID, _ = os.Hostname()
	}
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

	sessions := service.NewSessionSvc(db, sched, obsCtx)
	dispatcher := service.NewDispatcher(db, sched, instanceID, isLeader)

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
	health.RegisterHealthRoutes(h, health.WithCheckers(health.NamedDBChecker("db", sqlDB)))
	handlers.Register(h, handlers.Deps{DB: db, Sessions: sessions, Approvals: approvals, Bus: bus})

	// E2 Prometheus 抓取端点（文本协议直出；DefaultMiddleware SkipPaths 已对其免日志）。
	h.GET("/metrics", func(ctx context.Context, c *hertzapp.RequestContext) {
		mfs, err := prometheus.DefaultGatherer.Gather()
		if err != nil {
			c.JSON(500, map[string]any{"code": 500, "message": "metrics gather: " + err.Error()})
			return
		}
		format := expfmt.NewFormat(expfmt.TypeTextPlain)
		c.Header("Content-Type", string(format))
		enc := expfmt.NewEncoder(c, format)
		for _, mf := range mfs {
			if err := enc.Encode(mf); err != nil {
				break
			}
		}
	})

	app.AddResource("hertz", func(ctx context.Context) error { return h.Shutdown(ctx) })
	app.AddResource("db", func(ctx context.Context) error { return sqlDB.Close() })
	app.AddResource("mcp-pool", func(ctx context.Context) error {
		if pool != nil {
			pool.Close()
		}
		return nil
	})

	// 后台任务：审批到期扫描（与会话级 AfterFunc 双保险）+ 事件落库（bq_event 单写者）。
	app.GoBackground("dispatcher", dispatcher.Loop)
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
	// 审批中断恢复（实弹缺口）：approved 未核销的单据重入执行尾段；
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
			}
		}
	})
	// K1 知识飞轮：会话 succeeded 后归档进 knowledge/cases/（rag.Rescan 增量索引）。
	if cfg.IsFlywheel() {
		if err := os.MkdirAll(cfg.Knowledge.Dir+"/cases", 0o755); err != nil {
			log.Warnf("知识 cases 目录创建失败: %v", err)
		}
		app.GoBackground("knowledge-flywheel", func(ctx context.Context) {
			ch, stop := bus.Subscribe(ctx)
			defer stop()
			for ev := range ch {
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
				doc := fmt.Sprintf("# 案例 %s：%s\n\n- 会话：%s（入口 %s，主机 %s）\n- 状态：%s\n\n## 处理报告\n\n%s\n",
					sess.CaseID, sess.Title, sess.SessionID, sess.Entry, sess.Host, sess.Status, sess.FinalReport)
				if werr := os.WriteFile(cfg.Knowledge.Dir+"/cases/"+sess.CaseID+".md", []byte(doc), 0o644); werr == nil && kbLocal != nil {
					kbLocal.Rescan()
					log.Infof("知识飞轮归档: knowledge/cases/%s.md", sess.CaseID)
				}
			}
		})
	}

	app.GoBackground("event-writer", func(ctx context.Context) {
		ch, stop := bus.Subscribe(ctx)
		defer stop()
		for ev := range ch {
			stepID := ev.StepID
			if err := repo.InsertEvent(ctx, db, &model.Event{
				SessionID: ev.SessionID, CaseID: ev.CaseID, StepID: stepID,
				Type: ev.Type, Level: ev.Level, Payload: mustJSON(ev.Payload), CreatedAt: ev.OccurredAt,
			}); err != nil {
				log.Errorf("事件落库失败: %v", err)
			}
			// NATS 外发（跨副本/外部订阅者）：subject 按会话分区，事件 ID 单调。
			if nc != nil {
				if data, err := json.Marshal(map[string]any{
					"id": ev.ID, "type": ev.Type, "level": ev.Level,
					"case_id": ev.CaseID, "payload": ev.Payload, "occurred_at": ev.OccurredAt,
				}); err == nil {
					_ = nc.Publish(fmt.Sprintf("bianque.session.%s", ev.SessionID), data)
				}
			}
		}
	})

	// E2 指标采集：事件订阅驱动（会话终态/审批生命周期），引擎零侵入。
	app.GoBackground("metrics-writer", func(ctx context.Context) {
		ch, stop := bus.Subscribe(ctx)
		defer stop()
		for ev := range ch {
			switch ev.Type {
			case eventbus.EventIntentRouted:
				source, _ := ev.Payload["source"].(string)
				priority, _ := ev.Payload["priority"].(string)
				target, _ := ev.Payload["target"].(string)
				metrics.ObserveIntent(source, priority, target)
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

func joinArgs(args []string) string {
	out := ""
	for i, a := range args {
		if i > 0 {
			out += " "
		}
		out += "'" + a + "'"
	}
	return out
}

func mustJSON(v any) json.RawMessage {
	data, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage("{}")
	}
	return data
}
