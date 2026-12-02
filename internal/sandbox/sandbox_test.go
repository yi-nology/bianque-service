// 沙箱生命周期单测（M3-B1）：假后端验证 一键一会话/TTL 复用与回收/Exec 透传/
// 幂等销毁/禁用与配置校验。真实后端语义由上游 containerbackend 测试覆盖。
package sandbox

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/yi-nology/goagent-kernel/backend"
	"github.com/yi-nology/goagent-runtime/containerbackend"
)

type fakeSession struct {
	id         string
	destroyed  bool
	destroyErr error
	execs      []containerbackend.SessionCall
}

func (f *fakeSession) ID() string { return f.id }

func (f *fakeSession) Exec(_ context.Context, call containerbackend.SessionCall) (backend.Result, error) {
	f.execs = append(f.execs, call)
	return backend.Result{OK: true, Detail: map[string]any{"call_id": call.CallID}}, nil
}

func (f *fakeSession) Destroy(context.Context) error {
	if f.destroyed {
		return nil
	}
	f.destroyed = true
	return f.destroyErr
}

type fakeBackend struct {
	created   int
	sessions  []*fakeSession
	specs     []containerbackend.SessionSpec
	createErr error
}

func (b *fakeBackend) Create(_ context.Context, spec containerbackend.SessionSpec) (containerbackend.Session, error) {
	if b.createErr != nil {
		return nil, b.createErr
	}
	b.created++
	s := &fakeSession{id: "sess-" + spec.ExecutionID}
	b.sessions = append(b.sessions, s)
	b.specs = append(b.specs, spec)
	return s, nil
}

func newSvc(t *testing.T, cfg Config) (*Svc, *fakeBackend) {
	t.Helper()
	fb := &fakeBackend{}
	svc, err := New(cfg, func(Config) (containerbackend.SessionBackend, error) { return fb, nil })
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return svc, fb
}

func enabledCfg() Config {
	return Config{Enabled: true, Backend: "docker", Image: "alpine:3.24.2", TTL: time.Hour}
}

func TestDisabled(t *testing.T) {
	svc, err := New(Config{}, nil)
	if err != nil {
		t.Fatalf("禁用态 New 不应报错: %v", err)
	}
	if svc.Enabled() {
		t.Fatal("Enabled 应为 false")
	}
	if _, err := svc.Ensure(context.Background(), "run-1"); !errors.Is(err, ErrDisabled) {
		t.Fatalf("Ensure 应 ErrDisabled: %v", err)
	}
	if _, err := svc.Exec(context.Background(), "run-1", containerbackend.SessionCall{Args: []string{"true"}}); !errors.Is(err, ErrDisabled) {
		t.Fatalf("Exec 应 ErrDisabled: %v", err)
	}
	if n, err := svc.ReapIdle(context.Background()); n != 0 || err != nil {
		t.Fatalf("禁用态 ReapIdle 应为 0/nil: %d %v", n, err)
	}
}

func TestConfigValidation(t *testing.T) {
	cases := []struct {
		name string
		cfg  Config
		want string
	}{
		{"缺 image", Config{Enabled: true, Backend: "docker"}, "image"},
		{"坏 backend", Config{Enabled: true, Backend: "firecracker", Image: "alpine"}, "backend"},
		{"TTL 过低", Config{Enabled: true, Backend: "docker", Image: "alpine", TTL: 10 * time.Second}, "ttl"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := New(c.cfg, func(Config) (containerbackend.SessionBackend, error) { return &fakeBackend{}, nil }); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("应报 %q 相关配置错误: %v", c.want, err)
			}
		})
	}
}

func TestEnsureReuseAndTTL(t *testing.T) {
	svc, fb := newSvc(t, enabledCfg())
	ctx := context.Background()
	now := time.Now()
	svc.now = func() time.Time { return now }

	s1, err := svc.Ensure(ctx, "run-1")
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if fb.created != 1 || fb.specs[0].Image != "alpine:3.24.2" || fb.specs[0].ExecutionID != "run-1" {
		t.Fatalf("首建应带镜像与 ExecutionID: %+v", fb.specs)
	}
	s2, err := svc.Ensure(ctx, "run-1")
	if err != nil || s2 != s1 {
		t.Fatalf("TTL 内应复用同一会话: %v", err)
	}
	if fb.created != 1 {
		t.Fatalf("TTL 内不应新建: created=%d", fb.created)
	}
	// 过期：Ensure 先销毁旧对象再重建
	now = now.Add(2 * time.Hour)
	s3, err := svc.Ensure(ctx, "run-1")
	if err != nil {
		t.Fatalf("过期 Ensure: %v", err)
	}
	if fb.created != 2 || s3 == s1 {
		t.Fatalf("过期应重建新会话: created=%d", fb.created)
	}
	if !fb.sessions[0].destroyed {
		t.Fatal("过期旧会话应被销毁")
	}
}

func TestActivityRefreshesIdleTTL(t *testing.T) {
	svc, fb := newSvc(t, enabledCfg())
	ctx := context.Background()
	now := time.Now()
	svc.now = func() time.Time { return now }
	s1, err := svc.Ensure(ctx, "run-1")
	if err != nil {
		t.Fatal(err)
	}
	// 创建后 50min 又用了一次（刷新 used），再过 50min（累计 100min > TTL=1h）仍应复用
	now = now.Add(50 * time.Minute)
	if _, err := svc.Exec(ctx, "run-1", containerbackend.SessionCall{Args: []string{"true"}}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(50 * time.Minute)
	s2, err := svc.Ensure(ctx, "run-1")
	if err != nil || s2 != s1 || fb.created != 1 {
		t.Fatalf("活跃会话不应被创建时刻一刀切: err=%v created=%d", err, fb.created)
	}
}

func TestReapIdleAndClose(t *testing.T) {
	svc, fb := newSvc(t, enabledCfg())
	ctx := context.Background()
	now := time.Now()
	svc.now = func() time.Time { return now }

	if _, err := svc.Ensure(ctx, "run-a"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Ensure(ctx, "run-b"); err != nil {
		t.Fatal(err)
	}
	// 只让 run-a 闲置超时（TTL 判 used，不判 created）
	svc.mu.Lock()
	svc.entries["run-a"].used = now.Add(-2 * time.Hour)
	svc.mu.Unlock()
	if n, err := svc.ReapIdle(ctx); n != 1 || err != nil {
		t.Fatalf("应回收 1 个: %d %v", n, err)
	}
	if !fb.sessions[0].destroyed || fb.sessions[1].destroyed {
		t.Fatalf("只应收割过期会话: %+v", fb.sessions)
	}
	if err := svc.Close(ctx); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if !fb.sessions[1].destroyed {
		t.Fatal("Close 应收割剩余会话")
	}
}

func TestExecAndIdempotentDestroy(t *testing.T) {
	svc, fb := newSvc(t, enabledCfg())
	ctx := context.Background()
	if _, err := svc.Exec(ctx, "run-x", containerbackend.SessionCall{CallID: "c-1", Args: []string{"bash", "-lc", "echo hi"}}); err != nil {
		t.Fatalf("Exec: %v", err)
	}
	if len(fb.sessions[0].execs) != 1 || fb.sessions[0].execs[0].CallID != "c-1" {
		t.Fatalf("Exec 应透传调用: %+v", fb.sessions[0].execs)
	}
	if err := svc.Destroy(ctx, "run-x"); err != nil {
		t.Fatalf("Destroy: %v", err)
	}
	if err := svc.Destroy(ctx, "run-x"); err != nil {
		t.Fatalf("重复 Destroy 应幂等: %v", err)
	}
	if err := svc.Destroy(ctx, "never-exists"); err != nil {
		t.Fatalf("无登记 Destroy 应幂等: %v", err)
	}
}

func TestCreateErrorSurfaced(t *testing.T) {
	fb := &fakeBackend{createErr: errors.New("engine down")}
	svc, err := New(enabledCfg(), func(Config) (containerbackend.SessionBackend, error) { return fb, nil })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Ensure(context.Background(), "run-1"); err == nil || !strings.Contains(err.Error(), "engine down") {
		t.Fatalf("创建失败应上抛: %v", err)
	}
}
