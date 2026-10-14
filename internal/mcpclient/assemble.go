// MCP server 装配：conf 声明 → agentkit 连接配置（纯函数，可单测）。
// stdio（command）与 HTTP（url）互斥；CWD 包装、env 合并、$ENV 头展开都在此收口。
package mcpclient

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/mark3labs/mcp-go/client/transport"

	"git.enjoye.top/enjoydream/agentkit/mcp"
	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/ekit/observability/logx"
)

// log 装配期告警（与 main.go 同款 logx 实例）。
// 安全约束：headers 的值/展开值绝不落日志，只记键名与原值长度。
var log = logx.NewSlogLogger("bianque")

// BuildServerConfig 装配单个 server。envExtra 为凭证 staging 产出的 KEY=VALUE 追加项
// （仅 stdio 有意义；url 模式凭证走 headers，注入式凭证显式拒绝）。oauth 为变参
// 装配钩子（批次五十六 C）：OAuthHooks{RedirectURI, Tokens} 非空且 conf 带 auth 段
// 时启用 OAuth 客户端；conf 带 auth 但钩子缺失=装配不支持，fail-fast。
type OAuthHooks struct {
	RedirectURI string                                   // 授权回调绝对 URL（<外网前缀>/api/v1/mcp/oauth/callback）
	Tokens      func(server string) transport.TokenStore // 密封 DB store 工厂
}

func BuildServerConfig(name string, sc conf.MCPServer, envExtra []string, oauth ...OAuthHooks) (mcp.ServerConfig, error) {
	command, url := sc.Command, strings.TrimSpace(sc.URL)
	switch {
	case len(command) > 0 && url != "":
		return mcp.ServerConfig{}, fmt.Errorf("MCP server %s: command 与 url 互斥，只配其一", name)
	case len(command) == 0 && url == "":
		return mcp.ServerConfig{}, fmt.Errorf("MCP server %s: 缺少 command 或 url 之一", name)
	case url != "":
		// url 模式禁 env 注入（到不了远端进程）；凭证引用本身放行=files-only 物化
		//（批次三百四十：staging 文件供宿主 sidecar 消费，如 k8sgpt 集群变体的
		// kubeconfig——调用方装配层负责物化，本函数只管传输面语义）。
		if len(envExtra) > 0 {
			return mcp.ServerConfig{}, fmt.Errorf("MCP server %s: url 传输不支持 env 注入（凭证走 files-only 物化，密钥请放 headers 的 $ENV 引用）", name)
		}
		headers := make(map[string]string, len(sc.Headers))
		for k, v := range sc.Headers {
			expanded := os.ExpandEnv(v)
			if expanded == "" {
				log.Warnf("MCP server %s 头 %s 环境变量展开为空，已丢弃（原值长度 %d）", name, k, len(v))
				continue
			}
			headers[k] = expanded
		}
		out := mcp.ServerConfig{Name: name, URL: url, Headers: headers, Timeout: timeoutOr(sc.Timeout, 30*time.Second)}
		if sc.Auth != nil {
			// OAuth（批次五十六 C）：client_secret $ENV 展开纪律同 headers；
			// TokenStore 由装配钩子提供（缺钩子=fail-fast，避免静默落内存 store）。
			var hooks OAuthHooks
			if len(oauth) > 0 {
				hooks = oauth[0]
			}
			if hooks.RedirectURI == "" || hooks.Tokens == nil {
				return mcp.ServerConfig{}, fmt.Errorf("MCP server %s: auth 配置需要 OAuth 装配钩子（RedirectURI/Tokens）", name)
			}
			secret := os.ExpandEnv(sc.Auth.ClientSecret)
			if sc.Auth.ClientSecret != "" && secret == "" {
				return mcp.ServerConfig{}, fmt.Errorf("MCP server %s: auth.client_secret $ENV 展开为空（密钥不落配置文件纪律）", name)
			}
			out.OAuth = &mcp.OAuthClientConfig{
				ClientID:     sc.Auth.ClientID,
				ClientSecret: secret,
				Scopes:       sc.Auth.Scopes,
				MetadataURL:  sc.Auth.MetadataURL,
				RedirectURI:  hooks.RedirectURI,
				TokenStore:   hooks.Tokens(name),
			}
		}
		return out, nil
	default:
		// 无 CWD：argv 原样透传、不经 shell 直 exec（与迁移前 main.go 行为一致）——
		// 参数含空格/引号/$VAR/glob/反引号时不会被 sh -c 重解析分裂或展开。
		cmd := command
		if sc.CWD != "" {
			// 有 CWD：sh -c 包装（agentkit ServerConfig 无 CWD 字段）。
			// 行为增强：原 main.go 未对 CWD 转义（cd %s 直拼），现补 shellQuote——
			// CWD 含空格/引号/shell 元字符时不再逃逸 sh -c 包装；参数经 joinArgs 全转义。
			cmd = []string{"/bin/sh", "-c", fmt.Sprintf("cd %s && exec %s", shellQuote(sc.CWD), joinArgs(command))}
		}
		return mcp.ServerConfig{
			Name: name, Command: cmd,
			Env:     append(append([]string{}, sc.Env...), envExtra...),
			Timeout: timeoutOr(sc.Timeout, 30*time.Second),
		}, nil
	}
}

// timeoutOr 取配置超时；未配置（<=0）用缺省值。
func timeoutOr(d conf.Duration, def time.Duration) time.Duration {
	if d.Std() > 0 {
		return d.Std()
	}
	return def
}

// shellQuote 单引号包裹 + 内嵌单引号转义（'\”），用于 CWD 等单个字符串的 sh 转义。
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// joinArgs 将参数列表拼接为可交给 sh -c 的串（每段经 shellQuote 单源转义——
// 此前转义逻辑在本函数内联抄了一份，两处漂移风险）。
func joinArgs(args []string) string {
	parts := make([]string, len(args))
	for i, a := range args {
		parts[i] = shellQuote(a)
	}
	return strings.Join(parts, " ")
}
