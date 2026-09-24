package mcpclient

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
)

// slowTool 可控延迟的工具假体（并发时序验证用）。
type slowTool struct {
	delay time.Duration
	enter atomic.Int64 // 在飞计数
	max   atomic.Int64 // 在飞峰值
}

func (t *slowTool) Info(context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{Name: "slow"}, nil
}

func (t *slowTool) InvokableRun(ctx context.Context, _ string, _ ...tool.Option) (string, error) {
	cur := t.enter.Add(1)
	for {
		old := t.max.Load()
		if cur <= old || t.max.CompareAndSwap(old, cur) {
			break
		}
	}
	time.Sleep(t.delay)
	t.enter.Add(-1)
	return "ok", nil
}

// runN 并发调 n 次工具并等待全部完成。
func runN(t *testing.T, t_ tool.BaseTool, n int) {
	t.Helper()
	it, ok := t_.(tool.InvokableTool)
	if !ok {
		t.Fatal("应为 InvokableTool")
	}
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := it.InvokableRun(context.Background(), "{}"); err != nil {
				t.Errorf("调用失败: %v", err)
			}
		}()
	}
	wg.Wait()
}

// TestSerialMode 整 server 互斥：并发调用在锁上排队，峰值在飞=1。
func TestSerialMode(t *testing.T) {
	st := &slowTool{delay: 30 * time.Millisecond}
	wrapped := WithURLConcurrency("k8sgpt", "serial", true, st)
	runN(t, wrapped, 4)
	if got := st.max.Load(); got != 1 {
		t.Fatalf("serial 档峰值在飞应=1，得 %d", got)
	}
}

// TestAnnotationsMode 注解驱动：安全工具读读并行（峰值>1），同 server 混入非安全
// 工具时读写互斥（安全+非安全混跑峰值受锁约束，不超并发读+1 写）。
func TestAnnotationsMode(t *testing.T) {
	safe := &slowTool{delay: 50 * time.Millisecond}
	runN(t, WithURLConcurrency("ds", "annotations", true, safe), 4)
	if got := safe.max.Load(); got < 2 {
		t.Fatalf("annotations 档安全工具应读读并行（峰值≥2），得 %d", got)
	}
	// 非安全工具走写锁：同一 server 上与非安全工具互斥
	unsafe := &slowTool{delay: 30 * time.Millisecond}
	mixed := WithURLConcurrency("ds2", "annotations", false, unsafe)
	runN(t, mixed, 3)
	if got := unsafe.max.Load(); got != 1 {
		t.Fatalf("annotations 档非安全工具应互斥（峰值=1），得 %d", got)
	}
}

// TestConcurrentMode 直通：无锁，峰值=并发数；mode 为空（非 url server）原样透传。
func TestConcurrentMode(t *testing.T) {
	free := &slowTool{delay: 50 * time.Millisecond}
	runN(t, WithURLConcurrency("mine", "concurrent", false, free), 4)
	if got := free.max.Load(); got != 4 {
		t.Fatalf("concurrent 档应全并行（峰值=4），得 %d", got)
	}
	if got := WithURLConcurrency("cmd", "", false, free); got != tool.BaseTool(free) {
		t.Fatal("mode 为空应原样透传不包装")
	}
}
