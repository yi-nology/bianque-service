package sshx

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oekit/pkg/timex/clocktest"
)

// 超时必须回收整个进程组：CommandContext 只杀 /bin/sh 时，后台孙进程会继续跑
// （实弹：log show --last 24h 超时重试后累积多个进程）。用「孙进程延时写标记」
// 证明 SIGKILL 落到了进程组，而不是只结束了 shell。
func TestExecOneKillsProcessGroupOnTimeout(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "alive")
	script := fmt.Sprintf(`(sleep 2; echo alive > %q) & wait`, marker)
	start := time.Now()
	_, _, err := execOne(script, 200*time.Millisecond, 0)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err=%v, want DeadlineExceeded", err)
	}
	if elapsed := time.Since(start); elapsed > 1500*time.Millisecond {
		t.Fatalf("execOne blocked %s after timeout", elapsed)
	}
	// 孙进程若无组杀将在 ~2s 时写标记；等到 2.5s 仍无标记=已被回收。
	time.Sleep(2500 * time.Millisecond)
	if _, statErr := os.Stat(marker); statErr == nil {
		t.Fatal("background grandchild survived timeout (marker written)")
	}
}

type execCall struct {
	cmd     string
	timeout time.Duration
}

// execStep 注入 execLocal 的单步脚本：返回值 + 调用后假时钟推进量（模拟耗时）。
type execStep struct {
	out     string
	errOut  string
	err     error
	advance time.Duration
}

// withFakes 注入假时钟与脚本化 execLocal，返回假时钟与调用记录。
func withFakes(t *testing.T, steps []execStep) (*clocktest.FakeClock, *[]execCall) {
	t.Helper()
	fc := clocktest.NewFakeClock(time.Unix(0, 0))
	origClock, origExec := clock, execLocal
	clock = fc.Now
	calls := []execCall{}
	execLocal = func(c string, timeout time.Duration, _ int64) (string, string, error) {
		if len(calls) >= len(steps) {
			t.Errorf("execLocal 第 %d 次调用超出脚本范围（%d 步）", len(calls)+1, len(steps))
			return "", "", nil
		}
		st := steps[len(calls)]
		calls = append(calls, execCall{cmd: c, timeout: timeout})
		fc.Advance(st.advance)
		return st.out, st.errOut, st.err
	}
	t.Cleanup(func() { clock, execLocal = origClock, origExec })
	return fc, &calls
}

// withWarnf 捕获 warning 日志。
func withWarnf(t *testing.T) *[]string {
	t.Helper()
	orig := warnf
	var msgs []string
	warnf = func(format string, args ...any) { msgs = append(msgs, fmt.Sprintf(format, args...)) }
	t.Cleanup(func() { warnf = orig })
	return &msgs
}

// rc==0 → stdout 原样；rc!=0 且 stdout strip 空且 stderr 非空 → 注入
// "[exit=N] " + stderr(strip 截 300 字节)；其余 rc!=0 → stdout 原样。
func TestBatchLocal(t *testing.T) {
	tests := []struct {
		name string
		cmd  string
		want string
	}{
		{"rc=0 stdout 原样含换行", "echo ok", "ok\n"},
		{"rc=0 无换行", "printf abc", "abc"},
		{"rc=1 无输出无 stderr → 空串", "false", ""},
		{"rc!=0 stdout 空 stderr 非空 → 注入", "echo e >&2; exit 3", "[exit=3] e"},
		{"rc!=0 stdout 非空 → 原样", "printf abc; exit 1", "abc"},
		{"rc!=0 stdout 仅空白 stderr 空 → 原样", "printf '  '; exit 1", "  "},
		{"注入 stderr 先 strip", "echo '  spaced  ' >&2; exit 2", "[exit=2] spaced"},
		{"注入 stderr 截 300 字节",
			"printf %s " + strings.Repeat("x", 400) + " >&2; exit 1",
			"[exit=1] " + strings.Repeat("x", 300)},
		{"universal newlines 归一（text=True）", `printf 'a\r\nb\rc'`, "a\nb\nc"},
		{"命令自身被信号杀死按负 returncode 注入", "echo boom >&2; kill -9 $$", "[exit=-9] boom"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// host 仅用于日志：非本机名不影响本地执行（不做 is_local 判定）。
			got := BatchLocal("some-remote-host", []string{tt.cmd}, 5)
			if len(got) != 1 {
				t.Fatalf("len(result) = %d, want 1", len(got))
			}
			if got[0] != tt.want {
				t.Fatalf("BatchLocal(%q) = %q, want %q", tt.cmd, got[0], tt.want)
			}
		})
	}
}
func TestBatchLocalEmpty(t *testing.T) {
	for name, cmds := range map[string][]string{"nil": nil, "空切片": {}} {
		t.Run(name, func(t *testing.T) {
			if got := BatchLocal("local", cmds, 5); len(got) != 0 {
				t.Fatalf("BatchLocal(cmds=%v) = %v, want 空", cmds, got)
			}
		})
	}
}

// 真实超时：超时条目 → ""，后续命令不中断；墙钟受 1s 独立超时约束
// （总时长 < 2s，测试不依赖外部网络）。
func TestBatchLocalTimeoutReal(t *testing.T) {
	start := time.Now()
	got := BatchLocal("local", []string{"sleep 5; echo slow", "echo after"}, 1)
	// total = min(1*2, 60) = 2s；c1 分得 min(1s, 2s)=1s → 超时 ""；
	// c2 时 elapsed≈1s < 2s → 分得 min(1s, max(1s,1s))=1s → "after\n"。
	if len(got) != 2 {
		t.Fatalf("len(result) = %d, want 2（条数守恒）: %v", len(got), got)
	}
	if got[0] != "" {
		t.Fatalf("result[0] = %q, want 空串（超时条目）", got[0])
	}
	if got[1] != "after\n" {
		t.Fatalf("result[1] = %q, want %q（超时不中断后续）", got[1], "after\n")
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("用例墙钟 %v，独立超时未生效", d)
	}
}

// 共享 deadline 消耗、
// 1s 底预算、60s 总封顶、异常不中断、预算≤0 直接补空——全部走假时钟/脚本
// execLocal，确定性覆盖且零真实耗时。
func TestBatchLocalSharedDeadline(t *testing.T) {
	t.Run("总预算共享消耗，超限后剩余条目补空且不再执行", func(t *testing.T) {
		_, calls := withFakes(t, []execStep{
			{out: "A", advance: 7 * time.Second},
			{out: "B", advance: 1 * time.Second},
		})
		// timeout=2, n=4 → total=min(8,60)=8s。a: remaining=8s → min(2s,8s)=2s；
		// b: elapsed=7s, remaining=1s → min(2s, max(1s,1s))=1s（底预算边界）；
		// b 后 elapsed=8s ≥ 8s → c/d 补空且不执行。
		got := BatchLocal("local", []string{"a", "b", "c", "d"}, 2)
		want := []string{"A", "B", "", ""}
		if !slices.Equal(got, want) {
			t.Fatalf("BatchLocal = %v, want %v", got, want)
		}
		if len(*calls) != 2 {
			t.Fatalf("执行条数 = %d, want 2（超限后不再执行）", len(*calls))
		}
		if (*calls)[0].cmd != "a" || (*calls)[1].cmd != "b" {
			t.Fatalf("执行顺序 = [%q, %q], want [a, b]", (*calls)[0].cmd, (*calls)[1].cmd)
		}
		if (*calls)[0].timeout != 2*time.Second {
			t.Fatalf("a 超时 = %v, want 2s（min(timeout, remaining)）", (*calls)[0].timeout)
		}
		if (*calls)[1].timeout != 1*time.Second {
			t.Fatalf("b 超时 = %v, want 1s（remaining=1s 时恰好边界）", (*calls)[1].timeout)
		}
	})
	t.Run("总预算封顶 60s 且底预算 1s 兜住", func(t *testing.T) {
		_, calls := withFakes(t, []execStep{
			{out: "A", advance: 59*time.Second + 500*time.Millisecond},
			{out: "B"},
		})
		// timeout=100, n=2 → total=min(200,60)=60s。a: min(100s,60s)=60s；
		// a 耗 59.5s → b 时 remaining=0.5s → 底预算 min(100s, 1s)=1s。
		got := BatchLocal("local", []string{"a", "b"}, 100)
		if want := []string{"A", "B"}; !slices.Equal(got, want) {
			t.Fatalf("BatchLocal = %v, want %v", got, want)
		}
		if (*calls)[0].timeout != 60*time.Second {
			t.Fatalf("a 超时 = %v, want 60s（总预算封顶）", (*calls)[0].timeout)
		}
		if (*calls)[1].timeout != 1*time.Second {
			t.Fatalf("b 超时 = %v, want 1s（底预算兜住，不取 remaining=0.5s）", (*calls)[1].timeout)
		}
	})
	t.Run("执行异常 → 空串且不中断后续，warning 区分超时与其他", func(t *testing.T) {
		warns := withWarnf(t)
		withFakes(t, []execStep{
			{out: "A"},
			{err: errors.New("boom")},
			{err: fmt.Errorf("%w: signal: killed", context.DeadlineExceeded)},
			{out: "D"},
		})
		got := BatchLocal("local", []string{"a", "b", "c", "d"}, 5)
		if want := []string{"A", "", "", "D"}; !slices.Equal(got, want) {
			t.Fatalf("BatchLocal = %v, want %v", got, want)
		}
		if len(*warns) != 2 {
			t.Fatalf("warning 条数 = %d, want 2: %v", len(*warns), *warns)
		}
		if !strings.Contains((*warns)[0], "local cmd failed") {
			t.Fatalf("其他异常 warning = %q, want 含 local cmd failed", (*warns)[0])
		}
		if !strings.Contains((*warns)[1], "local cmd timed out") {
			t.Fatalf("超时 warning = %q, want 含 local cmd timed out", (*warns)[1])
		}
	})
	t.Run("timeout≤0 → 总预算≤0 全部补空且不执行任何命令", func(t *testing.T) {
		_, calls := withFakes(t, nil)
		for _, to := range []int{0, -3} {
			got := BatchLocal("local", []string{"a", "b"}, to)
			if want := []string{"", ""}; !slices.Equal(got, want) {
				t.Fatalf("timeout=%d: BatchLocal = %v, want %v", to, got, want)
			}
		}
		if len(*calls) != 0 {
			t.Fatalf("执行条数 = %d, want 0", len(*calls))
		}
	})
}

// 真实接线冒烟：默认 execLocal 逐条独立捕获（前一条的 stderr 不串到后一条）。
func TestBatchLocalIsolation(t *testing.T) {
	got := BatchLocal("local", []string{"echo e1 >&2; exit 7", "echo ok"}, 5)
	if want := []string{"[exit=7] e1", "ok\n"}; !slices.Equal(got, want) {
		t.Fatalf("BatchLocal = %v, want %v（stdout/stderr 逐条独立）", got, want)
	}
}
