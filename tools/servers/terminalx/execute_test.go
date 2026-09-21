package terminalx

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/tools/result"
	"git.enjoye.top/enjoydream/bianque/tools/sshx"
)

// withLocalSniffWait 注入本地 sudo 嗅探窗口（Python communicate(timeout=5) 硬编码
// 5s，测试缩到毫秒级）。
func withLocalSniffWait(t *testing.T, d time.Duration) {
	t.Helper()
	orig := localSniffWait
	localSniffWait = d
	t.Cleanup(func() { localSniffWait = orig })
}

// --- Dispatch 本地分支（真命令） ---

// 移植真相源：terminal-assistant/server.py:57-75（_run_local）+ :98-106（_dispatch）。
func TestDispatchLocal(t *testing.T) {
	t.Run("echo hi → (hi\\n, \"\", 0, nil)", func(t *testing.T) {
		withLocalSniffWait(t, 2*time.Second)
		res, err := Dispatch("localhost", "echo hi", 30, "")
		if err != nil {
			t.Fatal(err)
		}
		if res.Stdout != "hi\n" || res.Stderr != "" || res.ExitCode != 0 {
			t.Fatalf("= %+v, want {hi\\n, \"\", 0}", res)
		}
	})

	t.Run("exit 3 → ExitCode=3 不是错误", func(t *testing.T) {
		withLocalSniffWait(t, 2*time.Second)
		res, err := Dispatch("localhost", "exit 3", 30, "")
		if err != nil {
			t.Fatalf("rc!=0 不应是错误: %v", err)
		}
		if res.ExitCode != 3 {
			t.Fatalf("ExitCode = %d, want 3", res.ExitCode)
		}
	})

	t.Run("本地超时后嗅探 sudo 提示命中 → ErrSudoPassword（sudo 优先于超时）", func(t *testing.T) {
		withLocalSniffWait(t, 200*time.Millisecond)
		_, err := Dispatch("localhost", "printf '[sudo] password for zhang: ' >&2; sleep 30", 30, "")
		if !errors.Is(err, sshx.ErrSudoPassword) {
			t.Fatalf("期望 ErrSudoPassword, got %v", err)
		}
	})

	t.Run("本地超时且无 sudo 提示 → 超时错误（消息含 timeout 参数原文）", func(t *testing.T) {
		withLocalSniffWait(t, 150*time.Millisecond)
		_, err := Dispatch("localhost", "sleep 30", 30, "")
		if !errors.Is(err, errExecutionTimeout) {
			t.Fatalf("期望 errExecutionTimeout, got %v", err)
		}
		want := "命令执行超时 (30s): sleep 30"
		if err.Error() != want {
			t.Fatalf("= %q, want %q", err.Error(), want)
		}
		if CodeFor(err) != result.CodeExecutionTimeout {
			t.Fatalf("CodeFor = %q, want EXECUTION_TIMEOUT", CodeFor(err))
		}
	})

	t.Run("命令快速完成但输出含 sudo 字样 → 不嗅探（仅在超时分支判定）", func(t *testing.T) {
		withLocalSniffWait(t, 2*time.Second)
		res, err := Dispatch("localhost", "printf '[sudo] password for z: '; exit 7", 30, "")
		if err != nil {
			t.Fatal(err)
		}
		if res.ExitCode != 7 {
			t.Fatalf("ExitCode = %d, want 7", res.ExitCode)
		}
	})

	t.Run("空 host 无 session → INVALID_PARAMS 语义（Python ValueError）", func(t *testing.T) {
		_, err := Dispatch("", "ls", 30, "")
		if err == nil {
			t.Fatal("期望错误")
		}
		if want := "未提供 host；host 现为必填参数"; err.Error() != want {
			t.Fatalf("= %q, want %q", err.Error(), want)
		}
		if CodeFor(err) != result.CodeInvalidParams {
			t.Fatalf("CodeFor = %q, want INVALID_PARAMS", CodeFor(err))
		}
	})
}

// --- Dispatch 会话分支（路由到会话池） ---

func TestDispatchSessionRouting(t *testing.T) {
	origDial, origExec := defaultSessions.dialFn, defaultSessions.execFn
	defaultSessions.dialFn = func(string, int) (*sshx.Conn, error) { return &sshx.Conn{}, nil }
	defaultSessions.execFn = func(*sshx.Conn, string, string, int) (ExecResult, error) {
		return ExecResult{Stdout: "via-session"}, nil
	}
	t.Cleanup(func() { defaultSessions.dialFn, defaultSessions.execFn = origDial, origExec })

	t.Run("sessionID 非空 → 优先走会话池（host 可为空）", func(t *testing.T) {
		sid, err := defaultSessions.Create("web1")
		if err != nil {
			t.Fatal(err)
		}
		res, err := Dispatch("", "cmd", 5, sid)
		if err != nil || res.Stdout != "via-session" {
			t.Fatalf("= (%+v, %v), want via-session", res, err)
		}
	})

	t.Run("sessionID 缺失/过期 → ErrSessionExpired", func(t *testing.T) {
		_, err := Dispatch("", "cmd", 5, "ghost0000001")
		if !errors.Is(err, ErrSessionExpired) {
			t.Fatalf("期望 ErrSessionExpired, got %v", err)
		}
		if CodeFor(err) != result.CodeSessionExpired {
			t.Fatalf("CodeFor = %q, want SESSION_EXPIRED", CodeFor(err))
		}
	})
}

// --- 错误分类（表驱动，_exec_and_log except 链顺序） ---

// 移植真相源：terminal-assistant/server.py:124-150：SudoPasswordError →
// TimeoutError/TimeoutExpired → KeyError → ValueError → "auth" 字样 → 其余。
func TestCodeFor(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"nil → 空串（成功分支不进分类）", nil, ""},
		{"sudo 哨兵", sshx.ErrSudoPassword, result.CodeSudoPassword},
		{"sudo 包装（%w 穿透，调用方须透传哨兵）", fmt.Errorf("执行失败: %w", sshx.ErrSudoPassword), result.CodeSudoPassword},
		{"本地超时（parityError 携带原文消息）",
			&parityError{msg: "命令执行超时 (30s): x", target: errExecutionTimeout}, result.CodeExecutionTimeout},
		{"SSH 超时哨兵", sshx.ErrExecTimeout, result.CodeExecutionTimeout},
		{"会话缺失（ExecuteIn 的 %w 包装形态）", fmt.Errorf("%w: 会话 abc 不存在或已过期", ErrSessionExpired), result.CodeSessionExpired},
		{"host 必填", &parityError{msg: "未提供 host；host 现为必填参数", target: errHostRequired}, result.CodeInvalidParams},
		{"auth 字样（大小写不敏感，Dial 外壳保留）",
			errors.New("SSH connect to h 超时/失败（>6s）: ssh: unable to authenticate, no supported methods remain"), result.CodeAuthFailed},
		{"其余 SSH 错误", errors.New("SSH exec to h failed: boom"), result.CodeSSHError},
		{"ValueError 优先于 auth 字样判定（except 链顺序）",
			&parityError{msg: "未提供 host；host 现为必填参数", target: errHostRequired}, result.CodeInvalidParams},
	}
	for _, c := range cases {
		if got := CodeFor(c.err); got != c.want {
			t.Fatalf("%s: CodeFor(%v) = %q, want %q", c.name, c.err, got, c.want)
		}
	}
}

// --- sshTimeout（config.py:39-42 AliasChoices） ---

func TestSSHTimeout(t *testing.T) {
	t.Run("默认 30", func(t *testing.T) {
		t.Setenv("AIOPS_SSH_TIMEOUT", "")
		t.Setenv("SSH_TIMEOUT", "")
		if got := sshTimeout(); got != 30 {
			t.Fatalf("= %d, want 30", got)
		}
	})
	t.Run("AIOPS_SSH_TIMEOUT 优先于 SSH_TIMEOUT", func(t *testing.T) {
		t.Setenv("AIOPS_SSH_TIMEOUT", "7")
		t.Setenv("SSH_TIMEOUT", "9")
		if got := sshTimeout(); got != 7 {
			t.Fatalf("= %d, want 7", got)
		}
	})
	t.Run("仅 SSH_TIMEOUT", func(t *testing.T) {
		t.Setenv("AIOPS_SSH_TIMEOUT", "")
		t.Setenv("SSH_TIMEOUT", "9")
		if got := sshTimeout(); got != 9 {
			t.Fatalf("= %d, want 9", got)
		}
	})
	t.Run("非法值回退 30", func(t *testing.T) {
		t.Setenv("AIOPS_SSH_TIMEOUT", "abc")
		t.Setenv("SSH_TIMEOUT", "")
		if got := sshTimeout(); got != 30 {
			t.Fatalf("= %d, want 30", got)
		}
	})
}

// --- 全链路本地回归：错误消息形态（防回归钉点） ---

func TestDispatchLocalErrorMessageShape(t *testing.T) {
	withLocalSniffWait(t, 100*time.Millisecond)
	_, err := Dispatch("LOCALHOST", "sleep 30", 45, "") // 大小写归一命中本机
	if err == nil || !strings.HasPrefix(err.Error(), "命令执行超时 (45s): ") {
		t.Fatalf("消息应含 timeout 参数: %v", err)
	}
}

// --- 输出上限 + 进程组击杀（批次四十三，对标 ZCode exec 安全机制）---

// 输出超限：采集停在 cap（尾部挂截断标记），命令照常跑完不再是错误。
// Python 对拍实现的 bytes.Buffer 无上限（与 Python 同缺陷）——此处为有意差异。
func TestExecOutputCap(t *testing.T) {
	withLocalSniffWait(t, 5*time.Second)
	orig := execOutputCap
	execOutputCap = 64 * 1024
	t.Cleanup(func() { execOutputCap = orig })
	res, err := Dispatch("localhost", "head -c 300000 /dev/zero | tr '\\0' 'a'", 30, "")
	if err != nil {
		t.Fatalf("超采不应是错误: %v", err)
	}
	if len(res.Stdout) > 64*1024+80 {
		t.Fatalf("输出未截断: %d bytes", len(res.Stdout))
	}
	if !strings.Contains(res.Stdout, "已截断") {
		t.Fatalf("缺截断标记: %q", res.Stdout[len(res.Stdout)-120:])
	}
}

// 超时杀组：超窗取消时对负 PGID 整组 SIGKILL——后台孙进程（Python Popen kill 的
// 孤儿缺陷）必须随组死亡。以 $! 取后台 PID，kill -0 探活验证。
func TestExecGroupKill(t *testing.T) {
	withLocalSniffWait(t, 400*time.Millisecond)
	pidFile := filepath.Join(t.TempDir(), "bg.pid")
	// 超时路径按对拍语义返回空 Result（输出仅嗅探 sudo 后丢弃）——后台 PID 落文件传递
	_, err := Dispatch("localhost", fmt.Sprintf("sleep 30 & echo $! > %s; sleep 30", pidFile), 30, "")
	if !errors.Is(err, errExecutionTimeout) {
		t.Fatalf("应超时: %v", err)
	}
	raw, rerr := os.ReadFile(pidFile)
	if rerr != nil || strings.TrimSpace(string(raw)) == "" {
		t.Fatalf("后台 PID 文件缺失: %v", rerr)
	}
	pid := strings.TrimSpace(string(raw))
	time.Sleep(300 * time.Millisecond) // 等组杀与回收
	chk, err := Dispatch("localhost", fmt.Sprintf("kill -0 %s 2>/dev/null && echo ALIVE || echo DEAD", pid), 30, "")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(chk.Stdout, "ALIVE") {
		t.Fatalf("孙进程未随组终止（pid=%s 存活）", pid)
	}
}
