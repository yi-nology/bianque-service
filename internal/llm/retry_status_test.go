package llm

// 限流判定的**结构化状态码通道**判据（批次五百八十二，吃 oagentkit/llm v0.26.0 的
// provider 状态码契约红利，上游 llm#210）。
//
// 两个通道是**并集**：状态码 429 直接命中（即使错误串里没有任何限流词）；否则落回
// 既有文本正则。本文件钉三件事：
//  ① 结构化通道真的能穿透包装层被采信（新增覆盖，不依赖文案）；
//  ② 文本兜底逐字未变（裸 429 命中 / 散文 throttl 不命中）；
//  ③ 新增通道**不收窄**既有判定（状态码非 429 但文本命中仍算限流）——误判方向
//     决定代价：判成瞬态只是白等退避，判成永久=放弃自愈。

import (
	"errors"
	"fmt"
	"testing"
)

// typedStatusErr 实现 HTTPStatusCode() int 的 provider 错误（上游 v0.26 起的契约形态）。
type typedStatusErr struct {
	code int
	msg  string
}

func (e *typedStatusErr) Error() string       { return e.msg }
func (e *typedStatusErr) HTTPStatusCode() int { return e.code }

// legacyStatusErr 只实现 StatusCode() int 的老 SDK 形态。
type legacyStatusErr struct {
	code int
	msg  string
}

func (e *legacyStatusErr) Error() string   { return e.msg }
func (e *legacyStatusErr) StatusCode() int { return e.code }

func TestIsThrottledStructuredStatus(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		// ① 结构化通道：文案里没有任何限流词，状态码 429 也必须判中。
		{"typed 429 无文案线索", &typedStatusErr{code: 429, msg: "upstream rejected"}, true},
		{"legacy StatusCode 429", &legacyStatusErr{code: 429, msg: "upstream rejected"}, true},
		// 包装层（fmt %w / %v 链）不截断结构化通道。
		{"typed 429 经 %w 包装", fmt.Errorf("call model: %w", &typedStatusErr{code: 429, msg: "x"}), true},
		// ② 文本兜底逐字未变。
		{"裸 429 文本", errors.New("error, status code: 429"), true},
		{"rate_limit 无空格", errors.New("RateLimitError: slow down"), true},
		{"散文 throttle 不命中（本仓刻意不收该词族）", errors.New("please throttle the connection"), false},
		// ③ 新增通道不收窄：状态码非 429，但文本命中 ⇒ 仍按限流（保守侧）。
		{"typed 500 且文本命中", &typedStatusErr{code: 500, msg: "gateway: rate_limit exceeded"}, true},
		{"typed 500 无文本线索", &typedStatusErr{code: 500, msg: "internal error"}, false},
		{"nil", nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isThrottled(tc.err); got != tc.want {
				t.Fatalf("isThrottled(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}
