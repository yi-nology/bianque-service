// url server 并发治理（批次五十六，可切换三档；前身=批次五十三续的全量串行化）：
// k8sgpt 等第三方 url MCP server 存在上游并发崩溃 bug（Go runtime concurrent map
// write，实弹 09-23 两次），缺省整 server 互斥（serial）规避。v0.10.19 起池侧目录
// 携带工具注解（readOnlyHint/idempotentHint），据此提供注解驱动档：读读并发、读写
// 互斥（对标 ZCode concurrentSafe = readOnly && idempotent）。档位由 conf 装配期
// 定死（mcp.concurrency 全局 + per-server 覆盖），运行期不变。
package mcpclient

import (
	"context"
	"sync"

	"github.com/cloudwego/eino/components/tool"

	"github.com/oekit/pkg/container"
)

// urlLocks server → 锁对象（每 server 一个，首用注册；mode 以注册时为准）。
var urlLocks = container.NewMap[string, *urlLock]()

type urlLock struct {
	mu   sync.RWMutex
	mode string // serial | annotations（concurrent 不注册锁对象）
}

// acquireURL 按档取锁并返回释放函数：
//   - serial：全工具互斥（mu.Lock）——保守档；
//   - annotations：安全工具（readOnly+idempotent）读锁（mu.RLock）读读并行，
//     其余写锁（mu.Lock）与读者/写者互斥；
//   - concurrent：直通（不注册锁对象）。
func acquireURL(server, mode string, safe bool) func() {
	if mode == "concurrent" {
		return func() {}
	}
	c, _ := urlLocks.LoadOrStore(server, &urlLock{mode: mode})
	l := c
	if l.mode == "serial" || !safe {
		l.mu.Lock()
		return l.mu.Unlock
	}
	l.mu.RLock()
	return l.mu.RUnlock
}

// concurrencyTool url server 工具并发包装：按档与工具注解决定锁形态。
type concurrencyTool struct {
	server string
	mode   string
	safe   bool
	tool.InvokableTool
}

func (t concurrencyTool) InvokableRun(ctx context.Context, args string, opts ...tool.Option) (string, error) {
	release := acquireURL(t.server, t.mode, t.safe)
	defer release()
	return t.InvokableTool.InvokableRun(ctx, args, opts...)
}

// WithURLConcurrency url 模式工具并发治理包装。mode 为空或 concurrent 时不包装；
// 仅对 url 模式 server 使用（command 模式子进程由 serverkit 无状态 handler 自担
// 并发安全，无需包装）。safe = 该工具注解 ConcurrentSafe（readOnly+idempotent）；
// 注解缺省按 false（非安全）处理——保守。
func WithURLConcurrency(server, mode string, safe bool, t tool.BaseTool) tool.BaseTool {
	if mode == "" || mode == "concurrent" {
		return t
	}
	if it, ok := t.(tool.InvokableTool); ok {
		return concurrencyTool{server: server, mode: mode, safe: safe, InvokableTool: it}
	}
	return t
}
