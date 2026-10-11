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

// TestRetryModelOnRetryAttempt 批三百零七：调用级重试留痕——每次真重试（退避等待已
// 结束）回调一次，attempt=物理尝试序号（≥2）；成功尝试不回调；ctx 归因透传；
// 耗尽路径回调数=重试上限。
func TestRetryModelOnRetryAttempt(t *testing.T) {
	var attempts []int
	var atts []Attribution
	old := OnRetryAttempt
	OnRetryAttempt = func(a Attribution, attempt int, lastErr error) {
		if lastErr == nil {
			t.Error("留痕必须带上次错误")
		}
		attempts = append(attempts, attempt)
		atts = append(atts, a)
	}
	defer func() { OnRetryAttempt = old }()

	inner := &fakeThrottleModel{failN: 2, scriptErr: errors.New("error, status code: 429, Throttling")}
	m := newFastRetry(inner)
	ctx := WithAttribution(context.Background(), Attribution{SessionID: "s1", CaseID: "c1", Agent: "a", Model: "m"})
	if _, err := m.Generate(ctx, []*schema.Message{{Content: "hi"}}); err != nil {
		t.Fatal(err)
	}
	// 2 败→2 次重试留痕（尝试序号 2、3），成功的第 4 次尝试不留
	if len(attempts) != 2 || attempts[0] != 2 || attempts[1] != 3 {
		t.Fatalf("留痕序号不符: %v", attempts)
	}
	if atts[0].SessionID != "s1" || atts[0].CaseID != "c1" || atts[0].Model != "m" {
		t.Fatalf("归因透传不符: %+v", atts[0])
	}

	// 耗尽路径：重试上限次全留痕（失败是结果不吞留痕）
	attempts = nil
	inner = &fakeThrottleModel{failN: 99, scriptErr: errors.New("429")}
	m = newFastRetry(inner)
	_, _ = m.Generate(context.Background(), []*schema.Message{{Content: "hi"}})
	if len(attempts) != retryMaxRetries {
		t.Fatalf("耗尽应留 %d 次重试: %v", retryMaxRetries, attempts)
	}

	// 非 429 透传：零留痕
	attempts = nil
	inner = &fakeThrottleModel{failN: 99, scriptErr: errors.New("500")}
	m = newFastRetry(inner)
	_, _ = m.Generate(context.Background(), []*schema.Message{{Content: "hi"}})
	if len(attempts) != 0 {
		t.Fatalf("非限流不应留痕: %v", attempts)
	}
}
