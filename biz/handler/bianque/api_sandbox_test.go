// sandbox 管理面 handler 单测：wire 转换（时间/闲置秒/配置字段）与权限守卫矩阵。
package bianque

import (
	"context"
	"testing"
	"time"

	"github.com/cloudwego/hertz/pkg/app"

	"git.enjoye.top/enjoydream/bianque/internal/auth"
	hostsandbox "git.enjoye.top/enjoydream/bianque/internal/sandbox"
)

func TestSandboxStatusViewConversion(t *testing.T) {
	created := time.Date(2026, 12, 18, 5, 0, 0, 0, time.UTC)
	used := created.Add(90 * time.Second)
	st := hostsandbox.StatusView{
		Enabled:           true,
		Backend:           "docker",
		Image:             "alpine:3.24.2",
		WorkDir:           "/work",
		TTL:               3600 * time.Second,
		DockerEndpoint:    "unix:///var/run/docker.sock",
		K8sNamespace:      "sandbox-ns",
		K8sServiceAccount: "sandbox-sa",
		Sessions: []hostsandbox.SessionView{{
			RunKey:     "run-1",
			SessionID:  "sess-run-1",
			CreatedAt:  created,
			LastUsedAt: used,
			Idle:       45 * time.Second,
			Expired:    true,
		}},
	}
	v := toSandboxStatusView(st)
	if !v.Enabled || v.Backend != "docker" || v.Image != "alpine:3.24.2" || v.WorkDir != "/work" {
		t.Fatalf("配置字段映射不对: %+v", v)
	}
	if v.TTLSeconds != 3600 || v.DockerEndpoint != "unix:///var/run/docker.sock" ||
		v.K8sNamespace != "sandbox-ns" || v.K8sServiceAccount != "sandbox-sa" {
		t.Fatalf("其余配置字段映射不对: %+v", v)
	}
	if len(v.Sessions) != 1 {
		t.Fatalf("应映射 1 个会话: %+v", v.Sessions)
	}
	s := v.Sessions[0]
	if s.RunKey != "run-1" || s.SessionID != "sess-run-1" || s.IdleSeconds != 45 || !s.Expired {
		t.Fatalf("会话字段映射不对: %+v", s)
	}
	if s.CreatedAt != "2026-12-18T05:00:00Z" || s.LastUsedAt != "2026-12-18T05:01:30Z" {
		t.Fatalf("时间应 UTC RFC3339: created=%q used=%q", s.CreatedAt, s.LastUsedAt)
	}

	empty := toSandboxStatusView(hostsandbox.StatusView{})
	if empty.Sessions == nil || len(empty.Sessions) != 0 {
		t.Fatalf("空会话应落空切片（非 nil）: %#v", empty.Sessions)
	}
}

func TestSandboxReadyGuard(t *testing.T) {
	oldAuthn, oldSandbox := deps.Authn, deps.Sandbox
	defer func() { deps.Authn, deps.Sandbox = oldAuthn, oldSandbox }()

	svc, err := hostsandbox.New(hostsandbox.Config{}, nil)
	if err != nil {
		t.Fatalf("构造禁用态沙箱服务: %v", err)
	}
	deps.Authn = nil // auth-off（受信网络模式）
	deps.Sandbox = svc

	mk := func(role string) *app.RequestContext {
		c := &app.RequestContext{}
		if role != "" {
			c.Set(auth.OperatorContextKey, "alice")
			c.Set(auth.RoleContextKey, role)
		}
		return c
	}
	if !sandboxReady(context.Background(), mk("")) {
		t.Fatal("auth-off 匿名应放行")
	}
	if !sandboxReady(context.Background(), mk(auth.RoleAdmin)) {
		t.Fatal("auth-off admin 应放行")
	}
	if sandboxReady(context.Background(), mk(auth.RoleUser)) {
		t.Fatal("auth-off 登录 user 无 sandbox.manage 应拒（低权不得借总闸关闭获管理面）")
	}

	deps.Sandbox = nil
	if sandboxReady(context.Background(), mk("")) {
		t.Fatal("沙箱面未装配应拒（503）")
	}
}
