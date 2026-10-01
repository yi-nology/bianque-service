package scheduler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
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
// siblingInDomain 同域改派选家（批次五十三续）：路由表同 route_group、注册且启用中、
// kind=llm 的其他专家，按路由优先级（P0<P1<… 字典序即优先序）与 slug 稳定排序取首个；
// 无同域兄弟/失败者本身不可路由时返回空串（不改派）。
func (s *Scheduler) siblingInDomain(slug string) string {
	// 专家调度设计 2026-09-24：委托能力画像排序候选（无画像数据=优先级+slug 表序，与
	// 既有语义一致）。保留本薄壳：verdict/judge 兄弟选家等既有消费方不动。
	cands := s.failoverCandidates(slug, map[string]bool{slug: true}, true)
	if len(cands) == 0 {
		return ""
	}
	return cands[0]
}

// stepOpt runAgentStep 可选参数（variadic 保持 14 个既有调用点零改动）。
type stepOpt func(*stepOpts)

type stepOpts struct {
	pinnedSkills []string // 钉扎技能（链 agent 节点 skill 字段 → RunRequest.PinnedSkills）
}

// withPinnedSkills 本步钉扎技能（强制 static 注入，spec 2026-09-30-chain-skill-pin）。
func withPinnedSkills(names []string) stepOpt {
	return func(o *stepOpts) { o.pinnedSkills = names }
}

func (s *Scheduler) runAgentStep(ctx context.Context, sess *model.Session, parent *uint64, seq int,
	caller, slug, stepType, instruction string, depth int, artifacts []protocol.Report, opts ...stepOpt) (*model.CaseStep, *protocol.Report, error) {
	var so stepOpts
	for _, fn := range opts {
		fn(&so)
	}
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
			Seq: seq, AgentSlug: slug, StepType: stepType, Depth: depth, Status: stepCreated}
		if err := repo.CreateStep(ctx, db, step); err != nil {
			return nil, nil, fmt.Errorf("创建环节失败: %w", err)
		}
		stepID := step.ID
		s.pub(sess.SessionID, sess.CaseID, &stepID, eventbus.EventDispatchDenied, "error", map[string]any{
			"caller": caller, "callee": slug, "reason": "disabled_by_operator",
			"policy": "专家已被管理员停用；skip 留痕，不阻塞链条",
		})
		_, _ = repo.SetStepError(ctx, db, stepID, "专家已被停用（plug gate）")
		s.pubStepFinished(sess.SessionID, sess.CaseID, stepID, slug, stepFailed)
		return step, nil, fmt.Errorf("专家 %s 已被停用", slug)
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
		s.pubStepFinished(sid, cid, stepID, slug, stepFailed)
		return step, nil, err
	}
	if _, err := repo.TransitionStep(ctx, db, stepID, stepCreated, stepRunning); err != nil {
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
	identityAborted := &atomic.Bool{} // checksum 违规触发 abort_step（OnViolation 来自并行工具 goroutine）
	switch def.Kind {
	case agents.KindStub:
		sr := StubReport(def.Name, stubDomain(slug))
		report = &sr
	case agents.KindLLM:
		// 过程事件按"LLM 轮次"组织（DeepSeek 思维链形态的前提）：同一 assistant
		// 消息的 reasoning/tool_call 同轮（counted 去重），tool_result 收口后进下一轮。
		// tool_call/tool_result 经原生 CallID 直配（agentrun v0.10.3 透传；native 空 FIFO
		// 兜底），并行专家场景不张冠李戴，并记起点算单次工具耗时。
		round := 0
		counted := false
		pairer := newToolPairer()
		obs := newStepObserve(ctx, slug, sid, cid, stepID, depth)
		pac := newDeltaPacer() // 真流式增量节流（agentkit 开流后 reasoning/text 分片经此合并发布）
		defer func() {
			// 增量残尾收口（调用轮正文无权威快照，只在此落地），先于环节观测收尾
			for _, d := range pac.flushAll() {
				typ := eventbus.EventReasoningDelta
				if d.Kind == "text" {
					typ = eventbus.EventTextDelta
				}
				s.pub(sid, cid, &stepID, typ, "info", map[string]any{
					"agent": slug, "iteration": d.Iteration, "seq": d.Seq, "text": d.Text})
			}
			obs.end(runErr == nil, errString(runErr))
		}()
		// 环节级运行上限（StepTimeout>0 时生效）：ReAct 循环理论上限 =
		// MaxIterations×(LLM 超时+工具超时)，只要 reasoning/tool 事件持续产生，
		// 恢复循环的「事件静默判死」就永不触发——环节卡死即会话卡死。到点强制
		// 收敛为环节失败（走既有降级占位语义），编排得以推进或收尾。
		// runCtx 恒可取消：身份守卫 abort_step 策略（checksum 违规内容级污染不可自纠）
		// 经同一句柄整环中断（spec 2026-09-15-tool-identity-otel-guard-design P2）。
		runCtx, abortCancel := context.WithCancel(ctx)
		defer abortCancel()
		if s.d().StepTimeout > 0 {
			var cancel context.CancelFunc
			runCtx, cancel = context.WithTimeout(runCtx, s.d().StepTimeout)
			defer cancel()
		}
		var violMu sync.Mutex // OnViolation 来自并行工具 goroutine（pairer/obs 共享状态）
			report, runErr = s.d().Runner.Run(runCtx, runner.RunRequest{
				AgentSlug: slug, CaseID: cid, SessionID: sid, Depth: depth, StepID: stepID,
				Instruction: instruction, Host: sess.Host, Cluster: sess.Cluster, Artifacts: artifacts,
				PinnedSkills: so.pinnedSkills, // 链钉技能（空=自由委派，零行为漂移）
				Thinking:   sess.Thinking,   // 会话级思考档位（P2-4；空=auto 前缀路由）
			PolicyMode: sess.PolicyMode, // 操作审计门裁决入参（spec 2026-09-14-policy-modes-audit-gate-design）
			// 上下文构成留痕（批次八十一）：runner 装配完成回调 → context_composition 事件。
			OnContext: func(segs map[string]int) {
				s.pub(sid, cid, &stepID, eventbus.EventContextComposition, "info", map[string]any{
					"agent": slug, "segs": segs,
				})
			},
			// 任务清单留痕（执行进程浮层）：todo_plan 替换成功回调 → todo_updated 事件，
			// 落库可回放——控制台会话页右上角进度浮层据此实时跟随（含打开历史会话重建）。
			OnTodos: func(todos []runner.Todo) {
				done := 0
				for _, td := range todos {
					if td.Status == "done" {
						done++
					}
				}
				s.pub(sid, cid, &stepID, eventbus.EventTodoUpdated, "info", map[string]any{
					"agent": slug, "todos": todos, "done": done, "total": len(todos),
				})
			},
			OnViolation: func(v runner.IdentityViolation) {
				violMu.Lock()
				shortID, _ := pairer.annotateViolation(argsDigest(v.Args), v.Kind)
				obs.violation(shortID, v.Kind)
				violMu.Unlock()
				// 发布在锁外：s.pub 同步落库（InsertEvent 5s 超时）+ 广播，DB 抖动时不拖住
				// 并行工具 goroutine 的其余违规回调——锁只保护 pairer/obs 共享状态，事件间
				// 相对次序本就无语义约束（call_id 可关联）。
				s.pub(sid, cid, &stepID, eventbus.EventToolIdentityViolation, "error", map[string]any{
					"agent": slug, "tool": v.Tool, "call_id": shortID, "violation": v.Kind,
					"requested": v.Requested, "resolved": v.Resolved, "checksum": v.Checksum})
				// 分级响应（conf identity_guard 拍板缺省：checksum→abort_step，name→fail_call）。
				if s.d().GuardChecksumAbort && v.Kind == runner.ViolationChecksumMismatch {
					identityAborted.Store(true)
					abortCancel() // 整环中断：污染内容已在本调用边界拒绝，但宁可整环收敛待人工复核
				}
			},
			OnEvent: func(ev agentrun.Event) {
				// 执行过程全量可观测（bq_event / SSE）：思考 / 中间答复 / 工具调用（含参数与 call_id）/ 工具返回（含耗时）。
				switch ev.Type {
				case agentrun.EventReasoningDelta, agentrun.EventTextDelta:
					// 流式增量分片（真流式，agentkit v0.10.32 默认开流）：节流合并发布，
					// seq 在 (kind,round) 内单调；分片先于权威快照到达（计数归属同轮）。
					if !counted {
						round, counted = round+1, true
					}
					kind, typ := "reasoning", eventbus.EventReasoningDelta
					if ev.Type == agentrun.EventTextDelta {
						kind, typ = "text", eventbus.EventTextDelta
					}
					if d, ok := pac.offer(kind, round, ev.Text); ok {
						s.pub(sid, cid, &stepID, typ, "info", map[string]any{
							"agent": slug, "iteration": round, "seq": d.Seq, "text": d.Text})
					}
				case agentrun.EventReasoning:
					if !counted {
						round, counted = round+1, true
					}
					pac.absorb("reasoning", round) // 权威快照收口该轮增量通道
					s.pub(sid, cid, &stepID, eventbus.EventReasoning, "info", map[string]any{
						"agent": slug, "iteration": round, "text": textutil.TruncEllipsis(ev.Text, CapReasoning)})
				case agentrun.EventText:
					if !counted {
						round, counted = round+1, true
					}
					pac.absorb("text", round)
					s.pub(sid, cid, &stepID, eventbus.EventAgentText, "info", map[string]any{
						"agent": slug, "iteration": round, "text": textutil.TruncEllipsis(ev.Text, CapReasoning)})
				case agentrun.EventToolCall:
					if !counted {
						round, counted = round+1, true
					}
					// 调用轮前导正文没有权威快照（agentkit 只对终稿发整段 text）：冲刷+收口
					if d, ok := pac.flush("text", round); ok {
						pac.absorb("text", round)
						s.pub(sid, cid, &stepID, eventbus.EventTextDelta, "info", map[string]any{
							"agent": slug, "iteration": round, "seq": d.Seq, "text": d.Text})
					}
					digest := argsDigest(ev.Args)
					callID := pairer.call(ev.CallID, ev.Tool, digest)
					obs.toolStart(callID, ev.CallID, ev.Tool, digest, round)
					s.pub(sid, cid, &stepID, eventbus.EventToolCall, "info", map[string]any{
						"agent": slug, "iteration": round, "tool": ev.Tool,
						"call_id": callID, "args": textutil.TruncEllipsis(ev.Args, CapToolArgs)})
				case agentrun.EventToolResult:
					counted = false
					payload := map[string]any{
						"agent": slug, "tool": ev.Tool, "result": textutil.TruncEllipsis(ev.Text, CapToolResult),
					}
					if pc, ok := pairer.result(ev.CallID, ev.Tool); ok {
						payload["call_id"] = pc.ID
						latency := time.Since(pc.Start).Milliseconds()
						payload["latency_ms"] = latency
						if pc.Verdict != "" { // 身份守卫批注随结果透出（守卫违规另有独立 error 事件）
							payload["identity_verdict"] = pc.Verdict
						}
						obs.toolEnd(pc.ID, ev.Tool, pc.Verdict, latency)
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
			s.pub(sid, cid, &stepID, eventbus.EventReportViolation, "warn",
				map[string]any{"error": "环节被中断（" + cause + "）", "interrupted": true, "reason": cause})
			_, _ = repo.SetStepError(wctx, db, stepID, "环节被中断（"+cause+"），无产出或产出不完整")
			_, _ = repo.TransitionStep(wctx, db, stepID, stepRunning, stepInterrupted)
			s.pubStepFinished(sid, cid, stepID, slug, stepInterrupted)
			dr := interruptedReport(def.Name, cause)
			return step, &dr, nil
		}
		// 身份守卫 abort_step 强制收敛：区分于普通失败的明确话术（污染内容已在调用边界
		// 拒绝，但 checksum 级错配不可自纠——整环降级待人工复核，审计可回放 violation 事件）。
		if identityAborted.Load() {
			runErr = fmt.Errorf("工具身份校验违规（checksum_mismatch），环节强制收敛待人工复核: %w", runErr)
		} else if s.d().StepTimeout > 0 && ctx.Err() == nil && errors.Is(runErr, context.DeadlineExceeded) {
			// 超时强制收敛：区分于普通失败的明确话术（用户看到的报告卡/事件文案）。
			runErr = fmt.Errorf("环节运行超时（>%s），引擎强制收敛", s.d().StepTimeout)
		}
		// 粘性失败改派（专家调度设计 2026-09-24 泛化）：策略数据化——条目 dispatch > 表级
		// dispatch_defaults > conf 旋钮 > 代码缺省（同域一次/不跨域，=存量 a 方案行为）。
		// 候选按能力画像（成功率降序，无画像退化表序）排序；错误分类对齐主流共识：
		// 瞬态（超时/连接类）同域耗尽后允许跨域兜底一次，权限/审批类换专家也是白跑
		//（不跨域）。每个候选自立环节显形；引擎（kind=engine）与链顶不经此路径。
		if sess.PinnedExpert == slug && def.Kind == agents.KindLLM && runErr != nil && ctx.Err() == nil {
			sameDomain, crossDomain := s.resolveDispatchPolicy(slug)
			tried := map[string]bool{slug: true}
			sameCands := s.failoverCandidates(slug, tried, true)
			if len(sameCands) > 0 || (crossDomain && dispatchErrorClass(runErr.Error()) == "transient") {
				_, _ = repo.SetStepError(wctx, db, stepID, runErr.Error())
				_, _ = repo.TransitionStep(wctx, db, stepID, stepRunning, stepFailed)
				s.pubStepFinished(sid, cid, stepID, slug, stepFailed)
			}
			for i := 0; i < sameDomain && i < len(sameCands); i++ {
				sib := sameCands[i]
				tried[sib] = true
				s.pub(sid, cid, &stepID, eventbus.EventReportViolation, "warn",
					map[string]any{"error": runErr.Error(), "fallback": "同域改派 → " + sib})
				_, rep2, err2 := s.runAgentStep(ctx, sess, parent, seq, caller, sib, stepType, instruction, depth, artifacts)
				if err2 == nil {
					return step, rep2, nil
				}
				runErr = fmt.Errorf("%w（已同域改派 %s 仍失败）", runErr, sib)
			}
			if crossDomain && dispatchErrorClass(runErr.Error()) == "transient" {
				if cands := s.failoverCandidates(slug, tried, false); len(cands) > 0 {
					sib := cands[0]
					s.pub(sid, cid, nil, eventbus.EventReportViolation, "warn",
						map[string]any{"error": runErr.Error(), "fallback": "瞬态跨域兜底 → " + sib})
					_, rep2, err2 := s.runAgentStep(ctx, sess, parent, seq, caller, sib, stepType, instruction, depth, artifacts)
					if err2 == nil {
						return step, rep2, nil
					}
					runErr = fmt.Errorf("%w（已跨域兜底 %s 仍失败）", runErr, sib)
				}
			}
		}
		// 失败兜底：runner 内已重试 1 次；此处降级低置信占位（不编造、不阻塞其余域聚合）。
		s.pub(sid, cid, &stepID, eventbus.EventReportViolation, "warn", map[string]any{"error": runErr.Error()})
		_, _ = repo.SetStepError(wctx, db, stepID, runErr.Error())
		s.pubStepFinished(sid, cid, stepID, slug, stepFailed)
		dr := degradedReport(def.Name, runErr)
		report = &dr
	} else {
		raw, _ := json.Marshal(report)
		_ = repo.SetStepReport(wctx, db, stepID, raw)
		_, _ = repo.TransitionStep(wctx, db, stepID, stepRunning, stepSucceeded)
		s.pubStepFinished(sid, cid, stepID, slug, stepSucceeded)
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
	res, err := s.d().Pool.Tools(ctx, specs)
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
