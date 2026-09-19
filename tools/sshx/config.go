// ssh_config 目录化与凭证密码文件：bianque 凭证平面注入（BQ_SSH_CONFIG_DIR /
// BQ_SSH_PASSWORDS_DIR）的消费端，移植自 ask-ops/common.py:158-207
// （_ssh_config_for 的 ssh_config 解析与密码文件读取）。
//
// 解析语义为 paramiko SSHConfig（uv.lock 锁定 paramiko>=5.0.0）的子集：
//   - 先见值胜出（OpenSSH 语义，paramiko 5.0 `_lookup` 的 `if key not in options`），
//     同块内重复标量键亦先见者胜；Host 行多模式空格分隔，path.Match 逐模式
//     尝试（fnmatch 的 POSIX 大小写敏感等价）。
//   - 提取键仅 hostname/user/port/identityfile（取第一个）/proxyjump（盘点确认
//     Python 实际用到的全集）；Match/Include/ProxyCommand 等未知键忽略不报错。
//   - 文件顶部游离键（Host 行之前）归属隐式 `Host *` 全局块（paramiko parse 首块）。
//
// 与 Python 的既知差异（均有意为之，调用方行为等价）：
//   - Python 侧 paramiko 在无显式 HostName 时把 hostname 缺省为查询名本身；
//     Go 侧 Hostname 仅承载显式覆盖（空=无覆盖）。消费方（probe_host/
//     validate_host）在该场景均为"回落原名"的 no-op，行为一致。
//   - paramiko 对不可解析行 raise（Python 外层 except 吞成 {}）；Go 按任务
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
// 仅用于隔离其后的键，防止并入前一个 Host 块）。
type sshStanza struct {
	patterns []string
	keys     map[string]string // 标量与 identityfile[0]：同块先见者胜
}

// supportedKeys 本子集提取的键（盘点确认 Python 实际用到）。
var supportedKeys = map[string]bool{
	"hostname": true, "user": true, "port": true,
	"identityfile": true, "proxyjump": true,
}

// ConfigFor 解析 host 的 ssh_config 配置。每次调用重读（不缓存），保证平台
// 侧新建凭证即刻可测。解析顺序：BQ_SSH_CONFIG_DIR 非空 → sorted(glob("*.conf"))
// 依次解析合并（优先）；sources 为空才回退 ~/.ssh/config；任一源不可读 →
// 零值（Python open 异常 → {}）；Port 非数字 → 零值（Python int() 异常 → {}）。
// 移植真相源：ask-ops/common.py:158-193。
func ConfigFor(host string) HostCfg {
	sources := configSources()
	stanzas := make([]sshStanza, 0, 8)
	parsed := false
	for _, src := range sources {
		if _, err := os.Stat(src); err != nil {
			continue // 不存在 → 跳过（Python src.exists() 分支）
		}
		data, err := os.ReadFile(src)
		if err != nil {
			return HostCfg{} // Python open() 异常被外层 except 吞成 {}
		}
		stanzas = append(stanzas, parseSSHConfig(string(data))...)
		parsed = true
	}
	if !parsed {
		return HostCfg{} // Python: 未解析任何源 → {}
	}
	return lookupHost(stanzas, host)
}

// configSources 组装解析源：BQ_SSH_CONFIG_DIR 非空 → *.conf 升序（目录不存在
// 时 glob 为空同样回退）；否则 ~/.ssh/config 单文件。
// 移植真相源：ask-ops/common.py:162-170。
func configSources() []string {
	var sources []string
	if dir := configDirFn(); dir != "" {
		if matches, _ := filepath.Glob(filepath.Join(dir, "*.conf")); len(matches) > 0 {
			sources = matches // filepath.Glob 结果已按文件名升序（= Python sorted(glob)）
		}
	}
	if len(sources) == 0 {
		home, err := homeFn()
		if err != nil {
			return nil
		}
		sources = []string{filepath.Join(home, ".ssh", "config")}
	}
	return sources
}

// parseSSHConfig 解析一份 ssh_config 文本为块列表。首块为隐式 `Host *`
// 全局块（paramiko parse：Host 行之前的游离键对所有 host 生效）。
// 移植真相源：paramiko config.py parse（SETTINGS_REGEX 两形态分隔、# 注释、
// 大小写不敏感键名）+ 任务规约放宽（垃圾行/未知键跳过而非 raise）。
func parseSSHConfig(data string) []sshStanza {
	stanzas := []sshStanza{{patterns: []string{"*"}, keys: map[string]string{}}}
	for _, line := range strings.Split(data, "\n") {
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
			// 多模式空格分隔（shlex 子集：不支持引号模式），逐模式 path.Match 尝试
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
				val = val[1 : len(val)-1] // paramiko 剥两侧双引号
			}
			cur.keys[key] = val
		}
	}
	return stanzas
}

// splitKV 按 paramiko SETTINGS_REGEX `(\w+)(?:\s*=\s*|\s+)(.+)` 拆键值：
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

// lookupHost 跨块查找：按序遍历命中块，同名键先见者胜（paramiko 5.0
// `_lookup` 语义：`if key not in options`；identityfile[0] 等价于全局首行）。
// Port 非数字 → 零值（Python int() 异常被外层 except 吞成 {}，全键丢弃）。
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
// ssh_config 解析结果；成功返回去首尾空白内容（Python .strip()）。
// 移植真相源：ask-ops/common.py:194-204。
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
