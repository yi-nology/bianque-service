// 告警路由链引用写路径校验单测：非法 chain 建改必拒（否则每条告警落「链缺失·回落」）。
package alert

import (
	"context"
	"errors"
	"testing"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
)

func TestAlertRouteChainRefValidated(t *testing.T) {
	routeSvc, _, _ := newAlertRouteSvc(t)
	ctx := context.Background()
	admin := identity.Viewer{Identity: "tester", Role: bianqueauth.RoleAdmin}
	routeSvc.SetChainValidator(func(slug string) error {
		if slug == "workflow/custom/nope" {
			return errors.New("chain slug 不存在或已停用")
		}
		return nil
	})
	if _, err := routeSvc.Create(ctx, AlertRouteInput{Name: "r-empty", Chain: ""}, admin); err != nil {
		t.Fatalf("空 chain（纯挂团路由）应放行: %v", err)
	}
	if _, err := routeSvc.Create(ctx, AlertRouteInput{Name: "r-bad", Chain: "workflow/custom/nope"}, admin); err == nil {
		t.Fatal("非法 chain 应被拒")
	}
	if _, err := routeSvc.Create(ctx, AlertRouteInput{Name: "r-good", Chain: "workflow/custom/ok"}, admin); err != nil {
		t.Fatalf("合法 chain 应建成功: %v", err)
	}
	// Update 同闸
	if _, err := routeSvc.Update(ctx, 3, AlertRouteInput{Name: "r-upd", Chain: "workflow/custom/nope"}, admin); err == nil {
		t.Fatal("Update 非法 chain 应被拒")
	}
}
