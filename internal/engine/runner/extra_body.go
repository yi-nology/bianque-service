package runner

// per-request extra_body 透传接线（批次二百五十八，经 agentkit v0.14.5
// agentrun.Config.ModelOptions → adk.WithChatModelOptions → eino openai
// WithExtraFields）。会话思考档 on/off 各自映射一组 provider-specific 请求体字段
// （conf llm.thinking_extra_body / llm.fast_extra_body，map[string]any 原样并入
// OpenAI 兼容请求体顶层）——给「thinking 参数直传而非仅换链」的端点的可选升级。
// 缺省两 map 皆空=零注入（思考档维持既有换模型链实现，router.go Resolve）；auto 档
// 与 judge 治理链恒不下发（合议质量不随会话档位漂移，同选模/悬空回落纪律）。

import (
	"github.com/cloudwego/eino-ext/components/model/openai"
	einomodel "github.com/cloudwego/eino/components/model"

	"git.enjoye.top/enjoydream/bianque/internal/llm"
)

// WithExtraBody 注入两档请求体扩展映射（组合根从 conf.LLMConfig 读取；nil/空=对应档
// 不注入）。两 map 独立：on 档走 thinkingExtra，off 档走 fastExtra，auto/空档不注入。
func (r *Runner) WithExtraBody(thinkingExtra, fastExtra map[string]any) *Runner {
	r.thinkingExtra = thinkingExtra
	r.fastExtra = fastExtra
	return r
}

// modelOptionsFor 按思考档 + 环节 slug 组 per-call Option：judge 链或未配 map 或非
// on/off 档 → nil（零漂移）。返回单元素切片承载 WithExtraFields（eino 实现专属
// option，穿过装饰链到 openai.ChatModel 顶层请求体）。
func (r *Runner) modelOptionsFor(slug, thinking string) []einomodel.Option {
	if slug == llm.JudgeSlug {
		return nil
	}
	var body map[string]any
	switch thinking {
	case "on":
		body = r.thinkingExtra
	case "off":
		body = r.fastExtra
	default: // auto/空：不下发（既有换链语义足够，参数直传是端点特定升级）
		return nil
	}
	if len(body) == 0 {
		return nil
	}
	return []einomodel.Option{openai.WithExtraFields(body)}
}
