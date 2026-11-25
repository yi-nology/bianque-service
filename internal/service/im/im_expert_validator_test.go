// IM 通道钉住专家写路径校验单测：非法 slug 建改必拒（此前只在投递期静默失败）。
package im

import (
	"context"
	"errors"
	"testing"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
)

func TestImChannelExpertRefValidated(t *testing.T) {
	svc, _ := newImChannelSvc(t)
	ctx := context.Background()
	admin := identity.Viewer{Identity: "tester", Role: bianqueauth.RoleAdmin}
	if _, err := svc.creds.Create(ctx, "lark", "lk1", map[string]string{"app_id": "a", "app_secret": "s"}, nil, "", "", ""); err != nil {
		t.Fatalf("预置 lark 凭证: %v", err)
	}
	called := 0
	svc.SetExpertValidator(func(slug string) error {
		called++
		if slug == "bad-expert" {
			return errors.New("expert 未知: " + slug)
		}
		return nil
	})
	if err := svc.CreateChannel(ctx, ChannelInput{Slug: "ch-empty", Kind: "lark", CredentialRef: "lk1", Enabled: true}, admin); err != nil {
		t.Fatalf("空 expert 应放行: %v", err)
	}
	if called != 0 {
		t.Fatalf("空 expert 不应触发校验缝: %d", called)
	}
	if err := svc.CreateChannel(ctx, ChannelInput{Slug: "ch-bad", Kind: "lark", CredentialRef: "lk1", Expert: "bad-expert", Enabled: true}, admin); err == nil {
		t.Fatal("非法 expert 应被拒")
	}
	if err := svc.CreateChannel(ctx, ChannelInput{Slug: "ch-good", Kind: "lark", CredentialRef: "lk1", Expert: "ask-ops", Enabled: true}, admin); err != nil {
		t.Fatalf("合法 expert 应建成功: %v", err)
	}
	if called != 2 {
		t.Fatalf("非空 expert 应恰好触发校验缝两次: %d", called)
	}
}
