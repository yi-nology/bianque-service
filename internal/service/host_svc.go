// HostSvc 目标机连通性预检（创建会话前）：经 ask-ops MCP 的 probe_host 工具探测。
// SSH 事实（~/.ssh/config 别名/端口/跳板/密钥）全在 ask-ops 侧，bianque 只做转发与
// 结构化降级——探测是帮助不是门禁：任何一层不可用都以 Available=false 收口，不阻塞前端。
package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	agentkitmcp "git.enjoye.top/enjoydream/agentkit/mcp"
	"github.com/cloudwego/eino/components/tool"
)

// probeToolServer / probeToolName 承载探测的 MCP server 与工具名。
const (
	probeToolServer = "ask-ops"
	probeToolName   = "probe_host"
	probeTimeout    = 15 * time.Second // ask-ops 侧 TCP 探测默认 5s + ssh 探测 10s，留出信封开销
)

// HostProbe 探测结论（handler → 前端的语义形态）。
type HostProbe struct {
	Available bool   // 探测服务本身可用（false 时 Reachable 无意义）
	Local     bool   // host 指向服务本机（采集走本地 subprocess）
	Reachable bool   // SSH 可达
	Reason    string // 不可达/不可用原因（可达为空）
	LatencyMS int64
}

// probeToolResult ask-ops probe_host 的结构化返回（信封内层 JSON）。
type probeToolResult struct {
	Local     bool   `json:"local"`
	Reachable bool   `json:"reachable"`
	Reason    string `json:"reason"`
	Host      string `json:"host"`
}

type HostSvc struct {
	pool *agentkitmcp.Pool
}

func NewHostSvc(pool *agentkitmcp.Pool) *HostSvc { return &HostSvc{pool: pool} }

// ValidHost 主机名/IP 白名单判定（与会话入参 hostRe 同源）：host 会作为 MCP 工具的
// 目标参数下发，拒绝空白符/shell 元字符；空串合法（语义=本机）。
func ValidHost(host string) bool {
	return host == "" || hostRe.MatchString(host)
}

// Probe 预检目标机。全链降级：pool 未装配 / server 建连失败 / 工具缺失 / 返回不可解析
// 均返回 Available=false + 原因（HTTP 仍 200）——前端显示"无法探测"而非报错。
// host 白名单与会话路径同标准（此前 probe 完全不校验，任意字符串可驱动服务端向
// 内网任意目标发起探测——同一注入面两套标准）。
func (s *HostSvc) Probe(ctx context.Context, host string) HostProbe {
	// 白名单校验必须最先做：注入面防护不得依赖 MCP 是否装配（否则关闭 MCP 的部署
	// 对非法 host 静默放行语义），也不得被 nil-pool 降级短路。
	if h := strings.TrimSpace(host); !ValidHost(h) {
		return HostProbe{Reason: "主机名/IP 非法：仅允许字母数字与 . _ -（防注入字符下发到探测工具）"}
	}
	if s == nil || s.pool == nil {
		return HostProbe{Reason: "MCP 未启用，无法探测"}
	}
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()

	tools, err := s.pool.Tools(ctx, []agentkitmcp.ToolSpec{{Server: probeToolServer, Allow: []string{probeToolName}}})
	if err != nil {
		return HostProbe{Reason: "探测服务不可用: " + err.Error()}
	}
	if len(tools) == 0 {
		return HostProbe{Reason: probeToolServer + " 未启用或缺少 " + probeToolName + " 工具"}
	}
	inv, ok := tools[0].(tool.InvokableTool)
	if !ok {
		return HostProbe{Reason: probeToolName + " 不可调用"}
	}

	args, _ := json.Marshal(map[string]string{"host": strings.TrimSpace(host)})
	start := time.Now()
	raw, err := inv.InvokableRun(ctx, string(args))
	if err != nil {
		return HostProbe{Reason: "探测调用失败: " + err.Error()}
	}
	res, ok := parseProbeResult(raw)
	if !ok {
		return HostProbe{Reason: "探测返回不可解析"}
	}
	return HostProbe{
		Available: true,
		Local:     res.Local,
		Reachable: res.Reachable,
		Reason:    res.Reason,
		LatencyMS: time.Since(start).Milliseconds(),
	}
}

// parseProbeResult 解析 MCP 信封（content[0].text 内层 JSON，兼容直接返回内层形态）——
// 与 executors.parseShellResult 同族契约。
func parseProbeResult(raw string) (probeToolResult, bool) {
	try := func(s string) (probeToolResult, bool) {
		var r probeToolResult
		if err := json.Unmarshal([]byte(s), &r); err != nil {
			return probeToolResult{}, false
		}
		// 无 local/reachable 任何一字段视为非契约形态（防把别的 JSON 误判为探测结果）
		if !strings.Contains(s, "\"local\"") && !strings.Contains(s, "\"reachable\"") {
			return probeToolResult{}, false
		}
		return r, true
	}
	if r, ok := try(raw); ok {
		return r, true
	}
	var env struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal([]byte(raw), &env); err == nil {
		for _, c := range env.Content {
			if c.Text == "" {
				continue
			}
			if r, ok := try(c.Text); ok {
				return r, true
			}
		}
	}
	return probeToolResult{}, false
}

// String 便于日志。
func (p HostProbe) String() string {
	return fmt.Sprintf("available=%t local=%t reachable=%t reason=%q latency=%dms",
		p.Available, p.Local, p.Reachable, p.Reason, p.LatencyMS)
}
