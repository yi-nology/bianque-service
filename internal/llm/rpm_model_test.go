package llm

import (
	"context"
	"testing"
	"time"

	einomodel "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

// mockCmdModel 直通桩（计数+可编程延迟）。
type rpmMockModel struct{ calls int }

func (m *rpmMockModel) Generate(ctx context.Context, input []*schema.Message, opts ...einomodel.Option) (*schema.Message, error) {
	m.calls++
	return &schema.Message{Content: "ok"}, nil
}

func (m *rpmMockModel) Stream(ctx context.Context, input []*schema.Message, opts ...einomodel.Option) (*schema.StreamReader[*schema.Message], error) {
	m.calls++
	return nil, nil
}

func (m *rpmMockModel) WithTools(tools []*schema.ToolInfo) (einomodel.ToolCallingChatModel, error) {
	return m, nil
}

// TestRPMModelUnlimitedPassthrough 未配置（nil store）=同实例直通，链形状不变。
func TestRPMModelUnlimitedPassthrough(t *testing.T) {
	m := &rpmMockModel{}
	got := withRPM(m, "model-x", nil)
	if got != einomodel.ToolCallingChatModel(m) {
		t.Fatal("未配置时应原样返回同实例")
	}
}

// TestRPMModelPacesBurst 令牌桶节奏：burst 用尽后第 N+1 次调用必须等待补桶。
func TestRPMModelPacesBurst(t *testing.T) {
	store := newRPMStore(600, 5) // 10/s，burst 5：前 5 发瞬时，第 6 发等 ~100ms
	m := &rpmMockModel{}
	wrapped := withRPM(m, "model-x", store).(*RPMModel)
	start := time.Now()
	ctx := context.Background()
	for i := 0; i < 6; i++ {
		if _, err := wrapped.Generate(ctx, nil); err != nil {
			t.Fatalf("第 %d 发失败: %v", i+1, err)
		}
	}
	el := time.Since(start)
	if el < 80*time.Millisecond {
		t.Fatalf("第 6 发未节奏化等待（耗时 %v）——限速未生效", el)
	}
	if m.calls != 6 {
		t.Fatalf("内层应被调用 6 次，实际 %d", m.calls)
	}
}

// TestRPMModelWithToolsSharesStore 派生共享同一 store（批676 缺陷钉同款）。
func TestRPMModelWithToolsSharesStore(t *testing.T) {
	store := newRPMStore(60, 0)
	m := withRPM(&rpmMockModel{}, "model-x", store).(*RPMModel)
	derived, err := m.WithTools(nil)
	if err != nil {
		t.Fatalf("派生失败: %v", err)
	}
	d, ok := derived.(*RPMModel)
	if !ok {
		t.Fatalf("派生应仍是 RPMModel，实际 %T", derived)
	}
	if d.store != m.store {
		t.Fatal("派生丢失同一 store——工具路径将绕过限速（批676 同族缺陷）")
	}
}

// TestNewRPMStoreZeroUnlimited 0=不限（nil），正数正常建仓。
func TestNewRPMStoreZeroUnlimited(t *testing.T) {
	if newRPMStore(0, 0) != nil {
		t.Fatal("rpm=0 应返回 nil（不限直通）")
	}
	if newRPMStore(-1, 0) != nil {
		t.Fatal("负值应返回 nil")
	}
	if newRPMStore(60, 0) == nil {
		t.Fatal("rpm=60 应建仓")
	}
}
