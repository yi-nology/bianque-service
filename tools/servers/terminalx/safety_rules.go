// 安全门规则外置：AIOPS_SAFETY_RULES 指向 YAML 规则文件时，替换内置默认规则集。
//
// 语义（宁可失守于「明示」、不失守于「意外」）：
//   - env 未设 → 内置默认（与 Python 版逐字一致的 6+4 正则与三张 action 集）；
//   - 文件加载/解析/正则编译任一失败 → stderr 告警并回退内置默认（fail-safe）；
//   - 文件合法 → **整体替换**规则集（缺省段落=空集合）；但 blacklist 缺失或为空
//     视为非法（拒绝加载）——安全门不允许被一份残缺配置静默关掉；
//   - 加载时机：进程启动 init 一次（与 AIOPS_SAFETY_RULES 同属进程启动快照类 env）。
//
// 文件形态（见 examples/safety-rules.yaml）：
//
//	blacklist: ['<regex>', ...]     # 必填非空；re.search 语义，匹配前先 normalizeForMatch
//	high_risk:  ['<regex>', ...]    # 命中即 high，压过 action 分级
//	actions:                        # 三张精确匹配集合（大小写敏感）；缺省段落=空
//	  medium: [...] ; high: [...] ; low: [...]
package terminalx

import (
	"fmt"
	"os"
	"regexp"

	"gopkg.in/yaml.v3"
)

// safetyRulesEnv 规则文件路径环境变量。
const safetyRulesEnv = "AIOPS_SAFETY_RULES"

func init() { loadExternalSafetyRules() }

// loadExternalSafetyRules 按 env 指引加载外部规则；任何失败回退内置默认并 stderr 告警。
func loadExternalSafetyRules() {
	path := os.Getenv(safetyRulesEnv)
	if path == "" {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		safetyWarnf("safety rules: 读取 %s 失败: %v（使用内置默认规则）", path, err)
		return
	}
	var spec struct {
		Blacklist []string `yaml:"blacklist"`
		HighRisk  []string `yaml:"high_risk"`
		Actions   struct {
			Medium []string `yaml:"medium"`
			High   []string `yaml:"high"`
			Low    []string `yaml:"low"`
		} `yaml:"actions"`
	}
	if err := yaml.Unmarshal(data, &spec); err != nil {
		safetyWarnf("safety rules: 解析 %s 失败: %v（使用内置默认规则）", path, err)
		return
	}
	if len(spec.Blacklist) == 0 {
		safetyWarnf("safety rules: %s 的 blacklist 缺失或为空，拒绝加载（使用内置默认规则）", path)
		return
	}
	rs := &ruleSet{
		medium: newActionSet(spec.Actions.Medium...),
		high:   newActionSet(spec.Actions.High...),
		low:    newActionSet(spec.Actions.Low...),
	}
	for _, pattern := range spec.Blacklist {
		re, err := regexp.Compile(pattern)
		if err != nil {
			safetyWarnf("safety rules: %s blacklist 正则编译失败 %q: %v（使用内置默认规则）", path, pattern, err)
			return
		}
		rs.blacklist = append(rs.blacklist, re)
	}
	for _, pattern := range spec.HighRisk {
		re, err := regexp.Compile(pattern)
		if err != nil {
			safetyWarnf("safety rules: %s high_risk 正则编译失败 %q: %v（使用内置默认规则）", path, pattern, err)
			return
		}
		rs.highRisk = append(rs.highRisk, re)
	}
	activeRules = rs
	safetyWarnf("safety rules: 已加载外部规则 %s（blacklist=%d high_risk=%d）", path, len(rs.blacklist), len(rs.highRisk))
}

// safetyWarnf 安全门告警：只写 stderr（stdout 是 MCP JSON-RPC 通道，生死攸关）。
func safetyWarnf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "terminalx: "+format+"\n", args...)
}

// resetSafetyRules 测试辅助：恢复内置默认并清除 env。
func resetSafetyRules() {
	_ = os.Unsetenv(safetyRulesEnv)
	activeRules = defaultRuleSet()
}
