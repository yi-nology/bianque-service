package common

import "net/http"

// NoRedirect 出站客户端统一的不跟随重定向策略（返回最后一份响应，不报错）。
//
// 为什么在 common 而不在某个业务域：告警回调、通知器、凭证探测等**多个域**都要
// 「出站不跟随重定向」——留在告警域会让 common 反向依赖 alert，与 alert 依赖
// common 形成循环依赖（Go 包依赖不可成环）。它是跨域公共件，故归 common。
func NoRedirect(req *http.Request, via []*http.Request) error {
	return http.ErrUseLastResponse
}
