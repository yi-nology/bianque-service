// common_guard_test.go — blockedShareReader 守卫判据矩阵（批次一百六十攻击面收敛）。
package bianque

import (
	"context"
	"testing"

	"github.com/cloudwego/hertz/pkg/app"

	"git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
)

// 判据：经 Bearer 验签注入了身份（OperatorContextKey 非空）但 role=anonymous 的主体
// （分享 token 一类）拒；无 token（authn 关闭受信网络形态）与 user/admin 放行。
// authn 总闸不进判据——关闭形态下带分享 token 打平台面同样该拒。
func TestBlockedShareReader(t *testing.T) {
	mk := func(operator, role string) *app.RequestContext {
		c := &app.RequestContext{}
		if operator != "" {
			c.Set(auth.OperatorContextKey, operator)
		}
		if role != "" {
			c.Set(auth.RoleContextKey, role)
		}
		return c
	}
	cases := []struct {
		name     string
		operator string
		role     string
		blocked  bool
	}{
		{"无token受信网络形态", "", "", false},
		{"分享token", "share-reader", auth.RoleAnonymous, true},
		{"无role旧minttoken同类", "legacy-op", auth.RoleAnonymous, true},
		{"普通用户", "alice", auth.RoleUser, false},
		{"admin", "boss", auth.RoleAdmin, false},
	}
	for _, tc := range cases {
		c := mk(tc.operator, tc.role)
		if got := blockedShareReader(context.Background(), c); got != tc.blocked {
			t.Fatalf("%s: blocked 应为 %v, got %v", tc.name, tc.blocked, got)
		}
	}
}

// 判据（批次一百七十六修正一百六十误伤）：分享 JWT（anonymous+share_session claim）
// 只放行**钉住会话**的审批单读取（分享页时间线渲染审批卡必需）；跨会话审批单、
// 无 claim 匿名、登录用户一律不走豁免（落各自原有可见性路径，decide 面无豁免）。
func TestShareApprovalReadAllowed(t *testing.T) {
	cases := []struct {
		name    string
		viewer  identity.Viewer
		sessID  string
		allowed bool
	}{
		{"分享读者读钉住会话审批单", identity.Viewer{Identity: "share-reader", Role: auth.RoleAnonymous, ShareSession: "sess-1"}, "sess-1", true},
		{"分享读者读他会话审批单（一百六十威胁面保持封死）", identity.Viewer{Identity: "share-reader", Role: auth.RoleAnonymous, ShareSession: "sess-1"}, "sess-2", false},
		{"无claim匿名不豁免", identity.Viewer{Identity: "anon", Role: auth.RoleAnonymous}, "sess-1", false},
		{"登录用户不走豁免（落常规可见性）", identity.Viewer{Identity: "alice", Role: auth.RoleUser, ShareSession: "sess-1"}, "sess-1", false},
	}
	for _, tc := range cases {
		if got := shareApprovalReadAllowed(tc.viewer, tc.sessID); got != tc.allowed {
			t.Fatalf("%s: allowed 应为 %v, got %v", tc.name, tc.allowed, got)
		}
	}
}

// TestRequirePermAuthOffSemantics requirePerm 的 **auth-off（受信网络模式）**语义
// （批次四百四十六：e2e 实弹抓出来的真实回归）。
//
// ⭐ 回归本体：requirePerm 初版在鉴权总闸关闭时**一律放行** ⇒ **user 档在受信网络
// 模式下能碰管理面**（A76 段「访问日志 user 应 403」红）。
// ⇒ 正确语义（与 requireAdmin 同款）：
//   - 总闸开：无该能力 ⇒ 拒（不论角色）；
//   - 总闸关：**登录身份**但无该能力 ⇒ 仍拒（低权账户不得因总闸关闭而获得管理面）；
//     匿名 ⇒ 放行（受信网络里匿名=运维）。
func TestRequirePermAuthOffSemantics(t *testing.T) {
	mk := func(role string) *app.RequestContext {
		c := &app.RequestContext{}
		if role != "" {
			c.Set(auth.OperatorContextKey, "alice")
			c.Set(auth.RoleContextKey, role)
		}
		return c
	}
	oldAuthn := deps.Authn
	defer func() { deps.Authn = oldAuthn }()

	// ① 总闸开：user 无审计读能力 ⇒ 拒；admin ⇒ 放行。
	deps.Authn = auth.New(auth.Config{Enabled: true, JWTSecret: "perm-guard-secret-0123456789"})
	if requirePerm(context.Background(), mk(auth.RoleUser), auth.PermAuditRead) {
		t.Fatal("总闸开：user 不该有审计读能力")
	}
	if !requirePerm(context.Background(), mk(auth.RoleAdmin), auth.PermAuditRead) {
		t.Fatal("总闸开：admin 应有审计读能力")
	}
	// ② 总闸关（受信网络模式）：**登录身份**但无该能力 ⇒ 仍拒（回归点）。
	deps.Authn = auth.New(auth.Config{Enabled: false, JWTSecret: "perm-guard-secret-0123456789"})
	if requirePerm(context.Background(), mk(auth.RoleUser), auth.PermAuditRead) {
		t.Fatal("总闸关：登录的 user 仍不该获得管理面（回归点）")
	}
	// ③ 总闸关 + 匿名 ⇒ 放行（受信网络里匿名=运维）。
	if !requirePerm(context.Background(), mk(""), auth.PermAuditRead) {
		t.Fatal("总闸关：匿名应放行（受信网络形态）")
	}
}
