package parsers

import (
	"reflect"
	"testing"
)

// TestSplitAddrPort rpartition 冒号语义（按最后一个冒号切分；无冒号原值返回）。
func TestSplitAddrPort(t *testing.T) {
	cases := []struct {
		in   string
		host string
		port string
	}{
		{"1.2.3.4:22", "1.2.3.4", "22"},
		{"[::1]:443", "[::1]", "443"}, // IPv6 方括号形式：rpartition 取最后冒号
		{"*:*", "*", "*"},
		{"noport", "noport", ""}, // 无冒号：原值 + 空 port
		{":80", "", "80"},        // host 为空
		{"::1", ":", "1"},        // 裸 IPv6（Python 实跑一致，保持原样）
		{"0.0.0.0:*", "0.0.0.0", "*"},
	}
	for _, c := range cases {
		host, port := SplitAddrPort(c.in)
		if host != c.host || port != c.port {
			t.Fatalf("SplitAddrPort(%q) = (%q, %q), want (%q, %q)", c.in, host, port, c.host, c.port)
		}
	}
}

// TestParseSSLine 单行 ss 解析（IPv6 地址经 SplitAddrPort、process 余列合并、
// 负例 nil）。
func TestParseSSLine(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want *SocketConn
	}{
		{"tcp + process", `tcp   ESTAB    0    0    192.168.1.5:22    10.0.0.3:51022    users:("sshd",pid=999,fd=3)`,
			&SocketConn{Netid: "tcp", State: "ESTAB", RecvQ: 0, SendQ: 0, LocalAddress: "192.168.1.5", LocalPort: "22", PeerAddress: "10.0.0.3", PeerPort: "51022", Process: `users:("sshd",pid=999,fd=3)`}},
		{"udp 无连接 *:*", "udp   UNCONN   0    0    0.0.0.0:68    *:*",
			&SocketConn{Netid: "udp", State: "UNCONN", RecvQ: 0, SendQ: 0, LocalAddress: "0.0.0.0", LocalPort: "68", PeerAddress: "*", PeerPort: "*", Process: ""}},
		{"IPv6 监听 [::]", "tcp   LISTEN   0    128   [::]:22   [::]:*",
			&SocketConn{Netid: "tcp", State: "LISTEN", RecvQ: 0, SendQ: 128, LocalAddress: "[::]", LocalPort: "22", PeerAddress: "[::]", PeerPort: "*", Process: ""}},
		{"process 余列含空格合并", "tcp ESTAB 0 0 a:1 b:2 extra process words here",
			&SocketConn{Netid: "tcp", State: "ESTAB", RecvQ: 0, SendQ: 0, LocalAddress: "a", LocalPort: "1", PeerAddress: "b", PeerPort: "2", Process: "extra process words here"}},
		{"不可解析", "short line", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := ParseSSLine(c.in)
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("ParseSSLine(%q) = %+v, want %+v", c.in, got, c.want)
			}
		})
	}
}

// TestParseSS 表头/空行/不可解析行跳过。
func TestParseSS(t *testing.T) {
	t.Run("表头与空行跳过、IPv6 行解析", func(t *testing.T) {
		in := "Netid State Recv-Q Send-Q Local-Address:Port Peer-Address:Port Process\n" +
			"tcp   ESTAB    0    0    1.2.3.4:22    5.6.7.8:9999\n\n" +
			"udp   UNCONN   0    0    [::1]:546   [::]:*\n"
		want := []SocketConn{
			{Netid: "tcp", State: "ESTAB", RecvQ: 0, SendQ: 0, LocalAddress: "1.2.3.4", LocalPort: "22", PeerAddress: "5.6.7.8", PeerPort: "9999", Process: ""},
			{Netid: "udp", State: "UNCONN", RecvQ: 0, SendQ: 0, LocalAddress: "[::1]", LocalPort: "546", PeerAddress: "[::]", PeerPort: "*", Process: ""},
		}
		got := ParseSS(in)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("ParseSS = %+v, want %+v", got, want)
		}
	})
	t.Run("前导空白 Netid 行不豁免（startswith 判定在原始行）且不可解析 → 跳过", func(t *testing.T) {
		if got := ParseSS(" Netid State\n"); len(got) != 0 {
			t.Fatalf("ParseSS = %+v, want 空", got)
		}
	})
	t.Run("空输出 → 空列表", func(t *testing.T) {
		if got := ParseSS(""); len(got) != 0 {
			t.Fatalf("ParseSS = %+v, want 空", got)
		}
	})
}

// TestParseIPBrAddr 不足 2 列跳过、addresses 允许空列表。
func TestParseIPBrAddr(t *testing.T) {
	t.Run("多行含空 addresses", func(t *testing.T) {
		in := "lo UNKNOWN 127.0.0.1/8 ::1/128\neth0 UP 192.168.1.5/24\ndocker0 DOWN\n"
		want := []IPAddressRow{
			{Interface: "lo", State: "UNKNOWN", Addresses: []string{"127.0.0.1/8", "::1/128"}},
			{Interface: "eth0", State: "UP", Addresses: []string{"192.168.1.5/24"}},
			{Interface: "docker0", State: "DOWN", Addresses: []string{}},
		}
		got := ParseIPBrAddr(in)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("ParseIPBrAddr = %+v, want %+v", got, want)
		}
	})
	t.Run("单列行跳过", func(t *testing.T) {
		if got := ParseIPBrAddr("onefield\n"); len(got) != 0 {
			t.Fatalf("ParseIPBrAddr = %+v, want 空", got)
		}
	})
	t.Run("空输出 → 空列表", func(t *testing.T) {
		if got := ParseIPBrAddr(""); len(got) != 0 {
			t.Fatalf("ParseIPBrAddr = %+v, want 空", got)
		}
	})
}
