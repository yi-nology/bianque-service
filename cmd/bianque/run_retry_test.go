package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/oekit/logx"
)

// TestSetSemanticFaceRetry 三态：瞬态错误退避后成功（不白关层）；永久错误单次即返
// （413/条数不符重试无意义且拖启动）；瞬态耗尽返回末次错误。
func TestSetSemanticFaceRetry(t *testing.T) {
	log := logx.NewSlogLogger("bianque-test")

	// 瞬态→第 3 次成功（2s/4s 退避仅第一跳即成：第 2 次成功以控测试时长）
	calls := 0
	err := setSemanticFaceRetry(context.Background(), func() error {
		calls++
		if calls < 2 {
			return errors.New("语义路由面向量化失败（层关闭）: embedding: 请求失败: Post \"http://x/v1/embeddings\": EOF")
		}
		return nil
	}, log)
	if err != nil || calls != 2 {
		t.Fatalf("瞬态应重试后成功: err=%v calls=%d", err, calls)
	}

	// 永久错误不重试
	calls = 0
	err = setSemanticFaceRetry(context.Background(), func() error {
		calls++
		return errors.New("向量化失败: HTTP 413: `inputs` must have less than 512 tokens")
	}, log)
	if err == nil || calls != 1 {
		t.Fatalf("永久错误应单次即返: calls=%d", calls)
	}

	// 瞬态耗尽返回末次错误（3 次尝试=2s+4s 退避，测试等 ~6s 可接受）
	calls = 0
	start := time.Now()
	err = setSemanticFaceRetry(context.Background(), func() error {
		calls++
		return errors.New("embedding: dial tcp: connect: connection refused")
	}, log)
	if err == nil || calls != 3 {
		t.Fatalf("瞬态耗尽应 3 次上抛: calls=%d err=%v", calls, err)
	}
	if d := time.Since(start); d < 6*time.Second {
		t.Fatalf("退避节奏失真（2s/4s）: %v", d)
	}
}

func TestIsTransientEmbedErr(t *testing.T) {
	for _, msg := range []string{"EOF", "connection refused", "i/o timeout", "connection reset"} {
		if !isTransientEmbedErr(errors.New("prefix: " + msg)) {
			t.Errorf("瞬态误判永久: %s", msg)
		}
	}
	// 413 即便伴随 EOF 词面也归永久（超长确定性）
	if isTransientEmbedErr(errors.New("HTTP 413: must have less than 512 tokens EOF")) {
		t.Error("413 应判永久")
	}
	if isTransientEmbedErr(errors.New("向量化条数不符（69 != 77，层关闭）")) {
		t.Error("条数不符应判永久")
	}
	// 413 否决项必须带 HTTP 上下文（批次三百四十七）：此处的误命中方向是「误判永久」
	// = 直接放弃自愈重试，比误判瞬态代价更高。
	if isTransientEmbedErr(errors.New("HTTP 413: Request Entity Too Large")) {
		t.Error("HTTP 413 应判永久")
	}
	// 裸形态 413（网关/nginx 的标准写法，无任何上下文词）——加「必须邻接 http/status」
	// 的收紧版正是漏在这里，被独立复核抓出（批次三百四十八）。
	if isTransientEmbedErr(errors.New("413 Request Entity Too Large")) {
		t.Error("裸形态 413 应判永久")
	}
	if isTransientEmbedErr(errors.New("413 Payload Too Large, retry later")) {
		t.Error("413 Payload Too Large 应判永久")
	}
	if !isTransientEmbedErr(errors.New("prompt has 4138 tokens (EOF)")) {
		t.Error("4138 是不带上下文的更长数字，不该被 413 否决，应按 EOF 走瞬态重试")
	}
	if isTransientEmbedErr(nil) {
		t.Error("nil 不应为瞬态")
	}
}
