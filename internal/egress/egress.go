// Package egress —— 出站面（URL 面）的放行策略与拨号层守卫接线。
//
// # 这个包解决什么
//
// 出站有两道关，它们**必须同口径**，否则就是「分层放行」：
//
//  1. **写面校验**（`netguard.CheckURLWith`）：配置时判，早失败——
//     比等到发请求才炸好。
//  2. **拨号层守卫**（`netguard.DialFunc`）：建连那一刻判——
//     这是**唯一**能闭合 DNS rebinding 窗口的关卡。
//
// 两关此前各写一份放行开关（`netguard.Allow{Private: ..., Loopback: ...}`），
// 值传岔了就出两种故障：
//
//   - 校验层放行私网、拨号层按缺省拒 → 「配置明明允许内网，调用却失败」（假红）；
//   - 校验层拒、拨号层放行 → **安全问题**（写面拒了，拨号层没拒）。
//
// 故本包把「一个 URL 面」收成**一个 Policy 值**：写面与拨号层都从它派生，
// **结构上没法不一致**——口径一致不再靠「记得两边填一样」。
//
// # 为什么按「面」分，不按「文件」分
//
// 拨号层是**按连接**判的，校验层是**按 URL** 判的——同一个 client 若服务多个
// URL 面，它在拨号层只能取那些面的**并集**。但并集会让回环这类「某一面的例外」
// 泄漏到别的面：回调面若在拨号层也放行回环，则「DNS 改口到 127.0.0.1」这种
// rebinding 会被放行——**写面拒了、拨号层没拒**。
//
// 故：一个 client 服务一个面，各面用自己的放行面。需要同一个 client 服务多面时，
// 取**最宽**的那个面（拨号层放行校验层可能放行的全部范围，但**不放行校验层
// 恒拒的段**——链路本地/云元数据/保留段的拒绝与开关无关，两层一致）。
//
// # 面怎么分
//
// 依据是**目标的可配性与放行语义**，不是代码落在哪个文件：
//
//	| 面 | 目标 | 私网 | 回环 |
//	|---|---|---|---|
//	| Callback | 用户可配的回调（告警回调 / 通知 webhook / 转发 webhook）| 放行 | **拒** |
//	| Probe | 自建服务探测（凭证探测 / 工具 http_query）| 放行 | 放行 |
//	| Search | 联网搜索 base URL（自建 SearXNG）| 放行 | **拒** |
//	| Ticket | 工单回写 base URL | 放行 | 跟随配置开关 |
//
// 回环「拒」的原因：回调目标是**外部系统**，「DNS 改口到 127.0.0.1」是这条面
// 上最现实的 rebinding 形态。探测面放行回环是因为「探测本机自建服务」正是
// 本能力的目的。
package egress

import (
	"net/http"

	"github.com/yi-nology/goagent-kernel/netguard"
)

// Policy 是一个「URL 面」的完整出站策略：放行面 + 由它派生的两层判定。
//
// 放行面只有一份（Allow），写面校验与拨号层守卫都从它派生——这是本包存在的
// 全部理由：口径一致从「靠记得」变成「结构上没法不一致」。
type Policy struct {
	Allow netguard.Allow
}

// 三个固定面。取值口径与写面校验处的既有语义**逐字一致**（本次不改变任何
// 一个面的放行范围——只把同一份口径搬到拨号层）。
var (
	// Callback 用户可配的回调面：告警回调 / 通知 webhook / 转发 webhook。
	//
	// 私网放行（内网 IM 网关合法），回环**不放行**——回调目标是外部系统，
	// 「DNS 改口到 127.0.0.1」这种 rebinding 必须在拨号层被拒。
	Callback = Policy{Allow: netguard.Allow{Private: true, Loopback: false}}

	// Probe 自建服务探测面：凭证探测 / 工具 http_query。
	//
	// 回环放行——「探测本机自建服务」正是本能力的目的（写面已收 admin）。
	Probe = Policy{Allow: netguard.Allow{Private: true, Loopback: true}}

	// Search 联网搜索面：自建 SearXNG 通常在内网。
	//
	// 回环不放行（与写面同口径）。
	Search = Policy{Allow: netguard.Allow{Private: true, Loopback: false}}

	// UserDriven 用户可写目标的出站面：通用 HTTP 凭证查询（http_query）。
	//
	// **只放行公网**（私网与回环都拒）：这个面的目标地址**完全由用户填的凭证字段
	// 决定**（http_api 的 base_url 无任何格式/网段约束），而且**响应体原样回灌
	// 模型上下文**——沿用 Probe 的「私网+回环放行」等于把平台变成任意登录者的
	// 内网读取器（普通账号 → 读回环/内网任意服务的响应）。
	//
	// 内网自建系统的正当接入走 admin 配置的 datasources / MCP server（平台自管
	// 目标，URL 不由普通用户填），不走这条用户可写的通用查询面。
	UserDriven = Policy{Allow: netguard.Allow{Private: false, Loopback: false}}

	// PrivateNoLoopback 私网放行、回环拒：用户/配置驱动的**内网探测面**
	// （凭证连通性测试、datasources 自建监控面）。
	//
	// 与 Callback 同口径——「内网自建服务是本能力的目的」这类面放行 RFC1918，
	// 但「DNS 改口到 127.0.0.1」这种 rebinding 必须在拨号层被拒：回环段里
	// 跑着平台自己与旁路容器，是这类面最不该打到的地方。
	PrivateNoLoopback = Policy{Allow: netguard.Allow{Private: true, Loopback: false}}
)

// Ticket 工单回写面：放行面里的回环位**跟随配置开关**（工单 base_url 是外部
// 输入面，生产语义是回环一律拒；测试缝可显式放开）。
func Ticket(allowLoopback bool) Policy {
	return Policy{Allow: netguard.Allow{Private: true, Loopback: allowLoopback}}
}

// TestFixture 测试夹具专用的放行面：放行回环，**拨号守卫仍在**。
//
// # 用途只有一个
//
// 测试打本机 httptest 假服务器。httptest 跑在 127.0.0.1，而拨号守卫按
// 「回环=危险」判——不放开，测试会以「推送没到 / 检索失败」的形式**假红**
// （agent-harness issue #6 的坑 1：httptest 撞严格拨号守卫）。
//
// # 生产路径不得使用
//
// 它等于把出站防线在这个面上打开：DNS 改口到 127.0.0.1 的 rebinding 会被放行。
//
// # 它**不是**「拆掉守卫」
//
// 守卫仍在，只是放行面放宽——链路本地/云元数据/保留段仍恒拒。拆守卫比放宽
// 放行面更差：前者连那几段都不拦。
func TestFixture() Policy {
	return Policy{Allow: netguard.Allow{Private: true, Loopback: true}}
}

// Check 写面校验：配置时早失败。
//
// 与拨号层守卫同源（同一条 Policy 的同一个 Allow）——两层不会各判一套。
func (p Policy) Check(rawURL string) error {
	return netguard.CheckURLWith(rawURL, p.Allow)
}

// Client 返回挂了拨号层守卫的客户端。
//
// base 为 nil 时用 http.DefaultClient 的形状；base 的其余字段（Timeout /
// CheckRedirect / Jar）原样保留。base.Transport 若是 *http.Transport 则克隆并
// 挂上守卫；若是自定义 RoundTripper 则**挂不上**（拨号发生在传输层内部），
// 此时返回错误——**不悄悄放行**。
func (p Policy) Client(base *http.Client) (*http.Client, error) {
	return netguard.NewClient(base, p.Allow)
}

// MustClient 同 Client，但守卫挂不上时 panic。
//
// 挂不上只发生在「传进来的 client 带了自定义 RoundTripper」——那是**编程错误**
// （拨号发生在传输层内部，守卫无处可挂），不是运行期状况。
//
// panic 的失败形态是「进程起不来」；悄悄放行的失败形态是「守卫看起来接上了，
// 实际没接」——**后者更贵**，所以这里选响的那一种。
func (p Policy) MustClient(base *http.Client) *http.Client {
	c, err := p.Client(base)
	if err != nil {
		panic("egress: 出站守卫挂不上拨号层: " + err.Error())
	}
	return c
}
