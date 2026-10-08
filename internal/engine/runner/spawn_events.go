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
	"fmt"
	"sync/atomic"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/mcpclient"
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
