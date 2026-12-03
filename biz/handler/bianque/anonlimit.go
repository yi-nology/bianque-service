// anonlimit.go — 匿名端点预鉴权 per-IP 限流（批次一百六十四攻击面收敛）。
// 匿名豁免路径里有四族在**鉴权之前**就有真实每请求成本：auth 族（bcrypt 口令核验/
// JWTW KS 拉取/DB 查户）、hooks/alerts webhook（HMAC 或源查库）、shares resolve
// （DB 查分享行）——被打点即放大为 CPU/DB 消耗。本守卫挂 auth 之前，per-IP 滑窗
// 拒绝超频，被拒请求不落访问日志/不做任何后端工作。
package bianque

import (
	"context"
	"strings"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/oekit/concurrency/ratelimit"

	"git.enjoye.top/enjoydream/bianque/internal/errcode"
)

// anonLimitPrefixes 预鉴权限流面（四族机器/匿名面；前缀匹配）：
//   - /api/v1/auth/：login（bcrypt 恒时核验+失败锁）/register（DB 配额消费）/oidc
//     （JWKS 拉取+token 交换）。/api/v1/auth/change-password 等登录态端点同前缀被
//     顺带限流——真实使用频次远低于阈值，无害。
//   - /api/v1/hooks/：事件源接入（每请求查源行+恒时验签）。
//   - /api/v1/alerts/webhook：告警接入（同上）。
//   - /api/v1/shares/：分享 resolve（每请求查分享行）。
var anonLimitPrefixes = []string{"/api/v1/auth/", "/api/v1/hooks/", "/api/v1/alerts/webhook", "/api/v1/shares/"}

// anonLimitIdleTTL 限流器空闲清膜间隔（key 消失 5 分钟即释放内存——可信反代下 key
// 是真实客户端 IP，XFF 可轮换也不至于无界增长）。
const anonLimitIdleTTL = 5 * time.Minute

// AnonIPRateGuard 匿名端点 per-IP 滑窗限流（ekit KeyedLimiter 单源，自动清膜）。
// perMin<=0 返回 nil（装配侧 0=显式关）；key=clientIP（可信反代声明后按真实客户端
// 分桶，未声明时全部共享反代地址桶——反代部署须配 security.trusted_proxies 才能按
// 客户端分桶；共享桶阈值按全部机器流量容量选型）。
func AnonIPRateGuard(perMin int) app.HandlerFunc {
	if perMin <= 0 {
		return nil
	}
	keyed := ratelimit.NewKeyedLimiter(func() ratelimit.Limiter {
		return ratelimit.NewSlidingWindow(time.Minute, perMin)
	}, anonLimitIdleTTL)
	return func(ctx context.Context, c *app.RequestContext) {
		p := string(c.Request.URI().Path())
		hit := false
		for _, pre := range anonLimitPrefixes {
			if strings.HasPrefix(p, pre) {
				hit = true
				break
			}
		}
		if !hit {
			c.Next(ctx)
			return
		}
		if !keyed.Allow(clientIP(c)) {
			codedErrorResp(c, 429, errcode.RateLimited, "请求过于频繁，请稍后再试", nil)
			return
		}
		c.Next(ctx)
	}
}
