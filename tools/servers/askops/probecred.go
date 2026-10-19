// probe_credential：SSH 凭证的**真认证**连通性探活（凭证平面「测试」按钮的
// 执行面）。
//
// 为什么不用 probe_host 顶替：probe_host 只做 TCP 探活（+ 跳板链路），它回答
// 「这台机器端口通吗」，不回答「这把凭证能登上去吗」。凭证测试用 probe_host
// 的后果是**假绿**——私钥写错、密码过期、用户名拼错，TCP 通就报 ok，运维据此
// 认为机器可采集，真跑诊断才炸。
//
// 契约：与 probe_host 同族的「无 error 键」形态——staged/authenticated 恒在，
// host/reason 仅在有值时发（空 host 分支无 host 值）。成功判据由凭证类型
// 声明面给出（ssh.yaml：success_path=authenticated / success_value=true）。
//
// 私钥/口令**不经过工具入参**：入参只有 staging 里的别名（凭证实例名），
// 认证材料始终留在 staging 目录（0600），不外泄到 MCP 调用参数与日志。
package askops

import (
	"context"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"git.enjoye.top/enjoydream/bianque/tools/serverkit"
	"git.enjoye.top/enjoydream/bianque/tools/sshx"
)

// probeAuthFn 真认证探活入口（可注入，测试隔离真实拨号）。
var probeAuthFn = func(host string, timeout int) sshx.ProbeAuthResult {
	return sshx.ProbeAuth(host, timeout)
}

// probeCredentialPayload 出参契约：staged/authenticated 恒在；host 空串时
// 省略、reason 仅失败时补（omitempty）。
type probeCredentialPayload struct {
	Host          string `json:"host,omitempty"`
	Staged        bool   `json:"staged"`
	Authenticated bool   `json:"authenticated"`
	Reason        string `json:"reason,omitempty"`
}

// probeCredentialPayloadOf 分支决策（纯逻辑，拨号经 probeAuthFn 注入）：
// 空 host → 非法别名 → staging 命中与否 → 拨号认证。
//
// 刻意**不走** sshx.ValidateHost：它做 DNS 解析 + 「别名可解析性」判定，而这里
// 的 host 是**staging 里的凭证别名**，不是待解析的主机名——拿 DNS 判据去卡别名
// 会把「凭证没注入」误报成「主机无法解析」，还白等一次 DNS 超时。别名是否存在
// 由 ProbeAuth 内的 StagedConfigFor 判（staging 命中即凭证已注入）。
func probeCredentialPayloadOf(host string) probeCredentialPayload {
	h := strings.TrimSpace(host)
	if h == "" {
		return probeCredentialPayload{Reason: "host 为空"}
	}
	// 别名形态守卫（与 sshx.PasswordFor 同源判据）：别名会被拼进 staging 目录
	// 路径，禁路径分隔符与 ".."，防路径穿越。
	if strings.ContainsAny(h, `/\`) || strings.Contains(h, "..") {
		return probeCredentialPayload{Host: h, Reason: "host 非法：别名不得含路径分隔符或 .."}
	}
	res := probeAuthFn(h, sshx.ProbeAuthTimeout)
	return probeCredentialPayload{
		Host:          h,
		Staged:        res.Staged,
		Authenticated: res.Authed,
		Reason:        res.Reason,
	}
}

// probeCredentialHandler probe_credential：恒 isError=false（无 error 键形态）。
func probeCredentialHandler() server.ToolHandlerFunc {
	return func(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		host, err := req.RequireString("host")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		return serverkit.Structured(probeCredentialPayloadOf(host)), nil
	}
}
