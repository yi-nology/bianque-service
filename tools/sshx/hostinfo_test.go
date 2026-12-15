package sshx

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"
	"time"
)

// withAliases 注入本机别名集（用例不依赖真实 hostname，测试可移植）。
func withAliases(t *testing.T, names []string) {
	t.Helper()
	orig := selfAliasesFn
	selfAliasesFn = func() []string { return names }
	t.Cleanup(func() { selfAliasesFn = orig })
}

// withLookup 注入 ValidateHost 的 DNS 解析入口（隔离真实 DNS：代理/fake-ip
// 环境会把任意未知名解析成假地址）。
func withLookup(t *testing.T, fn func(string) ([]net.IPAddr, error)) {
	t.Helper()
	orig := lookupIPFn
	lookupIPFn = fn
	t.Cleanup(func() { lookupIPFn = orig })
}

// withHook 注入 ssh_config 别名回退钩子（本任务默认空实现，Task 7 填充）。
func withHook(t *testing.T, fn func(host string) string) {
	t.Helper()
	orig := configHostname
	configHostname = fn
	t.Cleanup(func() { configHostname = orig })
}

// withProbe 注入 CheckHost 的探测入口，隔离真实网络。
func withProbe(t *testing.T, fn func(host string, port int, timeout float64) error) {
	t.Helper()
	orig := probeFn
	probeFn = fn
	t.Cleanup(func() { probeFn = orig })
}

func withHostname(t *testing.T, hostname, fqdn string) {
	t.Helper()
	origHost, origFqdn := hostnameFn, fqdnFn
	hostnameFn = func() string { return hostname }
	fqdnFn = func() string { return fqdn }
	t.Cleanup(func() { hostnameFn, fqdnFn = origHost, origFqdn })
}

// 及 ::ffff:127.0.0.1 展开形态（Go net.ParseIP 对该形态 IsLoopback()=true，
// 已在真实环境验证）；别名命中走注入集（Kylin 坑：不做 IP 推断）。
func TestIsLocal(t *testing.T) {
	withAliases(t, []string{"myhost", "myhost.example.com", "localhost"})
	tests := []struct {
		name string
		host string
		want bool
	}{
		{"回环 v4", "127.0.0.1", true},
		{"回环 127/8 非首地址", "127.7.8.9", true},
		{"回环 v6", "::1", true},
		{"v4 映射回环展开形态", "::ffff:127.0.0.1", true},
		{"localhost 大写归一", "LOCALHOST", true},
		{"localhost 小写", "localhost", true},
		{"空白归一 + 大小写归一", "  LocalHost  ", true},
		{"本机短名命中别名集", "MyHost", true},
		{"本机 FQDN 命中别名集", "MyHost.Example.COM", true},
		{"空串", "", false},
		{"纯空白", "   ", false},
		{"未指定地址非回环", "0.0.0.0", false},
		{"链路本地非回环", "169.254.1.1", false},
		{"公网 IP 非本机", "8.8.8.8", false},
		{"未命中别名集", "other-host", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsLocal(tt.host); got != tt.want {
				t.Fatalf("IsLocal(%q) = %v, want %v", tt.host, got, tt.want)
			}
		})
	}
}

// 真实接线冒烟：默认 selfAliasesFn 必含真实 hostname（DNS 失败也不影响——
// 别名集里恒有 hostname 名字本身）。
func TestIsLocalRealHostname(t *testing.T) {
	hn, err := os.Hostname()
	if err != nil || hn == "" {
		t.Skip("本机 hostname 不可用")
	}
	if !IsLocal(hn) {
		t.Fatalf("IsLocal(hostname=%q) = false, want true", hn)
	}
	if IsLocal("") {
		t.Fatal(`IsLocal("") = true, want false`)
	}
}

// 恒含 localhost；Go 侧追加升序输出保证确定性。
func TestSelfAliases(t *testing.T) {
	t.Run("hostname 与 fqdn 归一进集", func(t *testing.T) {
		withHostname(t, "Web01", "Web01.Example.COM")
		got := SelfAliases()
		want := []string{"localhost", "web01", "web01.example.com"}
		if !slices.Equal(got, want) {
			t.Fatalf("SelfAliases() = %v, want %v", got, want)
		}
	})
	t.Run("空名剔除", func(t *testing.T) {
		withHostname(t, "", "")
		got := SelfAliases()
		want := []string{"localhost"}
		if !slices.Equal(got, want) {
			t.Fatalf("SelfAliases() = %v, want %v", got, want)
		}
	})
	t.Run("重复去重", func(t *testing.T) {
		withHostname(t, "same", "same")
		got := SelfAliases()
		want := []string{"localhost", "same"}
		if !slices.Equal(got, want) {
			t.Fatalf("SelfAliases() = %v, want %v", got, want)
		}
	})
}

// 回环/私网/公网 IP 不拒（本机判定归 is_local）。
func TestValidateHost(t *testing.T) {
	reserved := func(h string) string { return "host " + h + " 为保留/广播/链路本地地址" }
	tests := []struct {
		name    string
		host    string
		wantErr string
	}{
		{"空串", "", "host 为空"},
		{"纯空白 strip 后为空", "   ", "host 为空"},
		{"未指定地址", "0.0.0.0", reserved("0.0.0.0")},
		{"受限广播地址", "255.255.255.255", reserved("255.255.255.255")},
		{"v4 链路本地", "169.254.1.1", reserved("169.254.1.1")},
		{"v6 链路本地 fe80::/10", "fe80::1", reserved("fe80::1")},
		{"v6 链路本地上界 febf", "febf::1", reserved("febf::1")},
		{"非法 IP 走解析路径仍失败", "999.1.1.1", "host 999.1.1.1 无法解析且无 ssh_config 别名"},
		{"公网 IP 通过", "8.8.8.8", ""},
		{"回环 IP 通过（不拒，本机判定归 IsLocal）", "127.0.0.1", ""},
		{"回环 v6 通过", "::1", ""},
		{"v4 映射回环通过", "::ffff:127.0.0.1", ""},
		{"私网通过", "10.0.0.5", ""},
		{"私网 192.168 通过", "192.168.1.1", ""},
		{"站点本地 fec0 非 fe80::/10 通过", "fec0::1", ""},
		{"前后空白 strip", "  8.8.8.8  ", ""},
		{"可解析主机名通过", "localhost", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateHost(tt.host)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("ValidateHost(%q) = %v, want nil", tt.host, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("ValidateHost(%q) = nil, want %q", tt.host, tt.wantErr)
			}
			if err.Error() != tt.wantErr {
				t.Fatalf("ValidateHost(%q).Error() = %q, want %q", tt.host, err.Error(), tt.wantErr)
			}
		})
	}
}

// ssh_config 别名回退钩子接线：主解析失败才回退；
// 回退名可解析则通过；回退名仍不可解析则错误串仍用原始 host。
func TestValidateHostConfigHook(t *testing.T) {
	t.Run("回退名可解析 → 通过", func(t *testing.T) {
		withLookup(t, func(host string) ([]net.IPAddr, error) {
			if host == "myalias" {
				return nil, &net.DNSError{Err: "no such host", Name: host}
			}
			return net.DefaultResolver.LookupIPAddr(context.Background(), host)
		})
		withHook(t, func(host string) string {
			if host == "myalias" {
				return "127.0.0.1"
			}
			return ""
		})
		if err := ValidateHost("myalias"); err != nil {
			t.Fatalf("ValidateHost(myalias) = %v, want nil", err)
		}
	})
	t.Run("回退名仍不可解析 → 错误串用原始 host", func(t *testing.T) {
		withLookup(t, func(host string) ([]net.IPAddr, error) {
			return nil, &net.DNSError{Err: "no such host", Name: host}
		})
		withHook(t, func(host string) string { return "999.1.1.1" })
		err := ValidateHost("myalias")
		if err == nil {
			t.Fatal("ValidateHost(myalias) = nil, want error")
		}
		want := "host myalias 无法解析且无 ssh_config 别名"
		if err.Error() != want {
			t.Fatalf("got %q, want %q", err.Error(), want)
		}
	})
	t.Run("IP 主解析成功不触发钩子", func(t *testing.T) {
		calls := 0
		withHook(t, func(host string) string { calls++; return "" })
		if err := ValidateHost("8.8.8.8"); err != nil {
			t.Fatalf("ValidateHost(8.8.8.8) = %v, want nil", err)
		}
		if calls != 0 {
			t.Fatalf("钩子被调用 %d 次, want 0", calls)
		}
	})
}

// 显式钉死：解析失败回退 5.0）。
func TestProbeTimeout(t *testing.T) {
	tests := []struct {
		name  string
		value string
		unset bool
		want  float64
	}{
		{"未设置 → 默认", "", true, 5.0},
		{"整数秒", "10", false, 10},
		{"小数秒", "2.5", false, 2.5},
		{"非法值回退", "abc", false, 5.0},
		{"空串回退", "", false, 5.0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.unset {
				orig, had := os.LookupEnv("AIOPS_PROBE_TIMEOUT")
				if err := os.Unsetenv("AIOPS_PROBE_TIMEOUT"); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					if had {
						_ = os.Setenv("AIOPS_PROBE_TIMEOUT", orig)
					}
				})
			} else {
				t.Setenv("AIOPS_PROBE_TIMEOUT", tt.value)
			}
			if got := ProbeTimeout(); got != tt.want {
				t.Fatalf("ProbeTimeout() = %v, want %v", got, tt.want)
			}
		})
	}
}

// 返回底层拨号错误（OSError 等价），业务包装串由 CheckHost 负责。
func TestProbeTCP(t *testing.T) {
	t.Run("本机监听端口可达 → nil", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = ln.Close() }()
		port := ln.Addr().(*net.TCPAddr).Port
		if err := ProbeTCP("127.0.0.1", port, 2); err != nil {
			t.Fatalf("ProbeTCP = %v, want nil", err)
		}
	})
	t.Run("host 前后空白 strip", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = ln.Close() }()
		port := ln.Addr().(*net.TCPAddr).Port
		if err := ProbeTCP(" 127.0.0.1 ", port, 2); err != nil {
			t.Fatalf("ProbeTCP = %v, want nil", err)
		}
	})
	t.Run("IPv6 裸地址 JoinHostPort 加方括号", func(t *testing.T) {
		ln, err := net.Listen("tcp6", "[::1]:0")
		if err != nil {
			t.Skip("本机不支持 tcp6 监听:", err)
		}
		defer func() { _ = ln.Close() }()
		port := ln.Addr().(*net.TCPAddr).Port
		if err := ProbeTCP("::1", port, 2); err != nil {
			t.Fatalf("ProbeTCP(::1) = %v, want nil", err)
		}
	})
	t.Run("关闭端口 → 拒绝错误（非业务包装串）", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		port := ln.Addr().(*net.TCPAddr).Port
		_ = ln.Close() // 释放端口 → 连接拒绝
		err = ProbeTCP("127.0.0.1", port, 2)
		if err == nil {
			t.Fatal("ProbeTCP 已关闭端口 = nil, want error")
		}
		if regexp.MustCompile(`不可达`).MatchString(err.Error()) {
			t.Fatalf("ProbeTCP 应返回底层错误，不得带业务包装: %v", err)
		}
	})
}

// TestProbeReason probe_host 工具的「探测原因」步（Task 12 导出包装；CheckHost
// 内部同源复用）："" = 可达；非空 = 与 CheckHost 包装串逐字节一致。
func TestProbeReason(t *testing.T) {
	t.Run("可达 → 空串", func(t *testing.T) {
		calls := 0
		withProbe(t, func(h string, port int, _ float64) error {
			calls++
			if h != "1.2.3.4" || port != 22 {
				t.Fatalf("probe(%s, %d), want (1.2.3.4, 22)", h, port)
			}
			return nil
		})
		if got := ProbeReason("1.2.3.4"); got != "" {
			t.Fatalf("ProbeReason = %q, want 空串", got)
		}
		if calls != 1 {
			t.Fatalf("探测被调用 %d 次, want 1", calls)
		}
	})
	t.Run("不可达 → 业务包装串（与 CheckHost 同源）", func(t *testing.T) {
		withProbe(t, func(string, int, float64) error { return errors.New("boom") })
		want := "host 1.2.3.4 不可达: SSH 端口 22 连接失败 (boom)"
		if got := ProbeReason("1.2.3.4"); got != want {
			t.Fatalf("ProbeReason = %q, want %q", got, want)
		}
		// CheckHost 与 ProbeReason 共用同一包装（单源不漂移）
		err := CheckHost("1.2.3.4")
		if err == nil || err.Error() != want {
			t.Fatalf("CheckHost = %v, want %q", err, want)
		}
	})
	t.Run("host strip 后进探测与包装串", func(t *testing.T) {
		var gotHost string
		withProbe(t, func(h string, _ int, _ float64) error { gotHost = h; return errors.New("x") })
		_ = ProbeReason(" 1.2.3.4 ")
		if gotHost != "1.2.3.4" {
			t.Fatalf("探测 host = %q, want strip 后 1.2.3.4", gotHost)
		}
	})
	t.Run("ssh_config HostName/Port 覆盖进探测与包装串", func(t *testing.T) {
		dir := t.TempDir()
		conf := filepath.Join(dir, "lab.conf")
		if err := os.WriteFile(conf, []byte("Host lab-alias\n  HostName 127.0.0.1\n  Port 2223\n"), 0600); err != nil {
			t.Fatal(err)
		}
		withConfigDir(t, dir)
		var gotHost string
		var gotPort int
		withProbe(t, func(h string, p int, _ float64) error {
			gotHost, gotPort = h, p
			return errors.New("refused")
		})
		want := "host 127.0.0.1 不可达: SSH 端口 2223 连接失败 (refused)"
		if got := ProbeReason("lab-alias"); got != want {
			t.Fatalf("ProbeReason = %q, want %q", got, want)
		}
		if gotHost != "127.0.0.1" || gotPort != 2223 {
			t.Fatalf("探测参数 = (%s, %d), want (127.0.0.1, 2223)", gotHost, gotPort)
		}
	})
}

// IsLocal 跳过探测 → ProbeTCP(22, ProbeTimeout) → 包装业务错误串。
func TestCheckHost(t *testing.T) {
	t.Run("空串透传校验错误", func(t *testing.T) {
		withProbe(t, func(string, int, float64) error { t.Fatal("不应探测"); return nil })
		err := CheckHost("")
		if err == nil || err.Error() != "host 为空" {
			t.Fatalf("CheckHost(\"\") = %v, want %q", err, "host 为空")
		}
	})
	t.Run("保留地址透传校验错误", func(t *testing.T) {
		withProbe(t, func(string, int, float64) error { t.Fatal("不应探测"); return nil })
		err := CheckHost("0.0.0.0")
		want := "host 0.0.0.0 为保留/广播/链路本地地址"
		if err == nil || err.Error() != want {
			t.Fatalf("CheckHost(0.0.0.0) = %v, want %q", err, want)
		}
	})
	t.Run("本地 host 跳过探测（无需 22 端口）", func(t *testing.T) {
		calls := 0
		withProbe(t, func(string, int, float64) error { calls++; return nil })
		if err := CheckHost("127.0.0.1"); err != nil {
			t.Fatalf("CheckHost(127.0.0.1) = %v, want nil", err)
		}
		if calls != 0 {
			t.Fatalf("探测被调用 %d 次, want 0", calls)
		}
	})
	t.Run("远程不可达 → 业务错误串逐字节", func(t *testing.T) {
		withAliases(t, []string{"localhost"})
		withProbe(t, func(host string, port int, timeout float64) error {
			return errors.New("dial boom")
		})
		err := CheckHost("1.2.3.4")
		want := "host 1.2.3.4 不可达: SSH 端口 22 连接失败 (dial boom)"
		if err == nil || err.Error() != want {
			t.Fatalf("CheckHost(1.2.3.4) = %v, want %q", err, want)
		}
	})
	t.Run("远程可达 → nil，且以 22 端口与 ProbeTimeout 探测", func(t *testing.T) {
		withAliases(t, []string{"localhost"})
		t.Setenv("AIOPS_PROBE_TIMEOUT", "2.5")
		var gotHost string
		var gotPort int
		var gotTimeout float64
		withProbe(t, func(host string, port int, timeout float64) error {
			gotHost, gotPort, gotTimeout = host, port, timeout
			return nil
		})
		if err := CheckHost("1.2.3.4"); err != nil {
			t.Fatalf("CheckHost(1.2.3.4) = %v, want nil", err)
		}
		if gotHost != "1.2.3.4" || gotPort != 22 || gotTimeout != 2.5 {
			t.Fatalf("探测参数 = (%q, %d, %v), want (1.2.3.4, 22, 2.5)", gotHost, gotPort, gotTimeout)
		}
	})
	t.Run("真实公网 8.8.8.8:22 探测失败 → 包装错误串形态", func(t *testing.T) {
		t.Setenv("AIOPS_PROBE_TIMEOUT", "1")
		err := CheckHost("8.8.8.8")
		if err == nil {
			// 透明代理/出口网关型网络会把任意 IP:22 拨通（沙箱实测如此），
			// 此时"probe 失败"前提不成立：独立复测确认后跳过，不误报回归；
			// 包装错误串由上方注入 probeFn 的用例逐字节钉死。
			if conn, derr := net.DialTimeout("tcp", "8.8.8.8:22", 2*time.Second); derr == nil {
				_ = conn.Close()
				t.Skip("本网络 8.8.8.8:22 可直连（透明代理出口），无法构造不可达前提")
			}
			t.Fatal("CheckHost(8.8.8.8) = nil 且 8.8.8.8:22 实际不可达, want 不可达错误")
		}
		re := regexp.MustCompile(`^host 8\.8\.8\.8 不可达: SSH 端口 22 连接失败 \(.+\)$`)
		if !re.MatchString(err.Error()) {
			t.Fatalf("错误串形态不符: %q", err.Error())
		}
	})
}
