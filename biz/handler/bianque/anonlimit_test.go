// anonlimit_test.go — 预鉴权 per-IP 限流守卫矩阵（批次一百六十四）。
package bianque

import (
	"context"
	"net"
	"testing"

	"github.com/cloudwego/hertz/pkg/app"
)

func runGuard(t *testing.T, h app.HandlerFunc, path, xff string) int {
	t.Helper()
	c := &app.RequestContext{}
	c.Request.URI().SetPath(path)
	if xff != "" {
		c.Request.Header.Set("X-Forwarded-For", xff)
	}
	h(context.Background(), c)
	return c.Response.StatusCode()
}

// 阈值内放行；达阈 429（同 IP）；其他 IP 不连带；不在限流面的路径不受闸。
// IP 分桶经 XFF：测试把可信代理清单设为全通（0.0.0.0/0），clientIP 采信 XFF。
func TestAnonIPRateGuard(t *testing.T) {
	if AnonIPRateGuard(0) != nil || AnonIPRateGuard(-1) != nil {
		t.Fatal("perMin<=0 应返回 nil（显式关）")
	}

	deps.TrustedProxies = []*net.IPNet{{IP: net.IPv4zero, Mask: net.CIDRMask(0, 32)}}
	defer func() { deps.TrustedProxies = nil }()

	h := AnonIPRateGuard(3)
	for i := 0; i < 3; i++ {
		if got := runGuard(t, h, "/api/v1/shares/tok", "1.1.1.1"); got != 200 {
			t.Fatalf("阈值内第 %d 次应放行, got %d", i+1, got)
		}
	}
	if got := runGuard(t, h, "/api/v1/shares/tok", "1.1.1.1"); got != 429 {
		t.Fatalf("达阈应 429, got %d", got)
	}
	// hooks/alerts/auth 同桶族也被限（同 IP 共享桶）。
	if got := runGuard(t, h, "/api/v1/hooks/src", "1.1.1.1"); got != 429 {
		t.Fatalf("同族路径共享桶, got %d", got)
	}
	// 其他 IP 独立桶。
	if got := runGuard(t, h, "/api/v1/shares/tok", "2.2.2.2"); got != 200 {
		t.Fatalf("其他 IP 不应连带, got %d", got)
	}
	// 非限流面路径不受闸。
	if got := runGuard(t, h, "/api/v1/sessions", "1.1.1.1"); got != 200 {
		t.Fatalf("非限流面路径不受闸, got %d", got)
	}
	if got := runGuard(t, h, "/api/v1/sharesX/x", "1.1.1.1"); got != 200 {
		t.Fatalf("前缀碰撞路径不应误限, got %d", got)
	}
}
