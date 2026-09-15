package llm

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	einomodel "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

// flakyModel 可编程失败替身：记录真实调用次数。
type flakyModel struct {
	calls   int
	failFor int // 前 N 次调用返回错误
}

func (m *flakyModel) Generate(_ context.Context, _ []*schema.Message, _ ...einomodel.Option) (*schema.Message, error) {
	m.calls++
	if m.calls <= m.failFor {
		return nil, errors.New("upstream 503")
	}
	return &schema.Message{Content: "ok"}, nil
}
func (m *flakyModel) Stream(_ context.Context, _ []*schema.Message, _ ...einomodel.Option) (*schema.StreamReader[*schema.Message], error) {
	return nil, errors.New("stream unsupported in stub")
}
func (m *flakyModel) WithTools(_ []*schema.ToolInfo) (einomodel.ToolCallingChatModel, error) {
	return m, nil
}

// 连续失败达阈值开熔断；冷却期内 fail-fast（不再打底层）；冷却期满半开探测成功闭合。
func TestBreakerModelTripAndRecover(t *testing.T) {
	inner := &flakyModel{failFor: 2}
	var opened string
	bm := NewBreakerModel(inner, "m-primary", 2, 60*time.Millisecond)
	bm.OnOpen = func(modelName, lastErr string) { opened = modelName + "|" + lastErr }

	ctx := context.Background()
	// 前两次：真实调用且失败透传。
	if _, err := bm.Generate(ctx, nil); err == nil || !strings.Contains(err.Error(), "503") {
		t.Fatalf("第 1 次应透传底层错误, got %v", err)
	}
	if _, err := bm.Generate(ctx, nil); err == nil {
		t.Fatal("第 2 次应失败")
	}
	if opened == "" || !strings.Contains(opened, "m-primary") {
		t.Fatalf("达阈值应触发 OnOpen, got %q", opened)
	}
	// 第 3 次：熔断中 fail-fast，底层不再被调用。
	if _, err := bm.Generate(ctx, nil); err == nil || !strings.Contains(err.Error(), "熔断中") {
		t.Fatalf("熔断期应 fail-fast, got %v", err)
	}
	if inner.calls != 2 {
		t.Fatalf("熔断期不得打底层: calls=%d", inner.calls)
	}
	// 冷却期满：半开探测放行，底层恢复 → 闭合。
	time.Sleep(70 * time.Millisecond)
	resp, err := bm.Generate(ctx, nil)
	if err != nil || resp == nil || resp.Content != "ok" {
		t.Fatalf("半开探测应放行并成功: %v %v", resp, err)
	}
	// 闭合后正常透传。
	if _, err := bm.Generate(ctx, nil); err != nil {
		t.Fatalf("闭合后应正常: %v", err)
	}
	if inner.calls != 4 {
		t.Fatalf("调用计数不符: %d", inner.calls)
	}
}

// 调用方语义的失败（ctx 取消/超时）不计入连续失败——不因用户取消误开熔断。
func TestBreakerModelIgnoresCallerCancel(t *testing.T) {
	inner := &flakyModel{failFor: 99}
	bm := NewBreakerModel(inner, "m-primary", 2, time.Minute)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for i := 0; i < 5; i++ {
		if _, err := bm.Generate(ctx, nil); err == nil {
			t.Fatal("ctx 已取消，调用应失败")
		}
	}
	// 用未取消 ctx 验证熔断未打开：调用应打到底层（返回 503 而非「熔断中」）。
	if _, err := bm.Generate(context.Background(), nil); strings.Contains(err.Error(), "熔断中") {
		t.Fatal("ctx 取消类失败不得计入熔断")
	}
}

// WithTools 派生实例共享熔断状态。
func TestBreakerModelWithToolsSharesState(t *testing.T) {
	inner := &flakyModel{failFor: 1}
	bm := NewBreakerModel(inner, "m-primary", 1, time.Minute)
	if _, err := bm.Generate(context.Background(), nil); err == nil {
		t.Fatal("应失败并计 1 次连续失败")
	}
	tw, err := bm.WithTools(nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Generate(context.Background(), nil); err == nil || !strings.Contains(err.Error(), "熔断中") {
		t.Fatalf("派生实例应共享熔断状态: %v", err)
	}
}
