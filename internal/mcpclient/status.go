// per-server 连接态探针（批次五十六 B，对标 ZCode /mcp status 的结构化状态行：
// contracts mcp.port.ts:104-126 status/transport/toolCount/error/failureKind）。
// 惰性语义：探活走协议 ping（agentkit v0.10.20 独立 5s 预算），未建连返回 unknown
// 而非强拉建连——清单页不触发批量建连（此前 PingHealth 全量 tools/list 实测的开销
// 只留给 /health 聚合），避免「打开页面=唤醒全部 server」的副作用。
package mcpclient

import (
	"context"
	"errors"
	"strings"
	"time"

	agentkitmcp "github.com/oagentkit/mcpkit/mcp"
)

// ServerStatus 单 server 连接态快照。
type ServerStatus struct {
	// Status connected|failed|unknown（unknown=懒建连未首次使用，不算失败）。
	Status string
	// LastError 最近探活错误原文（failed 时非空；页面内联展示免登机）。
	LastError string
	// FailureKind failed 归类：timeout|connection|protocol|unknown。
	FailureKind string
	// ToolCount 目录实列工具数（未建连=0；注解表随目录同源，v0.10.19）。
	ToolCount int
	// Risks 工具风险级（注解推导 name→level；空=未建连或 server 未列举）。
	Risks map[string]string
	// AuthURL authorization_required 时的在途授权 URL（OAuthManager 产出；
	// 控制台「需要授权」按钮跳转落点）。
	AuthURL string
	// Err 原始探测错误（探针消费方——OAuthManager——据此识别授权必需形态）。
	Err error
	// CheckedAt 探测时刻。
	CheckedAt time.Time
}

// ProbeServerStatus 探测单 server 连接态（池不可达容错：pool nil → unknown）。
func ProbeServerStatus(ctx context.Context, pool *agentkitmcp.Pool, server string) ServerStatus {
	st := ServerStatus{Status: "unknown", CheckedAt: time.Now()}
	if pool == nil {
		return st
	}
	if hints := pool.Hints(server); len(hints) > 0 {
		st.ToolCount = len(hints)
		st.Risks = make(map[string]string, len(hints))
		for name, h := range hints {
			st.Risks[name] = h.RiskLevel()
		}
	}
	err := pool.PingServer(ctx, server)
	switch {
	case err == nil:
		st.Status = "connected"
	case errors.Is(err, agentkitmcp.ErrNotConnected):
		// 懒建连模型正常态：该 server 尚未被任何调用触发过
	default:
		st.Status = "failed"
		st.LastError = err.Error()
		st.FailureKind = ClassifyFailure(err)
		st.Err = err
	}
	return st
}

// ProbeServerStatusDial 需要真实建连的探测（OAuth server 专用——授权必需态只有
// 真正 Initialize 撞上 401 才能暴露；其余 server 走 ProbeServerStatus 惰性形态）。
// 池对 OAuth 必需错误直通（agentkit v0.10.22 不进部分失败容忍），错误原样带回
// 供 OAuthManager.HandleAuthRequired 识别。
func ProbeServerStatusDial(ctx context.Context, pool *agentkitmcp.Pool, server string) ServerStatus {
	st := ServerStatus{Status: "failed", CheckedAt: time.Now()}
	if pool == nil {
		st.Status = "unknown"
		return st
	}
	if hints := pool.Hints(server); len(hints) > 0 {
		st.ToolCount = len(hints)
		st.Risks = make(map[string]string, len(hints))
		for name, h := range hints {
			st.Risks[name] = h.RiskLevel()
		}
	}
	// agentkit v0.11：Pool.Tools 返回 ToolsResult——被容忍的 server 级失败进
	// Failed（err 只剩调用方取消类），探测面须两者并判，否则死 server 误报 connected。
	res, err := pool.Tools(ctx, []agentkitmcp.ToolSpec{ToolSpecAllFor(server)})
	probeErr := err
	if probeErr == nil {
		if ferr, ok := res.Failed[server]; ok {
			probeErr = ferr
		}
	}
	switch probeErr {
	case nil:
		st.Status = "connected"
		if st.ToolCount == 0 {
			st.ToolCount = len(pool.Hints(server))
			for name, h := range pool.Hints(server) {
				if st.Risks == nil {
					st.Risks = map[string]string{}
				}
				st.Risks[name] = h.RiskLevel()
			}
		}
	default:
		st.LastError = probeErr.Error()
		st.FailureKind = ClassifyFailure(probeErr)
		st.Err = probeErr
	}
	return st
}

// ClassifyFailure 探活失败归类（错误文本关键词，与自愈判定同源形态）。仅供控制台
// failure_kind 标签展示，无控制流消费方，故按批次三百四十八只收「明显过宽」的匹配词，
// 不做结构性改造。
//
// 收紧两处（批次三百四十八）：
//   - 裸 "connect" 会命中 disconnected / connection pool exhausted / connect timeout
//     等与「连不上」无关的形态。已有 "connection refused" / "no such host" /
//     "unreachable" 覆盖真实建连失败，裸词属纯噪声。
//   - 裸 "json" 会命中任何含该子串的文本（MCP server 名、工具描述里出现 json 即判
//     protocol）。改为与 unmarshal 并列的 "unmarshal" 单词 + "json:" / "json unmarshal"
//     这类解码失败惯用形态。
func ClassifyFailure(err error) string {
	if err == nil {
		return ""
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "timeout") || strings.Contains(msg, "deadline"):
		return "timeout"
	case strings.Contains(msg, "connection refused") || strings.Contains(msg, "no such host") ||
		strings.Contains(msg, "unreachable") || strings.Contains(msg, "no route to host") ||
		strings.Contains(msg, "all connection attempts failed"):
		return "connection"
	case strings.Contains(msg, "protocol") || strings.Contains(msg, "unmarshal") ||
		strings.Contains(msg, "json:") || strings.Contains(msg, "json unmarshal"):
		return "protocol"
	default:
		return "unknown"
	}
}
