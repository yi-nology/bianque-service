package contract

// mention.go -- @ 引用标记注入的引擎面窄接口（M1b-2，service issue #17）。
//
// 解析器与检索渲染的**机制单源在 service/mention**（叶包，零仓内依赖）——本包
// 只定义编排消费的窄接口（service-engine-facade-only 层界：service 不 import
// engine，接口由引擎持、宿主经组合根薄壳适配，hosts.go 同款手法）。
//
// 词表与 fail-open 口径见 service/mention 包注释：闭集 skill|knowledge|file
// （专家=钉扎语义不走标记，spec section 0.3.5A）；不合法形态原样透传永不阻断。
//
// 注入纪律：只拼 LLM 面（flowInput），路由面用原始输入（与附件块同纪律）。

import "context"

// MentionResolver @ 引用标记检索渲染面（nil=关闭，注入面整体不启用）。
// 实现保证：无标记=空串；单 ref 检索失败=占位行（fail-open，不返回错误）。
type MentionResolver interface {
	// RenderBlock 整输入解析+渲染注入块（【用户引用资源】头+逐条目）。
	RenderBlock(ctx context.Context, sessionID, input string) string
}
