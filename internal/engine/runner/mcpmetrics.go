// MCP 工具调用观测（批次五十六 B）：采集面与编排直调双路统一的 metrics 挂点。
// 时延计真实调用时长（并发档排队在锁外——包装位于并发治理之内层）。
// audit/observability 口径：只记 server/tool/结局/时延，不记参数值（用户输入保护，
// 对标 ZCode 调用日志只记参数键）。
package runner

import (
	"context"
	"time"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

	"git.enjoye.top/enjoydream/bianque/internal/metrics"
)

// mcpMetricsTool 计时+计数包装（最内层——池出口 errorAsObservation 之上，业务失败
// 已降级为观察文本 err==nil，故 outcome 只区分 ok/error 两态）。
type mcpMetricsTool struct {
	server, name string
	inner        tool.InvokableTool
}

func (t *mcpMetricsTool) Info(ctx context.Context) (*schema.ToolInfo, error) {
	return t.inner.Info(ctx)
}

func (t *mcpMetricsTool) InvokableRun(ctx context.Context, args string, opts ...tool.Option) (string, error) {
	start := time.Now()
	out, err := t.inner.InvokableRun(ctx, args, opts...)
	outcome := "ok"
	if err != nil {
		outcome = "error"
	}
	metrics.ObserveMCPTool(t.server, t.name, outcome, time.Since(start).Seconds())
	return out, err
}

// withMCPMetrics nil 安全包装（name 为空跳过——不可名工具不进基数治理面）。
func withMCPMetrics(server, name string, t tool.InvokableTool) tool.InvokableTool {
	if name == "" {
		return t
	}
	return &mcpMetricsTool{server: server, name: name, inner: t}
}
