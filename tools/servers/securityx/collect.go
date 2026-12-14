// 七个 collect 工具的 payload 构建：
// collect_security_logs / collect_system_info / collect_network_status /
// collect_service_info / collect_process_info / collect_filesystem /
// collect_storage。
//
// 执行入口 = runFn；测试整只替换 runFn 注入
// 假 executor。所有命令走 RunResult 错误不抛语义。
//
// 键序钉点：所有 data/条目 struct 字段序 = Python dict 插入序；可选键
// （audit/suid 等按开关出现、unit_* 按服务名出现）用 `any` + omitempty——
// 非 nil interface 携带空切片仍序列化为 []，
// 普通切片的 omitempty 会误删 len=0 的合法空列表，禁用于该场景。
//
// validate.go 承载）；解析器 = internal/securityx/parsers（Task 18-20）。
package securityx

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"git.enjoye.top/enjoydream/bianque/tools/servers/securityx/parsers"
	"git.enjoye.top/enjoydream/bianque/tools/sshx"
)

// runFn 命令执行单缝（生产 = RunLocal；测试注入假 executor）。
var runFn = RunLocal

// defaultTimeout DEFAULT_TIMEOUT = 20。find/stat 扫描与
// grep、递归 find 按 Python 调用点显式传 60。
const defaultTimeout = 20

// resOK rc==0 判定。
func resOK(res RunResult) bool { return res.ReturnCode != nil && *res.ReturnCode == 0 }

// rcIn rc ∈ set 判定。
func rcIn(res RunResult, set ...int) bool {
	if res.ReturnCode == nil {
		return false
	}
	return slices.Contains(set, *res.ReturnCode)
}

// parsedT _parsed 等价：rc==0 → parser(stdout)，否则 default。
func parsedT[T any](res RunResult, fn func(string) T, def T) T {
	if resOK(res) {
		return fn(res.Stdout)
	}
	return def
}

// splitList str.splitlines() 等价且恒非 nil（JSON [] 而非 null；securityx
// 的 splitLines 空串返 nil，此处归一）。
func splitList(s string) []string {
	out := parsers.SplitLines(s)
	if out == nil {
		return []string{}
	}
	return out
}

// fieldsList str.split() 等价且恒非 nil（load_average 路径）。
func fieldsList(s string) []string {
	out := strings.Fields(s)
	if out == nil {
		return []string{}
	}
	return out
}

// anySlice 提升为非 nil []any（JSON [] 形态）。
func anySlice[T any](in []T) []any {
	out := make([]any, 0, len(in))
	for _, v := range in {
		out = append(out, v)
	}
	return out
}

// capSlice entries[:n]。
func capSlice[T any](in []T, n int) []T {
	if len(in) > n {
		return in[:n]
	}
	return in
}

// runBounded _run_bounded 等价：执行后 _bound stdout
// （_bound 附加的 stdout_truncated/total_lines 元数据在 collect 链路无消费者，
// Go 侧仅回写截断后的 stdout）。
func runBounded(host string, argv []string, maxLines int, tail bool, timeout int) RunResult {
	res := runFn(host, argv, timeout)
	out, _, _ := BoundLines(res.Stdout, maxLines, tail)
	res.Stdout = out
	return res
}

// ---- pyQuote/pyList----

// pyQuote repr 的字符串子集——单源 sshx.ReprQuote（askops errQuote 同源收敛，
// 2026-10-03 复用批）。控制字符/反斜杠转义不钉（协议外输入上游按原样拒绝）。
func pyQuote(s string) string { return sshx.ReprQuote(s) }

// pyList sorted(list) 的 repr 形态 `['a', 'b']`。
func pyList(items []string) string {
	quoted := make([]string, len(items))
	for i, s := range items {
		quoted[i] = pyQuote(s)
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}

// ============================================================================
// Collect Tool 1：collect_security_logs
// ============================================================================

// logOkPayload _log_ok：source 在前、file 仅文件分支携带、
// ok/count/entries 收尾（entries 恒非 nil）。
type logOkPayload struct {
	Source  string `json:"source"`
	File    string `json:"file,omitempty"`
	Ok      bool   `json:"ok"`
	Count   int    `json:"count"`
	Entries []any  `json:"entries"`
}

// logFailPayload _log_fail。
type logFailPayload struct {
	Source  string `json:"source"`
	Ok      bool   `json:"ok"`
	Error   string `json:"error"`
	Entries []any  `json:"entries"`
}

// logOK _log_ok：entries[:n] 截断。
func logOK(source, file string, entries []any, n int) any {
	return logOkPayload{Source: source, File: file, Ok: true,
		Count: len(entries), Entries: capSlice(entries, n)}
}

// logFail _log_fail：entries 恒 []。
func logFail(source, errMsg string) any {
	return logFailPayload{Source: source, Ok: false, Error: errMsg, Entries: []any{}}
}

// secLogsData data 键序 = Python 插入序 journal/ssh/auth/sudo/audit；各节
// 按 log_type 出现（any + omitempty：非 nil interface 恒序列化）。
type secLogsData struct {
	Journal any `json:"journal,omitempty"`
	SSH     any `json:"ssh,omitempty"`
	Auth    any `json:"auth,omitempty"`
	Sudo    any `json:"sudo,omitempty"`
	Audit   any `json:"audit,omitempty"`
}

// collectSecurityLogsJSON collect_security_logs 主体。
// startLine/endLine 为 ValidateTime 前的原始串；lines 为钳位前原值。
func collectSecurityLogsJSON(host, startTime, endTime, logType, keyword string, lines int) string {
	since := ValidateTime(startTime)
	until := ValidateTime(endTime)
	kw := ValidateStr(keyword, 256)
	lt := logType
	if lt == "" { // Python `log_type or "all"`：None/"" falsy；纯空白 truthy（strip 后非法报错）
		lt = "all"
	}
	lt = strings.ToLower(strings.TrimSpace(lt))
	sortedTypes := []string{"all", "audit", "auth", "journal", "ssh", "sudo"}
	valid := slices.Contains(sortedTypes, lt)
	if !valid {
		return SError("log_type 参数非法",
			fmt.Sprintf("允许值: %s, 实际: %s", pyList(sortedTypes), pyQuote(logType)))
	}
	n := ValidateInt(lines, 200, 1, 5000)

	fetchN := n
	if kw != "" { // 关键字过滤时多取一些再筛选
		fetchN = n * 5
	}
	sections := secLogsData{}
	if lt == "all" || lt == "journal" {
		sections.Journal = collectJournalSource(host, "systemd-journal", "journal", fetchN, since, until, nil, kw, n)
	}
	if lt == "all" || lt == "ssh" {
		sections.SSH = collectJournalSource(host, "sshd", "ssh", fetchN, since, until, []string{"_COMM=sshd"}, kw, n)
	}
	if lt == "all" || lt == "auth" {
		sections.Auth = collectFileSource(host, "auth", "auth",
			[]string{"/var/log/secure", "/var/log/auth.log"}, "", fetchN, kw, n)
	}
	if lt == "all" || lt == "sudo" {
		sections.Sudo = collectFileSource(host, "sudo", "sudo",
			[]string{"/var/log/secure", "/var/log/auth.log"}, "sudo", fetchN, kw, n)
	}
	if lt == "all" || lt == "audit" {
		start := since
		if start == "" { // Python `since or "today"`
			start = "today"
		}
		cmd := []string{"ausearch", "-m", "all", "--interpret", "--start", start}
		if until != "" {
			cmd = append(cmd, "--end", until)
		}
		res := runFn(host, cmd, defaultTimeout)
		if rcIn(res, 0, 1) {
			entries := parsers.ParseLogLines(res.Stdout, "audit", "audit", kw)
			sections.Audit = logOK("audit", "", anySlice(entries), n)
		} else {
			// ausearch 不可用，回退到审计日志文件
			sections.Audit = collectFileSource(host, "audit", "audit",
				[]string{"/var/log/audit/audit.log"}, "", fetchN, kw, n)
		}
	}
	return SOK("security logs collected", sections)
}

// journalCmd _journal_cmd：--since/--until 仅非空才拼，
// extra（_COMM=sshd）尾附。
func journalCmd(fetchN int, since, until string, extra []string) []string {
	cmd := []string{"journalctl", "--no-pager", "--output=short-iso", "-n", strconv.Itoa(fetchN)}
	if since != "" {
		cmd = append(cmd, "--since", since)
	}
	if until != "" {
		cmd = append(cmd, "--until", until)
	}
	return append(cmd, extra...)
}

// collectJournalSource _collect_journal：仅 rc==0 视为
// 成功；None/非零转 _log_fail（error = stderr or stdout or "journalctl failed"）。
func collectJournalSource(host, source, name string, fetchN int, since, until string, extra []string, kw string, n int) any {
	res := runFn(host, journalCmd(fetchN, since, until, extra), defaultTimeout)
	if !resOK(res) {
		errMsg := res.Stderr
		if errMsg == "" {
			errMsg = res.Stdout
		}
		if errMsg == "" {
			errMsg = "journalctl failed"
		}
		return logFail(source, errMsg)
	}
	entries := parsers.ParseLogLines(res.Stdout, source, name, kw)
	return logOK(source, "", anySlice(entries), n)
}

// collectFileSource _collect_file：pattern 非空走
// grep -Ei，否则 tail -n fetch_n；rc∈{0,1} 接受（0=命中/正常 1=grep 无匹配），
// 其余返回码换下一路径；全部失败 → "no readable log file found"。
func collectFileSource(host, source, name string, paths []string, pattern string, fetchN int, kw string, n int) any {
	for _, path := range paths {
		var cmd []string
		if pattern != "" {
			cmd = []string{"grep", "-Ei", pattern, path}
		} else {
			cmd = []string{"tail", "-n", strconv.Itoa(fetchN), path}
		}
		res := runFn(host, cmd, defaultTimeout)
		if rcIn(res, 0, 1) {
			entries := parsers.ParseLogLines(res.Stdout, source, name, kw)
			return logOK(source, path, anySlice(entries), n)
		}
	}
	return logFail(source, "no readable log file found")
}

// ============================================================================
// Collect Tool 2：collect_system_info
// ============================================================================

// sysInfoData 键序 = Python 插入序。
type sysInfoData struct {
	Hostname     string            `json:"hostname"`
	Architecture string            `json:"architecture"`
	Kernel       parsers.UnameInfo `json:"kernel"`
	OS           any               `json:"os"`
	Uptime       any               `json:"uptime"`
	CPU          any               `json:"cpu"`
	Memory       any               `json:"memory"`
}

// parsedRes _parsed 的 any 版。
func parsedRes(res RunResult, fn func(string) any) any {
	if resOK(res) {
		return fn(res.Stdout)
	}
	return struct{}{}
}

// collectSystemInfoJSON collect_system_info 主体。
// 磁盘使用率（df）由 collect_storage 统一采集，此处不含。
func collectSystemInfoJSON(host string) string {
	uname := runFn(host, []string{"uname", "-srm"}, defaultTimeout)
	arch := runFn(host, []string{"uname", "-m"}, defaultTimeout)
	hostname := runFn(host, []string{"hostname"}, defaultTimeout)
	hostnamectl := runFn(host, []string{"hostnamectl"}, defaultTimeout)
	uptime := runFn(host, []string{"uptime"}, defaultTimeout)
	lscpu := runFn(host, []string{"lscpu"}, defaultTimeout)
	free := runFn(host, []string{"free", "-b"}, defaultTimeout)

	data := sysInfoData{
		Hostname:     hostname.Stdout,
		Architecture: arch.Stdout,
		Kernel:       parsers.ParseUname(uname.Stdout),
		OS:           parsedRes(hostnamectl, func(s string) any { return parsers.ParseKVPairs(s) }),
		Uptime:       parsedRes(uptime, func(s string) any { return parsers.ParseUptime(s) }),
		CPU:          parsedRes(lscpu, func(s string) any { return parsers.ParseKVPairs(s) }),
		Memory:       parsedRes(free, func(s string) any { return parsers.ParseFree(s) }),
	}
	return SOK("system information collected", data)
}

// ============================================================================
// Collect Tool 3：collect_network_status
// ============================================================================

// listenService 监听服务摘要行（键序 port/address/protocol/process，
type listenService struct {
	Port     string `json:"port"`
	Address  string `json:"address"`
	Protocol string `json:"protocol"`
	Process  string `json:"process"`
}

// netData 键序 = Python 插入序；interface_detail/port_connections 按参数
// 出现（any + omitempty）。
type netData struct {
	Interfaces             []parsers.IPAddressRow `json:"interfaces"`
	ListeningPorts         []parsers.SocketConn   `json:"listening_ports"`
	ListeningServices      []listenService        `json:"listening_services"`
	EstablishedConnections []parsers.SocketConn   `json:"established_connections"`
	UDPConnections         []parsers.SocketConn   `json:"udp_connections"`
	Routes                 []string               `json:"routes"`
	SocketStats            string                 `json:"socket_stats"`
	InterfaceDetail        any                    `json:"interface_detail,omitempty"`
	PortConnections        any                    `json:"port_connections,omitempty"`
}

// collectNetworkStatusJSON collect_network_status 主体。
// port 0 等价 Python None（未传/非法——ValidatePort 0 值语义）。
//
// BusyBox 最小镜像降级（Alpine 实弹：ss 不存在、ip 无 -br 短格式——采集面曾全空）：
// ss 三连任一失败 → netstat 同语义降级（ParseNetstat）；ip -br addr 失败 →
// ip addr 全格式（ParseIPAddr）。ip route / cat /proc/net/sockstat BusyBox 原生支持。
func collectNetworkStatusJSON(host, iface string, port int) string {
	iface = ValidateStr(iface, 64)
	prt := ValidatePort(port)

	listeningRes := runFn(host, []string{"ss", "-tulnp"}, defaultTimeout)
	establishedRes := runBounded(host, []string{"ss", "-tnp"}, 1000, false, defaultTimeout)
	udpRes := runFn(host, []string{"ss", "-unp"}, defaultTimeout)
	interfacesRes := runFn(host, []string{"ip", "-br", "addr"}, defaultTimeout)
	routesRes := runFn(host, []string{"ip", "route"}, defaultTimeout)
	sockstatRes := runFn(host, []string{"cat", "/proc/net/sockstat"}, defaultTimeout)

	listeningParser := parsers.ParseSS
	establishedParser := parsers.ParseSS
	udpParser := parsers.ParseSS
	if !resOK(listeningRes) {
		listeningRes = runFn(host, []string{"netstat", "-tulnp"}, defaultTimeout)
		listeningParser = parsers.ParseNetstat
	}
	if !resOK(establishedRes) {
		establishedRes = runBounded(host, []string{"netstat", "-tnp"}, 1000, false, defaultTimeout)
		establishedParser = parsers.ParseNetstat
	}
	if !resOK(udpRes) {
		udpRes = runFn(host, []string{"netstat", "-unp"}, defaultTimeout)
		udpParser = parsers.ParseNetstat
	}
	ifaceParser := parsers.ParseIPBrAddr
	if !resOK(interfacesRes) {
		interfacesRes = runFn(host, []string{"ip", "addr"}, defaultTimeout)
		ifaceParser = parsers.ParseIPAddr
	}

	listening := parsedT(listeningRes, listeningParser, []parsers.SocketConn{})
	established := parsedT(establishedRes, establishedParser, []parsers.SocketConn{})
	established = capSlice(established, 300)
	udp := parsedT(udpRes, udpParser, []parsers.SocketConn{})

	// 监听端口 -> 监听服务摘要
	listeningSummary := make([]listenService, 0, len(listening))
	for _, s := range listening {
		listeningSummary = append(listeningSummary, listenService{
			Port:     s.LocalPort,
			Address:  s.LocalAddress,
			Protocol: s.Netid,
			Process:  s.Process,
		})
	}

	data := netData{
		Interfaces:             parsedT(interfacesRes, ifaceParser, []parsers.IPAddressRow{}),
		ListeningPorts:         listening,
		ListeningServices:      listeningSummary,
		EstablishedConnections: established,
		UDPConnections:         udp,
		Routes:                 parsedT(routesRes, splitList, []string{}),
		SocketStats:            parsedT(sockstatRes, func(s string) string { return s }, ""),
	}
	if iface != "" {
		detail := runFn(host, []string{"ip", "addr", "show", "dev", iface}, defaultTimeout)
		data.InterfaceDetail = detail.Stdout
	}
	if prt != 0 {
		portRes := runFn(host, []string{"ss", "-tunp", "sport", "=", fmt.Sprintf(":%d", prt)}, defaultTimeout)
		portConns := parsers.ParseSS(portRes.Stdout)
		if !resOK(portRes) {
			portRes = runFn(host, []string{"netstat", "-tunp"}, defaultTimeout)
			lines := make([]string, 0, 16)
			for _, l := range splitList(portRes.Stdout) {
				if strings.Contains(l, fmt.Sprintf(":%d", prt)) {
					lines = append(lines, l)
				}
			}
			portConns = parsers.ParseNetstat(strings.Join(lines, "\n"))
		}
		data.PortConnections = portConns
	}
	return SOK("network status collected", data)
}

// ============================================================================
// Collect Tool 4：collect_service_info
// ============================================================================

// svcData 键序 = Python 插入序；unit_* 按服务名出现。UnitStatus/
// UnitDependencies/UnitLogs 用 any：name 给定时键恒在——空日志亦序列化为
// `"unit_logs": []`；普通切片 + omitempty 会误删
// len=0 的合法空列表。
type svcData struct {
	Services         []parsers.SystemctlUnitRow `json:"services"`
	ServiceCount     int                        `json:"service_count"`
	FailedServices   []parsers.SystemctlUnitRow `json:"failed_services"`
	FailedCount      int                        `json:"failed_count"`
	EnabledState     []parsers.SystemctlFileRow `json:"enabled_state"`
	UnitStatus       any                        `json:"unit_status,omitempty"`
	UnitDependencies any                        `json:"unit_dependencies,omitempty"`
	UnitLogs         any                        `json:"unit_logs,omitempty"`
	UnitAbnormal     *bool                      `json:"unit_abnormal,omitempty"`
}

// collectServiceInfoJSON collect_service_info 主体。
// status rc∈{0,1,3} 仍解析（inactive 服务 rc=3）；unit_abnormal = active 非空
// 且不含 "active"/"running"。
func collectServiceInfoJSON(host, serviceName string) string {
	name := ValidateStr(serviceName, 128)

	listRes := runFn(host, []string{"systemctl", "list-units", "--type=service", "--all", "--no-pager", "--plain"}, defaultTimeout)
	failedRes := runFn(host, []string{"systemctl", "--failed", "--no-pager"}, defaultTimeout)
	filesRes := runFn(host, []string{"systemctl", "list-unit-files", "--type=service", "--no-pager", "--plain"}, defaultTimeout)

	services := parsedT(listRes, parsers.ParseSystemctlList, []parsers.SystemctlUnitRow{})
	failed := parsedT(failedRes, parsers.ParseSystemctlList, []parsers.SystemctlUnitRow{})
	enabled := parsedT(filesRes, parsers.ParseSystemctlFiles, []parsers.SystemctlFileRow{})

	data := svcData{
		Services:       services,
		ServiceCount:   len(services),
		FailedServices: failed,
		FailedCount:    len(failed),
		EnabledState:   enabled,
	}

	if name != "" {
		statusRes := runFn(host, []string{"systemctl", "status", name, "--no-pager"}, defaultTimeout)
		depsRes := runFn(host, []string{"systemctl", "list-dependencies", name, "--no-pager"}, defaultTimeout)
		logsRes := runFn(host, []string{"journalctl", "-u", name, "-n", "50", "--no-pager", "--output=short-iso"}, defaultTimeout)
		var unitStatus any = struct{}{}
		if rcIn(statusRes, 0, 1, 3) {
			unitStatus = parsers.ParseSystemctlStatus(statusRes.Stdout)
		}
		data.UnitStatus = unitStatus
		data.UnitDependencies = anySlice(parsedT(depsRes, splitList, []string{}))
		data.UnitLogs = anySlice(capSlice(parsers.ParseLogLines(logsRes.Stdout, name, "service", ""), 50))
		// 异常状态判定：active/sub 不含 active/running 视为异常
		activeField := ""
		if kv, ok := unitStatus.(*parsers.KV); ok {
			activeField, _ = kv.Get("active")
		}
		abnormal := activeField != "" &&
			!strings.Contains(activeField, "active") && !strings.Contains(activeField, "running")
		data.UnitAbnormal = &abnormal
	}
	return SOK("service information collected", data)
}

// ============================================================================
// Collect Tool 5：collect_process_info
// ============================================================================

// procData 键序 = Python 插入序。
type procData struct {
	TopProcesses []*parsers.KV `json:"top_processes"`
	TotalCount   int           `json:"total_count"`
	Zombies      []string      `json:"zombies"`
	ZombieCount  int           `json:"zombie_count"`
	LoadAverage  []string      `json:"load_average"`
}

// kvPCPU 取 pcpu 列数值（缺列/非数按 0——BusyBox 降级形无 pcpu 字段）。
func kvPCPU(p *parsers.KV) float64 {
	v, _ := p.Get("pcpu")
	f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
	if err != nil {
		return 0
	}
	return f
}

// collectProcessInfoJSON collect_process_info 主体。
// executable = args.split()[0]（空回退 comm）；僵尸判定 parts[2] 以 Z 开头。
//
// 三级降级链（每级实弹各钉一处）：
//  1. GNU 形 `ps -eo … --sort=-pcpu`——Linux/Alpine 主路（Alpine 实弹：-eo+--sort
//     组合必失败，total_count 曾恒 0 而无 sort 的 allPs 反而成功）；
//  2. BSD 形 `ps -Ao …`（同字段，pcpu/pmem 是 BSD 别名）——macOS 实弹：--sort 是
//     GNU 专属 ⇒ 第一级必空；若直接落到 `ps -o`（无 -A）只列当前终端会话——
//     金标准 r6 sec-miner total_count=5 的病根（askops get_processes 同族已修，
//     本面 2026-12-15 补齐）。排序退化为 ps 默认序，由 Go 侧按 pcpu 稳定补排；
//  3. BusyBox 最小形 `ps -o`（无 pcpu/pmem 字段、无排序）——allPsRes 同败才同降。
func collectProcessInfoJSON(host, processName string, topN int) string {
	name := ValidateStr(processName, 128)
	n := ValidateInt(topN, 30, 1, 500)

	fields := []string{"pid", "ppid", "user", "pcpu", "pmem", "stat", "comm", "args"}
	psRes := runFn(host, []string{"ps", "-eo", strings.Join(fields, ","), "--sort=-pcpu"}, defaultTimeout)
	loadavgRes := runFn(host, []string{"cat", "/proc/loadavg"}, defaultTimeout)
	allFields := []string{"pid", "ppid", "stat", "comm"}
	allPsRes := runFn(host, []string{"ps", "-eo", strings.Join(allFields, ",")}, defaultTimeout)
	if !resOK(psRes) {
		psRes = runFn(host, []string{"ps", "-Ao", strings.Join(fields, ",")}, defaultTimeout)
		if !resOK(psRes) {
			fields = []string{"pid", "ppid", "user", "stat", "comm", "args"}
			psRes = runFn(host, []string{"ps", "-o", strings.Join(fields, ",")}, defaultTimeout)
		}
		if !resOK(allPsRes) {
			allPsRes = runFn(host, []string{"ps", "-o", strings.Join(allFields, ",")}, defaultTimeout)
		}
	}

	processes := []*parsers.KV{}
	if resOK(psRes) {
		processes = parsers.ParsePS(psRes.Stdout, fields)
		// top_processes 按 CPU 降序（BSD 回退无 --sort=PID 序；GNU 自带序时本排
		// 幂等）。pcpu 缺失/非数按 0，stable 保同值原序（BusyBox 无 pcpu 字段=全 0
		// 不动序）。
		slices.SortStableFunc(processes, func(a, b *parsers.KV) int {
			pa, pb := kvPCPU(a), kvPCPU(b)
			switch {
			case pa > pb:
				return -1
			case pa < pb:
				return 1
			default:
				return 0
			}
		})
	}
	filtered := processes
	if name != "" {
		nl := strings.ToLower(name)
		filtered = []*parsers.KV{}
		for _, p := range processes {
			comm, _ := p.Get("comm")
			args, _ := p.Get("args")
			if strings.Contains(strings.ToLower(comm), nl) || strings.Contains(strings.ToLower(args), nl) {
				filtered = append(filtered, p)
			}
		}
	}
	top := capSlice(filtered, n)
	// 补充 executable（argv[0]）作为可执行路径代理
	for _, p := range top {
		args, _ := p.Get("args")
		exe := ""
		if parts := strings.Fields(args); len(parts) > 0 {
			exe = parts[0]
		} else {
			exe, _ = p.Get("comm")
		}
		p.Set("executable", exe)
	}

	zombies := []string{}
	for _, line := range splitList(allPsRes.Stdout) {
		parts := strings.Fields(line)
		if len(parts) >= 3 && strings.HasPrefix(parts[2], "Z") {
			zombies = append(zombies, line)
		}
	}

	data := procData{
		TopProcesses: top,
		TotalCount:   len(processes),
		Zombies:      zombies,
		ZombieCount:  len(zombies),
		LoadAverage:  parsedT(loadavgRes, fieldsList, []string{}),
	}
	return SOK("process information collected", data)
}

// ============================================================================
// Collect Tool 6：collect_filesystem
// ============================================================================

// statFmt _STAT_FMT 原文。
const statFmt = "%n|%U|%G|%s|%A|%F|%x|%y|%z"

// fsData 键序 = Python 插入序；suid/world_writable 按开关出现（any）。
type fsData struct {
	Path               string        `json:"path"`
	FileInfo           any           `json:"file_info"`
	DirectoryListing   []*parsers.KV `json:"directory_listing"`
	KeyConfigFiles     []*parsers.KV `json:"key_config_files"`
	SuidFiles          any           `json:"suid_files,omitempty"`
	WorldWritableFiles any           `json:"world_writable_files,omitempty"`
}

// collectFilesystemJSON collect_filesystem 主体。
// fstab 内容归 collect_storage；此处仅关键配置文件本身的 stat。
func collectFilesystemJSON(host, path string, scanSUID, scanWW bool) string {
	p := ValidatePath(path)
	if p == "" {
		return SError("path 参数非法", fmt.Sprintf("path 必须为绝对路径，实际: %s", pyQuote(path)))
	}

	statRes := runFn(host, []string{"stat", "-c", statFmt, p}, defaultTimeout)
	lsRes := runFn(host, []string{"ls", "-la", p}, defaultTimeout)

	fileRows := parsers.ParseStatLines(statRes.Stdout)

	// 关键配置文件信息
	keyFiles := []string{"/etc/passwd", "/etc/shadow", "/etc/sudoers", "/etc/ssh/sshd_config", "/etc/fstab", "/etc/hosts"}
	keyRes := runFn(host, append([]string{"stat", "-c", statFmt}, keyFiles...), defaultTimeout)
	keyRows := parsers.ParseStatLines(keyRes.Stdout)

	var fileInfo any
	if len(fileRows) > 0 {
		fileInfo = fileRows[0]
	} else {
		errKV := parsers.NewKV()
		errKV.Set("error", statRes.Stderr)
		fileInfo = errKV
	}
	data := fsData{
		Path:             p,
		FileInfo:         fileInfo,
		DirectoryListing: parsedT(lsRes, func(s string) []*parsers.KV { return parsers.ParseLSLong(s, "", false) }, []*parsers.KV{}),
		KeyConfigFiles:   keyRows,
	}
	if scanSUID {
		data.SuidFiles = anySlice(scanFiles(host, "/", "-4000", 60))
	}
	if scanWW {
		data.WorldWritableFiles = anySlice(scanFiles(host, "/etc", "-0002", defaultTimeout))
	}
	return SOK("filesystem information collected", data)
}

// scanFiles _scan_files：find root -xdev -type f -perm
// perm -printf '%m %u %g %s %p\n'，stdout bound 500 行取尾。
func scanFiles(host, root, perm string, timeout int) []parsers.FindPrintfRow {
	res := runBounded(host, []string{
		"find", root, "-xdev", "-type", "f", "-perm", perm,
		"-printf", "%m %u %g %s %p\n",
	}, 500, true, timeout)
	return parsers.ParseFindPrintf(res.Stdout)
}

// ============================================================================
// Collect Tool 7：collect_storage
// ============================================================================

// lsblkArgs _LSBLK_ARGS 原文。
var lsblkArgs = []string{"lsblk", "-b", "-P", "-o", "NAME,TYPE,SIZE,MOUNTPOINT,FSTYPE,RM,RO,MODEL"}

// storeData 键序 = Python 插入序；device_detail 按 device 出现（any）。
type storeData struct {
	BlockDevices    []*parsers.KV   `json:"block_devices"`
	Partitions      []*parsers.KV   `json:"partitions"`
	Mounts          []any           `json:"mounts"`
	FilesystemUsage []parsers.DFRow `json:"filesystem_usage"`
	Fstab           []string        `json:"fstab"`
	DeviceDetail    any             `json:"device_detail,omitempty"`
}

// collectStorageJSON collect_storage 主体。fstab 内容
// 统一由本工具采集；device_detail 不看 rc 直接解析。
func collectStorageJSON(host, device string) string {
	dev := ValidateStr(device, 128)

	lsblkRes := runFn(host, lsblkArgs, defaultTimeout)
	dfRes := runFn(host, []string{"df", "-h", "-P"}, defaultTimeout)
	mountRes := runBounded(host, []string{"mount"}, 300, false, defaultTimeout)
	fstabRes := runBounded(host, []string{"cat", "/etc/fstab"}, 200, false, defaultTimeout)

	blk := parsedT(lsblkRes, parsers.ParseLSBLK, []*parsers.KV{})
	partitions := []*parsers.KV{}
	for _, d := range blk {
		if t, ok := d.Get("TYPE"); ok && t == "part" {
			partitions = append(partitions, d)
		}
	}
	data := storeData{
		BlockDevices:    blk,
		Partitions:      partitions,
		Mounts:          parsedT(mountRes, parsers.ParseMount, []any{}),
		FilesystemUsage: parsedT(dfRes, parsers.ParseDF, []parsers.DFRow{}),
		Fstab:           parsedT(fstabRes, splitList, []string{}),
	}
	if dev != "" {
		cmd := append(append([]string{}, lsblkArgs...), dev)
		detailRes := runFn(host, cmd, defaultTimeout)
		data.DeviceDetail = parsers.ParseLSBLK(detailRes.Stdout)
	}
	return SOK("storage information collected", data)
}
