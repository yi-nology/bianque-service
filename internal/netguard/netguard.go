// Package netguard 出站 URL 守卫（SSRF 防护）：告警回推、凭证连通性探测、IM 推送等
// 「平台代发 HTTP」的出口统一过闸——scheme 白名单 + 目标地址解析后拒绝回环/链路本地
// （含云元数据 169.254.0.0/16）/未指定/组播；RFC1918 私网默认放行（运维平台探测内网
// 服务与内网 IM 网关是合法场景），allowPrivate=false 时一并拒绝。
//
// 已知局限（纵深取舍）：DNS 解析与实际拨号之间存在 TOCTOU（rebinding 可绕过解析期
// 检查）；要根除需 Transport DialContext Control 钩子在连接建立时复核对端地址，本批
// 先拦住「字面量私网/元数据地址」这一渗透测试主路径。
package netguard

import (
	"fmt"
	"net"
	"net/url"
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
	for _, ip := range ips {
		if ip.IsLoopback() || ip.IsUnspecified() {
			if !allowLoopback {
				return fmt.Errorf("出站目标 %s 指向回环/本机地址，已拒绝", host)
			}
			continue
		}
		if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() {
			return fmt.Errorf("出站目标 %s 指向链路本地（含云元数据）/组播地址，已拒绝", host)
		}
		if !allowPrivate && ip.IsPrivate() {
			return fmt.Errorf("出站目标 %s 指向私网地址且当前策略不允许，已拒绝", host)
		}
	}
	return nil
}
