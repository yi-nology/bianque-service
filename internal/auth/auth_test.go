package auth

import (
	"context"
	"github.com/oekit/gormx/tenant"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/golang-jwt/jwt/v4"

	mw "github.com/oekit/middleware/contrib"
)

// testSecret 全文件共用同一 secret：ekit JWT 全局状态只懒构造一次 instance
// （重复调用 JWTAuth 换 secret 不会重建 Key），多 secret 会让签发/校验错位。
const testSecret = "bianque-test-secret-0123456789abcdef"

// newAuth 构造启用鉴权的 Authenticator（全局 JWT 状态以 testSecret 初始化）。
func newAuth(t *testing.T) *Authenticator {
	t.Helper()
	return New(Config{
		Enabled:   true,
		JWTSecret: testSecret,
		TokenTTL:  time.Hour,
		User:      "operator",
	})
}

// doReq 构造请求并过中间件，返回响应码与注入的操作者身份（校验成功的标记是
// OperatorContextKey 被写入 JWT sub）。
func doReq(t *testing.T, h app.HandlerFunc, path, authHeader string) (int, any) {
	t.Helper()
	c := &app.RequestContext{}
	if authHeader != "" {
		c.Request.Header.Set("Authorization", authHeader)
	}
	c.Request.URI().SetPath(path)
	h(context.Background(), c)
	op, _ := c.Get(OperatorContextKey)
	if _, ok := op.(string); !ok {
		return c.Response.StatusCode(), nil // 未注入=校验未通过/未走鉴权分支
	}
	return c.Response.StatusCode(), op
}

// sign 用指定密钥/claims 手工签 HS256 token（构造过期/错钥/缺 exp 等畸形样本）。
func sign(t *testing.T, claims jwt.MapClaims, secret string) string {
	t.Helper()
	tok, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(secret))
	if err != nil {
		t.Fatalf("签发测试 token 失败: %v", err)
	}
	return tok
}

// T1 disabled（默认）→ 中间件透传：任意路径无 token 也 200、无拦截。
func TestDisabledMiddlewarePassthrough(t *testing.T) {
	a := New(Config{})
	if a.Enabled() {
		t.Fatal("默认配置不应启用鉴权")
	}
	h := a.Middleware()
	for _, path := range []string{"/api/sessions", "/console", "/"} {
		code, op := doReq(t, h, path, "")
		if code != 200 {
			t.Fatalf("disabled 时 %s 应透传 200, got %d", path, code)
		}
		if op != nil {
			t.Fatalf("disabled 时不应注入 operator: %s", path)
		}
	}
}

// T2 签发 → 校验成功：sub 注入 operator；exp/iat 由 Mint 注入（JWTParse 复核）。
func TestMintAndVerify(t *testing.T) {
	a := newAuth(t)
	tok, err := a.Mint("alice")
	if err != nil {
		t.Fatalf("Mint 失败: %v", err)
	}
	claims, err := mw.JWTParse(tok)
	if err != nil {
		t.Fatalf("Mint 产物应可解析: %v", err)
	}
	exp, ok := claims["exp"].(float64)
	if !ok || int64(exp) <= time.Now().Unix() {
		t.Fatalf("exp 应为未来时间戳(TTL 注入), got %v", claims["exp"])
	}
	if _, ok := claims["iat"]; !ok {
		t.Fatalf("iat 缺失: %v", claims)
	}

	h := a.Middleware()
	code, op := doReq(t, h, "/api/sessions", "Bearer "+tok)
	if code != 200 {
		t.Fatalf("合法 token 应放行 200, got %d", code)
	}
	if op != "alice" {
		t.Fatalf("operator 应注入 sub=alice, got %v", op)
	}
}

// T3 拒绝面：过期/篡改/错钥/缺 Bearer/格式错误/缺 exp → 一律拦下且不写 claims。
func TestRejectBadTokens(t *testing.T) {
	a := newAuth(t)
	valid, err := a.Mint("bob")
	if err != nil {
		t.Fatalf("Mint 失败: %v", err)
	}
	// 篡改签名段首字符：base64 首字符的 6 bit 恒定映射解码后首字节的高 6 位，改动必变
	// 字节。此前「末位换 A」有 1/16 概率解码出相同字节（base64 末位只携带末字节低位，
	// 原字符属 A-D 高位象限时换 A 字节不变）——「篡改」token 实为合法 token，200 假绿
	//（全量跑偶发 flake 的根因，2026-09-19 实证两次）。
	sigAt := strings.LastIndex(valid, ".") + 1
	tb := []byte(valid)
	if tb[sigAt] == 'A' {
		tb[sigAt] = 'B'
	} else {
		tb[sigAt] = 'A'
	}
	tampered := string(tb)
	expired := sign(t, jwt.MapClaims{"sub": "bob", "exp": time.Now().Add(-time.Minute).Unix()}, testSecret)
	wrongKey := sign(t, jwt.MapClaims{"sub": "bob", "exp": time.Now().Add(time.Hour).Unix()}, "another-secret")
	noExp := sign(t, jwt.MapClaims{"sub": "bob"}, testSecret)

	cases := []struct {
		name       string
		path       string
		authHeader string
		wantCode   int
	}{
		{"缺 Authorization 头", "/api/sessions", "", 401},
		{"非 Bearer scheme", "/api/sessions", "Basic dXNlcjpwYXNz", 401},
		{"Bearer 无 token", "/api/sessions", "Bearer ", 401},
		{"Bearer 畸形 token", "/api/sessions", "Bearer not-a-jwt", 401},
		{"签名篡改", "/api/sessions", "Bearer " + tampered, 401},
		{"过期 token", "/api/sessions", "Bearer " + expired, 401},
		{"错误密钥签发", "/api/sessions", "Bearer " + wrongKey, 401},
		{"缺 exp claim", "/api/sessions", "Bearer " + noExp, 400},
		{"匿名位拼接 token 也应走校验拒绝", "/consolefoo", "Bearer not-a-jwt", 401},
	}
	for _, tc := range cases {
		code, op := doReq(t, a.Middleware(), tc.path, tc.authHeader)
		if code != tc.wantCode {
			t.Fatalf("%s: 期望 %d, got %d", tc.name, tc.wantCode, code)
		}
		if op != nil {
			t.Fatalf("%s: 被拒请求不应注入 operator", tc.name)
		}
	}
}

// T4 匿名前缀放行面：控制台/静态资源/探活/指标匿名，/console 深路径同样放行。
func TestAnonymousPrefixAllow(t *testing.T) {
	a := newAuth(t)
	h := a.Middleware()
	for _, path := range []string{
		"/console", "/console/", "/console/session/1", "/console/assets/app.js",
		"/assets/app.js", "/health", "/ping", "/metrics",
	} {
		code, op := doReq(t, h, path, "")
		if code != 200 {
			t.Fatalf("匿名路径 %s 应放行 200, got %d", path, code)
		}
		if op != nil {
			t.Fatalf("匿名路径 %s 未走放行分支（注入了 operator）", path)
		}
	}
}

// T5b 尾斜杠前缀回归（安全批 2026-09-22）：/api/v1/shares/ 这类自带尾斜杠的匿名
// 前缀必须命中子路径——修复前 HasPrefix(pre+"/") 组合下分享 resolve 恒 401
// （auth 开启才触发；生产开鉴权后分享链接全挂首日暴露）。
func TestAnonymousTrailingSlashPrefixAllow(t *testing.T) {
	a := newAuth(t)
	h := a.Middleware()
	for _, path := range []string{"/api/v1/shares/some-token", "/api/v1/shares/"} {
		if code, _ := doReq(t, h, path, ""); code != 200 {
			t.Fatalf("尾斜杠匿名前缀 %s 应放行 200, got %d", path, code)
		}
	}
	// 反证：shares 之外的同形 API 仍强制鉴权。
	if code, _ := doReq(t, h, "/api/v1/sharesX/x", ""); code != 401 {
		t.Fatalf("/api/v1/sharesX 应 401, got %d", code)
	}
}

// T5 前缀碰撞回归：/consolefoo、/healthz、/metricsX 不是匿名资源，
// 必须落回 JWT 校验（修复前 HasPrefix 误放行——防控制台路径伪造绕过）。
func TestAnonymousPrefixCollisionReject(t *testing.T) {
	a := newAuth(t)
	h := a.Middleware()
	// /healthzz（双 z 同前缀非子路径）作碰撞样例：/healthz 自批273 起是显式豁免
	// （liveness 探针），归一匹配（等值或 base+"/"）应拒本形态。
	for _, path := range []string{"/consolefoo", "/consoleEvil", "/healthzz", "/pingpong", "/metricsfoo"} {
		code, op := doReq(t, h, path, "")
		if code != 401 {
			t.Fatalf("碰撞路径 %s 应被拒绝 401, got %d", path, code)
		}
		if op != nil {
			t.Fatalf("碰撞路径 %s 不应注入 operator", path)
		}
	}
	// 反证：同前缀真实匿名路径仍放行（修复未扩大拦截面）；批273 双探针豁免在位。
	for _, path := range []string{"/console/", "/healthz", "/readyz"} {
		if code, _ := doReq(t, h, path, ""); code != 200 {
			t.Fatalf("%s 应仍放行, got %d", path, code)
		}
	}
}

// T6 匿名放行不该误伤 API：非匿名前缀的普通 API 仍强制鉴权。
func TestAPIPathsStillRequireAuth(t *testing.T) {
	a := newAuth(t)
	h := a.Middleware()
	for _, path := range []string{"/api/sessions", "/api/console-mirror", "/console-api/x", "/"} {
		code, _ := doReq(t, h, path, "")
		if code != 401 {
			t.Fatalf("API 路径 %s 无 token 应 401, got %d", path, code)
		}
	}
}

// T-disabled 宽容解析（身份隔离面依赖）：不强制登录时带合法 Bearer 仍注入 sub+role；
// 坏 token 放行且不注入；无 role claim 降级 admin（旧 CLI mint 语义）。
func TestDisabledTolerantParse(t *testing.T) {
	a := newAuth(t) // 同一全局 JWT 态（testSecret）
	tok, err := a.MintWithRole("alice", RoleUser)
	if err != nil {
		t.Fatalf("MintWithRole 失败: %v", err)
	}
	legacy, err := a.Mint("legacy-op")
	if err != nil {
		t.Fatalf("Mint 失败: %v", err)
	}

	disabled := New(Config{Enabled: false, JWTSecret: testSecret, TokenTTL: time.Hour})
	h := disabled.Middleware()

	// 合法 token → 注入身份+角色，且请求放行 200。
	c := &app.RequestContext{}
	c.Request.Header.Set("Authorization", "Bearer "+tok)
	c.Request.URI().SetPath("/api/v1/sessions")
	h(context.Background(), c)
	if c.Response.StatusCode() != 200 {
		t.Fatalf("disabled 合法 token 应放行, got %d", c.Response.StatusCode())
	}
	if got, _ := c.Get(OperatorContextKey); got != "alice" {
		t.Fatalf("应注入 sub=alice, got %v", got)
	}
	if got, _ := c.Get(RoleContextKey); got != RoleUser {
		t.Fatalf("应注入 role=user, got %v", got)
	}

	// 旧 token（无 role claim）→ anonymous 收敛（宁紧勿松，安全批 2026-09-22 起
	// 不再降级 admin；CLI mint 显式写 role=admin）。
	c2 := &app.RequestContext{}
	c2.Request.Header.Set("Authorization", "Bearer "+legacy)
	c2.Request.URI().SetPath("/api/v1/sessions")
	h(context.Background(), c2)
	if got, _ := c2.Get(RoleContextKey); got != RoleAnonymous {
		t.Fatalf("无 role claim 应收敛 anonymous, got %v", got)
	}

	// 坏 token → 放行（不 401）且不注入身份。
	c3 := &app.RequestContext{}
	c3.Request.Header.Set("Authorization", "Bearer not-a-jwt")
	c3.Request.URI().SetPath("/api/v1/sessions")
	h(context.Background(), c3)
	if c3.Response.StatusCode() != 200 {
		t.Fatalf("disabled 坏 token 应宽容放行, got %d", c3.Response.StatusCode())
	}
	if _, has := c3.Get(OperatorContextKey); has {
		t.Fatal("坏 token 不应注入身份")
	}
}

// T-roleOf 角色词表收敛：未知值/缺失 claim 一律按 anonymous 收敛（宁紧勿松）。
func TestRoleOf(t *testing.T) {
	if got := roleOf(jwt.MapClaims{"role": "superuser"}, "op"); got != RoleAnonymous {
		t.Fatalf("未知角色应收敛 anonymous, got %q", got)
	}
	if got := roleOf(jwt.MapClaims{}, "op"); got != RoleAnonymous {
		t.Fatalf("无 claim 应收敛 anonymous, got %q", got)
	}
	for _, r := range []string{RoleAdmin, RoleUser, RoleAnonymous} {
		if got := roleOf(jwt.MapClaims{"role": r}, "op"); got != r {
			t.Fatalf("合法角色 %s 应原样通过, got %q", r, got)
		}
	}
}

// T-share-claim（批次一百六十攻击面收敛）：分享 JWT（role=anonymous+share_session）
// 经中间件解析后须把 claim 注入 ShareSessionContextKey——service 层 canView 据此把
// 分享 token 钉在被授权的那个会话上；普通用户 token 不注入。
func TestShareSessionClaimInjected(t *testing.T) {
	a := newAuth(t)
	h := a.Middleware()
	shareTok := sign(t, jwt.MapClaims{
		"sub": "share-reader", "role": RoleAnonymous, "share_session": "sess-xyz",
		"exp": time.Now().Add(time.Hour).Unix(),
	}, testSecret)
	c := &app.RequestContext{}
	c.Request.Header.Set("Authorization", "Bearer "+shareTok)
	c.Request.URI().SetPath("/api/v1/sessions/sess-xyz")
	h(context.Background(), c)
	if c.Response.StatusCode() != 200 {
		t.Fatalf("分享 JWT 应通过鉴权, got %d", c.Response.StatusCode())
	}
	if got := c.GetString(ShareSessionContextKey); got != "sess-xyz" {
		t.Fatalf("share_session claim 应注入, got %q", got)
	}

	userTok, err := a.MintWithRole("alice", RoleUser)
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	c2 := &app.RequestContext{}
	c2.Request.Header.Set("Authorization", "Bearer "+userTok)
	c2.Request.URI().SetPath("/api/v1/sessions/sess-xyz")
	h(context.Background(), c2)
	if got := c2.GetString(ShareSessionContextKey); got != "" {
		t.Fatalf("普通用户 token 不应注入 share_session, got %q", got)
	}
}

// T-wecom-callback（批次一百六十）：企微回调机器面匿名豁免（自带 SHA1 验签+AES 解密
// 凭据语义，同 alerts/webhook 口径）——豁免缺席使 authn 部署上回调整体 401（同批次
// 一百一十二 /hooks 缺口同型）。IM 管理面（channels 等）不在豁免内仍强制鉴权。
func TestWecomCallbackAnonymousAllow(t *testing.T) {
	a := newAuth(t)
	h := a.Middleware()
	for _, path := range []string{"/api/v1/im/wecom/ch1/callback"} {
		code, op := doReq(t, h, path, "")
		if code != 200 {
			t.Fatalf("企微回调 %s 应匿名放行, got %d", path, code)
		}
		if op != nil {
			t.Fatalf("企微回调 %s 未走放行分支（注入了 operator）", path)
		}
	}
	for _, path := range []string{"/api/v1/im/channels", "/api/v1/im/bindings", "/api/v1/im/wecomX/callback"} {
		if code, _ := doReq(t, h, path, ""); code != 401 {
			t.Fatalf("IM 管理面/碰撞路径 %s 应 401, got %d", path, code)
		}
	}
}

// TestAnonymousPrefixesOAuthCallbacks 批三百一十七：IdP 302 回调落点豁免齐备回归钉——
// cred 回调曾漏豁免（浏览器重定向裸 GET 被 401 断流，沙盘 authn 关不显形），此表钉死
// 「后加 OAuth 回调必须进豁免清单」。
func TestAnonymousPrefixesOAuthCallbacks(t *testing.T) {
	need := []string{"/api/v1/mcp/oauth/callback", "/api/v1/credentials/oauth/callback", "/api/v1/auth/oidc/"}
	for _, p := range need {
		found := false
		for _, pre := range anonymousPrefixes {
			if p == pre {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("OAuth 回调豁免缺席（浏览器重定向裸 GET 必 401）: %s", p)
		}
	}
}

// TestMustChangeBlocked 强制改密闸（批次四百四十三：初始口令治理）。
//
// 钉住的是**路径白名单**与「无判定面时不拦」两件事：
//   - 账号仍持初始口令时，除改密面（/api/v1/auth/password）与查身份（/api/v1/auth/me）
//     外一律拒（提示改密 ≠ 强制改密）；
//   - 判定面缺席（nil）⇒ 不拦（零开销 + 直构测试零漂移）。
func TestMustChangeBlocked(t *testing.T) {
	a := &Authenticator{}
	// 判定面缺席 ⇒ 永不拦。
	if a.mustChangeBlocked("alice", "/api/v1/sessions") {
		t.Fatal("无判定面不应拦")
	}
	a.SetMustChangeChecker(func(username string) bool { return username == "alice" })
	// 允许路径放行。
	for _, p := range []string{"/api/v1/auth/password", "/api/v1/auth/me"} {
		if a.mustChangeBlocked("alice", p) {
			t.Fatalf("允许路径不应拦: %s", p)
		}
	}
	// 其余 API 一律拦。
	for _, p := range []string{"/api/v1/sessions", "/api/v1/plugins", "/api/v1/users"} {
		if !a.mustChangeBlocked("alice", p) {
			t.Fatalf("强制改密期间应拦: %s", p)
		}
	}
	// 判定为假（已改过密）⇒ 不拦。
	if a.mustChangeBlocked("bob", "/api/v1/sessions") {
		t.Fatal("非目标账号不应拦")
	}
}

// TestTenantCtxRules 批733：tenant 谓词 ctx 注入的五条规则（isolation 关/admin/
// 分享主体→WithoutScope；登录→creator 桶；匿名→anonScope 桶；全无→裸 default）。
func TestTenantCtxRules(t *testing.T) {
	a := New(Config{Enabled: true, JWTSecret: "k", TokenTTL: time.Hour, User: "op"})
	base := context.Background()
	c := app.NewContext(1) // tenantCtx 读 c 上的 share claim，恒传非 nil

	a.SetTenantIsolation(false)
	if got := a.tenantCtx(base, c, "alice", RoleUser); !tenant.ScopeSkipped(got) {
		t.Fatal("isolation 关应 WithoutScope")
	}
	a.SetTenantIsolation(true)
	if got := a.tenantCtx(base, c, "alice", RoleAdmin); !tenant.ScopeSkipped(got) {
		t.Fatal("admin 应 WithoutScope")
	}
	c.Set(ShareSessionContextKey, "sess-share")
	if got := a.tenantCtx(base, c, "share-reader", RoleAnonymous); !tenant.ScopeSkipped(got) {
		t.Fatal("分享主体应 WithoutScope")
	}
	c2 := app.NewContext(1)
	if got := a.tenantCtx(base, c2, "alice", RoleUser); tenant.ScopeSkipped(got) {
		t.Fatal("登录主体不应跳过租户谓词")
	} else if v, ok := tenant.FromContext(got); !ok || v != "alice" {
		t.Fatalf("登录主体应进己桶: %q", v)
	}
	a.SetAnonScope(func(clientID, ip string) string { return "anon:c1" })
	if got := a.tenantCtx(base, c2, "", RoleAnonymous); tenant.ScopeSkipped(got) {
		t.Fatal("匿名不应跳过租户谓词")
	} else if v, ok := tenant.FromContext(got); !ok || v != "anon:c1" {
		t.Fatalf("匿名应进 anon 桶: %q", v)
	}
	a.SetAnonScope(nil)
	if got := a.tenantCtx(base, c2, "", RoleAnonymous); tenant.ScopeSkipped(got) {
		t.Fatal("全无不应跳过租户谓词")
	} else if v, ok := tenant.FromContext(got); !ok || v != tenant.Default {
		t.Fatalf("全无应落 default 桶: %q", v)
	}
}

// TestAccessTokenMiddleware 个人访问密钥分流（0.14.0）：bqpat_ 不走 JWT 解析，
// 解析器返回值即注入身份；无效/停用档一律 401，且认证方式标记为 access_token。
func TestAccessTokenMiddleware(t *testing.T) {
	a := newAuth(t)
	a.SetAccessTokenResolver(func(_ context.Context, token string) (string, string, bool) {
		switch token {
		case "bqpat_valid":
			return "alice", "user", true
		case "bqpat_disabled":
			return "bob", RoleDisabled, true
		}
		return "", "", false
	})
	h := a.Middleware()
	do := func(tok string) (int, any, any, any) {
		c := &app.RequestContext{}
		c.Request.Header.Set("Authorization", "Bearer "+tok)
		c.Request.URI().SetPath("/api/sessions")
		h(context.Background(), c)
		op, _ := c.Get(OperatorContextKey)
		role, _ := c.Get(RoleContextKey)
		method, _ := c.Get(AuthMethodContextKey)
		return c.Response.StatusCode(), op, role, method
	}
	code, op, role, method := do("bqpat_valid")
	if code != 200 || op != "alice" || role != "user" || method != AuthMethodAccessToken {
		t.Fatalf("有效密钥应注入 alice/user/access_token: %d %v %v %v", code, op, role, method)
	}
	if code, op, _, _ := do("bqpat_unknown"); code != 401 || op != nil {
		t.Fatalf("无效密钥应 401: %d %v", code, op)
	}
	if code, op, _, _ := do("bqpat_disabled"); code != 401 || op != nil {
		t.Fatalf("停用账号密钥应 401: %d %v", code, op)
	}
}
