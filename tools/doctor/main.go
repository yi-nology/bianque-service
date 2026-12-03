// Command doctor 是「make doctor」的配置自检段：读 etc/config-<env>.yaml，
// 校验关键项是否配齐，并复现 conf 的 MCP command 展开语义。
//
// 为什么不用 internal/conf 直接加载：
//  1. internal/conf 在被其他会话并行改动；doctor 只做只读体检，不与被改动的包
//     耦合（它坏了也不该把自检工具一起带崩）。
//  2. 判定要能逐条打印「哪一项、配成什么、缺了会怎样」——conf.LoadFrom 只给
//     整体 error，颗粒度不够。
//
// 口径对齐（改前先同步下面三处，否则 doctor 会与运行时漂移）：
//   - 缺省值：internal/conf/config_defaults.go
//     （server.port=8900、storage.mode=sqlite、storage.sqlite.path=data/bianque.db）；
//   - enabled 缺省开：internal/conf/config_mcp.go:54（Enabled==nil → true）；
//   - command 展开：internal/conf/config_mcp.go:150-157
//     （os.ExpandEnv；展开为空且原值含 "$" → 整个 server 被剔除并打 ERROR）。
//
// 退出码：0=通过；1=发现问题；2=无法检查（配置读不到/解析不了）。
// 末行固定打印 "DOCTOR-RESULT: ..."：调用方（scripts/doctor.sh）靠它区分
// 「检查没跑起来」与「检查跑了但有问题」——go run 会把子进程的非零退出码打成
// "exit status N" 的噪音，标记行比退出码可靠。
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"

	"gopkg.in/yaml.v3"
)

// rawConfig 是 etc/config-<env>.yaml 的最小投影：只取自检关心的字段。
type rawConfig struct {
	Server struct {
		Port int `yaml:"port"`
	} `yaml:"server"`
	Storage struct {
		Mode   string `yaml:"mode"`
		SQLite struct {
			Path string `yaml:"path"`
		} `yaml:"sqlite"`
	} `yaml:"storage"`
	MCP struct {
		Servers map[string]rawServer `yaml:"servers"`
	} `yaml:"mcp"`
}

// rawServer 对应 mcp.servers.<name>。
type rawServer struct {
	Enabled *bool    `yaml:"enabled"`
	Command []string `yaml:"command"`
	URL     string   `yaml:"url"`
}

// problems 是本轮发现的问题数（bad 调用即计数）。
var problems int

// env 是本轮体检的配置环境名（etc/config-<env>.yaml）。
var env = "local"

// wOK 是 POSIX 的 W_OK（darwin/linux 同为 2）。syscall 包在 darwin 上不导出
// 该常量，x/sys/unix 虽提供但只是 indirect 依赖——不为一个常量去动 go.mod。
const wOK = 0x2

// varRe 匹配 ${VAR} 与 $VAR 两种环境变量引用写法。
var varRe = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}|\$([A-Za-z_][A-Za-z0-9_]*)`)

func main() {
	if e := os.Getenv("DOCTOR_ENV"); e != "" {
		env = e
	}
	path := filepath.Join("etc", "config-"+env+".yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		fmt.Printf("读取配置 %s 失败: %v\n", path, err)
		fmt.Println("DOCTOR-RESULT: cannot-check")
		os.Exit(2)
	}
	var cfg rawConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		fmt.Printf("解析配置 %s 失败: %v\n", path, err)
		fmt.Println("DOCTOR-RESULT: cannot-check")
		os.Exit(2)
	}

	fmt.Printf("配置文件：%s\n", path)
	check(&cfg)

	if problems == 0 {
		fmt.Println("DOCTOR-RESULT: ok")
		os.Exit(0)
	}
	fmt.Printf("DOCTOR-RESULT: problems (%d)\n", problems)
	os.Exit(1)
}

// check 逐项自检；每项一条结论行，缺省值按 internal/conf 的口径回落。
func check(cfg *rawConfig) {
	checkServerPort(cfg)
	checkStorage(cfg)
	checkMCPServers(cfg)
}

// checkServerPort 校验监听端口：缺省 8900（config_defaults.go 同口径）。
func checkServerPort(cfg *rawConfig) {
	switch {
	case cfg.Server.Port == 0:
		ok("server.port 未配置（缺省 8900，与 internal/conf/config_defaults.go 一致）")
	case cfg.Server.Port < 1 || cfg.Server.Port > 65535:
		bad("server.port = %d 非法（合法区间 1-65535）", cfg.Server.Port)
		fix("把 etc/config-%s.yaml 的 server.port 改成 1-65535 的空闲端口", env)
	default:
		ok("server.port = %d", cfg.Server.Port)
	}
}

// checkStorage 校验存储面：mode 合法 + sqlite 库目录可用可写。
func checkStorage(cfg *rawConfig) {
	mode := cfg.Storage.Mode
	if mode == "" {
		mode = "sqlite"
		ok("storage.mode 未配置（缺省 sqlite）")
	} else {
		ok("storage.mode = %s", mode)
	}
	switch mode {
	case "sqlite", "postgres":
	default:
		bad("storage.mode = %q 未知（合法值 sqlite|postgres）", mode)
		return
	}
	if mode != "sqlite" {
		return
	}
	dbPath := cfg.Storage.SQLite.Path
	if dbPath == "" {
		dbPath = "data/bianque.db"
		ok("storage.sqlite.path 未配置（缺省 data/bianque.db）")
	} else {
		ok("storage.sqlite.path = %s", dbPath)
	}
	checkDBDir(dbPath)
}

// checkDBDir 校验 sqlite 库所在目录存在且可写（平台开库的前置条件）。
func checkDBDir(dbPath string) {
	dir := filepath.Dir(dbPath)
	if dir == "." || dir == "" {
		return
	}
	st, err := os.Stat(dir)
	if err != nil {
		bad("storage.sqlite.path 所在目录 %s 不可用: %v（平台开库会失败）", dir, err)
		fix("mkdir -p %s", dir)
		return
	}
	if !st.IsDir() {
		bad("storage.sqlite.path 所在路径 %s 不是目录", dir)
		fix("把 storage.sqlite.path 指到目录内的文件（如 data/bianque.db）")
		return
	}
	if err := syscall.Access(dir, wOK); err != nil {
		bad("storage.sqlite.path 所在目录 %s 不可写: %v", dir, err)
		fix("chmod u+w %s", dir)
	}
}

// checkMCPServers 复现 conf.expandMCPRefs 的展开语义：
// enabled 缺省开；command 元素含 "$" 且展开为空 → 该 server 启动时被剔除。
func checkMCPServers(cfg *rawConfig) {
	if len(cfg.MCP.Servers) == 0 {
		note("mcp.servers 未配置（无 MCP 工具面，专家无采集工具可用）")
		return
	}
	names := make([]string, 0, len(cfg.MCP.Servers))
	for name := range cfg.MCP.Servers {
		names = append(names, name)
	}
	sort.Strings(names)

	var dropped []string
	byArg := map[string][]string{}
	var argOrder []string
	for _, name := range names {
		sc := cfg.MCP.Servers[name]
		if sc.Enabled != nil && !*sc.Enabled {
			ok("mcp server %q 已显式关闭（enabled=false）", name)
			continue
		}
		if len(sc.Command) == 0 {
			if sc.URL != "" {
				ok("mcp server %q 是远程型（url=%s，无本地 command）", name, sc.URL)
				continue
			}
			bad("mcp server %q 已启用但既无 command 也无 url", name)
			fix("在 etc/config-*.yaml 的 mcp.servers.%s 补 command（或 url / enabled: false）", name)
			continue
		}
		dropped = append(dropped, name)
		for _, arg := range sc.Command {
			ex := os.ExpandEnv(arg)
			if ex == "" && strings.Contains(arg, "$") {
				if _, seen := byArg[arg]; !seen {
					argOrder = append(argOrder, arg)
				}
				byArg[arg] = append(byArg[arg], name)
				break
			}
			if strings.Contains(arg, "$") && !resolvable(ex) {
				bad("mcp server %q 的 command 元素 %q 展开为 %q，但该路径/命令不存在", name, arg, ex)
				fix("确认 %s 存在且可执行（缺了先 make tools-dist）", ex)
			}
		}
	}
	if len(argOrder) == 0 {
		note("mcp.servers 展开检查：%d 个 enabled server 的 command 均可解析", len(dropped))
		return
	}
	for _, arg := range argOrder {
		servers := byArg[arg]
		bad("%d 个 enabled MCP server 的 command 元素 %q 展开为空 → 启动时会被剔除：%s",
			len(servers), arg, strings.Join(servers, "、"))
		reportUnsetVars(arg)
	}
	bad("后果：平台能起、界面能点，但首次诊断的每一项证据都写「工具不可用，未能采集」——看着像平台坏了，其实只差一个环境变量")
}

// reportUnsetVars 报出引用串里未导出的环境变量（展开为空的直接原因）。
func reportUnsetVars(s string) {
	for _, name := range referencedVars(s) {
		if os.Getenv(name) != "" {
			continue
		}
		bad("根因：环境变量 %s 未导出（etc 里写的是引用，env 缺失 → 展开为空 → server 被剔除）", name)
		if name == "BQ_TOOLS_BIN" {
			fix("export BQ_TOOLS_BIN=$PWD/tools/dist/bianque-tools（或直接用 make run 启动——它会自动注入这个变量）")
		} else {
			fix("export %s=<该变量的值> 后重启平台", name)
		}
	}
}

// referencedVars 返回串里引用的环境变量名（去重、保序）。
func referencedVars(s string) []string {
	var out []string
	seen := map[string]bool{}
	for _, m := range varRe.FindAllStringSubmatch(s, -1) {
		name := m[1]
		if name == "" {
			name = m[2]
		}
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out
}

// resolvable 判断展开后的值是否指向存在的文件或可执行命令。
func resolvable(v string) bool {
	if v == "" {
		return false
	}
	if strings.ContainsRune(v, os.PathSeparator) {
		st, err := os.Stat(v)
		return err == nil && !st.IsDir()
	}
	_, err := exec.LookPath(v)
	return err == nil
}

// ok/bad/note/fix 是结论行输出（与 scripts/doctor.sh 的展示层分工：
// 这里出「检查内容」，那里出「检查项结论 + 下一步」）。
func ok(format string, args ...any) {
	fmt.Printf("  ✓ %s\n", fmt.Sprintf(format, args...))
}

func bad(format string, args ...any) {
	problems++
	fmt.Printf("  ✗ %s\n", fmt.Sprintf(format, args...))
}

func note(format string, args ...any) {
	fmt.Printf("  · %s\n", fmt.Sprintf(format, args...))
}

func fix(format string, args ...any) {
	fmt.Printf("    修复：%s\n", fmt.Sprintf(format, args...))
}
