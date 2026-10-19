// spawn 生命周期事件面（批次二百四十一，R4 笼子四「spawned/completed 进 eventbus」）：
// dispatch_agent 单派与 dispatch_explore 各路勘探的起止结构化留痕。发布经组合根注入的
// SpawnEventSink（=调度器 Publish：脱敏/落库/广播单源，engine 不依赖 scheduler——与
// usageSink 同纪律）。payload 契约（spawn_id 配对两事件）：
//
//	spawn_started  {spawn_id, caller, target, mode: single|explore, instruction|aspect, host, cluster}
//	spawn_finished {spawn_id, caller, target, mode, status: ok|error|timeout, latency_ms, error?}
//
// 被笼 1/笼 2 拒绝的派工不发事件（拒绝文本走 tool_result 回包，父环节已可见）——
// 事件只描述真实发生的子任务。
package runner

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/mcpclient"
	"github.com/yi-nology/agent-harness/eventbus"
	"github.com/yi-nology/agent-harness/protocol"
)

// SpawnEventSink spawn 生命周期出口：sessionID+父环节 stepID（可 nil）→ 事件类型/级别/载荷。
// 组合根接调度器 pub（落库拿自增 ID 作 SSE 游标），nil=静默。
type SpawnEventSink func(sessionID string, stepID *uint64, typ, level string, payload map[string]any)

// ctxParentStepKey 父环节 id ctx 键（Run 注入，见 runner.go；非导出防外部伪造归属）。
type ctxParentStepKey struct{}

// spawnTraceSeq 进程级派生序号（spawn_id 唯一性用：纳秒时间戳+序号，并发勘探子任务
// 同纳秒不串卡；不引外部 uuid 依赖，与本包 UnixNano 先例一致）。
var spawnTraceSeq atomic.Uint64

func newSpawnTraceID() string {
	return fmt.Sprintf("sp-%d-%d", time.Now().UnixNano(), spawnTraceSeq.Add(1))
}

// emitSpawn 发布 spawn 事件：sink 未注入/无会话 → 静默旁路（增益件纪律，不打断派工）。
// caller 从请求侧 ctx（com.bianque/caller，Run 装配）读取——非 LLM 可控，与工具面归属同源。
func (r *Runner) emitSpawn(ctx context.Context, sessionID, target, mode, typ, level, spawnID string, extra map[string]any) {
	if r.spawnSink == nil || sessionID == "" {
		return
	}
	payload := map[string]any{
		"spawn_id": spawnID,
		"caller":   spawnCallerFromCtx(ctx),
		"target":   target,
		"mode":     mode,
	}
	for k, v := range extra {
		payload[k] = v
	}
	var stepID *uint64
	if v, ok := ctx.Value(ctxParentStepKey{}).(uint64); ok && v > 0 {
		s := v
		stepID = &s
	}
	r.spawnSink(sessionID, stepID, typ, level, payload)
}

// spawnStarted/spawnFinished 语义糖（调用点少三行样板，payload 键单源在此）。
func (r *Runner) spawnStarted(ctx context.Context, sessionID, target, mode, spawnID string, detail, host, cluster string) {
	extra := map[string]any{"detail": truncateRunes(detail, spawnDetailBudget)}
	if host != "" {
		extra["host"] = host
	}
	if cluster != "" {
		extra["cluster"] = cluster
	}
	r.emitSpawn(ctx, sessionID, target, mode, eventbus.EventSpawnStarted, "info", spawnID, extra)
}

func (r *Runner) spawnFinished(ctx context.Context, sessionID, target, mode, spawnID, status string, latencyMS int64, errText string) {
	extra := map[string]any{
		"status":     status,
		"latency_ms": latencyMS,
	}
	level := "info"
	if errText != "" {
		extra["error"] = truncateRunes(errText, 200)
		level = "error"
	}
	r.emitSpawn(ctx, sessionID, target, mode, eventbus.EventSpawnFinished, level, spawnID, extra)
}

// runSpawned 派工/勘探共用的 spawn 生命周期（批次三百四十七）。两侧逐字复制同一套
// 「分配 spawn_id → started 事件 → Run（快档 Thinking:off）→ 计时 → 失败时按
// DeadlineExceeded 归 timeout → finished 事件」。差异只有 mode/slug/instruction 与
// 失败后的处置（单派返错、勘探记一行失败），故只把生命周期收在此处，处置留给调用方。
//
// ctx 由调用方传入**已设超时的派生 ctx**（本函数不自建超时——单派 180s 与勘探各自
// 的超时预算是两条独立的预算决策，收进来就得二选一）。失败时 rep 一律丢弃：两个调用
// 点的原始实现也都是错误路径不取报告。
//
// detail 是 spawn_started 事件的载荷文本，留空则用 instruction。**两者不是一回事**：
// 单派侧 detail=原始派工指令，勘探侧 detail=裸命题（"勘探命题：" 前缀只属于给模型的
// Run 指令）。独立复核抓出初版把二者合一导致勘探卡片文案漂移，故显式分开。
func (r *Runner) runSpawned(ctx context.Context, sessionID, slug, mode, instruction, detail, host, cluster string) (*protocol.Report, error) {
	if detail == "" {
		detail = instruction
	}
	spawnID := newSpawnTraceID()
	startedAt := time.Now()
	r.spawnStarted(ctx, sessionID, slug, mode, spawnID, detail, host, cluster)
	rep, err := r.Run(ctx, RunRequest{
		SessionID:   sessionID,
		AgentSlug:   slug,
		Instruction: instruction,
		Host:        host,
		Cluster:     cluster,
		Thinking:    "off", // 快档：子任务不做深度思考（预算笼子，与 explore 同款）
	})
	latency := time.Since(startedAt).Milliseconds()
	if err != nil {
		status := "error"
		if errors.Is(err, context.DeadlineExceeded) {
			status = "timeout"
		}
		r.spawnFinished(ctx, sessionID, slug, mode, spawnID, status, latency, err.Error())
		return nil, err
	}
	r.spawnFinished(ctx, sessionID, slug, mode, spawnID, "ok", latency, "")
	return rep, nil
}

// spawnDetailBudget 派工指令/勘探命题进事件的截断预算（人读卡片够一屏即可，防大字段
// 入 payload 表）。
const spawnDetailBudget = 160

// spawnCallerFromCtx 请求侧 ctx 读调用方 slug（同 tools/metaCaller 路径；无值=空串）。
func spawnCallerFromCtx(ctx context.Context) string {
	meta := mcpclient.RequestMetaFromCtx(ctx)
	if meta == nil {
		return ""
	}
	if v, ok := meta[mcpclient.MetaCaller].(string); ok {
		return v
	}
	return ""
}
