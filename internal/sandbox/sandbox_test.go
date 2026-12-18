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
	execResult *backend.Result
	execErr    error
}

func (f *fakeSession) ID() string { return f.id }

func (f *fakeSession) Exec(_ context.Context, call containerbackend.SessionCall) (backend.Result, error) {
	f.execs = append(f.execs, call)
	if f.execErr != nil {
		return backend.Result{}, f.execErr
	}
	if f.execResult != nil {
		return *f.execResult, nil
	}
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
	created    int
	sessions   []*fakeSession
	specs      []containerbackend.SessionSpec
	createErr  error
	execResult *backend.Result
	execErr    error
}

func (b *fakeBackend) Create(_ context.Context, spec containerbackend.SessionSpec) (containerbackend.Session, error) {
	if b.createErr != nil {
		return nil, b.createErr
	}
	b.created++
	s := &fakeSession{id: "sess-" + spec.ExecutionID, execResult: b.execResult, execErr: b.execErr}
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

// TestStatusDisabled 禁用态状态快照：配置归一展示（backend=docker / TTL 缺省 1h）、
// 无活跃会话；自检不建会话、直接返回未启用原因。
func TestStatusDisabled(t *testing.T) {
	svc, err := New(Config{}, nil)
	if err != nil {
		t.Fatalf("禁用态 New: %v", err)
	}
	st := svc.Status()
	if st.Enabled {
		t.Fatal("Status.Enabled 应为 false")
	}
	if st.Backend != DefaultBackend || st.TTL != DefaultTTL {
		t.Fatalf("禁用态配置应归一展示: backend=%q ttl=%s", st.Backend, st.TTL)
	}
	if len(st.Sessions) != 0 {
		t.Fatalf("禁用态不应有活跃会话: %+v", st.Sessions)
	}
	pr := svc.Probe(context.Background())
	if pr.OK || !strings.Contains(pr.Error, "未启用") {
		t.Fatalf("禁用态自检应报未启用: %+v", pr)
	}
	var nilSvc *Svc
	if nst := nilSvc.Status(); nst.Enabled || nst.Backend != DefaultBackend {
		t.Fatalf("nil 服务 Status 应返回禁用缺省视图: %+v", nst)
	}
}

// TestStatusSessions 活跃会话快照：RunKey/SessionID/Idle/Expired 齐全，
// 按最近使用时间倒序；同一时钟缝下 TTL 过期标记一致。
func TestStatusSessions(t *testing.T) {
	svc, _ := newSvc(t, enabledCfg())
	ctx := context.Background()
	now := time.Now()
	svc.now = func() time.Time { return now }
	if _, err := svc.Ensure(ctx, "run-a"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Ensure(ctx, "run-b"); err != nil {
		t.Fatal(err)
	}
	now = now.Add(10 * time.Minute)
	if _, err := svc.Exec(ctx, "run-a", containerbackend.SessionCall{Args: []string{"true"}}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)

	st := svc.Status()
	if !st.Enabled || st.Image != "alpine:3.24.2" || st.Backend != DefaultBackend || st.TTL != time.Hour {
		t.Fatalf("状态配置不对: %+v", st)
	}
	if len(st.Sessions) != 2 {
		t.Fatalf("应有两个活跃会话: %+v", st.Sessions)
	}
	if st.Sessions[0].RunKey != "run-a" || st.Sessions[0].SessionID != "sess-run-a" {
		t.Fatalf("最近使用的 run-a 应排第一: %+v", st.Sessions)
	}
	if st.Sessions[0].Idle != time.Minute || st.Sessions[0].Expired {
		t.Fatalf("run-a 闲置应 1m 且未过期: %+v", st.Sessions[0])
	}
	if st.Sessions[1].RunKey != "run-b" || st.Sessions[1].Idle != 11*time.Minute {
		t.Fatalf("run-b 闲置应 11m: %+v", st.Sessions[1])
	}

	now = now.Add(2 * time.Hour)
	st = svc.Status()
	for _, s := range st.Sessions {
		if !s.Expired {
			t.Fatalf("超 TTL 后全部会话应标过期: %+v", st.Sessions)
		}
	}
}

// TestProbeSuccessAndCleanup 自检成功：探针入参为 echo 约定串，结束后会话销毁、
// entries 清零（管理面无残留）。
func TestProbeSuccessAndCleanup(t *testing.T) {
	svc, fb := newSvc(t, enabledCfg())
	fb.execResult = &backend.Result{OK: true, Stdout: "bianque-sandbox-ok\n"}
	pr := svc.Probe(context.Background())
	if !pr.OK || pr.Output != "bianque-sandbox-ok" || pr.Error != "" {
		t.Fatalf("自检应成功: %+v", pr)
	}
	if pr.Latency < 0 {
		t.Fatalf("耗时应非负: %s", pr.Latency)
	}
	if fb.created != 1 || len(fb.sessions) != 1 || !fb.sessions[0].destroyed {
		t.Fatalf("探针会话应建立并销毁: created=%d sessions=%+v", fb.created, fb.sessions)
	}
	if len(fb.sessions[0].execs) != 1 {
		t.Fatalf("探针应执行一次: %+v", fb.sessions[0].execs)
	}
	call := fb.sessions[0].execs[0]
	if len(call.Args) != 2 || call.Args[0] != "echo" || call.Args[1] != probeOutput {
		t.Fatalf("探针命令不对: %+v", call.Args)
	}
	if st := svc.Status(); len(st.Sessions) != 0 {
		t.Fatalf("探针会话不应残留: %+v", st.Sessions)
	}
}

// TestProbeFailureSurfaces 自检失败三态：创建失败（不建会话）/ 命令非零退出 /
// 执行基础设施错误；探针会话仍回收。
func TestProbeFailureSurfaces(t *testing.T) {
	t.Run("create error", func(t *testing.T) {
		fb := &fakeBackend{createErr: errors.New("engine down")}
		svc, err := New(enabledCfg(), func(Config) (containerbackend.SessionBackend, error) { return fb, nil })
		if err != nil {
			t.Fatal(err)
		}
		pr := svc.Probe(context.Background())
		if pr.OK || !strings.Contains(pr.Error, "engine down") {
			t.Fatalf("创建失败应落 Error: %+v", pr)
		}
		if st := svc.Status(); len(st.Sessions) != 0 {
			t.Fatalf("创建失败不应有残留: %+v", st.Sessions)
		}
	})

	t.Run("command failed", func(t *testing.T) {
		svc, fb := newSvc(t, enabledCfg())
		fb.execResult = &backend.Result{OK: false, ExitCode: 2, Stderr: "boom\n"}
		pr := svc.Probe(context.Background())
		if pr.OK || pr.Error != "boom" {
			t.Fatalf("命令失败应以 stderr 为 Error: %+v", pr)
		}
		if !fb.sessions[0].destroyed {
			t.Fatal("失败探针会话仍应销毁")
		}
		if st := svc.Status(); len(st.Sessions) != 0 {
			t.Fatalf("失败探针不应残留会话: %+v", st.Sessions)
		}
	})

	t.Run("exec error", func(t *testing.T) {
		svc, fb := newSvc(t, enabledCfg())
		fb.execErr = errors.New("channel lost")
		pr := svc.Probe(context.Background())
		if pr.OK || !strings.Contains(pr.Error, "channel lost") {
			t.Fatalf("执行错误应落 Error: %+v", pr)
		}
		if !fb.sessions[0].destroyed {
			t.Fatal("执行错误后探针会话仍应销毁")
		}
	})
}
