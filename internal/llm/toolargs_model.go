package llm

import (
	"context"
	"encoding/json"
	"strings"

	einomodel "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"github.com/oekit/pkg/errors"
)

// ToolArgsModel 出站工具参数规范化装饰器（批711，D14 修复）。
//
// # 病灶（实弹证据链）
//
// 模型偶发返回空/非法/非对象的 tool_call arguments（qwen3.8-flash-2 实弹：
// todo_plan args=""，sess-1126-j4x8udag#step:288）。历史回放经 eino/go-openai
// 序列化时 `arguments,omitempty` 把空串**整键丢掉**，OpenAI 兼容网关（Python
// Jinja2 聊天模板）对三种畸形出站形态各回一个 400，三者都打死整步：
//
//   - 键缺失（空串被 omitempty 吞掉）→ 模板 TypeError「Can only get item pairs
//     from a mapping.」（D14 主形态）
//   - 非法 JSON（如 finish_reason=length 截断的半截参数）→「must be valid JSON」
//     （sess-1124-6c2374kj 同族实弹）
//   - 非对象 JSON（数组/标量/null）→「must be a JSON object」
//
// 且**重试回放同一份历史 ⇒ 同一个 400 ⇒「运行失败（含重试）」**——坏参数进了
// 历史就是毒丸，不修出站就永远救不回来。
//
// # 修法与边界
//
// 出站消息边界单点规范化：装饰器贴在 provider 内侧（build() 装配点），loop /
// agentrun / intent / judge 全部模型链必经——loop 路径（生产缺省）与 agentrun
// 逃生门路径一并覆盖，且 toEinoMessages 保持纯映射（策略不散落，判据单源）。
//
// 只碰**出站**：assistant tool_call 的 arguments 非「合法 JSON 对象串」一律收敛
// 为 "{}"。工具执行仍用模型原始参数（空串让 todo_plan 等如实报解析错、模型自行
// 纠正——执行面若归一成 "{}"，「全量替换」语义的工具会把 nil 清单当成功写入=
// 静默清空状态），事件/账本留痕也保持原值（观测面不说谎）。
//
// copy-on-write：仅在确需改写时克隆消息（agentrun 的历史是它自己持有的切片，
// 装饰器绝不原地改写调用方状态——并发回放会读到半改写的历史）。
type ToolArgsModel struct {
	inner einomodel.BaseChatModel
}

var _ einomodel.ToolCallingChatModel = (*ToolArgsModel)(nil)

// NewToolArgsModel 出站工具参数规范化装饰（贴 provider 内侧；nil 内层按原样返回
// 语义不适用——装配面永远传真实 provider）。
func NewToolArgsModel(inner einomodel.BaseChatModel) *ToolArgsModel {
	return &ToolArgsModel{inner: inner}
}

// Generate 出站消息规范化后透传。
func (m *ToolArgsModel) Generate(ctx context.Context, in []*schema.Message, opts ...einomodel.Option) (*schema.Message, error) {
	return m.inner.Generate(ctx, normalizeToolArgs(in), opts...)
}

// Stream 出站消息规范化后透传（流本身不经本层——只改入参历史）。
func (m *ToolArgsModel) Stream(ctx context.Context, in []*schema.Message, opts ...einomodel.Option) (*schema.StreamReader[*schema.Message], error) {
	return m.inner.Stream(ctx, normalizeToolArgs(in), opts...)
}

// WithTools 工具绑定转发：派生实例沿用同一规范化语义（eino 契约同
// Retry/Breaker/Governor——每轮 ReAct 都会重新派生带工具的模型，派生链上
// 少了本层 = 工具轮次绕过规范化，D14 病灶从旁路复发）。
func (m *ToolArgsModel) WithTools(tools []*schema.ToolInfo) (einomodel.ToolCallingChatModel, error) {
	iw, ok := m.inner.(einomodel.ToolCallingChatModel)
	if !ok {
		return nil, errors.Newf("llm: toolargs 内层模型不支持工具绑定 type=%T", m.inner)
	}
	w, err := iw.WithTools(tools)
	if err != nil {
		return nil, err
	}
	return &ToolArgsModel{inner: w}, nil
}

// normalizeToolArgs 出站消息工具参数规范化（copy-on-write：全量合法时原样返回
// 同一切片，零分配；确需改写才克隆外层切片+被改消息，调用方历史指针不变）。
func normalizeToolArgs(in []*schema.Message) []*schema.Message {
	var out []*schema.Message // nil = 无需改写
	for i, m := range in {
		if m == nil || len(m.ToolCalls) == 0 {
			continue
		}
		need := false
		for _, tc := range m.ToolCalls {
			if !wireJSONObject(tc.Function.Arguments) {
				need = true
				break
			}
		}
		if !need {
			continue
		}
		if out == nil {
			out = make([]*schema.Message, len(in))
			copy(out, in)
		}
		tcs := make([]schema.ToolCall, len(m.ToolCalls))
		copy(tcs, m.ToolCalls)
		for j := range tcs {
			if !wireJSONObject(tcs[j].Function.Arguments) {
				tcs[j].Function.Arguments = "{}"
			}
		}
		nm := *m // 浅克隆：只换 ToolCalls，其余字段（Content/ResponseMeta 等）共享只读
		nm.ToolCalls = tcs
		out[i] = &nm
	}
	if out == nil {
		return in
	}
	return out
}

// wireJSONObject 网关出站判据：合法 JSON **对象**串（首字符 '{' 且整体 json.Valid）。
// 空串/半截 JSON/数组/标量/null 一律不放行——三类网关 400（见文件头病灶段）。
func wireJSONObject(s string) bool {
	t := strings.TrimSpace(s)
	return len(t) > 0 && t[0] == '{' && json.Valid([]byte(t))
}
