// run_http_test.go — /metrics 抓取令牌闸单测（批次一百六十二攻击面收敛）。
package main

import (
	"context"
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
	run := func(path, auth string) int {
		c := &app.RequestContext{}
		c.Request.URI().SetPath(path)
		if auth != "" {
			c.Request.Header.Set("Authorization", auth)
		}
		h(context.Background(), c)
		return c.Response.StatusCode()
	}
	if got := run("/metrics", "Bearer tok-123"); got != 200 {
		t.Fatalf("正确令牌应放行, got %d", got)
	}
	if got := run("/metrics", ""); got != 401 {
		t.Fatalf("缺令牌应 401, got %d", got)
	}
	if got := run("/metrics", "Bearer wrong"); got != 401 {
		t.Fatalf("错令牌应 401, got %d", got)
	}
	if got := run("/health", ""); got != 200 {
		t.Fatalf("非 metrics 路径不应受闸, got %d", got)
	}
}
