// ssh_config 目录化与凭证密码文件：bianque 凭证平面注入（BQ_SSH_CONFIG_DIR /
// BQ_SSH_PASSWORDS_DIR）的消费端，移植自 ask-ops/common.py:158-207
// （_ssh_config_for 的 ssh_config 解析与密码文件读取）。
//
// 解析语义为 OpenSSH ssh_config 常用键子集：
//   - 先见值胜出，
//     同块内重复标量键亦先见者胜；Host 行多模式空格分隔，path.Match 逐模式
//     尝试（fnmatch 的 POSIX 大小写敏感等价）。
//   - 提取键仅 hostname/user/port/identityfile（取第一个）/proxyjump；Match/Include/ProxyCommand 等未知键忽略不报错。
//   - 文件顶部游离键（Host 行之前）归属隐式 `Host *` 全局块。
//
// 实现口径（调用方行为等价）：
//   - 无显式 HostName 时 hostname 缺省为查询名本身；
//     Go 侧 Hostname 仅承载显式覆盖（空=无覆盖）。消费方（probe_host/
//     validate_host）在该场景均为"回落原名"的 no-op，行为一致。
//   - 对不可解析行：Go 按任务
//     规约放宽为跳过该行继续解析。
//   - 不做 %h/%d/~ 等变量展开（平台落盘 conf 使用绝对路径，盘点未用到）。
package sshx

import (
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
)

// HostCfg ssh_config 对单个 host 的解析结果（零值=无任何覆盖）。
type HostCfg struct {
	Hostname  string // ssh_config HostName 覆盖
	User      string
	KeyFile   string // IdentityFile 第一个
	ProxyJump string
	Port      int // 0 = 未配置
}

// configDirFn / passwordsDirFn / homeFn 环境来源可注入 var（默认读真实
// env 与用户 HOME），测试注入临时目录避免污染真实凭证。
var configDirFn = func() string { return os.Getenv("BQ_SSH_CONFIG_DIR") }
var passwordsDirFn = func() string { return os.Getenv("BQ_SSH_PASSWORDS_DIR") }
var homeFn = func() (string, error) { return os.UserHomeDir() }

// sshStanza 一个 Host/Match 块；patterns=nil 表示 Match 块（子集内永不匹配，
// 仅用于隔离其后的键，防止并入前一个 Host 块）；implicit=true 表示文件顶部的
// 隐式 `Host *` 全局块——它承载的是全局键，**不构成「某主机有条目」的证据**
// （凭证平面用它判定「这条凭证是否真的被注入 staging」）。
type sshStanza struct {
	patterns []string
	keys     map[string]string // 标量与 identityfile[0]：同块先见者胜
	implicit bool
}

// supportedKeys 本子集提取的键。
var supportedKeys = map[string]bool{
	"hostname": true, "user": true, "port": true,
	"identityfile": true, "proxyjump": true,
}

// ConfigFor 解析 host 的 ssh_config 配置。每次调用重读（不缓存），保证平台
// 侧新建凭证即刻可测。解析顺序：BQ_SSH_CONFIG_DIR 非空 → sorted(glob("*.conf"))
// 依次解析合并（优先）；sources 为空才回退 ~/.ssh/config；任一源不可读 →
// 零值；Port 非数字 → 零值。
func ConfigFor(host string) HostCfg {
	sources := configSources()
	stanzas := make([]sshStanza, 0, 8)
	parsed := false
	for _, src := range sources {
		if _, err := os.Stat(src); err != nil {
			continue // 不存在 → 跳过
		}
		data, err := os.ReadFile(src)
		if err != nil {
			return HostCfg{} // 读取异常吞成零值
		}
		stanzas = append(stanzas, parseSSHConfig(string(data))...)
		parsed = true
	}
	if !parsed {
		return HostCfg{}
	}
	return lookupHost(stanzas, host)
}

// configSources 组装解析源：BQ_SSH_CONFIG_DIR 非空 → *.conf 升序（目录不存在
// 时 glob 为空同样回退）；否则 ~/.ssh/config 单文件。
//
// 回落 ~/.ssh/config 时**打一行 warn**（平台模式可观察性）：目录已设却空 = 平台
// 压根没注入 SSH 凭证，此刻回落读的是运维自己 ~/.ssh/config 里的另一套连接
// 参数——采集可能因此打到非目标主机上。此前静默回落（易用性缺口 P2）：
// 运维查「为什么这台机器连不上」时，看不到任何「平台没注入凭证」的线索。
// 回落行为本身保留（单机直用本服务的既有用法），只把静默变成可观察。
func configSources() []string {
	var sources []string
	if dir := configDirFn(); dir != "" {
		if matches, _ := filepath.Glob(filepath.Join(dir, "*.conf")); len(matches) > 0 {
			return matches // filepath.Glob 结果已按文件名升序
		}
		warnf("ssh_config 回落 ~/.ssh/config：BQ_SSH_CONFIG_DIR=%s 内无 *.conf（平台未注入 SSH 凭证，连接参数取自本机 ~/.ssh/config）", dir)
	}
	home, err := homeFn()
	if err != nil {
		return nil
	}
	sources = []string{filepath.Join(home, ".ssh", "config")}
	return sources
}

// StagedConfigFor 仅从 BQ_SSH_CONFIG_DIR 解析 host 的 ssh_config，**不回落**
// ~/.ssh/config。第二个返回值 false = staging 未设 / 目录内无 *.conf / 无该
// host 的显式条目（隐式 `Host *` 全局块不算「该主机有条目」——它不携带该主
// 机的连接参数）。
//
// 为什么单独开这个口（ConfigFor 已有回落语义，这里不共用）：ConfigFor 的回
// 落是为兼容「本服务被非 bianque 客户端直用」的历史面；而**凭证连通性测试
// 必须钉死在「平台注入的那份凭证」上**——回落会用运维自己 ~/.ssh/config 里
// 的另一套连接参数去认证，结果是「拿别的凭证测这条凭证」：坏私钥可能照样
// 报 ok（运维自己那把能登），别的凭证还可能对同一台机误报 ok。
func StagedConfigFor(host string) (HostCfg, bool) {
	dir := configDirFn()
	if dir == "" {
		return HostCfg{}, false
	}
	matches, _ := filepath.Glob(filepath.Join(dir, "*.conf"))
	if len(matches) == 0 {
		return HostCfg{}, false
	}
	stanzas := make([]sshStanza, 0, 8)
	for _, src := range matches {
		data, err := os.ReadFile(src)
		if err != nil {
			return HostCfg{}, false // 读取异常吞成零值（与 ConfigFor 同口径）
		}
		stanzas = append(stanzas, parseSSHConfig(string(data))...)
	}
	if !stagedHostExists(stanzas, host) {
		return HostCfg{}, false
	}
	return lookupHost(stanzas, host), true
}

// stagedHostExists 源里是否存在该 host 的**显式**条目（隐式全局块不算）。
func stagedHostExists(stanzas []sshStanza, host string) bool {
	for _, st := range stanzas {
		if st.implicit {
			continue
		}
		if stanzaMatches(st, host) {
			return true
		}
	}
	return false
}

// parseSSHConfig 解析一份 ssh_config 文本为块列表。首块为隐式 `Host *`
// 全局块（implicit=true）。
// 大小写不敏感键名）+ 任务规约放宽（垃圾行/未知键跳过而非 raise）。
func parseSSHConfig(data string) []sshStanza {
	stanzas := []sshStanza{{patterns: []string{"*"}, keys: map[string]string{}, implicit: true}}
	for line := range strings.SplitSeq(data, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, val, ok := splitKV(line)
		if !ok {
			continue
		}
		switch key {
		case "host":
			// 多模式空格分隔，逐模式 path.Match 尝试
			stanzas = append(stanzas, sshStanza{patterns: strings.Fields(val), keys: map[string]string{}})
		case "match":
			// 子集不评估 Match 条件：开新块但永不匹配，隔离其后的键
			stanzas = append(stanzas, sshStanza{keys: map[string]string{}})
		default:
			if !supportedKeys[key] {
				continue // ProxyCommand/Include 等一律忽略
			}
			cur := &stanzas[len(stanzas)-1]
			if _, dup := cur.keys[key]; dup {
				continue // 同块重复键先见者胜（identityfile[0] 亦取首行）
			}
			if len(val) >= 2 && strings.HasPrefix(val, `"`) && strings.HasSuffix(val, `"`) {
				val = val[1 : len(val)-1] // 剥两侧双引号
			}
			cur.keys[key] = val
		}
	}
	return stanzas
}

// splitKV 按正则 `(\w+)(?:\s*=\s*|\s+)(.+)` 拆键值：
// Key=Value 与 Key Value 两形态（= 两侧空白可任选），值可含空格。
func splitKV(line string) (key, val string, ok bool) {
	i := 0
	for i < len(line) && isWordByte(line[i]) {
		i++
	}
	if i == 0 {
		return "", "", false
	}
	key = strings.ToLower(line[:i])
	rest := line[i:]
	if j := strings.IndexByte(rest, '='); j >= 0 && strings.TrimSpace(rest[:j]) == "" {
		v := strings.TrimSpace(rest[j+1:])
		return key, v, v != ""
	}
	v := strings.TrimLeft(rest, " \t")
	return key, v, v != ""
}

func isWordByte(b byte) bool {
	return b == '_' || ('0' <= b && b <= '9') || ('a' <= b && b <= 'z') || ('A' <= b && b <= 'Z')
}

// lookupHost 跨块查找：按序遍历命中块，同名键先见者胜。
// Port 非数字 → 零值。
func lookupHost(stanzas []sshStanza, host string) HostCfg {
	var cfg HostCfg
	portStr := ""
	seen := map[string]bool{}
	for _, st := range stanzas {
		if !stanzaMatches(st, host) {
			continue
		}
		for k, v := range st.keys {
			if seen[k] {
				continue
			}
			seen[k] = true
			switch k {
			case "hostname":
				cfg.Hostname = v
			case "user":
				cfg.User = v
			case "identityfile":
				cfg.KeyFile = v
			case "proxyjump":
				cfg.ProxyJump = v
			case "port":
				portStr = v
			}
		}
	}
	if portStr != "" {
		p, err := strconv.Atoi(portStr)
		if err != nil {
			return HostCfg{}
		}
		cfg.Port = p
	}
	return cfg
}

// stanzaMatches 逐模式 path.Match 尝试（fnmatch 的 POSIX 大小写敏感等价，
// `*` 不跨 `/`——host 名不含路径分隔符，语义一致）；Match 块永不命中。
func stanzaMatches(st sshStanza, host string) bool {
	if st.patterns == nil {
		return false
	}
	for _, p := range st.patterns {
		if ok, err := path.Match(p, host); err == nil && ok {
			return true
		}
	}
	return false
}

// PasswordFor 读凭证密码文件 BQ_SSH_PASSWORDS_DIR/<host>：目录未设/为空、
// host 为空、host 含 '/'、'\\' 或 ".." 子串 → ("", false)（防路径穿越——
// 本服务可能被非 bianque 客户端直用）；读失败降级 ("", false)，不吞掉
// ssh_config 解析结果；成功返回去首尾空白内容。
func PasswordFor(host string) (string, bool) {
	dir := passwordsDirFn()
	if dir == "" || host == "" {
		return "", false
	}
	if strings.ContainsAny(host, `/\`) || strings.Contains(host, "..") {
		return "", false
	}
	data, err := os.ReadFile(filepath.Join(dir, host))
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(string(data)), true
}
