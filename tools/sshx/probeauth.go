// 真认证探活：SSH 连接参数**真的能完成一次认证握手**才算通。
//
// 与 probe_host 的分工（两者都活着，语义不同，别互相顶替）：
//
//   - probe_host / ProbeJumpAware：只证「TCP 端口通」+「跳板链路通」。
//     它是**预检快路径**——数据工具每次调用前都跑，代价必须低，且它回答的
//     是「这台机器连得上吗」，不是「我的凭证能登上去吗」。
//   - ProbeAuth：完成 SSH 认证握手（publickey→password 回退链），回答的是
//     「**平台注入的这把凭证**能不能登上去」。它只做握手、**不执行任何远端
//     命令**，所以仍然便宜，但足以证伪「坏私钥/错密码/错用户名」。
//
// 为什么必须有这个面：凭证平面的「测试」按钮此前复用 probe_host，于是
// **坏私钥也报 ok**——TCP 通就被判为「凭证可用」，运维据此认为机器能采集，
// 真跑诊断时才炸。假绿比不提供测试更坏。
//
// staging 约束（关键）：认证必须用**平台注入的那份**凭证，不得回落
// ~/.ssh/config（见 StagedConfigFor）。回落会拿运维自己 ~/.ssh/config 里的
// 另一把密钥去认证——既可能让坏凭证照样报 ok，也可能给别的凭证误报 ok。
//
// 已知边界：known_hosts 走 AutoAdd（首次见到的主机密钥自动落盘放行），
// 与 sshx 其余拨号路径同口径——本面验证的是「认证」，不是「主机身份」。
package sshx

import (
	"errors"
	"strings"
)

// ProbeAuthResult 真认证探活结果。
//
//	Staged  连接参数是否来自平台注入的 staging（false = 该凭证未被注入，
//	        多半是「凭证未启用」或「未绑定到本服务」——不是凭证坏了）
//	Authed  SSH 认证握手是否通过
//	Reason  失败原因（成功时为空）
type ProbeAuthResult struct {
	Staged bool
	Authed bool
	Reason string
}

// ProbeAuthTimeout 认证探活的拨号预算（秒）。硬超时 = min(timeout+5, 30)s，
// 与 sshx.Dial 同档。
const ProbeAuthTimeout = 5

// dialFn 拨号入口（可注入，测试隔离真实网络；生产恒为 Dial）。
var dialFn = Dial

// ProbeAuth 真认证探活：staging 命中 → 拨号完成认证握手 → 关连接。
// 不执行任何远端命令（只认证，不采集）。
func ProbeAuth(host string, timeout int) ProbeAuthResult {
	h := strings.TrimSpace(host)
	if _, ok := StagedConfigFor(h); !ok {
		return ProbeAuthResult{Reason: "staging 无该主机条目：凭证未启用或未注入本服务（不回落 ~/.ssh/config 兜底）"}
	}
	conn, err := dialFn(h, timeout)
	if err != nil {
		if errors.Is(err, ErrAuthFailed) {
			return ProbeAuthResult{Staged: true, Reason: "SSH 认证失败: " + err.Error()}
		}
		return ProbeAuthResult{Staged: true, Reason: "SSH 连接失败: " + err.Error()}
	}
	_ = conn.Close()
	return ProbeAuthResult{Staged: true, Authed: true}
}
