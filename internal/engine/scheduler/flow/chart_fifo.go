package flow

import (
	"sync"

	"github.com/yi-nology/goagent-kernel/protocol"
)

// 图表批队列（刀2）：ChartsHook（工具收口点，可能在并行工具 goroutine）入队，
// tool_result 事件（OnEvent 闭包）按工具名出队装配 payload.charts。
//
// 配对纪律：入队序=工具完成序，事件序=agentrun 收口序，两者跨工具可能乱序——
// 因此出队按工具名找**首条匹配**而非只看队头（队头丢弃会误删并发他人的 batch）；
// 同名重复调用内两者同为完成序，首条匹配即严格配对（FIFO within same name）。
type chartBatch struct {
	tool   string
	charts []protocol.ChartSpec
}

// chartQueue mutex-protected batch 队列（单步 Run 内独占）。
type chartQueue struct {
	mu  sync.Mutex
	bat []chartBatch
}

func (q *chartQueue) push(tool string, charts []protocol.ChartSpec) {
	if q == nil {
		return
	}
	q.mu.Lock()
	q.bat = append(q.bat, chartBatch{tool: tool, charts: charts})
	q.mu.Unlock()
}

// take 返回该工具首条匹配 batch 并移除；无匹配返回 nil（旧事件无图表=正常路径）。
func (q *chartQueue) take(tool string) []protocol.ChartSpec {
	if q == nil {
		return nil
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	for i, b := range q.bat {
		if b.tool == tool {
			q.bat = append(q.bat[:i], q.bat[i+1:]...)
			return b.charts
		}
	}
	return nil
}
