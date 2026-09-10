package scheduler

import "testing"

func TestToolPairer(t *testing.T) {
	p := newToolPairer()

	id1 := p.call("ps")
	id2 := p.call("free") // 同轮并行声明的另一工具
	id3 := p.call("ps")   // 同工具第二次调用
	if id1 == "" || id2 == "" || id3 == "" {
		t.Fatalf("call_id 不应为空: %q %q %q", id1, id2, id3)
	}
	if id1 == id3 {
		t.Fatalf("同工具两次调用的 call_id 应不同: %q", id1)
	}

	// FIFO：同工具按调用顺序配对，起点时间有效
	got1, s1 := p.result("ps")
	got3, s3 := p.result("ps")
	if got1 != id1 || got3 != id3 {
		t.Fatalf("FIFO 配对错位: want %s/%s got %s/%s", id1, id3, got1, got3)
	}
	if s1.IsZero() || s3.IsZero() {
		t.Fatalf("调用起点时间不应为零值")
	}

	// 无匹配调用（如重试边界丢事件）：返回空串，调用方跳过配对字段
	if got, start := p.result("netstat"); got != "" || !start.IsZero() {
		t.Fatalf("未知工具应返回空: got=%q", got)
	}

	// 队列耗尽后再收结果同样返回空
	if got, _ := p.result("ps"); got != "" {
		t.Fatalf("队列耗尽应返回空: got=%q", got)
	}
}
