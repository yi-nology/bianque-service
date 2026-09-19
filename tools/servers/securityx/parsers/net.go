package parsers

import (
	"regexp"
	"strings"
)

// ssRe 正则原文（_parsers.py:69-72）。RE2 兼容；`$` 的尾随换行差异同
// journalRe 注（ParseSS 链路按行切分，不可达）。
var ssRe = regexp.MustCompile(
	`^(?P<netid>\S+)\s+(?P<state>\S+)\s+(?P<recvq>\d+)\s+(?P<sendq>\d+)\s+` +
		`(?P<local>\S+)\s+(?P<peer>\S+)(?:\s+(?P<proc>.*))?$`)

// ssRe 捕获组下标（netid=1 state=2 recvq=3 sendq=4 local=5 peer=6 proc=7）。
const (
	ssNetid = 1
	ssState = 2
	ssRecvq = 3
	ssSendq = 4
	ssLocal = 5
	ssPeer  = 6
	ssProc  = 7
)

// SplitAddrPort "host:port" → (host, port)（_split_addr_port，_parsers.py:
// 75-80）：rpartition 冒号——按最后一个冒号切分，host 允许为空；无冒号原值
// 返回、port 为 ""。IPv6 形如 [::1]:22 → ("[::1]", "22")；裸 ::1 → (":", "1")
// （Python 实跑一致，保持原样）。
func SplitAddrPort(token string) (string, string) {
	if i := strings.LastIndex(token, ":"); i >= 0 {
		return token[:i], token[i+1:]
	}
	return token, ""
}

// SocketConn 单行 ss 输出解析结果（_parse_ss_line dict，键序即字段序）。
// RecvQ/SendQ 为 Python int()；地址/端口/进程字段保持字符串。
type SocketConn struct {
	Netid        string `json:"netid"`
	State        string `json:"state"`
	RecvQ        int    `json:"recv_q"`
	SendQ        int    `json:"send_q"`
	LocalAddress string `json:"local_address"`
	LocalPort    string `json:"local_port"`
	PeerAddress  string `json:"peer_address"`
	PeerPort     string `json:"peer_port"`
	Process      string `json:"process"`
}

// ParseSSLine 单行 ss 输出解析（_parsers.py:83-100）；无法解析返回 nil
// （Python None）。
func ParseSSLine(line string) *SocketConn {
	m := ssRe.FindStringSubmatch(line)
	if m == nil {
		return nil
	}
	localAddr, localPort := SplitAddrPort(m[ssLocal])
	peerAddr, peerPort := SplitAddrPort(m[ssPeer])
	// Python (m.group("proc") or "").strip()：组未参与（None）与空串殊途同归。
	process := strings.TrimSpace(m[ssProc])
	return &SocketConn{
		Netid:        m[ssNetid],
		State:        m[ssState],
		RecvQ:        groupInt(m[ssRecvq]),
		SendQ:        groupInt(m[ssSendq]),
		LocalAddress: localAddr,
		LocalPort:    localPort,
		PeerAddress:  peerAddr,
		PeerPort:     peerPort,
		Process:      process,
	}
}

// ParseSS ss 全量输出 → socket 列表（_parsers.py:103-112）：空行与 "Netid"
// 表头跳过（startswith 判定在原始行——前导空白行不豁免，但该行同样不匹配
// ^ 锚、结果一致）；不可解析行静默跳过。
func ParseSS(output string) []SocketConn {
	entries := []SocketConn{}
	for _, line := range splitLines(output) {
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "Netid") {
			continue
		}
		if c := ParseSSLine(line); c != nil {
			entries = append(entries, *c)
		}
	}
	return entries
}

// IPAddressRow ip -br addr 单行（interface/state/addresses 键序 = Python
// dict 构造序）。
type IPAddressRow struct {
	Interface string   `json:"interface"`
	State     string   `json:"state"`
	Addresses []string `json:"addresses"`
}

// ParseIPBrAddr “ip -br addr“ 输出（_parsers.py:115-129）：不足 2 列的行
// 跳过；addresses 可为空列表（JSON []）。
func ParseIPBrAddr(output string) []IPAddressRow {
	rows := []IPAddressRow{}
	for _, line := range splitLines(output) {
		parts := strings.Fields(line)
		if len(parts) < 2 {
			continue
		}
		rows = append(rows, IPAddressRow{Interface: parts[0], State: parts[1], Addresses: parts[2:]})
	}
	return rows
}
