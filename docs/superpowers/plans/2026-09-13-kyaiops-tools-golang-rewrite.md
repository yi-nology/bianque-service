# kyaiops-tools Go 重构实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 把 kyaiops-tools 的 5 个在用 Python MCP server 重写为一个静态 Go 二进制 `kyaiops-tools`（子命令选 server），线缆契约 100% 兼容，并新增 manifest/selfcheck/version 增量子命令。

**Architecture:** 单 module `kyaiops-tools`；`cmd/kyaiops-tools` 子命令分发；`internal/serverkit` 用 mark3labs/mcp-go v0.43.0 承接 stdio JSON-RPC；`internal/sshx` 统一 SSH 层（x/crypto/ssh，ask-ops 语义为准）；每 server 一个工具包（askops/terminalx/securityx/scriptx/kbx）；Python 实现保留共存用于平行对拍。

**Tech Stack:** Go 1.26（工具链 go1.27）、mark3labs/mcp-go v0.43.0、golang.org/x/crypto/ssh、gopkg.in/yaml.v3、标准库 testing。

**规格文件:** `bianque/docs/superpowers/specs/2026-09-13-kyaiops-tools-golang-rewrite-design.md`（commit 5d37269）

## Global Constraints

以下约束对每个任务隐式生效，值与规格 §3 逐字一致：

- **仓库**：代码写在 `/Users/zhangyi/my_project/lacus/kyaiops-tools`（新 go 树与 Python 共存；Python 目录不改动）；M6/M7 的 bianque 侧改动写在 `/Users/zhangyi/my_project/bianque`。提交均在 kyaiops-tools 仓 `develop/next` 分支（M6/M7 在 bianque 仓 master）。
- **模块与构建**：`module kyaiops-tools`；go directive `go 1.26.0`；所有构建 `CGO_ENABLED=0`；交叉矩阵 darwin/arm64、linux/amd64、linux/arm64。
- **stdout 纯净**：stdout 只允许 MCP JSON-RPC 字节流；一切日志写 stderr，格式照抄 Python `"2006-01-02 15:04:05,000 INFO kyaiops: msg"`（Go: `2006-01-02 15:04:05.000`）；logger 名 `kyaiops`（securityx 用 `security-mcp`）。
- **工具注册**：33 个工具名、参数名、参数类型、默认值逐字保留；`mcp.Required()` 只加给 Python 无默认值的参数。**唯一允许的偏差**：整型参数 schema 用 `WithNumber`（mcp-go v0.43 无 integer），`description` 里注明 integer。
- **工具描述**：docstring 首行原文逐字搬运（各任务表已给出），不得改写。
- **JSON 出参**：经 `result.Marshal`（`SetEscapeHTML(false)`）序列化；顶层键序 = Python `json.dumps` 的插入序（success/data/error 见 envelope 定义）；`ensure_ascii=False` 语义 = 原样 UTF-8 中文；整数字段用 Go int 类型（`exit_code` 不得输出 `0.0` 形态）。
- **信封**（terminalx 定义；`suggestion` 缺省为空串时 Python 输出 `""`，Go 用 omitempty 会丢键 → **suggestion 必须始终输出**）：
  - `_ok`: `{"success":true,"data":{...}}`
  - `_err`: `{"success":false,"error":{"code":"...","message":"...","suggestion":"..."}}`
  - `_confirm`: `{"success":false,"data":{"status":"confirmation_required","token":"...","risk":"...","description":"..."}}`
  - securityx 用自己的信封：`_ok`: `{"success":true,"message":"...","data":{...}}`；`_error`: `{"success":false,"message":"...","error":"..."}`；`_fail`: `{"success":false,"message":"...","data":{}}`
- **错误码集合**（terminalx）：`BLACKLISTED, INVALID_TOKEN, HOST_UNREACHABLE, SSH_ERROR, SESSION_NOT_FOUND, INVALID_PARAMS, NOT_SUPPORTED, SUDO_PASSWORD_REQUIRED, EXECUTION_TIMEOUT, SESSION_EXPIRED, AUTH_FAILED, BACKUP_FAILED`。
- **安全门常量**：黑名单与 HIGH_RISK 正则、MEDIUM/HIGH/LOW action 集合、`TOKEN_TTL=300s`、令牌一次性（pop 语义）、`secrets.token_hex(16)` → Go `crypto/rand` 32 hex 字符。
- **限量常量**：`READ_FILE_CAP=10*1024*1024`（scriptx）；`_MAX_READABLE_FILE_SIZE=100MB`、`PROBE 缓存 TTL=10s`、`DEFAULT_TIMEOUT=20s`（securityx）；`session_ttl=1800s`、`ssh_timeout=30`、`KYAIOPS_PROBE_TIMEOUT 默认 5.0`；`lines 钳位 1..5000`（collect_security_logs）、`tail_file lines 1..1000`、`collect_process_info top_n 1..500`、`retrieve top_k 1..20`；KB content 截断 1500 字符；`fetch_n = keyword!=nil ? n*5 : n`。
- **环境变量契约**（进程启动时读取一次，除 `BQ_SSH_CONFIG_DIR`/`BQ_SSH_PASSWORDS_DIR` 每次调用重读）：`KYAIOPS_SSH_KEY_PATH`(默认 ~/.ssh/id_rsa)、`KYAIOPS_SSH_USER`、`KYAIOPS_SSH_PASSPHRASE`、`KYAIOPS_SSH_KNOWN_HOSTS`(默认 ~/.ssh/known_hosts)、`KYAIOPS_SSH_STRICT_HOST_KEY`(1/true/yes→strict)、`KYAIOPS_SSH_TIMEOUT`|`SSH_TIMEOUT`(30)、`SESSION_TTL`(1800)、`LOG_LEVEL`(INFO)、`KYAIOPS_PROBE_TIMEOUT`(5.0)、`BQ_SSH_CONFIG_DIR`、`BQ_SSH_PASSWORDS_DIR`、`KB_API_KEY`、`KB_BASE_URL`(默认 http://43.138.82.5:80)。
- **TDD**：每任务先写失败测试再实现；测试用标准库（不引 testify）。
- **提交**：每任务一提交，conventional commits（`feat(askops): ...`）。不 `git add -A`，按路径 add。

## 移植方法论（所有工具移植任务共用）

1. 打开任务表标注的 Python 源码 `文件:行号`，逐行核对命令表、解析逻辑、错误串（错误串**逐字节复制**，含中文标点）。
2. 在工具包内写**失败**的 golden 测试（真实 fixture → 断言 JSON 输出，`result.Marshal` 后与期望串比对，或解析后按键集合+错误码断言）。
3. 实现最小 Go 代码使测试通过；命令字符串从 Python 源码复制，不改写。
4. `go test ./...` 全绿后按路径 add 提交。
5. 同名行为的 Python/Go 分歧（盘点确认的：SA 与 AO 的 ssh_exec_batch 语义差异、terminal 与 security 的执行语义差异）**以 Global Constraints 的统一 sshx 语义为准**，除非分歧是工具级可见的（如 read_files 的随机定界符必须保留）。

---

## M1 脚手架与共享层

### Task 1: 模块初始化 + 子命令骨架 + version

**Files:**
- Create: `go.mod`, `cmd/kyaiops-tools/main.go`

**Interfaces:**
- Produces: `kyaiops-tools <subcommand>`，子命令注册表 `map[string]func(args []string) error`；`kyaiops-tools version` 输出 `kyaiops-tools <ver> (<commit>)`。

- [ ] **Step 1: 初始化模块**

```bash
cd /Users/zhangyi/my_project/lacus/kyaiops-tools
go mod init kyaiops-tools && go mod edit -go=1.26.0
go get github.com/mark3labs/mcp-go@v0.43.0 golang.org/x/crypto@v0.56.0 gopkg.in/yaml.v3@v3.0.1
```

- [ ] **Step 2: 写 main.go（子命令分发 + version）**

```go
package main

import (
	"fmt"
	"os"
	"runtime/debug"
)

var servers = map[string]func(args []string) error{} // M1 Task4 起填充：ask-ops 等
var extras = map[string]func(args []string) error{
	"version": runVersion,
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: kyaiops-tools <server|manifest|selfcheck|version> [flags]")
		os.Exit(2)
	}
	name, args := os.Args[1], os.Args[2:]
	fn, ok := servers[name]
	if !ok {
		fn, ok = extras[name]
	}
	if !ok {
		fmt.Fprintf(os.Stderr, "kyaiops-tools: unknown subcommand %q\n", name)
		os.Exit(2)
	}
	if err := fn(args); err != nil {
		fmt.Fprintln(os.Stderr, "kyaiops-tools:", err)
		os.Exit(1)
	}
}

func runVersion(_ []string) error {
	ver, commit := "dev", "none"
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, s := range bi.Settings {
			if s.Key == "vcs.revision" && len(s.Value) >= 12 {
				commit = s.Value[:12]
			}
		}
	}
	fmt.Printf("kyaiops-tools %s (%s)\n", ver, commit)
	return nil
}
```

- [ ] **Step 3: 构建与冒烟**

Run: `go build ./... && go run ./cmd/kyaiops-tools version`
Expected: 输出 `kyaiops-tools dev (...)`，退出码 0

- [ ] **Step 4: Commit**

```bash
git add go.mod go.sum cmd/ && git commit -m "feat(go): 模块初始化与子命令骨架"
```

### Task 2: internal/result 三信封

**Files:**
- Create: `internal/result/result.go`, `internal/result/result_test.go`

**Interfaces:**
- Produces: `result.OK(data any) string`、`result.Err(code, message, suggestion string) string`、`result.ConfirmationRequired(token, risk, description string) string`、`result.Marshal(v any) string`、错误码常量 `result.CodeBlacklisted` 等（下表全部 12 码）。

- [ ] **Step 1: 写失败测试（逐字节 golden）**

```go
package result

import "testing"

func TestOKGolden(t *testing.T) {
	got := OK(map[string]any{"exit_code": 0})
	want := `{"success":true,"data":{"exit_code":0}}`
	if got != want {
		t.Fatalf("got %s want %s", got, want)
	}
}

func TestErrGolden(t *testing.T) {
	got := Err(CodeBlacklisted, "命令被安全策略禁止: rm -rf /", "该命令不可执行，请使用替代方案")
	want := `{"success":false,"error":{"code":"BLACKLISTED","message":"命令被安全策略禁止: rm -rf /","suggestion":"该命令不可执行，请使用替代方案"}}`
	if got != want {
		t.Fatalf("got %s want %s", got, want)
	}
}

func TestErrEmptySuggestionKept(t *testing.T) {
	got := Err(CodeInvalidParams, "x", "")
	if !contains(got, `"suggestion":""`) { // Python 恒输出该键
		t.Fatalf("suggestion key dropped: %s", got)
	}
}

func TestConfirmationRequiredGolden(t *testing.T) {
	got := ConfirmationRequired("abcd", "high", "执行命令: kill 1")
	want := `{"success":false,"data":{"status":"confirmation_required","token":"abcd","risk":"high","description":"执行命令: kill 1"}}`
	if got != want {
		t.Fatalf("got %s want %s", got, want)
	}
}

func TestMarshalNoHTMLEscape(t *testing.T) {
	if s := Marshal(map[string]any{"h": "<b>&</b>"}); contains(s, `\u003c`) {
		t.Fatalf("HTML escape leaked: %s", s)
	}
}

func contains(s, sub string) bool { return len(s) >= len(sub) && stringsContains(s, sub) }
```

（`stringsContains` 用 `strings.Contains` 直接替换，勿留 helper 脚手架。）

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/result/`
Expected: FAIL（包不存在）

- [ ] **Step 3: 实现**

```go
package result

import (
	"bytes"
	"encoding/json"
	"strings"
)

// 信封结构与 Python _ok/_err/_confirmation_required 逐字段对齐（key 序即 struct 字段序）。
type errBody struct {
	Code       string `json:"code"`
	Message    string `json:"message"`
	Suggestion string `json:"suggestion"`
}
type ErrEnvelope struct {
	Success bool    `json:"success"`
	Error   errBody `json:"error"`
}
type confirmData struct {
	Status      string `json:"status"`
	Token       string `json:"token"`
	Risk        string `json:"risk"`
	Description string `json:"description"`
}
type ConfirmEnvelope struct {
	Success bool       `json:"success"`
	Data    confirmData `json:"data"`
}
type OKEnvelope struct {
	Success bool `json:"success"`
	Data    any  `json:"data"`
}

// Marshal 与 Python json.dumps(..., ensure_ascii=False) 对齐：不转义 HTML、原样 UTF-8。
func Marshal(v any) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return strings.TrimSuffix(b.String(), "\n")
}

func OK(data any) string          { return Marshal(OKEnvelope{true, data}) }
func Err(code, msg, sug string) string {
	return Marshal(ErrEnvelope{false, errBody{code, msg, sug}})
}
func ConfirmationRequired(token, risk, desc string) string {
	return Marshal(ConfirmEnvelope{false, confirmData{"confirmation_required", token, risk, desc}})
}

// terminal-assistant 错误码全集（Global Constraints）。
const (
	CodeBlacklisted         = "BLACKLISTED"
	CodeInvalidToken        = "INVALID_TOKEN"
	CodeHostUnreachable     = "HOST_UNREACHABLE"
	CodeSSHError            = "SSH_ERROR"
	CodeSessionNotFound     = "SESSION_NOT_FOUND"
	CodeInvalidParams       = "INVALID_PARAMS"
	CodeNotSupported        = "NOT_SUPPORTED"
	CodeSudoPassword        = "SUDO_PASSWORD_REQUIRED"
	CodeExecutionTimeout    = "EXECUTION_TIMEOUT"
	CodeSessionExpired      = "SESSION_EXPIRED"
	CodeAuthFailed          = "AUTH_FAILED"
	CodeBackupFailed        = "BACKUP_FAILED"
)
```

注意：`OK(map[string]any{...})` 的 data 若用 map，Go 会按键字典序输出——工具实现里 data 一律用具名 struct 固定键序（与 Python 插入序对齐；对拍脚本做 `jq -S` 归一时顺序不敏感，但 golden 测试要求 struct）。

- [ ] **Step 4: 跑测试通过** → `go test ./internal/result/` Expected: PASS

- [ ] **Step 5: Commit** → `git add internal/result/ && git commit -m "feat(result): 三信封与错误码常量"`

### Task 3: internal/platform（os-release/包族/系统类型）

**Files:**
- Create: `internal/platform/platform.go`, `internal/platform/platform_test.go`

**Interfaces:**
- Produces: `type Profile struct{ DistroID, IDLike, PrettyName, Version, Variant, Family string }`（JSON 键 = `distro_id,id_like,pretty_name,version,variant,family`）；`ParseOSRelease(text string) *Profile`（解析不出任何字段返回 nil）；`DetectSystemType(osVersion string) string`（server/服务器→"server"、desktop/桌面→"desktop"、否则 "unknown"）。

**移植真相源:** `ask-ops/tools.py:20-57`（`_RPM_IDS`/`_DEBIAN_IDS`/`_FAMILY_LIKE_HINTS`/`_parse_platform`）、`ask-ops/common.py:376-382`（`_detect_system_type`）。

- [ ] **Step 1: 失败测试**——fixtures 覆盖：Kylin（`ID=Kylin` 大写归一小写 + `ID_LIKE="rhel fedora centos"` 剥引号 → family=rpm）、Ubuntu（family=debian）、未知 ID+`ID_LIKE=debian`→debian、空输入→nil、注释行/无等号行跳过、`_detect_system_type` 三分支。

- [ ] **Step 2-4:** 确认失败 → 实现（字段集 `ID/ID_LIKE/PRETTY_NAME/VERSION_ID/VARIANT`，strip 引号单双皆可，family 判定顺序：DEBIAN_IDS → ID_LIKE 含 debian → RPM_IDS → ID_LIKE 含 hints → unknown）→ PASS

- [ ] **Step 5: Commit** → `feat(platform): os-release 解析与包族判定`

### Task 4: internal/serverkit（stdio 装配）+ server 子命令接线

**Files:**
- Create: `internal/serverkit/serverkit.go`, `internal/serverkit/serverkit_test.go`
- Modify: `cmd/kyaiops-tools/main.go`

**Interfaces:**
- Produces:
  - `type Tool struct{ Name, Desc string; Schema *mcp.Tool }`（Schema 用 `mcp.NewTool` 构建）
  - `type Registrar struct{...}`；`func (r *Registrar) Add(t mcp.Tool, h server.ToolHandlerFunc)`
  - `func Run(serverName, apiVersion string, register func(*Registrar)) error`——构建 `server.NewMCPServer(serverName, apiVersion)`、逐个 `AddTool`、`server.NewStdioServer(...).Listen(ctx, os.Stdin, os.Stdout)`、SIGINT/SIGTERM 优雅退出、stderr 日志初始化（`log.New(os.Stderr, "", ...)`，前缀格式对齐 Python）。
  - server 子命令填充：`servers["ask-ops"] = func(a []string) error { serverkit.Run("ask-ops", "0.1.0", askops.Register); ... }`（M2 起逐个接入；M1 先接 `knowledge-base` 空注册验证链路或全部 `return errors.New("not ported yet")`）。

**关键 API（mcp-go v0.43.0 已核对）：** `server.NewMCPServer(name, version, opts...)`、`(*MCPServer).AddTool(mcp.Tool, server.ToolHandlerFunc)`、`server.NewStdioServer(*MCPServer)`、`(*StdioServer).Listen(ctx, io.Reader, io.Writer)`、`mcp.NewTool(name, opts...)`、`mcp.WithDescription`、`mcp.WithString/WithNumber/WithBoolean(name, mcp.Required()?, mcp.Description(...))`、handler `func(ctx, mcp.CallToolRequest) (*mcp.CallToolResult, error)`、`req.GetString(k, def)/GetInt(k, def)/GetArguments()`、`mcp.NewToolResultText(s)`。

- [ ] **Step 1: 失败测试**——用 `server.NewMCPServer` 同款内存路径：register 两个假工具后，通过 `mcp-go` 的 `server.HandleMessage(ctx, []byte(initialize JSON))` 与 `tools/list` 请求断言：serverInfo.name/version 正确、工具数、`inputSchema.properties.host.type=="string"`、required 数组正确、描述原文。
- [ ] **Step 2-4:** 失败 → 实现 Run/Registrar（Listen 用注入接口便于测试：`type listener interface{ Listen(ctx, io.Reader, io.Writer) error }`，测试只打 Registrar/组装层）→ PASS
- [ ] **Step 5: 手工冒烟**——`go run ./cmd/kyaiops-tools ask-ops < tools/list-sample.jsonl`（本地写一份 initialize+tools/list 的 JSONL 输入）观察 stdout JSON-RPC 响应 + `serverkit_test.go` 全绿。
- [ ] **Step 6: Commit** → `feat(serverkit): mcp-go stdio 装配与子命令接线`

### Task 5: manifest / selfcheck 子命令

**Files:**
- Create: `internal/manifest/manifest.go`, `internal/manifest/manifest_test.go`, `internal/selfcheck/selfcheck.go`
- Modify: `cmd/kyaiops-tools/main.go`

**Interfaces:**
- Produces:
  - `manifest.Emit(server string) error`：stdout 输出 YAML，结构对齐 agentkit `pack.ToolManifest`（`name`/`version`/`description`/`tools: [{name, desc}]`，见 `agentkit/pack/pack.go:27-34`）。version = 各 server `_API_VERSION`（ask-ops/script-assistant `0.1.0`，terminal/security/kb 见 Task 表），description = Python pyproject description。工具清单与描述 = Go 注册表单源（与 serverkit 共用同一张注册表，防漂移）。
  - `selfcheck.Run(server string) error`：stdout 输出 JSON `{"server":..., "tools": N, "checks": [{"name","ok","detail"}]}`，任一 check 失败 exit 1。checks：tools 注册数>0；`BQ_SSH_CONFIG_DIR`（若设）目录可读；kb server 额外报 `kb_api_key_set`；sshx 自检 loopback probe 成功。

- [ ] **Step 1: 失败测试**——`Emit("ask-ops")` 输出 YAML unmarshal 后断言 `name=="ask-ops"`、`tools` 含 9 项且 `get_performance_snapshot` 在列、`desc` 非空；selfcheck 对假注册表输出 JSON 且 exit 0。
- [ ] **Step 2-4:** 失败 → 实现（yaml.v3 Marshal；注册表由 serverkit 暴露 `func Tools(server string) []ToolMeta`）→ PASS
- [ ] **Step 5: Commit** → `feat(manifest): 治理清单与自检子命令`

---

## M2 sshx + ask-ops + 平行对拍

### Task 6: internal/sshx — 主机判定与校验

**Files:**
- Create: `internal/sshx/hostinfo.go`, `internal/sshx/hostinfo_test.go`

**Interfaces:**
- Produces: `IsLocal(host string) bool`、`ValidateHost(host string) (string, error)`（err=nil 通过，否则错误串）、`ProbeTCP(host string, port int, timeout float64) error`、`CheckHost(host string) error`、`SelfAliases() []string`、`ProbeTimeout()`（env 默认 5.0）。

**移植真相源:** `ask-ops/common.py:31-59`（`_self_aliases`/`is_local`）、`:62-91`（`validate_host`，含 ssh_config 别名回退——本任务先留 `configFor(h)` 钩子，Task 7 填充）、`:99-139`（`probe_host` TCP 分支）。

行为钉点：空→`"host 为空"`；`0.0.0.0/255.255.255.255/链路本地`→`"host %s 为保留/广播/链路本地地址"`；IP 解析失败→getaddrinfo→失败回退 ssh_config hostname 再解析→仍败 `"host %s 无法解析且无 ssh_config 别名"`；**不做** getaddrinfo(hostname) 推断本机名（Kylin 127.0.1.1 坑）；IsLocal 覆盖 127/8 与 ::1 全展开形态、大小写归一。

- [ ] **Step 1: 失败测试**——表驱动：`127.0.0.1`/`127.7.8.9`/`::1`/`::ffff:127.0.0.1`/`LOCALHOST`/`0.0.0.0`/`169.254.1.1`/空串/`999.1.1.1`；错误串逐字节断言。
- [ ] **Step 2-4:** 失败 → 实现 → PASS
- [ ] **Step 5: Commit** → `feat(sshx): 主机判定与校验（ask-ops 语义）`

### Task 7: internal/sshx — ssh_config 目录与密码文件

**Files:**
- Create: `internal/sshx/config.go`, `internal/sshx/config_test.go`

**Interfaces:**
- Produces:
  - `type HostCfg struct{ Hostname, User, KeyFile, ProxyJump string; Port int }`
  - `ConfigFor(host string) HostCfg`——**每次调用重读**：`BQ_SSH_CONFIG_DIR` 设非空→`sorted(glob("*.conf"))` 依次解析合并，优先于 `~/.ssh/config`（仅当 sources 为空才回退）。
  - `PasswordFor(host string) (string, bool)`——`BQ_SSH_PASSWORDS_DIR/<host>`，host 含 `/`、`\`、`..` 直接返回 false（防穿越）；读失败降级 false。
- 支持键（paramiko SSHConfig 子集，盘点确认实际用到的）：`Host`（精确 + `*` 通配，多模式空格分隔）、`HostName`、`User`、`Port`、`IdentityFile`（取第一个）、`ProxyJump`。**明确不支持**（文档注明）：Match/Include/ProxyCommand——命中仅含 ProxyCommand 的条目时忽略之。
- 解析规则：`Key=Value` 与 `Key Value` 两种形态；`#` 注释；大小写不敏感键名；同键后者覆盖前者（paramiko 语义为 `lookups` 按序填充，多文件顺序合并即得同效）。

- [ ] **Step 1: 失败测试**——tempdir fixture：多文件合并优先级、通配 `Host 10.*`、别名+端口覆盖（容器 2222→22 场景）、密码文件穿越拒绝（`../etc`）、`BQ_SSH_CONFIG_DIR` 为空回退 `~/.ssh/config`（注入 HOME=tempdir 测）。
- [ ] **Step 2-4:** 失败 → 实现 → PASS
- [ ] **Step 5: Commit** → `feat(sshx): ssh_config 目录化与凭证密码文件`

### Task 8: internal/sshx — 本地批量执行

**Files:**
- Create: `internal/sshx/execlocal.go`, `internal/sshx/execlocal_test.go`

**Interfaces:**
- Produces: `BatchLocal(host string, cmds []string, timeout int) []string`——语义钉点（AO `common.py:263-286`）：空 cmds→nil；剩余时间预算 `min(timeout, max(remaining,1))`/条、总预算 `min(timeout*len, 60)`；rc!=0 且 stdout 空且 stderr 非空→`"[exit=%d] %s"`（stderr 截 300 字节）；超时/异常→append `""`。

- [ ] **Step 1: 失败测试**——`echo ok`→`ok`；`false` 命令（rc=1 stderr 空）→stdout 原样；`sh -c 'echo e >&2; exit 3'`→`[exit=3] e`；预算封顶用 2 条 sleep 命令 + timeout=1 验证不超 60s 框架（快速用例不真 sleep 60）。
- [ ] **Step 2-4:** 失败 → 实现 → PASS
- [ ] **Step 5: Commit** → `feat(sshx): 本地批量执行`

### Task 9: internal/sshx — SSH 拨号（密钥/密码/跳板/known_hosts）与远程批量

**Files:**
- Create: `internal/sshx/dial.go`, `internal/sshx/batch.go`, `internal/sshx/dial_test.go`, `internal/sshx/batch_test.go`

**Interfaces:**
- Produces:
  - `type Conn struct{...}`；`Dial(host string, timeout int) (*Conn, error)`：ConfigFor 解析 → 认证链 `publickey(密钥文件存在才加, passphrase) → password(PasswordFor)` → 跳板（ProxyJump 非空：先 Dial 跳板，`client.OpenChannel("direct-tcpip", ssh.NewForwardAddr(hostname, port))`，其上 `ssh.NewClientConn`）；known_hosts：`knownhosts.New` 已知 key 变更必拒，未知 host：strict→拒，否则 append 文件（0600）后放行（paramiko AutoAdd 语义）；拨号硬超时 `min(timeout+5, 30)`s（AO 防冻结语义，全 server 统一）。超时/失败错误串：`"SSH connect to %s 超时/失败（>%ds）: %v"`。
  - `(*Conn).Batch(cmds []string, timeout int, delimiter string) ([]string, error)`：单 exec channel 执行 `strings.Join(每条 "cmd\necho DELIM", "\n")`；delimiter 参数化（AO 固定 `__KYAIOPS_BATCH_DELIM__`，scriptx 传随机值）；结果 split 后段数 >len+1→`SSHError: delimiter collision`（错误串 `"SSH batch to %s failed: ..."` 形态），不足补 `""`，每段 `strings.TrimLeft("\n")`；stdout/stderr `utf-8 替换解码`。
  - `Close()`。

- [ ] **Step 1: 失败测试（纯逻辑部分）**——delimiter 组装/split/碰撞检测/补空/TrimLeft 全部抽出为纯函数 `buildBatchScript`/`splitBatchOut` 先测。
- [ ] **Step 2-4:** 失败 → 实现 → PASS；集成测试（真 sshd）标注 `//go:build ssh_integration` 且需 `KYAIOPS_SSH_TEST_HOST` 环境变量，默认不跑。
- [ ] **Step 5: 实弹（本机可用时）**——对 ubuntu-lab 容器（`ssh -p 2223`，见 bianque 记忆）跑 Batch 取 `uname -a`。
- [ ] **Step 6: Commit** → `feat(sshx): 拨号/认证链/跳板 direct-tcpip/远程批量`

### Task 10: 平行对拍 harness

**Files:**
- Create: `scripts/parity/parity.py`, `scripts/parity/run.sh`

**Interfaces:**
- Produces: `run.sh <server> [--call tool,json_args]...`——同时以 stdio 拉起 Python（`<dir>/.venv/bin/python server.py`）与 Go（`go run ./cmd/kyaiops-tools <server>`），各发 `initialize`/`tools/list` + 抽样 `tools/call`，输出归一（`jq -S`）后 diff；tools/list 只 diff 工具名集合与 required 数组（schema integer/number 偏差已知白名单）；tools/call 输出 diff `content[0].text` 的 `jq -S` 归一形态。

- [ ] **Step 1: 写 parity.py**（python3 标准库 subprocess+json；JSON-RPC 2.0 逐行帧）+ run.sh。
- [ ] **Step 2: 跑 ask-ops 对拍**（本机可执行工具：`probe_host`、`get_performance_snapshot`、`get_processes`、`get_listening_ports`、`get_logs`）——Expected: names 集合相等；call 输出归一后 diff 为空（时间敏感字段允许 jq 过滤白名单，如 loadavg 数值）。
- [ ] **Step 3: 把对拍结论写进 `scripts/parity/NOTES.md`**（发现的差异与豁免清单）。
- [ ] **Step 4: Commit** → `test(parity): Python↔Go 平行对拍 harness`

### Task 11: askops — inventory 四工具（hardware/system/network/security）

**Files:**
- Create: `internal/askops/commands.go`, `internal/askops/inventory.go`, `internal/askops/inventory_test.go`, `internal/askops/askops.go`（Register 入口）

**Interfaces:**
- Consumes: sshx（Task 6-8）、platform（Task 3）、serverkit（Task 4）。
- Produces: `Register(r *serverkit.Registrar, s *sshx.Stack)`——9 个工具注册；`runSelected(host, table map[string][]string, sections map[string][]string, section string) (map[string]string, error)` 共用执行模式（AO `tools.py:70-94`）。

契约钉点（真相源 `ask-ops/tools.py:112-178` 命令表逐字复制）：

| 工具 | 参数 | section 合法值 | 返回键 |
|---|---|---|---|
| get_hardware_inventory | host; section="all" | cpu/memory/disk/network/usb/virt/all | cpu, memory, disk, lvm, network_adapters, virtualization, (usb_devices 仅 usb) |
| get_system_inventory | host; section="all" | os/services/packages/kernel/config/disk/activation/all | os_version...root_sudo（19 键）+ system_type + platform（ParseOSRelease 非 nil 才有） |
| get_network_inventory | host | — | firewall |
| get_security_inventory | host; section="all" | mode/audit/auth/crypto/thirdparty/all | security_switch...third_party_security |

错误形态：`{"error": "..."}`（**非** terminal 三信封——裸 dict 键 `error`，`result.Marshal` 输出）；错误串逐字节：`invalid section %q; valid: %v or 'all'`（map 键排序后格式化）、`no commands matched`、check_host/SSHError 透传。

- [ ] **Step 1: 失败测试**——`runSelected` 表驱动（假 executor 注入）：section 选择、非法 section 错误串、`{"error":...}` 形态；get_system_inventory 的 system_type/platform 派生键。
- [ ] **Step 2-4:** 失败 → 实现（命令表从 Python 复制）→ PASS
- [ ] **Step 5: 对拍**——`run.sh ask-ops --call get_hardware_inventory,{"host":"localhost"} --call get_system_inventory,{"host":"localhost"}` diff 为空。
- [ ] **Step 6: Commit** → `feat(askops): inventory 四工具`

### Task 12: askops — perf/logs/processes/ports/probe

**Files:**
- Create: `internal/askops/observe.go`, `internal/askops/observe_test.go`
- Modify: `internal/askops/askops.go`

契约钉点（真相源 `ask-ops/tools.py:187-198, 279-380`）：

| 工具 | 参数 | 返回键 | 关键校验 |
|---|---|---|---|
| get_performance_snapshot | host; section="all" | loadavg, mem_summary, top_cpu_procs, top_mem_procs, io_stat | section: load/mem/cpu/io/all |
| get_logs | host; service=""; level="err"; since="1 hour ago" | journal_errors, dmesg_errors, (unit_journal) | level ∈ 8 级集合；service 正则 `^[a-zA-Z0-9.@_-]+$`，拒绝串 `invalid service name (rejected to prevent injection): %q`；since 经 shell quote |
| get_processes | host; sort="cpu"; filter="" | process_list, procs_by_user | sort 映射 cpu→-%cpu 等，非法 `invalid sort %q; valid: %v`；filter 非空插 `\| grep -F -i {quote}` |
| get_listening_ports | host | tcp_listening, udp_listening | `ss -tlnp \|\| netstat -tlnp \|\| echo 'no ss/netstat'` 及 -ulnp |
| probe_host | host | local, reachable, (host), (reason) | **不抛 error**；空 host→`{"local":false,"reachable":false,"reason":"host 为空"}`；本机→`{"local":true,"reachable":true,"host":h}` |

- [ ] **Step 1: 失败测试**——get_logs level/service 校验串逐字节；get_processes sort 映射与错误；probe_host 四分支（mock probe）。
- [ ] **Step 2-4:** 失败 → 实现 → PASS
- [ ] **Step 5: 对拍 + 实弹**——`run.sh ask-ops` 五工具对拍；对 ubuntu-lab 真实执行 get_performance_snapshot。
- [ ] **Step 6: Commit** → `feat(askops): 性能/日志/进程/端口/探测五工具`（至此 ask-ops 9 工具齐）

---

## M3 terminalx（契约最敏感）

### Task 13: internal/terminalx/safety

**Files:**
- Create: `internal/terminalx/safety.go`, `internal/terminalx/safety_test.go`

**Interfaces:**
- Produces: `CheckBlacklist(cmd string) bool`；`AssessRisk(tool, action, command string) Risk`（"low"/"medium"/"high"）；`type Tokens struct{...}`；`(*Tokens).Create(tool, action *string, host, description string) string`；`(*Tokens).Validate(token, tool string, action *string, host string) bool`（**pop 一次性**）；`Now func() time.Time` 可注入测 TTL。

正则原文（Go `regexp.MustCompile`，RE2 兼容已核对）：黑名单 `rm\s+-rf\s+/\s*$`、`rm\s+-rf\s+/\*`、`mkfs`、`dd\s+if=/dev/zero\s+of=/dev/`、`:\(\)\s*\{\s*:\|:&\s*\}\s*;?\s*:`、`>\s*/dev/sd[a-z]`；HIGH_RISK `kill\s+-?\d*\s*\d+`、`rm\s+-rf\s+`、`systemctl\s+stop\s+`、`service\s+\w+\s+stop`（全部大小写敏感）。评级顺序：命令命中 HIGH_RISK→high；action∈HIGH_ACTIONS{stop,delete,disable}→high；∈MEDIUM{install,remove,update,chmod,chown,hostname,time,network,dns,write,set}→medium；∈LOW{status,read,list,info,create,close,backup}→low；其余→**low**。令牌：`crypto/rand` 16 字节 hex32；TTL 300s；tool/action(可 nil)/host 三重精确匹配；Create 时惰性清扫过期。

- [ ] **Step 1: 失败测试**——`rm -rf /`（黑名单）、`rm -rf /tmp`（HIGH 非黑名单）、`rm -rf /tmp/` 与 `rm -rf  /`（多空格）边界、fork bomb 正则、`kill -9 1234`、`kill123`（不匹配）、action=None 默认 low、restore 不在任何集合→low、令牌 TTL 过期/复用失效/工具不匹配/host 不匹配。
- [ ] **Step 2-4:** 失败 → 实现 → PASS
- [ ] **Step 5: Commit** → `feat(terminalx): 安全门与确认令牌`

### Task 14: internal/terminalx — 执行层与会话池

**Files:**
- Create: `internal/terminalx/execute.go`, `internal/terminalx/pool.go`, `internal/terminalx/execute_test.go`

**Interfaces:**
- Consumes: sshx（`Dial`+`(*Conn).RunSingle(argv|cmdline)` 需在 sshx 增补单命令执行：channel `exec`，`recv_exit_status` 前 5s 先嗅探 sudo 提示，正则 `(?i)\[sudo\]\s+password\s+for\s+\w+|sudo.+密码：|请输入密码`，命中返回哨兵 `ErrSudoPassword`）。
- Produces:
  - `Dispatch(host, command string, timeout int, sessionID string) (stdout, stderr string, exitCode int, err error)`——err 分类映射错误码：超时→`EXECUTION_TIMEOUT`、`ErrSudoPassword`→`SUDO_PASSWORD_REQUIRED`、session KeyError→`SESSION_EXPIRED`、参数错→`INVALID_PARAMS`、`auth` 字样→`AUTH_FAILED`、其余→`SSH_ERROR`。**exit_code!=0 不是错误**（success=true 正常返回）。
  - `type Sessions struct{...}`：`Create(host) (sid, error)`（uuid4 hex 取 12 字符；本机拒绝由工具层做）、`Close(sid) bool`、`List() []SessionView`、`ExecuteIn(sid, cmd, timeout)`（TTL 1800 惰性过期，过期/缺失→`SESSION_EXPIRED`）；互斥锁保护。
  - `Audit(op AuditOp)`：JSONL 追加 `<exe目录>/logs/audit.log`（env `KYAIOPS_AUDIT_DIR` 覆盖；Python 写在源码旁目录，二进制无源码目录——此为记录在案的偏差）；字段 `ts,host,tool,command,exit_code,confirmed,session_id[,error_code]`；ts 为 RFC3339 UTC。

- [ ] **Step 1: 失败测试**——Dispatch 本地 `echo hi`→(hi,"",0,nil)；`exit 3`→exitCode=3 无 err；session 生命周期/TTL 过期（注入时钟）；错误分类表驱动；audit 字段 golden。
- [ ] **Step 2-4:** 失败 → 实现 → PASS
- [ ] **Step 5: Commit** → `feat(terminalx): 执行层/会话池/审计`

### Task 15: terminalx — 8 工具接线 + 安全门串联

**Files:**
- Create: `internal/terminalx/terminalx.go`, `internal/terminalx/terminalx_test.go`

契约钉点（真相源 `terminal-assistant/server.py:156-360`）：

| 工具 | 参数 | 安全门（action 参数） | 命令构造要点 |
|---|---|---|---|
| shell_execute | host, command, timeout=30, confirm_token=nil | 命令正则评级 | 直接 Dispatch |
| ssh_execute | host, command, session_id=nil, timeout=30, confirm_token=nil | 同上 | session_id 优先 ExecuteIn |
| terminal_session | action, host=nil, session_id=nil | **无门** | create 需远程 host；本机→`NOT_SUPPORTED`「对本地目标请改用 shell_execute 直接执行命令」 |
| service_manager | host, service, action, confirm_token=nil | action 白名单（start/stop/restart/enable/disable/status） | `systemctl {action} {quote(service)}` |
| file_manager | host, action, path, content=nil, mode=nil, owner=nil, confirm_token=nil | read/list/chmod/chown/write/delete | write=`printf %s 'B64' \| base64 -d > path`；chmod 校验 `[0-7]{3,4}`；chown 校验 `owner[:group]` |
| config_manager | host, path, action, key=nil, value=nil, section=nil, confirm_token=nil | read/set/backup/restore | set 先备份 `cp path path.bak.$(date +%Y%m%d%H%M%S)` 失败→`BACKUP_FAILED`；sed 转义 `\\ \/ \&`；restore=`cp "$(ls -t path.bak.* \| head -1)" path` |
| package_manager | host, action, package=nil, confirm_token=nil | install/remove/update/list/info | yum 系命令；install/remove/update 时 package 必填 |
| system_manager | host, action, params=nil, confirm_token=nil | hostname/time/network/dns/info | dns 校验 IP；network 用 shlex 分词（失败→INVALID_PARAMS） |

错误串逐字节（`_err` 形态）：`INVALID_PARAMS` 串见源码各分支；`HOST_UNREACHABLE`→`"请检查目标主机地址与 SSH 端口可达性"`；`INVALID_TOKEN`→`"确认令牌无效、已过期或与当前操作不匹配"`/`"请重新发起操作获取新令牌"`；`BLACKLISTED`→`"命令被安全策略禁止: {cmd}"`/`"该命令不可执行，请使用替代方案"`。terminal_session create 成功 `_ok({session_id, host})`、close `_ok({closed: sid})`、list `_ok({sessions:[...]})`、不存在→`SESSION_NOT_FOUND` `"会话 %s 不存在"`。

- [ ] **Step 1: 失败测试**——安全门串联黄金路径：黑名单→`BLACKLISTED`；`kill 1` 无令牌→`_confirm` 信封（解析 token 后带令牌重调→放行→再次复用同令牌→`INVALID_TOKEN` 一次性）；service_manager 非法 action→`INVALID_PARAMS`；terminal_session 本机 create→`NOT_SUPPORTED`；`rm -rf /` 端到端（smoke 断言 `BLACKLISTED` 子串）。
- [ ] **Step 2-4:** 失败 → 实现 → PASS
- [ ] **Step 5: 对拍**——`run.sh terminal-assistant --call shell_execute,{"host":"localhost","command":"echo ok"}`；确认令牌流程对拍（Python 侧同流程跑一遍 diff 信封形态，token 值本身白名单豁免）。
- [ ] **Step 6: Commit** → `feat(terminalx): 八工具接线与安全门串联`

---

## M4 scriptx + kbx

### Task 16: scriptx — get_system_env / read_files

**Files:**
- Create: `internal/scriptx/scriptx.go`, `internal/scriptx/scriptx_test.go`

契约钉点（真相源 `script-assistant/tools.py`）：
- `READ_FILE_CAP=10485760`；允许扩展名列表与敏感子串拒绝列表**逐字照抄**（Task 表来源 `SA/tools.py:6-36`）；无扩展名允许。
- get_system_env：17 条命令一次 `Batch`（`SA/tools.py:91-109`），`pm_detect/fw_backend/container_runtime` **逐行取首个命中值**；解析失败兜底 `unknown/unknown/none`。返回 struct 键序 = Python dict 序。
- read_files：`paths` 非法→`{"error":"paths 为空"}`；每路径 shell 段（stat 大小→`KYAIOPS_SIZE:%s`→`head -c 10485760`，错误分支不 exit）+ **随机定界符**（`sshx.Batch` 传 `__KYAIOPS_BATCH_DELIM__+hex32`）；`KYAIOPS_FILE_ERROR:<reason>` 解析为 `{"path":p,"error":reason}`；`truncated = size > CAP`。

- [ ] **Step 1: 失败测试**——路径校验表（敏感/扩展名/空/无扩展名允许）；`_parse_file_out` 三分支 golden；get_system_env 首行命中解析（fixture 输出）。
- [ ] **Step 2-4:** 失败 → 实现 → PASS
- [ ] **Step 5: 对拍**——`run.sh script-assistant --call get_system_env,{"host":"localhost"} --call read_files,{"host":"localhost","paths":["/etc/hosts"]}`。
- [ ] **Step 6: Commit** → `feat(scriptx): 环境采集与多文件读取`

### Task 17: kbx — retrieve / health

**Files:**
- Create: `internal/kbx/kbx.go`, `internal/kbx/kbx_test.go`

契约钉点（真相源 `knowledge-base/common.py`）：`POST {KB_BASE_URL}/api/v1/retrieval`，`Authorization: Bearer <KB_API_KEY>`；body `{"question": strings.TrimSpace(query), "dataset_ids": ["6275de4c811011f1bf7b73f5dd68c055"], "top_k": clamp(1..20)}`；60s 超时；`code!=0`→panic 等价错误（FastMCP 会把 RuntimeError 转成 MCP isError=true 的 text 内容——**Go 侧**：返回 `mcp.NewToolResultError(result.Marshal(...))`，text 为 `"RAG 服务返回错误: code=%s msg=%s"` / `"RAG 服务调用失败: %v"` / `"KB_API_KEY 未配置（环境变量 KB_API_KEY 必需）"`）；chunks 映射 `chunk_id=id|content[:1500]|dataset_id|score=score 或 similarity 或 0`；空 query→`{"query":"","matches":[]}` 直接返回不发请求；health 纯内存：`{"status":"ok","mode":"rag","base_url":...,"dataset_ids":...,"kb_api_key_set":bool,"uptime_seconds":round3}`。

- [ ] **Step 1: 失败测试**——httptest 假 RAGFlow：成功路径映射、code!=0、top_k 夹取、空 query、无 key 的 retrieve 与 health。
- [ ] **Step 2-4:** 失败 → 实现 → PASS
- [ ] **Step 5: 对拍**——health 工具对拍（retrieve 无 key 场景两侧同错）。
- [ ] **Step 6: Commit** → `feat(kbx): RAGFlow 检索与健康检查`

---

## M5 securityx

### Task 18: internal/securityx — 执行层与校验器

**Files:**
- Create: `internal/securityx/runtime.go`, `internal/securityx/validate.go`, `internal/securityx/runtime_test.go`

**Interfaces:**
- Consumes: sshx（`Dial`+单命令 `Run(argv)`——argv 逐个 `shellQuote` 空格连接后 exec，**无 sudo 嗅探**，stdout/stderr 全量读，错误不抛、写 stderr 且 rc=-1 表示 None）。
- Produces:
  - `type RunResult struct{ Command string; ReturnCode int; Stdout, Stderr string }`（rc=-1 序列化为 JSON `null`？——**否**：Python dict 里 `returncode: None` 进 JSON 为 null；Go 侧用 `*int`）；`RunLocal(host, argv []string, timeout int) RunResult`、`RunRemote(...)`（错误进 stderr：`command not found: ...`/`command timed out after %ds`/`unexpected error: %v`；stdout/stderr `.strip()`——`strings.TrimSpace`）。远程异常后 `Invalidate(host)`。
  - `BoundLines(out string, max int, tail bool) (string, int, bool)`（保留头/尾 max 行，附 total_lines 与 truncated）。
  - `type Pool struct{...}`（host→*sshx.Conn + RWMutex；命中需健康——`SendRequest("keepalive@openssh.com", true, nil)` 探活，失败重建）；probe 缓存 TTL 10s（`CheckHostCached`）。
  - 校验器：`ValidateInt(v any, def, min, max int) int`（非法/低于下限→default，超上限→截 max——**注意与常规 clamp 不同**）、`ValidateStr(v any, maxLen int) string`（strip 空返回 ""）、`ValidateTime(s string) string`（`_TIME_RE` 四分支正则原文 `_utils.py:117-122`，不匹配→""）、`ValidatePort(p any) int`（1..65535 外 0）、`ValidatePath(s string) string`（非/开头、含 \x00→""）。

- [ ] **Step 1: 失败测试**——校验器表驱动（含 ValidateInt 的 default-vs-clamp 区分）；BoundLines 头/尾保留。
- [ ] **Step 2-4:** 失败 → 实现 → PASS
- [ ] **Step 5: Commit** → `feat(securityx): 执行层/连接池/校验器`

### Task 19: internal/securityx/parsers — 批次一（简单解析器）

**Files:**
- Create: `internal/securityx/parsers/*.go`, `.../parsers/*_test.go`

**移植真相源:** `_parsers.py:18-341`。函数与行为按盘点表：`ParseJournalLine`（双时间戳正则 `_JOURNAL_RE`）、`ParseLogLines`（keyword 大小写不敏感过滤、失败行 `{"raw":...}`）、`SplitAddrPort`（rpartition 冒号）、`ParseSSLine/ParseSS`（`_SS_RE`）、`ParseIPBrAddr`、`ParseDF`（split(None,5)→`strings.Fields` 前 5 + 尾挂载点）、`ParseLSBLK`（KV 正则 `(\w+)="((?:[^"\\]|\\.)*)"`）、`ParseMount`（正则不匹配→`{"raw":...}`）、`ParseSystemctlList/Files/Status`（表头/尾行跳过、`_STATUS_PREFIXES`）、`ParseUname`、`ParseKVPairs`、`ParseFree`、`ParseUptime`、`ParsePS`。

- [ ] **Step 1: 失败测试**——每解析器 ≥2 fixture（Python 源 docstring/注释里的样例 + 手造）；重点 golden：`ParseJournalLine` 两时间戳形态、`ParseMount` 含空格路径回退 raw、`ParseFree` 位置截断、`ParseSSLine` IPv6。
- [ ] **Step 2-4:** 失败 → 实现 → PASS
- [ ] **Step 5: Commit** → `feat(securityx): 解析器批次一`

### Task 20: internal/securityx/parsers — 批次二（复杂状态机）

**Files:**
- Create: `internal/securityx/parsers/complex.go`, `.../complex_test.go`

**移植真相源:** `_parsers.py:348-579`。`ParseStatLines`（`_STAT_FMT` 9 字段按 `|` 切）、`ParseLSLong`（splitN 9 列、`_LS_TYPE_MAP`、日期 3 列拼接、skip_dots）、`ParseFindPrintf`、`ParseFindLS`（11 列→8 键）、`IsTextFileType`（关键词表原文）、`ParseGrepContext`（**最复杂**：`^--$` MULTILINE 分组、`^(\d+)([:-])(.*)$` 匹配/上下文区分、相邻匹配边界共享、max_matches 截断）。

- [ ] **Step 1: 失败测试**——`ParseGrepContext` 四个 fixture：单组、多组、上下文跨界重叠、超 max_matches；`ParseLSLong` symlink 与日期拼接。
- [ ] **Step 2-4:** 失败 → 实现 → PASS
- [ ] **Step 5: Commit** → `feat(securityx): 解析器批次二（grep 上下文/ls/find）`

### Task 21: securityx — 12 工具接线

**Files:**
- Create: `internal/securityx/securityx.go`, `internal/securityx/collect.go`, `internal/securityx/files.go`, `internal/securityx/securityx_test.go`

**Interfaces:**
- Produces: 信封（securityx 专属，见 Global Constraints）：`SOK(message, data)`/`SError(message, errStr)`/`SFail(message)`；12 个工具 handler；`security_inspection` 复用**进程内** collect 函数（不经 MCP 自调用），子项异常→`SFail(fmt.Sprintf("subsection %s failed: %v", name, exc))` 进 `sections[name]`。

契约钉点（真相源各工具行号见盘点表，命令与解析键逐字复制）：
- collect_security_logs：log_type 白名单 all/ssh/auth/sudo/audit/journal；`fetch_n = keyword!="" ? lines*5 : lines`；journal 用 `--since/--until`（ValidateTime 非空才拼）；ssh 分支 `_COMM=sshd`；auth/sudo 文件回退链 secure→auth.log（rc∈{0,1} 接受）；audit `ausearch` 失败回退 tail audit.log；每子项 `_log_ok/_log_fail` 形态。
- collect_network_status：established 截 300（bound 1000 行）；interface>64 截断；port 过滤 `sport = :%d`。
- collect_service_info：status rc∈{0,1,3} 解析；`unit_abnormal` 判定（active 非空且不含 "active"/"running"）。
- collect_filesystem：path 必须 `/` 开头否则 `SError("path 参数非法： path 必须为绝对路径")`；SUID find timeout 60 bound 500 tail；6 个关键文件 stat。
- read_file：预检三连（`test -f`→`file -b`→`stat -c %s`，错误串四种逐字）；行号归一 `el=min(el, sl+ml-1)`；`sed -n "{sl},{el}p"`。
- tail_file：allow_large 豁免 100MB；lines 1..1000。
- grep_file：`grep -m %d -n [-C %d] [-i] -- %s %s`；rc>1→`SError("grep failed...")`；rc==1/空→`matched=false,match_count=0` 仍 success。
- list_directory：`test -d` 失败→`"directory not found"`；递归 `find -maxdepth %d -ls`；depth 非递归恒 1。

- [ ] **Step 1: 失败测试**——每工具 1-2 条 golden（假 executor fixture：预检失败串、grep 空/命中、_log_fail 形态、unit_abnormal 判定）。
- [ ] **Step 2-4:** 失败 → 实现 → PASS
- [ ] **Step 5: 实弹**——对 ubuntu-lab 跑 collect_system_info/collect_process_info/grep_file 三工具真机验证 + 对拍 grep_file（fixture 文件注入法：先 shell_execute 建临时文件两侧同读）。
- [ ] **Step 6: Commit** → `feat(securityx): 十二工具接线`（33/33 齐）

---

## M6 bianque 切换与全量验收

### Task 22: 构建 Makefile + 交叉编译

**Files:**
- Create: `Makefile`（kyaiops-tools 仓）

- [ ] **Step 1:** `make build`（本机）、`make cross`（`CGO_ENABLED=0 GOOS=linux GOARCH=amd64/arm64` + darwin/arm64，产物 `dist/kyaiops-tools-<os>-<arch>`）、`make test`（`go vet ./... && go test ./...`）。
- [ ] **Step 2:** 三平台产物各自 `version` 冒烟（linux 产物在 mac 上 `./dist/...-linux-amd64 version` 可直接跑）。
- [ ] **Step 3: Commit** → `build: Makefile 与交叉编译矩阵`

### Task 23: bianque 配置切换 + smoke + e2e 全量

**Files:**
- Modify: `etc/config-local.yaml`, `etc/config-smoke.yaml`, `etc/config-auth.yaml`, `etc/config-cluster-a.yaml`, `etc/config-cluster-b.yaml`（bianque 仓）
- Modify: `internal/mcpclient/smoke_test.go`

- [ ] **Step 1:** bianque 仓 `go build -o /tmp/bq-check .` 先确认 HEAD 可编译（工作树有用户 WIP，只改目标文件）。
- [ ] **Step 2:** 5 份 config 的 `command` 改为 `["/Users/zhangyi/my_project/lacus/kyaiops-tools/dist/kyaiops-tools-darwin-arm64", "ask-ops"]` 等；`cwd` 行删除。
- [ ] **Step 3:** `smoke_test.go`：路径改从环境变量 `KYAIOPS_TOOLS_BIN` 取，缺省探测 `dist/kyaiops-tools-darwin-arm64`，无产物 `t.Skip`（保留原语义）；实跑断言 `get_performance_snapshot` 与 `rm -rf /`→`BLACKLISTED`。
- [ ] **Step 4:** e2e 全量（隔离端口 8933，勿动用户 8900 实例）：`bash scripts/e2e-acceptance.sh -env local`。Expected: 180/180。
- [ ] **Step 5: Commit（bianque 仓，按路径 add）** → `feat(mcp): kyaiops-tools Go 二进制切换`

### Task 24: 实弹回归（ubuntu-lab + kylin-39 跳板）

- [ ] **Step 1:** ubuntu-lab 容器（:2223）：bianque mock 模式跑一轮巡检/诊断会话，验证 ask-ops 全链（Go 二进制）。
- [ ] **Step 2:** kylin-39 跳板链路（密码认证 direct-tcpip 重点）：`parity` 或直接 tools/call 跑 `probe_host`/`get_performance_snapshot`，对照 Python 侧输出。
- [ ] **Step 3:** 问题清单（如有）修复后重跑 e2e；结论写进本计划文件末尾「验收记录」。

## M7 文档与收尾

### Task 25: 文档更新

**Files:**
- Modify: kyaiops-tools `README.md`（Go 构建与部署一节：部署=拷贝对应平台产物；Python 目录保留说明）；bianque `docs/SYSTEM_INTRO.md`（MCP 一节提及 Go 工具面与 manifest/selfcheck）。
- [ ] **Step 1:** 两仓文档更新（bianque 侧按路径 add 提交）。
- [ ] **Step 2:** spec 状态改为「已实施」，补验收记录链接。
- [ ] **Step 3: Commit** → 两仓各自 `docs: ...`

### Task 26: 收尾拍板项（用户决策，不自动执行）

- Python 5 目录是否删除/归档 → 留给用户。
- bianque 启动健康探测是否接 `selfcheck`（当前 6s+ tools/list 往返）→ 留给用户。

---

## Self-Review 记录

1. **Spec 覆盖**：§2 架构→Task 1/4；§3 契约→Task 2/13/15/18/21（信封/错误码/限量/环境变量入 Global Constraints）；§4 映射→Task 6-9/13-14/18-20（paramiko→sshx、TokenStore→safety、_parsers→两批次）；§5 增量→Task 5/22；§6 bianque 配套→Task 23；§7 验收→Task 10/22-24；§8 里程碑对齐；§10 不做清单未违反。无缺口。
2. **占位符扫描**：工具任务实现步骤引用「真相源行号+逐字复制」是移植类任务的精确定义，非 TBD；无 TBD/TODO。
3. **类型一致性**：`sshx.Batch(cmds, timeout, delimiter)`（Task 9 定义，Task 16 消费）；`serverkit.Registrar.Add(mcp.Tool, handler)`（Task 4 定义，Task 11/12/15/16/17/21 消费）；`result.OK/Err/ConfirmationRequired`（Task 2 定义，Task 15 消费）；securityx 信封 `SOK/SError/SFail`（Task 18 Global Constraints 定义，Task 21 消费）。已核对一致。
