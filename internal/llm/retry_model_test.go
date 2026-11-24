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

// TestRetryModelWithToolsKeepsRetryConfig 钉派生配置沿用（批676）：WithTools 此前
// 丢 maxRetries/baseDelay ⇒ 零值=首次 429 即「耗尽（0 次）」——工具路径（loop 绑工具
// 必经）全灭退避，纯问答轮正常。行为判据=派生实例对 2 次 429 仍能重试至成功；
// 配置丢失时会 1 次调用即耗尽报错。
func TestRetryModelWithToolsKeepsRetryConfig(t *testing.T) {
	inner := &fakeThrottleModel{failN: 2, scriptErr: errors.New("error, status code: 429, status: 429 Too Many Requests, message: Throttling")}
	m := newFastRetry(inner)
	derived, err := m.WithTools(nil)
	if err != nil {
		t.Fatalf("WithTools: %v", err)
	}
	msg, err := derived.Generate(context.Background(), []*schema.Message{{Content: "hi"}})
	if err != nil || msg.Content != "ok" {
		t.Fatalf("派生实例应沿用重试配置: msg=%v err=%v", msg, err)
	}
	if inner.calls != 3 {
		t.Fatalf("派生后应调用 3 次（2 败+1 成，配置丢失则 1 次耗尽）: %d", inner.calls)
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

// isThrottled 限流形态判据（批次三百四十七补测——此前该函数零测试）。
// 收紧动机：裸 Contains("429") 会把 token 数误判成限流，而退避是 2+4+8+16+32≈62s
// 串行等待，误判一次就让会话卡满一分钟。
func TestIsThrottled(t *testing.T) {
	// 真限流形态：429（裸或带上下文）与错误码形态的 rate_limit 都要命中。
	for _, msg := range []string{
		"429",
		"429 Too Many Requests",
		"error, status code: 429, Throttling",
		"rate_limit_error",
		"RateLimitError: slow down",
	} {
		if !isThrottled(errors.New(msg)) {
			t.Errorf("应判限流: %s", msg)
		}
	}
	// 散文形态的 rate limit **不判**：ops 采集工具确实会查出带该字样的接口配额信息，
	// 那种情况退避 ≈62s 是纯浪费（错误码形态无空格才命中，见 throttleRe 注释）。
	if isThrottled(errors.New("服务端提示 rate limit your requests")) {
		t.Error("散文 rate limit 不应判限流")
	}
	// 非限流形态：429 只是**更长数字的一部分**，词边界应拒掉。这才是本次收紧真正
	// 消灭的误伤源——token 数（1429 tokens）、向量维度（4290）、条数（4290 条）在
	// LLM 错误串里的出现频率远高于真实 429。
	//
	// 已知取舍（不钉成断言）：独立成词的 429（哪怕是计数）仍判限流。裸 "429" 是
	// 生产实弹的限流形态（批次二百二十九 552 次 429），既有 TestRetryModelOnRetryAttempt
	// 就用它；为了一个罕见计数把真限流漏判，代价高于偶发多等一轮。
	for _, msg := range []string{
		"prompt: 1429 tokens exceeds context",
		"embedding vector length 4290 mismatch",
		"重试 4290 次后仍失败：连接 1429 号节点超时",
	} {
		if isThrottled(errors.New(msg)) {
			t.Errorf("429 作为更长数字的一部分不应判限流: %s", msg)
		}
	}
	if isThrottled(nil) {

		t.Error("nil 不应判限流")
	}
}

// TestRetryModelOnLLMRetryExhausted 2026-10-22（生产实弹补）：限流重试**耗尽**必须
// 回调 OnLLMRetryExhausted —— 耗尽是失败**定型**的那个点，也是唯一能直接表达
// 「LLM 不可用」的信号（llm_calls 只在成功时自增；单一模型无主备时 failovers/breaker
// 同样不出现 ⇒ 生产那场「整场 LLM 全挂」在事件/指标/告警三处全静默）。
//
// 三条：① 耗尽回调 1 次；② 重试后成功零回调（还在重试 ≠ 不可用）；③ 非 429 零回调。
func TestRetryModelOnLLMRetryExhausted(t *testing.T) {
	var got []string
	old := OnLLMRetryExhausted
	OnLLMRetryExhausted = func(model string, attempts int) { got = append(got, model) }
	defer func() { OnLLMRetryExhausted = old }()

	// ① 耗尽：回调一次。
	inner := &fakeThrottleModel{failN: 99, scriptErr: errors.New("429")}
	m := newFastRetry(inner)
	if _, err := m.Generate(context.Background(), []*schema.Message{{Content: "hi"}}); err == nil {
		t.Fatal("耗尽应报错")
	}
	if len(got) != 1 {
		t.Fatalf("耗尽应回调 1 次: %v", got)
	}

	// ② 重试后成功：零回调（还在重试不等于不可用）。
	got = nil
	inner = &fakeThrottleModel{failN: 2, scriptErr: errors.New("429")}
	m = newFastRetry(inner)
	if _, err := m.Generate(context.Background(), []*schema.Message{{Content: "hi"}}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("重试后成功不该回调: %v", got)
	}

	// ③ 非 429 透传：零回调。
	got = nil
	inner = &fakeThrottleModel{failN: 99, scriptErr: errors.New("500")}
	m = newFastRetry(inner)
	_, _ = m.Generate(context.Background(), []*schema.Message{{Content: "hi"}})
	if len(got) != 0 {
		t.Fatalf("非 429 不该回调: %v", got)
	}
}
