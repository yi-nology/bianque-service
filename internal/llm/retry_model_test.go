// RetryModel 429 退避重试语义（批次二百二十九）：限流错误按 2s/4s/8s 退避重试
// （测试用 1ms 基准——装饰器参数化只留内部常量，测试以短基准 fake 验证行为非时长）、
// 非 429 错误透传不重试、耗尽后错误浮出、ctx 取消即停。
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

// fakeThrottleModel 脚本化错误序列：前 failN 次返回 scriptErr，其后成功。
type fakeThrottleModel struct {
	failN     int
	calls     int
	scriptErr error
}

func (f *fakeThrottleModel) Generate(ctx context.Context, _ []*schema.Message, _ ...einomodel.Option) (*schema.Message, error) {
	f.calls++
	if f.calls <= f.failN {
		return nil, f.scriptErr
	}
	return &schema.Message{Content: "ok"}, nil
}

func (f *fakeThrottleModel) WithTools([]*schema.ToolInfo) (einomodel.ToolCallingChatModel, error) {
	return f, nil
}
func (f *fakeThrottleModel) Stream(ctx context.Context, _ []*schema.Message, _ ...einomodel.Option) (*schema.StreamReader[*schema.Message], error) {
	return nil, errors.New("stream not implemented in fake")
}

func newFastRetry(inner einomodel.BaseChatModel) *RetryModel {
	m := NewRetryModel(inner, "fake")
	m.maxRetries, m.baseDelay = retryMaxRetries, time.Millisecond
	return m
}

func TestRetryModelRetriesThrottled(t *testing.T) {
	inner := &fakeThrottleModel{failN: 2, scriptErr: errors.New("error, status code: 429, status: 429 Too Many Requests, message: Throttling")}
	m := newFastRetry(inner)
	msg, err := m.Generate(context.Background(), []*schema.Message{{Content: "hi"}})
	if err != nil || msg.Content != "ok" {
		t.Fatalf("429 两次后应成功: msg=%v err=%v", msg, err)
	}
	if inner.calls != 3 {
		t.Fatalf("应调用 3 次（2 败+1 成）: %d", inner.calls)
	}
}

func TestRetryModelPassesThroughNon429(t *testing.T) {
	inner := &fakeThrottleModel{failN: 99, scriptErr: errors.New("error, status code: 500, status: 500 Internal Server Error")}
	m := newFastRetry(inner)
	_, err := m.Generate(context.Background(), []*schema.Message{{Content: "hi"}})
	if err == nil || inner.calls != 1 {
		t.Fatalf("非 429 应一次透传不重试: calls=%d err=%v", inner.calls, err)
	}
}

func TestRetryModelExhaustsRetries(t *testing.T) {
	inner := &fakeThrottleModel{failN: 99, scriptErr: errors.New("error, status code: 429, Throttling")}
	m := newFastRetry(inner)
	_, err := m.Generate(context.Background(), []*schema.Message{{Content: "hi"}})
	if err == nil || inner.calls != retryMaxRetries+1 {
		t.Fatalf("耗尽应返回错误且调用 %d 次: calls=%d err=%v", retryMaxRetries+1, inner.calls, err)
	}
	if !strings.Contains(err.Error(), "限流重试耗尽") {
		t.Fatalf("耗尽错误应带说明: %v", err)
	}
}

func TestRetryModelCtxCancelDuringBackoff(t *testing.T) {
	inner := &fakeThrottleModel{failN: 99, scriptErr: errors.New("429 Throttling")}
	m := newFastRetry(inner)
	m.baseDelay = time.Hour // 退避中取消即停，不等满
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := m.Generate(ctx, []*schema.Message{{Content: "hi"}})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("退避中取消应回 ctx.Err: %v", err)
	}
}
