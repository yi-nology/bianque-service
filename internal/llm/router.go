// Package llm 组装 LLM 模型链：缺省快链 + 强模型前缀链（PHASE1_PLAN §2 决策 6）。
// 选链语义对齐 agentkit llm.StageRouter（精确/最长前缀/缺省链）；因 agentrun 直用
// eino BaseChatModel（无 ctx stage 注入），这里按 agent slug 显式选链，接口形态保持一致。
package llm

import (
	"context"
	"fmt"
	"os"
	"time"

	einomodel "github.com/cloudwego/eino/components/model"

	agentkitllm "git.enjoye.top/enjoydream/agentkit/llm"
	"git.enjoye.top/enjoydream/bianque/internal/conf"
)

// MockEnv 开关：置 "1" 时全链走 mock 桩（测试/演示，不花钱）。
const MockEnv = "BQ_LLM_MOCK"

// OnModelFailover 模型 failover 观测钩子（main 装配到 metrics；nil=静默）。
// 装饰器本体已沉淀 agentkit/llm.NewFailoverModel（v0.9.4）；钩子留在 bianque 包级，
// main 启动时序（先建路由后注册）经闭包运行时读取保持无关。
var OnModelFailover func(from, to, reason string)

// ModelRouter 按 agent slug 选链：精确命中 → 最长前缀 → 缺省链。
type ModelRouter struct {
	def         einomodel.BaseChatModel
	defName     string
	strong      map[string]einomodel.BaseChatModel // 前缀 → 强模型链
	strongNames map[string]string                  // 前缀 → 模型名（ModelName 归因/定价用）
	mock        bool
}

// NewModelRouter 依据配置装配。mock 条件：BQ_LLM_MOCK=1，或 API Key/模型名未配置。
func NewModelRouter(ctx context.Context, cfg *conf.Config) (*ModelRouter, error) {
	apiKey := os.Getenv(cfg.LLM.APIKeyEnv)
	mock := os.Getenv(MockEnv) == "1" || apiKey == "" || cfg.LLM.Model == ""
	if mock {
		// defName 给稳定标识（定价表/事件展示用；RunInfo.Type 拿到的是 "MockChatModel" 组件类型）
		return &ModelRouter{def: NewMockChatModel(), defName: "mock-model", mock: true}, nil
	}

	build := func(modelName string) (einomodel.BaseChatModel, error) {
		p, err := agentkitllm.NewOpenAIProvider(ctx, agentkitllm.OpenAIProviderConfig{
			BaseURL:         cfg.LLM.BaseURL,
			APIKey:          apiKey,
			Model:           modelName,
			ContextTokens:   cfg.LLM.ContextTokens,
			MaxOutputTokens: cfg.LLM.MaxOutputTokens,
			Timeout:         time.Duration(cfg.LLM.Timeout),
		})
		if err != nil {
			return nil, err
		}
		return p.Model(), nil
	}

	// wrapFailover 主模型 + 备份模型 failover 装饰（fallback 未配置/同名=原样返回）。
	// 装饰器语义见 agentkit/llm：主失败且 ctx 存活即切备，钩子经闭包运行时读包级变量。
	// 熔断（break_model）：连续失败开熔断包在主模型位——冷却期内主模型秒败，failover
	// 直接切备，故障期不再每环节先吃满一次主模型超时。fallback 未配置时不装配（无备
	// 可切，fail-fast 只会让抖动更快变成硬失败）。
	wrapFailover := func(primary einomodel.BaseChatModel, primaryName string) (einomodel.BaseChatModel, error) {
		if cfg.LLM.FallbackModel == "" || cfg.LLM.FallbackModel == primaryName {
			return primary, nil
		}
		if cfg.LLM.Breaker.Enable == nil || *cfg.LLM.Breaker.Enable {
			bm := NewBreakerModel(primary, primaryName, cfg.LLM.Breaker.Trip,
				time.Duration(cfg.LLM.Breaker.Cooldown))
			bm.OnOpen = func(modelName, lastErr string) {
				if OnModelBreakerOpen != nil {
					OnModelBreakerOpen(modelName, lastErr)
				}
			}
			primary = bm
		}
		fb, err := build(cfg.LLM.FallbackModel)
		if err != nil {
			return nil, fmt.Errorf("装配备份模型链: %w", err)
		}
		fm := agentkitllm.NewFailoverModel(primary, fb, primaryName, cfg.LLM.FallbackModel)
		fm.OnFailover = func(from, to, reason string) {
			if OnModelFailover != nil {
				OnModelFailover(from, to, reason)
			}
		}
		return fm, nil
	}

	defRaw, err := build(cfg.LLM.Model)
	if err != nil {
		return nil, fmt.Errorf("装配缺省模型链: %w", err)
	}
	def, err := wrapFailover(defRaw, cfg.LLM.Model)
	if err != nil {
		return nil, err
	}
	r := &ModelRouter{def: def, defName: cfg.LLM.Model}
	if cfg.LLM.StrongModel != "" && cfg.LLM.StrongModel != cfg.LLM.Model {
		smRaw, err := build(cfg.LLM.StrongModel)
		if err != nil {
			return nil, fmt.Errorf("装配强模型链: %w", err)
		}
		sm, err := wrapFailover(smRaw, cfg.LLM.StrongModel)
		if err != nil {
			return nil, err
		}
		// 前缀注册（治理敏感/生成类 agent；数据化到 etc llm.strong_prefixes，空=内置默认）。
		prefixes := cfg.LLM.StrongPrefixes
		if len(prefixes) == 0 {
			prefixes = defaultStrongPrefixes
		}
		r.strong = make(map[string]einomodel.BaseChatModel, len(prefixes))
		r.strongNames = make(map[string]string, len(prefixes))
		for _, p := range prefixes {
			r.strong[p] = sm
			r.strongNames[p] = cfg.LLM.StrongModel
		}
	}
	return r, nil
}

// defaultStrongPrefixes 强模型链默认前缀（治理敏感/生成类 agent）——etc llm.strong_prefixes
// 可覆盖（2026-09-12 审查：原为硬编码两键，无法经配置调档）。
var defaultStrongPrefixes = []string{"workflow/heal-plan", "specialists/security-assistant"}

// NewStaticRouter 测试装配：单一模型充当全部链。
func NewStaticRouter(m einomodel.BaseChatModel) *ModelRouter {
	return &ModelRouter{def: m, defName: "static"}
}

// bestPrefixKey 最长前缀键：For/ModelName 共用的选链内核（精确命中由调用方先查）。
// 同长度两个不同前缀不可能同时命中同一 slug，遍历顺序无关、结果确定。
func bestPrefixKey[T any](m map[string]T, slug string) (string, bool) {
	bestLen := 0
	bestKey, found := "", false
	for prefix := range m {
		if len(prefix) > bestLen && hasPrefix(slug, prefix) {
			bestKey, bestLen, found = prefix, len(prefix), true
		}
	}
	return bestKey, found
}

// For 按 slug 选模型链（精确 → 最长前缀 → 缺省）。
func (r *ModelRouter) For(slug string) einomodel.BaseChatModel {
	if m, ok := r.strong[slug]; ok {
		return m
	}
	if key, ok := bestPrefixKey(r.strong, slug); ok {
		return r.strong[key]
	}
	return r.def
}

// ModelName 按 slug 返回实际使用的模型名（与 For 同一选链逻辑）——llm_usage 归因与
// 定价键用（eino RunInfo.Type 只给组件类型如 "OpenAI"，拿不到模型名）。
func (r *ModelRouter) ModelName(slug string) string {
	if name, ok := r.strongNames[slug]; ok {
		return name
	}
	if key, ok := bestPrefixKey(r.strongNames, slug); ok {
		return r.strongNames[key]
	}
	return r.defName
}

// Mock 返回是否处于 mock 模式。
func (r *ModelRouter) Mock() bool { return r.mock }

func hasPrefix(s, prefix string) bool {
	return len(s) >= len(prefix) && s[:len(prefix)] == prefix
}
