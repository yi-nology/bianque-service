package flow

import (
	"context"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/pressure"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/engine/events"
	"git.enjoye.top/enjoydream/bianque/internal/engine/runner"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/oagentkit/agent/agentrun"
	"github.com/oagentkit/textx/textutil"
	"github.com/yi-nology/goagent-kernel/eventbus"
	"github.com/yi-nology/goagent-kernel/protocol"
	"github.com/yi-nology/goagent-kernel/ptc"
	"github.com/yi-nology/goagent-kernel/spill"
)

// LLM 环节执行体（steps.go RunAgentStep 的 KindLLM 分支拆出，2026-10-02）：真流式增量
// 节流、轮次计数、工具配对、身份守卫回调与环节观测全在此收敛。

// runLLMStep 单个 LLM 环节的 ReAct 执行：过程事件按"LLM 轮次"组织（DeepSeek 思维链
// 形态的前提）——同一 assistant 消息的 reasoning/tool_call 同轮（counted 去重），
// tool_result 收口后进下一轮。tool_call/tool_result 经原生 CallID 直配（agentrun v0.10.3
// 透传；native 空 FIFO 兜底），并行专家场景不张冠李戴，并记起点算单次工具耗时。
// identityAborted 为身份守卫 abort_step 的输出位（checksum 违规时置真，调用方据此换话术）。
// artifactsView 注入视图档位（批次一百二十八；空=standard 摘要档，合议步传 evidence）。
func (e *Engine) runLLMStep(ctx context.Context, sess *model.Session, slug, instruction string,
	depth int, stepID uint64, sid, cid string, artifacts []protocol.Report,
	pinnedSkills []string, artifactsView string, identityAborted *atomic.Bool) (report *protocol.Report, runErr error) {
	round := 0
	counted := false
	toolDone := 0 // 已收口工具调用数（批次一百二十七 Meta.ToolCalls）
	started := time.Now()
	pairer := newToolPairer()
	// 观测面正文采集规则（批次五百九十三）：conf 的 otel.capture_content /
	// content_max_chars 由 Deps 透传，工具参数/结果在 span 上按同一纪律脱敏截断。
	deps := e.c.Deps()
	obs := newStepObserve(ctx, slug, sid, cid, stepID, depth, ContentRules{
		Capture:  deps.OTelCaptureContent,
		MaxChars: deps.OTelContentMaxChars,
	})
	pac := contract.NewDeltaPacer() // 真流式增量节流（agentkit 开流后 reasoning/text 分片经此合并发布）
	defer func() {
		// 增量残尾收口（调用轮正文无权威快照，只在此落地），先于环节观测收尾
		for _, d := range pac.FlushAll() {
			// 残尾与实时分片同形（同一对构造器）：漏迁此处会让「分片载荷」有两套写法，
			// 而它恰是最难被复现测试覆盖的路径（只在一轮收尾时触发）。
			evt := events.ReasoningDelta(slug, d.Iteration, d.Seq, d.Text)
			if d.Kind == "text" {
				evt = events.TextDelta(slug, d.Iteration, d.Seq, d.Text)
			}
			e.c.Publisher().PubEvent(sid, cid, &stepID, evt)
		}
		obs.end(runErr == nil, errString(runErr))
	}()
	// 环节级运行上限（StepTimeout>0 时生效）：ReAct 循环理论上限 =
	// MaxIterations×(LLM 超时+工具超时)，只要 reasoning/tool 事件持续产生，
	// 恢复循环的「事件静默判死」就永不触发——环节卡死即会话卡死。到点强制
	// 收敛为环节失败（走既有降级占位语义），编排得以推进或收尾。
	// runCtx 恒可取消：身份守卫 abort_step 策略（checksum 违规内容级污染不可自纠）
	// 经同一句柄整环中断（spec 2026-09-15-tool-identity-otel-guard-design P2）。
	//
	// ⭐ 基座取 obs.base 而不是 ctx（批次五百九十三）：obs.base 携带环节 span——
	// 由此 ReAct 每轮 LLM 调用的 generation span 才是 agent span 的子节点
	// （取 ctx 会让两者成兄弟，Langfuse 树里「这次调用属于哪个专家」就断了）。
	// 取消语义不变（obs.base 由 ctx 派生，只多了一个 span 值）。
	runCtx, abortCancel := context.WithCancel(obs.base)
	defer abortCancel()
	limit := deps.StepTimeout
	if v := stepTimeoutFromCtx(ctx); v > 0 {
		limit = v // 派发作用域动态上限（批次一百八十：意图/目标驱动的覆盖优先于全局缺省）
	}
	if limit > 0 {
		var cancel context.CancelFunc
		runCtx, cancel = context.WithTimeout(runCtx, limit)
		defer cancel()
	}
	var violMu sync.Mutex // OnViolation 来自并行工具 goroutine（pairer/obs 共享状态）
	// 图表 FIFO（刀2）：ChartsHook 按工具收口序入队，tool_result 消费时按名出队。
	// 工具在环内串行收口（call/result 成对），队头名不匹配=陈旧项丢弃（防御并发外溢）。
	var chartMu sync.Mutex
	type chartBatch struct {
		tool   string
		charts []protocol.ChartSpec
	}
	var chartFIFO []chartBatch
	report, runErr = e.c.Deps().Runner.Run(runCtx, runner.RunRequest{
		ChartsHook: func(tool string, charts []protocol.ChartSpec) {
			chartMu.Lock()
			chartFIFO = append(chartFIFO, chartBatch{tool: tool, charts: charts})
			chartMu.Unlock()
		},
		AgentSlug: slug, CaseID: cid, SessionID: sid, Depth: depth, StepID: stepID,
		Instruction: instruction, Host: sess.Host, Cluster: sess.Cluster, Artifacts: artifacts,
		ArtifactsView: artifactsView,     // 注入视图档位（批次一百二十八；空=standard）
		PinnedSkills:  pinnedSkills,      // 链钉技能（空=自由委派，零行为漂移）
		Thinking:      sess.Thinking,     // 会话级思考档位（P2-4；空=auto 前缀路由）
		ModelProfile:  sess.ModelProfile, // 会话级选模档案（批次二百五十二；空=平台角色路由）
		PolicyMode:    sess.PolicyMode,   // 操作审计门裁决入参（spec 2026-09-14-policy-modes-audit-gate-design）
		// 会话级自定义设定（批次二百三十五「灵魂设定」）：LLM 环节统一注入（此处是全部
		// LLM 环节 RunRequest 的唯一构造点；确定性管道不经 LLM 无注入面）。
		// 团队人设兜底（批次二百四十三）：会话级覆盖团队默认，同一 custom_instruction
		// 通道无独立段；团队人设改动全队即时生效（每 LLM 环节小表点查）。
		CustomInstruction: e.effectiveInstruction(ctx, sess),
		// 上下文构成留痕（批次八十一）：runner 装配完成回调 → context_composition 事件。
		// 批次二百八十七扩压力读数（dsh token-meter 对标）：usage 锚定与启发式取大，
		// 高水位（≥85%）追加 context_pressure 告警事件；窗口关闭（conf 负值）零字段零漂移。
		OnContext: func(segs map[string]int, model string, window int) {
			payload := map[string]any{"agent": slug, "segs": segs, "model": model}
			if p := e.c.PressureMonitor().MeasurePressure(e.c.Deps().DB, sid, segs, window); p.Window > 0 {
				payload["pressure_tokens"] = p.Tokens
				payload["pressure_baseline"] = p.Baseline
				payload["window_tokens"] = p.Window
				payload["window_pct"] = pressure.Round2(p.Pct)
				payload["window_source"] = p.Source // route=按实际路由取窗（批三百零二）/conf=平台回落
				if p.Pct >= pressure.PressureHighWater {
					e.c.PressureMonitor().PubContextPressure(sid, cid, &stepID, slug, p)
				}
			}
			e.c.Publisher().Pub(sid, cid, &stepID, eventbus.EventContextComposition, "info", payload)
		},
		// PTC 执行明细（批三百零五）：run_program 的账目面（调用清单/预算余量/中断原因）
		//——程序把大输出「洗」成小结果时审计不缺账。
		OnPtcRun: func(res ptc.Result) {
			log := res.CallLog
			if len(log) > 20 {
				log = log[len(log)-20:]
			}
			e.c.Publisher().Pub(sid, cid, &stepID, eventbus.EventPtcRun, "info", map[string]any{
				"agent": slug, "ok": res.OK, "calls": res.Calls, "bytes": res.Bytes,
				"error_kind": res.ErrorKind, "error": res.Error, "call_log": log,
			})
		},
		// 模型可见请求存档（批次二百八十六，conf scheduler.request_snapshot 缺省关）：
		// system+query 全文精确落库（bq_request_snapshot），评测 replay 归因/诊断大脑
		// 取证/审计重建的数据源；未开启=nil 零开销（runner 侧判 nil 不回调）。
		OnRequestSnapshot: e.requestSnapshotSink(sess, stepID, slug),
		// 协议级重试留痕（批次二百九十五，dsh assistant/attempt 等价物）：attempt_retried
		// 事件（warn）——时间线可解释「两段近似重复环节」。
		OnRetryAttempt: func(reason string) {
			e.c.Publisher().Pub(sid, cid, &stepID, eventbus.EventAttemptRetried, "warn", map[string]any{
				"agent": slug, "reason": reason, "level": "protocol", // 与 model_call 级（批三百零七）同事件族可辨
			})
		},
		// 记忆召回留痕（批次一百三十五，「诊断大脑」海马区数据源）：召回装配非空时
		// memory_recalled 事件（chars=召回块字符数、preview=首 240 字）。
		OnMemoryRecall: func(block string) {
			preview := []rune(block)
			if len(preview) > 240 {
				preview = preview[:240]
			}
			e.c.Publisher().Pub(sid, cid, &stepID, eventbus.EventMemoryRecalled, "info", map[string]any{
				"agent": slug, "chars": len([]rune(block)), "preview": string(preview),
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
			e.c.Publisher().Pub(sid, cid, &stepID, eventbus.EventTodoUpdated, "info", map[string]any{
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
			e.c.Publisher().Pub(sid, cid, &stepID, eventbus.EventToolIdentityViolation, "error", map[string]any{
				"agent": slug, "tool": v.Tool, "call_id": shortID, "violation": v.Kind,
				"requested": v.Requested, "resolved": v.Resolved, "checksum": v.Checksum})
			// 分级响应（conf identity_guard 拍板缺省：checksum→abort_step，name→fail_call）。
			if e.c.Deps().GuardChecksumAbort && v.Kind == runner.ViolationChecksumMismatch {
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
				kind := "reasoning"
				if ev.Type == agentrun.EventTextDelta {
					kind = "text"
				}
				if d, ok := pac.Offer(kind, round, ev.Text); ok {
					evt := events.ReasoningDelta(slug, round, d.Seq, d.Text)
					if kind == "text" {
						evt = events.TextDelta(slug, round, d.Seq, d.Text)
					}
					e.c.Publisher().PubEvent(sid, cid, &stepID, evt)
				}
			case agentrun.EventAttemptRetry:
				// agentkit 内部整程重跑留痕（v0.14.7，批次三百三十八）：与 protocol 级
				// （OnRetryAttempt）/model_call 级（批三百零七）同事件族可辨——首跑失败
				// （终稿缺失/迭代耗尽/调用错误）静默重放此前无标记，时间线上只剩
				// 「两段近似重复环节」（实弹 sess-1013-5r2j4jwd：32 次只读调用重放排障误读）。
				e.c.Publisher().Pub(sid, cid, &stepID, eventbus.EventAttemptRetried, "warn", map[string]any{
					"agent": slug, "reason": textutil.TruncEllipsis(ev.Text, 300), "level": "internal",
				})
			case agentrun.EventReasoning:
				if !counted {
					round, counted = round+1, true
				}
				pac.Absorb("reasoning", round) // 权威快照收口该轮增量通道
				e.c.Publisher().PubEvent(sid, cid, &stepID,
					events.Reasoning(slug, round, textutil.TruncEllipsis(ev.Text, contract.CapReasoning)))
			case agentrun.EventText:
				if !counted {
					round, counted = round+1, true
				}
				pac.Absorb("text", round)
				e.c.Publisher().PubEvent(sid, cid, &stepID,
					events.Text(slug, round, textutil.TruncEllipsis(ev.Text, contract.CapReasoning)))
			case agentrun.EventToolCall:
				if !counted {
					round, counted = round+1, true
				}
				// 调用轮前导正文没有权威快照（agentkit 只对终稿发整段 text）：冲刷+收口
				if d, ok := pac.Flush("text", round); ok {
					pac.Absorb("text", round)
					e.c.Publisher().PubEvent(sid, cid, &stepID, events.TextDelta(slug, round, d.Seq, d.Text))
				}
				digest := argsDigest(ev.Args)
				callID := pairer.call(ev.CallID, ev.Tool, digest)
				obs.toolStart(callID, ev.CallID, ev.Tool, digest, ev.Args, round)
				// 事件面 call_id 载荷=**原生调用 ID**（agentloop/agentrun 铸造，会话内
				// 全局唯一）：kernel watchdog 的配对键契约（issue #336）要求会话级唯一，
				// 展示序号 t1..tN 是环节内作用域，跨环节重号会触发 watchdog
				// duplicate_call/duplicate_result 假阳（批671 回归实弹：workflow 多环节
				// 会话 20 条假阳泄漏）。展示序号挪 display_id 附加键（时间线渲染自留）。
				evt := events.ToolCall(slug, round, ev.Tool, nativeOr(ev.CallID, callID), textutil.TruncEllipsis(ev.Args, contract.CapToolArgs))
				evt.Payload["display_id"] = callID
				e.c.Publisher().PubEvent(sid, cid, &stepID, evt)
			case agentrun.EventToolResult:
				counted = false
				toolDone++
				// 观测面脱信封（批次一百零八）：snippet 配额留给内层有效数据而非
				// MCP 包装层——双写后信封加倍，不脱壳 2000 字符窗会被包装层吃掉一半。
				opt := events.ToolResultOpts{}
				// spill 结构化字段（批三百零一）：截断提示插在 0.4*budget 偏移处（默认
				// 64KB 预算≈25.6KB），而 result 头截 2000 字符——提示文本进不了事件面，
				// 前端徽标数据源（spillHintOf）默认配置下拿不到。从**全文**解析提示落
				// 结构化字段（截断后仍可读）；解析判据=internal/spill.ParseHint 与前端
				// 同契约。旧事件无字段零漂移（前端回落文本解析）。
				if name, truncated := spill.ParseHint(ev.Text); truncated {
					opt.SpillTruncated = true
					opt.Spill = name // 空串由构造器判空（= 不产出该键，与原逻辑等价）
				}
				opt.DisplayCallID = pairer.lastDisplay(ev.CallID, ev.Tool)
				chartMu.Lock()
				if len(chartFIFO) > 0 && chartFIFO[0].tool == ev.Tool {
					opt.Charts = chartFIFO[0].charts
					chartFIFO = chartFIFO[1:]
				} else if len(chartFIFO) > 0 {
					chartFIFO = chartFIFO[1:] // 陈旧队头丢弃，防积压
				}
				chartMu.Unlock()
				if pc, ok := pairer.result(ev.CallID, ev.Tool); ok {
					opt.CallID = nativeOr(pc.Native, pc.ID)
					latency := time.Since(pc.Start).Milliseconds()
					opt.LatencyMS = &latency         // 指针：0ms 是合法时延，不能靠零值判缺席
					opt.IdentityVerdict = pc.Verdict // 空串由构造器判空（守卫违规另有独立 error 事件）
					obs.toolEnd(pc.ID, ev.Tool, pc.Verdict, latency, ev.Text)
				}
				e.c.Publisher().PubEvent(sid, cid, &stepID,
					events.ToolResult(slug, ev.Tool,
						// 池已开 TextResult（批次五百一十九）：事件文本即剥壳结果。
						textutil.TruncEllipsis(ev.Text, contract.CapToolResult), opt))
			}
		},
		OnWarn: func(warns []string) {
			e.c.Publisher().Pub(sid, cid, &stepID, eventbus.EventReportValidated, "warn", map[string]any{"warns": warns})
		},
	})
	// 环节元数据回填（批次一百二十七）：耗时/工具调用数/LLM 轮次随报告落库并在注入
	// 视图披露（信封级质量信号，与报告内容分离）。Runner.Run 返回即事件流收口，
	// 计数不再变化；失败路径 report 为 nil 不回填。
	if report != nil {
		report.Meta = &protocol.StepMeta{
			DurationMS: time.Since(started).Milliseconds(),
			ToolCalls:  toolDone,
			Iterations: round,
		}
	}
	return report, runErr
}

// effectiveInstruction 会话级设定优先，空则回落团队人设（批次二百四十三；TeamID 空/
// 团队查不到=仅会话级语义）。长度防御在 runner assemble 既有 2000 rune 截断兜底。
func (e *Engine) effectiveInstruction(ctx context.Context, sess *model.Session) string {
	if strings.TrimSpace(sess.CustomInstruction) != "" || sess.TeamID == "" {
		return sess.CustomInstruction
	}
	if t, err := repo.GetTeam(ctx, e.c.Deps().DB, sess.TeamID); err == nil {
		return t.Instruction
	}
	return ""
}

// requestSnapshotSink 模型可见请求存档的落库缝（批次二百八十六）：conf
// scheduler.request_snapshot 开启时返回持久化回调（system/query 各段截 contract.CapSnapshotSeg
// 防单行炸库；会话保留修剪在 repo.SaveRequestSnapshot 写侧单点），关闭时返回 nil——
// runner 侧判 nil 不回调，零开销零漂移。落库失败只告警不阻断环节（存档是观测面，
// fail-open 同 context_composition 纪律）。写入用脱离 ctx：环节收尾竞态窗内编排 ctx
// 可能已取消，存档尽力落（与终态写 detached 同理）。
func (e *Engine) requestSnapshotSink(sess *model.Session, stepID uint64, slug string) func(system, query string) {
	if !e.c.Deps().RequestSnapshot {
		return nil
	}
	return func(system, query string) {
		dctx, dcancel := contract.DetachedCtx()
		defer dcancel()
		row := &model.RequestSnapshot{
			SessionID: sess.SessionID, CaseID: sess.CaseID, StepID: stepID, Agent: slug,
			System: textutil.TruncEllipsis(system, contract.CapSnapshotSeg),
			Query:  textutil.TruncEllipsis(query, contract.CapSnapshotSeg),
			Chars:  len([]rune(system)) + len([]rune(query)),
		}
		if err := repo.SaveRequestSnapshot(dctx, e.c.Deps().DB, row); err != nil {
			e.c.Logf("请求存档落库失败 session=%s step=%d: %v", sess.SessionID, stepID, err)
		}
	}
}
