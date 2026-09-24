// Package scriptx 是 script-assistant MCP server 的 Go 移植（get_system_env /
// read_files 两工具，真相源 script-assistant/tools.py 全文 200 行）。
//
// 与 ask-ops 共用 internal/sshx 执行底座；script-assistant Python 侧 common.py
// 与 ask-ops 的语义差异经统一收敛后按如下方式落地（偏差记录，见 Task 16 包注释）：
//   - 定界符：script-assistant 的 ssh_exec_batch 缺省（delimiter=None）生成
//     每次调用随机定界符 `__AIOPS_BATCH_DELIM__+secrets.token_hex(16)`
//     （common.py:215-218——read_files 会回传任意文件内容，固定定界符可能被
//     文件内容命中导致整批作废）。两工具（get_system_env/read_files）调用时
//     均未显式传 delimiter → 本侧 execBatch 经 randomDelimiter 生成随机值。
//   - 本地分支无 [exit=N] stderr 注入：Python script-assistant 仅
//     results.append(r.stdout)（无 ask-ops 的失败可观测性增强）。本侧按任务
//     钉点复用 sshx.BatchLocal（含注入）——get_system_env 各命令均有
//     2>/dev/null 守卫、read_files 错误分支打印 AIOPS_FILE_ERROR 且 rc=0，
//     常规路径不可达，注入仅出现在异常环境的诊断通道。
//   - validate_host 错误串：script-assistant 为 `host {h} 无法解析: {e}`
//     且无 ssh_config 别名回退；本侧沿用 sshx.ValidateHost 统一串
//     `host {h} 无法解析且无 ssh_config 别名`（带别名回退），与 ask-ops/
//     terminal 移植一致收敛。
//   - 探测/拨号的 ssh_config 覆盖（HostName/Port/ProxyJump/密码平面）为
//     ask-ops 增强能力，script-assistant Python 原始语义是裸 ~/.ssh/config
//     的 user/identityfile/port 三项；本侧统一走 sshx（部署裁决同 Task 14）。
//
// handler 形态：业务错误（check_host、paths 非法、SSH 失败）同 Python 以裸
// {"error": "..."} dict 返回、isError=false；仅 host 缺失这类 schema 违约走
// isError（Python 侧由 FastMCP 入参校验承担）。返回 struct 字段序 = Python
// dict 插入序（JSON 键序即 Python 端可观察顺序）。
package scriptx

import (
	"context"
	"crypto/rand"
	"encoding/hex"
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

// execTimeout 单命令预算（秒）：Python 两工具均 ssh_exec_batch(host, cmds, 30)。
const execTimeout = 30

// errPayload 裸错误 dict——注意不是 terminal 三信封（result.Err）。
type errPayload struct {
	Error string `json:"error"`
}

// marshalStr 便捷包装：result.Marshal（ensure_ascii=False 对齐，不转义 HTML）。
func marshalStr(v any) string { return result.Marshal(v) }

// errText 裸错误 dict 的 JSON 文本。
func errText(msg string) string { return marshalStr(errPayload{Error: msg}) }

// isLocalFn / dialFn 可注入钩子（默认 sshx 真实现），测试隔离本机判定与真实拨号。
var (
	isLocalFn = sshx.IsLocal
	dialFn    = sshx.Dial
)

// randomDelimiter 每次调用生成随机批处理定界符：`__AIOPS_BATCH_DELIM__` +
// hex(16 随机字节)（secrets.token_hex(16) 等价，32 个 hex 字符）。熵源故障时
// 返回错误（Python secrets 底层 os.urandom 失败同样抛异常路径）。
func randomDelimiter() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("random delimiter: %v", err)
	}
	return sshx.BatchDelim + hex.EncodeToString(b[:]), nil
}

// batchDelimFn 定界符槽位（可注入，测试隔离随机性）；默认指向 randomDelimiter。
var batchDelimFn = randomDelimiter

// execBatch 生产执行器：is_local 判定 → 本地 BatchLocal / 远程 Dial+Batch（连接
// 每工具新建即关，Python 每次新建 SSHClient 同构）。定界符每次调用随机
// （script-assistant/common.py:215-218 默认行为，见包注释）。
//
// 错误外壳钉点与 askops.execBatch 同构：Dial 分支失败补 Python 外层包装
// "SSH batch to %s failed: %v"（Python 连接 raise 在 try 块内被二次包装）。
func execBatch(host string, cmds []string) ([]string, error) {
	if isLocalFn(host) {
		return sshx.BatchLocal(host, cmds, execTimeout), nil
	}
	delim, err := batchDelimFn()
	if err != nil {
		return nil, err
	}
	conn, err := dialFn(host, execTimeout)
	if err != nil {
		return nil, fmt.Errorf("SSH batch to %s failed: %v", host, err)
	}
	defer func() { _ = conn.Close() }()
	return conn.Batch(host, cmds, execTimeout, delim)
}

// execBatchFn 执行器槽位（可注入，测试假执行）；默认指向生产 execBatch。
var execBatchFn = execBatch

// ---- read_files：路径校验与文件读取协议（tools.py:6-77）----

// readFileCap READ_FILE_CAP = 10 * 1024 * 1024（单文件 10MB 上限）。
const readFileCap = 10 * 1024 * 1024

// readFileAllowedExts READ_FILE_ALLOWED_EXTS 逐字（tools.py:8-12）：
// 仅允许脚本/配置文件类文本，防止任意文件（凭证等）外泄。
var readFileAllowedExts = []string{
	".py", ".sh", ".bash", ".zsh", ".yml", ".yaml", ".toml", ".conf", ".cfg",
	".ini", ".json", ".xml", ".md", ".txt", ".log", ".service", ".rules",
	".list", ".sources", ".cnf", ".profile", ".bashrc",
}

// readFileDeniedParts READ_FILE_DENIED_PARTS 逐字（tools.py:13-18）：
// 敏感凭证路径子串拒绝列表（对 p.lower() 子串匹配）。
var readFileDeniedParts = []string{
	"/.ssh/", "id_rsa", "id_ed25519", "id_dsa", "id_ecdsa", ".aws/", ".kube/",
	".docker/", "/etc/ssh/", "/etc/shadow", "/etc/gshadow", "/etc/passwd",
	"/etc/sudoers", "/.gnupg/", ".netrc", ".pgpass",
	"credential", "credentials", "secret", "private_key", ".pem", ".key",
}

// splitExt Python os.path.splitext(p)[1] 等价（posixpath._splitext 子集）：
// 取最后一个 '.' 之后为扩展名，但 basename 前导点全为点时不计（隐藏文件
// 语义：".bashrc"/".gitconfig" → 无扩展名）。Go 的 path.Ext 不做前导点豁免
// （"/a/.gitconfig" → ".gitconfig"），会误拒 Python 允许的隐藏文件，故自实现。
func splitExt(p string) string {
	sepIdx := strings.LastIndexByte(p, '/')
	dotIdx := strings.LastIndexByte(p, '.')
	if dotIdx > sepIdx {
		for i := sepIdx + 1; i < dotIdx; i++ {
			if p[i] != '.' {
				return p[dotIdx:]
			}
		}
	}
	return ""
}

// validateReadPath Python _validate_read_path 等价：返回 "" 允许；非空为拒绝
// 原因（错误串逐字，含中文与 strip 后的路径）。规则：命中敏感子串一律拒绝；
// 其余路径带扩展名则须在允许列表内，无扩展名（含隐藏文件）允许。
// 移植真相源：script-assistant/tools.py:21-37。
func validateReadPath(p any) string {
	s, ok := p.(string)
	if !ok || strings.TrimSpace(s) == "" {
		return "路径为空"
	}
	sp := strings.TrimSpace(s)
	low := strings.ToLower(sp)
	for _, part := range readFileDeniedParts {
		if strings.Contains(low, part) {
			return fmt.Sprintf("路径 %s 为敏感文件，已拒绝读取", sp)
		}
	}
	if ext := strings.ToLower(splitExt(sp)); ext != "" && !slices.Contains(readFileAllowedExts, ext) {
		return fmt.Sprintf("路径 %s 扩展名 %s 不在允许列表（脚本/配置文件）内", sp, ext)
	}
	return ""
}

// shellQuote shlex.quote 等价（与 askops 同源副本，CPython shlex.py 逐字）：
// _find_unsafe = [^\w@%+=:,./-]（re.ASCII）；不安全字符单引号包裹，
// 内嵌单引号按 '"'"' 拼接。read_files 的路径引用（tools.py:191）。
var shlexUnsafe = regexp.MustCompile(`[^\w@%+=:,./-]`)

func shellQuote(s string) string {
	if s == "" {
		return "''"
	}
	if !shlexUnsafe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}

// readFileCmd Python _read_file_cmd 等价：输出错误标记，或 size 头 + 截断正文。
// quotedPath 须已经 shellQuote。错误分支不 exit shell——远端批处理串接多条
// 同构命令，exit 会中止后续文件。模板逐字（tools.py:40-55）。
func readFileCmd(quotedPath string) string {
	return "f=" + quotedPath + `
if [ ! -e "$f" ]; then printf 'AIOPS_FILE_ERROR:no such file\n'
elif [ ! -f "$f" ] || [ -d "$f" ]; then printf 'AIOPS_FILE_ERROR:not a regular file\n'
elif [ ! -r "$f" ]; then printf 'AIOPS_FILE_ERROR:permission denied\n'
else
  sz=$(stat -c %s "$f" 2>/dev/null || stat -f %z "$f" 2>/dev/null || echo 0)
  printf 'AIOPS_SIZE:%s\n' "$sz"
  head -c 10485760 "$f"
fi`
}

// fileError 单文件失败条目（键序 = Python {"path","error"} 插入序）。
type fileError struct {
	Path  string `json:"path"`
	Error string `json:"error"`
}

// fileOK 单文件成功条目（键序 = Python {"path","size","truncated","content"}）。
type fileOK struct {
	Path      string `json:"path"`
	Size      int64  `json:"size"`
	Truncated bool   `json:"truncated"`
	Content   string `json:"content"`
}

// parseFileOut Python _parse_file_out 等价：三分支——空/无法识别 →
// {"path","error":"unexpected output"}；AIOPS_FILE_ERROR:<reason> →
// {"path","error":"<path>: <reason>"}（reason strip）；AIOPS_SIZE:<n> →
// {"path","size","truncated"(n>CAP),"content"(首行后余部)}。
// 既知差异（协议外输入）：Python int() 接受 "1_0" 下划线/Unicode 数字等，
// Go strconv.ParseInt 拒绝——stat 输出均为十进制整数，不可达。
func parseFileOut(path, out string) any {
	if out == "" {
		return fileError{Path: path, Error: "unexpected output"}
	}
	first, rest, _ := strings.Cut(out, "\n")
	if reason, ok := strings.CutPrefix(first, "AIOPS_FILE_ERROR:"); ok {
		return fileError{Path: path, Error: path + ": " + strings.TrimSpace(reason)}
	}
	if size, ok := strings.CutPrefix(first, "AIOPS_SIZE:"); ok {
		n, err := strconv.ParseInt(strings.TrimSpace(size), 10, 64)
		if err != nil {
			return fileError{Path: path, Error: "unexpected output"}
		}
		return fileOK{Path: path, Size: n, Truncated: n > readFileCap, Content: rest}
	}
	return fileError{Path: path, Error: "unexpected output"}
}

// pyStr Python str(p) 等价（非字符串路径条目的 path 键回退形态）：
// str(5)="5"、str(True)="True"、str(None)="None"。JSON 数值经 mcp-go 反序列化
// 为 float64；整值浮点 Go %v 输出 "5"、Python str(5.0) 为 "5.0"——非字符串
// 路径属协议外输入，形态钉到常见档位即可。
func pyStr(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case bool:
		if t {
			return "True"
		}
		return "False"
	case nil:
		return "None"
	default:
		return fmt.Sprintf("%v", t)
	}
}

// ---- get_system_env：17 命令与结果组装（tools.py:80-166）----

// cmdEntry 单条采集命令 (key, cmd)：Python cmds 元组列表等价物，顺序即批量序。
type cmdEntry struct {
	Key string
	Cmd string
}

// envCmds get_system_env 命令表（tools.py:91-109 逐字，17 条一次批量）。
var envCmds = []cmdEntry{
	{"os_release", `cat /etc/kylin-release 2>/dev/null || head -3 /etc/os-release 2>/dev/null`},
	{"kernel", `uname -r`},
	{"arch", `uname -m`},
	{"hostname", `hostname`},
	{"pm_detect", `command -v dnf >/dev/null 2>&1 && echo dnf; command -v yum >/dev/null 2>&1 && echo yum`},
	{"selinux_mode", `getenforce 2>/dev/null || echo disabled`},
	{"block_devices", `lsblk -o NAME,SIZE,TYPE,FSTYPE,MOUNTPOINT 2>/dev/null`},
	{"disk_usage", `df -h 2>/dev/null`},
	{"net_ifaces", `ip -o addr show 2>/dev/null`},
	{"net_routes", `ip route 2>/dev/null`},
	{"fw_backend", `systemctl is-active firewalld 2>/dev/null && echo firewalld; command -v iptables >/dev/null 2>&1 && echo iptables; command -v nft >/dev/null 2>&1 && echo nftables`},
	{"fw_state", `firewall-cmd --get-default-zone 2>/dev/null; firewall-cmd --list-all 2>/dev/null; iptables -L -n 2>/dev/null | head -30; nft list ruleset 2>/dev/null | head -30`},
	{"running_services", `systemctl list-units --type=service --state=running --no-pager --plain 2>/dev/null | head -50`},
	{"memory", `free -h 2>/dev/null`},
	{"cron_jobs", `crontab -l 2>/dev/null; echo '--- /etc/cron.d/ ---'; ls /etc/cron.d/ 2>/dev/null`},
	{"container_runtime", `command -v docker >/dev/null 2>&1 && echo docker; command -v podman >/dev/null 2>&1 && echo podman; command -v nerdctl >/dev/null 2>&1 && echo nerdctl`},
	{"containers", `command -v docker >/dev/null 2>&1 && docker ps -a --format '{{.Names}} {{.Image}} {{.Status}}' 2>/dev/null; command -v podman >/dev/null 2>&1 && podman ps -a --format '{{.Names}} {{.Image}} {{.Status}}' 2>/dev/null`},
}

// firstHit Python「逐行取首个命中值」等价（tools.py:117-136）：对输出整体
// strip 后逐行、行内 strip，行值属于 allowed 时返回该行；无命中回退 fallback。
// 既知差异（不可达）：Python splitlines 另按 \v/\f/\x1c/\x85/\u2028 等切行，
// Go 按 \n 切 + TrimSpace——行值命中集合（dnf/yum/... 等纯 token）不含这些
// 边界字符，两法对命中判定同结果。
func firstHit(raw, fallback string, allowed ...string) string {
	for _, line := range strings.Split(strings.TrimSpace(raw), "\n") {
		if s := strings.TrimSpace(line); slices.Contains(allowed, s) {
			return s
		}
	}
	return fallback
}

// envOS / envDisk / envNetwork / envServices / envContainers / systemEnv：
// 返回嵌套 struct，字段序 = Python dict 插入序（tools.py:138-166）。
type (
	envOS struct {
		Release  string `json:"release"`
		Kernel   string `json:"kernel"`
		Arch     string `json:"arch"`
		Hostname string `json:"hostname"`
	}
	envDisk struct {
		BlockDevices string `json:"block_devices"`
		Usage        string `json:"usage"`
	}
	envNetwork struct {
		Interfaces      string `json:"interfaces"`
		Routes          string `json:"routes"`
		FirewallBackend string `json:"firewall_backend"`
		FirewallState   string `json:"firewall_state"`
	}
	envServices struct {
		Running string `json:"running"`
	}
	envContainers struct {
		Runtime   string `json:"runtime"`
		Instances string `json:"instances"`
	}
	systemEnv struct {
		OS             envOS         `json:"os"`
		PackageManager string        `json:"package_manager"`
		SelinuxMode    string        `json:"selinux_mode"`
		Disk           envDisk       `json:"disk"`
		Network        envNetwork    `json:"network"`
		Services       envServices   `json:"services"`
		Memory         string        `json:"memory"`
		Cron           string        `json:"cron"`
		Containers     envContainers `json:"containers"`
	}
)

// buildEnvPayload dict(zip(keys, outs)) 后的逐键组装（tools.py:115-166）：
// first-hit 折叠三键 + 各原始输出 strip。outs 短于命令表时（协议外，批量执行
// 契约恒等长）缺键以零值参与（Python dict 缺键会 KeyError——不可达路径）。
func buildEnvPayload(d map[string]string) systemEnv {
	return systemEnv{
		OS: envOS{
			Release:  strings.TrimSpace(d["os_release"]),
			Kernel:   strings.TrimSpace(d["kernel"]),
			Arch:     strings.TrimSpace(d["arch"]),
			Hostname: strings.TrimSpace(d["hostname"]),
		},
		PackageManager: firstHit(d["pm_detect"], "unknown", "dnf", "yum"),
		SelinuxMode:    strings.TrimSpace(d["selinux_mode"]),
		Disk: envDisk{
			BlockDevices: strings.TrimSpace(d["block_devices"]),
			Usage:        strings.TrimSpace(d["disk_usage"]),
		},
		Network: envNetwork{
			Interfaces:      strings.TrimSpace(d["net_ifaces"]),
			Routes:          strings.TrimSpace(d["net_routes"]),
			FirewallBackend: firstHit(d["fw_backend"], "unknown", "firewalld", "iptables", "nftables"),
			FirewallState:   strings.TrimSpace(d["fw_state"]),
		},
		Services: envServices{Running: strings.TrimSpace(d["running_services"])},
		Memory:   strings.TrimSpace(d["memory"]),
		Cron:     strings.TrimSpace(d["cron_jobs"]),
		Containers: envContainers{
			Runtime:   firstHit(d["container_runtime"], "none", "docker", "podman", "nerdctl"),
			Instances: strings.TrimSpace(d["containers"]),
		},
	}
}

// ---- 工具注册（tools.py:80/168 docstring 逐字）----

// hostDesc host 参数描述（tools.py 各 docstring Args 行逐字）。
const hostDesc = "target hostname (localhost for local, others use SSH)"

// Register 注册 script-assistant 的两工具（注册顺序对齐 tools.register）。
func Register(r *serverkit.Registrar) {
	r.Add(mcp.NewTool("get_system_env",
		serverkit.ReadOnly(),
		mcp.WithDescription(`Collect comprehensive target-host facts for script generation in a single SSH round-trip (or local subprocess batch). Read-only.
Covers: OS release, kernel, arch, hostname, package manager (dnf/yum), SELinux mode,
disk layout (lsblk) + usage (df), network interfaces + routes, firewall backend + current rules,
running services, memory, cron jobs, container runtime + instances.
Args: host - target hostname (localhost for local, others use SSH)`),
		mcp.WithString("host", mcp.Required(), mcp.Description(hostDesc)),
	), systemEnvHandler())

	r.Add(mcp.NewTool("read_files",
		serverkit.ReadOnly(),
		mcp.WithDescription(`Read text content of multiple files on the target host in one SSH round-trip.
Each path is read independently; a missing/unreadable file yields a per-file
{"error": ...} entry, others still succeed. host uses the same local-subprocess/SSH
dispatch as get_system_env. Files are capped to 10MB each (truncated=true if larger).
Args:
  host - target hostname (localhost for local, others use SSH)
  paths - list of file paths to read on the target host`),
		mcp.WithString("host", mcp.Required(), mcp.Description(hostDesc)),
		mcp.WithArray("paths", mcp.Required(),
			mcp.Description("list of file paths to read on the target host")),
	), readFilesHandler())
}

// systemEnvHandler get_system_env：check_host → 17 命令一次批量 → 逐键 strip +
// first-hit 折叠（tools.py:82-166）。
func systemEnvHandler() server.ToolHandlerFunc {
	return func(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		host, err := req.RequireString("host")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		if cerr := sshx.CheckHost(host); cerr != nil {
			return mcp.NewToolResultText(errText(cerr.Error())), nil
		}
		cmds := make([]string, len(envCmds))
		for i, e := range envCmds {
			cmds[i] = e.Cmd
		}
		outs, err := execBatchFn(host, cmds)
		if err != nil {
			return mcp.NewToolResultText(errText(err.Error())), nil
		}
		d := make(map[string]string, len(envCmds))
		for i := 0; i < min(len(envCmds), len(outs)); i++ {
			d[envCmds[i].Key] = outs[i]
		}
		return mcp.NewToolResultText(marshalStr(buildEnvPayload(d))), nil
	}
}

// filesPayload read_files 返回形态：{"files": [...]}（键序 = Python dict 序）。
type filesPayload struct {
	Files []any `json:"files"`
}

// readFilesHandler read_files：check_host → paths 形状校验 → 逐路径校验（非法
// 路径 per-file error，合法路径入批）→ 一次批量执行 → 逐条解析（tools.py:168-200）。
func readFilesHandler() server.ToolHandlerFunc {
	return func(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		host, err := req.RequireString("host")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		if cerr := sshx.CheckHost(host); cerr != nil {
			return mcp.NewToolResultText(errText(cerr.Error())), nil
		}
		// Python `if not paths or not isinstance(paths, list)`：缺失/空/非列表
		// 统一回 {"error": "paths 为空"}（任务钉点；FastMCP 类型违约形态不钉）。
		raw := req.GetArguments()["paths"]
		paths, ok := raw.([]any)
		if !ok || len(paths) == 0 {
			return mcp.NewToolResultText(errText("paths 为空")), nil
		}
		cmds := make([]string, 0, len(paths))
		idxMap := make([]int, 0, len(paths))
		results := make([]any, len(paths))
		// stripped 暂存各合法路径的 strip 后形态（命令引用与解析 path 键共用；
		// validateReadPath 放行即保证 entries 为非空字符串）。
		stripped := make(map[int]string, len(paths))
		for i, p := range paths {
			if reason := validateReadPath(p); reason != "" {
				results[i] = fileError{Path: pyStr(p), Error: reason}
				continue
			}
			// Python shlex.quote(p.strip())：引用 strip 后的路径。
			sp := strings.TrimSpace(p.(string))
			stripped[i] = sp
			cmds = append(cmds, readFileCmd(shellQuote(sp)))
			idxMap = append(idxMap, i)
		}
		if len(cmds) > 0 {
			outs, err := execBatchFn(host, cmds)
			if err != nil {
				return mcp.NewToolResultText(errText(err.Error())), nil
			}
			for j, i := range idxMap {
				out := ""
				if j < len(outs) {
					out = outs[j]
				}
				results[i] = parseFileOut(stripped[i], out)
			}
		}
		// Python [r for r in results if r is not None]：批量契约恒等长下均非
		// None，过滤为兜底同构。
		files := make([]any, 0, len(results))
		for _, r := range results {
			if r != nil {
				files = append(files, r)
			}
		}
		return mcp.NewToolResultText(marshalStr(filesPayload{Files: files})), nil
	}
}
