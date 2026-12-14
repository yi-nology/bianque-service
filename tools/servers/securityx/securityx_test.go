package securityx

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/tools/serverkit"
)

// ---- 测试基建：假 executor 注入（生产实现 = RunLocal，IsLocal 分派在
// RunLocal 内部；payload 层只经 runFn 单缝，测试整只替换）----

// runCall 一次命令调用的记录（argv + timeout，供 60s/20s 钉点断言）。
type runCall struct {
	argv    []string
	timeout int
}

// withRun 把 runFn 换成假执行器：按 steps 顺序逐条消费（超出后复用最后一条），
// 记录收到的调用并返回记录切片指针。fixture 为执行层后形态——stdout/stderr
// 经 strip（与 RunLocal/RunRemote 对真实输出的处理一致）。
func withRun(t *testing.T, steps []RunResult) *[]runCall {
	t.Helper()
	got := &[]runCall{}
	prev := runFn
	idx := 0
	runFn = func(_ string, argv []string, timeout int) RunResult {
		*got = append(*got, runCall{append([]string(nil), argv...), timeout})
		if len(steps) == 0 {
			return okResult("")
		}
		if idx >= len(steps) {
			idx = len(steps) - 1
		}
		r := steps[idx]
		idx++
		r.Stdout = strings.TrimSpace(r.Stdout)
		r.Stderr = strings.TrimSpace(r.Stderr)
		return r
	}
	t.Cleanup(func() { runFn = prev })
	return got
}

// okResult/rcResult/nilResult 快捷构造。
func okResult(stdout string) RunResult { return rcResult(0, stdout, "") }

func rcResult(rc int, stdout, stderr string) RunResult {
	return RunResult{Command: "", ReturnCode: &rc, Stdout: stdout, Stderr: stderr}
}

func nilResult(stdout, stderr string) RunResult {
	return RunResult{Command: "", ReturnCode: nil, Stdout: stdout, Stderr: stderr}
}

// parseJSON 信封串 → map（golden 形态断言用）。
func parseJSON(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatalf("信封非合法 JSON: %v\n%s", err, s)
	}
	return m
}

// dataOf 取信封 data 字段。
func dataOf(t *testing.T, s string) map[string]any {
	t.Helper()
	m := parseJSON(t, s)
	d, ok := m["data"].(map[string]any)
	if !ok {
		t.Fatalf("data 非对象: %s", s)
	}
	return d
}

// ---- collect_security_logs ----

func TestCollectSecurityLogsAllGolden(t *testing.T) {
	journal := "2026-09-13T10:00:00+0800 ubuntu-lab sshd[421]: Accepted publickey for root\n"
	calls := withRun(t, []RunResult{
		okResult(journal), // journalctl（system journal）
		okResult("2026-09-13T10:00:01+0800 h sshd[9]: x\n"), // journalctl _COMM=sshd
		okResult("Sep 13 10:00:02 h sshd[10]: auth line\n"), // tail /var/log/secure
		okResult("Sep 13 10:00:03 h sudo: root : x\n"),      // grep -Ei sudo /var/log/secure
		okResult("type=SYSCALL msg=audit(1): a=1\n"),        // ausearch
	})
	got := collectSecurityLogsJSON("ubuntu-lab", "today", "now", "all", "", 7)
	if !strings.Contains(got, `"success":true`) || !strings.Contains(got, `"message":"security logs collected"`) {
		t.Fatalf("信封形态错: %s", got)
	}
	d := dataOf(t, got)
	// data 键序 = Python 插入序 journal/ssh/auth/sudo/audit
	if strings.Index(got, `"journal"`) > strings.Index(got, `"ssh"`) ||
		strings.Index(got, `"ssh"`) > strings.Index(got, `"auth"`) ||
		strings.Index(got, `"auth"`) > strings.Index(got, `"sudo"`) ||
		strings.Index(got, `"sudo"`) > strings.Index(got, `"audit"`) {
		t.Errorf("data 键序偏离 Python 插入序: %s", got)
	}
	sec, ok := d["journal"].(map[string]any)
	if !ok {
		t.Fatalf("journal section 形态错: %s", got)
	}
	if sec["source"] != "systemd-journal" || sec["ok"] != true || sec["count"] != float64(1) {
		t.Errorf("journal _log_ok 形态错: %v", sec)
	}
	if _, hasFile := sec["file"]; hasFile {
		t.Errorf("journal 分支不应带 file 键: %v", sec)
	}
	entries, _ := sec["entries"].([]any)
	if len(entries) != 1 {
		t.Fatalf("entries 条数 = %d, want 1", len(entries))
	}
	e0, _ := entries[0].(map[string]any)
	if e0["source"] != "systemd-journal" || e0["type"] != "journal" ||
		e0["program"] != "sshd" || e0["pid"] != "421" {
		t.Errorf("journal 条目解析错: %v", e0)
	}

	// 命令形态钉点：journalctl 主命令 + ssh 分支 _COMM=sshd + 文件回退链首路径
	//（start_time="today"/end_time="now" 合法 → --since/--until 拼入）
	if !reflect.DeepEqual((*calls)[0].argv, []string{"journalctl", "--no-pager", "--output=short-iso", "-n", "7", "--since", "today", "--until", "now"}) {
		t.Errorf("journal 命令 = %v", (*calls)[0].argv)
	}
	if !reflect.DeepEqual((*calls)[1].argv, []string{"journalctl", "--no-pager", "--output=short-iso", "-n", "7", "--since", "today", "--until", "now", "_COMM=sshd"}) {
		t.Errorf("ssh 命令 = %v", (*calls)[1].argv)
	}
	if !reflect.DeepEqual((*calls)[2].argv, []string{"tail", "-n", "7", "/var/log/secure"}) {
		t.Errorf("auth 命令 = %v", (*calls)[2].argv)
	}
	if !reflect.DeepEqual((*calls)[3].argv, []string{"grep", "-Ei", "sudo", "/var/log/secure"}) {
		t.Errorf("sudo 命令 = %v", (*calls)[3].argv)
	}
	// since="today" 非空 → --start today；until="now" 非空 → --end now
	if !reflect.DeepEqual((*calls)[4].argv, []string{"ausearch", "-m", "all", "--interpret", "--start", "today", "--end", "now"}) {
		t.Errorf("audit 命令 = %v", (*calls)[4].argv)
	}
	if (*calls)[0].timeout != 20 {
		t.Errorf("journal timeout = %d, want 20", (*calls)[0].timeout)
	}
}

func TestCollectSecurityLogsTimeAndKeyword(t *testing.T) {
	calls := withRun(t, []RunResult{okResult("")})
	collectSecurityLogsJSON("h", "2026-07-28", "2026-07-29", "journal", "fail", 3)
	// keyword 非空 → fetch_n = 3*5 = 15；--since/--until 仅非空才拼
	if !reflect.DeepEqual((*calls)[0].argv, []string{"journalctl", "--no-pager", "--output=short-iso", "-n", "15", "--since", "2026-07-28", "--until", "2026-07-29"}) {
		t.Errorf("journal 带时间命令 = %v", (*calls)[0].argv)
	}
	// 非法时间被忽略（ValidateTime ""）→ 不拼 --since；keyword 空 → fetch_n = lines
	calls = withRun(t, []RunResult{okResult("")})
	collectSecurityLogsJSON("h", "not-a-time", "", "journal", "", 3)
	if !reflect.DeepEqual((*calls)[0].argv, []string{"journalctl", "--no-pager", "--output=short-iso", "-n", "3"}) {
		t.Errorf("journal 非法时间命令 = %v", (*calls)[0].argv)
	}
	// lines 越下限 → default 200
	calls = withRun(t, []RunResult{okResult("")})
	collectSecurityLogsJSON("h", "", "", "journal", "", 0)
	if !reflect.DeepEqual((*calls)[0].argv, []string{"journalctl", "--no-pager", "--output=short-iso", "-n", "200"}) {
		t.Errorf("lines 下限回退 = %v", (*calls)[0].argv)
	}
}

func TestCollectSecurityLogsBadType(t *testing.T) {
	withRun(t, nil)
	got := collectSecurityLogsJSON("h", "", "", "bogus", "", 200)
	want := `{"success":false,"message":"log_type 参数非法","error":"允许值: ['all', 'audit', 'auth', 'journal', 'ssh', 'sudo'], 实际: 'bogus'"}`
	if got != want {
		t.Errorf("log_type 非法信封逐字节:\n got %s\nwant %s", got, want)
	}
}

func TestCollectSecurityLogsFileFallbackChain(t *testing.T) {
	// auth: secure rc=2 → 回退 auth.log rc=0；sudo: 双路径皆失败 → _log_fail；
	// audit: ausearch rc=127 → 回退 tail /var/log/audit/audit.log
	withRun(t, []RunResult{
		okResult(""),                            // journal
		okResult(""),                            // ssh journal
		rcResult(2, "", "perm"),                 // tail secure 失败
		okResult("Sep 13 10:00:00 h x: auth\n"), // tail auth.log
		rcResult(2, "", "no"),                   // grep secure 失败
		rcResult(2, "", "no"),                   // grep auth.log 失败
		rcResult(127, "", "not found"),          // ausearch 不可用
		okResult("audit file line\n"),           // tail /var/log/audit/audit.log
	})
	got := collectSecurityLogsJSON("h", "", "", "all", "", 200)
	d := dataOf(t, got)
	auth, _ := d["auth"].(map[string]any)
	if auth["source"] != "auth" || auth["file"] != "/var/log/auth.log" || auth["ok"] != true {
		t.Errorf("auth 回退后形态错: %v", auth)
	}
	sudo, _ := d["sudo"].(map[string]any)
	if sudo["source"] != "sudo" || sudo["ok"] != false || sudo["error"] != "no readable log file found" {
		t.Errorf("_log_fail 形态错: %v", sudo)
	}
	// _log_fail 键序逐字节：source → ok → error → entries（信封原文断言）
	frag := `{"source":"sudo","ok":false,"error":"no readable log file found","entries":[]}`
	if !strings.Contains(got, frag) {
		t.Errorf("_log_fail 键序/内容逐字节偏离（want 含 %s）:\n%s", frag, got)
	}
	audit, _ := d["audit"].(map[string]any)
	if audit["file"] != "/var/log/audit/audit.log" || audit["ok"] != true {
		t.Errorf("audit 回退后形态错: %v", audit)
	}
	// until 非空时 ausearch 拼 --end；until 空 → --start 用 since 或 today
	calls2 := withRun(t, []RunResult{rcResult(127, "", "x"), okResult("")})
	collectSecurityLogsJSON("h", "", "now", "audit", "", 200)
	if !reflect.DeepEqual((*calls2)[0].argv, []string{"ausearch", "-m", "all", "--interpret", "--start", "today", "--end", "now"}) {
		t.Errorf("ausearch 带 --end = %v", (*calls2)[0].argv)
	}
	calls3 := withRun(t, []RunResult{rcResult(127, "", "x"), okResult("")})
	collectSecurityLogsJSON("h", "yesterday", "", "audit", "", 200)
	if !reflect.DeepEqual((*calls3)[0].argv, []string{"ausearch", "-m", "all", "--interpret", "--start", "yesterday"}) {
		t.Errorf("ausearch since 直用 = %v", (*calls3)[0].argv)
	}
}

func TestCollectSecurityLogsJournalFail(t *testing.T) {
	withRun(t, []RunResult{nilResult("", "")}) // rc=None（执行异常）
	got := collectSecurityLogsJSON("h", "", "", "journal", "", 200)
	sec := dataOf(t, got)["journal"].(map[string]any)
	if sec["ok"] != false || sec["error"] != "journalctl failed" {
		t.Errorf("journal 失败形态错: %v", sec)
	}
	withRun(t, []RunResult{nilResult("", "no journalctl")})
	sec2 := dataOf(t, collectSecurityLogsJSON("h", "", "", "journal", "", 200))["journal"].(map[string]any)
	if sec2["error"] != "no journalctl" {
		t.Errorf("journal 失败 error 应取 stderr: %v", sec2)
	}
	// log_type 单选：ssh 只发一条 journalctl
	calls := withRun(t, []RunResult{okResult("")})
	collectSecurityLogsJSON("h", "", "", "ssh", "", 200)
	if len(*calls) != 1 || !reflect.DeepEqual((*calls)[0].argv, []string{"journalctl", "--no-pager", "--output=short-iso", "-n", "200", "_COMM=sshd"}) {
		t.Errorf("ssh 单选命令 = %v", *calls)
	}
}

// ---- collect_system_info ----

func TestCollectSystemInfoGolden(t *testing.T) {
	calls := withRun(t, []RunResult{
		okResult("Linux 5.15.0-91-generic x86_64"), // uname -srm
		okResult("x86_64"),                         // uname -m
		okResult("ubuntu-lab"),                     // hostname
		okResult("Static hostname: ubuntu-lab\nOperating System: Ubuntu 22.04.3 LTS"),                                         // hostnamectl
		okResult(" 10:00:01 up 2 days,  1 user,  load average: 0.52, 0.58, 0.59"),                                             // uptime
		okResult("CPU(s): 8\nModel name: QEMU"),                                                                               // lscpu
		okResult("Mem:          100        40        50         0        10        60\nSwap:         20         0        20"), // free -b
	})
	got := collectSystemInfoJSON("h")
	if !strings.Contains(got, `"message":"system information collected"`) {
		t.Fatalf("message 错: %s", got)
	}
	d := dataOf(t, got)
	if d["hostname"] != "ubuntu-lab" || d["architecture"] != "x86_64" {
		t.Errorf("hostname/architecture 错: %v", d)
	}
	kernel, _ := d["kernel"].(map[string]any)
	if kernel["sysname"] != "Linux" || kernel["release"] != "5.15.0-91-generic" || kernel["machine"] != "x86_64" {
		t.Errorf("kernel 错: %v", kernel)
	}
	osInfo, _ := d["os"].(map[string]any)
	if osInfo["Operating System"] != "Ubuntu 22.04.3 LTS" {
		t.Errorf("os (hostnamectl kv) 错: %v", osInfo)
	}
	uptime, _ := d["uptime"].(map[string]any)
	if uptime["uptime"] != "2 days" || uptime["users"] != float64(1) {
		t.Errorf("uptime 错: %v", uptime)
	}
	mem, _ := d["memory"].(map[string]any)
	memRow, _ := mem["mem"].(map[string]any)
	if memRow["total"] != "100" || memRow["available"] != "60" {
		t.Errorf("memory 错: %v", mem)
	}
	wantCmds := [][]string{
		{"uname", "-srm"}, {"uname", "-m"}, {"hostname"}, {"hostnamectl"},
		{"uptime"}, {"lscpu"}, {"free", "-b"},
	}
	for i, wc := range wantCmds {
		if !reflect.DeepEqual((*calls)[i].argv, wc) {
			t.Errorf("cmd[%d] = %v, want %v", i, (*calls)[i].argv, wc)
		}
		if (*calls)[i].timeout != 20 {
			t.Errorf("cmd[%d] timeout = %d, want 20", i, (*calls)[i].timeout)
		}
	}
}

func TestCollectSystemInfoRcFailDefaults(t *testing.T) {
	withRun(t, []RunResult{
		rcResult(1, "", "x"), // uname 失败 → kernel 空字段
		rcResult(1, "", "x"), // uname -m
		rcResult(1, "", "x"), // hostname
		rcResult(1, "", "x"), // hostnamectl → os = {}
		rcResult(1, "", "x"), // uptime → {}
		rcResult(1, "", "x"), // lscpu → {}
		rcResult(1, "", "x"), // free → {}
	})
	got := collectSystemInfoJSON("h")
	d := dataOf(t, got)
	for _, k := range []string{"os", "uptime", "cpu", "memory"} {
		if _, ok := d[k].(map[string]any); !ok {
			t.Errorf("%s 失败时应为 {}: %v", k, d[k])
		}
	}
	if !strings.Contains(got, `"kernel":{"sysname":"","release":"","machine":""}`) {
		t.Errorf("kernel 失败形态: %s", got)
	}
}

// ---- collect_network_status ----

func ssLine(netid, state, local, peer, proc string) string {
	s := fmt.Sprintf("%s  %s  0  0  %s  %s", netid, state, local, peer)
	if proc != "" {
		s += " " + proc
	}
	return s
}

func netSteps(established string) []RunResult {
	return []RunResult{
		okResult("Netid State Recv-Q Send-Q Local-Address:Port Peer-Address:Port Process\n" + ssLine("tcp", "LISTEN", "0.0.0.0:22", "0.0.0.0:*", `users:(("sshd",pid=1))`)),
		okResult(established),
		okResult(ssLine("udp", "UNCONN", "0.0.0.0:68", "0.0.0.0:*", "")),
		okResult("lo UNKNOWN 127.0.0.1/8\neth0 UP 192.168.1.10/24"),
		okResult("default via 192.168.1.1 dev eth0"),
		okResult("Tcp: 100 inuse 5 orphan"), // sockstat
	}
}

func TestCollectNetworkStatusGolden(t *testing.T) {
	est := "Netid State Recv-Q Send-Q Local-Address:Port Peer-Address:Port Process\n" +
		ssLine("tcp", "ESTAB", "10.0.0.1:22", "10.0.0.2:5000", "")
	calls := withRun(t, netSteps(est))
	got := collectNetworkStatusJSON("h", "", 0)
	d := dataOf(t, got)
	ports, _ := d["listening_ports"].([]any)
	if len(ports) != 1 {
		t.Fatalf("listening_ports 条数错: %v", d)
	}
	p0, _ := ports[0].(map[string]any)
	if p0["local_port"] != "22" || p0["process"] == "" {
		t.Errorf("listening_ports 解析错: %v", p0)
	}
	svcs, _ := d["listening_services"].([]any)
	if len(svcs) != 1 {
		t.Fatalf("listening_services 条数错: %v", d)
	}
	// 摘要键序逐字节 port/address/protocol/process
	frag := `{"port":"22","address":"0.0.0.0","protocol":"tcp","process":"users:((\"sshd\",pid=1))"}`
	if !strings.Contains(got, frag) {
		t.Errorf("listening_services 逐字节偏离（want 含 %s）:\n%s", frag, got)
	}
	udp, _ := d["udp_connections"].([]any)
	if len(udp) != 1 {
		t.Errorf("udp_connections 错: %v", d["udp_connections"])
	}
	ifaces, _ := d["interfaces"].([]any)
	if len(ifaces) != 2 {
		t.Errorf("interfaces 错: %v", d["interfaces"])
	}
	routes, _ := d["routes"].([]any)
	if len(routes) != 1 || routes[0] != "default via 192.168.1.1 dev eth0" {
		t.Errorf("routes 错: %v", d["routes"])
	}
	if d["socket_stats"] != "Tcp: 100 inuse 5 orphan" {
		t.Errorf("socket_stats 错: %v", d["socket_stats"])
	}
	if _, has := d["interface_detail"]; has {
		t.Errorf("未指定 interface 不应有 interface_detail")
	}
	if _, has := d["port_connections"]; has {
		t.Errorf("未指定 port 不应有 port_connections")
	}
	if !reflect.DeepEqual((*calls)[1].argv, []string{"ss", "-tnp"}) {
		t.Errorf("established 命令 = %v", (*calls)[1].argv)
	}
}

func TestCollectNetworkStatusIfacePort(t *testing.T) {
	steps := netSteps("")
	steps[5] = rcResult(1, "", "x") // sockstat 失败 → ""
	steps = append(steps,
		okResult("2: eth0: <BROADCAST> mtu 1500 ..."),                        // ip addr show dev
		okResult(ssLine("tcp", "ESTAB", "10.0.0.1:22", "10.0.0.2:8080", "")), // ss sport filter
	)
	calls := withRun(t, steps)
	got := collectNetworkStatusJSON("h", "eth0", 8080)
	d := dataOf(t, got)
	if d["socket_stats"] != "" {
		t.Errorf("sockstat 失败应为空串: %v", d["socket_stats"])
	}
	if d["interface_detail"] != "2: eth0: <BROADCAST> mtu 1500 ..." {
		t.Errorf("interface_detail 错: %v", d["interface_detail"])
	}
	pc, _ := d["port_connections"].([]any)
	if len(pc) != 1 {
		t.Errorf("port_connections 错: %v", d["port_connections"])
	}
	if !reflect.DeepEqual((*calls)[6].argv, []string{"ip", "addr", "show", "dev", "eth0"}) {
		t.Errorf("interface_detail 命令 = %v", (*calls)[6].argv)
	}
	if !reflect.DeepEqual((*calls)[7].argv, []string{"ss", "-tunp", "sport", "=", ":8080"}) {
		t.Errorf("port_connections 命令 = %v", (*calls)[7].argv)
	}
}

func TestCollectNetworkStatusEstablishedCap(t *testing.T) {
	// bound 1000 行后再截 [:300]
	lines := []string{"Netid State Recv-Q Send-Q Local-Address:Port Peer-Address:Port Process"}
	for i := 0; i < 305; i++ {
		lines = append(lines, ssLine("tcp", "ESTAB", fmt.Sprintf("10.0.0.%d:%d", i%250+1, 40000+i), "10.0.0.254:443", ""))
	}
	withRun(t, netSteps(strings.Join(lines, "\n")))
	est := dataOf(t, collectNetworkStatusJSON("h", "", 0))["established_connections"].([]any)
	if len(est) != 300 {
		t.Errorf("established 条数 = %d, want 300（bound 1000 后 [:300]）", len(est))
	}
}

// ---- collect_service_info ----

func TestCollectServiceInfoGolden(t *testing.T) {
	calls := withRun(t, []RunResult{
		okResult("UNIT LOAD ACTIVE SUB DESCRIPTION\nssh.service loaded active running OpenBSD\nnginx.service loaded failed failed nginx"),
		okResult("UNIT LOAD ACTIVE SUB DESCRIPTION\nnginx.service loaded failed failed nginx"),
		okResult("UNIT FILE STATE PRESET\nssh.service enabled enabled"),
		okResult("● ssh.service - OpenBSD Secure Shell server\n     Loaded: loaded (/lib/systemd/system/ssh.service; enabled)\n     Active: active (running) since Mon 2026-09-13 10:00:00 UTC; 1h ago\n   Main PID: 800 (sshd)"),
		okResult("ssh.service\nnetwork.target"),
		okResult("2026-09-13T10:00:00+0000 h sshd[800]: Server listening\nnot-a-journal-line"),
	})
	got := collectServiceInfoJSON("h", "ssh.service")
	d := dataOf(t, got)
	if d["service_count"] != float64(2) || d["failed_count"] != float64(1) {
		t.Errorf("count 错: %v", d)
	}
	enabled, _ := d["enabled_state"].([]any)
	e0, _ := enabled[0].(map[string]any)
	if e0["unit"] != "ssh.service" || e0["state"] != "enabled" {
		t.Errorf("enabled_state 错: %v", e0)
	}
	us, _ := d["unit_status"].(map[string]any)
	if us["active"] != "active (running) since Mon 2026-09-13 10:00:00 UTC; 1h ago" || us["unit_line"] != "ssh.service - OpenBSD Secure Shell server" {
		t.Errorf("unit_status 错: %v", us)
	}
	if d["unit_abnormal"] != false {
		t.Errorf("active(running) 不应 abnormal: %v", d["unit_abnormal"])
	}
	deps, _ := d["unit_dependencies"].([]any)
	if len(deps) != 2 || deps[0] != "ssh.service" {
		t.Errorf("unit_dependencies 错: %v", d["unit_dependencies"])
	}
	logs, _ := d["unit_logs"].([]any)
	if len(logs) != 2 {
		t.Fatalf("unit_logs 条数 = %d, want 2", len(logs))
	}
	l1, _ := logs[1].(map[string]any)
	if l1["raw"] != "not-a-journal-line" || l1["source"] != "ssh.service" || l1["type"] != "service" {
		t.Errorf("unit_logs 回退条目错: %v", l1)
	}
	if !reflect.DeepEqual((*calls)[3].argv, []string{"systemctl", "status", "ssh.service", "--no-pager"}) ||
		!reflect.DeepEqual((*calls)[4].argv, []string{"systemctl", "list-dependencies", "ssh.service", "--no-pager"}) ||
		!reflect.DeepEqual((*calls)[5].argv, []string{"journalctl", "-u", "ssh.service", "-n", "50", "--no-pager", "--output=short-iso"}) {
		t.Errorf("指定单元命令序错: %v", calls)
	}
}

func TestCollectServiceInfoAbnormal(t *testing.T) {
	// status rc=3（inactive 服务）仍解析；active 不含 active/running → abnormal=true
	withRun(t, []RunResult{
		okResult(""), okResult(""), okResult(""),
		rcResult(3, "● dead.service - Dead\n     Active: failed (Result: exit-code) since Mon; 2h ago", ""),
		okResult(""), okResult(""),
	})
	d := dataOf(t, collectServiceInfoJSON("h", "dead.service"))
	if d["unit_abnormal"] != true {
		t.Errorf("failed 状态应 abnormal: %v", d["unit_abnormal"])
	}
	// 空 status（active 缺键）→ abnormal=false；空日志 unit_logs 键恒在（[]）
	withRun(t, []RunResult{okResult(""), okResult(""), okResult(""), okResult(""), okResult(""), okResult("")})
	d2 := dataOf(t, collectServiceInfoJSON("h", "x.service"))
	if d2["unit_abnormal"] != false {
		t.Errorf("空 active 不应 abnormal: %v", d2["unit_abnormal"])
	}
	logs, has := d2["unit_logs"]
	if !has {
		t.Errorf("指定 name 时 unit_logs 键应恒在: %v", d2)
	} else if l, ok := logs.([]any); !ok || len(l) != 0 {
		t.Errorf("空日志应为 []: %v", logs)
	}
	// unit_logs 键序逐字节（信封原文断言：source→ok→error→entries 之外的
	// data 层 unit_status→unit_dependencies→unit_logs 顺序）
	frag := `"unit_status":{},"unit_dependencies":[],"unit_logs":[]`
	if !strings.Contains(collectServiceInfoJSON("h", "x.service"), frag) {
		t.Errorf("unit_* 键序/形态逐字节偏离（want 含 %s）", frag)
	}
	// 不指定 name → 无 unit_* 键
	d3 := dataOf(t, collectServiceInfoJSON("h", ""))
	for _, k := range []string{"unit_status", "unit_dependencies", "unit_logs", "unit_abnormal"} {
		if _, has := d3[k]; has {
			t.Errorf("未指定 name 不应有 %s", k)
		}
	}
}

// ---- collect_process_info ----

func psHeader() string { return "  PID  PPID USER     %CPU %MEM STAT COMMAND         ARGS" }

func TestCollectProcessInfoGolden(t *testing.T) {
	calls := withRun(t, []RunResult{
		okResult(psHeader() + "\n  10     1 root     90.0  1.0 Ssl  nginx           nginx: master\n  11    10 www     10.0  0.5 S    nginx           nginx: worker\n  12     1 root      0.0  0.0 Zs   zombie-proc     [zombie-proc] <defunct>"),
		okResult("0.52 0.58 0.59 2/500 1234"),
		okResult("  10     1 Ssl   nginx\n  12     1 Zs    zombie-proc"),
	})
	got := collectProcessInfoJSON("h", "", 2)
	d := dataOf(t, got)
	top, _ := d["top_processes"].([]any)
	if len(top) != 2 {
		t.Fatalf("top_n=2 应截断到 2: %d", len(top))
	}
	p0, _ := top[0].(map[string]any)
	if p0["pid"] != "10" || p0["comm"] != "nginx" {
		t.Errorf("进程行解析错: %v", p0)
	}
	// executable = args.split()[0]
	if p0["executable"] != "nginx:" {
		t.Errorf("executable 应取 args 首词: %v", p0["executable"])
	}
	if d["total_count"] != float64(3) {
		t.Errorf("total_count 错: %v", d["total_count"])
	}
	zombies, _ := d["zombies"].([]any)
	if len(zombies) != 1 || !strings.Contains(zombies[0].(string), "Zs") {
		t.Errorf("zombies 错: %v", zombies)
	}
	if d["zombie_count"] != float64(1) {
		t.Errorf("zombie_count 错: %v", d["zombie_count"])
	}
	load, _ := d["load_average"].([]any)
	if len(load) != 5 || load[0] != "0.52" {
		t.Errorf("load_average 错: %v", load)
	}
	if !reflect.DeepEqual((*calls)[0].argv, []string{"ps", "-eo", "pid,ppid,user,pcpu,pmem,stat,comm,args", "--sort=-pcpu"}) {
		t.Errorf("ps 命令 = %v", (*calls)[0].argv)
	}
	if !reflect.DeepEqual((*calls)[2].argv, []string{"ps", "-eo", "pid,ppid,stat,comm"}) {
		t.Errorf("all_ps 命令 = %v", (*calls)[2].argv)
	}
}

func TestCollectProcessInfoNameFilter(t *testing.T) {
	withRun(t, []RunResult{
		okResult(psHeader() + "\n  10     1 root     1.0  1.0 Ssl  nginx           nginx: master\n  11     1 root     0.5  0.5 Ss   sshd            /usr/sbin/sshd -D"),
		okResult("0 0 0 1/1 1"),
		okResult(""),
	})
	got := collectProcessInfoJSON("h", "NGIN", 30)
	top := dataOf(t, got)["top_processes"].([]any)
	if len(top) != 1 {
		t.Fatalf("name 过滤（大小写不敏感、comm/args 子串）错: %v", top)
	}
	if p0 := top[0].(map[string]any); p0["pid"] != "10" {
		t.Errorf("过滤命中错: %v", p0)
	}
	// args 单词形态 executable = args 本身；top_n 越上限 clamp 500
	withRun(t, []RunResult{
		okResult(psHeader() + "\n  99     1 root     0.0  0.0 S    init            init"),
		okResult(""), okResult(""),
	})
	p := dataOf(t, collectProcessInfoJSON("h", "", 9999))["top_processes"].([]any)[0].(map[string]any)
	if p["executable"] != "init" {
		t.Errorf("executable 单词 args: %v", p)
	}
}

// ---- collect_filesystem ----

func TestCollectFilesystemPathInvalid(t *testing.T) {
	withRun(t, nil)
	got := collectFilesystemJSON("h", "etc/passwd", true, true)
	want := `{"success":false,"message":"path 参数非法","error":"path 必须为绝对路径，实际: 'etc/passwd'"}`
	if got != want {
		t.Errorf("path 非法信封逐字节:\n got %s\nwant %s", got, want)
	}
}

func TestCollectFilesystemGolden(t *testing.T) {
	statLine := "/srv | root | root | 4096 | drwxr-xr-x | directory | a | b | c"
	calls := withRun(t, []RunResult{
		okResult(statLine),
		okResult("total 8\ndrwxr-xr-x 2 root root 4096 Sep 13 10:00 ."),
		okResult("/etc/passwd | root | root | 1200 | -rw-r--r-- | regular file | a | b | c"),
		okResult("4755 root root 200 /usr/bin/sudo"), // find / -xdev -perm -4000 -printf '%m %u %g %s %p'
		okResult(""),
	})
	got := collectFilesystemJSON("h", "/srv", true, true)
	d := dataOf(t, got)
	fi, _ := d["file_info"].(map[string]any)
	if fi["name"] != "/srv" || fi["permissions"] != "drwxr-xr-x" {
		t.Errorf("file_info 错: %v", fi)
	}
	// ls -la 解析用缺省参数（base_path="" → 无 path 键；skip_dots=false → "." 保留）
	listing, _ := d["directory_listing"].([]any)
	if len(listing) != 1 {
		t.Fatalf("directory_listing 条数错: %v", listing)
	}
	l0 := listing[0].(map[string]any)
	if l0["name"] != "." {
		t.Errorf("ls -la 解析（base_path=''）错: %v", l0)
	}
	if _, has := l0["path"]; has {
		t.Errorf("base_path='' 时不应有 path 键: %v", l0)
	}
	keys, _ := d["key_config_files"].([]any)
	if len(keys) != 1 || keys[0].(map[string]any)["name"] != "/etc/passwd" {
		t.Errorf("key_config_files 错: %v", keys)
	}
	suid, _ := d["suid_files"].([]any)
	if len(suid) != 1 || suid[0].(map[string]any)["path"] != "/usr/bin/sudo" ||
		suid[0].(map[string]any)["permissions"] != "4755" {
		t.Errorf("suid_files 错: %v", suid)
	}
	if _, has := d["world_writable_files"]; !has {
		t.Errorf("scan_world_writable=true 应有 world_writable_files 键")
	}
	if !reflect.DeepEqual((*calls)[0].argv, []string{"stat", "-c", "%n|%U|%G|%s|%A|%F|%x|%y|%z", "/srv"}) {
		t.Errorf("stat 命令 = %v", (*calls)[0].argv)
	}
	if !reflect.DeepEqual((*calls)[2].argv[:2], []string{"stat", "-c"}) || len((*calls)[2].argv) != 9 {
		t.Errorf("关键文件 stat = %v", (*calls)[2].argv)
	}
	// SUID find：-xdev -perm -4000 -printf（格式串以真实换行结尾）、timeout 60
	if !reflect.DeepEqual((*calls)[3].argv, []string{"find", "/", "-xdev", "-type", "f", "-perm", "-4000", "-printf", "%m %u %g %s %p\n"}) {
		t.Errorf("suid find = %v", (*calls)[3].argv)
	}
	printfArg := (*calls)[3].argv[len((*calls)[3].argv)-1]
	if printfArg[len(printfArg)-1] != '\n' {
		t.Errorf("-printf 格式串应以真实换行结尾: %q", printfArg)
	}
	if (*calls)[3].timeout != 60 {
		t.Errorf("suid find timeout = %d, want 60", (*calls)[3].timeout)
	}
	if (*calls)[4].timeout != 20 {
		t.Errorf("world-writable timeout = %d, want 20（默认）", (*calls)[4].timeout)
	}
}

func TestCollectFilesystemStatFail(t *testing.T) {
	withRun(t, []RunResult{
		rcResult(1, "", "No such file or directory"),
		okResult(""),
		okResult(""),
		okResult(""),
		okResult(""),
	})
	d := dataOf(t, collectFilesystemJSON("h", "/no/such", false, false))
	fi, _ := d["file_info"].(map[string]any)
	if fi["error"] != "No such file or directory" {
		t.Errorf("stat 失败 file_info 应为 {error: stderr}: %v", fi)
	}
	if _, has := d["suid_files"]; has {
		t.Errorf("scan_suid=false 不应有 suid_files")
	}
	if _, has := d["world_writable_files"]; has {
		t.Errorf("scan_world_writable=false 不应有 world_writable_files")
	}
}

// ---- collect_storage ----

func TestCollectStorageGolden(t *testing.T) {
	calls := withRun(t, []RunResult{
		okResult(`NAME="sda" TYPE="disk" SIZE="100" MOUNTPOINT="" FSTYPE="" RM="0" RO="0" MODEL="QEMU"` + "\n" + `NAME="sda1" TYPE="part" SIZE="100" MOUNTPOINT="/boot" FSTYPE="ext4" RM="0" RO="0" MODEL=""`),
		okResult("Filesystem Size Used Avail Use% Mounted on\n/dev/sda1  99G  10G  84G  11% /"),
		okResult("/dev/sda1 on /boot type ext4 (rw,relatime)"),
		okResult("/dev/sda1 /boot ext4 defaults 0 0"),
	})
	got := collectStorageJSON("h", "")
	d := dataOf(t, got)
	blk, _ := d["block_devices"].([]any)
	if len(blk) != 2 {
		t.Fatalf("block_devices 条数错: %v", blk)
	}
	b0 := blk[0].(map[string]any)
	if b0["NAME"] != "sda" || b0["TYPE"] != "disk" {
		t.Errorf("lsblk 解析错: %v", b0)
	}
	parts, _ := d["partitions"].([]any)
	if len(parts) != 1 || parts[0].(map[string]any)["NAME"] != "sda1" {
		t.Errorf("partitions（TYPE=part 过滤）错: %v", parts)
	}
	df, _ := d["filesystem_usage"].([]any)
	d0 := df[0].(map[string]any)
	if d0["filesystem"] != "/dev/sda1" || d0["mount_point"] != "/" || d0["use_rate"] != "11%" {
		t.Errorf("df 解析错: %v", d0)
	}
	mounts, _ := d["mounts"].([]any)
	m0 := mounts[0].(map[string]any)
	if m0["device"] != "/dev/sda1" || m0["mount_point"] != "/boot" {
		t.Errorf("mount 解析错: %v", m0)
	}
	fstab, _ := d["fstab"].([]any)
	if len(fstab) != 1 {
		t.Errorf("fstab 错: %v", fstab)
	}
	if _, has := d["device_detail"]; has {
		t.Errorf("未指定 device 不应有 device_detail")
	}
	if !reflect.DeepEqual((*calls)[0].argv, []string{"lsblk", "-b", "-P", "-o", "NAME,TYPE,SIZE,MOUNTPOINT,FSTYPE,RM,RO,MODEL"}) {
		t.Errorf("lsblk 命令 = %v", (*calls)[0].argv)
	}
	if !reflect.DeepEqual((*calls)[2].argv, []string{"mount"}) {
		t.Errorf("mount 命令 = %v", (*calls)[2].argv)
	}
}

func TestCollectStorageDeviceDetail(t *testing.T) {
	calls := withRun(t, []RunResult{
		okResult(""), okResult(""), okResult(""), okResult(""),
		okResult(`NAME="sda" TYPE="disk" SIZE="100" MOUNTPOINT="" FSTYPE="" RM="0" RO="0" MODEL="X"`),
	})
	got := collectStorageJSON("h", "sda")
	d := dataOf(t, got)
	dd, _ := d["device_detail"].([]any)
	if len(dd) != 1 || dd[0].(map[string]any)["MODEL"] != "X" {
		t.Errorf("device_detail 错: %v", dd)
	}
	if !reflect.DeepEqual((*calls)[4].argv, []string{"lsblk", "-b", "-P", "-o", "NAME,TYPE,SIZE,MOUNTPOINT,FSTYPE,RM,RO,MODEL", "sda"}) {
		t.Errorf("device lsblk = %v", (*calls)[4].argv)
	}
}

// ---- read_file / tail_file（预检三连共用）----

func TestReadFileGolden(t *testing.T) {
	calls := withRun(t, []RunResult{
		okResult(""),             // test -f
		okResult("ASCII text"),   // file -b
		okResult("12"),           // stat -c %s
		okResult("l1\nl2\nl3\n"), // sed -n 2,4p
	})
	got := readFileJSON("h", "/tmp/a.log", 2, 4, 200)
	d := dataOf(t, got)
	if d["path"] != "/tmp/a.log" || d["exists"] != true || d["total_returned"] != float64(3) {
		t.Errorf("read data 错: %v", d)
	}
	lr, _ := d["line_range"].(map[string]any)
	// end = sl + total_returned - 1
	if lr["start"] != float64(2) || lr["end"] != float64(4) {
		t.Errorf("line_range 错: %v", lr)
	}
	if d["truncated"] != false {
		t.Errorf("truncated 错: %v", d["truncated"])
	}
	if d["content"] != "l1\nl2\nl3" {
		t.Errorf("content（run 层 strip 尾换行）错: %v", d["content"])
	}
	if !reflect.DeepEqual((*calls)[3].argv, []string{"sed", "-n", "2,4p", "/tmp/a.log"}) {
		t.Errorf("sed 命令 = %v", (*calls)[3].argv)
	}
	if !strings.Contains(got, `"message":"file content read"`) {
		t.Errorf("message 错: %s", got)
	}
}

func TestReadFileRangeNormalize(t *testing.T) {
	calls := withRun(t, []RunResult{okResult(""), okResult("ASCII text"), okResult("1"), okResult("")})
	// end_line=0（< sl）→ default sl+ml-1；再 min(el, sl+ml-1)
	readFileJSON("h", "/f", 5, 0, 200)
	if !reflect.DeepEqual((*calls)[3].argv, []string{"sed", "-n", "5,204p", "/f"}) {
		t.Errorf("el 归一（end<sl → default）= %v", (*calls)[3].argv)
	}
	// 无 start/end（0 = 未传）→ 1..200
	calls = withRun(t, []RunResult{okResult(""), okResult("ASCII text"), okResult("1"), okResult("")})
	readFileJSON("h", "/f", 0, 0, 200)
	if !reflect.DeepEqual((*calls)[3].argv, []string{"sed", "-n", "1,200p", "/f"}) {
		t.Errorf("默认行范围 = %v", (*calls)[3].argv)
	}
	// el 超大 → clamp 到 sl+ml-1；ml 超上限 clamp 500
	calls = withRun(t, []RunResult{okResult(""), okResult("ASCII text"), okResult("1"), okResult("")})
	readFileJSON("h", "/f", 1, 10_000_000, 10_000)
	if !reflect.DeepEqual((*calls)[3].argv, []string{"sed", "-n", "1,500p", "/f"}) {
		t.Errorf("ml/el clamp = %v", (*calls)[3].argv)
	}
}

func TestReadFilePrecheckErrors(t *testing.T) {
	// 1) test -f 失败
	withRun(t, []RunResult{rcResult(1, "", "")})
	want := `{"success":false,"message":"file not found or not a regular file","error":"path: /no/such.txt"}`
	if got := readFileJSON("h", "/no/such.txt", 0, 0, 200); got != want {
		t.Errorf("预检一逐字节:\n got %s\nwant %s", got, want)
	}
	// 2) file 失败
	withRun(t, []RunResult{okResult(""), rcResult(1, "", "x")})
	want = `{"success":false,"message":"cannot determine file type","error":"path: /f, file command failed"}`
	if got := readFileJSON("h", "/f", 0, 0, 200); got != want {
		t.Errorf("预检二逐字节:\n got %s\nwant %s", got, want)
	}
	// 2b) file 输出为空
	withRun(t, []RunResult{okResult(""), okResult("")})
	if got := readFileJSON("h", "/f", 0, 0, 200); got != want {
		t.Errorf("预检二（空输出）逐字节:\n got %s\nwant %s", got, want)
	}
	// 3) 二进制
	withRun(t, []RunResult{okResult(""), okResult("ELF 64-bit LSB executable, x86-64")})
	want = `{"success":false,"message":"Binary file not supported","error":"path: /bin/ls, type: ELF 64-bit LSB executable, x86-64"}`
	if got := readFileJSON("h", "/bin/ls", 0, 0, 200); got != want {
		t.Errorf("预检三逐字节:\n got %s\nwant %s", got, want)
	}
	// 4) 超限
	withRun(t, []RunResult{okResult(""), okResult("ASCII text"), okResult("104857601")})
	want = `{"success":false,"message":"File too large","error":"path: /tmp/big.log, size: 104857601 bytes, limit: 104857600 bytes"}`
	if got := readFileJSON("h", "/tmp/big.log", 0, 0, 200); got != want {
		t.Errorf("预检四逐字节:\n got %s\nwant %s", got, want)
	}
	// 4b) stat 输出非数字
	withRun(t, []RunResult{okResult(""), okResult("ASCII text"), okResult("abc")})
	want = `{"success":false,"message":"cannot determine file size","error":"path: /f, stat output: 'abc'"}`
	if got := readFileJSON("h", "/f", 0, 0, 200); got != want {
		t.Errorf("预检（非法 size）逐字节:\n got %s\nwant %s", got, want)
	}
	// rc=None（执行器异常）同样拒绝
	withRun(t, []RunResult{nilResult("", "")})
	if got := readFileJSON("h", "/f", 0, 0, 200); got != want0() {
		t.Errorf("预检 rc=None 应拒绝: %s", got)
	}
}

// want0 预检一的信封（test -f 失败路径，/f 形态）。
func want0() string {
	return `{"success":false,"message":"file not found or not a regular file","error":"path: /f"}`
}

// ---- file 命令缺失降级（Alpine/BusyBox 最小镜像常态）----

func TestReadFileDegradedNoFileCmd(t *testing.T) {
	calls := withRun(t, []RunResult{
		okResult(""),                             // test -f
		rcResult(127, "", "sh: file: not found"), // file -b（远端缺失）
		okResult("NAME=\"Alpine Linux\"\n"),      // head -c 8192 探头
		okResult("20"),                           // stat -c %s
		okResult("NAME=\"Alpine Linux\"\n"),      // sed -n
	})
	got := readFileJSON("h", "/etc/os-release", 0, 0, 200)
	d := dataOf(t, got)
	if d["exists"] != true || d["content"] != "NAME=\"Alpine Linux\"" {
		t.Errorf("降级读取 data 错: %v", d)
	}
	if !reflect.DeepEqual((*calls)[2].argv, []string{"head", "-c", "8192", "/etc/os-release"}) {
		t.Errorf("降级 head 探头 = %v", (*calls)[2].argv)
	}
	if !strings.Contains(got, `"message":"file content read"`) {
		t.Errorf("message 错: %s", got)
	}
}

func TestReadFileDegradedLocalENOENT(t *testing.T) {
	// 本地 exec ENOENT：rc=None + "command not found" stderr 前缀 → 同样降级。
	withRun(t, []RunResult{
		okResult(""),
		nilResult("", `command not found: exec: "file": executable file not found in $PATH`),
		okResult("text"),
		okResult("1"),
		okResult("hello\n"),
	})
	got := readFileJSON("h", "/f", 0, 0, 200)
	if !strings.Contains(got, `"message":"file content read"`) {
		t.Errorf("本地 ENOENT 应降级读取: %s", got)
	}
}

func TestReadFileDegradedBinaryRejected(t *testing.T) {
	// 降级探头：文件头含 NUL → Binary 拒绝（信封形态新钉点）。
	withRun(t, []RunResult{
		okResult(""),
		rcResult(127, "", "sh: file: not found"),
		okResult("\x7fELF\x02\x01\x01\x00"),
	})
	want := `{"success":false,"message":"Binary file not supported","error":"path: /bin/ls, type: binary (NUL byte in first 8192 bytes; file command unavailable)"}`
	if got := readFileJSON("h", "/bin/ls", 0, 0, 200); got != want {
		t.Errorf("降级二进制逐字节:\n got %s\nwant %s", got, want)
	}
}

func TestReadFileDegradedContentNULGuard(t *testing.T) {
	// 探头头部干净、整读内容含 NUL → 读取后复扫兜底拒绝。
	withRun(t, []RunResult{
		okResult(""),
		rcResult(127, "", ""),
		okResult("clean head"),
		okResult("100"),
		okResult("text\x00more"),
	})
	want := `{"success":false,"message":"Binary file not supported","error":"path: /f, type: binary (NUL byte in content; file command unavailable)"}`
	if got := readFileJSON("h", "/f", 0, 0, 200); got != want {
		t.Errorf("内容 NUL 兜底逐字节:\n got %s\nwant %s", got, want)
	}
}

func TestReadFileFileCmdOtherFailuresKept(t *testing.T) {
	// file rc=1 / 探测类 rc=None（非缺命令）维持原 SError 契约，不得误降级。
	withRun(t, []RunResult{okResult(""), rcResult(1, "", "x")})
	want := `{"success":false,"message":"cannot determine file type","error":"path: /f, file command failed"}`
	if got := readFileJSON("h", "/f", 0, 0, 200); got != want {
		t.Errorf("rc=1 契约保持:\n got %s\nwant %s", got, want)
	}
	withRun(t, []RunResult{okResult(""), nilResult("", "host h 不可达: SSH 端口 22 连接失败 (refused)")})
	if got := readFileJSON("h", "/f", 0, 0, 200); got != want {
		t.Errorf("传输错误契约保持:\n got %s\nwant %s", got, want)
	}
}

func TestTailFileDegradedNoFileCmd(t *testing.T) {
	calls := withRun(t, []RunResult{
		okResult(""),          // test -f
		rcResult(127, "", ""), // file 缺失
		okResult("a\nb\n"),    // head 探头
		okResult("10"),        // stat
		okResult("a\nb\n"),    // tail
	})
	got := tailFileJSON("h", "/f", 2)
	d := dataOf(t, got)
	if d["lines"] != float64(2) {
		t.Errorf("降级 tail data 错: %v", d)
	}
	if !reflect.DeepEqual((*calls)[2].argv, []string{"head", "-c", "8192", "/f"}) {
		t.Errorf("tail 降级探头 = %v", (*calls)[2].argv)
	}
	if !strings.Contains(got, `"message":"file tail read"`) {
		t.Errorf("message 错: %s", got)
	}
}

func TestGrepFileDegradedNoFileCmd(t *testing.T) {
	calls := withRun(t, []RunResult{
		okResult(""),          // test -f
		rcResult(127, "", ""), // file 缺失
		okResult("root:x:0"),  // head 探头
		okResult("50"),        // stat
		okResult("1:root:x:0:0:root:/root:/bin/ash"),
	})
	got := grepFileJSON("h", "/etc/passwd", "root", false, 0, 100)
	d := dataOf(t, got)
	if d["matched"] != true || d["match_count"] != float64(1) {
		t.Errorf("降级 grep data 错: %v", d)
	}
	if !reflect.DeepEqual((*calls)[4].argv, []string{"grep", "-m", "100", "-n", "--", "root", "/etc/passwd"}) {
		t.Errorf("grep 命令 = %v", (*calls)[4].argv)
	}
	if !strings.Contains(got, `"message":"grep completed"`) {
		t.Errorf("message 错: %s", got)
	}
}

func TestReadFilePathInvalid(t *testing.T) {
	withRun(t, nil)
	want := `{"success":false,"message":"path 参数非法","error":"path 必须为绝对路径，实际: 'rel/path'"}`
	if got := readFileJSON("h", "rel/path", 0, 0, 200); got != want {
		t.Errorf("path 非法逐字节:\n got %s\nwant %s", got, want)
	}
}

func TestTailFileAllowLarge(t *testing.T) {
	calls := withRun(t, []RunResult{
		okResult(""), okResult("ASCII text"), okResult("104857601"), // >100MB
		okResult("last line\n"),
	})
	got := tailFileJSON("h", "/var/log/huge.log", 5)
	d := dataOf(t, got)
	if d["path"] != "/var/log/huge.log" || d["lines"] != float64(1) || d["truncated"] != false {
		t.Errorf("tail data 错: %v", d)
	}
	if !reflect.DeepEqual((*calls)[3].argv, []string{"tail", "-n", "5", "/var/log/huge.log"}) {
		t.Errorf("tail 命令 = %v", (*calls)[3].argv)
	}
	if !strings.Contains(got, `"message":"file tail read"`) {
		t.Errorf("message 错: %s", got)
	}
	// read_file 同文件应拒绝（allow_large=false；独立 steps 走完整预检三连）
	withRun(t, []RunResult{okResult(""), okResult("ASCII text"), okResult("104857601")})
	got2 := readFileJSON("h", "/var/log/huge.log", 0, 0, 200)
	if !strings.Contains(got2, `"message":"File too large"`) {
		t.Errorf("read_file 超 100MB 应拒绝: %s", got2)
	}
}

func TestTailFileLinesClamp(t *testing.T) {
	calls := withRun(t, []RunResult{okResult(""), okResult("ASCII text"), okResult("1"), okResult("a\nb\n")})
	tailFileJSON("h", "/f", 99999) // clamp 到 1000
	if !reflect.DeepEqual((*calls)[3].argv, []string{"tail", "-n", "1000", "/f"}) {
		t.Errorf("lines clamp = %v", (*calls)[3].argv)
	}
	calls = withRun(t, []RunResult{okResult(""), okResult("ASCII text"), okResult("1"), okResult("a\nb\n")})
	tailFileJSON("h", "/f", 0) // <1 → default 200
	if !reflect.DeepEqual((*calls)[3].argv, []string{"tail", "-n", "200", "/f"}) {
		t.Errorf("lines 下限回退 = %v", (*calls)[3].argv)
	}
}

// ---- grep_file ----

func TestGrepFileGolden(t *testing.T) {
	calls := withRun(t, []RunResult{
		okResult(""),           // test -f
		okResult("ASCII text"), // file -b
		okResult("20"),         // stat -c %s
		// grep 输出：组 1 两个匹配共享边界上下文，组 2 单匹配双行 after
		okResult("1:alpha line\n2-context a\n3:beta line\n--\n9:gamma line\n10-after a\n11-after b"),
	})
	got := grepFileJSON("h", "/tmp/app.log", "line", true, 1, 100)
	d := dataOf(t, got)
	if d["matched"] != true || d["match_count"] != float64(3) {
		t.Fatalf("matched/count 错: %v", d)
	}
	results, _ := d["results"].([]any)
	r0 := results[0].(map[string]any)
	if r0["line_number"] != float64(1) || r0["content"] != "alpha line" {
		t.Errorf("匹配行错: %v", r0)
	}
	if !reflect.DeepEqual(r0["context_after"], []any{"context a"}) {
		t.Errorf("context_after 错: %v", r0["context_after"])
	}
	r1 := results[1].(map[string]any)
	if !reflect.DeepEqual(r1["context_before"], []any{"context a"}) || r1["line_number"] != float64(3) {
		t.Errorf("第二匹配 before 错: %v", r1)
	}
	r2 := results[2].(map[string]any)
	if !reflect.DeepEqual(r2["context_after"], []any{"after a", "after b"}) {
		t.Errorf("组 2 after 错: %v", r2)
	}
	if !reflect.DeepEqual((*calls)[3].argv, []string{"grep", "-m", "100", "-n", "-C", "1", "-i", "--", "line", "/tmp/app.log"}) {
		t.Errorf("grep 命令 = %v", (*calls)[3].argv)
	}
	if (*calls)[3].timeout != 60 {
		t.Errorf("grep timeout = %d, want 60", (*calls)[3].timeout)
	}
}

func TestGrepCommandVariants(t *testing.T) {
	calls := withRun(t, []RunResult{okResult(""), okResult("ASCII text"), okResult("1"), okResult("5:x")})
	grepFileJSON("h", "/f", "Err", false, 0, 7)
	// ctx=0 无 -C；ignore_case=false 无 -i
	if !reflect.DeepEqual((*calls)[3].argv, []string{"grep", "-m", "7", "-n", "--", "Err", "/f"}) {
		t.Errorf("grep 变体命令 = %v", (*calls)[3].argv)
	}
}

func TestGrepFileNoMatch(t *testing.T) {
	withRun(t, []RunResult{okResult(""), okResult("ASCII text"), okResult("1"), rcResult(1, "", "")})
	want := `{"success":true,"message":"grep completed, no matches","data":{"path":"/f","keyword":"zzz","matched":false,"match_count":0,"results":[]}}`
	if got := grepFileJSON("h", "/f", "zzz", true, 3, 100); got != want {
		t.Errorf("grep 空结果逐字节:\n got %s\nwant %s", got, want)
	}
	// rc=0 但输出空白 → 同 no-match 形态
	withRun(t, []RunResult{okResult(""), okResult("ASCII text"), okResult("1"), okResult("")})
	if got := grepFileJSON("h", "/f", "zzz", true, 3, 100); got != want {
		t.Errorf("grep 空输出逐字节:\n got %s\nwant %s", got, want)
	}
}

func TestGrepFileErrors(t *testing.T) {
	// rc>1 → SError
	withRun(t, []RunResult{okResult(""), okResult("ASCII text"), okResult("1"), rcResult(2, "", "grep: /f: No such file")})
	want := `{"success":false,"message":"grep failed","error":"grep: /f: No such file"}`
	if got := grepFileJSON("h", "/f", "x", true, 3, 100); got != want {
		t.Errorf("grep rc=2 逐字节:\n got %s\nwant %s", got, want)
	}
	// keyword 空 → SError（不触达 executor）
	calls := withRun(t, nil)
	want = `{"success":false,"message":"keyword 参数非法","error":"keyword 不能为空"}`
	if got := grepFileJSON("h", "/f", "   ", true, 3, 100); got != want {
		t.Errorf("keyword 空逐字节:\n got %s\nwant %s", got, want)
	}
	if len(*calls) != 0 {
		t.Errorf("keyword 校验失败不应执行命令: %v", *calls)
	}
	// keyword >512 截断
	calls = withRun(t, []RunResult{okResult(""), okResult("ASCII text"), okResult("1"), okResult("1:x")})
	grepFileJSON("h", "/f", strings.Repeat("k", 600), true, 3, 100)
	if got := (*calls)[3].argv[8]; len([]rune(got)) != 512 {
		t.Errorf("keyword 应截断 512: %d", len([]rune(got)))
	}
}

// ---- list_directory ----

func TestListDirectoryNonRecursive(t *testing.T) {
	calls := withRun(t, []RunResult{
		okResult(""), // test -d
		okResult("total 12\ndrwxr-xr-x 3 root root 4096 Sep 13 10:00 .\n-rw-r--r-- 1 root root  100 Sep 13 10:00 a.txt\ndrwxr-xr-x 2 root root 4096 Sep 13 10:00 sub"),
	})
	got := listDirectoryJSON("h", "/srv/app", false, 2, 500)
	d := dataOf(t, got)
	if d["path"] != "/srv/app" || d["recursive"] != false || d["depth"] != float64(1) {
		t.Errorf("list data 错: %v", d)
	}
	// skip_dots=true 剔除 "." → a.txt + sub 共 2 条
	if d["entry_count"] != float64(2) || d["truncated"] != false {
		t.Errorf("entry_count/truncated 错: %v", d)
	}
	entries, _ := d["entries"].([]any)
	e0 := entries[0].(map[string]any)
	if e0["name"] != "a.txt" || e0["path"] != "/srv/app/a.txt" || e0["type"] != "file" || e0["mtime"] != "Sep 13 10:00" {
		t.Errorf("entries 解析错: %v", e0)
	}
	if !reflect.DeepEqual((*calls)[1].argv, []string{"ls", "-la", "/srv/app"}) {
		t.Errorf("ls 命令 = %v", (*calls)[1].argv)
	}
	if (*calls)[1].timeout != 20 {
		t.Errorf("非递归 ls timeout = %d, want 20", (*calls)[1].timeout)
	}
}

func TestListDirectoryRecursive(t *testing.T) {
	calls := withRun(t, []RunResult{
		okResult(""),
		okResult("168  12345 drwxr-xr-x  2 root root 4096 Sep 13 10:00 /srv/app\n169  100 -rw-r--r--  1 root root  100 Sep 13 10:00 /srv/app/a.txt"),
	})
	got := listDirectoryJSON("h", "/srv/app", true, 3, 500)
	d := dataOf(t, got)
	if d["recursive"] != true || d["depth"] != float64(3) {
		t.Errorf("recursive/depth 错: %v", d)
	}
	entries, _ := d["entries"].([]any)
	if len(entries) != 2 {
		t.Fatalf("find -ls 条数错: %v", entries)
	}
	e1 := entries[1].(map[string]any)
	if e1["name"] != "a.txt" || e1["permission"] != "-rw-r--r--" || e1["mtime"] != "Sep 13 10:00" {
		t.Errorf("find -ls 解析错: %v", e1)
	}
	if !reflect.DeepEqual((*calls)[1].argv, []string{"find", "/srv/app", "-maxdepth", "3", "-ls"}) {
		t.Errorf("find 命令 = %v", (*calls)[1].argv)
	}
	if (*calls)[1].timeout != 60 {
		t.Errorf("find timeout = %d, want 60", (*calls)[1].timeout)
	}
}

func TestListDirectoryTruncateAndMissing(t *testing.T) {
	// max_entries 截断（"." 被 skip_dots 剔除 → 3 条截到 2）
	withRun(t, []RunResult{
		okResult(""),
		okResult("total 4\ndrwxr-xr-x 2 root root 4096 Sep 13 10:00 .\n-rw-r--r-- 1 root root 1 Sep 13 10:00 a\n-rw-r--r-- 1 root root 1 Sep 13 10:00 b\n-rw-r--r-- 1 root root 1 Sep 13 10:00 c"),
	})
	d := dataOf(t, listDirectoryJSON("h", "/d", false, 2, 2))
	if d["entry_count"] != float64(2) || d["truncated"] != true {
		t.Errorf("max_entries 截断错: %v", d)
	}
	// test -d 失败
	withRun(t, []RunResult{rcResult(1, "", "")})
	want := `{"success":false,"message":"directory not found","error":"path: /no/such"}`
	if got := listDirectoryJSON("h", "/no/such", false, 2, 500); got != want {
		t.Errorf("directory not found 逐字节:\n got %s\nwant %s", got, want)
	}
}

// ---- security_inspection ----

func TestSecurityInspectionGolden(t *testing.T) {
	withRun(t, nil) // 全部命令兜底空输出 rc=0
	got := securityInspectionJSON("h")
	if !strings.Contains(got, `"message":"security inspection completed"`) {
		t.Fatalf("message 错: %s", got)
	}
	d := dataOf(t, got)
	wantOrder := []string{"system_info", "network_status", "services", "processes", "filesystem", "storage", "security_logs"}
	last := -1
	for _, k := range wantOrder {
		v, ok := d[k].(map[string]any)
		if !ok {
			t.Fatalf("section %s 形态错", k)
		}
		if v["success"] != true {
			t.Errorf("section %s 应为 SOK 信封: %v", k, v)
		}
		idx := strings.Index(got, `"`+k+`"`)
		if idx < last {
			t.Errorf("section 键序偏离: %s 出现在前节之前", k)
		}
		last = idx
	}
}

func TestSecurityInspectionSubsectionFail(t *testing.T) {
	// services 子项（systemctl 命令）触发 panic → SFail 逐字，其余照常
	withRun(t, nil) // 假 executor 打底（隔离真实执行）
	orig := runFn
	runFn = func(host string, argv []string, timeout int) RunResult {
		if len(argv) > 0 && argv[0] == "systemctl" {
			panic(errors.New("boom"))
		}
		return orig(host, argv, timeout)
	}
	t.Cleanup(func() { runFn = orig })
	got := securityInspectionJSON("h")
	d := dataOf(t, got)
	if _, ok := d["services"].(map[string]any); !ok {
		t.Fatalf("services section 形态错: %s", got)
	}
	// SFail 信封逐字节（RawMessage 原样嵌入，信封原文断言）
	if !strings.Contains(got, `{"success":false,"message":"subsection services failed: boom","data":{}}`) {
		t.Errorf("subsection SFail 逐字节偏离:\n%s", got)
	}
	if d["system_info"].(map[string]any)["success"] != true {
		t.Errorf("其余子项不应受影响")
	}
}

// ---- Register / manifest 单源 / schema required ----
//
// 注意：serverkit 注册表按 server 名累积追加，本测试包只对 "security-assistant"
// 做一次 Build（工具数/required/manifest 三断言合一），其余测试直调 payload 与
// handler 构造函数，不经 Build。

func TestRegisterAndManifest(t *testing.T) {
	srv := serverkit.Build("security-assistant", "0.1.0", Register)
	if srv == nil {
		t.Fatal("Build 返回 nil")
	}
	metas := serverkit.Tools("security-assistant")
	wantNames := []string{
		"collect_security_logs", "collect_system_info", "collect_network_status",
		"collect_service_info", "collect_process_info", "collect_filesystem",
		"collect_storage", "read_file", "tail_file", "grep_file",
		"list_directory", "security_inspection",
	}
	if len(metas) != len(wantNames) {
		t.Fatalf("注册工具数 = %d, want %d", len(metas), len(wantNames))
	}
	for i, m := range metas {
		if m.Name != wantNames[i] {
			t.Errorf("metas[%d] = %q, want %q", i, m.Name, wantNames[i])
		}
		if strings.TrimSpace(m.Desc) == "" {
			t.Errorf("%s 描述为空", wantNames[i])
		}
	}
	// required 集对齐 FastMCP（对拍 tools/list 归一面只比 names+required）
	reqs := map[string][]string{}
	for _, tl := range srv.ListTools() {
		b, _ := json.Marshal(tl.Tool.InputSchema)
		var sch struct {
			Required []string `json:"required"`
		}
		_ = json.Unmarshal(b, &sch)
		reqs[tl.Tool.Name] = sch.Required
	}
	wantReq := map[string][]string{
		"collect_security_logs":  {"host"},
		"collect_system_info":    {"host"},
		"collect_network_status": {"host"},
		"collect_service_info":   {"host"},
		"collect_process_info":   {"host"},
		"collect_filesystem":     {"host"},
		"collect_storage":        {"host"},
		"read_file":              {"host", "path"},
		"tail_file":              {"host", "path"},
		"grep_file":              {"host", "path", "keyword"},
		"list_directory":         {"host", "path"},
		"security_inspection":    {"host"},
	}
	for name, wr := range wantReq {
		got := reqs[name]
		if len(got) != len(wr) {
			t.Errorf("%s required = %v, want %v", name, got, wr)
			continue
		}
		for i := range wr {
			if got[i] != wr[i] {
				t.Errorf("%s required = %v, want %v", name, got, wr)
			}
		}
	}
	// manifest 单源互检已上移 manifest 包测试（catalog 组合根：server 测试不反向引用 manifest）。
}

// ---- BusyBox 最小镜像降级（2026-10-07 生产实弹：ps --sort/ss/ip -br 三处不支持，
//      collect_process_info total_count 恒 0、collect_network_status 采集面全空）----

func TestCollectProcessInfoBusyBoxFallback(t *testing.T) {
	// 生产实态：-eo + --sort 主查询失败 → BSD -Ao 中间形同败（BusyBox 无 -A）→
	// 落 BusyBox 最小形；无 sort 的 allPs 反而成功 → allPs 不重跑。
	calls := withRun(t, []RunResult{
		rcResult(127, "", "ps: unrecognized option: sort=-pcpu"), // ps -eo --sort
		okResult("0.52 0.58 0.59 2/500 1234"),                    // loadavg
		okResult("  10     1 Ssl   nginx"),                       // allPs（成功，不重跑）
		rcResult(127, "", "ps: unrecognized option: A"),          // ps -Ao（BSD 中间形同败）
		okResult("  PID  PPID USER     STAT COMMAND     ARGS\n" +
			"   10     1 root     Ssl  nginx       nginx: master process nginx"),
	})
	got := collectProcessInfoJSON("h", "", 30)
	d := dataOf(t, got)
	if d["total_count"] != float64(1) {
		t.Fatalf("降级后 total_count 应 1: %v", d)
	}
	if !reflect.DeepEqual((*calls)[3].argv, []string{"ps", "-Ao", "pid,ppid,user,pcpu,pmem,stat,comm,args"}) {
		t.Errorf("BSD 中间形 = %v", (*calls)[3].argv)
	}
	if !reflect.DeepEqual((*calls)[4].argv, []string{"ps", "-o", "pid,ppid,user,stat,comm,args"}) {
		t.Errorf("降级 ps -o = %v", (*calls)[4].argv)
	}
	if len((*calls)) != 5 {
		t.Errorf("allPs 成功不应重跑（应 5 次调用）: %d", len(*calls))
	}
	top, _ := d["top_processes"].([]any)
	if len(top) != 1 {
		t.Fatalf("top 条数错: %v", d)
	}
	p0, _ := top[0].(map[string]any)
	if p0["pid"] != "10" || p0["executable"] != "nginx:" {
		t.Errorf("降级行解析错: %v", p0)
	}
}

func TestCollectProcessInfoBusyBoxFullFallback(t *testing.T) {
	// 全 -eo 面失败（连无 sort 的都挂）+ BSD -Ao 中间形同败：allPs 同步降级，僵尸照常解析。
	calls := withRun(t, []RunResult{
		rcResult(127, "", "not found"),                           // gnu --sort
		okResult("0.10 0.20 0.30 1/100 999"),                     // loadavg
		rcResult(127, "", "not found"),                           // allPs -eo
		rcResult(127, "", "ps: unrecognized option: A"),          // ps -Ao（BSD 中间形同败）
		okResult("  PID  PPID USER     STAT COMMAND     ARGS\n   7     1 root     S    sh          sh\n   9     1 root     Zs   cat         [cat] <defunct>"),
		okResult("  PID  PPID STAT  COMMAND\n    7     1 S     sh\n    9     1 Zs    cat"),
	})
	got := collectProcessInfoJSON("h", "", 30)
	d := dataOf(t, got)
	if d["total_count"] != float64(2) {
		t.Fatalf("total_count 应 2: %v", d)
	}
	if d["zombie_count"] != float64(1) {
		t.Fatalf("zombie_count 应 1: %v", d)
	}
	if !reflect.DeepEqual((*calls)[5].argv, []string{"ps", "-o", "pid,ppid,stat,comm"}) {
		t.Errorf("allPs 降级 = %v", (*calls)[5].argv)
	}
	if !strings.Contains(got, `"message":"process information collected"`) {
		t.Errorf("message 错: %s", got)
	}
}

func TestCollectProcessInfoBSDFallback(t *testing.T) {
	// macOS 实弹（金标准 r6 sec-miner total_count=5 病根）：GNU --sort 形必空 →
	// BSD -Ao 全进程形接住（pcpu/pmem 别名可用）→ Go 侧 pcpu 稳定补排。
	calls := withRun(t, []RunResult{
		rcResult(1, "", "ps: unrecognized option: sort=-pcpu"), // gnu --sort 败
		okResult("1.00 2.00 3.00 1/500 999"),                   // loadavg
		okResult("  10     1 Ssl   nginx"),                     // allPs -eo 成功（macOS 可用）
		okResult(psHeader() + "\n" +
			"  10     1 root      5.0  1.0 Ssl  nginx           nginx: master\n" +
			"  11    10 www      90.0  0.5 S    nginx           nginx: worker\n" +
			"  12     1 root      0.0  0.0 Zs   zombie-proc     [zombie] <defunct>"),
	})
	got := collectProcessInfoJSON("h", "", 30)
	d := dataOf(t, got)
	if d["total_count"] != float64(3) {
		t.Fatalf("BSD 形 total_count 应 3（全进程面）: %v", d)
	}
	if !reflect.DeepEqual((*calls)[3].argv, []string{"ps", "-Ao", "pid,ppid,user,pcpu,pmem,stat,comm,args"}) {
		t.Errorf("BSD 中间形 argv = %v", (*calls)[3].argv)
	}
	if len(*calls) != 4 {
		t.Errorf("BSD 成功后不应再降级（应 4 次调用）: %d", len(*calls))
	}
	top, _ := d["top_processes"].([]any)
	if len(top) != 3 {
		t.Fatalf("top_processes 应 3: %v", d)
	}
	// Go 侧 pcpu 降序补排：90.0 应升首位（BSD ps 默认 PID 序为 10,11,12）
	if p0, ok := top[0].(map[string]any); !ok || p0["pid"] != "11" {
		t.Errorf("pcpu 降序补排失效（首行应 pid=11/90.0%%）: %v", top[0])
	}
}

func netstatFallbackSteps() []RunResult {
	return []RunResult{
		rcResult(127, "", "sh: ss: not found"),      // ss -tulnp
		rcResult(127, "", "sh: ss: not found"),      // ss -tnp
		rcResult(127, "", "sh: ss: not found"),      // ss -unp
		rcResult(1, "", "ip: invalid argument"),     // ip -br addr
		okResult("default via 172.17.0.1 dev eth0"), // ip route
		okResult("Tcp: 8 inuse"),                    // sockstat
		okResult("Active Internet connections (only servers)\n" +
			"Proto Recv-Q Send-Q Local Address           Foreign Address         State       PID/Program name\n" +
			"tcp        0      0 0.0.0.0:8900            0.0.0.0:*               LISTEN      7/bianque\n" +
			"udp        0      0 0.0.0.0:68              0.0.0.0:*                           567/udhcpc"), // netstat -tulnp
		okResult("Active Internet connections\n" +
			"Proto Recv-Q Send-Q Local Address           Foreign Address         State       PID/Program name\n" +
			"tcp        0      0 172.17.0.2:8900         172.17.0.1:5000         ESTABLISHED 7/bianque"), // netstat -tnp
		okResult(""), // netstat -unp
		okResult("1: lo: <LOOPBACK,UP> mtu 65536 state UNKNOWN\n" +
			"    inet 127.0.0.1/8 scope host lo\n" +
			"2: eth0: <BROADCAST,UP> mtu 1500 state UP\n" +
			"    inet 172.17.0.2/16 scope global eth0"), // ip addr
	}
}

func TestCollectNetworkStatusBusyBoxFallback(t *testing.T) {
	calls := withRun(t, netstatFallbackSteps())
	got := collectNetworkStatusJSON("h", "", 0)
	d := dataOf(t, got)
	ports, _ := d["listening_ports"].([]any)
	if len(ports) != 2 { // -tulnp 含 tcp+udp 两监听
		t.Fatalf("listening_ports 应 2: %v", d)
	}
	p0, _ := ports[0].(map[string]any)
	if p0["local_port"] != "8900" || p0["process"] != "7/bianque" {
		t.Errorf("netstat 监听行解析错: %v", p0)
	}
	est, _ := d["established_connections"].([]any)
	if len(est) != 1 {
		t.Fatalf("established 应 1: %v", d)
	}
	ifaces, _ := d["interfaces"].([]any)
	if len(ifaces) != 2 {
		t.Fatalf("interfaces 应 2: %v", d)
	}
	i0, _ := ifaces[0].(map[string]any)
	if i0["interface"] != "lo" || i0["state"] != "UNKNOWN" {
		t.Errorf("ip addr 解析错: %v", i0)
	}
	// 前四条原命令失败后按序降级
	if !reflect.DeepEqual((*calls)[6].argv, []string{"netstat", "-tulnp"}) ||
		!reflect.DeepEqual((*calls)[7].argv, []string{"netstat", "-tnp"}) ||
		!reflect.DeepEqual((*calls)[9].argv, []string{"ip", "addr"}) {
		t.Errorf("降级命令序错: %v %v %v", (*calls)[6].argv, (*calls)[7].argv, (*calls)[9].argv)
	}
}

func TestCollectNetworkStatusBusyBoxPortFallback(t *testing.T) {
	steps := netstatFallbackSteps()
	// 无 port 参数路径的 10 步之后：ss -tunp sport 失败 → netstat -tunp 过滤
	steps = append(steps,
		rcResult(127, "", "sh: ss: not found"),
		okResult("Active Internet connections\n"+
			"Proto Recv-Q Send-Q Local Address           Foreign Address         State       PID/Program name\n"+
			"tcp        0      0 172.17.0.2:8900         172.17.0.1:5000         ESTABLISHED 7/bianque\n"+
			"tcp        0      0 172.17.0.2:22           172.17.0.1:6000         ESTABLISHED 9/sshd"),
	)
	withRun(t, steps)
	got := collectNetworkStatusJSON("h", "", 8900)
	d := dataOf(t, got)
	pc, _ := d["port_connections"].([]any)
	if len(pc) != 1 {
		t.Fatalf("port_connections 应过滤到 1（:8900）: %v", d)
	}
	p0, _ := pc[0].(map[string]any)
	if p0["local_port"] != "8900" {
		t.Errorf("过滤行解析错: %v", p0)
	}
}
