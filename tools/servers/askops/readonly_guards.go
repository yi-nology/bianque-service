// 逐二进制只读守卫（自 readonly.go 拆出）：redis 只读命令表、SQL 首词表、curl 写旗标黑、
// docker/kubectl/systemctl 子命令白、kafka 写操作旗标黑、流式挂起黑等——每段 argv[0] 的
// 语义层受审在此（安全模型见 readonly.go 文件头注释）。
package askops

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// redisCliGuard：首个非旗标 token 为 redis 命令词，查只读表；无命令词时仅放行
// 终止型采样旗标（--bigkeys/--hotkeys 的 SCAN 循环有界、--scan 键空间遍历有界，
// 2026-10-02 补 --scan——纯只读遍历此前被误拒）。--latency/--stat 族连续采样
// 不终止，不入表。
func redisCliGuard(argv []string) string {
	for i := 1; i < len(argv); i++ {
		switch argv[i] {
		case "--bigkeys", "--hotkeys":
			continue
		case "--latency", "--latency-history", "--latency-dist", "--stat", "--monitor":
			return "continuous sampling mode rejected (use INFO / SLOWLOG / --bigkeys instead)"
		case "-r", "--repeat":
			if i+1 < len(argv) && strings.HasPrefix(argv[i+1], "-") {
				return "-r with a negative count repeats forever (rejected)"
			}
		}
	}
	cmd, idx := firstPositional(argv, redisValueFlags)
	if cmd == "" {
		for i := 1; i < len(argv); i++ {
			if argv[i] == "--bigkeys" || argv[i] == "--hotkeys" || argv[i] == "--scan" {
				return ""
			}
		}
		return "no redis command given"
	}
	cmd = strings.ToUpper(cmd)
	if redisBareReads[cmd] {
		return ""
	}
	if subs, ok := redisNestedReads[cmd]; ok {
		if idx+1 < len(argv) && subs[strings.ToUpper(argv[idx+1])] {
			return ""
		}
		return fmt.Sprintf("%s requires a read subcommand, got %q", cmd, argv[idx+1])
	}
	return fmt.Sprintf("redis command %q is not read-only", cmd)
}

// sqlNoInnerSemicolon 多语句防线：语句内部 ; 拒（尾随单个放行）。引号感知放行
// 后，'SELECT 1; DELETE …' 形态绕过首词检查的唯一通道就是这里。
func sqlNoInnerSemicolon(sql string) string {
	if s := strings.TrimRight(strings.TrimSpace(sql), ";"); strings.Contains(s, ";") {
		return "multi-statement SQL rejected (one read-only statement per call)"
	}
	return ""
}

// mysqlGuard：只接受显式只读语句（-e/--execute），拒绝 --init-command、文件形态
// 与多语句。
func mysqlGuard(argv []string) string {
	for i := 1; i < len(argv); i++ {
		t := argv[i]
		if strings.HasPrefix(t, "--init") {
			return fmt.Sprintf("flag %q rejected (init command execution)", t)
		}
		if strings.HasPrefix(t, "--pager") {
			return fmt.Sprintf("flag %q rejected (--pager value is run via the shell = arbitrary command execution)", t)
		}
		if strings.HasPrefix(t, "--tee") {
			return fmt.Sprintf("flag %q rejected (--tee appends all output to a file)", t)
		}
		if t == "-p" || t == "--password" {
			return "bare -p/--password prompts for a password (batch stdin is empty → hangs until timeout); use client config (~/.my.cnf) or attached forms"
		}
	}
	sql := extractFlagValue(argv, []string{"-e", "--execute"}, []string{"--execute"}, []string{"-e"})
	if sql == "" {
		return "requires an explicit read-only statement via -e/--execute (first word: " + keyList(sqlReadVerbs) + ")"
	}
	if w := sqlFirstWord(sql); !sqlReadVerbs[w] {
		return fmt.Sprintf("statement must start with a read-only SQL verb (%s), got %q", keyList(sqlReadVerbs), w)
	}
	// 语句体写形态：INTO OUTFILE/DUMPFILE 服务端落盘、FOR UPDATE 锁读等
	if r := sqlWriteScan(sql); r != "" {
		return r
	}
	return sqlNoInnerSemicolon(sql)
}

var mysqladminValueFlags = map[string]bool{
	"-h": true, "-P": true, "-u": true, "-p": true,
	"--host": true, "--port": true, "--user": true, "--password": true,
}

func mysqladminGuard(argv []string) string {
	subs := map[string]bool{"processlist": true, "status": true, "variables": true, "version": true, "ping": true, "extended-status": true}
	sub, _ := firstPositional(argv, mysqladminValueFlags)
	if sub == "" || !subs[strings.ToLower(sub)] {
		return "subcommand must be one of " + keyList(subs)
	}
	return ""
}

// psqlGuard：只接受 -c/--command 显式只读语句；拒绝 -f 脚本文件与 \ 反斜杠
// 元命令（含 \! shell 逃逸）。
func psqlGuard(argv []string) string {
	verbs := cloneMap(sqlReadVerbs)
	verbs["TABLE"] = true
	for i := 1; i < len(argv); i++ {
		if argv[i] == "-f" || argv[i] == "--file" {
			return "-f (script file) rejected"
		}
		if argv[i] == "-o" || strings.HasPrefix(argv[i], "--output") {
			return "-o/--output writes query output to a file (rejected)"
		}
		if argv[i] == "-W" || argv[i] == "--password" {
			return "bare -W/--password prompts for a password (batch stdin is empty → hangs until timeout); use .pgpass or PGPASSWORD via host env"
		}
	}
	sql := extractFlagValue(argv, []string{"-c", "--command"}, []string{"--command"}, []string{"-c"})
	if sql == "" {
		return "requires an explicit read-only statement via -c/--command (first word: " + keyList(verbs) + ")"
	}
	if strings.HasPrefix(strings.TrimSpace(sql), `\`) {
		return `meta-commands (leading backslash, incl. \! shell escape) rejected`
	}
	if w := sqlFirstWord(sql); !verbs[w] {
		return fmt.Sprintf("statement must start with a read-only SQL verb (%s), got %q", keyList(verbs), w)
	}
	// 语句体写形态：INTO TABLE 建表、FOR UPDATE 锁读、EXPLAIN ANALYZE 执行
	// DML、数据修改 CTE（sqlWriteScan 与 mysql 共用）
	if r := sqlWriteScan(sql); r != "" {
		return r
	}
	return sqlNoInnerSemicolon(sql)
}

// curl 写形态旗标：方法改写/数据体/落盘/配置文件/cookie 写入。
var curlExactWriteFlags = map[string]bool{
	"-T": true, "-X": true, "-o": true, "-O": true, "-K": true, "-c": true,
	"-d": true, "-F": true, "-D": true,
	"--request": true, "--output": true, "--remote-name": true, "--config": true,
	"--cookie-jar": true, "--netrc-file": true, "--upload-file": true,
	"--json":        true, // curl ≥7.82：等价 -d 的 POST 形态（不在 --data 前缀族内）
	"--dump-header": true, // 落盘
	"--stderr":      true, // stderr 重定向落盘
	"--trace":       true, // 调试流落盘（--trace-time 是修饰符，exact 匹配不误伤）
	"--trace-ascii": true, // 调试流落盘
}

var curlWriteFlagPrefixes = []string{"--data", "--form", "--post", "--upload"}

func curlGuard(argv []string) string {
	for i := 1; i < len(argv); i++ {
		t := argv[i]
		if curlExactWriteFlags[t] {
			return fmt.Sprintf("write-side flag %q rejected (GET-style probes only)", t)
		}
		if strings.HasPrefix(t, "-X") && len(t) > 2 {
			return fmt.Sprintf("write-side flag %q rejected (GET-style probes only)", t)
		}
		for _, p := range curlWriteFlagPrefixes {
			if strings.HasPrefix(t, p) {
				return fmt.Sprintf("write-side flag %q rejected (GET-style probes only)", t)
			}
		}
		if strings.Contains(t, "://") && !strings.HasPrefix(t, "http://") && !strings.HasPrefix(t, "https://") {
			return fmt.Sprintf("non-http(s) URL %q rejected", t)
		}
	}
	return ""
}

func dockerGuard(argv []string) string {
	valueFlags := map[string]bool{
		"--host": true, "-H": true, "--context": true, "--format": true, "--filter": true,
		"-f": true, "--since": true, "--until": true, "--tail": true, "--last": true,
	}
	flat := map[string]bool{
		"ps": true, "images": true, "logs": true, "inspect": true, "stats": true,
		"version": true, "info": true, "top": true, "events": true, "port": true,
		"history": true, "diff": true,
	}
	nested := map[string]map[string]bool{
		"network": {"ls": true, "inspect": true},
		"volume":  {"ls": true, "inspect": true},
		"system":  {"info": true, "version": true, "df": true},
	}
	sub, idx := firstPositional(argv, valueFlags)
	if sub == "" {
		return "requires a read-only subcommand (ps/logs/inspect/stats/…)"
	}
	// logs -f/--follow 无限跟随（--tail 也拦不住 follow 语义）。
	if sub == "logs" {
		for i := 1; i < len(argv); i++ {
			if argv[i] == "-f" || argv[i] == "--follow" {
				return "logs -f/--follow streams forever (would eat the whole timeout); use --tail <N> instead"
			}
		}
	}
	if sub == "stats" && !hasFlag(argv, "--no-stream") {
		return "stats requires --no-stream (unbounded stream would eat the whole timeout budget)"
	}
	if sub == "events" && !hasFlag(argv, "--until") {
		return "events requires --until <ts> (unbounded stream would eat the whole timeout budget)"
	}
	if flat[sub] {
		return ""
	}
	if subs, ok := nested[sub]; ok {
		if idx+1 < len(argv) && !strings.HasPrefix(argv[idx+1], "-") && subs[argv[idx+1]] {
			return ""
		}
		return sub + " requires a read-only sub-subcommand (ls/inspect)"
	}
	return fmt.Sprintf("subcommand %q is not read-only (exec/run/… rejected)", sub)
}

func kubectlGuard(argv []string) string {
	valueFlags := map[string]bool{
		"--context": true, "--namespace": true, "-n": true, "--cluster": true, "--user": true,
		"--kubeconfig": true, "--selector": true, "-l": true, "--field-selector": true,
		"--output": true, "-o": true, "--container": true, "-c": true, "--sort-by": true,
		"--since": true, "--tail": true, "--limit": true, "--chunk-size": true,
	}
	flat := map[string]bool{
		"get": true, "describe": true, "logs": true, "top": true, "explain": true,
		"api-resources": true, "api-versions": true, "version": true, "diff": true, "cluster-info": true,
	}
	sub, idx := firstPositional(argv, valueFlags)
	if sub == "" {
		return "requires a read-only subcommand (get/describe/logs/top/…)"
	}
	// watch/follow 族流式旗标恒拒（get -w、logs -f 挂满预算）。
	for i := 1; i < len(argv); i++ {
		t := argv[i]
		if t == "-w" || t == "--watch" || t == "--watch-only" {
			return fmt.Sprintf("watch flag %q streams forever (rejected); poll instead", t)
		}
		if sub == "logs" && (t == "-f" || t == "--follow") {
			return "logs -f/--follow streams forever (would eat the whole timeout); use --tail=<N> for the last N lines"
		}
	}
	if flat[sub] {
		// Secret 材料面：get/describe secrets 会把凭证/证书内容倒进采集输出
		//（LLM 上下文与报告），与平台脱敏纪律直接冲突——只读面拒收，
		// 需要 Secret 内容的处置走审批面。
		for i := idx + 1; i < len(argv); i++ {
			t := argv[i]
			if valueFlags[t] {
				i++ // 值接旗标：跳过其值（-n prod 的 prod 不是资源词）
				continue
			}
			if strings.HasPrefix(t, "-") {
				continue
			}
			if t == "secret" || t == "secrets" {
				return fmt.Sprintf("resource %q carries secret material (rejected; approval path required for secret contents)", t)
			}
			break // 首个资源词即可判（多资源形态罕见且同样该拒）
		}
		return ""
	}
	if sub == "config" && idx+1 < len(argv) && argv[idx+1] == "view" {
		for i := idx + 2; i < len(argv); i++ {
			if argv[i] == "--raw" {
				return "config view --raw dumps client certificates/keys (rejected)"
			}
		}
		return ""
	}
	return fmt.Sprintf("subcommand %q is not read-only (exec/apply/delete/… rejected)", sub)
}

// helmValueFlags helm 只读形态的值接旗标（-n prod 的 prod 不作子命令词判读）。
var helmValueFlags = map[string]bool{
	"-n": true, "--namespace": true, "--kubeconfig": true, "--context": true,
	"-o": true, "--output": true, "--time-format": true, "--date-format": true,
	"--revision": true, "--kube-version": true,
}

// helm 平面只读子命令（status/history 带资源名位参）。
var helmFlatReads = map[string]bool{
	"version": true, "env": true, "list": true, "status": true, "history": true,
}

// helm 嵌套只读子命令：get values/manifest 等、show chart/values 等、
// search hub/repo、repo list、plugin list。
var helmNestedReads = map[string]map[string]bool{
	"get":    {"all": true, "values": true, "manifest": true, "notes": true, "hooks": true, "metadata": true},
	"show":   {"all": true, "chart": true, "crds": true, "readme": true, "values": true},
	"search": {"hub": true, "repo": true},
	"repo":   {"list": true},
	"plugin": {"list": true},
}

// helmGuard 只读子命令白：install/upgrade/rollback/uninstall/push/pull/template
// 等变更/制品面一律表外拒（应急回滚走审批面的编目变更块 k8s-helm-rollback）。
func helmGuard(argv []string) string {
	sub, idx := firstPositional(argv, helmValueFlags)
	if sub == "" {
		return "requires a read-only subcommand (list/history/get/status/…)"
	}
	if helmFlatReads[sub] {
		return ""
	}
	if subs, ok := helmNestedReads[sub]; ok {
		if idx+1 < len(argv) && !strings.HasPrefix(argv[idx+1], "-") && subs[argv[idx+1]] {
			return ""
		}
		return sub + " requires a read-only sub-subcommand (values/manifest/list/…)"
	}
	return fmt.Sprintf("subcommand %q is not read-only (install/upgrade/rollback/uninstall … rejected)", sub)
}

// kubeadmGuard 只读面收窄到 version 与 certs check-expiration：token list/create
// 回显 bootstrap token 凭证材料（Secret 材料面纪律，只读采集禁入）；renew/reset/
// join/upgrade 是变更/破坏面，表外拒（证书续期走审批面的编目变更块
// k8s-kubeadm-certs-renew）。
func kubeadmGuard(argv []string) string {
	sub, idx := firstPositional(argv, map[string]bool{"--config": true})
	if sub == "version" {
		return ""
	}
	if sub == "certs" && idx+1 < len(argv) && argv[idx+1] == "check-expiration" {
		return ""
	}
	if sub == "" {
		return "requires a read-only subcommand (version / certs check-expiration)"
	}
	return fmt.Sprintf("subcommand %q is not read-only (renew/reset/join/upgrade/token … rejected)", sub)
}

func argocdGuard(argv []string) string {
	sub, idx := firstPositional(argv, map[string]bool{"--server": true, "--port-forward-namespace": true})
	switch sub {
	case "version":
		return ""
	case "app":
		appSubs := map[string]bool{"list": true, "get": true, "diff": true, "history": true, "manifests": true}
		if idx+1 < len(argv) && appSubs[argv[idx+1]] {
			return ""
		}
		return "app requires list/get/diff/history/manifests (sync/rollback/restart are change actions)"
	case "":
		return "requires a read-only subcommand (version / app list|get|diff)"
	}
	return fmt.Sprintf("subcommand %q is not read-only", sub)
}

func gitlabRunnerGuard(argv []string) string {
	subs := map[string]bool{"list": true, "status": true, "verify": true, "version": true, "check": true}
	sub, _ := firstPositional(argv, nil)
	if sub == "" || !subs[sub] {
		return "subcommand must be one of " + keyList(subs)
	}
	return ""
}

var rabbitValueFlags = map[string]bool{"-n": true, "--node": true, "-q": true, "--quiet": true, "--longnames": true}

func rabbitmqctlGuard(argv []string) string {
	subs := map[string]bool{
		"status": true, "cluster_status": true, "environment": true,
		"list_queues": true, "list_connections": true, "list_channels": true,
		"list_exchanges": true, "list_users": true, "list_vhosts": true,
		"list_policies": true, "list_operator_policies": true,
	}
	sub, _ := firstPositional(argv, rabbitValueFlags)
	if sub == "" || !subs[sub] {
		return "subcommand must be one of " + keyList(subs)
	}
	return ""
}

func rabbitmqDiagnosticsGuard(argv []string) string {
	subs := map[string]bool{
		"cluster_status": true, "is_running": true, "check_running": true,
		"check_port_connectivity": true, "check_virtual_hosts": true,
		"listeners": true, "consumers": true, "queue_state": true,
		"check_local_alarms": true, "node_health_check": true,
	}
	sub, _ := firstPositional(argv, rabbitValueFlags)
	if sub == "" || !subs[sub] {
		return "subcommand must be one of " + keyList(subs)
	}
	return ""
}

func systemctlGuard(argv []string) string {
	subs := map[string]bool{
		"status": true, "is-active": true, "is-enabled": true, "is-failed": true,
		"show": true, "cat": true, "list-units": true, "list-unit-files": true,
		"list-timers": true, "list-sockets": true, "list-dependencies": true, "list-jobs": true,
	}
	valueFlags := map[string]bool{"--host": true, "-H": true, "--type": true, "--state": true, "--property": true, "-p": true}
	sub, _ := firstPositional(argv, valueFlags)
	if sub == "" || !subs[sub] {
		return "subcommand must be one of " + keyList(subs)
	}
	return ""
}

// journalMaintenance journal 维护写旗标（--vacuum 族之外的落盘/轮转面）。
var journalMaintenance = map[string]bool{
	"--rotate": true, "--flush": true, "--relinquish-variance": true,
}

func journalctlGuard(argv []string) string {
	for i := 1; i < len(argv); i++ {
		if strings.HasPrefix(argv[i], "--vacuum") {
			return "--vacuum* deletes journal files (maintenance op, not read-only)"
		}
		if journalMaintenance[argv[i]] {
			return fmt.Sprintf("%q rotates/flushes journal files (maintenance op, not read-only)", argv[i])
		}
		if argv[i] == "-f" || argv[i] == "--follow" {
			return "-f/--follow streams forever (would eat the whole timeout); use a --since window with --no-pager"
		}
	}
	return ""
}

func sysctlGuard(argv []string) string {
	for i := 1; i < len(argv); i++ {
		if argv[i] == "-w" || argv[i] == "--write" {
			return "-w/--write mutates kernel parameters (rejected)"
		}
	}
	return ""
}

// ---- macOS 只读面（Darwin 无 /proc，top/launchctl/log/diskutil/pmset/csrutil 是主力）----

// topGuard 只放批量模式（-l <n>）：交互/流式 top 会挂满预算。
func topGuard(argv []string) string {
	for i := 1; i < len(argv); i++ {
		if argv[i] == "-l" {
			if i+1 >= len(argv) {
				return "-l requires a sample count"
			}
			return ""
		}
		if strings.HasPrefix(argv[i], "-l") && len(argv[i]) > 2 {
			return ""
		}
	}
	return "top requires -l <n> (batch mode; interactive/streaming form rejected)"
}

// launchctlGuard 只放查询子命令；kickstart/bootout/bootstrap/enable/disable/load/unload
// /setenv 等变更面一律拒。
func launchctlGuard(argv []string) string {
	sub, _ := firstPositional(argv, map[string]bool{
		"-u": true, "-d": true, "-p": true, "-x": true, "-D": true, "-P": true,
	})
	if sub == "" {
		return "" // 裸 launchctl 只打印 usage
	}
	switch sub {
	case "list", "print", "blame", "procinfo", "getenv", "manager", "help":
		return ""
	default:
		return fmt.Sprintf("subcommand %q is not read-only (list/print/blame/procinfo only)", sub)
	}
}

// macLogGuard 只放 `log show`（必须带 --last/--start 界窗）与 `log stats`。
// stream/collect/erase/config 会流式挂起或改日志配置，拒。
func macLogGuard(argv []string) string {
	sub, _ := firstPositional(argv, map[string]bool{
		"--last": true, "--start": true, "--end": true, "--predicate": true,
		"--style": true, "--process": true, "--pid": true, "--source": true,
	})
	switch sub {
	case "stats":
		return ""
	case "show":
		if !hasArgPrefix(argv, "--last") && !hasArgPrefix(argv, "--start") {
			return "log show requires --last <window> or --start <ts> (unbounded rejected)"
		}
		return ""
	case "":
		return ""
	default:
		return fmt.Sprintf("subcommand %q is not read-only (show with --last/--start, or stats)", sub)
	}
}

// diskutilGuard 只放 list/info；erase/partition/mount/repair 等变更面拒。
func diskutilGuard(argv []string) string {
	sub, _ := firstPositional(argv, map[string]bool{"-plist": true})
	if sub == "" {
		return "diskutil requires list/info"
	}
	if sub == "list" || sub == "info" {
		return ""
	}
	return fmt.Sprintf("subcommand %q is not read-only (list/info only)", sub)
}

// pmsetGuard 只放 -g 查询族；-a/-b/-c/-u/-s 是电源策略写入，拒。
func pmsetGuard(argv []string) string {
	for i := 1; i < len(argv); i++ {
		if argv[i] == "-g" || strings.HasPrefix(argv[i], "-g") {
			return ""
		}
		if strings.HasPrefix(argv[i], "-") {
			return fmt.Sprintf("flag %q is not read-only (only -g queries)", argv[i])
		}
	}
	return "pmset requires -g (query mode)"
}

// csrutilGuard 只放 status。
func csrutilGuard(argv []string) string {
	sub, _ := firstPositional(argv, nil)
	if sub == "status" {
		return ""
	}
	return "csrutil only allows status"
}

// hasArgPrefix 参数表里是否存在 `--flag` 或 `--flag=value`。
func hasArgPrefix(argv []string, flag string) bool {
	for _, a := range argv[1:] {
		if a == flag || strings.HasPrefix(a, flag+"=") {
			return true
		}
	}
	return false
}

func opensslGuard(argv []string) string {
	subs := map[string]bool{"s_client": true, "x509": true, "version": true, "verify": true}
	valueFlags := map[string]bool{"-connect": true, "-servername": true, "-CAfile": true, "-cert": true, "-key": true}
	sub, _ := firstPositional(argv, valueFlags)
	if sub == "" || !subs[sub] {
		return "subcommand must be one of " + keyList(subs)
	}
	if sub == "x509" {
		for i := 1; i < len(argv); i++ {
			if argv[i] == "-out" {
				return "x509 -out writes a file (rejected)"
			}
		}
	}
	return ""
}

// ipGuard 对象白名单 + 动作审计（2026-10-02 安全批）：此前只审对象不审动作，
// `ip link set eth0 down`/`ip addr add`/`ip route flush` 等变更动作直穿；
// 动作限 {show,list,get}（缺省即 show），batch 文件模式整体拒（文件内容绕审计）。
func ipGuard(argv []string) string {
	subs := map[string]bool{"addr": true, "link": true, "route": true, "neigh": true, "rule": true, "maddr": true}
	valueFlags := map[string]bool{"-n": true, "-N": true, "--netns": true}
	for i := 1; i < len(argv); i++ {
		if argv[i] == "-b" || argv[i] == "-batch" || argv[i] == "-force" {
			return fmt.Sprintf("flag %q executes commands from a file, bypassing this audit (rejected)", argv[i])
		}
	}
	sub, idx := firstPositional(argv, valueFlags)
	if sub == "" || !subs[sub] {
		return "subcommand must be one of " + keyList(subs)
	}
	// sub 之后首个位置参数 = 动作词（动作在其实参之前，查首个即可）
	action := ""
	for i := idx + 1; i < len(argv); i++ {
		t := argv[i]
		if strings.HasPrefix(t, "-") && t != "-" {
			if valueFlags[t] {
				i++
			}
			continue
		}
		action = t
		break
	}
	readActions := map[string]bool{"": true, "show": true, "list": true, "get": true}
	if !readActions[action] {
		return fmt.Sprintf("action %q mutates network state (rejected; read-only: show/list/get or none)", action)
	}
	return ""
}

// tailGuard -f/-F/--follow 流式跟随挂满预算（超时前颗粒无收）——指向有界形态。
func tailGuard(argv []string) string {
	for i := 1; i < len(argv); i++ {
		switch argv[i] {
		case "-f", "-F", "--follow":
			return "tail -f/-F follows forever (would eat the whole timeout); use `tail -n <N> <file>` for the last N lines"
		}
	}
	return ""
}

// dmesgGuard -w/--follow 无限跟随拒（一次性快照默认形态放行）。
func dmesgGuard(argv []string) string {
	for i := 1; i < len(argv); i++ {
		if argv[i] == "-w" || argv[i] == "--follow" {
			return "dmesg -w/--follow follows forever (would eat the whole timeout); drop it for a one-shot snapshot"
		}
	}
	return ""
}

// lsofGuard -r/--repeat 循环采样拒。
func lsofGuard(argv []string) string {
	for i := 1; i < len(argv); i++ {
		t := argv[i]
		if t == "-r" || t == "--repeat" || (strings.HasPrefix(t, "-r") && len(t) > 2) {
			return "lsof -r/--repeat loops forever (would eat the whole timeout); drop it for a one-shot snapshot"
		}
	}
	return ""
}

// pingGuard 无 -c/-w 的 ping 永久泛洪——要求显式有界形态（分离/附着计数皆可，
// `ping -c 3` 与 `ping -c3` 同义）。
func pingGuard(argv []string) string {
	for i := 1; i < len(argv); i++ {
		t := argv[i]
		if t == "-c" || t == "-w" ||
			(strings.HasPrefix(t, "-c") && len(t) > 2) ||
			(strings.HasPrefix(t, "-w") && len(t) > 2) {
			return ""
		}
	}
	return "ping without -c/-w runs until killed; add a bound, e.g. `ping -c 3 <host>` or `ping -w 5 <host>`"
}

// numericRe 纯数字位置参数（采样间隔/次数）。
var numericRe = regexp.MustCompile(`^[0-9]+$`)

// samplingGuard vmstat/iostat/sar 的间隔采样语义：位置参数恰为一个纯数字
// （只有 interval 没有 count）→ 无限采样拒；无数字（单次快照）或
// interval+count 两数字（有界采样）放行。
func samplingGuard(argv []string) string {
	n := 0
	for i := 1; i < len(argv); i++ {
		if numericRe.MatchString(argv[i]) {
			n++
		}
	}
	if n == 1 {
		return "interval without a repeat count samples forever; add a count, e.g. `iostat -x 1 3` / `vmstat 1 5` / `sar -u 1 3`"
	}
	return ""
}

// sortGuard -o/--output 落盘（管道/stdout 输出不受影响）。
func sortGuard(argv []string) string {
	for i := 1; i < len(argv); i++ {
		t := argv[i]
		if t == "-o" || t == "--output" || strings.HasPrefix(t, "--output=") {
			return fmt.Sprintf("flag %q writes a file (rejected)", t)
		}
	}
	return ""
}

// dateGuard -s/--set 改系统时钟（sudo 前缀下即生效）。
func dateGuard(argv []string) string {
	for i := 1; i < len(argv); i++ {
		t := argv[i]
		if t == "-s" || t == "--set" || strings.HasPrefix(t, "--set=") {
			return fmt.Sprintf("flag %q changes the system clock (rejected)", t)
		}
	}
	return ""
}

// hostnameGuard 带位置参数 = 改主机名（sudo 下生效）；仅旗标形态放行。
func hostnameGuard(argv []string) string {
	if name, _ := firstPositional(argv, nil); name != "" {
		return fmt.Sprintf("hostname with an argument (%q) renames the host (flags only)", name)
	}
	return ""
}

// timedatectlGuard 只放行只读子命令（无参=status）。
func timedatectlGuard(argv []string) string {
	subs := map[string]bool{"status": true, "show": true, "list-timezones": true, "timesync-status": true, "show-properties": true}
	sub, _ := firstPositional(argv, nil)
	if sub != "" && !subs[sub] {
		return fmt.Sprintf("subcommand %q mutates clock/timezone (rejected; read-only: status/show/list-timezones/timesync-status)", sub)
	}
	return ""
}

// ethtoolGuard 网卡参数写旗标/破坏性自检黑名单（小写多为 show、大写多为 set，
// 大小写敏感逐一列出）。
var ethtoolWriteFlags = map[string]bool{
	"-s": true, "-A": true, "-C": true, "-G": true, "-K": true, "-L": true,
	"-X": true, "-W": true, "-r": true, "-p": true, "-w": true, "-f": true, "-t": true,
}
var ethtoolWriteFlagPrefixes = []string{
	"--change", "--pause", "--coalesce", "--set-ring", "--set-channels",
	"--rxfh", "--set-rxfh", "--offload", "--negotiate", "--identify",
	"--set-dump", "--flash", "--test", "--physical-loc",
}

func ethtoolGuard(argv []string) string {
	for i := 1; i < len(argv); i++ {
		t := argv[i]
		if ethtoolWriteFlags[t] {
			return fmt.Sprintf("flag %q mutates NIC parameters / disruptive test (rejected)", t)
		}
		for _, p := range ethtoolWriteFlagPrefixes {
			if strings.HasPrefix(t, p) {
				return fmt.Sprintf("flag %q mutates NIC parameters / disruptive test (rejected)", t)
			}
		}
	}
	return ""
}

// kafkaGuard kafka 脚本族：读旗标必须显式，写旗标黑名单拦截。
func kafkaGuard(bin string, argv []string) string {
	kind := strings.TrimSuffix(strings.TrimPrefix(bin, "kafka-"), ".sh")
	for i := 1; i < len(argv); i++ {
		t := argv[i]
		switch kind {
		case "consumer-groups":
			if t == "--reset-offsets" || t == "--execute" || t == "--delete-offsets" {
				return fmt.Sprintf("flag %q changes consumer state (rejected)", t)
			}
		case "topics":
			if t == "--create" || t == "--alter" || t == "--delete" {
				return fmt.Sprintf("flag %q mutates topics (rejected)", t)
			}
		case "configs":
			if t == "--alter" || t == "--add" || t == "--delete" {
				return fmt.Sprintf("flag %q mutates configs (rejected)", t)
			}
		}
	}
	switch kind {
	case "consumer-groups":
		if !hasFlag(argv, "--describe", "--list", "--state") {
			return "requires --describe/--list/--state"
		}
	case "topics":
		if !hasFlag(argv, "--describe", "--list") {
			return "requires --describe/--list"
		}
	case "log-dirs":
		if !hasFlag(argv, "--describe") {
			return "requires --describe"
		}
	case "configs":
		if !hasFlag(argv, "--describe", "--all") {
			return "requires --describe"
		}
	}
	return ""
}

func hasFlag(argv []string, flags ...string) bool {
	for i := 1; i < len(argv); i++ {
		if slices.Contains(flags, argv[i]) {
			return true
		}
	}
	return false
}

// keyList map 键排序串（错误信息可复现；false 值条目跳过）。
func keyList(m map[string]bool) string {
	keys := make([]string, 0, len(m))
	for k, v := range m {
		if v {
			keys = append(keys, k)
		}
	}
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j] < keys[j-1]; j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
	return strings.Join(keys, "/")
}

func cloneMap(m map[string]bool) map[string]bool { return maps.Clone(m) }

// ---- 执行与结果 ----

// rcMarker 退出码回传标记。后缀 `; echo; echo __BQ_RC_$?` 里的分号与 $? 在
// 受审命令之外、由本工具拼接，不构成注入面；前置裸 echo 保证标记恒在行首。
const rcMarker = "__BQ_RC_"

var rcLineRe = regexp.MustCompile(`(?m)^__BQ_RC_(-?\d+)\s*$`)

// 输出上限：尾部截断（错误尾部对排障更有价值；长清单由调用方自行 pipe
// head/tail 控量）。
const (
	maxOutBytes = 32 * 1024
	maxOutLines = 400
)
