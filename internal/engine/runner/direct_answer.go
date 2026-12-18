package runner

import (
	"context"
	"strings"

	"github.com/cloudwego/eino/schema"
	"github.com/oagentkit/llm/obsx"
	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/llm"
)

// DirectAnswerRequest 单次直答请求（概念/知识类问答）：无工具、无 ReAct、
// 无统一报告 JSON 协议——系统提示与用户问题各一条消息直接调模型。
type DirectAnswerRequest struct {
	AgentSlug         string // 归因/选模 slug（空=platform/generalist）
	CaseID            string
	SessionID         string
	StepID            uint64
	Thinking          string
	ModelProfile      string
	CustomInstruction string
	SystemPrompt      string
	Query             string
}

// AnswerDirect 单次无工具 LLM 直答（P5 概念/知识类问题未配置公开资料检索时的兜底）。
// 仍走会话选模链（thinking/profile/BYO）与用量归因（eino callbacks 自动记 llm_usage），
// 但不装配工具、不解析统一报告 JSON；空回复/调用失败返回错误由调用方降级。
func (r *Runner) AnswerDirect(ctx context.Context, req DirectAnswerRequest) (answer, modelName string, err error) {
	if r == nil || r.models == nil {
		return "", "", ekiterrors.Newf("直答模型未装配")
	}
	agent := strings.TrimSpace(req.AgentSlug)
	if agent == "" {
		agent = "platform/generalist"
	}
	ctx = obsx.WithStage(ctx, agent)
	var stepID *uint64
	if req.StepID != 0 {
		sid := req.StepID
		stepID = &sid
	}
	ctx = llm.WithAttribution(ctx, llm.Attribution{
		SessionID: req.SessionID, CaseID: req.CaseID, StepID: stepID, Agent: agent,
	})
	model, modelName, _ := r.resolveModelChain(ctx, agent, req.Thinking, req.ModelProfile, req.SessionID)
	if model == nil {
		return "", modelName, ekiterrors.Newf("直答模型不可用")
	}
	ctx = llm.WithAttributionModel(ctx, modelName)
	ctx = llm.WithCallCounter(ctx)

	system := strings.TrimSpace(req.SystemPrompt)
	if ci := strings.TrimSpace(req.CustomInstruction); ci != "" {
		if runes := []rune(ci); len(runes) > customInstructionMaxRunes {
			ci = string(runes[:customInstructionMaxRunes])
		}
		system += "\n\n" + customInstructionHeader + "\n" + ci
	}
	out, gerr := model.Generate(ctx, []*schema.Message{
		{Role: schema.System, Content: system},
		{Role: schema.User, Content: req.Query},
	})
	if gerr != nil {
		return "", modelName, ekiterrors.Wrap(gerr, "直答模型调用失败")
	}
	if out == nil || strings.TrimSpace(out.Content) == "" {
		return "", modelName, ekiterrors.Newf("直答模型返回为空")
	}
	return strings.TrimSpace(out.Content), modelName, nil
}
