package scheduler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime/debug"
	"strings"
	"time"

	agentkitmcp "git.enjoye.top/enjoydream/agentkit/mcp"
	"github.com/cloudwego/eino/components/tool"

	"git.enjoye.top/enjoydream/agentkit/agentrun"

	"git.enjoye.top/enjoydream/agentkit/textutil"
	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/dispatch"
	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"
	"git.enjoye.top/enjoydream/bianque/internal/engine/runner"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// 环节执行原子：runAgentStep（建环节→Guard→派发→协议→落报告）与扇出子协程。
// 另含 MCP 工具取用与目标机性能快照采集。

// runFanoutChild 扇出子协程体（faultChain 子诊断 / patrolFlow 并行采集共用）：
// runAgentStep 失败降级为该子域的 degradedReport，panic 就地收敛——recoverPanic 只护
// HandleTask 主协程，扇出协程里的 panic（SDK 回调/事件载荷）若不接住会杀死整个进程，
// 所有在编会话（含 waiting_approval）同时搁浅。
func (s *Scheduler) runFanoutChild(ctx context.Context, sess *model.Session, parent *uint64, seq int,
	caller, slug, stepType, instruction string, depth int) (rep *protocol.Report) {
	defer func() {
		if r := recover(); r != nil {
			s.logf("session=%s 子环节 %s panic 就地收敛: %v\n%s", sess.SessionID, slug, r, debug.Stack())
			d := degradedReport(slug, fmt.Errorf("子环节 panic: %v", r))
			rep = &d
		}
	}()
	_, r, err := s.runAgentStep(ctx, sess, parent, seq, caller, slug, stepType, instruction, depth, nil)
	if err != nil || r == nil {
		d := degradedReport(slug, fmt.Errorf("子环节失败: %v", err))
		return &d
	}
	return r
}

// runAgentStep 创建环节 → Guard 校验 → 派发（stub/llm）→ 协议校验 → 落报告。
// 派发被拒：返回错误（不转述不降级）；LLM 运行失败：降级低置信占位（不阻塞聚合、不编造）。
func (s *Scheduler) runAgentStep(ctx context.Context, sess *model.Session, parent *uint64, seq int,
	caller, slug, stepType, instruction string, depth int, artifacts []protocol.Report) (*model.CaseStep, *protocol.Report, error) {
	db := s.d().DB
	def, ok := s.d().Reg.Get(slug)
	if !ok {
		return nil, nil, fmt.Errorf("未注册的 agent: %s", slug)
	}

	// 插拔兜底闸（spec §4 闸门 4·最后防线）：所有 agent 步骤的公共入口统一拦截——覆盖
	// 链内子步骤、clarify 衔接与竞态窗口（意图路由后、派发前被禁用）。与 Guard-deny 同构：
	// 建环节→留痕→失败收尾，不转述不静默；调用方按既有 degraded 语义收敛，不阻塞链条。
	if !s.d().Plug.Enabled(slug) {
		step := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID, ParentStepID: parent,
			Seq: seq, AgentSlug: slug, StepType: stepType, Depth: depth, Status: "created"}
		if err := repo.CreateStep(ctx, db, step); err != nil {
			return nil, nil, fmt.Errorf("创建环节失败: %w", err)
		}
		stepID := step.ID
		s.pub(sess.SessionID, sess.CaseID, &stepID, eventbus.EventDispatchDenied, "error", map[string]any{
			"caller": caller, "callee": slug, "reason": "disabled_by_operator",
			"policy": "专家已被管理员停用；skip 留痕，不阻塞链条",
		})
		_, _ = repo.SetStepError(ctx, db, stepID, "专家已被停用（plug gate）")
		s.pubStepFinished(sess.SessionID, sess.CaseID, stepID, slug, "failed")
		return step, nil, fmt.Errorf("专家 %s 已被停用", slug)
	}

	step := &model.CaseStep{
		CaseID: sess.CaseID, SessionID: sess.SessionID, ParentStepID: parent,
		Seq: seq, AgentSlug: slug, StepType: stepType, Depth: depth, Status: "created",
	}
	if err := repo.CreateStep(ctx, db, step); err != nil {
		return nil, nil, fmt.Errorf("创建环节失败: %w", err)
	}
	stepID := step.ID
	sid, cid := sess.SessionID, sess.CaseID

	// 权限即拓扑：不合法的派发在这里被物理拒绝。
	if err := s.d().Guard.Assert(caller, slug, depth); err != nil {
		reason := "not_allowed"
		var deny *dispatch.DenyError
		if asDeny(err, &deny) {
			reason = deny.Reason
		}
		s.pub(sid, cid, &stepID, eventbus.EventDispatchDenied, "error", map[string]any{
			"caller": caller, "callee": slug, "depth": depth, "reason": reason,
			"policy": "权限即拓扑；不转述、不降级，如实告知",
		})
		_, _ = repo.SetStepError(ctx, db, stepID, err.Error())
		s.pubStepFinished(sid, cid, stepID, slug, "failed")
		return step, nil, err
	}
	if _, err := repo.TransitionStep(ctx, db, stepID, "created", "running"); err != nil {
		return step, nil, fmt.Errorf("环节启动失败: %w", err)
	}
	s.pub(sid, cid, &stepID, eventbus.EventStepStarted, "info", map[string]any{"agent": slug, "depth": depth})

	// host 硬约束（实弹复盘 2026-09-09）：会话主机非本机时写死进指令——仅靠 runner 的
	// 「目标机」行约束不住真实模型，专家曾把 host 省成 localhost，在 bianque 所在机器
	// （macOS）上采集后自报"平台不匹配"。本机/回环会话不注入（localhost 语义本就正确）。
	if h := strings.TrimSpace(sess.Host); h != "" && h != "localhost" && h != "127.0.0.1" {
		instruction = fmt.Sprintf("%s\n\n目标主机：%s——所有工具调用必须显式带 host=%q，禁止用 localhost 或本机采集替代。", instruction, h, h)
	}

	var report *protocol.Report
	var runErr error
	switch def.Kind {
	case agents.KindStub:
		sr := StubReport(def.Name, stubDomain(slug))
		report = &sr
	case agents.KindLLM:
		// 过程事件按"LLM 轮次"组织（DeepSeek 思维链形态的前提）：同一 assistant
		// 消息的 reasoning/tool_call 同轮（counted 去重），tool_result 收口后进下一轮。
		// tool_call/tool_result 经 call_id FIFO 配对（agentrun 事件无原生 ID，并行专家
		// 场景靠相邻顺序渲染会张冠李戴），并记起点算单次工具耗时。
		round := 0
		counted := false
		pairer := newToolPairer()
		// 环节级运行上限（StepTimeout>0 时生效）：ReAct 循环理论上限 =
		// MaxIterations×(LLM 超时+工具超时)，只要 reasoning/tool 事件持续产生，
		// 恢复循环的「事件静默判死」就永不触发——环节卡死即会话卡死。到点强制
		// 收敛为环节失败（走既有降级占位语义），编排得以推进或收尾。
		runCtx := ctx
		if s.d().StepTimeout > 0 {
			var cancel context.CancelFunc
			runCtx, cancel = context.WithTimeout(ctx, s.d().StepTimeout)
			defer cancel()
		}
		report, runErr = s.d().Runner.Run(runCtx, runner.RunRequest{
			AgentSlug: slug, CaseID: cid, SessionID: sid, Depth: depth, StepID: stepID,
			Instruction: instruction, Host: sess.Host, Artifacts: artifacts,
			OnEvent: func(ev agentrun.Event) {
				// 执行过程全量可观测（bq_event / SSE）：思考 / 中间答复 / 工具调用（含参数与 call_id）/ 工具返回（含耗时）。
				switch ev.Type {
				case agentrun.EventReasoning:
					if !counted {
						round, counted = round+1, true
					}
					s.pub(sid, cid, &stepID, eventbus.EventReasoning, "info", map[string]any{
						"agent": slug, "iteration": round, "text": textutil.TruncEllipsis(ev.Text, reasoningCap)})
				case agentrun.EventText:
					if !counted {
						round, counted = round+1, true
					}
					s.pub(sid, cid, &stepID, eventbus.EventAgentText, "info", map[string]any{
						"agent": slug, "iteration": round, "text": textutil.TruncEllipsis(ev.Text, reasoningCap)})
				case agentrun.EventToolCall:
					if !counted {
						round, counted = round+1, true
					}
					s.pub(sid, cid, &stepID, eventbus.EventToolCall, "info", map[string]any{
						"agent": slug, "iteration": round, "tool": ev.Tool,
						"call_id": pairer.call(ev.Tool), "args": textutil.TruncEllipsis(ev.Args, 500)})
				case agentrun.EventToolResult:
					counted = false
					payload := map[string]any{
						"agent": slug, "tool": ev.Tool, "result": textutil.TruncEllipsis(ev.Text, 2000),
					}
					if callID, start := pairer.result(ev.Tool); callID != "" {
						payload["call_id"] = callID
						payload["latency_ms"] = time.Since(start).Milliseconds()
					}
					s.pub(sid, cid, &stepID, eventbus.EventToolResult, "info", payload)
				}
			},
			OnWarn: func(warns []string) {
				s.pub(sid, cid, &stepID, eventbus.EventReportValidated, "warn", map[string]any{"warns": warns})
			},
		})
	default:
		runErr = fmt.Errorf("%s: kind=%s 由调度器直接驱动，不经 runAgentStep", slug, def.Kind)
	}

	if runErr != nil {
		// 超时强制收敛：区分于普通失败的明确话术（用户看到的报告卡/事件文案）。
		if s.d().StepTimeout > 0 && ctx.Err() == nil && errors.Is(runErr, context.DeadlineExceeded) {
			runErr = fmt.Errorf("环节运行超时（>%s），引擎强制收敛", s.d().StepTimeout)
		}
		// 失败兜底：runner 内已重试 1 次；此处降级低置信占位（不编造、不阻塞其余域聚合）。
		s.pub(sid, cid, &stepID, eventbus.EventReportViolation, "warn", map[string]any{"error": runErr.Error()})
		_, _ = repo.SetStepError(ctx, db, stepID, runErr.Error())
		s.pubStepFinished(sid, cid, stepID, slug, "failed")
		dr := degradedReport(def.Name, runErr)
		report = &dr
	} else {
		raw, _ := json.Marshal(report)
		_ = repo.SetStepReport(ctx, db, stepID, raw)
		_, _ = repo.TransitionStep(ctx, db, stepID, "running", "succeeded")
		s.pubStepFinished(sid, cid, stepID, slug, "succeeded")
		s.pub(sid, cid, &stepID, eventbus.EventReportValidated, "info",
			map[string]any{"agent": slug, "confidence": report.Confidence})
	}
	return step, report, nil
}

// fanoutChild 并行扇出子环节（巡检多域采集 / 故障链子诊断共用形态）。
type fanoutChild struct{ slug, instruction string }

// toolsForServer 从 MCP 池取指定 server 的工具（真执行用）。
func (s *Scheduler) toolsForServer(ctx context.Context, server string, allow []string) (tool.BaseTool, error) {
	if s.d().Pool == nil {
		return nil, fmt.Errorf("MCP 池未装配")
	}
	specs := []agentkitmcp.ToolSpec{{Server: server, Allow: allow}}
	tools, err := s.d().Pool.Tools(ctx, specs)
	if err != nil {
		return nil, err
	}
	if len(tools) == 0 {
		return nil, fmt.Errorf("server %q 未返回工具", server)
	}
	return tools[0], nil
}

// collectSnapshot 采集目标机性能快照原文（ask-ops get_performance_snapshot，只读），
// 供 post-verify 前后对比。仅增益证据：任何失败返回空串，不阻塞执行链、不影响步骤级判定。
func (s *Scheduler) collectSnapshot(ctx context.Context, host string) string {
	snapTool, err := s.toolsForServer(ctx, "ask-ops", []string{"get_performance_snapshot"})
	if err != nil {
		return ""
	}
	inv, ok := snapTool.(tool.InvokableTool)
	if !ok {
		return ""
	}
	args, _ := json.Marshal(map[string]any{"host": host})
	raw, err := runner.WithTimeoutFor(s.execTimeout(), inv).InvokableRun(ctx, string(args)) // 与真执行路径同防护：超时与 mcp.tool_timeout 同源，远端挂起不冻结会话协程
	if err != nil {
		return ""
	}
	return protocol.UnwrapMCPText(raw)
}

// asDeny errors.As 别名（避免测试外重复样板）。
func asDeny(err error, target **dispatch.DenyError) bool { return errors.As(err, target) }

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
