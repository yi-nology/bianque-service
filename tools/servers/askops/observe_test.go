package askops

import (
	"reflect"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/tools/sshx"
)

// ---- shellQuote：shlex.quote 等价----
//
// 期望值由 CPython shlex.quote 实测生成：安全字符集
// [a-zA-Z0-9_@%+=:,./-]（re.ASCII 语义，非 ASCII 一律加引号）；含内嵌单引号时
// 按段拼接 '"'"'。

func TestShellQuote(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", `''`},
		{"today", "today"},
		{"nginx", "nginx"},
		{"2025-01-01", "2025-01-01"},
		{"-%cpu", "-%cpu"},
		{"a@b%c+=d:e,f.g/h-i_j", "a@b%c+=d:e,f.g/h-i_j"},
		{"1 hour ago", `'1 hour ago'`},
		{"a b", `'a b'`},
		{"foo;rm", `'foo;rm'`},
		{"a!b", `'a!b'`},
		{"a~b", `'a~b'`},
		{"a$b", "'a$b'"},
		{"a(b)", `'a(b)'`},
		{"x`y", "'x`y'"},
		{"日本語", `'日本語'`},
		{`it's`, `'it'\''s'`},
		{`a'b'c`, `'a'\''b'\''c'`},
	}
	for _, tc := range cases {
		if got := sshx.ShellQuote(tc.in); got != tc.want {
			t.Errorf("shellQuote(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// ---- get_performance_snapshot / get_listening_ports：复用 inventorySpec 内核 ----

func TestObserveTables(t *testing.T) {
	wantPerf := map[string][]string{
		"load":    {"loadavg"},
		"mem":     {"mem_summary", "top_mem_procs"},
		"cpu":     {"top_cpu_procs"},
		"io":      {"io_stat"},
		"network": {"net_samples"},
	}
	if !reflect.DeepEqual(perfSections, wantPerf) {
		t.Errorf("perfSections = %v, want %v", perfSections, wantPerf)
	}
	wantPerfCmds := []cmdEntry{
		{"loadavg", "cat /proc/loadavg; echo '==='; uptime"},
		{"mem_summary", "free -h; echo '==='; cat /proc/meminfo | head -5"},
		{"top_cpu_procs", "o=$(ps -eo pid,ppid,user,%cpu,%mem,cmd --sort=-%cpu 2>/dev/null); [ -n \"$o\" ] || o=$(ps -o pid,ppid,user,vsz,comm 2>/dev/null); [ -n \"$o\" ] && printf '%s\\n' \"$o\" | head -11"},
		{"top_mem_procs", "o=$(ps -eo pid,ppid,user,%cpu,%mem,rss,cmd --sort=-%mem 2>/dev/null); [ -n \"$o\" ] || o=$(ps -o pid,ppid,user,vsz,rss,comm 2>/dev/null); [ -n \"$o\" ] && printf '%s\\n' \"$o\" | head -11"},
		{"io_stat", "command -v iostat >/dev/null 2>&1 && iostat -x 1 2 2>/dev/null | tail -15 || echo 'no iostat'"},
		{"net_samples", "cat /proc/net/dev 2>/dev/null | tail -n +3; sleep 2; echo '==='; cat /proc/net/dev 2>/dev/null | tail -n +3"},
	}
	if !reflect.DeepEqual(perfCmds, wantPerfCmds) {
		t.Errorf("perfCmds = %v, want %v", perfCmds, wantPerfCmds)
	}
	wantPortCmds := []cmdEntry{
		{"tcp_listening", "ss -tlnp 2>/dev/null || netstat -tlnp 2>/dev/null || echo 'no ss/netstat'"},
		{"udp_listening", "ss -ulnp 2>/dev/null || netstat -ulnp 2>/dev/null || echo 'no ss/netstat'"},
	}
	if !reflect.DeepEqual(portCmds, wantPortCmds) {
		t.Errorf("portCmds = %v, want %v", portCmds, wantPortCmds)
	}
}

func TestPerfAndPortsHandlers(t *testing.T) {
	t.Run("perf 默认全量 6 键", func(t *testing.T) {
		got := withExec(t, []string{"l", "m", "c", "tm", "io", "ns"}, nil)
		text, isErr := callTool(t, perfSpec.handler(), map[string]any{"host": "localhost"})
		if isErr {
			t.Fatal("isError 应为 false")
		}
		want := `{"io_stat":"io","loadavg":"l","mem_summary":"m","net_samples":"ns","top_cpu_procs":"c","top_mem_procs":"tm"}`
		if text != want {
			t.Fatalf("got %s, want %s", text, want)
		}
		wantCmds := []string{perfCmds[0].Cmd, perfCmds[1].Cmd, perfCmds[2].Cmd, perfCmds[3].Cmd, perfCmds[4].Cmd, perfCmds[5].Cmd}
		if !reflect.DeepEqual(*got, wantCmds) {
			t.Fatalf("executor 收到 %v, want %v", *got, wantCmds)
		}
	})

	t.Run("perf section=mem 双键", func(t *testing.T) {
		got := withExec(t, []string{"m", "tm"}, nil)
		text, _ := callTool(t, perfSpec.handler(), map[string]any{"host": "localhost", "section": "mem"})
		if text != `{"mem_summary":"m","top_mem_procs":"tm"}` {
			t.Fatalf("got %s", text)
		}
		if !reflect.DeepEqual(*got, []string{perfCmds[1].Cmd, perfCmds[3].Cmd}) {
			t.Fatalf("executor 收到 %v", *got)
		}
	})

	t.Run("perf 非法 section 逐字节", func(t *testing.T) {
		withExec(t, nil, nil)
		text, _ := callTool(t, perfSpec.handler(), map[string]any{"host": "localhost", "section": "bogus"})
		want := `{"error":"invalid section 'bogus'; valid: ['cpu', 'io', 'load', 'mem', 'network'] or 'all'"}`
		if text != want {
			t.Fatalf("got %s, want %s", text, want)
		}
	})

	t.Run("ports 固定双命令", func(t *testing.T) {
		got := withExec(t, []string{"tcp", "udp"}, nil)
		text, _ := callTool(t, portSpec.handler(), map[string]any{"host": "localhost"})
		if text != `{"tcp_listening":"tcp","udp_listening":"udp"}` {
			t.Fatalf("got %s", text)
		}
		if !reflect.DeepEqual(*got, []string{portCmds[0].Cmd, portCmds[1].Cmd}) {
			t.Fatalf("executor 收到 %v", *got)
		}
	})
}

// ---- get_logs----

func TestLogsHandler(t *testing.T) {
	t.Run("默认参数：err + '1 hour ago'，三命令（journal+dmesg+文件回退面）无 unit 双面", func(t *testing.T) {
		got := withExec(t, []string{"j", "d", "v"}, nil)
		text, isErr := callTool(t, logsHandler(), map[string]any{"host": "localhost"})
		if isErr {
			t.Fatal("isError 应为 false")
		}
		if text != `{"dmesg_errors":"d","journal_errors":"j","var_log_recent":"v"}` {
			t.Fatalf("got %s", text)
		}
		wantCmds := []string{
			"command -v journalctl >/dev/null 2>&1 && journalctl -p err --since '1 hour ago' --no-pager 2>/dev/null | tail -50 || echo 'no journalctl'",
			// 2026-10-20：dmesg 命令加容器判定——容器与宿主共享内核，dmesg 里
			// 混着兄弟容器的 OOM/panic（跨租户泄漏面），容器语境整段跳过并说明
			// 原因，不静默留空。
			`if [ -f /.dockerenv ] || [ -f /run/.containerenv ] || grep -qaE 'docker|containerd|kubepods|lxc' /proc/1/cgroup 2>/dev/null; then echo 'skipped: 容器共享内核，dmesg 含兄弟容器日志（跨租户泄漏面）——本维度不采；容器内证据见 journal_errors / var_log_recent'; else command -v dmesg >/dev/null 2>&1 && { dmesg --level=err,crit,alert,emerg 2>/dev/null || dmesg 2>/dev/null; } | tail -30 || echo 'no dmesg'; fi`,
			`files=$(find /var/log -type f \( -name '*.log' -o -name syslog -o -name messages -o -name secure \) -mmin -60 2>/dev/null | head -8); if [ -n "$files" ]; then echo "$files" | while IFS= read -r f; do echo "===== $f ====="; tail -12 "$f" 2>/dev/null; done; else echo 'no recent /var/log files in window'; fi`,
		}
		if !reflect.DeepEqual(*got, wantCmds) {
			t.Fatalf("executor 收到 %v, want %v", *got, wantCmds)
		}
	})

	t.Run("service 非空追加 unit_journal+unit_file_hits（strip 后进命令）", func(t *testing.T) {
		got := withExec(t, []string{"j", "d", "v", "u", "uf"}, nil)
		text, _ := callTool(t, logsHandler(),
			map[string]any{"host": "localhost", "service": " nginx.service "})
		if text != `{"dmesg_errors":"d","journal_errors":"j","unit_file_hits":"uf","unit_journal":"u","var_log_recent":"v"}` {
			t.Fatalf("got %s", text)
		}
		if len(*got) != 5 {
			t.Fatalf("命令数 = %d, want 5", len(*got))
		}
		want := "command -v journalctl >/dev/null 2>&1 && journalctl -u nginx.service --no-pager 2>/dev/null | tail -50 || echo 'no journalctl'"
		if (*got)[3] != want {
			t.Fatalf("unit_journal 命令 = %s, want %s", (*got)[3], want)
		}
		if !strings.Contains((*got)[4], "grep -ril -I 'nginx' /var/log") {
			t.Fatalf("unit_file_hits 未按服务基名 grep: %s", (*got)[4])
		}
	})

	t.Run("since 折算分钟进文件回退面窗口", func(t *testing.T) {
		got := withExec(t, []string{"j", "d", "v"}, nil)
		callTool(t, logsHandler(), map[string]any{"host": "localhost", "since": "3 days ago"})
		if !strings.Contains((*got)[2], "-mmin -4320") {
			t.Fatalf("3 days ago 应折算 4320 分钟: %s", (*got)[2])
		}
	})

	t.Run("level strip+lower 归一进命令", func(t *testing.T) {
		got := withExec(t, []string{"j", "d"}, nil)
		if _, isErr := callTool(t, logsHandler(), map[string]any{"host": "localhost", "level": " WARNING "}); isErr {
			t.Fatal("WARNING 应合法")
		}
		if !strings.Contains((*got)[0], "journalctl -p warning ") {
			t.Fatalf("命令未含 -p warning: %v", *got)
		}
	})

	t.Run("空 level/空 since 走缺省", func(t *testing.T) {
		got := withExec(t, []string{"j", "d"}, nil)
		if _, isErr := callTool(t, logsHandler(), map[string]any{"host": "localhost", "level": "", "since": ""}); isErr {
			t.Fatal("空 level/since 应走缺省")
		}
		want := "journalctl -p err --since '1 hour ago' "
		if !strings.Contains((*got)[0], want) {
			t.Fatalf("命令未含缺省 since: %v", *got)
		}
	})

	t.Run("since 含特殊字符走 shellQuote", func(t *testing.T) {
		got := withExec(t, []string{"j", "d"}, nil)
		if _, isErr := callTool(t, logsHandler(), map[string]any{"host": "localhost", "since": "it's"}); isErr {
			t.Fatal("since 含单引号应合法（仅加引号）")
		}
		if !strings.Contains((*got)[0], `--since 'it'\''s' `) {
			t.Fatalf("since 未按 shlex.quote 引用: %v", *got)
		}
	})

	t.Run("非法 level 逐字节错误串且不触达 executor", func(t *testing.T) {
		got := withExec(t, nil, nil)
		text, _ := callTool(t, logsHandler(), map[string]any{"host": "localhost", "level": "nope"})
		want := `{"error":"invalid level 'nope'; valid: ['alert', 'crit', 'debug', 'emerg', 'err', 'info', 'notice', 'warning']"}`
		if text != want {
			t.Fatalf("got %s, want %s", text, want)
		}
		if len(*got) != 0 {
			t.Fatalf("executor 不应被调用: %v", *got)
		}
	})

	t.Run("纯空白 level 非法", func(t *testing.T) {
		withExec(t, nil, nil)
		text, _ := callTool(t, logsHandler(), map[string]any{"host": "localhost", "level": "   "})
		want := `{"error":"invalid level '   '; valid: ['alert', 'crit', 'debug', 'emerg', 'err', 'info', 'notice', 'warning']"}`
		if text != want {
			t.Fatalf("got %s, want %s", text, want)
		}
	})

	t.Run("service 注入拒绝逐字节（repr 用原始未 strip 串）", func(t *testing.T) {
		got := withExec(t, nil, nil)
		text, _ := callTool(t, logsHandler(), map[string]any{"host": "localhost", "service": "bad name"})
		want := `{"error":"invalid service name (rejected to prevent injection): 'bad name'"}`
		if text != want {
			t.Fatalf("got %s, want %s", text, want)
		}
		if len(*got) != 0 {
			t.Fatalf("executor 不应被调用: %v", *got)
		}
	})
}

func TestSinceMinutes(t *testing.T) {
	cases := []struct {
		since string
		want  int
	}{
		{"1 hour ago", 60},
		{"30 minutes ago", 30},
		{"3 days ago", 4320},
		{"2 hrs ago", 120},
		{"45 min ago", 45},
		{" 6 HOURS AGO ", 360},
		{"today", 1440},      // 不可解析形态回落 24h
		{"2025-01-01", 1440}, // 日期串回落 24h
		{"it's", 1440},       // 自由文本回落 24h
		{"", 1440},
		{"0 hours ago", 1440},     // 非正数回落
		{"99999 days ago", 43200}, // 30 天封顶
	}
	for _, c := range cases {
		if got := sinceMinutes(c.since); got != c.want {
			t.Errorf("sinceMinutes(%q) = %d, want %d", c.since, got, c.want)
		}
	}
}

// ---- get_processes----

func TestProcessesHandler(t *testing.T) {
	t.Run("默认 sort=cpu 无 filter", func(t *testing.T) {
		got := withExec(t, []string{"pl", "pu"}, nil)
		text, isErr := callTool(t, processesHandler(), map[string]any{"host": "localhost"})
		if isErr {
			t.Fatal("isError 应为 false")
		}
		if text != `{"process_list":"pl","procs_by_user":"pu"}` {
			t.Fatalf("got %s", text)
		}
		wantCmds := []string{
			"o=$(ps -eo pid,ppid,user,%cpu,%mem,rss,stat,start,cmd --sort=-%cpu 2>/dev/null); [ -n \"$o\" ] || o=$(ps -Ao pid,ppid,user,vsz,rss,stat,comm 2>/dev/null); [ -n \"$o\" ] || o=$(ps -o pid,ppid,user,vsz,rss,stat,comm 2>/dev/null); [ -n \"$o\" ] && printf '%s\\n' \"$o\" | head -21",
			"o=$(ps -eo user --no-headers 2>/dev/null | sort | uniq -c | sort -rn | head -10); [ -n \"$o\" ] || o=$(ps -Ao user 2>/dev/null | tail -n +2 | sort | uniq -c | sort -rn | head -10); [ -n \"$o\" ] || o=$(ps -o user 2>/dev/null | tail -n +2 | sort | uniq -c | sort -rn | head -10); [ -n \"$o\" ] && printf '%s\\n' \"$o\"",
		}
		if !reflect.DeepEqual(*got, wantCmds) {
			t.Fatalf("executor 收到 %v, want %v", *got, wantCmds)
		}
	})

	t.Run("sort 全键映射", func(t *testing.T) {
		for key, flag := range map[string]string{
			"cpu": "-%cpu", "mem": "-%mem", "rss": "-rss", "pid": "-pid", "start": "-start",
		} {
			got := withExec(t, []string{"pl", "pu"}, nil)
			if _, isErr := callTool(t, processesHandler(), map[string]any{"host": "localhost", "sort": key}); isErr {
				t.Fatalf("sort %s 应合法", key)
			}
			if !strings.Contains((*got)[0], "--sort="+flag+" ") {
				t.Fatalf("sort %s 未映射 %s: %v", key, flag, *got)
			}
		}
	})

	t.Run("sort strip+lower", func(t *testing.T) {
		got := withExec(t, []string{"pl", "pu"}, nil)
		if _, isErr := callTool(t, processesHandler(), map[string]any{"host": "localhost", "sort": " MEM "}); isErr {
			t.Fatal("MEM 应合法")
		}
		if !strings.Contains((*got)[0], "--sort=-%mem ") {
			t.Fatalf("sort 未归一: %v", *got)
		}
	})

	t.Run("非空 filter 插 grep -F -i（strip 后 shellQuote）", func(t *testing.T) {
		got := withExec(t, []string{"pl", "pu"}, nil)
		if _, isErr := callTool(t, processesHandler(),
			map[string]any{"host": "localhost", "filter": " nginx "}); isErr {
			t.Fatal("filter 应合法")
		}
		want := "o=$(ps -eo pid,ppid,user,%cpu,%mem,rss,stat,start,cmd --sort=-%cpu 2>/dev/null); [ -n \"$o\" ] || o=$(ps -Ao pid,ppid,user,vsz,rss,stat,comm 2>/dev/null); [ -n \"$o\" ] || o=$(ps -o pid,ppid,user,vsz,rss,stat,comm 2>/dev/null); printf '%s\\n' \"$o\" | grep -F -i nginx | head -21"
		if (*got)[0] != want {
			t.Fatalf("list_cmd = %s, want %s", (*got)[0], want)
		}
	})

	t.Run("filter 含空格/单引号走 shellQuote", func(t *testing.T) {
		got := withExec(t, []string{"pl", "pu"}, nil)
		if _, isErr := callTool(t, processesHandler(),
			map[string]any{"host": "localhost", "filter": "java jar"}); isErr {
			t.Fatal("filter 应合法")
		}
		if !strings.Contains((*got)[0], `grep -F -i 'java jar' |`) {
			t.Fatalf("filter 未引用: %v", *got)
		}
	})

	t.Run("纯空白 filter 不插 grep", func(t *testing.T) {
		got := withExec(t, []string{"pl", "pu"}, nil)
		if _, isErr := callTool(t, processesHandler(),
			map[string]any{"host": "localhost", "filter": "   "}); isErr {
			t.Fatal("空白 filter 应走无过滤分支")
		}
		if strings.Contains((*got)[0], "grep") {
			t.Fatalf("空白 filter 不应插 grep: %v", *got)
		}
	})

	t.Run("非法 sort 逐字节错误串", func(t *testing.T) {
		got := withExec(t, nil, nil)
		text, _ := callTool(t, processesHandler(), map[string]any{"host": "localhost", "sort": "nope"})
		want := `{"error":"invalid sort 'nope'; valid: ['cpu', 'mem', 'pid', 'rss', 'start']"}`
		if text != want {
			t.Fatalf("got %s, want %s", text, want)
		}
		if len(*got) != 0 {
			t.Fatalf("executor 不应被调用: %v", *got)
		}
	})
}

// ---- probe_host----
//
// 校验/探测分步注入：isLocalFn（既有钩子）+ probeReasonFn（探测原因槽位）；
// 校验分支走真 sshx.ValidateHost（0.0.0.0 恒定保留地址，无网络依赖）。

func withProbeReason(t *testing.T, reason string) *[]string {
	t.Helper()
	got := &[]string{}
	prev := probeReasonFn
	probeReasonFn = func(string) string {
		*got = append(*got, "probed")
		return reason
	}
	t.Cleanup(func() { probeReasonFn = prev })
	return got
}

func TestProbeHost(t *testing.T) {
	t.Run("空 host → reason=host 为空，无 host 键", func(t *testing.T) {
		got := withExec(t, nil, nil)
		pr := withProbeReason(t, "never")
		text, isErr := callTool(t, probeHandler(), map[string]any{"host": ""})
		if isErr {
			t.Fatal("probe_host 业务返回恒 isError=false")
		}
		want := `{"local":false,"reachable":false,"reason":"host 为空"}`
		if text != want {
			t.Fatalf("got %s, want %s", text, want)
		}
		if len(*got) != 0 || len(*pr) != 0 {
			t.Fatalf("空 host 不应触达 executor/探测: %v %v", *got, *pr)
		}
	})

	t.Run("本机 → local+reachable，无 reason 键", func(t *testing.T) {
		prev := isLocalFn
		isLocalFn = func(string) bool { return true }
		t.Cleanup(func() { isLocalFn = prev })
		got := withExec(t, nil, nil)
		pr := withProbeReason(t, "never")
		text, _ := callTool(t, probeHandler(), map[string]any{"host": " MyHost "})
		want := `{"local":true,"reachable":true,"host":"MyHost"}`
		if text != want {
			t.Fatalf("got %s, want %s", text, want)
		}
		if len(*pr) != 0 {
			t.Fatal("本机分支不应触发 TCP 探测")
		}
		_ = got
	})

	t.Run("校验失败 → reason 在 host 前，不探测", func(t *testing.T) {
		got := withExec(t, nil, nil)
		pr := withProbeReason(t, "never")
		text, _ := callTool(t, probeHandler(), map[string]any{"host": "0.0.0.0"})
		want := `{"local":false,"reachable":false,"reason":"host 0.0.0.0 为保留/广播/链路本地地址","host":"0.0.0.0"}`
		if text != want {
			t.Fatalf("got %s, want %s", text, want)
		}
		if len(*pr) != 0 {
			t.Fatal("校验失败不应触发 TCP 探测")
		}
		_ = got
	})

	t.Run("TCP 不可达 → reachable=false + reason 在 host 后", func(t *testing.T) {
		prev := isLocalFn
		isLocalFn = func(string) bool { return false }
		t.Cleanup(func() { isLocalFn = prev })
		pr := withProbeReason(t, "host 1.2.3.4 不可达: SSH 端口 22 连接失败 (boom)")
		text, _ := callTool(t, probeHandler(), map[string]any{"host": "1.2.3.4"})
		want := `{"local":false,"reachable":false,"host":"1.2.3.4","reason":"host 1.2.3.4 不可达: SSH 端口 22 连接失败 (boom)"}`
		if text != want {
			t.Fatalf("got %s, want %s", text, want)
		}
		if len(*pr) != 1 {
			t.Fatalf("探测应恰触发一次: %v", *pr)
		}
	})

	t.Run("TCP 可达 → reachable=true 无 reason 键", func(t *testing.T) {
		prev := isLocalFn
		isLocalFn = func(string) bool { return false }
		t.Cleanup(func() { isLocalFn = prev })
		withProbeReason(t, "")
		text, _ := callTool(t, probeHandler(), map[string]any{"host": "1.2.3.4"})
		want := `{"local":false,"reachable":true,"host":"1.2.3.4"}`
		if text != want {
			t.Fatalf("got %s, want %s", text, want)
		}
	})
}

// ---- get_dir_usage（Go 侧新增工具）：path 绝对路径校验、shellQuote、du 单层排行命令 ----

func TestDirUsageHandler(t *testing.T) {
	t.Run("默认根路径", func(t *testing.T) {
		got := withExec(t, []string{"du", "/data 100%"}, nil)
		text, isErr := callTool(t, dirUsageHandler(), map[string]any{"host": "localhost"})
		if isErr {
			t.Fatal("isError 应为 false")
		}
		// mounts_high_usage 是 2026-10-20 新增维度：du -x 不跨文件系统，独立
		// 挂载的 /data 不进目录排行——没有这个维度，「/data 100% 却查无此目录」
		// 就成了采集漏报的假象。
		if text != `{"dir_usage":"du","mounts_high_usage":"/data 100%"}` {
			t.Fatalf("got %s", text)
		}
		want := "timeout 25 du -x -d 1 -k / 2>/dev/null | sort -rn | head -21"
		if (*got)[0] != want {
			t.Fatalf("cmd = %s, want %s", (*got)[0], want)
		}
	})

	t.Run("自定义路径原样（安全字符不引）", func(t *testing.T) {
		got := withExec(t, []string{"du", "m"}, nil)
		if _, isErr := callTool(t, dirUsageHandler(), map[string]any{"host": "localhost", "path": "/var/log"}); isErr {
			t.Fatal("path 应合法")
		}
		if !strings.Contains((*got)[0], "du -x -d 1 -k /var/log 2>/dev/null") {
			t.Fatalf("path 未进命令: %v", *got)
		}
	})

	t.Run("危险字符走 shellQuote", func(t *testing.T) {
		got := withExec(t, []string{"du", "m"}, nil)
		if _, isErr := callTool(t, dirUsageHandler(), map[string]any{"host": "localhost", "path": "/a;rm -rf"}); isErr {
			t.Fatal("path 校验应放行给 shellQuote 兜底")
		}
		if !strings.Contains((*got)[0], `du -x -d 1 -k '/a;rm -rf'`) {
			t.Fatalf("危险 path 未引用: %v", *got)
		}
	})

	t.Run("相对路径拒绝", func(t *testing.T) {
		withExec(t, nil, nil)
		text, _ := callTool(t, dirUsageHandler(), map[string]any{"host": "localhost", "path": "var/log"})
		if !strings.Contains(text, "绝对路径") {
			t.Fatalf("相对路径应拒绝: %s", text)
		}
	})
}
