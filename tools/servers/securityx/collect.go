// 七个 collect 工具的 payload 构建（server.py:661-1181 逐字移植）：
// collect_security_logs / collect_system_info / collect_network_status /
// collect_service_info / collect_process_info / collect_filesystem /
// collect_storage。
//
// 执行入口 = runFn（默认 RunLocal，按 IsLocal(host) 分派本地/池化 SSH——
// Python _run_command 的 is_local 内联分派语义）；测试整只替换 runFn 注入
// 假 executor。所有命令走 RunResult 错误不抛语义（rc 缺位 = Python None）。
//
// 键序钉点：所有 data/条目 struct 字段序 = Python dict 插入序；可选键
// （audit/suid 等按开关出现、unit_* 按服务名出现）用 `any` + omitempty——
// 非 nil interface 携带空切片仍序列化为 []（与 Python 键恒在的分支一致），
// 普通切片的 omitempty 会误删 len=0 的合法空列表，禁用于该场景。
//
// 真相源：security-assistant/server.py:661-1181；_utils.py（信封/校验器已由
// validate.go 承载）；解析器 = internal/securityx/parsers（Task 18-20）。
package securityx

import (
	"fmt"
	"strconv"
	"strings"

	"git.enjoye.top/enjoydream/bianque/tools/servers/securityx/parsers"
)

// runFn 命令执行单缝（生产 = RunLocal；测试注入假 executor）。
var runFn = RunLocal

// defaultTimeout DEFAULT_TIMEOUT = 20（server.py:131）。find/stat 扫描与
// grep、递归 find 按 Python 调用点显式传 60。
const defaultTimeout = 20

// resOK rc==0 判定（Python res.get("returncode") == 0；None 恒假）。
func resOK(res RunResult) bool { return res.ReturnCode != nil && *res.ReturnCode == 0 }

// rcIn rc ∈ set 判定（rc None 恒假——Python None 不在数字元组内）。
func rcIn(res RunResult, set ...int) bool {
	if res.ReturnCode == nil {
		return false
	}
	for _, v := range set {
		if *res.ReturnCode == v {
			return true
		}
	}
	return false
}

// parsedT _parsed 等价（_utils.py:15-24）：rc==0 → parser(stdout)，否则 default。
func parsedT[T any](res RunResult, fn func(string) T, def T) T {
	if resOK(res) {
		return fn(res.Stdout)
	}
	return def
}

// splitList str.splitlines() 等价且恒非 nil（JSON [] 而非 null；securityx
// 的 splitLines 空串返 nil，此处归一）。
func splitList(s string) []string {
	out := splitLines(s)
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

// capSlice entries[:n]（Python 切片：n 超长取全量）。
func capSlice[T any](in []T, n int) []T {
	if len(in) > n {
		return in[:n]
	}
	return in
}

// runBounded _run_bounded 等价（server.py:543-558）：执行后 _bound stdout
// （_bound 附加的 stdout_truncated/total_lines 元数据在 collect 链路无消费者，
// Go 侧仅回写截断后的 stdout）。
func runBounded(host string, argv []string, maxLines int, tail bool, timeout int) RunResult {
	res := runFn(host, argv, timeout)
	out, _, _ := BoundLines(res.Stdout, maxLines, tail)
	res.Stdout = out
	return res
}

// ---- pyQuote/pyList（Python repr 子集；与 askops 同构，internal 包不互引）----

// pyQuote repr 的字符串子集：默认单引号；含 ' 且不含 " 时改双引号；两者皆有
// 回单引号并转义 '。控制字符/反斜杠转义不钉（入参为工具参数字符串，协议外
// 输入与 askops 同口径）。
func pyQuote(s string) string {
	switch {
	case strings.Contains(s, "'") && !strings.Contains(s, `"`):
		return `"` + s + `"`
	case strings.Contains(s, "'") && strings.Contains(s, `"`):
		return "'" + strings.ReplaceAll(s, "'", `\'`) + "'"
	default:
		return "'" + s + "'"
	}
}

// pyList sorted(list) 的 repr 形态 `['a', 'b']`。
func pyList(items []string) string {
	quoted := make([]string, len(items))
	for i, s := range items {
		quoted[i] = pyQuote(s)
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}

// ============================================================================
// Collect Tool 1：collect_security_logs（server.py:661-777）
// ============================================================================

// logOkPayload _log_ok（_utils.py:56-67）：source 在前、file 仅文件分支携带、
// ok/count/entries 收尾（entries 恒非 nil）。
type logOkPayload struct {
	Source  string `json:"source"`
	File    string `json:"file,omitempty"`
	Ok      bool   `json:"ok"`
	Count   int    `json:"count"`
	Entries []any  `json:"entries"`
}

// logFailPayload _log_fail（_utils.py:70-72）。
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

// collectSecurityLogsJSON collect_security_logs 主体（server.py:661-777）。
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
	valid := false
	for _, v := range sortedTypes {
		if v == lt {
			valid = true
			break
		}
	}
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

// journalCmd _journal_cmd（server.py:703-716）：--since/--until 仅非空才拼，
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

// collectJournalSource _collect_journal（server.py:718-729）：仅 rc==0 视为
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

// collectFileSource _collect_file（server.py:731-747）：pattern 非空走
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
// Collect Tool 2：collect_system_info（server.py:787-822）
// ============================================================================

// sysInfoData 键序 = Python 插入序（server.py:813-821）。
type sysInfoData struct {
	Hostname     string            `json:"hostname"`
	Architecture string            `json:"architecture"`
	Kernel       parsers.UnameInfo `json:"kernel"`
	OS           any               `json:"os"`
	Uptime       any               `json:"uptime"`
	CPU          any               `json:"cpu"`
	Memory       any               `json:"memory"`
}

// parsedRes _parsed 的 any 版（失败 → Python {}）。
func parsedRes(res RunResult, fn func(string) any) any {
	if resOK(res) {
		return fn(res.Stdout)
	}
	return struct{}{}
}

// collectSystemInfoJSON collect_system_info 主体（server.py:787-822）。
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
// Collect Tool 3：collect_network_status（server.py:831-895）
// ============================================================================

// listenService 监听服务摘要行（键序 port/address/protocol/process，
// server.py:866-874）。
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

// collectNetworkStatusJSON collect_network_status 主体（server.py:831-895）。
// port 0 等价 Python None（未传/非法——ValidatePort 0 值语义）。
func collectNetworkStatusJSON(host, iface string, port int) string {
	iface = ValidateStr(iface, 64)
	prt := ValidatePort(port)

	listeningRes := runFn(host, []string{"ss", "-tulnp"}, defaultTimeout)
	establishedRes := runBounded(host, []string{"ss", "-tnp"}, 1000, false, defaultTimeout)
	udpRes := runFn(host, []string{"ss", "-unp"}, defaultTimeout)
	interfacesRes := runFn(host, []string{"ip", "-br", "addr"}, defaultTimeout)
	routesRes := runFn(host, []string{"ip", "route"}, defaultTimeout)
	sockstatRes := runFn(host, []string{"cat", "/proc/net/sockstat"}, defaultTimeout)

	listening := parsedT(listeningRes, parsers.ParseSS, []parsers.SocketConn{})
	established := parsedT(establishedRes, parsers.ParseSS, []parsers.SocketConn{})
	established = capSlice(established, 300)
	udp := parsedT(udpRes, parsers.ParseSS, []parsers.SocketConn{})

	// 监听端口 -> 监听服务摘要（server.py:866-874）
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
		Interfaces:             parsedT(interfacesRes, parsers.ParseIPBrAddr, []parsers.IPAddressRow{}),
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
		data.PortConnections = parsers.ParseSS(portRes.Stdout)
	}
	return SOK("network status collected", data)
}

// ============================================================================
// Collect Tool 4：collect_service_info（server.py:904-985）
// ============================================================================

// svcData 键序 = Python 插入序；unit_* 按服务名出现。UnitStatus/
// UnitDependencies/UnitLogs 用 any：name 给定时键恒在——空日志亦序列化为
// `"unit_logs": []`（server.py:976-978）；普通切片 + omitempty 会误删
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

// collectServiceInfoJSON collect_service_info 主体（server.py:904-985）。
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
// Collect Tool 5：collect_process_info（server.py:994-1054）
// ============================================================================

// procData 键序 = Python 插入序（server.py:1047-1053）。
type procData struct {
	TopProcesses []*parsers.KV `json:"top_processes"`
	TotalCount   int           `json:"total_count"`
	Zombies      []string      `json:"zombies"`
	ZombieCount  int           `json:"zombie_count"`
	LoadAverage  []string      `json:"load_average"`
}

// collectProcessInfoJSON collect_process_info 主体（server.py:994-1054）。
// executable = args.split()[0]（空回退 comm）；僵尸判定 parts[2] 以 Z 开头。
func collectProcessInfoJSON(host, processName string, topN int) string {
	name := ValidateStr(processName, 128)
	n := ValidateInt(topN, 30, 1, 500)

	fields := []string{"pid", "ppid", "user", "pcpu", "pmem", "stat", "comm", "args"}
	psRes := runFn(host, []string{"ps", "-eo", strings.Join(fields, ","), "--sort=-pcpu"}, defaultTimeout)
	loadavgRes := runFn(host, []string{"cat", "/proc/loadavg"}, defaultTimeout)
	allPsRes := runFn(host, []string{"ps", "-eo", "pid,ppid,stat,comm"}, defaultTimeout)

	processes := []*parsers.KV{}
	if resOK(psRes) {
		processes = parsers.ParsePS(psRes.Stdout, fields)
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
	// 补充 executable（argv[0]）作为可执行路径代理（server.py:1036-1039）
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
// Collect Tool 6：collect_filesystem（server.py:1064-1123）
// ============================================================================

// statFmt _STAT_FMT 原文（_parsers.py:360）。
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

// collectFilesystemJSON collect_filesystem 主体（server.py:1064-1123）。
// fstab 内容归 collect_storage；此处仅关键配置文件本身的 stat。
func collectFilesystemJSON(host, path string, scanSUID, scanWW bool) string {
	p := ValidatePath(path)
	if p == "" {
		return SError("path 参数非法", fmt.Sprintf("path 必须为绝对路径，实际: %s", pyQuote(path)))
	}

	statRes := runFn(host, []string{"stat", "-c", statFmt, p}, defaultTimeout)
	lsRes := runFn(host, []string{"ls", "-la", p}, defaultTimeout)

	fileRows := parsers.ParseStatLines(statRes.Stdout)

	// 关键配置文件信息（单次 stat 多文件，server.py:1100-1109）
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

// scanFiles _scan_files（server.py:622-651）：find root -xdev -type f -perm
// perm -printf '%m %u %g %s %p\n'，stdout bound 500 行取尾。
func scanFiles(host, root, perm string, timeout int) []parsers.FindPrintfRow {
	res := runBounded(host, []string{
		"find", root, "-xdev", "-type", "f", "-perm", perm,
		"-printf", "%m %u %g %s %p\n",
	}, 500, true, timeout)
	return parsers.ParseFindPrintf(res.Stdout)
}

// ============================================================================
// Collect Tool 7：collect_storage（server.py:1131-1181）
// ============================================================================

// lsblkArgs _LSBLK_ARGS 原文（server.py:1131-1137）。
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

// collectStorageJSON collect_storage 主体（server.py:1140-1181）。fstab 内容
// 统一由本工具采集（server.py:1164-1165）；device_detail 不看 rc 直接解析。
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
