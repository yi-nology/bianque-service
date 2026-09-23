// url server 串行化（批次五十三续）：k8sgpt 等第三方 url MCP server 存在上游
// 并发崩溃 bug（Go runtime concurrent map write，实弹 09-23 两次），bianque 侧
// 对发往同一 url server 的工具调用加 per-server 信号量串行化——规避上游并发
// 缺陷，代价仅是该 server 的吞吐退化为串行（诊断场景可接受）。
package mcpclient

import (
	"context"
	"sync"

	"github.com/cloudwego/eino/components/tool"
)

var urlSerials sync.Map // server → chan struct{}（容量 1 的信号量）

func serialAcquire(server string) func() {
	c, _ := urlSerials.LoadOrStore(server, make(chan struct{}, 1))
	ch := c.(chan struct{})
	ch <- struct{}{}
	return func() { <-ch }
}

// serialTool url server 工具串行包装：同 server 的调用排队执行。
type serialTool struct {
	server string
	tool.InvokableTool
}

func (t serialTool) InvokableRun(ctx context.Context, args string, opts ...tool.Option) (string, error) {
	release := serialAcquire(t.server)
	defer release()
	return t.InvokableTool.InvokableRun(ctx, args, opts...)
}

// WithURLSerial url server 工具串行包装（仅对 url 模式 server 使用；command 模式
// 子进程天然按调用串行，无需包装）。
func WithURLSerial(server string, t tool.BaseTool) tool.BaseTool {
	if it, ok := t.(tool.InvokableTool); ok {
		return serialTool{server: server, InvokableTool: it}
	}
	return t
}
