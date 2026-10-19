package scheduler

import (
	"context"
	"time"
)

// execTimeout 调度器真执行路径（shell_execute 执行 / 性能快照采集）的单次工具调用超时——
// 与 agent 采集面（toolsFor 内 WithTimeoutFor(r.toolTimeout)）共用同一 mcp.tool_timeout 配置。
// 未配置=0，由 WithTimeoutFor 回落缺省 120s；tests 直构 &Scheduler{} 时 Runner 为 nil，防解引用。
func (s *Scheduler) execTimeout() time.Duration {
	if r := s.d().Runner; r != nil {
		return r.ToolTimeout()
	}
	return 0
}

// detachedCtx 与编排生命周期无关的短超时写入上下文（取消/停机收敛路径的终态落库专用）。
func detachedCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 5*time.Second)
}

// pub 引擎事件唯一出口：先同步落库 bq_event（拿自增 ID 作 SSE after 游标的唯一单调空间，
// 跨重启/跨副本成立），再广播到进程内总线（后台消费方）与会话 Hub（SSE 按会话秒达）。
// 落库失败=审计事件丢失：计数+告警并放弃广播——宁可 SSE 少一帧，不可游标出现伪造 ID。
