// run_http_test.go — /metrics 抓取令牌闸单测（批次一百六十二攻击面收敛）。
package main

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/cloudwego/hertz/pkg/app"
)

// token 空=nil（零行为，现行匿名抓取不变）；设置后仅 /metrics 要求 Bearer 恒时匹配，
// 其余路径透传不受闸。
func TestMetricsTokenGuard(t *testing.T) {
	if metricsTokenGuard("") != nil {
		t.Fatal("token 空应返回 nil（缺省零行为）")
	}
	h := metricsTokenGuard("tok-123")
	run := func(path, auth string) (int, []byte) {
		c := &app.RequestContext{}
		c.Request.URI().SetPath(path)
		if auth != "" {
			c.Request.Header.Set("Authorization", auth)
		}
		h(context.Background(), c)
		return c.Response.StatusCode(), c.Response.Body()
	}
	if got, _ := run("/metrics", "Bearer tok-123"); got != 200 {
		t.Fatalf("正确令牌应放行, got %d", got)
	}
	if got, _ := run("/metrics", ""); got != 401 {
		t.Fatalf("缺令牌应 401, got %d", got)
	}
	// 批A6：401 拒绝线缆须带 error_code=UNAUTHORIZED 且无嵌套 data.code
	// （UNAUTHORIZED 全服务唯一线缆站点=本闸，编码出口=bianque.CodedErrorResp）。
	if got, body := run("/metrics", "Bearer wrong"); got != 401 {
		t.Fatalf("错令牌应 401, got %d", got)
	} else {
		var env map[string]any
		if err := json.Unmarshal(body, &env); err != nil {
			t.Fatalf("401 拒绝体应为 JSON 信封: %v, raw=%s", err, string(body))
		}
		if env["code"] != float64(401) {
			t.Fatalf("401 信封 code 应为 401, got %v: %#v", env["code"], env)
		}
		if env["error_code"] != "UNAUTHORIZED" {
			t.Fatalf("401 信封应带 error_code=UNAUTHORIZED, got %v: %#v", env["error_code"], env)
		}
		// 批A6 fix M-2：凑齐五段 wire 在场断言（message 非空 + trace_id/data 字段在场）。
		if msg, ok := env["message"].(string); !ok || msg == "" {
			t.Fatalf("401 信封 message 应为非空字符串: %#v", env)
		}
		for _, key := range []string{"trace_id", "data"} {
			if _, ok := env[key]; !ok {
				t.Fatalf("401 信封 %s 字段应在场（五段 wire）: %#v", key, env)
			}
		}
		if nested, ok := env["data"].(map[string]any); ok {
			if _, hasCode := nested["code"]; hasCode {
				t.Fatalf("二次包壳：401 信封 data 内嵌套 code 字段: %#v", env)
			}
		}
	}
	if got, _ := run("/health", ""); got != 200 {
		t.Fatalf("非 metrics 路径不应受闸, got %d", got)
	}
}
