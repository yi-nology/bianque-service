package flow

import (
	"sync"
	"testing"

	"github.com/yi-nology/goagent-kernel/protocol"
)

func batch(tool string, title string) chartBatch {
	return chartBatch{tool: tool, charts: []protocol.ChartSpec{{Type: "bar", Title: title}}}
}

// 同名 FIFO：首条入先出。
func TestChartQueueSameNameFIFO(t *testing.T) {
	var q chartQueue
	q.push("t", []protocol.ChartSpec{{Type: "bar", Title: "1"}})
	q.push("t", []protocol.ChartSpec{{Type: "bar", Title: "2"}})
	first := q.take("t")
	if len(first) != 1 || first[0].Title != "1" {
		t.Fatalf("first=%v", first)
	}
	second := q.take("t")
	if len(second) != 1 || second[0].Title != "2" {
		t.Fatalf("second=%v", second)
	}
	if got := q.take("t"); got != nil {
		t.Fatalf("exhausted must miss, got %v", got)
	}
}

// 跨工具乱序配对（刀2 并发关键）：hook 入队序 A,B，事件序 B,A——
// 两个 batch 都必须配对成功，不因只看队头而误删。
func TestChartQueueCrossToolOutOfOrder(t *testing.T) {
	var q chartQueue
	q.push("tool-a", []protocol.ChartSpec{{Type: "bar", Title: "chart-a"}})
	q.push("tool-b", []protocol.ChartSpec{{Type: "line", Title: "chart-b"}})
	gotB := q.take("tool-b")
	if len(gotB) != 1 || gotB[0].Title != "chart-b" {
		t.Fatalf("b=%v", gotB)
	}
	gotA := q.take("tool-a")
	if len(gotA) != 1 || gotA[0].Title != "chart-a" {
		t.Fatalf("a=%v", gotA)
	}
}

// 无匹配不消费他人条目（miss 后原条目仍归其工具）。
func TestChartQueueMissKeepsEntries(t *testing.T) {
	var q chartQueue
	q.push("known", []protocol.ChartSpec{{Type: "pie", Title: "keep"}})
	if got := q.take("unknown"); got != nil {
		t.Fatalf("miss must return nil, got %v", got)
	}
	got := q.take("known")
	if len(got) != 1 || got[0].Title != "keep" {
		t.Fatalf("entry consumed by foreign miss: %v", got)
	}
}

// 并发 push/take 竞态（-race 闸）：N 个工具各自 push 一次，各自 take 一次全命中。
func TestChartQueueConcurrentPairing(t *testing.T) {
	var q chartQueue
	const n = 32
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			name := "tool"
			q.push(name, []protocol.ChartSpec{{Type: "bar", Title: "x"}})
			if got := q.take(name); len(got) != 1 {
				t.Errorf("take %d miss", i)
			}
		}(i)
	}
	wg.Wait()
	if got := q.take("tool"); got != nil {
		t.Fatalf("queue must be empty, got %v", got)
	}
}
