package llm

// 限流退避耗尽的**类型通道**判据（spec 2026-10-22 §5.5）。
//
// 背景：链节点的节点级重试要判「这次失败是不是瞬态」。判据若落在错误文本上
// （匹配 "429"），就是 AGENTS.md 记的那类系统性技术债——本仓错误串会拼进任意
// 文本（工具输出片段、模型自由文本），裸数字误伤是常态。
//
// 正解是**生产者给类型**：限流耗尽这一层自己知道「这是瞬态、原样重试有意义」，
// 于是它自报（实现 Retryable() bool），下游按类型问。
//
// 本文件钉两件事：①错误文案**逐字不变**（运维读到的还是老样子）；
// ②类型通道真的能被下游捡到（toolfail.Classify 走 errors.As 链）。

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/cloudwego/eino/schema"
	"github.com/yi-nology/goagent-kernel/toolfail"
)

// TestThrottleExhaustedTextUnchanged 限流耗尽的错误文案逐字不变。
//
// 判据形状：文案里的「限流重试耗尽」与原始错误都要在——运维排障靠它，
// 而「加类型不改文案」是本条纪律的另一半（只加类型不改文案 ⇒ 既有日志/告警
// 规则/运维习惯全部不受影响）。
func TestThrottleExhaustedTextUnchanged(t *testing.T) {
	orig := errors.New("error, status code: 429, Throttling")
	err := &throttleExhausted{err: orig}
	got := err.Error()
	if got != orig.Error() {
		t.Fatalf("错误文案应逐字不变: got %q want %q", got, orig.Error())
	}
	// 链仍能穿透到原始错误（errors.Is 不被包装层截断）。
	if !errors.Is(err, orig) {
		t.Fatalf("包装层应保留底层错误链")
	}
}

// TestThrottleExhaustedSelfReportsRetryable 自报通道可被下游按类型捡到。
func TestThrottleExhaustedSelfReportsRetryable(t *testing.T) {
	err := error(&throttleExhausted{err: errors.New("boom")})
	if !toolfail.Retryable(err) {
		t.Fatalf("限流耗尽错误应被判为可重试（自报通道）")
	}
	if cls := toolfail.Classify(err); cls != toolfail.ClassSelfReported {
		t.Fatalf("分类应为自报，实际 %v", cls)
	}
}

// TestPlainErrorNotRetryable 普通错误不得被判成可重试。
//
// 反向判据：自报通道若对任何错误都成立，下游会对永久失败也重试——
// 白等一轮退避（此前实测 ≈62s 串行卡死会话）。
func TestPlainErrorNotRetryable(t *testing.T) {
	if toolfail.Retryable(errors.New("permanent failure")) {
		t.Fatalf("普通错误不应被判为可重试")
	}
	if toolfail.Retryable(nil) {
		t.Fatalf("nil 不应被判为可重试")
	}
}

// TestThrottleExhaustedKeepsTextPrefix 真实限流路径的文案形态不变。
//
// 这里走真实调用路径（fakeThrottleModel 一直 429），确认生产链路上
// 「llm: <模型> 限流重试耗尽（N 次）: <原始>」这段文案没被类型包装改写。
func TestThrottleExhaustedKeepsTextPrefix(t *testing.T) {
	inner := &fakeThrottleModel{failN: 99, scriptErr: errors.New("error, status code: 429, Throttling")}
	m := newFastRetry(inner)
	ctx := WithAttribution(context.Background(), Attribution{SessionID: "s1", CaseID: "c1", Agent: "a", Model: "m"})
	_, err := m.Generate(ctx, []*schema.Message{{Content: "hi"}})
	if err == nil {
		t.Fatal("持续限流应报错")
	}
	if !strings.Contains(err.Error(), "限流重试耗尽") {
		t.Fatalf("错误文案应含「限流重试耗尽」: %q", err.Error())
	}
	if !strings.Contains(err.Error(), "429") {
		t.Fatalf("错误文案应保留原始错误: %q", err.Error())
	}
	// 类型通道：这次失败对下游是可重试的瞬态。
	if !toolfail.Retryable(err) {
		t.Fatalf("限流耗尽的真实路径应自报可重试: %q", err.Error())
	}
}
