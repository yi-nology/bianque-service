// Package runtimeface 面1接缝：把 bianque 的 eino 模型面适配到
// goagent-runtime 的 chat.Model 窄接口，让 agentloop 能驱动本仓的模型。
//
// # 渐进迁移面序（批667 定案，用户令「深度去升级使用框架」选渐进迁移）
//
//	面1 工具执行/预算/快照恢复（本包=模型面第一批）→ 面2 事件面 → 面3 审批/链织入
//	批668（面1b）= 工具转换（tool.BaseTool→pipeline.Tool）+ Runner.Run 双路切换
//	  （agentrun | agentloop，简单无钩子 LLM 环节先翻，端到端用例钉行为）。
//
// # 批656「不接」三判据的逐面消解
//
//   - 判据①机制族不同（事件溯源 vs 快照溯源）：面1 只迁执行面——bianque 的
//     事件面保留为观测层（协议事件照发），runtime checkpoint 只承担 agentloop
//     自己的恢复锚点；两族并存不互斥（事件=给人看的审计流，快照=给循环续跑的
//     进度点）。全量事件族退役=面2 之后的独立决策。
//   - 判据②宿主钩子缺失（approvals/chains/SSE/LiveActivity）：面1 的环节是
//     **无钩子的纯 LLM 环节**（无审批、无链分支），钩子面留在 agentrun 路径，
//     面3 才逐个接（runtime 的 ApprovalGate/Joint/ForceFinalPrompt 已在
//     goagent-runtime v0.6.0 备好接缝，批657-664 上抛）。
//   - 判据③cluster 面批587/588 预判（dispatch 不迁 worker.Loop）：维持不迁——
//     面1 只动单会话回合循环，派发/认领/心跳面零接触。
package runtimeface

import (
	"context"
	"encoding/json"
	"io"

	einomodel "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	"github.com/eino-contrib/jsonschema"

	"github.com/oekit/pkg/errors"

	"github.com/oagentkit/goagent-runtime/chat"
)

// EinoModel 把 eino BaseChatModel 适配成 runtime chat.Model 窄接口。
//
// 转换语义：
//   - 消息角色 system/user/assistant/tool 一一映射；tool 消息的 ToolName 从
//     历史里 assistant 的工具调用反查（chat.Message 不带工具名，eino/部分
//     供应商需要它）；
//   - 工具面：chat.ToolSpec → eino ToolInfo（Parameters 原文解析成
//     jsonschema.Schema）；经 WithTools 绑定后调用；
//   - 流式（面2，批669）：ChatRequest.OnDelta 非 nil 时优先走 eino Stream
//     （旁路面——分片经 OnDelta 逐片回调，最终响应经框架归并器拼出，与非
//     流式语义一致）；流建立失败回落整段 Generate（宿主降级整段接收，OnDelta
//     未被回调过=零双发）；流中途失败如实上抛（已回调过分片，回落会双发）；
//   - 响应：Content 透传，ToolCalls 逐个映射（eino FunctionCall →
//     chat.ToolCall）。模型没给 ID 时留空——agentloop 在入历史**之前**
//     用 NewID 铸造（幂等键原材料），适配层不抢这活。流式路径的推理内容
//     只进增量事件、不进响应（chat.ChatResponse 无该字段；与 agentrun 路径
//     「reasoning 是事件面资产」同口径）。
type EinoModel struct {
	base einomodel.BaseChatModel
	opts []einomodel.Option // per-call Option（思考档 extra_body 透传缝，批670）
}

// NewEinoModel 包装一个 eino 模型面（零 per-call 选项）。
func NewEinoModel(base einomodel.BaseChatModel) *EinoModel {
	return &EinoModel{base: base}
}

// NewEinoModelWith 包装一个 eino 模型面并附 per-call Option（每次
// Generate/Stream 调用透传——与 agentrun 路径 cfg.ModelOptions 同语义）。
func NewEinoModelWith(base einomodel.BaseChatModel, opts []einomodel.Option) *EinoModel {
	return &EinoModel{base: base, opts: opts}
}

// Chat 实现 chat.Model。
func (m *EinoModel) Chat(ctx context.Context, req chat.ChatRequest) (chat.ChatResponse, error) {
	msgs, err := toEinoMessages(req.Messages)
	if err != nil {
		return chat.ChatResponse{}, err
	}
	// 流式优先（OnDelta 非 nil 且流建立成功）；其余一律整段 Generate。
	if req.OnDelta != nil {
		if resp, established, serr := m.chatStream(ctx, msgs, req); established {
			return resp, serr
		}
	}
	return m.chatGenerate(ctx, msgs, req)
}

// chatStream 流式调用：分片回调 OnDelta + 框架归并器拼响应。
// established=false 表示流**建立**失败（未消费任何分片、OnDelta 未回调），
// 调用方可安全回落整段；established=true 时 err 为消费期错误（如实上抛）。
func (m *EinoModel) chatStream(ctx context.Context, msgs []*schema.Message, req chat.ChatRequest) (chat.ChatResponse, bool, error) {
	var resp chat.ChatResponse
	caller, err := m.callerFor(req)
	if err != nil {
		return resp, false, err
	}
	stream, err := caller.Stream(ctx, msgs, m.opts...)
	if err != nil {
		return resp, false, err
	}
	established := true
	defer stream.Close()
	agg := &chat.DeltaAggregator{}
	var usage *chat.Usage
	for {
		msg, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return resp, established, errors.Wrap(err, "runtimeface: 流式消费失败")
		}
		if msg == nil {
			continue
		}
		if msg.Content != "" {
			d := chat.Delta{Kind: chat.DeltaKindText, Text: msg.Content}
			agg.Add(d)
			req.OnDelta(d)
		}
		if msg.ReasoningContent != "" {
			// reasoning 只进增量旁路、不进归并器（上游契约：归并文本=正文，
			// reasoning 是事件面资产，混入会污染 ChatResponse.Content）。
			req.OnDelta(chat.Delta{Kind: chat.DeltaKindReasoning, Text: msg.ReasoningContent})
		}
		for _, tc := range msg.ToolCalls {
			idx := 0
			if tc.Index != nil {
				idx = *tc.Index
			}
			d := chat.Delta{Kind: chat.DeltaKindToolCall, ToolCall: &chat.ToolCallFragment{
				Index: idx, ID: tc.ID, Name: tc.Function.Name, Arguments: tc.Function.Arguments,
			}}
			agg.Add(d)
			req.OnDelta(d)
		}
		// eino 的 usage 是累计值且只在末帧出现 ⇒ 缓冲到流末尾单次发射
		// （chat.Usage 是增量语义——累计单次发射与增量累加等价，归并器口径
		// 与本文件的「边界」注释一致）。
		if msg.ResponseMeta != nil && msg.ResponseMeta.Usage != nil {
			usage = &chat.Usage{
				PromptTokens:     msg.ResponseMeta.Usage.PromptTokens,
				CompletionTokens: msg.ResponseMeta.Usage.CompletionTokens,
				TotalTokens:      msg.ResponseMeta.Usage.TotalTokens,
			}
		}
	}
	if usage != nil {
		d := chat.Delta{Kind: chat.DeltaKindUsage, Usage: usage}
		agg.Add(d)
		req.OnDelta(d)
	}
	return agg.Response(), established, nil
}

// chatGenerate 整段调用（原逻辑；流建立失败时的回落形态）。
func (m *EinoModel) chatGenerate(ctx context.Context, msgs []*schema.Message, req chat.ChatRequest) (chat.ChatResponse, error) {
	caller, err := m.callerFor(req)
	if err != nil {
		return chat.ChatResponse{}, err
	}
	out, err := caller.Generate(ctx, msgs, m.opts...)
	if err != nil {
		return chat.ChatResponse{}, errors.Wrap(err, "runtimeface: 模型调用失败")
	}
	if out == nil {
		return chat.ChatResponse{}, errors.New("runtimeface: 模型返回空响应")
	}
	var resp chat.ChatResponse
	resp.Content = out.Content
	for _, fc := range out.ToolCalls {
		resp.ToolCalls = append(resp.ToolCalls, chat.ToolCall{
			ID:        fc.ID,
			Name:      fc.Function.Name,
			Arguments: fc.Function.Arguments,
		})
	}
	return resp, nil
}

// chatCaller 流/整段两用的调用载体（Generate+Stream 二方法最小面）。
type chatCaller interface {
	Generate(ctx context.Context, msgs []*schema.Message, opts ...einomodel.Option) (*schema.Message, error)
	Stream(ctx context.Context, msgs []*schema.Message, opts ...einomodel.Option) (*schema.StreamReader[*schema.Message], error)
}

// callerFor 按工具面选调用载体：有工具经 WithTools 绑定（绑定面同时具备
// Generate/Stream），无工具直用底层模型。
func (m *EinoModel) callerFor(req chat.ChatRequest) (chatCaller, error) {
	if len(req.Tools) == 0 {
		return toolCaller{m.base}, nil
	}
	tc, ok := m.base.(einomodel.ToolCallingChatModel)
	if !ok {
		return nil, errors.New("runtimeface: 模型不支持工具调用（未实现 ToolCallingChatModel.WithTools）")
	}
	infos, err := toToolInfos(req.Tools)
	if err != nil {
		return nil, err
	}
	bound, err := tc.WithTools(infos)
	if err != nil {
		return nil, errors.Wrap(err, "runtimeface: 绑定工具失败")
	}
	return bound, nil
}

// toolCaller 无工具场景的调用载体（Generate/Stream 直通底层模型）。
type toolCaller struct{ m einomodel.BaseChatModel }

func (c toolCaller) Generate(ctx context.Context, msgs []*schema.Message, opts ...einomodel.Option) (*schema.Message, error) {
	return c.m.Generate(ctx, msgs, opts...)
}

func (c toolCaller) Stream(ctx context.Context, msgs []*schema.Message, opts ...einomodel.Option) (*schema.StreamReader[*schema.Message], error) {
	return c.m.Stream(ctx, msgs, opts...)
}

// toEinoMessages chat 消息 → eino 消息（角色映射 + tool 消息补 ToolName）。
func toEinoMessages(msgs []chat.Message) ([]*schema.Message, error) {
	// 第一遍：assistant 的工具调用 id→name（tool 消息只有 ToolCallID，
	// eino/供应商需要 ToolName——从历史反查，不猜）。
	toolNames := map[string]string{}
	for _, m := range msgs {
		if m.Role == chat.RoleAssistant {
			for _, c := range m.ToolCalls {
				toolNames[c.ID] = c.Name
			}
		}
	}
	out := make([]*schema.Message, 0, len(msgs))
	for _, m := range msgs {
		em := &schema.Message{Content: m.Content}
		switch m.Role {
		case chat.RoleSystem:
			em.Role = schema.System
		case chat.RoleUser:
			em.Role = schema.User
		case chat.RoleAssistant:
			em.Role = schema.Assistant
			for _, c := range m.ToolCalls {
				em.ToolCalls = append(em.ToolCalls, schema.ToolCall{
					ID:   c.ID,
					Type: "function",
					Function: schema.FunctionCall{
						Name:      c.Name,
						Arguments: c.Arguments,
					},
				})
			}
		case chat.RoleTool:
			em.Role = schema.Tool
			em.ToolCallID = m.ToolCallID
			em.ToolName = toolNames[m.ToolCallID]
		default:
			return nil, errors.Newf("runtimeface: 未知消息角色 %q", m.Role)
		}
		out = append(out, em)
	}
	return out, nil
}

// toToolInfos chat 工具面 → eino ToolInfo（Parameters 原文解析成
// jsonschema；空 = 不声明参数模式，与 chat.ToolSpec 语义一致）。
func toToolInfos(specs []chat.ToolSpec) ([]*schema.ToolInfo, error) {
	infos := make([]*schema.ToolInfo, 0, len(specs))
	for _, s := range specs {
		info := &schema.ToolInfo{Name: s.Name, Desc: s.Description}
		if s.Parameters != "" {
			var js jsonschema.Schema
			if err := json.Unmarshal([]byte(s.Parameters), &js); err != nil {
				return nil, errors.Wrapf(err, "runtimeface: 工具 %s 参数模式解析失败", s.Name)
			}
			info.ParamsOneOf = schema.NewParamsOneOfByJSONSchema(&js)
		}
		infos = append(infos, info)
	}
	return infos, nil
}
