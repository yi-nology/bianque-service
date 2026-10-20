package scheduler_test

// 路由桩（拆包后随 intent 包迁走的共享测试夹具之**引用方副本**）。
//
// 纪律（拆包真成本之一）：测试 helper 跨包**不可** import 对方的 _test.go，
// 故「被引用方迁走」时，引用方复制一份自己需要的最小形态——
// 复制的是**夹具**，不是被测行为（被测行为仍只有一份实现）。
//
// 本副本只保留根包侧真正用到的能力：按脚本回复固定 JSON（Generate/Stream）。
// 意图包侧那份还带 systemPrompt/lastUserInput 断言辅助，未复制过来（无人用）。
import (
	"context"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

// routeStubModel 意图分类桩：按脚本回复固定 JSON。
type routeStubModel struct {
	reply string
	got   []*schema.Message
}

func (m *routeStubModel) Generate(_ context.Context, input []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	m.got = input
	return &schema.Message{Role: schema.Assistant, Content: m.reply}, nil
}

// Stream 桩必须提供（agentkit 已知坑：模型桩缺 Stream 会让内部路径失真）。
func (m *routeStubModel) Stream(_ context.Context, _ []*schema.Message, _ ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	sr, sw := schema.Pipe[*schema.Message](1)
	sw.Send(&schema.Message{Role: schema.Assistant, Content: m.reply}, nil)
	sw.Close()
	return sr, nil
}
