// Package netguard 出站 URL 守卫（SSRF 防护）：告警回推、凭证连通性探测、IM 推送等
// 「平台代发 HTTP」的出口统一过闸——scheme 白名单 + 目标地址解析后逐 IP 过策略
// （IP 策略单源 agentkit/egress：回环/未指定按 allowLoopback、RFC1918 私网按
// allowPrivate 放行，链路本地（含云元数据）/组播/CGNAT/保留段一律拒绝——放行面
// 只覆盖「目标在内网/本机是合法场景」的那部分；CGNAT 等保留段自此比旧版收紧）。
// allowLoopback=false / allowPrivate=false 时对应族一并拒绝（告警回推/IM 推送等
// 外部输入面）；凭证连通性探测传 (true, true)——探测本机/内网自建服务是能力本身，
// 且写面已收 admin。
//
// 已知局限（纵深取舍）：DNS 解析与实际拨号之间存在 TOCTOU（rebinding 可绕过解析期
// 检查）；要根除需 Transport DialContext Control 钩子在连接建立时复核对端地址，本批
// 先拦住「字面量私网/元数据地址」这一渗透测试主路径。域名只在此处解析并逐 IP 判定
// （不把域名交给 egress——其「localhost 域恒拒」是 LLM 可控 URL 的字面量层语义，
// 本包 allowLoopback=true 的本机探测是合法场景，经解析后按 IP 过闸即可）。
package netguard

import (
	"fmt"
	"net"
	"net/url"

	"git.enjoye.top/enjoydream/agentkit/egress"
)

// CheckURL 校验出站 URL 是否允许平台代发。allowPrivate=false 时 RFC1918 私网一并拒绝；
// allowLoopback=false 时回环/未指定地址一并拒绝（告警回推/IM 推送等外部输入面）；
// 凭证连通性探测传 (true, true)——探测本机/内网自建服务是能力本身，且写面已收 admin。
func CheckURL(rawURL string, allowPrivate, allowLoopback bool) error {
	u, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("出站 URL 非法: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("出站 scheme %q 不在白名单（仅 http/https）", u.Scheme)
	}
	host := u.Hostname()
	if host == "" {
		return fmt.Errorf("出站 URL 缺 host")
	}
	ips := []net.IP{}
	if ip := net.ParseIP(host); ip != nil {
		ips = append(ips, ip)
	} else if resolved, err := net.LookupIP(host); err != nil {
		return fmt.Errorf("出站目标 %s 解析失败: %w", host, err)
	} else {
		ips = resolved
	}
	opts := egress.Options{AllowPrivate: allowPrivate, AllowLoopback: allowLoopback}
	for _, ip := range ips {
		if err := egress.CheckHostWith(ip.String(), opts); err != nil {
			return fmt.Errorf("出站目标 %s 已拒绝: %w", host, err)
		}
	}
	return nil
}
