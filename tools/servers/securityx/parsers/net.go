package parsers

import (
	"regexp"
	"strconv"
	"strings"
)

// ssRe 正则原文。RE2 兼容；`$` 的尾随换行差异同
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

// SplitAddrPort "host:port" → (host, port)：rpartition 冒号——按最后一个冒号切分，host 允许为空；无冒号原值
// 返回、port 为 ""。IPv6 形如 [::1]:22 → ("[::1]", "22")；裸 ::1 → (":", "1")
// 。
func SplitAddrPort(token string) (string, string) {
	if before, after, ok := strings.CutLast(token, ":"); ok {
		return before, after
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

// ParseSSLine 单行 ss 输出解析；无法解析返回 nil
// 。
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

// ParseSS ss 全量输出 → socket 列表：空行与 "Netid"
// 表头跳过（startswith 判定在原始行——前导空白行不豁免，但该行同样不匹配
// ^ 锚、结果一致）；不可解析行静默跳过。
func ParseSS(output string) []SocketConn {
	entries := []SocketConn{}
	for _, line := range SplitLines(output) {
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "Netid") {
			continue
		}
		if c := ParseSSLine(line); c != nil {
			entries = append(entries, *c)
		}
	}
	return entries
}

// IPAddressRow ip -br addr 单行。
type IPAddressRow struct {
	Interface string   `json:"interface"`
	State     string   `json:"state"`
	Addresses []string `json:"addresses"`
}

// ParseIPBrAddr “ip -br addr“ 输出：不足 2 列的行
// 跳过；addresses 可为空列表（JSON []）。
func ParseIPBrAddr(output string) []IPAddressRow {
	rows := []IPAddressRow{}
	for _, line := range SplitLines(output) {
		parts := strings.Fields(line)
		if len(parts) < 2 {
			continue
		}
		rows = append(rows, IPAddressRow{Interface: parts[0], State: parts[1], Addresses: parts[2:]})
	}
	return rows
}

// ipAddrRe `ip addr` 接口头行：`2: eth0: <...> ... state UP`——BusyBox 无 -br
// 短格式时的降级解析对象。state 缺省 UNKNOWN（loopback 等无 state 字样）。
var ipAddrRe = regexp.MustCompile(`^\d+:\s+(\S+):.*\bstate\s+(\S+)`)

// ParseIPAddr `ip addr` 全格式输出 → 接口行（ParseIPBrAddr 同形）：
// `N: <iface>: ... state <STATE>` 头行开新接口（头行无 state 词 → UNKNOWN），
// 其后缩进的 `inet `/`inet6 ` 行把地址 token（fields[1]）归入当前接口；
// 头行前的内容与无法解析的行静默跳过。无地址的接口 addresses=[]。
func ParseIPAddr(output string) []IPAddressRow {
	rows := []IPAddressRow{}
	cur := -1
	for _, line := range SplitLines(output) {
		if m := ipAddrRe.FindStringSubmatch(line); m != nil {
			rows = append(rows, IPAddressRow{Interface: m[1], State: m[2], Addresses: []string{}})
			cur = len(rows) - 1
			continue
		}
		if cur < 0 {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) >= 2 && (fields[0] == "inet" || fields[0] == "inet6") {
			rows[cur].Addresses = append(rows[cur].Addresses, fields[1])
		}
	}
	return rows
}

// netstatStates netstat 行的状态词判定集：剩余列首词命中即 State，否则并入
// Process（udp 监听行无 State 列——`udp 0 0 a:p b:* 567/dhclient`）。
var netstatStates = map[string]bool{
	"LISTEN": true, "ESTABLISHED": true, "SYN_SENT": true, "SYN_RECV": true,
	"FIN_WAIT1": true, "FIN_WAIT2": true, "TIME_WAIT": true, "CLOSED": true,
	"CLOSE_WAIT": true, "LAST_ACK": true, "CLOSING": true, "UNKNOWN": true,
}

// ParseNetstat BusyBox `netstat -tulnp|-tnp|-unp` 输出 → socket 列表（SocketConn
// 同形，ss 降级解析）：`Proto Recv-Q Send-Q Local Foreign [State] [PID/Program]`
// 五列起；State 列 udp 行常缺省（剩余单列按 PID/Program 处理）；表头
// （Proto/Active 开头）与不可解析行静默跳过。进程列多空格连接。
func ParseNetstat(output string) []SocketConn {
	entries := []SocketConn{}
	for _, line := range SplitLines(output) {
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}
		switch {
		case strings.HasPrefix(line, "Active"), strings.HasPrefix(line, "Proto"),
			fields[0] == "unix":
			continue
		}
		recvQ, errQ1 := strconv.Atoi(fields[1])
		sendQ, errQ2 := strconv.Atoi(fields[2])
		if errQ1 != nil || errQ2 != nil {
			continue
		}
		localAddr, localPort := SplitAddrPort(fields[3])
		peerAddr, peerPort := SplitAddrPort(fields[4])
		state, proc := "", ""
		switch len(fields) - 5 {
		case 0:
		case 1:
			if netstatStates[fields[5]] {
				state = fields[5]
			} else {
				proc = fields[5]
			}
		default:
			if netstatStates[fields[5]] {
				state = fields[5]
				proc = strings.Join(fields[6:], " ")
			} else {
				proc = strings.Join(fields[5:], " ")
			}
		}
		entries = append(entries, SocketConn{
			Netid: fields[0], State: state, RecvQ: recvQ, SendQ: sendQ,
			LocalAddress: localAddr, LocalPort: localPort,
			PeerAddress: peerAddr, PeerPort: peerPort, Process: proc,
		})
	}
	return entries
}
