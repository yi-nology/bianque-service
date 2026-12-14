// observe 工具簇：get_performance_snapshot / get_logs / get_processes /
// get_listening_ports / probe_host。perf/ports 复用 inventorySpec 执行内核
// （handler 见 askops.go）；logs/processes/probe 参数形态各异，handler 在本文件。
//
// 错误形态钉点：logs/processes 的 level/service/sort 校验与 inventory 同以裸
// {"error": "..."} 返回（repr 串经 errQuote 渲染）；probe_host 四分支**不发 error 键**，
// 返回形态与键序按既定契约用 struct 落地：
//   - 空 host     → {local, reachable, reason}
//   - 本机        → {local, reachable, host}
//   - 校验失败    → {local, reachable, reason, host}（reason 在 host 前）
//   - TCP 不可达  → {local, reachable, host, reason}（reason 在 host 后，可达时无键）
//
// since/filter 经 shellQuote。
package askops

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"git.enjoye.top/enjoydream/bianque/tools/result"
	"git.enjoye.top/enjoydream/bianque/tools/serverkit"
	"git.enjoye.top/enjoydream/bianque/tools/sshx"
)

// ---- get_logs ----

// logLevels journalctl 优先级全集；切片保持 sorted 序供错误串。
var logLevels = []string{"alert", "crit", "debug", "emerg", "err", "info", "notice", "warning"}

// unitRe systemd unit 名白名单；strip 后全匹配。
var unitRe = regexp.MustCompile(`^[a-zA-Z0-9.@_-]+$`)

// invalidLevelMsg `invalid level {level!r}; valid: {sorted(...)}`（!r 用原始入参）。
func invalidLevelMsg(level string) string {
	return fmt.Sprintf("invalid level %s; valid: %s", errQuote(level), errList(logLevels))
}

// safeUnit service 名防注入校验：strip 后空串合法（=系统日志）；不匹配白名单时
// 返回 `invalid service name (rejected to prevent injection): '<原始入参>'`。
func safeUnit(service string) (unit string, errMsg string) {
	s := strings.TrimSpace(service)
	if s == "" {
		return "", ""
	}
	if !unitRe.MatchString(s) {
		return "", fmt.Sprintf("invalid service name (rejected to prevent injection): %s", errQuote(service))
	}
	return s, ""
}

// sinceAgoRe "N minute/hour/day(s) ago" 相对时间窗（含常见缩写）；其余形态不解析。
var sinceAgoRe = regexp.MustCompile(`^(\d+)\s*(minutes?|mins?|hours?|hrs?|days?)\s+ago$`)

// sinceMinutes 把 since 时间窗折算为分钟（文件日志回退面的 find -mmin 输入）。
// 不可解析形态（"today"、日期串、自由文本）一律回落 24h，上限 30 天——回退面宁宽
// 勿窄；journalctl 仍精确消费 since 原串，两面互不影响。
func sinceMinutes(since string) int {
	const def, max = 1440, 43200
	m := sinceAgoRe.FindStringSubmatch(strings.ToLower(strings.TrimSpace(since)))
	if m == nil {
		return def
	}
	n, err := strconv.Atoi(m[1])
	if err != nil || n <= 0 {
		return def
	}
	var mins int
	switch m[2][0] {
	case 'm':
		mins = n
	case 'h':
		mins = n * 60
	default: // d*
		mins = n * 1440
	}
	if mins > max {
		return max
	}
	return mins
}

// dmesgErrorsCmd 内核日志采集命令：容器语境**跳过**（跨租户泄漏面），其余照旧。
//
// 为什么容器里必须跳过：容器与宿主共享内核，dmesg 是**全宿主**的环形缓冲——
// 里面混着**兄弟容器**的 OOM/panic/segfault。把它当「目标容器的日志」采回来，
// 等于把别的租户的故障信息搬进了本次诊断的证据面（跨租户信息泄漏），而且
// 这些行在语义上也不是目标容器的证据（无法归属）。dmesg 也没有 cgroup 级
// 过滤手段可用来精确摘出「只属于本容器」的部分——所以是跳过，不是过滤。
//
// 跳过时**明说原因**（不是静默留空）：返回一行可读的说明，让看报告的人知道
// 「dmesg 维度缺失」是设计而非采集失败。容器内自己的日志证据另有来源
// （journalctl / /var/log 文件回退面）。
const dmesgErrorsCmd = `if [ -f /.dockerenv ] || [ -f /run/.containerenv ] || grep -qaE 'docker|containerd|kubepods|lxc' /proc/1/cgroup 2>/dev/null; then echo 'skipped: 容器共享内核，dmesg 含兄弟容器日志（跨租户泄漏面）——本维度不采；容器内证据见 journal_errors / var_log_recent'; else command -v dmesg >/dev/null 2>&1 && { dmesg --level=err,crit,alert,emerg 2>/dev/null || dmesg 2>/dev/null; } | tail -30 || echo 'no dmesg'; fi`

// logsHandler get_logs：check_host → level 归一校验 → safeUnit → since 经
// shellQuote → 组装 command -v 守卫命令 + var_log_recent 文件回退面（unit 非空
// 追加 unit_journal/unit_file_hits）→ 批执行。
func logsHandler() server.ToolHandlerFunc {
	return func(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		host, err := req.RequireString("host")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		if cerr := checkHostFn(host); cerr != nil {
			return serverkit.StructuredRawResult(result.BareError(cerr.Error())), nil
		}
		level := req.GetString("level", "err")
		lvl := level
		if lvl == "" {
			lvl = "err" // 空串走缺省（纯空白不豁免）
		}
		lvl = strings.ToLower(strings.TrimSpace(lvl))
		if !slices.Contains(logLevels, lvl) {
			return serverkit.StructuredRawResult(result.BareError(invalidLevelMsg(level))), nil
		}
		unit, uerr := safeUnit(req.GetString("service", ""))
		if uerr != "" {
			return serverkit.StructuredRawResult(result.BareError(uerr)), nil
		}
		since := req.GetString("since", "1 hour ago")
		if since == "" {
			since = "1 hour ago"
		}
		sinceQ := sshx.ShellQuote(strings.TrimSpace(since))
		sel := []cmdEntry{
			{"journal_errors", fmt.Sprintf("command -v journalctl >/dev/null 2>&1 && journalctl -p %s --since %s --no-pager 2>/dev/null | tail -50 || echo 'no journalctl'", lvl, sinceQ)},
			{"dmesg_errors", dmesgErrorsCmd},
			// 文件日志回退面：容器等无 journald 形态 journalctl 全空 ≠ 无日志——
			// /var/log 文件面常是唯一证据源（实弹 sess-1010-bbnbxb56：容器目标 11 次
			// journal 问询全空，业务日志就在 /var/log/app/*.log 滚动，专家只能低置信
			// 收场）。窗口按 since 折算分钟；文件数/行数双上限防洪水。
			{"var_log_recent", fmt.Sprintf(
				"files=$(find /var/log -type f \\( -name '*.log' -o -name syslog -o -name messages -o -name secure \\) -mmin -%d 2>/dev/null | head -8); if [ -n \"$files\" ]; then echo \"$files\" | while IFS= read -r f; do echo \"===== $f =====\"; tail -12 \"$f\" 2>/dev/null; done; else echo 'no recent /var/log files in window'; fi",
				sinceMinutes(since))},
		}
		if unit != "" {
			sel = append(sel, cmdEntry{"unit_journal", fmt.Sprintf("command -v journalctl >/dev/null 2>&1 && journalctl -u %s --no-pager 2>/dev/null | tail -50 || echo 'no journalctl'", unit)})
			// unit 文件命中面：无 journald 时按服务名 grep /var/log（-I 跳过二进制；
			// unit 已过 unitRe 白名单，无引号注入面）。
			base := strings.TrimSuffix(unit, ".service")
			sel = append(sel, cmdEntry{"unit_file_hits", fmt.Sprintf(
				"grep -ril -I '%s' /var/log 2>/dev/null | head -3 | while IFS= read -r f; do echo \"===== $f =====\"; grep -ih '%s' \"$f\" 2>/dev/null | tail -20; done",
				base, base)})
		}
		return serverkit.Structured(runSelected(host, sel)), nil
	}
}

// ---- get_processes ----

// sortSpec sort 关键字 → ps --sort 参数（键保持 sorted 序供错误串）。
var sortSpec = []struct {
	Key  string
	Flag string
}{
	{"cpu", "-%cpu"},
	{"mem", "-%mem"},
	{"pid", "-pid"},
	{"rss", "-rss"},
	{"start", "-start"},
}

// invalidSortMsg `invalid sort {sort!r}; valid: {sorted(...)}`（!r 用原始入参）。
func invalidSortMsg(sort string) string {
	keys := make([]string, len(sortSpec))
	for i, e := range sortSpec {
		keys[i] = e.Key
	}
	return fmt.Sprintf("invalid sort %s; valid: %s", errQuote(sort), errList(keys))
}

// processesHandler get_processes：check_host → sort 归一校验 → filter 非空插
// `| grep -F -i {quote}` → process_list/procs_by_user 双命令批执行。
func processesHandler() server.ToolHandlerFunc {
	return func(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		host, err := req.RequireString("host")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		if cerr := checkHostFn(host); cerr != nil {
			return serverkit.StructuredRawResult(result.BareError(cerr.Error())), nil
		}
		sortArg := req.GetString("sort", "cpu")
		s := sortArg
		if s == "" {
			s = "cpu" // 空串走缺省
		}
		s = strings.ToLower(strings.TrimSpace(s))
		var sortFlag string
		for _, e := range sortSpec {
			if e.Key == s {
				sortFlag = e.Flag
				break
			}
		}
		if sortFlag == "" {
			return serverkit.StructuredRawResult(result.BareError(invalidSortMsg(sortArg))), nil
		}
		filter := req.GetString("filter", "")
		// GNU ps -eo/--sort 在 BusyBox（Alpine）/BSD（macOS）静默空输出（2>/dev/null
		// 吞错，实弹 2026-09-25 生产容器 get_processes 全空）——先取 GNU 形，空则回退
		// BSD 全进程形（`ps -Ao`：macOS/BSD 的 `-o` 不带 -A 只列当前终端会话，实弹
		// 金标准 r4「get_processes 仅 2 zsh」），再回退 BusyBox 列形态（无 %cpu/%mem，
		// 排序退化为默认序）；filter 在选型后统一施加，各形态过滤语义一致。
		gnu := fmt.Sprintf("ps -eo pid,ppid,user,%%cpu,%%mem,rss,stat,start,cmd --sort=%s 2>/dev/null", sortFlag)
		bsd := "ps -Ao pid,ppid,user,vsz,rss,stat,comm 2>/dev/null"
		busybox := "ps -o pid,ppid,user,vsz,rss,stat,comm 2>/dev/null"
		var listCmd string
		if f := strings.TrimSpace(filter); f != "" {
			q := sshx.ShellQuote(f)
			listCmd = fmt.Sprintf(`o=$(%s); [ -n "$o" ] || o=$(%s); [ -n "$o" ] || o=$(%s); printf '%%s\n' "$o" | grep -F -i %s | head -21`, gnu, bsd, busybox, q)
		} else {
			listCmd = fmt.Sprintf(`o=$(%s); [ -n "$o" ] || o=$(%s); [ -n "$o" ] || o=$(%s); [ -n "$o" ] && printf '%%s\n' "$o" | head -21`, gnu, bsd, busybox)
		}
		procsByUser := `o=$(ps -eo user --no-headers 2>/dev/null | sort | uniq -c | sort -rn | head -10); [ -n "$o" ] || o=$(ps -Ao user 2>/dev/null | tail -n +2 | sort | uniq -c | sort -rn | head -10); [ -n "$o" ] || o=$(ps -o user 2>/dev/null | tail -n +2 | sort | uniq -c | sort -rn | head -10); [ -n "$o" ] && printf '%s\n' "$o"`
		sel := []cmdEntry{
			{"process_list", listCmd},
			{"procs_by_user", procsByUser},
		}
		return serverkit.Structured(runSelected(host, sel)), nil
	}
}

// ---- probe_host ----

// probeReasonFn probe_host 的「探测原因」步（校验通过后的远端分支）：
// "" = 可达；非空为失败原因。默认 sshx.ProbeJumpAware（跳板感知：ProxyJump
// 主机先 direct-tcpip 通道探活、失败回退 BatchMode ssh 子进程；无跳板回落纯
// TCP），测试可注入。
var probeReasonFn = func(host string) string {
	if err := sshx.ProbeJumpAware(host, sshx.ProbeTimeout()); err != nil {
		return err.Error()
	}
	return ""
}

// checkHostFn check_host：格式校验 + 本机豁免 + probe_host（跳板感知，经
// probeReasonFn 单源）。ask-ops 各数据工具的预检单源（run_readonly_command
// 例外：其执行本身就是拨号，不做预检）。
var checkHostFn = func(host string) error {
	if err := sshx.ValidateHost(host); err != nil {
		return err
	}
	if isLocalFn(host) {
		return nil
	}
	if reason := probeReasonFn(host); reason != "" {
		return errors.New(reason)
	}
	return nil
}

// probeValidateFail 空 host / 校验失败分支：契约键序 local/reachable/reason/host
// （空 host 分支无 host 值，omitempty 兜出；校验失败分支 host 恒非空）。
type probeValidateFail struct {
	Local     bool   `json:"local"`
	Reachable bool   `json:"reachable"`
	Reason    string `json:"reason"`
	Host      string `json:"host,omitempty"`
}

// probeTCPResult 本机 / TCP 探测分支：契约键序 local/reachable/host（reason
// 仅探测失败时补在 host 之后，omitempty）。
type probeTCPResult struct {
	Local     bool   `json:"local"`
	Reachable bool   `json:"reachable"`
	Host      string `json:"host,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

// probePayload 四分支契约形态：不检查 host 存在性之外的任何入参，
// 不发 error 键、不触达命令执行器。
func probePayload(host string) any {
	h := strings.TrimSpace(host)
	if h == "" {
		return probeValidateFail{Reason: "host 为空"}
	}
	if isLocalFn(h) {
		return probeTCPResult{Local: true, Reachable: true, Host: h}
	}
	if err := sshx.ValidateHost(h); err != nil {
		return probeValidateFail{Reason: err.Error(), Host: h}
	}
	reason := probeReasonFn(h)
	return probeTCPResult{Reachable: reason == "", Host: h, Reason: reason}
}

// probeHandler probe_host：唯一无 {"error":...} 形态的工具，恒 isError=false。
func probeHandler() server.ToolHandlerFunc {
	return func(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		host, err := req.RequireString("host")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		return serverkit.Structured(probePayload(host)), nil
	}
}
