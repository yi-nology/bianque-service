// 环节级 OTel span 跟踪（spec 2026-09-15-tool-identity-otel-guard-design P3）：
// 环节 span 于 RunAgentStep 入口开启，tool_call span 声明点开、结果点收口并补身份属性。
// conf otel.enable=false 时 tracer 为全局 noop 实现——span 代码路径恒走、零开销；
// 装配侧（internal/obs）经 otel.SetTracerProvider 切换真实 SDK。属性名即检测面契约。
package flow

import (
	"context"
	"sync"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"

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
)

// intentSpan 意图路由段 span（HandleTask 路由决策段包裹；otel.enable=false 时全局 noop
// tracer 零开销）。收口补决策落点三属性——路由质量与模型成本在同一 trace 内对账。
func IntentSpan(ctx context.Context, sid, cid, model string) (context.Context, trace.Span) {
	return tracer.Start(ctx, "intent.route", trace.WithAttributes(
		attribute.String(attrGenAIOp, "intent_routing"),
		attribute.String(attrGenAISys, "bianque"),
		attribute.String(attrGenAIModel, model),
		attribute.String(attrSession, sid),
		attribute.String(attrCase, cid),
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
}

// newStepObserve 开启环节 span（name=agent.<slug>）。
func newStepObserve(ctx context.Context, slug, sid, cid string, stepID uint64, depth int) *stepObserve {
	ctx, sp := tracer.Start(ctx, "agent."+slug, trace.WithAttributes(
		attribute.String(attrAgent, slug),
		attribute.String(attrSession, sid),
		attribute.String(attrCase, cid),
		attribute.Int64(attrStep, int64(stepID)),
		attribute.Int(attrDepth, depth),
	))
	return &stepObserve{base: ctx, step: sp, spans: map[string]trace.Span{}}
}

// toolStart 工具声明点：开 tool_call span（父=环节 span）。
func (o *stepObserve) toolStart(callID, nativeID, toolName, digest string, iteration int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	_, sp := tracer.Start(o.base, "tool_call."+toolName, trace.WithAttributes(
		attribute.String(attrCallID, callID),
		attribute.String(attrNativeID, nativeID),
		attribute.String(attrTool, toolName),
		attribute.String(attrDigest, digest),
		attribute.Int(attrIter, iteration),
	))
	o.spans[callID] = sp
}

// toolEnd 工具结果点：补实际工具名/耗时/身份裁决后收口。
func (o *stepObserve) toolEnd(callID, actualTool, verdict string, latencyMS int64) {
	o.mu.Lock()
	defer o.mu.Unlock()
	sp, ok := o.spans[callID]
	if !ok {
		return // 声明未入跟踪（异常事件流）：静默跳过，配对异常由 pairer/watchdog 留痕
	}
	delete(o.spans, callID)
	sp.SetAttributes(
		attribute.String(attrActual, actualTool),
		attribute.Int64(attrLatency, latencyMS),
		attribute.String(attrVerdict, verdictOrOK(verdict)),
	)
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
