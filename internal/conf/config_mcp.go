// MCP server 配置面（自 config.go 拆出）：MCPServer/MCPAuth 严格解析（未知键拒载）、
// 并发档解析与装配引用展开（env 可移植化）。
package conf

import (
	"log"
	"os"
	"strings"

	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/logging"
	"gopkg.in/yaml.v3"
)

// 决策端点的子进程环境变量名（与 tools/servers/decisionx 的读取侧同名）。
const (
	decisionEnvBaseURL = "BQ_DECISION_BASE_URL"
	decisionEnvModel   = "BQ_DECISION_MODEL"
)

// MCPServer 对应 agentkit mcp.ServerConfig 的装配输入。
type MCPServer struct {
	Enabled *bool    `yaml:"enabled"` // 缺省 true；本机未部署该 server 时置 false
	Command []string `yaml:"command"`
	CWD     string   `yaml:"cwd"`
	Env     []string `yaml:"env"`     // 纯名=透传进程 env，KEY=VALUE=字面注入
	Timeout Duration `yaml:"timeout"` // 建连 + Initialize 超时（调用超时统一走 mcp.tool_timeout）
	// Concurrency url 模式并发档覆盖（批次五十六）：default/空=跟 mcp.concurrency；
	// serial=整 server 互斥；annotations=注解驱动读读并行；concurrent=全并发
	// （自担风险，仅给自研已知并发安全的 server）。
	Concurrency string `yaml:"concurrency"`
	// OutputBudget per-server 输出预算覆盖（批次五十六 B 结果预算分级）：
	// 0=跟 mcp.output_budget_bytes 全局；负=该 server 关闭预算（自研已知小输出）。
	OutputBudget int `yaml:"output_budget_bytes"`
	// Auth OAuth2 授权配置（批次五十六 C，仅 url 模式生效；nil=不启用）。
	// 授权码+PKCE，浏览器环节由控制台承担（回调=平台固定端点）；client_secret
	// 支持 $ENV 引用（启动展开，空展开=拒载——密钥不落配置文件纪律）。
	Auth *MCPAuth `yaml:"auth"`
	// Credentials 凭证引用（凭证平面）：条目 "type:*"（该类型全部 enabled 实例）或 "type:name"；
	// 缺省=不注入任何凭证（安全默认）。boot 时由 Stager 物化（spec §7）。
	Credentials []string `yaml:"credentials"`
	// URL HTTP（streamable）传输端点；与 command 二选一，都配/都空启动即败。
	URL string `yaml:"url"`
	// Headers HTTP 请求头（如 Authorization: Bearer ...），仅 url 模式生效；
	// 值支持 $VAR / ${VAR} 环境变量展开（空展开=丢弃该头并告警，头值不落日志）。
	Headers map[string]string `yaml:"headers"`
	// Selfcheck 是否参与 /health 的 mcp-tools 自检（selfcheck_health 逐 server 跑
	// `<binary> selfcheck <server>`）。nil=缺省参与；第三方 MCP 二进制（如 k8sgpt
	// serve --mcp）没有该子命令——置 false 跳过，可用性降级为 tools/list 懒探测。
	Selfcheck *bool `yaml:"selfcheck"`
	// FromPack 声明来源包（批次五十三：包携带 MCP 定义经 EffectiveMCPServers 注入；
	// 运行时诊断字段不落配置文件）。空=conf 原生条目。禁用日志对包条目静默——
	// 装包未激活是常态而非告警。
	FromPack string `yaml:"-" json:"-"`
}

// DoSelfcheck 缺省参与自检（三态 nil=是）。
func (m MCPServer) DoSelfcheck() bool { return m.Selfcheck == nil || *m.Selfcheck }

// IsEnabled 缺省启用。
func (m MCPServer) IsEnabled() bool { return m.Enabled == nil || *m.Enabled }

// mcpServerKeys MCPServer 合法配置键白名单（FromPack 是运行时诊断字段不落配置，不入列）。
var mcpServerKeys = map[string]struct{}{
	"enabled": {}, "command": {}, "cwd": {}, "env": {}, "timeout": {},
	"concurrency": {}, "output_budget_bytes": {}, "auth": {}, "credentials": {},
	"url": {}, "headers": {}, "selfcheck": {},
}

// MCPAuth OAuth2 授权配置（批次五十六 C；仅 url 模式）。
type MCPAuth struct {
	Type         string   `yaml:"type"`          // 恒 "oauth2"（其他值拒载——授权码+PKCE 单形态）
	ClientID     string   `yaml:"client_id"`     // 空=依赖 IdP DCR（动态注册）
	ClientSecret string   `yaml:"client_secret"` // 支持 $ENV 引用；DCR+公开客户端可空
	Scopes       []string `yaml:"scopes"`
	MetadataURL  string   `yaml:"metadata_url"` // 空=从 base URL .well-known 发现
}

// mcpAuthKeys MCPAuth 合法键白名单。
var mcpAuthKeys = map[string]struct{}{
	"type": {}, "client_id": {}, "client_secret": {}, "scopes": {}, "metadata_url": {},
}

// UnmarshalYAML 严格校验（与 MCPServer 同纪律）。
func (a *MCPAuth) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(value.Content); i += 2 {
			key := value.Content[i].Value
			if _, ok := mcpAuthKeys[key]; !ok {
				return ekiterrors.Newf("mcp.servers.auth: 未知配置键 %q（合法键: type/client_id/client_secret/scopes/metadata_url）", key)
			}
		}
	}
	type plain MCPAuth
	if err := value.Decode((*plain)(a)); err != nil {
		return err
	}
	if a.Type != "oauth2" {
		return ekiterrors.Newf("mcp.servers.auth: type 仅支持 oauth2（授权码+PKCE），得 %q", a.Type)
	}
	return nil
}

// UnmarshalYAML 严格校验（批次五十六，对标 ZCode 严格 schema 未知键拒载）：拼错的
// 键静默忽略会以「看似生效实则缺省」的形态潜伏（如 concurrency 拼错永远串行），
// 未知键启动即拒。并发档非法值同处拒载。
func (m *MCPServer) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(value.Content); i += 2 {
			key := value.Content[i].Value
			if _, ok := mcpServerKeys[key]; !ok {
				return ekiterrors.Newf("mcp.servers: 未知配置键 %q（合法键: enabled/command/cwd/env/timeout/concurrency/output_budget_bytes/credentials/url/headers/selfcheck）", key)
			}
		}
	}
	type plain MCPServer
	if err := value.Decode((*plain)(m)); err != nil {
		return err
	}
	switch m.Concurrency {
	case "", "default", "serial", "annotations", "concurrent":
	default:
		return ekiterrors.Newf("mcp.servers: 非法 concurrency %q（合法值: default/serial/annotations/concurrent）", m.Concurrency)
	}
	return nil
}

// EffectiveMCPConcurrency 解析 url server 生效并发档：per-server 覆盖全局，
// 缺省 serial（批次五十三语义——k8sgpt 类上游并发缺陷保守档）。
func EffectiveMCPConcurrency(servers map[string]MCPServer, global, server string) string {
	if s, ok := servers[server]; ok && s.Concurrency != "" && s.Concurrency != "default" {
		return s.Concurrency
	}
	if global == "" {
		return "serial"
	}
	return global
}

// expandMCPRefs MCP 装配引用展开（config 可移植化）：mcp.servers 的 command argv 与
// env 的 VALUE 支持 $VAR / ${VAR} 环境引用——机器特定路径（如工具面二进制位置）不再
// 入库，BQ_TOOLS_BIN 一处声明、etc 里只写引用。展开发生在 env 覆盖之后（BQ_* 注入
// 先落地再解析引用）；仅处理 enabled 的 server（站点可选集成的 disabled 项保留原样，
// 不产生未设变量的告警噪音）。展开为空且原值含 "$" 的 argv 元素 → 该 server 整体
// 剔除并告警（不阻断启动：本机未装工具面时演示仍可起，缺失在 /health 与首次诊断显形）；
// env 条目展开为空 → 剔除该条目（子进程用自身缺省）。纯名 env 条目（白名单透传）不展开。
func expandMCPRefs(c *Config) {
	var dropped []string
	for name, sc := range c.MCP.Servers {
		if !sc.IsEnabled() {
			continue
		}
		changed := false
		if len(sc.Command) > 0 {
			cmd := make([]string, 0, len(sc.Command))
			drop := false
			for _, a := range sc.Command {
				ex := os.ExpandEnv(a)
				if ex == "" && strings.Contains(a, "$") {
					logging.For("conf").Warnf("MCP server %s: command %q 环境变量展开为空（env 未设置？），该 server 已剔除", name, a)
					dropped = append(dropped, name)
					drop = true
					break
				}
				cmd = append(cmd, ex)
			}
			if drop {
				delete(c.MCP.Servers, name)
				continue
			}
			sc.Command = cmd
			changed = true
		}
		if len(sc.Env) > 0 {
			env := make([]string, 0, len(sc.Env))
			for _, e := range sc.Env {
				k, v, hasEq := strings.Cut(e, "=")
				if !hasEq {
					// 决策端点自动注入：声明了 BQ_DECISION_BASE_URL 白名单（纯名）
					// 的 server（如 decisionx 工具面）在**进程 env 没有该变量**时，
					// 改用平台配置的 decision.base_url 注入 —— 同一个端点不必在
					// conf 段与子进程 env 各配一次（两处配不一致 ⇒ 工具面问的端点
					// 与路由用的端点不是同一个，属最难查的一类漂移）。
					// 进程 env 里已显式设过 ⇒ 以运维显式值为准，不覆盖。
					if e == decisionEnvBaseURL && os.Getenv(decisionEnvBaseURL) == "" && c.Decision.DecisionConfigured() {
						env = append(env, decisionEnvBaseURL+"="+c.Decision.BaseURL)
						continue
					}
					if e == decisionEnvModel && os.Getenv(decisionEnvModel) == "" && c.Decision.Model != "" {
						env = append(env, decisionEnvModel+"="+c.Decision.Model)
						continue
					}
					env = append(env, e)
					continue
				}
				ex := os.ExpandEnv(v)
				if ex == "" && strings.Contains(v, "$") {
					logging.For("conf").Warnf("MCP server %s: env %s 展开为空，条目剔除", name, k)
					continue
				}
				env = append(env, k+"="+ex)
			}
			sc.Env = env
			changed = true
		}
		if changed {
			c.MCP.Servers[name] = sc
		}
	}
	if len(dropped) > 0 {
		c.MCP.Dropped = dropped
		log.Printf("[ERROR] MCP 工具面装配不完整：%d 个 enabled server 因环境变量展开为空被剔除（%s）——专家将无采集工具可用，诊断报告会显性标注缺失。修复：export BQ_TOOLS_BIN=<bianque-tools 可执行文件>（或对应 server 的引用变量）后重启",
			len(dropped), strings.Join(dropped, "、"))
	}
}
