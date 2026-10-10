// run_viewer_gate_test.go — viewer 只读闸谓词钉测（批次二百六十七 RBAC）。
package main

import "testing"

func TestViewerWriteBlocked(t *testing.T) {
	cases := []struct {
		role, method, path string
		want               bool
	}{
		// viewer 写面全拦。
		{"viewer", "POST", "/api/v1/sessions", true},
		{"viewer", "PUT", "/api/v1/settings/governance/update", true},
		{"viewer", "DELETE", "/api/v1/credentials/x", true},
		{"viewer", "POST", "/api/v1/sessions/s1/feedback", true},
		// viewer 读面放行。
		{"viewer", "GET", "/api/v1/sessions", false},
		{"viewer", "HEAD", "/api/v1/overview", false},
		{"viewer", "OPTIONS", "/api/v1/sessions", false},
		// viewer 身份流程豁免（否则 token 过期即永久锁死）。
		{"viewer", "POST", "/api/v1/auth/login", false},
		{"viewer", "POST", "/api/v1/auth/password", false},
		{"viewer", "POST", "/api/v1/auth/oidc/login", false},
		// 豁免表是前缀匹配但不得放行同前缀碰撞路径。
		{"viewer", "POST", "/api/v1/auth/login-device/wipe", true},
		// 其他角色不经本闸（anonymous 提问=建会话是既有产品语义；admin/user 写面
		// 分档由 requireAdmin/团队守卫承担）。
		{"anonymous", "POST", "/api/v1/sessions", false},
		{"user", "POST", "/api/v1/sessions", false},
		{"admin", "DELETE", "/api/v1/plugins/x", false},
		{"", "POST", "/api/v1/sessions", false},
	}
	for _, c := range cases {
		if got := viewerWriteBlocked(c.role, c.method, c.path); got != c.want {
			t.Errorf("viewerWriteBlocked(%q,%q,%q)=%v want %v", c.role, c.method, c.path, got, c.want)
		}
	}
}
