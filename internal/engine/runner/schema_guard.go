// 工具输出契约漂移标注（批次二百九十五，advisory 三件套之三）：outputSchema 声明
// 工具的结构化输出经 protocol.ValidateStructured 客户端 SHOULD 校验（批次一百一十一
// 注册表同源），违规此前只计数（ObserveToolSchemaViolation）不标注——漂移在模型面
// 完全隐形，模型拿着错位字段继续推理。本装饰器把违规升级为「结果尾部带标注」的
// advisory 中间态（批一百一十一「只观测不阻断」决策的推进：仍不拒绝不降级，但
// 模型知道这份数据的契约面不新鲜）。
//
// 装配位置纪律（预算/掩码/标注层序）：校验必须打在**原始输出**上——预算截断会把
// JSON 信封拦腰砍断，截断后校验=假漂移（原 inline 校验点的存量隐患）；标注追加在
// 尾部由下游截断层保留（budgetTool 头尾各 40% 保尾）。故本装饰器装在 identity
// 校验之外（checksum 打原文）、预算/掩码/注入标注层之内。
package runner

import (
	"context"
	"fmt"

	"github.com/cloudwego/eino/components/tool"

	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"
	"git.enjoye.top/enjoydream/bianque/internal/metrics"
	"git.enjoye.top/enjoydream/bianque/tools/serverkit"
)

// schemaDriftNote 契约漂移标注文案（尾注追加，不改写原文）。
func schemaDriftNote(verr error) string {
	return fmt.Sprintf("\n\n【schema 漂移标注】本工具输出未通过其 outputSchema 声明校验（%v）——字段形态可能与文档契约不一致，按参考数据消费，关键字段请以实际观测复核。", verr)
}

// WithSchemaGuard 契约校验+漂移标注装饰（无声明工具原样返回——不声明=不校验是
// 注册表的合法态）。
func WithSchemaGuard(server, name string, t tool.InvokableTool) tool.InvokableTool {
	if _, ok := serverkit.OutputSchema(server, name); !ok {
		return t
	}
	return &schemaGuardTool{InvokableTool: t, server: server, name: name}
}

type schemaGuardTool struct {
	tool.InvokableTool
	server string
	name   string
}

func (t *schemaGuardTool) InvokableRun(ctx context.Context, argsJSON string, opts ...tool.Option) (string, error) {
	out, err := t.InvokableTool.InvokableRun(ctx, argsJSON, opts...)
	if err != nil {
		return out, err
	}
	schema, ok := serverkit.OutputSchema(t.server, t.name)
	if !ok {
		return out, nil
	}
	if verr := protocol.ValidateStructured(schema, out); verr != nil {
		metrics.ObserveToolSchemaViolation(t.server, t.name)
		out += schemaDriftNote(verr)
	}
	return out, nil
}
