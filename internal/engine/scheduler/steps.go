package scheduler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime/debug"
	"strings"
	"sync/atomic"
	"time"

	"github.com/cloudwego/eino/components/tool"
	agentkitmcp "github.com/oagentkit/mcpkit/mcp"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/dispatch"
	"git.enjoye.top/enjoydream/bianque/internal/engine/runner"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/yi-nology/agent-harness/eventbus"
	"github.com/yi-nology/agent-harness/protocol"
)

// ── 单环节动态上限（批次一百八十：意图/目标驱动的超时决策）──

// stepTimeoutCtxKey 派发作用域的单环节上限载体：dispatchFlow 入口按 dec.Target 解析
// （内置重链缺省 → conf step_timeout_overrides 覆盖 → conv_mode=deep ×2）绑入 ctx，
// runAgentStep 与收敛文案统一从这里读，全局 StepTimeout 仍是缺省基线。
type stepTimeoutCtxKey struct{}

// builtinStepTimeoutOverrides 重链缺省放大（conf step_timeout_overrides 可覆盖）：
// 全节点扇出 ×k8sgpt 采集，15m 常不够——用户实弹 sess-1006-zuwudzux k8s-health
// 超时被强制收敛、整链失败。
var builtinStepTimeoutOverrides = map[string]time.Duration{
	"workflow/k8s-cluster-audit": 30 * time.Minute,
}

func resolveStepTimeout(d *Deps, sess *model.Session, target string) time.Duration {
	limit := d.StepTimeout
	if v, ok := builtinStepTimeoutOverrides[target]; ok {
		limit = v
	}
	if v, ok := d.StepTimeoutOverrides[target]; ok && v > 0 {
		limit = v // conf 显式覆盖 > 内置缺省
	}
	if sess.ConvMode == "deep" {
		limit *= 2 // 深诊模式上限放大（会话档位意图决策）
	}
	return limit
}

func withStepTimeout(ctx context.Context, d time.Duration) context.Context {
	if d <= 0 {
		return ctx
	}
	return context.WithValue(ctx, stepTimeoutCtxKey{}, d)
}

func stepTimeoutFromCtx(ctx context.Context) time.Duration {
	if v, ok := ctx.Value(stepTimeoutCtxKey{}).(time.Duration); ok {
		return v
	}
	return 0
}

// 环节执行原子：runAgentStep（建环节→Guard→派发→协议→落报告）与扇出子协程。
// 另含 MCP 工具取用与目标机性能快照采集。

// runFanoutChild 扇出子协程体（faultChain 子诊断 / patrolFlow 并行采集共用）：
// runAgentStep 失败降级为该子域的 degradedReport，panic 就地收敛——recoverPanic 只护
// HandleTask 主协程，扇出协程里的 panic（SDK 回调/事件载荷）若不接住会杀死整个进程，
// 所有在编会话（含 waiting_approval）同时搁浅。
func (e *flowEngine) runFanoutChild(ctx context.Context, sess *model.Session, parent *uint64, seq int,
	caller, slug, stepType, instruction string, depth int, opts ...stepOpt) (rep *protocol.Report) {
	defer func() {
		if r := recover(); r != nil {
			e.c.logf("session=%s 子环节 %s panic 就地收敛: %v\n%s", sess.SessionID, slug, r, debug.Stack())
			d := degradedReport(slug, fmt.Errorf("子环节 panic: %v", r))
			rep = &d
		}
	}()
	_, r, err := e.runAgentStep(ctx, sess, parent, seq, caller, slug, stepType, instruction, depth, nil, opts...)
	if err != nil || r == nil {
		d := degradedReport(slug, fmt.Errorf("子环节失败: %v", err))
		return &d
	}
	return r
}

// runAgentStep 创建环节 → Guard 校验 → 派发（stub/llm）→ 协议校验 → 落报告。
// 派发被拒：返回错误（不转述不降级）；LLM 运行失败：降级低置信占位（不阻塞聚合、不编造）。
// siblingInDomain 同域改派选家（批次五十三续）：路由表同 route_group、注册且启用中、
// kind=llm 的其他专家，按路由优先级（P0<P1<… 字典序即优先序）与 slug 稳定排序取首个；
// 无同域兄弟/失败者本身不可路由时返回空串（不改派）。
func (e *flowEngine) siblingInDomain(slug string) string {
	// 专家调度设计 2026-09-24：委托能力画像排序候选（无画像数据=优先级+slug 表序，与
	// 既有语义一致）。保留本薄壳：verdict/judge 兄弟选家等既有消费方不动。
	cands := e.c.dispatch().failoverCandidates(slug, map[string]bool{slug: true}, true)
	if len(cands) == 0 {
		return ""
	}
	return cands[0]
}

// stepOpt runAgentStep 可选参数（variadic 保持 14 个既有调用点零改动）。
type stepOpt func(*stepOpts)

type stepOpts struct {
	pinnedSkills  []string // 钉扎技能（链 agent 节点 skill 字段 → RunRequest.PinnedSkills）
	artifactsView string   // 上游产物注入视图档位（批次一百二十八：合议步传 evidence 证据档）
	label         string   // 环节语义标签（批次一百八十四：step_started 随载荷下发，前端子任务卡副标题）
}

// withPinnedSkills 本步钉扎技能（强制 static 注入，spec 2026-09-30-chain-skill-pin）。
func withPinnedSkills(names []string) stepOpt {
	return func(o *stepOpts) { o.pinnedSkills = names }
}

// withArtifactsView 本步注入视图档位（runner.ArtifactsViewEvidence=合议证据增强档）。
func withArtifactsView(view string) stepOpt {
	return func(o *stepOpts) { o.artifactsView = view }
}

// withStepLabel 本步语义标签（step_started payload.label；空=不下发，存量消费者零感知）。
func withStepLabel(label string) stepOpt {
	return func(o *stepOpts) { o.label = label }
}

// settleAgentStep agent 环节终态收口（批次三百四十八）。「写错误 → 迁移终态 → 环节
// 终态事件」这三步在 runAgentStep 的五条路径上逐字复制（插拔闸拒绝 / 拓扑守卫拒绝 /
// 编排中断 / 降级兜底 / 成功），收成单一入口。
//
// from 留空 = **不迁移环节行**。这不是遗漏：三条拒绝路径与降级兜底的历史形态就是
// 环节行停在 created、由 pubStepFinished 向事件面报终态（批次一百四十九起未迁移）。
// 迁移与否是各路径的既有语义，故显式表达而不是趁重构悄悄补齐——那会让「环节行状态」
// 与「事件流状态」首次出现分叉，属行为面变更，不该混在收口里。
//
// 用 wctx 而非 ctx：编排被取消/接管时调用方传的是脱钩 ctx（终态写在已取消 ctx 上会被
// GORM 直接中止，环节行永久滞留 running）。
func (e *flowEngine) settleAgentStep(wctx context.Context, sess *model.Session, stepID uint64,
	slug, from, to, reason string) {
	if reason != "" {
		_, _ = repo.SetStepError(wctx, e.c.d().DB, stepID, reason)
	}
	if from != "" {
		_, _ = repo.TransitionStep(wctx, e.c.d().DB, stepID, from, to)
	}
	e.c.publisher().stepFinished(sess.SessionID, sess.CaseID, stepID, slug, to)
}

func (e *flowEngine) runAgentStep(ctx context.Context, sess *model.Session, parent *uint64, seq int,
	caller, slug, stepType, instruction string, depth int, artifacts []protocol.Report, opts ...stepOpt) (*model.CaseStep, *protocol.Report, error) {
	var so stepOpts
	for _, fn := range opts {
		fn(&so)
	}
	db := e.c.d().DB
	def, ok := e.c.d().Reg.Get(slug)
	if !ok {
		return nil, nil, fmt.Errorf("未注册的 agent: %s", slug)
	}

	// 插拔兜底闸（spec §4 闸门 4·最后防线）：所有 agent 步骤的公共入口统一拦截——覆盖
	// 链内子步骤、clarify 衔接与竞态窗口（意图路由后、派发前被禁用）。与 Guard-deny 同构：
	// 建环节→留痕→失败收尾，不转述不静默；调用方按既有 degraded 语义收敛，不阻塞链条。
	if !e.c.d().Plug.Enabled(slug) {
		step := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID, ParentStepID: parent,
			Seq: seq, AgentSlug: slug, StepType: stepType, Depth: depth, Status: stepCreated}
		if err := repo.CreateStep(ctx, db, step); err != nil {
			return nil, nil, fmt.Errorf("创建环节失败: %w", err)
		}
		stepID := step.ID
		e.c.publisher().pub(sess.SessionID, sess.CaseID, &stepID, eventbus.EventDispatchDenied, "error", map[string]any{
			"caller": caller, "callee": slug, "reason": "disabled_by_operator",
			"policy": "专家已被管理员停用；skip 留痕，不阻塞链条",
		})
		e.settleAgentStep(ctx, sess, stepID, slug, "", stepFailed, "专家已被停用（plug gate）")
		return step, nil, fmt.Errorf("专家 %s 已被停用", slug)
	}

	// 会话内原子取号（批次一百四十九）：seq 跨轮累加——多轮持续对话此前每轮从传入
	// seq 重来，同 seq 双行打穿时间线/环节树排序（215 实弹：106 集群会话两轮同 seq=1）。
	// 取号失败回落传入 seq（可用性优先，序号回退=展示层旧态，不阻塞诊断）。
	if next, err := repo.NextSessionSeq(ctx, db, sess.SessionID); err == nil && next > seq {
		seq = next
	}
	step := &model.CaseStep{
		CaseID: sess.CaseID, SessionID: sess.SessionID, ParentStepID: parent,
		Seq: seq, AgentSlug: slug, StepType: stepType, Depth: depth, Status: stepCreated,
	}
	if err := repo.CreateStep(ctx, db, step); err != nil {
		return nil, nil, fmt.Errorf("创建环节失败: %w", err)
	}
	stepID := step.ID
	sid, cid := sess.SessionID, sess.CaseID

	// 权限即拓扑：不合法的派发在这里被物理拒绝。
	if err := e.c.d().Guard.Assert(caller, slug, depth); err != nil {
		reason := "not_allowed"
		var deny *dispatch.DenyError
		if asDeny(err, &deny) {
			reason = deny.Reason
		}
		e.c.publisher().pub(sid, cid, &stepID, eventbus.EventDispatchDenied, "error", map[string]any{
			"caller": caller, "callee": slug, "depth": depth, "reason": reason,
			"policy": "权限即拓扑；不转述、不降级，如实告知",
		})
		e.settleAgentStep(ctx, sess, stepID, slug, "", stepFailed, err.Error())
		return step, nil, err
	}
	if _, err := repo.TransitionStep(ctx, db, stepID, stepCreated, stepRunning); err != nil {
		return step, nil, fmt.Errorf("环节启动失败: %w", err)
	}
	startPayload := map[string]any{"agent": slug, "depth": depth}
	if so.label != "" {
		startPayload["label"] = so.label // 环节语义标签（批次一百八十四，前端子任务卡副标题）
	}
	e.c.publisher().pub(sid, cid, &stepID, eventbus.EventStepStarted, "info", startPayload)

	// host 硬约束（实弹复盘 2026-09-09）：会话主机非本机时写死进指令——仅靠 runner 的
	// 「目标机」行约束不住真实模型，专家曾把 host 省成 localhost，在 bianque 所在机器
	// （macOS）上采集后自报"平台不匹配"。本机/回环会话不注入（localhost 语义本就正确）。
	if h := strings.TrimSpace(sess.Host); h != "" && h != "localhost" && h != "127.0.0.1" {
		instruction = fmt.Sprintf("%s\n\n目标主机：%s——所有工具调用必须显式带 host=%q，禁止用 localhost 或本机采集替代。", instruction, h, h)
	}

	var report *protocol.Report
	var runErr error
	identityAborted := &atomic.Bool{} // checksum 违规触发 abort_step（OnViolation 来自并行工具 goroutine）
	switch def.Kind {
	case agents.KindStub:
		sr := StubReport(def.Name, stubDomain(slug))
		report = &sr
	case agents.KindLLM:
		report, runErr = e.runLLMStep(ctx, sess, slug, instruction, depth, stepID, sid, cid,
			artifacts, so.pinnedSkills, so.artifactsView, identityAborted)
	default:
		runErr = fmt.Errorf("%s: kind=%s 由调度器直接驱动，不经 runAgentStep", slug, def.Kind)
	}

	// 环节终态写上下文：取消/接管路径编排 ctx 已取消，GORM 直接中止查询——终态写若
	// 仍用原 ctx 将永久 0 行，环节行滞留 running，与已发布的 step_finished 事件矛盾
	// （恢复循环只收敛会话行、不修环节行；plan.go AwaitDecision 错误路径同款缺陷已修，
	// 此处补齐环节步）。ctx 存活时保持原 ctx，不放弃取消传播。
	wctx := ctx
	if ctx.Err() != nil {
		dctx, dcancel := detachedCtx()
		defer dcancel()
		wctx = dctx
	}
	if runErr != nil {
		// P1-3 中断占位：编排 ctx 已中止（用户取消/接管/会话超时/进程停机）导致的执行
		// 中止——环节标 interrupted 终态（区别于失败：执行了但失败），占位报告写明被
		// 中断。收尾报告（finalizeXxx/interruptedStepsNote）据此列清单，下一轮对话历史
		// 如实携带。StepTimeout 与身份守卫的强制收敛仍按 failed——runCtx 私有超时/守卫
		// 触发时父 ctx 存活，不属于「编排被中断」。
		if ctx.Err() != nil {
			cause := interruptedCauseText(ctx)
			e.c.publisher().pub(sid, cid, &stepID, eventbus.EventReportViolation, "warn",
				map[string]any{"error": "环节被中断（" + cause + "）", "interrupted": true, "reason": cause})
			e.settleAgentStep(wctx, sess, stepID, slug, stepRunning, stepInterrupted,
				"环节被中断（"+cause+"），无产出或产出不完整")
			dr := interruptedReport(def.Name, cause)
			return step, &dr, nil
		}
		// 身份守卫 abort_step 强制收敛：区分于普通失败的明确话术（污染内容已在调用边界
		// 拒绝，但 checksum 级错配不可自纠——整环降级待人工复核，审计可回放 violation 事件）。
		if identityAborted.Load() {
			runErr = fmt.Errorf("工具身份校验违规（checksum_mismatch），环节强制收敛待人工复核: %w", runErr)
		} else if ctx.Err() == nil && errors.Is(runErr, context.DeadlineExceeded) {
			// 超时强制收敛：区分于普通失败的明确话术（用户看到的报告卡/事件文案）。
			// 有效上限=派发作用域覆盖（stepTimeoutFromCtx）优先，全局 StepTimeout 兜底。
			limit := e.c.d().StepTimeout
			if v := stepTimeoutFromCtx(ctx); v > 0 {
				limit = v
			}
			if limit > 0 {
				runErr = fmt.Errorf("环节运行超时（>%s），引擎强制收敛", limit)
			}
		}
		// 粘性失败改派（策略解析/候选排序见 dispatch.go stickyFailover）。
		if sess.PinnedExpert == slug && def.Kind == agents.KindLLM && ctx.Err() == nil {
			rep2, err2 := e.c.dispatch().stickyFailover(stepCall{ctx: ctx, wctx: wctx, db: db, sess: sess,
				parent: parent, seq: seq, caller: caller, stepType: stepType,
				instruction: instruction, depth: depth, artifacts: artifacts}, slug, stepID, runErr)
			if rep2 != nil {
				return step, rep2, nil
			}
			runErr = err2
		}
		// 失败兜底：runner 内已重试 1 次；此处降级低置信占位（不编造、不阻塞其余域聚合）。
		e.c.publisher().pub(sid, cid, &stepID, eventbus.EventReportViolation, "warn", map[string]any{"error": runErr.Error()})
		e.settleAgentStep(wctx, sess, stepID, slug, "", stepFailed, runErr.Error())
		dr := degradedReport(def.Name, runErr)
		report = &dr
	} else {
		raw, _ := json.Marshal(report)
		_ = repo.SetStepReport(wctx, db, stepID, raw)
		e.settleAgentStep(wctx, sess, stepID, slug, stepRunning, stepSucceeded, "")
		e.c.publisher().pub(sid, cid, &stepID, eventbus.EventReportValidated, "info",
			map[string]any{"agent": slug, "confidence": report.Confidence})
	}
	return step, report, nil
}

// fanoutChild 并行扇出子环节（巡检多域采集 / 故障链子诊断共用形态）。
// fanoutChild 并行扇出子环节描述（批次一百八十四加 label：step_started 语义标签，
// 前端子任务卡副标题——三棱镜勘探「勘探·站内」等；空=不下发）。
type fanoutChild struct {
	slug, instruction string
	label             string
}

// toolsForServer 从 MCP 池取指定 server 的工具（真执行用）。
func (e *flowEngine) toolsForServer(ctx context.Context, server string, allow []string) (tool.BaseTool, error) {
	if e.c.d().Pool == nil {
		return nil, fmt.Errorf("MCP 池未装配")
	}
	specs := []agentkitmcp.ToolSpec{{Server: server, Allow: allow}}
	res, err := e.c.d().Pool.Tools(ctx, specs)
	if err != nil {
		return nil, err
	}
	if ferr, ok := res.Failed[server]; ok { // agentkit v0.11：server 级被容忍失败显式透出
		return nil, ferr
	}
	if len(res.Tools) == 0 {
		return nil, fmt.Errorf("server %q 未返回工具", server)
	}
	return res.Tools[0], nil
}

// collectSnapshot 采集目标机性能快照原文（ask-ops get_performance_snapshot，只读），
// 供 post-verify 前后对比。仅增益证据：任何失败返回空串，不阻塞执行链、不影响步骤级判定。
func (e *flowEngine) collectSnapshot(ctx context.Context, host string) string {
	snapTool, err := e.toolsForServer(ctx, "ask-ops", []string{"get_performance_snapshot"})
	if err != nil {
		return ""
	}
	inv, ok := snapTool.(tool.InvokableTool)
	if !ok {
		return ""
	}
	args, _ := json.Marshal(map[string]any{"host": host})
	raw, err := runner.WithTimeoutFor(e.c.execTimeout(), inv).InvokableRun(ctx, string(args)) // 与真执行路径同防护：超时与 mcp.tool_timeout 同源，远端挂起不冻结会话协程
	if err != nil {
		return ""
	}
	return protocol.UnwrapMCPText(raw)
}

// asDeny errors.As 别名（避免测试外重复样板）。
func asDeny(err error, target **dispatch.DenyError) bool { return errors.As(err, target) }

// errString nil 安全的错误文案（span 收口属性用）。
func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// stubDomain stub agent 的领域名。
func stubDomain(slug string) string {
	switch slug {
	case "specialists/memory-analysis":
		return "内存"
	case "specialists/io-analysis":
		return "IO与存储"
	case "specialists/network-analysis":
		return "网络"
	default:
		return "未知"
	}
}
