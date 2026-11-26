// HostSvc 目标机连通性预检（创建会话前）：经 ask-ops MCP 的 probe_host 工具探测。
// SSH 事实（~/.ssh/config 别名/端口/跳板/密钥）全在 ask-ops 侧，bianque 只做转发与
// 结构化降级——探测是帮助不是门禁：任何一层不可用都以 Available=false 收口，不阻塞前端。
package hostdiag

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/cloudwego/eino/components/tool"
	agentkitmcp "github.com/oagentkit/mcpkit/mcp"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/mcpclient"
	"git.enjoye.top/enjoydream/bianque/internal/metrics"
	"git.enjoye.top/enjoydream/bianque/internal/service/session"
	"git.enjoye.top/enjoydream/bianque/tools/serverkit"
	"github.com/oagentkit/goagent-kernel/protocol"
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
	// poolFn 活池 provider（批次一百八十七治理热换面；非 nil 时优先于 pool 字段）
	poolFn func() *agentkitmcp.Pool
	// db/credSource 主机建议聚合源（Suggest 专用；nil=对应源为空，下拉降级自由输入）
	db         *gorm.DB
	credSource CredSourceFn
}

func NewHostSvc(pool *agentkitmcp.Pool) *HostSvc { return &HostSvc{pool: pool} }

// SetPoolProvider 注入活池 provider（组合根 mcpState.pool.Load——治理激活/换面后探测立即用新池）。
func (s *HostSvc) SetPoolProvider(fn func() *agentkitmcp.Pool) { s.poolFn = fn }

// activePool 当前可用池（provider 优先）。
func (s *HostSvc) activePool() *agentkitmcp.Pool {
	if s.poolFn != nil {
		return s.poolFn()
	}
	return s.pool
}

// ValidHost 主机名/IP 白名单判定（与会话入参 HostRe 同源）：host 会作为 MCP 工具的
// 目标参数下发，拒绝空白符/shell 元字符；空串合法（语义=本机）。
func ValidHost(host string) bool {
	return host == "" || session.HostRe.MatchString(host)
}

// InvokeMCPTool service 侧 MCP 只读工具直调唯一骨架（host Probe / credential 连通性测试
// 共用，批次二十八收敛「照 HostSvc.Probe 范式」的手写拷贝）：取工具→空判→InvokableTool
// 断言→调用+计时。失败返回 reason 文案（opLabel 区分「探测/测试」前缀）；argsJSON 由
// 调用方序列化（两路入参构造与序列化错误文案各异）；nil pool 由调用方前置守卫。
//
// ⭐ **按 server + 名字取单个工具**（mcpkit v0.9.0 的 `Pool.Tool`）：此前只能写
// `res.Tools[0]` 这种**位置假设**——Allow 给多个工具时取到的可能是**另一个**工具，
// server 列举部分失败时同样可能取错，而这两种失效都是**静默**的（调用成功、调的是
// 别的工具）。`Pool.Tool` 的「取不到」是**显式错误**。
func InvokeMCPTool(ctx context.Context, pool *agentkitmcp.Pool, opLabel, server, name, argsJSON string) (out string, latencyMS int64, reason string) {
	// 请求侧上下文（批次五十六 B）：自检面调用同样带 caller 进 _meta（审计可辨来源）。
	ctx = mcpclient.WithRequestMeta(ctx, map[string]any{mcpclient.MetaCaller: "selfcheck"})
	// ⚠️ 显式 AllowAll：白名单给了一个名字时不需要 AllowAll（Allow 非空即按名取），
	// 但**空 allow 在 mcpkit v0.9.0 起 = 不授予任何工具**——这里给的是具体名字，
	// 故用 ToolSpecFor（Allow 非空 ⇒ AllowAll=false，语义不变）。
	inv0, terr := pool.Tool(ctx, server, name)
	if terr != nil {
		// 取不到：区分「server 级失败」与「工具不存在」——两者处置不同（前者是
		// 连不上，后者是没装/没开）。
		return "", 0, opLabel + "取工具失败: " + terr.Error()
	}
	inv, ok := inv0.(tool.InvokableTool)
	if !ok {
		return "", 0, name + " 不可调用"
	}
	start := time.Now()
	var err error
	out, err = inv.InvokableRun(ctx, argsJSON)
	latencyMS = time.Since(start).Milliseconds()
	if err != nil {
		return "", latencyMS, opLabel + "调用失败: " + err.Error()
	}
	// structuredContent 客户端校验（批次一百一十一）：仅注册表在册工具生效；
	// 漂移只计数不阻断——text 镜像谓词兜底仍成立。
	if schema, ok := serverkit.OutputSchema(server, name); ok {
		if verr := protocol.ValidateStructured(schema, out); verr != nil {
			metrics.ObserveToolSchemaViolation(server, name)
		}
	}
	return out, latencyMS, ""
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
	if s == nil || s.activePool() == nil {
		return HostProbe{Reason: "MCP 未启用，无法探测"}
	}
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()

	args, _ := json.Marshal(map[string]string{"host": strings.TrimSpace(host)})
	raw, latencyMS, reason := InvokeMCPTool(ctx, s.activePool(), "探测", probeToolServer, probeToolName, string(args))
	if reason != "" {
		return HostProbe{Reason: reason}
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
		LatencyMS: latencyMS,
	}
}

// parseProbeResult 解析 MCP 工具返回（structuredContent 优先，text 内层/直接内层
// 兜底）——信封骨架单源 protocol.PayloadCandidates（批次二十八信封骨架+一百零八
// structured 主通道），契约谓词（local/reachable 键判别）留在本处。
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
	for _, cand := range protocol.PayloadCandidates(raw, false) {
		if r, ok := try(cand); ok {
			return r, true
		}
	}
	return probeToolResult{}, false
}

// String 便于日志。
func (p HostProbe) String() string {
	return fmt.Sprintf("available=%t local=%t reachable=%t reason=%q latency=%dms",
		p.Available, p.Local, p.Reachable, p.Reason, p.LatencyMS)
}
