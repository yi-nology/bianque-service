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

// 状态迁移钩子（批次五百八十二，concurrency v0.38.0 的 WithBreakerStateChangeHandler）：
// closed→open→half-open→closed 全链可见，且每次真实迁移**恰一次**。
//
// 为什么钉它：旧实现靠「记录前后 State() 比对」推「刚打开」，半开探测失败的重开与
// 探测成功的闭合**都看不见**（上次态在锁外读）。本用例把三态往返逐条钉住——
// 特别是 half-open→closed（恢复信号），它是指标面唯一能证明「真的恢复了」的证据。
func TestBreakerModelStateTransitions(t *testing.T) {
	prev := OnModelBreakerTransition
	var got []string
	OnModelBreakerTransition = func(name, from, to string) {
		got = append(got, name+" "+from+"->"+to)
	}
	defer func() { OnModelBreakerTransition = prev }()

	inner := &flakyModel{failFor: 1}
	bm := NewBreakerModel(inner, "m-trans", 1, 30*time.Millisecond)
	ctx := context.Background()

	// 第 1 次失败：达阈值（trip=1）→ closed→open。
	if _, err := bm.Generate(ctx, nil); err == nil {
		t.Fatal("第 1 次应失败并触发熔断")
	}
	// 冷却期满 → 半开探测成功 → half-open→closed。
	time.Sleep(60 * time.Millisecond)
	if _, err := bm.Generate(ctx, nil); err != nil {
		t.Fatalf("冷却期满后的探测应成功: %v", err)
	}

	want := []string{
		"m-trans closed->open",
		"m-trans open->half-open",
		"m-trans half-open->closed",
	}
	if len(got) != len(want) {
		t.Fatalf("迁移序列不符: got %v want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("第 %d 次迁移不符: got %q want %q（全序列 %v）", i, got[i], want[i], got)
		}
	}
}
