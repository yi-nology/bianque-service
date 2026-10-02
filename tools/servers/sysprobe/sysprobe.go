// Package sysprobe 提供「主机确定性巡检分析器」MCP server（2 个只读工具）。
//
// K8sGPT 式分层（spec docs/superpowers/specs/2026-09-14-aiops-uplift-design.md §1）：
// 发现靠代码（模板化只读命令 + 阈值/正则判定产出结构化 Finding），LLM 只做解释。
// 命令全部模板化常量，绝不接受调用方传入命令串（无 shell 注入面）；分析器声明
// platform 门控，非 Linux 目标整机跳过（errors 留痕、不产 Finding）。
//
// 执行语义与 upgradeassessor 同构：check_host → is_local 分流本地/SSH 批量 →
// result 信封；stdout 纯净铁律同全仓（日志只进 stderr）。
package sysprobe

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"git.enjoye.top/enjoydream/bianque/tools/result"
	"git.enjoye.top/enjoydream/bianque/tools/serverkit"
	"git.enjoye.top/enjoydream/bianque/tools/sshx"

	"github.com/mark3labs/mcp-go/mcp"
)

// Finding 确定性检查产物：证据而非结论（LLM 只解释、禁止新增）。
type Finding struct {
	AnalyzerID string `json:"analyzer_id"`
	Group      string `json:"group"`    // 所属组键（消费方做 finding→域归属映射用）
	Severity   int    `json:"severity"` // L1-L4（与会话风险分级同语义）
	Title      string `json:"title"`
	Evidence   string `json:"evidence"` // 采集原文摘要（≤200 字符，对齐协议 snippet cap）
	Suggestion string `json:"suggestion"`
}

// analyzer 单个检查器：命令模板（常量）+ 纯函数判定。
type analyzer struct {
	ID       string
	Group    string
	Title    string
	Platform string // 目前全部 linux；非 Linux 目标整机跳过
	Cmds     []cmdEntry
	Judge    func(outs map[string]string) []Finding
}

type cmdEntry struct {
	Key string
	Cmd string
}

var analyzers = []analyzer{
	{
		ID: "cpu_load", Group: "cpu", Title: "CPU 负载水位", Platform: "linux",
		Cmds: []cmdEntry{
			{"loadavg", "cat /proc/loadavg 2>/dev/null"},
			{"cores", "nproc 2>/dev/null || grep -c '^processor' /proc/cpuinfo"},
		},
		Judge: func(o map[string]string) []Finding {
			fields := strings.Fields(o["loadavg"])
			cores, _ := strconv.Atoi(strings.TrimSpace(o["cores"]))
			if len(fields) == 0 || cores <= 0 {
				return nil
			}
			load1, err := strconv.ParseFloat(fields[0], 64)
			if err != nil {
				return nil
			}
			sev, th := 0, 0.0
			switch {
			case load1 > float64(4*cores):
				sev, th = 3, float64(4*cores)
			case load1 > float64(2*cores):
				sev, th = 2, float64(2*cores)
			}
			if sev == 0 {
				return nil
			}
			return []Finding{{AnalyzerID: "cpu_load", Severity: sev,
				Title:      fmt.Sprintf("CPU 负载过高：load1=%.2f（%d 核，阈值 %.0f）", load1, cores, th),
				Evidence:   clip("loadavg: " + o["loadavg"]),
				Suggestion: "定位高 CPU 进程（top/ps 按占用排序），确认是否业务峰值或失控进程"}}
		},
	},
	{
		ID: "cpu_top", Group: "cpu", Title: "CPU 占用 Top 进程", Platform: "linux",
		Cmds: []cmdEntry{{"top", "ps -eo pcpu,pid,comm --sort=-pcpu 2>/dev/null | head -6"}},
		Judge: func(o map[string]string) []Finding {
			first := firstDataLine(o["top"], 1) // 跳过表头
			if first == "" {
				return nil
			}
			fields := strings.Fields(first)
			if len(fields) < 3 {
				return nil
			}
			pct, err := strconv.ParseFloat(fields[0], 64)
			if err != nil || pct < 80 {
				return nil
			}
			return []Finding{{AnalyzerID: "cpu_top", Severity: 2,
				Title:      fmt.Sprintf("进程 %s CPU 占用 %.1f%%", fields[2], pct),
				Evidence:   clip(o["top"]),
				Suggestion: "确认该进程是否预期（业务峰值/挖矿/失控循环），必要时限流或重启"}}
		},
	},
	{
		ID: "mem_usage", Group: "memory", Title: "内存使用率", Platform: "linux",
		Cmds: []cmdEntry{{"meminfo", "grep -E '^(MemTotal|MemAvailable|SwapTotal|SwapFree):' /proc/meminfo 2>/dev/null"}},
		Judge: func(o map[string]string) []Finding {
			total := meminfoKB(o["meminfo"], "MemTotal")
			avail := meminfoKB(o["meminfo"], "MemAvailable")
			if total <= 0 || avail < 0 {
				return nil
			}
			usedPct := 100 * float64(total-avail) / float64(total)
			sev := 0
			switch {
			case usedPct > 95:
				sev = 3
			case usedPct > 90:
				sev = 2
			}
			if sev == 0 {
				return nil
			}
			return []Finding{{AnalyzerID: "mem_usage", Severity: sev,
				Title:      fmt.Sprintf("内存使用率 %.1f%%（可用 %dMB / 总量 %dMB）", usedPct, avail/1024, total/1024),
				Evidence:   clip(o["meminfo"]),
				Suggestion: "定位大内存进程（ps/rss 排序），排查泄漏或调整缓存；必要时扩容"}}
		},
	},
	{
		ID: "swap_usage", Group: "memory", Title: "Swap 使用率", Platform: "linux",
		Cmds: []cmdEntry{{"meminfo", "grep -E '^(MemTotal|MemAvailable|SwapTotal|SwapFree):' /proc/meminfo 2>/dev/null"}},
		Judge: func(o map[string]string) []Finding {
			total := meminfoKB(o["meminfo"], "SwapTotal")
			free := meminfoKB(o["meminfo"], "SwapFree")
			if total <= 0 || free < 0 {
				return nil
			}
			usedPct := 100 * float64(total-free) / float64(total)
			sev := 0
			switch {
			case usedPct > 95:
				sev = 3
			case usedPct > 80:
				sev = 2
			}
			if sev == 0 {
				return nil
			}
			return []Finding{{AnalyzerID: "swap_usage", Severity: sev,
				Title:      fmt.Sprintf("Swap 使用率 %.1f%%（%dMB/%dMB）", usedPct, (total-free)/1024, total/1024),
				Evidence:   clip(o["meminfo"]),
				Suggestion: "Swap 高位通常伴随内存压力：结合 mem_usage 定位大页/泄漏进程，评估加内存或降配"}}
		},
	},
	{
		ID: "disk_space", Group: "disk", Title: "磁盘空间使用率", Platform: "linux",
		Cmds: []cmdEntry{{"df", "df -P 2>/dev/null"}},
		Judge: func(o map[string]string) []Finding {
			return dfJudge("disk_space", o["df"], 85, 95)
		},
	},
	{
		ID: "inode_usage", Group: "disk", Title: "inode 使用率", Platform: "linux",
		Cmds: []cmdEntry{{"dfi", "df -Pi 2>/dev/null"}},
		Judge: func(o map[string]string) []Finding {
			return dfJudge("inode_usage", o["dfi"], 85, 95)
		},
	},
	{
		ID: "io_wait", Group: "diskio", Title: "IO 等待（iowait）", Platform: "linux",
		Cmds: []cmdEntry{{"vmstat", "vmstat 1 2 2>/dev/null | tail -1"}},
		Judge: func(o map[string]string) []Finding {
			fields := strings.Fields(strings.TrimSpace(o["vmstat"]))
			if len(fields) < 16 { // vmstat 尾行 ≥16 列，第 16 列=wa
				return nil
			}
			wa, err := strconv.ParseFloat(fields[15], 64)
			if err != nil || wa < 30 {
				return nil
			}
			sev := 2
			if wa > 50 {
				sev = 3
			}
			return []Finding{{AnalyzerID: "io_wait", Severity: sev,
				Title:      fmt.Sprintf("iowait %.1f%%，IO 等待偏高", wa),
				Evidence:   clip(o["vmstat"]),
				Suggestion: "用 iostat -x 定位高 util 设备，排查突发写入/慢盘；结合 io-analysis 专家深挖"}}
		},
	},
	{
		ID: "zombie_procs", Group: "proc", Title: "僵尸进程", Platform: "linux",
		Cmds: []cmdEntry{{"zombies", "ps -eo stat 2>/dev/null | grep -c '^Z'"}},
		Judge: func(o map[string]string) []Finding {
			n, err := strconv.Atoi(strings.TrimSpace(o["zombies"]))
			if err != nil || n <= 0 {
				return nil
			}
			sev := 1
			if n > 10 {
				sev = 2
			}
			return []Finding{{AnalyzerID: "zombie_procs", Severity: sev,
				Title:      fmt.Sprintf("存在 %d 个僵尸进程", n),
				Evidence:   clip(o["zombies"]),
				Suggestion: "定位父进程（ps -o ppid）并处理其 wait 回收；持续增长需排查父进程缺陷"}}
		},
	},
	{
		ID: "d_state_procs", Group: "proc", Title: "不可中断睡眠（D 状态）进程", Platform: "linux",
		Cmds: []cmdEntry{{"dstate", "ps -eo stat 2>/dev/null | grep -c '^D'"}},
		Judge: func(o map[string]string) []Finding {
			n, err := strconv.Atoi(strings.TrimSpace(o["dstate"]))
			if err != nil || n <= 5 {
				return nil
			}
			return []Finding{{AnalyzerID: "d_state_procs", Severity: 2,
				Title:      fmt.Sprintf("D 状态进程 %d 个（IO 挂起迹象）", n),
				Evidence:   clip(o["dstate"]),
				Suggestion: "结合 io_wait 判断存储健康；D 状态进程不可 kill，须先解决 IO 阻塞"}}
		},
	},
	{
		ID: "tcp_established", Group: "net", Title: "TCP established 连接数", Platform: "linux",
		Cmds: []cmdEntry{{"ss", "ss -ant state established 2>/dev/null | tail -n +2 | wc -l"}},
		Judge: func(o map[string]string) []Finding {
			n, err := strconv.Atoi(strings.TrimSpace(o["ss"]))
			if err != nil {
				return nil
			}
			sev := 0
			switch {
			case n > 5000:
				sev = 3
			case n > 2000:
				sev = 2
			}
			if sev == 0 {
				return nil
			}
			return []Finding{{AnalyzerID: "tcp_established", Severity: sev,
				Title:      fmt.Sprintf("TCP established 连接 %d 条，超出常规水位", n),
				Evidence:   clip(o["ss"]),
				Suggestion: "按对端聚合定位连接来源（ss -ant | awk 聚合），排查连接泄漏或突发流量"}}
		},
	},
	{
		ID: "failed_units", Group: "service", Title: "systemd 失败单元", Platform: "linux",
		Cmds: []cmdEntry{{"failed", "systemctl list-units --state=failed --no-legend --plain 2>/dev/null"}},
		Judge: func(o map[string]string) []Finding {
			lines := nonEmptyLines(o["failed"])
			if len(lines) == 0 {
				return nil
			}
			return []Finding{{AnalyzerID: "failed_units", Severity: 2,
				Title:      fmt.Sprintf("%d 个 systemd 单元处于 failed 状态", len(lines)),
				Evidence:   clip(o["failed"]),
				Suggestion: "逐个 systemctl status 定位失败原因，区分残留失败（reset-failed）与真实故障"}}
		},
	},
	{
		ID: "cert_expiry", Group: "cert", Title: "主机证书有效期", Platform: "linux",
		Cmds: []cmdEntry{{"certs", "for f in /etc/ssl/certs/server.crt /etc/pki/tls/certs/server.crt /etc/nginx/ssl/server.crt; do [ -f \"$f\" ] && echo \"$f\" && openssl x509 -enddate -noout -in \"$f\" 2>/dev/null; done"}},
		Judge: func(o map[string]string) []Finding {
			return certJudge(o["certs"], 14, 3)
		},
	},
	{
		ID: "sshd_hardening", Group: "security", Title: "SSHD 基线", Platform: "linux",
		Cmds: []cmdEntry{{"sshd", "grep -E '^[[:space:]]*(PermitRootLogin|PasswordAuthentication)' /etc/ssh/sshd_config 2>/dev/null"}},
		Judge: func(o map[string]string) []Finding {
			var fs []Finding
			if v := sshdValue(o["sshd"], "PermitRootLogin"); v == "yes" {
				fs = append(fs, Finding{AnalyzerID: "sshd_hardening", Severity: 2,
					Title:      "SSH 允许 root 直接登录（PermitRootLogin yes）",
					Evidence:   clip(o["sshd"]),
					Suggestion: "改为 prohibit-password 或 no，走普通账号+提权"})
			}
			if v := sshdValue(o["sshd"], "PasswordAuthentication"); v == "yes" {
				fs = append(fs, Finding{AnalyzerID: "sshd_hardening", Severity: 1,
					Title:      "SSH 开启密码认证（PasswordAuthentication yes）",
					Evidence:   clip(o["sshd"]),
					Suggestion: "在密钥登录验证可用后关闭密码认证，降低爆破面"})
			}
			return fs
		},
	},
}

// Groups 全部组键（字典序）。
func Groups() []string {
	seen := map[string]bool{}
	out := []string{}
	for _, a := range analyzers {
		if !seen[a.Group] {
			seen[a.Group] = true
			out = append(out, a.Group)
		}
	}
	sort.Strings(out)
	return out
}

// Injected for tests（与 upgradeassessor 同一套替换点）。
var (
	checkHostF = sshx.CheckHost
	execBatchF = execBatch
	unameF     = uname
)

func execBatch(host string, cmds []string, timeout int) ([]string, error) {
	if sshx.IsLocal(host) {
		return sshx.BatchLocal(host, cmds, timeout), nil
	}
	delim, derr := sshx.RandomDelimiter()
	if derr != nil {
		return nil, derr
	}
	conn, err := sshx.Dial(host, timeout)
	if err != nil {
		return nil, fmt.Errorf("SSH batch to %s failed: %w", host, err)
	}
	defer func() { _ = conn.Close() }()
	return conn.Batch(host, cmds, timeout, delim)
}

// uname 目标机平台探测（本地/SSH 同路径），失败返回空串（按不支持处理）。
func uname(host string) string {
	outs, err := execBatch(host, []string{"uname -s"}, 10)
	if err != nil || len(outs) == 0 {
		return ""
	}
	return strings.TrimSpace(outs[0])
}

// runAnalyzers 执行选中的分析器：平台门控 → 批量采集 → 纯函数判定。
// 采集/判定失败进 errors 留痕（best-effort，绝不让单个分析器拖垮整轮）。
func runAnalyzers(host string, list []analyzer) map[string]any {
	findings := []Finding{}
	errs := []map[string]string{}
	elapsed := map[string]int64{}
	if len(list) == 0 {
		return map[string]any{"host": host, "analyzers_run": 0, "findings": findings, "errors": errs, "elapsed_ms": elapsed}
	}
	platform := unameF(host)
	for _, a := range list {
		if a.Platform != "" && !strings.EqualFold(a.Platform, platform) {
			errs = append(errs, map[string]string{"analyzer_id": a.ID, "error": "目标平台 " + platformOr(platform) + " 不支持（限 " + a.Platform + "），跳过"})
			continue
		}
		start := time.Now()
		cmds := make([]string, len(a.Cmds))
		for i, c := range a.Cmds {
			cmds[i] = c.Cmd
		}
		outsRaw, err := execBatchF(host, cmds, 30)
		elapsed[a.ID] = time.Since(start).Milliseconds()
		if err != nil {
			errs = append(errs, map[string]string{"analyzer_id": a.ID, "error": err.Error()})
			continue
		}
		outs := map[string]string{}
		for i, e := range a.Cmds {
			if i < len(outsRaw) {
				outs[e.Key] = outsRaw[i]
			}
		}
		for _, f := range a.Judge(outs) {
			f.Group = a.Group
			findings = append(findings, f)
		}
	}
	return map[string]any{"host": host, "analyzers_run": len(list), "findings": findings, "errors": errs, "elapsed_ms": elapsed}
}

func platformOr(p string) string {
	if p == "" {
		return "unknown"
	}
	return p
}

// ---- 判定辅助（纯函数，单测直打） ----

// meminfoKB 从 /proc/meminfo 摘录取 kB 值；缺失返回 -1。
func meminfoKB(meminfo, key string) int64 {
	for _, line := range strings.Split(meminfo, "\n") {
		if strings.HasPrefix(line, key+":") {
			n, _ := strconv.ParseInt(strings.Fields(strings.TrimSpace(strings.TrimPrefix(line, key+":")))[0], 10, 64)
			return n
		}
	}
	return -1
}

// dfJudge df -P / df -Pi 通用判定：按 %Used 列（第 5 列）过滤本地块设备（/dev 开头）。
func dfJudge(id, dfOut string, warn, crit float64) []Finding {
	var fs []Finding
	for _, line := range strings.Split(dfOut, "\n") {
		f := strings.Fields(strings.TrimSpace(line))
		if len(f) < 6 || !strings.HasPrefix(f[0], "/dev") {
			continue
		}
		pct := strings.TrimSuffix(f[4], "%")
		v, err := strconv.ParseFloat(pct, 64)
		if err != nil {
			continue
		}
		sev := 0
		switch {
		case v > crit:
			sev = 3
		case v > warn:
			sev = 2
		}
		if sev == 0 {
			continue
		}
		fs = append(fs, Finding{AnalyzerID: id, Severity: sev,
			Title:      fmt.Sprintf("%s 使用率 %.0f%%（挂载点 %s）", map[bool]string{true: "inode", false: "磁盘"}[id == "inode_usage"], v, f[5]),
			Evidence:   clip(line),
			Suggestion: "定位大文件/大目录（du -x --max-depth）清理或扩容；inode 高查海量小文件"})
	}
	return fs
}

// certJudge 解析 `路径 + notAfter=` 成对输出，days 天内告警。
func certJudge(out string, warnDays, critDays int) []Finding {
	var fs []Finding
	lines := nonEmptyLines(out)
	for i := 0; i+1 < len(lines); i++ {
		if !strings.HasPrefix(lines[i], "/") {
			continue
		}
		idx := strings.Index(lines[i+1], "notAfter=")
		if idx < 0 {
			continue
		}
		end, err := time.Parse(time.ANSIC, strings.TrimSpace(lines[i+1][idx+len("notAfter="):]))
		if err != nil {
			continue // openssl 日期格式差异：宁可漏报不误报
		}
		days := int(time.Until(end).Hours() / 24)
		sev := 0
		switch {
		case days < critDays:
			sev = 3
		case days < warnDays:
			sev = 2
		}
		if sev == 0 {
			continue
		}
		fs = append(fs, Finding{AnalyzerID: "cert_expiry", Severity: sev,
			Title:      fmt.Sprintf("证书 %s 还有 %d 天到期", lines[i], days),
			Evidence:   clip(lines[i] + " " + lines[i+1]),
			Suggestion: "尽快续期并部署，避免到期业务中断"})
	}
	return fs
}

// sshdValue 从 sshd_config 摘录取配置值（首个命中）。
func sshdValue(sshdOut, key string) string {
	for _, line := range strings.Split(sshdOut, "\n") {
		f := strings.Fields(line)
		if len(f) >= 2 && f[0] == key {
			return strings.ToLower(f[1])
		}
	}
	return ""
}

func nonEmptyLines(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(l); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func firstDataLine(s string, skip int) string {
	lines := nonEmptyLines(s)
	if len(lines) <= skip {
		return ""
	}
	return lines[skip]
}

// clip 证据截断（≤200 字符，对齐协议 snippet cap）。
func clip(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 200 {
		return s[:200]
	}
	return s
}

// ---- mock fixture（BQ_SYSPROBE_MOCK=1）：memory 组 1 条 L2，其余组空——e2e/演示确定性 ----

func mockRun(host string, list []analyzer, mode string) map[string]any {
	findings := []Finding{}
	if mode == "clean" {
		return map[string]any{"host": host, "analyzers_run": len(list), "findings": findings, "errors": []map[string]string{}, "elapsed_ms": map[string]int64{}, "mock": true}
	}
	emitted := map[string]bool{}
	for _, a := range list {
		if a.Group == "memory" && !emitted["memory"] {
			emitted["memory"] = true // 每组一条，与组数一致（不随组内分析器数翻倍）
			findings = append(findings, Finding{AnalyzerID: "swap_usage", Group: "memory", Severity: 2,
				Title:      "Swap 使用率 87.5%（mock 固定样例）",
				Evidence:   "SwapTotal: 2097148 kB\nSwapFree: 262144 kB（mock）",
				Suggestion: "mock 模式固定样例：结合内存压力排查（非真实采集）"})
		}
	}
	return map[string]any{"host": host, "analyzers_run": len(list), "findings": findings, "errors": []map[string]string{}, "elapsed_ms": map[string]int64{}, "mock": true}
}

// ---- MCP 工具注册 ----

// Register 注册 2 个只读工具。
func Register(r *serverkit.Registrar) {
	r.Add(mcp.NewTool("list_analyzers",
		serverkit.ReadOnly(),
		mcp.WithDescription("List all deterministic host-check analyzers (id/group/title/platform). Call before run_analyzers to discover valid groups and analyzer ids. Read-only, no host access."),
	), func(_ context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		type item struct {
			ID       string `json:"id"`
			Group    string `json:"group"`
			Title    string `json:"title"`
			Platform string `json:"platform"`
		}
		items := make([]item, 0, len(analyzers))
		for _, a := range analyzers {
			items = append(items, item{ID: a.ID, Group: a.Group, Title: a.Title, Platform: a.Platform})
		}
		return mcp.NewToolResultText(result.Marshal(map[string]any{"analyzers": items, "groups": Groups()})), nil
	})

	r.Add(mcp.NewTool("run_analyzers",
		serverkit.ReadOnly(),
		mcp.WithDescription("Run selected read-only host analyzers and return structured findings (evidence, not conclusions). Select by groups or analyzers (mutually exclusive); host=localhost for local execution, others use SSH config."),
		mcp.WithString("host", mcp.Description("target hostname (default localhost)")),
		mcp.WithArray("groups", mcp.Description("analyzer groups to run (see list_analyzers); omit for all")),
		mcp.WithArray("analyzers", mcp.Description("analyzer ids to run (see list_analyzers); mutually exclusive with groups")),
	), func(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		host := "localhost"
		if h, err := req.RequireString("host"); err == nil && strings.TrimSpace(h) != "" {
			host = strings.TrimSpace(h)
		}
		groups := stringSlice(req, "groups")
		ids := stringSlice(req, "analyzers")
		if len(groups) > 0 && len(ids) > 0 {
			return mcp.NewToolResultText(result.Marshal(map[string]string{"error": "groups 与 analyzers 二选一"})), nil
		}
		list, err := selectAnalyzers(groups, ids)
		if err != nil {
			return mcp.NewToolResultText(result.Marshal(map[string]string{"error": err.Error()})), nil
		}
		if mode := mockMode(); mode != "" {
			return mcp.NewToolResultText(result.Marshal(mockRun(host, list, mode))), nil
		}
		if err := checkHostF(host); err != nil {
			return mcp.NewToolResultText(result.Marshal(map[string]string{"error": err.Error()})), nil
		}
		return mcp.NewToolResultText(result.Marshal(runAnalyzers(host, list))), nil
	})
}

// selectAnalyzers 组/id 二选一选择分析器（保持注册表序）。
func selectAnalyzers(groups, ids []string) ([]analyzer, error) {
	if len(groups) > 0 && len(ids) > 0 {
		return nil, fmt.Errorf("groups 与 analyzers 二选一")
	}
	if len(groups) == 0 && len(ids) == 0 {
		return analyzers, nil
	}
	wantGroup := map[string]bool{}
	for _, g := range groups {
		if !knownGroup(g) {
			return nil, fmt.Errorf("未知组 %q（合法：%s）", g, strings.Join(Groups(), ","))
		}
		wantGroup[g] = true
	}
	wantID := map[string]bool{}
	for _, id := range ids {
		if !knownID(id) {
			return nil, fmt.Errorf("未知分析器 %q（合法：%s）", id, allIDs())
		}
		wantID[id] = true
	}
	var out []analyzer
	for _, a := range analyzers {
		if (len(groups) > 0 && wantGroup[a.Group]) || (len(ids) > 0 && wantID[a.ID]) {
			out = append(out, a)
		}
	}
	return out, nil
}

func knownGroup(g string) bool {
	for _, k := range Groups() {
		if k == g {
			return true
		}
	}
	return false
}

func knownID(id string) bool {
	for _, a := range analyzers {
		if a.ID == id {
			return true
		}
	}
	return false
}

func allIDs() string {
	var ids []string
	for _, a := range analyzers {
		ids = append(ids, a.ID)
	}
	return strings.Join(ids, ",")
}

func stringSlice(req mcp.CallToolRequest, key string) []string {
	args := req.GetArguments()
	raw, ok := args[key]
	if !ok {
		return nil
	}
	items, ok := raw.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(items))
	for _, it := range items {
		if s, ok := it.(string); ok && strings.TrimSpace(s) != "" {
			out = append(out, strings.TrimSpace(s))
		}
	}
	return out
}

// mockMode 返回 mock 档位：""=真实采集；"1"=含 1 条 memory L2 finding 的固化样例；
// "clean"=全空 findings（e2e 静默分支确定性）。其他值=非 mock。
func mockMode() string {
	v, ok := os.LookupEnv("BQ_SYSPROBE_MOCK")
	if !ok {
		return ""
	}
	switch strings.TrimSpace(strings.ToLower(v)) {
	case "1", "true":
		return "1"
	case "clean":
		return "clean"
	}
	return ""
}
