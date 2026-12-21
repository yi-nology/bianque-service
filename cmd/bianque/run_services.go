// run_services.go — 服务平面装配段（自 run.go runApp 拆出，第二轮）：审批/通知、NATS
// 外发、可观测 callbacks+leader 选举、身份面、附件面、定价/合议门、资产盘点、自动化+
// 告警、会话平面与 settings 热更接线。runApp 只保序编排；各段注释契约随段迁移。
package main

import (
	"context"
	cryptorand "crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"

	"github.com/cloudwego/eino/callbacks"
	einomodel "github.com/cloudwego/eino/components/model"
	"github.com/nats-io/nats.go"
	akllm "github.com/oagentkit/llm"
	"github.com/oagentkit/llm/obsx"
	agentkitworker "github.com/oagentkit/queue/worker"
	"github.com/oekit/bootstrap"
	"github.com/oekit/gormx/tenant"
	"github.com/oekit/logx"
	"github.com/oekit/timertask"
	tredis "github.com/oekit/timertask/redis"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/cluster"
	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/credentials"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/llm"
	"git.enjoye.top/enjoydream/bianque/internal/mcpclient"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/search"
	"git.enjoye.top/enjoydream/bianque/internal/service"
	"github.com/oagentkit/guardx/logredact"
	agentkitmcp "github.com/oagentkit/mcpkit/mcp"
	"github.com/yi-nology/goagent-kernel/eventbus"
)

// setupNotifyApprovals 通知器单实例共享 + 审批服务：审批/自动化/身份违规/链 notify 同一
// url/channel 配置；Notifier 无状态——url/channel/baseURL/client 只读，url 空=send 内部
// 空操作。fast-track（N2）低风险短超时档，关闭时保持 Phase② 语义。
func setupNotifyApprovals(cfg *conf.Config, db *gorm.DB, bus *eventbus.Bus,
	log logx.Logger) (*service.Notifier, *service.ApprovalSvc) {
	notify := service.NewNotifier(cfg.Notify.URL, cfg.Notify.Channel, cfg.Notify.BaseURL)
	notify.SetSessionReports(cfg.Notify.SessionReportsOn()) // 终态报告卡开关（settings 页可热改）
	approvals := service.NewApprovalSvc(db, bus, cfg.Approval.Timeout.Std(), cfg.Approval.Secret).
		WithNotifier(notify)
	approvals.SetRequireSeparateApprover(cfg.Approval.RequireSeparateApprover)
	approvals.SetAskTimeout(cfg.Approval.AskUserTimeout.Std()) // ask_user 提问窗（批次二百五十一，缺省 5m）
	if cfg.Approval.FastTrack.Enabled {
		approvals = approvals.WithFastTrack(cfg.Approval.FastTrack.Timeout.Std(), cfg.Approval.FastTrack.MaxRisk)
		log.Infof("审批快速通道已启用: max_risk=%d timeout=%s",
			cfg.Approval.FastTrack.MaxRisk, cfg.Approval.FastTrack.Timeout.Std())
	}
	if cfg.Notify.URL != "" {
		log.Infof("审批 IM 推送已启用: channel=%s", cfg.Notify.Channel)
	}
	return notify, approvals
}

// connectNATS NATS 事件外发（可选）：cluster 模式配置 nats.url 时，bq_event 全量镜像到
// NATS。无限重连：镜像是有损总线之外的可靠外发面，连接闪断（重连窗耗尽即永久 CLOSED、
// 外发静默全灭，实弹审计）后必须自愈。
func connectNATS(cfg *conf.Config, app *bootstrap.App, log logx.Logger) (*nats.Conn, error) {
	if cfg.NATS.URL == "" {
		return nil, nil
	}
	nc, err := nats.Connect(cfg.NATS.URL, nats.Timeout(5*time.Second), nats.MaxReconnects(-1))
	if err != nil {
		return nil, ekiterrors.Wrap(err, "NATS 连接失败")
	}
	app.AddResource("nats", func(ctx context.Context) error {
		_ = nc.Flush()
		nc.Close()
		return nil
	})
	log.Infof("NATS 已连接: %s（事件外发启用）", logredact.Redact(cfg.NATS.URL))
	return nc, nil
}

// setupObservability 可观测 callbacks（单次注册，InitCallbacks 会整体替换 ctx 上的
// handler 集）+ cluster 模式 leader 选举：
// ① UsageHandler——单次 LLM 调用完整用量（含 cached/reasoning tokens、finish_reason、
//
//	耗时），汇总日志 + E2 指标 + llm_usage 事件 + 会话汇总列同走一个 sink（agentkit
//	v0.10.12 起 obsx.OnUsage 五数字回调退役，记账统一出口在 callbacks 侧；stage 口径
//	=agent slug）；非 agentrun 的直连调用（意图/合议/压缩等）走本路；
//
// ② obsx TracingHandler——纯调用日志/慢调用告警（v0.10.12 后不再承担记账）。
// agentrun（ReAct）开流后走 runner 的 OnUsage 通道（WithUsageSink 同一 sink）——
// 流式 OnEnd 拿不到 StreamReader 用量，两路互斥不双计（agentkit v0.10.36）。
// leader：副本写库、leader 轮询认领编排（isLeader 缺省恒真=standalone）。
func setupObservability(rootCtx context.Context, cfg *conf.Config, app *bootstrap.App, log logx.Logger,
	sqlDB *sql.DB, instanceID string, usageSink func(llm.UsageRecord)) (context.Context, func() bool, error) {
	// ③ Generation span 出口（批次五百九十三）：**上游 obsx 实现**
	// （oagentkit/llm v0.27.0，issue #216）——四路回调/流式异步排空/Langfuse
	// 词表都在上游；本仓只注入三样宿主语义：
	//   Sanitize  = 本仓脱敏面（logredact→pii；上游不引宿主 PII 库）
	//   Labels    = 归因标签（账本与 trace 读同一份快照，晚定型模型名不会分叉）
	//   ModelName = 选链后实际模型名（eino 回调的 Config.Model 常缺）
	// 只在 otel 真启用时注册——otel 关时连消息序列化都不做（span 恒 noop 也不该
	// 付序列化成本）。
	//
	// 显性化纪律（「配置齐即激活须显性化」的同款要求）：采集开关的两个方向都要留痕，
	// 否则「Langfuse 里为什么没有正文」和「我明明关了为什么有正文」都无从判断。
	handlers := []callbacks.Handler{
		llm.NewUsageHandler(usageSink),
		obsx.NewTracingHandler(log, obsx.Options{SlowThreshold: 30 * time.Second}),
	}
	otelOn := cfg.OTel.Enable && cfg.OTel.Endpoint != ""
	capture := cfg.OTel.CaptureContentOn()
	switch {
	case otelOn && capture:
		log.Warnf("otel 正文采集已开启（capture_content=true）：LLM prompt/completion 与工具参数/结果进入 trace store（已脱敏，单条≤%d 字符）", cfg.OTel.ContentCapChars())
	case otelOn:
		log.Infof("otel 已启用但 capture_content=false：Langfuse/Jaeger 只有元数据（模型/token/耗时），不含 prompt/completion 正文")
	case capture:
		log.Warnf("otel.capture_content=true 但 otel.enable/endpoint 未启用：正文采集不生效（配置错位）")
	}
	if otelOn {
		handlers = append(handlers, obsx.NewOTelGenerationHandler(obsx.GenTraceOptions{
			CaptureContent:  capture,
			MaxChars:        cfg.OTel.ContentCapChars(),
			Sanitize:        llm.SanitizeTraceText,
			Labels:          akllm.UsageLabelsFrom,
			AttributePrefix: "bq",      // bq.session_id / bq.case_id / bq.agent / bq.step_id
			SystemName:      "bianque", // gen_ai.system
			ModelName: func(ctx context.Context) string {
				// 选链回填的实际模型名（归因面）；空=上游回落组件标识。
				if a, ok := llm.AttributionFrom(ctx); ok {
					return a.Model
				}
				return ""
			},
		}))
	}
	// dispatcher 观测 ctx 同样豁免（批733：分派循环的受众是全库待认领会话，
	// 认领走 Raw CTE 本不经回调，但其恢复/推进写面经 GORM——治理面显式跨用户）。
	obsCtx := llm.WithCallbacksUsage(tenant.WithoutScope(callbacks.InitCallbacks(rootCtx, nil, handlers...)))
	isLeader := func() bool { return true }
	if cfg.Mode == "cluster" {
		ls := cluster.NewPGLeaseStore(sqlDB)
		if err := ls.Migrate(rootCtx); err != nil {
			return obsCtx, isLeader, ekiterrors.Wrap(err, "租约表迁移失败")
		}
		elector := agentkitworker.NewLeaderElector(ls, "bianque-leader", instanceID, 10*time.Second, 3*time.Second,
			agentkitworker.WithOnGained(func() { log.Infof("已获得 leader（instance=%s）", instanceID) }),
			agentkitworker.WithOnLost(func() { log.Warnf("leader 失去（instance=%s）", instanceID) }),
		)
		elector.Start(rootCtx)
		app.AddResource("leader-elector", func(ctx context.Context) error {
			// queue v0.13：Stop() 收编为 Close(ctx) error 生命周期契约
			// （幂等；ctx 为契约参数，等待目标仍是自己那一轮生命周期）。
			return elector.Close(ctx)
		})
		isLeader = elector.IsLeader
	}
	return obsCtx, isLeader, nil
}

// setupAuthn 身份面（spec 2026-09-21）：登录/注册签发依赖 JWT 全局态。未配置 jwt_secret
// 时每次启动随机生成——密钥不可伪造（防匿名面伪造 admin token 越权），代价是重启后已
// 签发 token 失效（匿名身份锚 client_id 不受影响，登录用户重登即可）。2026-09-22 安全批：
// auth.enabled 缺省翻转为 true（三态），standalone 缺密钥不再拒启（随机密钥兜底），
// cluster 模式仍要求显式共享密钥（conf.validate）。
// XFF 可信反代网段：clientIP/accesslog 共用（缺省空=不信任 X-Forwarded-For，直连场景
// 伪造 XFF 可重置匿名 IP 配额；反代部署在 conf security.trusted_proxies 声明反代地址）。
func setupAuthn(cfg *conf.Config, log logx.Logger) (*bianqueauth.Authenticator, []string, error) {
	jwtSecret := cfg.Auth.JWTSecret
	if jwtSecret == "" {
		buf := make([]byte, 32)
		if _, err := cryptorand.Read(buf); err != nil {
			return nil, nil, ekiterrors.Wrap(err, "随机 jwt 密钥生成失败")
		}
		jwtSecret = hex.EncodeToString(buf)
		if cfg.AuthEnabled() {
			log.Warnf("auth.enabled=true 且 jwt_secret 未配置：已生成本次进程随机密钥，重启后登录态将失效（生产建议配置以保持登录态）")
		}
	}
	if !cfg.AuthEnabled() {
		log.Warnf("auth.enabled=false：API 无鉴权（含凭证/设置/链执行等管理面），仅限本机或受信网络使用")
	}
	// 可信反代网段清单原样交给上游 oekit/pkg/convert 的解析入口：裸 IP 归一为
	// 单主机网段（IPv4 /32、IPv6 /128）、非法条目降级为不信任，都在解析侧完成。
	//
	// 本仓此前自持一份归一逻辑（conf.TrustedProxyCIDRs），把裸 IP 一律拼 "/32"
	// ——IPv6 裸 IP 因此被归一成 /32 网段、永不匹配（配置不生效且无告警）。
	trustedProxies := cfg.Security.TrustedProxies
	authn := bianqueauth.New(bianqueauth.Config{
		Enabled: cfg.AuthEnabled(), JWTSecret: jwtSecret,
		TokenTTL: cfg.Auth.TokenTTL.Std(), User: cfg.Auth.User,
	})
	return authn, trustedProxies, nil
}

// newAttachmentSvc 会话附件面（批次八十三，spec COMPETENCE_UPLIFT_SPEC §2）：conf 翻译为
// 装配参数（service 不上溯 conf——依赖方向红线）；调度器注入面 + 会话服务绑定面共用
// 同一实例。
func newAttachmentSvc(cfg *conf.Config, db *gorm.DB) *service.AttachmentSvc {
	return service.NewAttachmentSvc(db, service.AttachmentConfig{
		Dir:            cfg.Attachments.Dir,
		MaxFileBytes:   int64(cfg.Attachments.MaxFileMB) * 1024 * 1024,
		MaxFiles:       cfg.Attachments.MaxFilesPerMessage,
		InjectMaxBytes: cfg.Attachments.InjectMaxKB * 1024,
		Enabled:        cfg.AttachmentsOn(),
	})
}

// buildPricing 定价表（可选）：conf llm.pricing → llm_usage 落库时计价并累加会话 cost_usd。
func buildPricing(cfg *conf.Config) map[string]scheduler.ModelPricing {
	pricing := make(map[string]scheduler.ModelPricing, len(cfg.LLM.Pricing))
	for name, p := range cfg.LLM.Pricing {
		pricing[name] = scheduler.ModelPricing{InputPerM: p.InputPerM, OutputPerM: p.OutputPerM}
	}
	return pricing
}

// buildJudgeFlows 结论合议层按流开关（spec 2026-09-15-verdict-judge-design）：flows 列表 → 集合门。
func buildJudgeFlows(cfg *conf.Config) map[string]bool {
	judgeFlows := map[string]bool{}
	for _, f := range cfg.VerdictJudge.Flows {
		judgeFlows[f] = true
	}
	return judgeFlows
}

// setupInventory 资产盘点（技能/MCP 独立管理页；mode 写回后走 experts.Reload 热生效）+
// 插件总览的凭证类型归属面。MCP 连接态探针（批次五十六 B 状态面）：惰性协议 ping
// （5s 预算，未建连=unknown 不强拉建连；清单页即时返回不阻塞）；OAuth（批次五十六 C）：
// 探活 401 → 授权单挂 URL，状态转 authorization_required——OAuth server 走真实建连探测
// （授权必需态只有 Initialize 撞 401 才暴露）。
func setupInventory(rootCtx context.Context, cfg *conf.Config, db *gorm.DB, bus *eventbus.Bus,
	effectiveMCP map[string]conf.MCPServer, poolFn func() *agentkitmcp.Pool, oauthMgr *mcpclient.OAuthManager,
	lineageHub *service.LineageHub, experts *service.ExpertSvc, credReg *credentials.Registry,
	credStore *credentials.Store) *service.InventorySvc {
	inventory := service.NewInventorySvc(&snapStore, effectiveMCP, cfg.Experts.Dir, db, bus)
	inventory.SetLineageHub(lineageHub)
	// 探针经池持有者 provider 每次读取（批次一百八十七：治理激活/热换面后新池即被探测；
	// poolFn 返回 nil=未装配/无 enabled server，状态列全 unknown 不误报）。
	inventory.SetMCPStatusProvider(func(ctx context.Context, server string) mcpclient.ServerStatus {
		p := poolFn()
		if p == nil {
			return mcpclient.ServerStatus{Status: "unknown"}
		}
		// OAuth server 走真实建连探测；其余 server 惰性 ping（未建连=unknown 不强拉建连）。
		// Auth 判定用 boot 有效视图：Auth 来自定义（conf/decl），治理覆盖不改它。
		var st mcpclient.ServerStatus
		if effectiveMCP[server].Auth != nil {
			st = mcpclient.ProbeServerStatusDial(ctx, p, server)
		} else {
			st = mcpclient.ProbeServerStatus(ctx, p, server)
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
	// MCP 主动探测（批次三百二十四，对标 octop probe 调试闭环）：真实建连
	//（ProbeServerStatusDial）+ 目录工具明细（pool.Tools → eino Info：描述/输入
	// schema；风险级复用探测注解表）。目录有缓存（agentkit 每连接仅首次线上
	// ListTools），重复探测廉价；OAuth 401 → authorization_required+授权 URL 与
	// 惰性探针同口径（HandleAuthRequired 单源）。
	inventory.SetMCPProbeProvider(func(ctx context.Context, server string) service.McpProbeResult {
		start := time.Now()
		p := poolFn()
		if p == nil {
			return service.McpProbeResult{Status: "unknown"}
		}
		st := mcpclient.ProbeServerStatusDial(ctx, p, server)
		if st.Status == "failed" && oauthMgr != nil {
			if url, ok := oauthMgr.HandleAuthRequired(server, st.Err); ok {
				st.Status = "authorization_required"
				st.AuthURL = url
				st.LastError = ""
				st.FailureKind = ""
			}
		}
		res := service.McpProbeResult{
			Status: st.Status, LastError: st.LastError, FailureKind: st.FailureKind,
			ToolCount: st.ToolCount, AuthURL: st.AuthURL,
			ElapsedMs: time.Since(start).Milliseconds(),
		}
		if st.Status != "connected" {
			return res
		}
		// 工具明细：connected 才列举（失败面已由探测带回，不再叠加目录错误）。
		tr, terr := p.Tools(ctx, []agentkitmcp.ToolSpec{mcpclient.ToolSpecAllFor(server)})
		if terr != nil {
			return res // 调用方取消类错误：状态面已足够，明细放弃
		}
		if _, bad := tr.Failed[server]; bad {
			return res // server 级失败被容忍进 Failed：connected 判定已在上游纠偏，此处防御
		}
		for _, t := range tr.Tools {
			info, ierr := t.Info(ctx)
			if ierr != nil || info == nil {
				continue
			}
			d := service.McpToolDetail{Name: info.Name, Description: info.Desc, Risk: st.Risks[info.Name]}
			if info.ParamsOneOf != nil {
				if js, jerr := info.ToJSONSchema(); jerr == nil && js != nil {
					if raw, merr := json.Marshal(js); merr == nil {
						d.InputSchema = string(raw)
					}
				}
			}
			res.Tools = append(res.Tools, d)
		}
		sort.Slice(res.Tools, func(i, j int) bool { return res.Tools[i].Name < res.Tools[j].Name })
		if res.ToolCount == 0 {
			res.ToolCount = len(res.Tools)
		}
		return res
	})
	inventory.SetReload(func() error { _, _, err := experts.Reload(rootCtx); return err })
	// MCP 工具指标启动预播种（批次五十六 C 收尾）：带 label 的 Vec 指标首样本前
	// 不出现在 /metrics（client_golang 语义）——按血缘授予面（确定部署清单）播 0 值
	// 序列，t0 即完整可见（告警 absent()/看板无空窗）。
	inventory.PreseedMCPToolMetrics()
	// MCP 预热（批七百零七）：新池惰性建连，首个会话不该付冷启动代价
	go inventory.WarmupMCPServers(context.Background())
	// 插件总览（插件化可视化页）：包凭证类型归属 + requires_credentials 满足态。
	inventory.SetPackCredentialTypes(credReg.PackTypes)
	inventory.SetCredentialMissing(func(types []string) []string { return credStore.MissingTypes(rootCtx, types) })
	inventory.SetResync(experts.Resync)
	return inventory
}

// setupSessionsPlane 会话平面：会话服务构造与附件绑定、未绑定附件清扫、凭证 per-use
// 归因、webhook 事件源（批次八十四，spec COMPETENCE_UPLIFT_SPEC §3；留痕 7 天启动清扫）、
// 人审钳制与 dispatcher。
func setupSessionsPlane(rootCtx context.Context, cfg *conf.Config, app *bootstrap.App, db *gorm.DB, sched *scheduler.Scheduler,
	approvals *service.ApprovalSvc, attSvc *service.AttachmentSvc, credSvc *service.CredentialSvc,
	memorySvc *service.MemorySvc, instanceID string, isLeader func() bool,
	log logx.Logger) (*service.SessionSvc, *service.WebhookSvc, *service.Dispatcher) {
	sessions := service.NewSessionSvc(db, sched, approvals).WithDefaultMode(cfg.Approval.DefaultMode)
	// #26 审批退回重跑：approval→session 方向走回调注入（避免 service 包环）。
	approvals.SetReworkFunc(func(ctx context.Context, approvalID, targetNode, note, by string) (bool, error) {
		return sessions.ReworkApproval(ctx, approvalID, targetNode, note, by)
	})
	sessions.SetAttachments(attSvc)
	sessions.WithModelProbe(func(ctx context.Context, name string, v service.Viewer) bool {
		// 选模写面校验（批次二百五十二；cred: 分支=批次二百五十七自带端点凭证
		// 存在/启用+对操作者可见——credentialVisibleTo 单源；执行期使用作用域另闸）。
		if strings.HasPrefix(name, llm.CredProfilePrefix) {
			return credSvc.LLMCredentialVisibleTo(ctx, strings.TrimPrefix(name, llm.CredProfilePrefix), v)
		}
		return sched.ModelProfileKnown(name)
	})
	// 未绑定附件清扫（先传后绑的孤儿面：上传后未随会话提交的行+盘上文件，超期即清）。
	app.GoBackground("attachment-sweep", func(ctx context.Context) {
		ctx = tenant.WithoutScope(ctx) // 批733豁免：后台=跨用户治理面（sweep/恢复/自动化的受众是全库行）
		if n, err := attSvc.SweepUnbound(ctx, time.Duration(cfg.Attachments.UnboundRetentionHours)*time.Hour); err != nil {
			log.Warnf("附件清扫失败: %v", err)
		} else if n > 0 {
			log.Infof("附件清扫：回收未绑定孤儿 %d 个", n)
		}
	})
	// 凭证 per-use 归因（凭证平面 P2）：会话 host 命中凭证实例名 → 会话级 credential_used 留痕。
	sessions.SetCredentialAudit(credSvc.EmitUsed)
	webhookSvc := service.NewWebhookSvc(db, sessions)
	webhookSvc.SetMemory(memorySvc) // sink=memory 事件→事实卡候选（批次九十一）
	app.GoBackground("webhook-event-prune", func(ctx context.Context) {
		ctx = tenant.WithoutScope(ctx) // 批733豁免：后台=跨用户治理面（sweep/恢复/自动化的受众是全库行）
		if n, err := webhookSvc.PruneEvents(ctx); err != nil {
			log.Warnf("事件源留痕清扫失败: %v", err)
		} else if n > 0 {
			log.Infof("事件源留痕清扫：回收 %d 条", n)
		}
	})
	// 分离的两半：决策面拦自批（approval_svc.Decide）+ 策略面钳制（人为会话强制 confirm，
	// 堵「自选 auto/full 让系统代批」的绕行——实弹审计 Critical）。机器身份会话不受钳制。
	//
	// ⚠️ 此处给的是**文件基座值**；DB 覆盖层（治理页改开关）的生效值在会话服务创建之后
	// 由 settingsSvc.AttachApprovalSeparation 首推覆盖（run.go）⇒ 两个执行面最终拿到
	// 同一个 base⊕DB 值，勿在此处再写第二套来源。
	sessions.SetEnforceHumanConfirm(cfg.Approval.RequireSeparateApprover)
	// dispatcher 的 ctx 需携带 obsx 可观测 callbacks（编排内的 LLM usage/trace 依赖它），
	// 见 background.go startAll 的 dispatcher 传入 obsCtx。max_inflight=单副本在飞编排
	// 上限（0=缺省 8；负=不限）。
	dispatcher := service.NewDispatcher(db, sched, instanceID, isLeader, log, cfg.Scheduler.MaxInflight)
	return sessions, webhookSvc, dispatcher
}

// setupAutomationAndAlerts 定时自动化（spec 2026-09-11-automation）+ 告警面：ekit
// timertask 双后端按模式装配——standalone=LocalBackend（单机定时器，内存预约，boot
// re-arm 重建）；cluster=RedisBackend（集群定时器，ZSet 分片 + Lua 原子 claim 多副本
// 单触发）。告警关联降噪+变更关联（批次九十一；窗口 0/名单空=关）。
func setupAutomationAndAlerts(cfg *conf.Config, app *bootstrap.App, db *gorm.DB,
	bus *eventbus.Bus, sessions *service.SessionSvc, notify *service.Notifier,
	log logx.Logger) (*service.AutomationSvc, *service.AlertSvc, *service.AlertRouteSvc) {
	autoSvc := service.NewAutomationSvc(db, bus, sessions, notify)
	alertSvc := service.NewAlertSvc(db, sessions, bus, cfg.Alert.WebhookToken, time.Duration(cfg.Alert.MergeWindow), cfg.Alert.MergeMax)
	alertRouteSvc := service.NewAlertRouteSvc(db, bus)
	alertSvc.SetCorrelation(time.Duration(cfg.Alert.CorrelateWindow), cfg.Alert.ChangeSources) // 关联降噪+变更关联
	alertSvc.SetLog(log)
	autoSvc.SetLog(log)
	autoSvc.SetMaxTotal(cfg.Automation.MaxTotal)
	autoSvc.SetOutcomeHook(func(a *model.Automation, sessionID, status, reason string, needsReview bool) error {
		return notify.AutomationOutcome(a, sessionID, status, reason, needsReview, fmt.Sprintf("%s/console#session=%s", cfg.Notify.BaseURL, sessionID))
	})
	// 手工会话终态报告卡（闭环第一公里）：notify.session_reports 开关（缺省开；url 空=不推）。
	// 开关走 notifier 实例（settings 页热改；初值由 SetSessionReports 随文件配置）。
	autoSvc.SetManualOutcomeHook(func(sessionID, title, entry, status, reason string, needsReview bool) error {
		if !notify.SessionReportsEnabled() {
			return nil // 关掉即按设计不推（可落标记）
		}
		return notify.SessionFinished(sessionID, title, entry, status, reason, needsReview)
	})
	// 连败健康告警（批681）：缺省只告警；auto_pause_on_failure 由规则级开关决定。
	autoSvc.SetHealthHook(func(a *model.Automation, streak, threshold int, autoPaused bool, lastReason string) error {
		return notify.AutomationHealth(a, streak, threshold, autoPaused, lastReason, cfg.Notify.BaseURL)
	})
	onAutoFailure := func(t *timertask.Task, err error) {
		// 批次五百三十六：卡片走可靠面，键带 t.ID（= auto:<automation>:<fireTS>，同一拍
		// 字节级一致）——重挂/多副本重复回调仍是一张卡，不同拍各自独立。
		if serr := notify.AutomationFailed(&model.Automation{ID: t.Param}, t.ID, fmt.Sprintf("%v", err)); serr != nil {
			log.Warnf("自动化触发失败卡片未送达（死信本身已由 timertask 留痕）: task=%s err=%v", t.ID, serr)
		}
	}
	if cfg.Mode == "cluster" {
		rdb := redis.NewUniversalClient(&redis.UniversalOptions{Addrs: []string{cfg.Redis.Addr}})
		app.AddResource("automation-redis", func(ctx context.Context) error { _ = rdb.Close(); return nil })
		autoSvc.SetBackend(tredis.NewRedisBackend("bianque.auto", rdb, autoSvc.HandleFire,
			timertask.WithOnFailure(onAutoFailure)))
		log.Infof("自动化调度已启用（集群定时器）: redis=%s", logredact.Redact(cfg.Redis.Addr))
	} else {
		autoSvc.SetBackend(timertask.NewLocalBackend(autoSvc.HandleFire, timertask.WithOnFailure(onAutoFailure)))
		log.Infof("自动化调度已启用（单机定时器）")
	}
	return autoSvc, alertSvc, alertRouteSvc
}

// attachSettingsRuntime settings 热更接线（spec 2026-09-20-console-settings-page）：
// 治理与通知组：执行侧就绪后推一遍「文件基座⊕DB 覆盖」（settings 页保存过则重启保持；
// 无覆盖时幂等重推文件值），此后设置页保存经各 setter 热生效；定价/超时热更执行侧
// （保存即经闭包换 scheduler 类型并热生效）；意图链热跟随：模型换装时以新路由器重建
// 意图 LLM 面（mock=确定性关键词模式），并同步调度器的意图模型名（llm_usage 归因/定价键）。
// 语义路由/公开检索热更（批次二百）：AttachRoutingControls 须先于 ApplyGovernance——
// boot 重放即把基座⊕DB 覆盖推到语义面与 SearXNG 端点（websearch boot 关闭=svc nil，
// 热更不可达，仅改 conf 重启面）。
func attachSettingsRuntime(rootCtx context.Context, settingsSvc *service.SettingsSvc,
	approvals *service.ApprovalSvc, sched *scheduler.Scheduler, notify *service.Notifier,
	intent *scheduler.IntentRouter, cfg *conf.Config, websearchSvc search.Service, log logx.Logger) {
	settingsSvc.AttachRoutingControls(
		func(enabled bool, minScore float64) {
			applySemanticGov(rootCtx, cfg, sched, enabled, minScore, log)
		},
		func(baseURL string, topK int) {
			if hc, ok := websearchSvc.(interface {
				UpdateEndpoint(baseURL string, topK int)
			}); ok {
				hc.UpdateEndpoint(baseURL, topK)
			}
		},
	)
	settingsSvc.AttachGovernance(approvals, sched, notify)
	// 执行侧闭包**先装后推**：AttachRuntimeAppliers 装完即重放 DB 覆盖层（定价 +
	// 超时）——覆盖层落库不随进程重启消失，boot 时执行侧只拿到文件基座，不重放
	// 就是「重启即静默回落」（成本恒 0 / 超时回基座）。顺序无关（重放绑在装配点），
	// 但先装后推能让后续 ApplyGovernance 的推送也落到已装的闭包上。
	settingsSvc.AttachRuntimeAppliers(
		rootCtx,
		func(pm map[string]service.ModelPrice) {
			sp := make(map[string]scheduler.ModelPricing, len(pm))
			for name, e := range pm {
				sp[name] = scheduler.ModelPricing{InputPerM: e.InputPerM, OutputPerM: e.OutputPerM}
			}
			sched.SetPricing(sp)
		},
		func(session, step time.Duration) { sched.SetTimeouts(session, step) },
	)
	settingsSvc.ApplyGovernance(rootCtx)
	settingsSvc.AttachIntentChain(func(r *llm.ModelRouter) error {
		var m einomodel.BaseChatModel
		if !r.Mock() { // mock 链不给意图——回落确定性关键词路径（原语义）
			m = r.For("intent")
		}
		if err := intent.SetChatModel(m); err != nil {
			return ekiterrors.Wrap(err, "意图链重建失败")
		}
		sched.SetIntentModel(r.ModelName("intent"))
		return nil
	})
}
