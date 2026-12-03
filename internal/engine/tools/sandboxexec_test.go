// sandbox_exec 工具单测（M3-B2）：会话身份只取 ctx（无 ctx 拒绝）、argv/预算透传、
// 墙钟上限钳制、结果 JSON 形态、未启用拒绝构造。后端用假 SessionBackend。
package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/yi-nology/goagent-kernel/backend"
	"github.com/yi-nology/goagent-runtime/containerbackend"

	"git.enjoye.top/enjoydream/bianque/internal/mcpclient"
	hostsandbox "git.enjoye.top/enjoydream/bianque/internal/sandbox"
)

type fakeSess struct {
	id    string
	last  containerbackend.SessionCall
	res   backend.Result
	err   error
	dead  bool
	execs int
}

func (f *fakeSess) ID() string { return f.id }

func (f *fakeSess) Exec(_ context.Context, call containerbackend.SessionCall) (backend.Result, error) {
	f.last = call
	f.execs++
	return f.res, f.err
}

func (f *fakeSess) Destroy(context.Context) error {
	f.dead = true
	return nil
}

type fakeBackend struct{ sess *fakeSess }

func (b *fakeBackend) Create(_ context.Context, spec containerbackend.SessionSpec) (containerbackend.Session, error) {
	b.sess.id = "sb-" + spec.ExecutionID
	return b.sess, nil
}

func TestSandboxExecHappyPath(t *testing.T) {
	fs := &fakeSess{res: backend.Result{OK: true, ExitCode: 0, Stdout: "hi\n"}}
	fb := &fakeBackend{sess: fs}
	svc, err := hostsandbox.New(hostsandbox.Config{
		Enabled: true, Backend: "docker", Image: "alpine:3.24.2", TTL: time.Hour,
	}, func(hostsandbox.Config) (containerbackend.SessionBackend, error) { return fb, nil })
	if err != nil {
		t.Fatal(err)
	}
	tv, err := NewSandboxExec(svc)
	if err != nil {
		t.Fatal(err)
	}
	ctx := mcpclient.WithRequestMeta(context.Background(), map[string]any{mcpclient.MetaSessionID: "sess-1"})
	out, err := tv.InvokableRun(ctx, `{"args":["bash","-lc","echo hi"],"timeout_seconds":5}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	var got sandboxExecResult
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("结果不是 JSON: %v raw=%s", err, out)
	}
	if !got.OK || got.Stdout != "hi\n" || got.SandboxID != "sb-sess-1" || got.SessionID != "sess-1" {
		t.Fatalf("结果字段不符: %+v", got)
	}
	if len(fs.last.Args) != 3 || fs.last.Args[0] != "bash" || fs.last.Budget.WallClock != 5*time.Second {
		t.Fatalf("argv/预算透传不符: %+v", fs.last)
	}
}

func TestSandboxExecRequiresSessionCtx(t *testing.T) {
	fs := &fakeSess{res: backend.Result{OK: true}}
	svc, _ := hostsandbox.New(hostsandbox.Config{Enabled: true, Image: "alpine", TTL: time.Hour},
		func(hostsandbox.Config) (containerbackend.SessionBackend, error) { return &fakeBackend{sess: fs}, nil })
	tv, _ := NewSandboxExec(svc)
	if _, err := tv.InvokableRun(context.Background(), `{"args":["true"]}`); err == nil || !strings.Contains(err.Error(), "无会话上下文") {
		t.Fatalf("无 ctx 会话应拒绝: %v", err)
	}
	if fs.execs != 0 {
		t.Fatal("拒绝路径不得触发执行")
	}
}

func TestSandboxExecTimeoutClamp(t *testing.T) {
	fs := &fakeSess{res: backend.Result{OK: true}}
	svc, _ := hostsandbox.New(hostsandbox.Config{Enabled: true, Image: "alpine", TTL: time.Hour},
		func(hostsandbox.Config) (containerbackend.SessionBackend, error) { return &fakeBackend{sess: fs}, nil })
	tv, _ := NewSandboxExec(svc)
	ctx := mcpclient.WithRequestMeta(context.Background(), map[string]any{mcpclient.MetaSessionID: "sess-1"})
	if _, err := tv.InvokableRun(ctx, `{"args":["true"],"timeout_seconds":99999}`); err != nil {
		t.Fatal(err)
	}
	if fs.last.Budget.WallClock != sandboxExecMaxTimeout {
		t.Fatalf("墙钟应钳到上限 %s: %s", sandboxExecMaxTimeout, fs.last.Budget.WallClock)
	}
}

func TestSandboxExecDisabledRejected(t *testing.T) {
	svc, err := hostsandbox.New(hostsandbox.Config{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewSandboxExec(svc); err == nil {
		t.Fatal("禁用态不应构造工具")
	}
	if _, err := NewSandboxExec(nil); err == nil {
		t.Fatal("nil svc 不应构造工具")
	}
}
