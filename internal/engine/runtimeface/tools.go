package runtimeface

import (
	"context"
	"encoding/json"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

	"github.com/oekit/pkg/errors"

	"github.com/oagentkit/goagent-runtime/pipeline"
)

// PipelineTools 把 eino 工具面转成 runtime pipeline 工具面（面1b，批668）。
//
// 全有或全无：任一工具不可直调（非 InvokableTool）或 Info 失败即整体报错——
// 调用方据此回落 agentrun。**不静默丢工具**：静默丢=系统提示通告的工具面与
// 实际能力面失配（prompt-tools 一致性纪律的反面）。
//
// 转换语义：
//   - Handler = InvokableRun 直通（入参 JSON 文本原样进、出参原样出；执行
//     前的装饰——repeat guard/掩码/身份——都在被包装的工具本体里，随转换继承）；
//   - Safe 不声明（false=最弱处理）：本仓工具幂等性未经宿主逐个断言，施加
//     失败按结果未知处理，不冒领幂等；
//   - Parameters：eino ToolInfo 的 json_schema 形态回转 JSON Schema 原文
//     （params 形态不硬造——参数模式不进模型提示只影响提示质量，执行面不受
//     影响；如实缺省）。
func PipelineTools(ctx context.Context, tools []tool.BaseTool) ([]pipeline.Tool, error) {
	out := make([]pipeline.Tool, 0, len(tools))
	for _, t := range tools {
		info, err := t.Info(ctx)
		if err != nil {
			return nil, errors.Wrap(err, "runtimeface: 读取工具 Info 失败")
		}
		it, ok := t.(tool.InvokableTool)
		if !ok {
			return nil, errors.Newf("runtimeface: 工具 %s 非可直调形态（agentloop 只接 InvokableTool）", info.Name)
		}
		pt := pipeline.Tool{
			Name:        info.Name,
			Description: info.Desc,
			Handler: func(hctx context.Context, args []byte) (string, error) {
				return it.InvokableRun(hctx, string(args))
			},
		}
		if raw, ok := paramsJSONSchema(info); ok {
			pt.Parameters = raw
		}
		out = append(out, pt)
	}
	return out, nil
}

// paramsJSONSchema 从 eino ToolInfo 回转 JSON Schema 原文。只认 json_schema
// 形态（MarshalJSON 直取）；params 形态返回 false（不硬造 Schema——转换出
// 一个与原义有出入的模式比缺省更坏）。
func paramsJSONSchema(info *schema.ToolInfo) ([]byte, bool) {
	if info.ParamsOneOf == nil {
		return nil, false
	}
	b, err := json.Marshal(info)
	if err != nil {
		return nil, false
	}
	var tmp struct {
		JSONSchema json.RawMessage `json:"json_schema,omitempty"`
	}
	if err := json.Unmarshal(b, &tmp); err != nil || len(tmp.JSONSchema) == 0 {
		return nil, false
	}
	return tmp.JSONSchema, true
}

// AliasTools 为既有 pipeline 工具追加**别名条目**（面2，批669）：键=规范名
// （pipeline.Tool.Name），值=别名列表（与 eino compose.ToolAliasConfig 的
// NameAliases 同形）。别名条目复制规范条目的全部规格（Description/Parameters/
// Safe/NeedsApproval/IdempotencyKey），Handler 直通规范条目——模型用任一写法
// 命中同一执行体，规格也一致（agentrun 侧 eino aliasConfigs 的等价形态）。
//
// 重名防护：别名若与既有规范名或已登记别名冲突则跳过该别名（pipeline.New
// 对重名 fail-fast，装配前避开；同名裸名来自两个 server 的既有语义=只取
// 第一个，由调用方在上游已经裁好）。
func AliasTools(pipe []pipeline.Tool, aliases map[string][]string) []pipeline.Tool {
	if len(aliases) == 0 {
		return pipe
	}
	taken := make(map[string]bool, len(pipe)+len(aliases))
	for _, t := range pipe {
		taken[t.Name] = true
	}
	out := pipe
	for _, t := range pipe {
		for _, a := range aliases[t.Name] {
			if a == "" || taken[a] {
				continue
			}
			entry := t // 规格复制（值拷贝）；Handler 同一函数值=同一执行体
			entry.Name = a
			taken[a] = true
			out = append(out, entry)
		}
	}
	return out
}
