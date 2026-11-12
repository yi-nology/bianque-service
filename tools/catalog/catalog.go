// Package catalog 是 bianque-tools 的 server 注册表——唯一的组合根与扩展点。
//
// 新增一个 server 只需三步：
//  1. 在 servers/<name> 实现 Register(*serverkit.Registrar)；
//  2. 在下方 All() 登记一条 Spec；
//  3. （可选）登记 SelfChecks 自检项（tools_registered/ssh_config_dir 为公共项，免登记）。
//
// manifest（治理清单）、selfcheck（健康自检）、cmd（子命令分发）全部消费本注册表，
// 不存在第二处需要同步的地方。显式登记而非 init() 自注册：依赖方向恒为
// catalog → server 包（server 包不反向 import catalog，避免测试期成环），全表可 grep。
//
// Name 与 InfoName 分离：Name 是子命令名/bianque conf mcp.servers 键/manifest name
// （治理键）；InfoName 是 MCP serverInfo.name。
package catalog

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"git.enjoye.top/enjoydream/bianque/tools/serverkit"
	"git.enjoye.top/enjoydream/bianque/tools/servers/a2ax"
	"git.enjoye.top/enjoydream/bianque/tools/servers/askops"
	"git.enjoye.top/enjoydream/bianque/tools/servers/browserops"
	"git.enjoye.top/enjoydream/bianque/tools/servers/datasources"
	"git.enjoye.top/enjoydream/bianque/tools/servers/decisionx"
	"git.enjoye.top/enjoydream/bianque/tools/servers/kbx"
	"git.enjoye.top/enjoydream/bianque/tools/servers/scriptx"
	"git.enjoye.top/enjoydream/bianque/tools/servers/securityx"
	"git.enjoye.top/enjoydream/bianque/tools/servers/sysprobe"
	"git.enjoye.top/enjoydream/bianque/tools/servers/terminalx"
	"git.enjoye.top/enjoydream/bianque/tools/servers/upgradeassessor"
)

// Check 单项自检（selfcheck 子命令消费）：Run 返回 ok 与人读 detail。
type Check struct {
	Name string
	Run  func() (ok bool, detail string)
}

// Spec 一个 server 的完整自描述。
type Spec struct {
	Name        string
	InfoName    string
	APIVersion  string
	Description string
	Register    func(*serverkit.Registrar)
	SelfChecks  []Check // 附加自检项；公共项（工具数/ssh config 目录）由 selfcheck 统一提供
}

// all 注册表。APIVersion 对齐各 Python 端 _API_VERSION（无该常量的一律 0.1.0）；
// Description 源自各 server 的 pyproject.toml description，措辞已通用化（AIOps、
// 多发行版），支持面以 platform/ 与各命令表的发行版集合为准。
var all = []Spec{
	{
		Name:        "browser-ops",
		APIVersion:  "0.1.0",
		Description: "Browser automation MCP Server - headless Chromium rendering for SPA content extraction, screenshots and interaction (open/content/screenshot/tabs/close readonly; click/type/eval execute)",
		Register:    browserops.Register,
	},
	{
		Name:        "a2a",
		APIVersion:  "0.1.0",
		Description: "A2A federation bridge MCP Server - delegate tasks to remote A2A agents (agent card discovery + message/send, non-streaming minimal loop)",
		Register:    a2ax.Register,
	},
	{
		Name:        "ask-ops",
		APIVersion:  "0.1.0",
		Description: "AIOps 智能问答 MCP Server - 运维实时状态采集工具（性能/日志/进程/端口，单 agent 独立部署）",
		Register:    askops.Register,
	},
	{
		Name:        "terminal-assistant",
		APIVersion:  "0.1.0",
		Description: "AIOps 终端助手 MCP Server - 通过 SSH 管理 Linux 服务器（支持麒麟/openEuler/UOS 等多发行版）",
		Register:    terminalx.Register,
	},
	{
		Name:        "security-assistant",
		InfoName:    "security-mcp",
		APIVersion:  "0.1.0",
		Description: "AIOps 安全代理 MCP Server - Linux 主机只读安全数据采集工具（支持麒麟等多发行版，12 个 collect/read/grep 工具，单 agent 独立部署）",
		Register:    securityx.Register,
	},
	{
		Name:        "script-assistant",
		APIVersion:  "0.1.0",
		Description: "AIOps 运维脚本 MCP Server - 目标机全量环境采集工具（单 agent 独立部署）",
		Register:    scriptx.Register,
	},
	{
		Name:        "upgrade-assessor",
		APIVersion:  "0.1.0",
		Description: "AIOps 升级评估 MCP Server - Linux OS 升级评估采集工具（支持麒麟/RHEL 系/Debian 系，单 agent 独立部署）",
		Register:    upgradeassessor.Register,
	},
	{
		Name:        "sysprobe",
		APIVersion:  "0.1.0",
		Description: "主机确定性巡检分析器 MCP Server - 模板化只读采集+阈值判定产出结构化 findings（发现靠代码，LLM 只解释；单 agent 独立部署）",
		Register:    sysprobe.Register,
	},
	{
		Name:        "datasources",
		APIVersion:  "0.1.0",
		Description: "声明式数据源 MCP Server - Prometheus/Alertmanager/夜莺/Loki/Elasticsearch/n8n 只读查询（BQ_DATASOURCES_CONFIG 声明；未配置=工具报未配置）",
		Register:    datasources.Register,
		SelfChecks: []Check{
			// health 语义：哪些源已配置只进 detail，ok 恒 true（未配置合法，工具调用时如实报）。
			{Name: "datasources_configured", Run: func() (bool, string) {
				srcs := datasources.ConfiguredSources()
				if len(srcs) == 0 {
					return true, "none"
				}
				return true, strings.Join(srcs, ",")
			}},
		},
	},
	{
		Name:        "decisionx",
		APIVersion:  "0.1.0",
		Description: "决策模型 MCP Server - System One 协议（Jev 托管 / Laya 自托管等非自回归决策模型）的 choice/score/noul 三原语判定：一次前向 pass 答完所有题，带概率分布与校准置信度（BQ_DECISION_BASE_URL 声明；未配置=工具报未配置）",
		Register:    decisionx.Register,
		SelfChecks: []Check{
			// health 语义：端点是否已配置只进 detail，ok 恒 true（未配置合法，工具调用时如实报）。
			// **不谎报可达**：端口通 ≠ 凭证可用——端点可用性要真调用才知道，自检不做假绿。
			{Name: "decision_configured", Run: func() (bool, string) {
				_, detail := decisionx.Configured()
				return true, detail
			}},
		},
	},
	{
		Name:        "knowledge-base",
		APIVersion:  "0.1.0",
		Description: "AIOps 知识库 MCP server：RAGFlow 检索，供 智能问答Agent/知识库维护Agent 检索判读规则与故障案例",
		Register:    kbx.Register,
		SelfChecks: []Check{
			// health 语义：KB_API_KEY 是否非空只进 detail，ok 恒 true（不设 key 合法）。
			{Name: "kb_api_key_set", Run: func() (bool, string) {
				return true, fmt.Sprintf("%t", os.Getenv("KB_API_KEY") != "")
			}},
		},
	},
}

// All 返回全部 server（注册表序）。
func All() []Spec { return all }

// Get 按 Name 取 Spec。
func Get(name string) (Spec, bool) {
	for _, s := range all {
		if s.Name == name {
			return s, true
		}
	}
	return Spec{}, false
}

// Known 报告 name 是否已登记。
func Known(name string) bool {
	_, ok := Get(name)
	return ok
}

// Names 返回全部 Name（字典序；main 的未知子命令提示与测试断言用）。
func Names() []string {
	out := make([]string, 0, len(all))
	for _, s := range all {
		out = append(out, s.Name)
	}
	slices.Sort(out)
	return out
}
