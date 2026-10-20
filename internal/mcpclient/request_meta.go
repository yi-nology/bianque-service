// 请求侧上下文（批次五十六 B，对标 ZCode com.zcode/request-context）：诊断会话/
// 调用方身份经 ctx 携带，由 agentkit 池（v0.10.20 RequestMeta）注入每笔 MCP 调用的
// `_meta`——server 侧（serverkit）读出写进审计，stdio/HTTP 通用，不污染工具参数。
package mcpclient

import "context"

// CtxMetaKey ctx 键（非导出，经 WithRequestMeta/RequestMetaFromCtx 读写）。
type ctxMetaKey struct{}

// RequestMetaKeys 平台命名空间键（server 侧按前缀过滤，防业务键混入审计）。
const (
	MetaSessionID = "com.bianque/session_id"
	MetaTraceID   = "com.bianque/trace_id"
	MetaCaller    = "com.bianque/caller" // expert slug / scheduler.node / selfcheck
)

// WithRequestMeta 把请求侧上下文挂进 ctx（空值键剔除——server 侧不出现空字段）。
func WithRequestMeta(ctx context.Context, meta map[string]any) context.Context {
	clean := make(map[string]any, len(meta))
	for k, v := range meta {
		if s, ok := v.(string); ok && s == "" {
			continue
		}
		clean[k] = v
	}
	if len(clean) == 0 {
		return ctx
	}
	return context.WithValue(ctx, ctxMetaKey{}, clean)
}

// RequestMetaFromCtx 取请求侧上下文（池 RequestMeta 直通此函数；无值返回 nil）。
func RequestMetaFromCtx(ctx context.Context) map[string]any {
	if v, ok := ctx.Value(ctxMetaKey{}).(map[string]any); ok {
		return v
	}
	return nil
}

// StringFromCtx 请求侧 ctx 读一个字符串元数据键（缺失/非字符串=空串）。
//
// 为什么提供：读方（编排 runner、工具面）此前各自复制一份「取 meta → 取字符串键」
// 的样板——同一份逻辑三处复制，改键名要改三处、忘一处就是「归属判定失效」。
func StringFromCtx(ctx context.Context, key string) string {
	meta := RequestMetaFromCtx(ctx)
	if meta == nil {
		return ""
	}
	if v, ok := meta[key].(string); ok {
		return v
	}
	return ""
}
