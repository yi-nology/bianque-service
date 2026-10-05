// common_guard_test.go — blockedShareReader 守卫判据矩阵（批次一百六十攻击面收敛）。
package bianque

import (
	"context"
	"testing"

	"github.com/cloudwego/hertz/pkg/app"

	"git.enjoye.top/enjoydream/bianque/internal/auth"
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
