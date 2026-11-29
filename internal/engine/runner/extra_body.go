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

// modelOptionsFor 按思考档 + 环节 slug + 专家 temperature 组 per-call Option：
// judge 链恒不下发（合议质量不随档位/温度漂移）；extra_body 只在 on/off 档且配了
// map 时注入（auto/空档不下发——既有换链语义足够）；temperature>0 恒注入
// （agent.yaml 的 temperature 此前是未接线死配置面，批718 接线——seed packs
// 十余处在配）。全空 → nil（零漂移，与旧判据同形）。
func (r *Runner) modelOptionsFor(slug, thinking string, temperature float64) []einomodel.Option {
	if slug == llm.JudgeSlug {
		return nil
	}
	var opts []einomodel.Option
	switch thinking {
	case "on":
		if len(r.thinkingExtra) > 0 {
			opts = append(opts, openai.WithExtraFields(r.thinkingExtra))
		}
	case "off":
		if len(r.fastExtra) > 0 {
			opts = append(opts, openai.WithExtraFields(r.fastExtra))
		}
	default: // auto/空：extra_body 不下发（参数直传是端点特定升级）
	}
	if temperature > 0 {
		opts = append(opts, einomodel.WithTemperature(float32(temperature)))
	}
	return opts
}
