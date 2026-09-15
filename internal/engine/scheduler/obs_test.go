package scheduler

import (
	"sync"
	"testing"
)

func TestToolPairerNativeDirect(t *testing.T) {
	// P0 升级主路径：原生 CallID 直配——并行同名工具乱序返回不再换位
	p := newToolPairer()

	id1 := p.call("native-1", "use_skill", argsDigest(`{"name":"a"}`))
	id2 := p.call("native-2", "use_skill", argsDigest(`{"name":"b"}`))
	if id1 == "" || id2 == "" || id1 == id2 {
		t.Fatalf("短 ID 分配异常: %q %q", id1, id2)
	}

	// 故意乱序回收：native-2 先返回也必须配到自己的声明
	pc2, ok := p.result("native-2", "use_skill")
	if !ok || pc2.ID != id2 {
		t.Fatalf("native-2 应直配自身声明: %+v ok=%v", pc2, ok)
	}
	pc1, ok := p.result("native-1", "use_skill")
	if !ok || pc1.ID != id1 || pc1.Start.IsZero() {
		t.Fatalf("native-1 应直配自身声明: %+v ok=%v", pc1, ok)
	}
}

func TestToolPairerFIFOFallback(t *testing.T) {
	// 旧路径兜底：native 为空（异常事件流）退按名 FIFO；未命中如实 ok=false
	p := newToolPairer()

	id1 := p.call("", "ps", "")
	id2 := p.call("", "ps", "")
	if pc, ok := p.result("", "ps"); !ok || pc.ID != id1 {
		t.Fatalf("FIFO 兜底应先配最早声明: got %+v want %s", pc, id1)
	}
	if pc, ok := p.result("", "ps"); !ok || pc.ID != id2 {
		t.Fatalf("FIFO 兜底第二发应配 id2: got %+v want %s", pc, id2)
	}
	if p.fallbackLoads() != 2 {
		t.Fatalf("兜底计数应=2: %d", p.fallbackLoads())
	}

	if _, ok := p.result("", "netstat"); ok {
		t.Fatal("未知工具应未命中")
	}
	if _, ok := p.result("", "ps"); ok {
		t.Fatal("队列耗尽应未命中")
	}
}

func TestToolPairerDuplicateResult(t *testing.T) {
	// INV2：同一声明被重复配对必须暴露（第二次未命中）
	p := newToolPairer()
	id := p.call("n1", "echo", "")
	if pc, ok := p.result("n1", "echo"); !ok || pc.ID != id {
		t.Fatalf("首次配对应命中: %+v", pc)
	}
	if _, ok := p.result("n1", "echo"); ok {
		t.Fatal("重复结果应未命中（duplicate）")
	}
}

func TestToolPairerAnnotateViolation(t *testing.T) {
	// 守卫违规批注：按 args digest 联查 open 声明；结果配对时带回 verdict
	p := newToolPairer()
	dig := argsDigest(`{"name":"skill-a"}`)
	id := p.call("n1", "use_skill", dig)

	sid, ok := p.annotateViolation(dig, "name_mismatch")
	if !ok || sid != id {
		t.Fatalf("批注应命中声明: got %q want %s (ok=%v)", sid, id, ok)
	}
	// 未知 digest 未命中
	if _, ok := p.annotateViolation(argsDigest(`{"name":"nope"}`), "name_mismatch"); ok {
		t.Fatal("未知 digest 不应命中")
	}
	// 结果配对带回 verdict
	pc, ok := p.result("n1", "use_skill")
	if !ok || pc.Verdict != "name_mismatch" {
		t.Fatalf("结果应带回违规批注: %+v", pc)
	}
}

func TestToolPairerConcurrent(t *testing.T) {
	// OnViolation 来自并行工具 goroutine，与 drain 循环的 OnEvent 并发——race 检测下的并发安全
	p := newToolPairer()
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(2)
		go func(i int) {
			defer wg.Done()
			p.call(string(rune('a'+i%26)), "use_skill", argsDigest(`{"n":`+string(rune('0'+i%10))+`}`))
		}(i)
		go func() {
			defer wg.Done()
			p.annotateViolation(argsDigest(`{"name":"x"}`), "checksum_mismatch")
			p.result("", "use_skill")
			p.openCount()
		}()
	}
	wg.Wait()
}
