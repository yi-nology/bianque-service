// Package askops 是 ask-ops MCP server 的 Go 实现（十五工具：固定清单面十件 +
// run_readonly_command(_s) 受审只读命令对 + run_approved_command(_s) 受审变更
// 命令对 + probe_credential 真认证探活）。
//
// 工具描述经 serverkit 注册表快照即 manifest 单源（见 internal/manifest 的
// RegisterHook 接线）；schema 形态：host 必填 string，其余可选 string 各带缺省。
// handler 一律 serverkit.StructuredRawResult（规范双写：structuredContent 主通道 +
// text 兼容镜像，契约见 docs/contracts/tool-envelope.md）——业务错误（check_host、
// 非法 section/level/sort/service、SSH 失败、守卫拒绝）以裸 {"error": "..."} dict
// 返回、isError=false（probe_host / probe_credential 例外：无 error 键的分支形态）；
// 仅 host 缺失这类 schema 违约走 isError。
//
// 工具分簇：inventory 四工具 + perf/ports 复用 inventorySpec 内核（commands.go
// 命令表）；logs/processes/probe 见 observe.go；readonly/dirusage 独立成文件；
// probe_credential 见 probecred.go。
package askops

import (
	"context"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"git.enjoye.top/enjoydream/bianque/tools/result"
	"git.enjoye.top/enjoydream/bianque/tools/serverkit"
)

// inventorySpec 单个 inventory 工具的表驱动描述：命令表 + section 映射 +
// opt_in 集合 + 可选结果后处理（derive；nil = 原样返回）。
type inventorySpec struct {
	cmds     []cmdEntry
	sections map[string][]string
	optIn    map[string]bool
	derive   func(map[string]string) map[string]any
}

var (
	hardwareSpec = inventorySpec{cmds: hardwareCmds, sections: hardwareSections, optIn: hardwareOptIn}
	systemSpec   = inventorySpec{cmds: systemCmds, sections: systemSections, optIn: systemOptIn, derive: systemDerived}
	networkSpec  = inventorySpec{cmds: networkCmds}
	securitySpec = inventorySpec{cmds: securityCmds, sections: securitySections}
	perfSpec     = inventorySpec{cmds: perfCmds, sections: perfSections}
	portSpec     = inventorySpec{cmds: portCmds}
)

// handler 组装工具 handler：check_host → _select → _run_selected（→ derive），
// 顺序即批处理执行顺序。网络错误经裸 error dict 返回。
func (s inventorySpec) handler() server.ToolHandlerFunc {
	return func(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		host, err := req.RequireString("host")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		if cerr := checkHostFn(host); cerr != nil {
			return serverkit.StructuredRawResult(result.BareError(cerr.Error())), nil
		}
		section := req.GetString("section", "all")
		sel, ok := selectCmds(s.cmds, s.sections, section, s.optIn)
		if !ok {
			return serverkit.StructuredRawResult(result.BareError(invalidSectionMsg(section, s.sections))), nil
		}
		inv := runSelected(host, sel)
		if s.derive != nil {
			return serverkit.Structured(s.derive(inv)), nil
		}
		return serverkit.Structured(inv), nil
	}
}

// hostDesc host 参数统一描述。
const hostDesc = "target hostname (localhost for local, others use SSH)"

// Register 注册 ask-ops 的九工具（注册顺序对齐 tools.register）。
func Register(r *serverkit.Registrar) {
	r.Add(mcp.NewTool("get_hardware_inventory",
		serverkit.ReadOnly(),
		mcp.WithDescription(`Collect hardware inventory. Includes CPU arch, memory, disk layout, LVM, network adapters, virtualization platform. USB devices are opt-in (section="usb"), excluded from default "all" (rarely needed in ops Q&A).`),
		mcp.WithString("host", mcp.Required(), mcp.Description(hostDesc)),
		mcp.WithString("section", mcp.DefaultString("all"),
			mcp.Description("subset to collect: cpu|memory|disk|network|usb|virt|all (default all; default excludes usb; network includes per-interface rx/tx counters from /proc/net/dev)")),
	), hardwareSpec.handler())

	r.Add(mcp.NewTool("get_system_inventory",
		serverkit.ReadOnly(),
		mcp.WithDescription(`Collect system inventory. Includes system type (server/desktop), OS version, structured platform profile (os-release: distro_id/pretty_name/version/variant/family rpm|debian|unknown — use it to pick family-correct package manager/firewall commands), nkvers, kernel, cmdline, boot mode, enabled services, package count + key packages (both RPM and Debian families reported, labeled rpm:/deb:), crontab, sshd config, environment, activation (Kylin-only; N/A elsewhere), package sources ([yum]/[apt] sections), grub config, root disk, root/sudo. kernel modules (lsmod) and sysctl parameters are opt-in (section="kernel"), excluded from default "all" (verbose, rarely the focus).`),
		mcp.WithString("host", mcp.Required(), mcp.Description(hostDesc)),
		mcp.WithString("section", mcp.DefaultString("all"),
			mcp.Description("subset to collect: os|services|packages|kernel|config|disk|activation|all (default all; default excludes kernel modules/sysctl)")),
	), systemSpec.handler())

	r.Add(mcp.NewTool("get_network_inventory",
		serverkit.ReadOnly(),
		mcp.WithDescription(`Collect network inventory. Includes firewall status (iptables/firewalld/netfilter modules/ufw). For NIC interfaces/IP use get_hardware_inventory(section="network").`),
		mcp.WithString("host", mcp.Required(), mcp.Description(hostDesc)),
	), networkSpec.handler())

	r.Add(mcp.NewTool("get_security_inventory",
		serverkit.ReadOnly(),
		mcp.WithDescription("Collect security and compliance inventory. Includes Kylin security mode (security-switch), SELinux/AppArmor, audit, auth, disk encryption, third-party security software."),
		mcp.WithString("host", mcp.Required(), mcp.Description(hostDesc)),
		mcp.WithString("section", mcp.DefaultString("all"),
			mcp.Description("subset to collect: mode|audit|auth|crypto|thirdparty|all (default all)")),
	), securitySpec.handler())

	r.Add(mcp.NewTool("get_performance_snapshot",
		serverkit.ReadOnly(),
		mcp.WithDescription(`Collect a real-time performance snapshot. Includes load average/uptime, memory usage, top-N processes by CPU and by memory, and iostat IO summary. For answering "why is it slow / is it under load" questions.`),
		mcp.WithString("host", mcp.Required(), mcp.Description(hostDesc)),
		mcp.WithString("section", mcp.DefaultString("all"),
			mcp.Description("subset to collect: load|mem|cpu|io|network|all (default all; network = two /proc/net/dev samples 2s apart, diff them for per-interface rx/tx rates)")),
	), perfSpec.handler())

	r.Add(mcp.NewTool("get_logs",
		serverkit.ReadOnly(),
		mcp.WithDescription(`Collect filtered logs. Returns journalctl entries at the given priority level within a time window (journal_errors), dmesg error-level messages (dmesg_errors), and a file-log fallback (var_log_recent: recently modified /var/log files with tails — the only evidence source on hosts without journald such as containers; empty journal does not mean no logs). If a service is given, also returns that unit's recent journal (unit_journal) and /var/log file hits for the service name (unit_file_hits). On container targets dmesg is SKIPPED with an explicit reason (containers share the host kernel, so dmesg carries sibling containers' OOM/panic output — cross-tenant leakage, not evidence about the target); use journal_errors / var_log_recent for container targets.`),
		mcp.WithString("host", mcp.Required(), mcp.Description(hostDesc)),
		mcp.WithString("service", mcp.DefaultString(""),
			mcp.Description("optional systemd unit name (e.g. sshd.service); empty = system journal")),
		mcp.WithString("level", mcp.DefaultString("err"),
			mcp.Description("journalctl priority: emerg|alert|crit|err|warning|notice|info|debug (default err)")),
		mcp.WithString("since", mcp.DefaultString("1 hour ago"),
			mcp.Description(`journalctl --since time spec, e.g. "1 hour ago", "today", "2025-01-01" (default "1 hour ago")`)),
	), logsHandler())

	r.Add(mcp.NewTool("get_processes",
		serverkit.ReadOnly(),
		mcp.WithDescription("List processes sorted by a field, optionally filtered by name. Returns top-20 process list and a per-user process count summary."),
		mcp.WithString("host", mcp.Required(), mcp.Description(hostDesc)),
		mcp.WithString("sort", mcp.DefaultString("cpu"),
			mcp.Description("cpu|mem|rss|pid|start (default cpu)")),
		mcp.WithString("filter", mcp.DefaultString(""),
			mcp.Description(`optional substring to filter process cmd lines (e.g. "nginx", "java")`)),
	), processesHandler())

	r.Add(mcp.NewTool("probe_host",
		serverkit.ReadOnly(),
		mcp.WithDescription("Probe target SSH reachability (preflight before opening a session; runs no commands and collects nothing)."),
		mcp.WithString("host", mcp.Required(),
			mcp.Description("target hostname / IP / ssh_config alias (localhost for local)")),
	), probeHandler())

	r.Add(mcp.NewTool("probe_credential",
		serverkit.ReadOnly(),
		mcp.WithDescription(`Verify that an SSH credential can actually authenticate: completes a real SSH auth handshake (public key, falling back to password) against the host configured for that credential, then closes the connection. Runs no remote commands and collects nothing. Distinguishes "the credential is not installed here" (staged=false) from "the credential was rejected" (staged=true, authenticated=false) and from "the host is unreachable". Use this to test a stored credential; use probe_host for a plain reachability preflight.`),
		mcp.WithString("host", mcp.Required(),
			mcp.Description("ssh_config alias of the credential to test (the credential instance name)")),
	), probeCredentialHandler())

	r.Add(mcp.NewTool("get_listening_ports",
		serverkit.ReadOnly(),
		mcp.WithDescription(`List listening TCP and UDP ports with the owning process where available. For answering "what is listening / is port X open" questions.`),
		mcp.WithString("host", mcp.Required(), mcp.Description(hostDesc)),
	), portSpec.handler())

	// 目录体积单层排行。
	r.Add(mcp.NewTool("get_dir_usage",
		serverkit.ReadOnly(),
		mcp.WithDescription(`Top-level directory size ranking (KB) under a path: one-shot du -x -d 1 -k with a ~25s guard (aligned with the 30s per-call budget; huge trees yield a partial ranking), sorted descending. For answering "which directories take the most space" — pair with df for mount-point usage. Also returns mounts_high_usage (mount points at >=80% usage): du -x stays on one filesystem, so separately mounted volumes (e.g. /data) do NOT appear in the ranking — that dimension is how you spot a full volume; re-run with path=<mount point> to rank inside it.`),
		mcp.WithString("host", mcp.Required(), mcp.Description(hostDesc)),
		mcp.WithString("path", mcp.DefaultString("/"),
			mcp.Description("absolute path to scan (e.g. /, /var, /home); -x stays on one filesystem")),
	), dirUsageHandler())

	// 受审只读命令执行——
	// 领域专家（mw-ops/db-ops/cicd-ops/obs-ops 等）的域 CLI 采集面。白名单 +
	// 逐二进制参数守卫 + 结构层注入防线，见 readonly.go。
	r.Add(mcp.NewTool("run_readonly_command",
		serverkit.ReadOnly(),
		mcp.WithDescription(`Run a vetted read-only diagnostic command on the target host (SSH): plain pipelines of allowlisted collect/diagnose CLIs only (redis-cli read commands / kafka-*.sh --describe / rabbitmqctl list_* / mysql -e 'SELECT|SHOW|...' / psql -c 'SELECT|...' / curl GET / docker+kubectl read subcommands / systemctl status...). Unquoted shell control characters (; & $() < > newline), non-allowlisted commands, write-side flags, SQL write forms (INSERT/UPDATE/DELETE/INTO OUTFILE/FOR UPDATE/EXPLAIN ANALYZE on writes), streaming/follow forms (tail -f/-F, journalctl -f, dmesg -w, kubectl logs -f / get -w, docker logs -f, ping without -c/-w, vmstat|sar|iostat interval without count, lsof -r), and mutation actions (ip set/add/flush, sort -o, date -s, ethtool setters, mysql --pager/--tee, psql -o) are rejected BEFORE execution — quote URLs/patterns containing & ; | (e.g. curl -s 'http://es:9200/_cat/shards?v&h=index'). stderr is MERGED into output (connection failures / permission errors are visible); exit_code is the last pipeline stage's. On timeout the partial output received so far is returned with timed_out=true. Output is tail-capped (last 400 lines / 32KB) — pipe through head yourself for the head of long listings. timeout cap 60s.`),
		mcp.WithString("host", mcp.Required(), mcp.Description(hostDesc)),
		mcp.WithString("command", mcp.Required(),
			mcp.Description(`read-only command to run, e.g. "redis-cli -h <host> INFO memory | head -40"; one plain pipeline (single quotes for args with spaces)`)),
		mcp.WithString("timeout_seconds", mcp.DefaultString("30"),
			mcp.Description("per-run budget in seconds, clamped to 5-60 (default 30)")),
	), readonlyHandler())

	// 批量形态：多命令面板（如五面板例检）一次 SSH 会话收口，逐命令独立
	// 受审/退出码/截断；任一被拒整批拒绝。单命令场景仍用 run_readonly_command。
	r.Add(mcp.NewTool("run_readonly_commands",
		serverkit.ReadOnly(),
		mcp.WithDescription(`Batch variant of run_readonly_command: run 1-10 vetted read-only pipelines in ONE SSH session (same allowlist, injection guard, stderr merge and streaming/follow rejections; whole batch is rejected if any command fails vetting, with the offending index). Each result carries its own exit_code, tail-capped output and timed_out flag. Shared budget = min(timeout_seconds x N, 60s) — on overall timeout the results received so far are returned per-command (unfinished ones flagged timed_out), so keep panels <=6 commands or split. Prefer this over N single calls when the command list is known upfront.`),
		mcp.WithString("host", mcp.Required(), mcp.Description(hostDesc)),
		mcp.WithArray("commands", mcp.Required(),
			mcp.WithStringItems(mcp.Description("read-only pipeline, same vetting rules as run_readonly_command"))),
		mcp.WithString("timeout_seconds", mcp.DefaultString("30"),
			mcp.Description("per-command budget in seconds, clamped to 5-60 (default 30); total = min(xN, 60s)")),
	), readonlyBatchHandler())

	// 受审变更执行——对称 readonly 对的变更面通道，见 approved.go。
	// 门=平台审批签发的执行凭据（HMAC token 绑命令原文/host/过期/nonce），
	// 非静态白名单；不在任何缺省 allow 白名单，引擎经 toolsForServer 直取。
	// 注：保持 mcp-go 缺省注解（readOnly=false/destructive=true）——宁缺勿错。
	r.Add(mcp.NewTool("run_approved_command",
		mcp.WithDescription(`Execute ONE human-approved change command on the target host, VERBATIM as approved. Requires an execution token minted by the bianque approval plane after a human approves the prescription: the token cryptographically binds the exact command text (sha256), target host, approval id and a short expiry — nothing may be altered after approval. Calls without a valid token are ALWAYS rejected: to execute a change, emit it in recommendation.steps with requires_approval=true and let the platform approval flow drive execution. Catastrophic patterns (rm -rf /, mkfs, raw-device dd/wipefs, fork bombs) are rejected even with a token. stderr is merged into output; exit_code returned; on timeout partial output is returned with timed_out=true; output tail-capped (last 400 lines / 32KB). timeout_seconds default 120, clamped 5-600 (change ops like package installs legitimately need longer than read probes).`),
		mcp.WithString("host", mcp.Required(), mcp.Description(hostDesc)),
		mcp.WithString("command", mcp.Required(),
			mcp.Description(`change command to run, EXACTLY as it appeared in the approved prescription (whitespace-normalized); one plain command per call`)),
		mcp.WithString("approval_id", mcp.Required(),
			mcp.Description("approval id from the platform approval that authorized this change")),
		mcp.WithString("token", mcp.Required(),
			mcp.Description("one-time execution token minted by the platform on approval (binds command text/host/expiry)")),
		mcp.WithString("timeout_seconds", mcp.DefaultString("120"),
			mcp.Description("per-run budget in seconds, clamped to 5-600 (default 120)")),
	), approvedHandler())

	// 批量形态：整批共享一张执行凭据（cmd_hash 覆盖全批原文），单连接整批执行。
	r.Add(mcp.NewTool("run_approved_commands",
		mcp.WithDescription(`Batch variant of run_approved_command: run 1-10 human-approved change commands in ONE SSH session, each VERBATIM as approved. The execution token's command hash covers the WHOLE batch — partial substitution after approval is rejected. Same token gate, catastrophic-pattern rejection, stderr merge and tail-cap as the single variant. Shared total budget = min(timeout_seconds x N, 900s); per-command budget default 120s clamped 5-600. Prefer the single tool for one command.`),
		mcp.WithString("host", mcp.Required(), mcp.Description(hostDesc)),
		mcp.WithArray("commands", mcp.Required(),
			mcp.WithStringItems(mcp.Description("change commands, EXACTLY as approved (whitespace-normalized); whole batch must match the token's command hash"))),
		mcp.WithString("approval_id", mcp.Required(),
			mcp.Description("approval id from the platform approval that authorized this change")),
		mcp.WithString("token", mcp.Required(),
			mcp.Description("one-time execution token minted by the platform on approval (binds the whole command list/host/expiry)")),
		mcp.WithString("timeout_seconds", mcp.DefaultString("120"),
			mcp.Description("per-command budget in seconds, clamped to 5-600 (default 120); total = min(xN, 900s)")),
	), approvedBatchHandler())
}
