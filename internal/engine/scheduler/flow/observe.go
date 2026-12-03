// 环节级 OTel span 跟踪（spec 2026-09-15-tool-identity-otel-guard-design P3）：
// 环节 span 于 RunAgentStep 入口开启，tool_call span 声明点开、结果点收口并补身份属性。
// conf otel.enable=false 时 tracer 为全局 noop 实现——span 代码路径恒走、零开销；
// 装配侧（internal/obs）经 otel.SetTracerProvider 切换真实 SDK。属性名即检测面契约。
package flow

import (
	"context"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/llm"
	"sync"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// tracer 引擎统一 Tracer。
var tracer = otel.Tracer("bianque")

// span 属性词表（spec §8；OTel 后端告警规则依赖此命名，改动须同步 spec）。
const (
	attrSession  = "bq.session_id"
	attrCase     = "bq.case_id"
	attrStep     = "bq.step_id"
	attrAgent    = "bq.agent"
	attrDepth    = "bq.depth"
	attrCallID   = "bq.call_id"          // 对外短 ID（t1..，与事件 payload 同源）
	attrNativeID = "bq.call.native_id"   // 原生调用 ID（agentrun v0.10.3 透传）
	attrTool     = "bq.tool.declared"    // 声明工具名
	attrActual   = "bq.tool.actual"      // 实际执行工具名（直配后应恒等声明）
	attrDigest   = "bq.args.digest"      // 参数指纹（并行同名调用在后端可分）
	attrIter     = "bq.iteration"        // LLM 轮次（属性承载，不开子 span——避免 span churn）
	attrVerdict  = "bq.identity.verdict" // ok | name_mismatch | checksum_mismatch
	attrLatency  = "bq.latency_ms"

	// GenAI 语义约定属性（批次一百一十八 G 项，OTel GenAI semconv 命名空间）：意图路由
	// 面的模型归属与决策落点——后端按 gen_ai.* 聚合各模型的路由调用量/延迟，bq.intent.*
	// 下钻到具体落点。属性名即检测面契约，改动须同步采集侧。
	attrGenAIOp    = "gen_ai.operation.name"
	attrGenAIModel = "gen_ai.request.model"
	attrGenAISys   = "gen_ai.system"
	attrIntentTgt  = "bq.intent.target"
	attrIntentPrio = "bq.intent.priority"
	attrIntentSrc  = "bq.intent.source"

	// Langfuse 观测面属性（批次五百九十三）。词表是 Langfuse 官方 OTel 摄取规范
	// （generation 级属性在 internal/llm/langfuse.go，此处是 trace/span 级）：
	//   - observation.type 显式声明 span 语义（agent/tool/chain），Langfuse 按它渲染树；
	//   - session.id 让同一会话的多条 trace 归入同一 session（否则一轮一条孤岛）；
	//   - trace.name 取路由目标（「这条 trace 是干什么的」一列可读）。
	attrLfObsType   = "langfuse.observation.type"
	attrLfSessionID = "langfuse.session.id"
	attrLfInput     = "langfuse.observation.input"
	attrLfOutput    = "langfuse.observation.output"
	attrLfTraceName = "langfuse.trace.name"
	attrLfLevel     = "langfuse.observation.level"
	attrLfStatusMsg = "langfuse.observation.status_message"
)

// ContentRules 观测面正文采集规则（conf otel.capture_content / content_max_chars
// 的 flow 侧翻译）。为零值 = 不采正文（只记长度与元数据）。
//
// 放在 flow 而不是直接读 conf：Engine 的装配面是 contract.Deps（批次五百九十三），
// 本包不该知道配置键名。
type ContentRules struct {
	Capture  bool
	MaxChars int // ≤0 按 4000
}

func (r ContentRules) capChars() int {
	if r.MaxChars <= 0 {
		return 4000
	}
	return r.MaxChars
}

// contentAttr 正文属性的统一出口：脱敏 + 截断单源在 internal/llm（trace 出口
// 与 generation span 共用同一条纪律），规则关时返回空串（调用方据此不下属性）。
func (r ContentRules) contentAttr(s string) string {
	if !r.Capture || s == "" {
		return ""
	}
	return llm.TruncateTraceText(llm.SanitizeTraceText(s), r.capChars())
}

// TurnSpan 轮次根 span（批次五百九十三）：一次会话轮 = 一条 Langfuse trace。
//
// 为什么要有根 span：Langfuse 从根 span 建 trace，没有它每个 agent 环节各成一条
// 孤岛；有了它，intent → agent → tool/generation 归成一棵树，且 session.id 让多轮
// 归入同一 session（Langfuse 里可按会话回看「这轮到底做了什么」）。
//
// input 受 ContentRules 控制（缺省不采正文）：用户输入的原文进 trace store 是
// 永久留存面，必须显式开启。
func TurnSpan(ctx context.Context, sid, cid, input string, rules ContentRules) (context.Context, trace.Span) {
	attrs := []attribute.KeyValue{
		attribute.String(attrLfObsType, "agent"),
		attribute.String(attrLfSessionID, sid),
		attribute.String(attrSession, sid),
		attribute.String(attrCase, cid),
	}
	if in := rules.contentAttr(input); in != "" {
		attrs = append(attrs, attribute.String(attrLfInput, in))
	}
	return tracer.Start(ctx, "bianque.turn", trace.WithAttributes(attrs...))
}

// TurnSpanEnd 轮次收口：写 trace 名（路由目标）与终态。
//
// output 传终报摘要（有则写，受采集开关控制）——Langfuse 的 trace 列表用
// 「名字 + 输出摘要」两列判断这条 trace 值不值得点进去。
func TurnSpanEnd(sp trace.Span, target, output string, err error, rules ContentRules) {
	if target != "" {
		sp.SetAttributes(attribute.String(attrLfTraceName, target))
	}
	if out := rules.contentAttr(output); out != "" {
		sp.SetAttributes(attribute.String(attrLfOutput, out))
	}
	if err != nil {
		msg := llm.TruncateTraceText(llm.SanitizeTraceText(err.Error()), rules.capChars())
		sp.SetAttributes(
			attribute.String(attrLfLevel, "ERROR"),
			attribute.String(attrLfStatusMsg, msg),
		)
		sp.SetStatus(codes.Error, msg)
	}
	sp.End()
}

// intentSpan 意图路由段 span（HandleTask 路由决策段包裹；otel.enable=false 时全局 noop
// tracer 零开销）。收口补决策落点三属性——路由质量与模型成本在同一 trace 内对账。
func IntentSpan(ctx context.Context, sid, cid, model string) (context.Context, trace.Span) {
	return tracer.Start(ctx, "intent.route", trace.WithAttributes(
		attribute.String(attrGenAIOp, "intent_routing"),
		attribute.String(attrGenAISys, "bianque"),
		attribute.String(attrGenAIModel, model),
		attribute.String(attrSession, sid),
		attribute.String(attrCase, cid),
		attribute.String(attrLfObsType, "chain"),
		attribute.String(attrLfSessionID, sid),
	))
}

func IntentSpanEnd(sp trace.Span, dec contract.Decision) {
	sp.SetAttributes(
		attribute.String(attrIntentTgt, dec.Target),
		attribute.String(attrIntentPrio, dec.Priority),
		attribute.String(attrIntentSrc, dec.Source),
	)
	sp.End()
}

// stepObserve 环节级 span 跟踪器。
// 并发：toolStart/toolEnd 在 drain 循环顺序调用，violation 来自并行工具 goroutine——全程持锁。
// 已知边界：abort 取消后 drain 提前退出，迟到 violation 对已 End 的 span 批注为 SDK 无操作（安全）。
type stepObserve struct {
	mu    sync.Mutex
	base  context.Context       // 携带环节 span 的上下文（工具 span 的父）
	step  trace.Span            // 环节 span
	spans map[string]trace.Span // 短 call_id → tool span
	rule  ContentRules          // 正文采集规则（批次五百九十三；零值=不采）
}

// newStepObserve 开启环节 span（name=agent.<slug>）。
func newStepObserve(ctx context.Context, slug, sid, cid string, stepID uint64, depth int,
	rules ContentRules) *stepObserve {
	ctx, sp := tracer.Start(ctx, "agent."+slug, trace.WithAttributes(
		attribute.String(attrAgent, slug),
		attribute.String(attrSession, sid),
		attribute.String(attrCase, cid),
		attribute.Int64(attrStep, int64(stepID)),
		attribute.Int(attrDepth, depth),
		attribute.String(attrLfObsType, "agent"),
		attribute.String(attrLfSessionID, sid),
	))
	return &stepObserve{base: ctx, step: sp, spans: map[string]trace.Span{}, rule: rules}
}

// toolStart 工具声明点：开 tool_call span（父=环节 span）。
//
// args 只在采集开启时落到 span（缺省只记 digest——参数里可能有凭据/长文本）。
func (o *stepObserve) toolStart(callID, nativeID, toolName, digest, args string, iteration int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	_, sp := tracer.Start(o.base, "tool_call."+toolName, trace.WithAttributes(
		attribute.String(attrCallID, callID),
		attribute.String(attrNativeID, nativeID),
		attribute.String(attrTool, toolName),
		attribute.String(attrDigest, digest),
		attribute.Int(attrIter, iteration),
		attribute.String(attrLfObsType, "tool"),
	))
	if in := o.rule.contentAttr(args); in != "" {
		sp.SetAttributes(attribute.String(attrLfInput, in))
	}
	o.spans[callID] = sp
}

// toolEnd 工具结果点：补实际工具名/耗时/身份裁决/结果正文后收口。
func (o *stepObserve) toolEnd(callID, actualTool, verdict string, latencyMS int64, result string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	sp, ok := o.spans[callID]
	if !ok {
		return // 声明未入跟踪（异常事件流）：静默跳过，配对异常由 pairer/watchdog 留痕
	}
	delete(o.spans, callID)
	attrs := []attribute.KeyValue{
		attribute.String(attrActual, actualTool),
		attribute.Int64(attrLatency, latencyMS),
		attribute.String(attrVerdict, verdictOrOK(verdict)),
	}
	if out := o.rule.contentAttr(result); out != "" {
		attrs = append(attrs, attribute.String(attrLfOutput, out))
	}
	sp.SetAttributes(attrs...)
	sp.End()
}

// violation 身份守卫违规批注（守卫在结果收口前同步回调）。
func (o *stepObserve) violation(callID, kind string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if sp, ok := o.spans[callID]; ok {
		sp.SetAttributes(attribute.String(attrVerdict, kind))
	}
}

// end 环节收口：状态落 span 属性后 End。
func (o *stepObserve) end(succeeded bool, errText string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	// abort 取消等异常路径下可能有未收口 tool span——统一按错误收口，不悬挂。
	for id, sp := range o.spans {
		sp.SetAttributes(attribute.String(attrVerdict, "aborted"))
		sp.End()
		delete(o.spans, id)
	}
	if !succeeded {
		o.step.SetStatus(codes.Error, errText)
	}
	o.step.End()
}

func verdictOrOK(v string) string {
	if v == "" {
		return "ok"
	}
	return v
}
