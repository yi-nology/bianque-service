// Package llm 组装 LLM 模型链：缺省快链 + 强模型前缀链（PHASE1_PLAN §2 决策 6）。
// 选链语义对齐 agentkit llm.StageRouter（精确/最长前缀/缺省链）；因 agentrun 直用
// eino BaseChatModel（无 ctx stage 注入），这里按 agent slug 显式选链，接口形态保持一致。
package llm

import (
	"context"
	"fmt"
	"os"

	einomodel "github.com/cloudwego/eino/components/model"

	agentkitllm "git.enjoye.top/enjoydream/agentkit/llm"
	"git.enjoye.top/enjoydream/bianque/internal/conf"
)

// MockEnv 开关：置 "1" 时全链走 mock 桩（测试/演示，不花钱）。
const MockEnv = "BQ_LLM_MOCK"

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
			BaseURL: cfg.LLM.BaseURL,
			APIKey:  apiKey,
			Model:   modelName,
		})
		if err != nil {
			return nil, err
		}
		return p.Model(), nil
	}

	def, err := build(cfg.LLM.Model)
	if err != nil {
		return nil, fmt.Errorf("装配缺省模型链: %w", err)
	}
	r := &ModelRouter{def: def, defName: cfg.LLM.Model}
	if cfg.LLM.StrongModel != "" && cfg.LLM.StrongModel != cfg.LLM.Model {
		sm, err := build(cfg.LLM.StrongModel)
		if err != nil {
			return nil, fmt.Errorf("装配强模型链: %w", err)
		}
		// 前缀注册（对应治理敏感/生成类 agent）。
		r.strong = map[string]einomodel.BaseChatModel{
			"workflow/heal-plan":             sm,
			"specialists/security-assistant": sm,
		}
		r.strongNames = map[string]string{
			"workflow/heal-plan":             cfg.LLM.StrongModel,
			"specialists/security-assistant": cfg.LLM.StrongModel,
		}
	}
	return r, nil
}

// NewStaticRouter 测试装配：单一模型充当全部链。
func NewStaticRouter(m einomodel.BaseChatModel) *ModelRouter {
	return &ModelRouter{def: m, defName: "static"}
}

// For 按 slug 选模型链（精确 → 最长前缀 → 缺省）。
func (r *ModelRouter) For(slug string) einomodel.BaseChatModel {
	if m, ok := r.strong[slug]; ok {
		return m
	}
	bestLen := 0
	var best einomodel.BaseChatModel
	for prefix, m := range r.strong {
		if len(prefix) > bestLen && hasPrefix(slug, prefix) {
			best, bestLen = m, len(prefix)
		}
	}
	if best != nil {
		return best
	}
	return r.def
}

// ModelName 按 slug 返回实际使用的模型名（与 For 同一选链逻辑）——llm_usage 归因与
// 定价键用（eino RunInfo.Type 只给组件类型如 "OpenAI"，拿不到模型名）。
func (r *ModelRouter) ModelName(slug string) string {
	if name, ok := r.strongNames[slug]; ok {
		return name
	}
	bestLen := 0
	best := ""
	for prefix, name := range r.strongNames {
		if len(prefix) > bestLen && hasPrefix(slug, prefix) {
			best, bestLen = name, len(prefix)
		}
	}
	if best != "" {
		return best
	}
	return r.defName
}

// Mock 返回是否处于 mock 模式。
func (r *ModelRouter) Mock() bool { return r.mock }

func hasPrefix(s, prefix string) bool {
	return len(s) >= len(prefix) && s[:len(prefix)] == prefix
}
