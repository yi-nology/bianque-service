// Package sshx 移植自 ask-ops：SSH 层主机判定与校验——本机判定（is_local）、
// host 合法性校验（validate_host）、SSH 端口 TCP 探测（probe_host 纯 TCP 分支）
// 与 host 预检（check_host）。
//
// 真相源：ask-ops/common.py:31-59（_self_aliases/is_local）、:62-91（validate_host，
// 其中 ssh_config 别名回退由 configHostname 钩子承载，Task 7 接线 ConfigFor）、
// :96-150（PROBE_TIMEOUT/probe_host TCP 分支/check_host）。
//
// 错误约定：Python 侧"返回 None 通过；非空字符串为错误原因"在 Go 侧统一承载为
// error——nil=通过，非 nil 的 Error() 与 Python 错误串逐字节一致（含中文）。
package sshx

import (
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

// configHostname ssh_config 别名回退钩子：返回该 host 在 ssh_config 中的
// HostName 覆盖值，无则空串。Task 7 已接入 ~/.ssh/config 解析（含
// BQ_SSH_CONFIG_DIR 凭证平面，见 config.go）。
// 移植真相源：ask-ops/common.py:82-90（validate_host 的 gaierror 回退分支）。
var configHostname = func(host string) string { return ConfigFor(host).Hostname }

// hostnameFn / fqdnFn 可注入的本机名来源（默认取真实系统），便于测试。
var hostnameFn = func() string {
	h, _ := os.Hostname()
	return h
}
var fqdnFn = fqdn

// selfAliasesFn 供 IsLocal 匹配的本机别名集来源，测试可注入。
var selfAliasesFn = SelfAliases

// fqdn 等价 socket.getfqdn()：把 hostname 解析成地址再反查 canonical 名，
// 仅用于补全域名后缀——进别名集的仍是"名字"，不做任何 IP→本机判定推断
// （Kylin 的 /etc/hosts 把 hostname 映射成回环别名 127.0.1.1，只拿到回环
// 地址、漏掉真实网卡 IP）；任一步失败回退 hostname 本身。
func fqdn() string {
	host := hostnameFn()
	if host == "" {
		return ""
	}
	addrs, err := net.LookupIP(host)
	if err != nil {
		return host
	}
	for _, addr := range addrs {
		names, err := net.LookupAddr(addr.String())
		if err != nil {
			continue
		}
		for _, n := range names {
			if n = strings.TrimSuffix(strings.TrimSpace(n), "."); n != "" {
				return n
			}
		}
	}
	return host
}

// SelfAliases 本机身份别名集（小写归一、升序去重输出），供 IsLocal 匹配主机名。
// 默认 {hostname, fqdn, localhost}。不做 getaddrinfo(hostname) 的 IP 推断
// （Kylin /etc/hosts 127.0.1.1 坑，见 fqdn）；每次调用现取，便于测试。
// 移植真相源：ask-ops/common.py:31-40（_self_aliases）。
func SelfAliases() []string {
	names := map[string]struct{}{}
	for _, h := range []string{strings.ToLower(hostnameFn()), strings.ToLower(fqdnFn())} {
		if h != "" {
			names[h] = struct{}{}
		}
	}
	names["localhost"] = struct{}{}
	out := make([]string, 0, len(names))
	for n := range names {
		out = append(out, n)
	}
	slices.Sort(out)
	return out
}

// IsLocal 判定 host 是否为本机（True=本地 subprocess 直跑；False=SSH）。
// 本机/远程相对 MCP server 进程所在机，与 agent 是否同机无关。
// 回环 IP 用 net.IP.IsLoopback（覆盖整个 127/8 与 ::1 及 ::ffff:127.0.0.1
// 等展开形态，已在真实环境验证 Go 行为一致）；其余需命中 selfAliasesFn
// 别名集（大小写归一）才算本机。空 host 返回 False。
// 移植真相源：ask-ops/common.py:43-59（is_local）。
func IsLocal(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "" {
		return false
	}
	if ip := net.ParseIP(h); ip != nil && ip.IsLoopback() {
		return true
	}
	return slices.Contains(selfAliasesFn(), h)
}

// ValidateHost 校验目标 host 合法可解析：nil=通过；非 nil 的 Error() 与
// Python 错误串逐字节一致。
// 拒绝：空、0.0.0.0、255.255.255.255、链路本地(169.254.0.0/16, fe80::/10)、
// 非合法 IP 且无法解析（DNS → ssh_config 别名回退）的主机名。
// 接受：私网、loopback、公网、可解析主机名——回环 IP 不拒（本机判定归 IsLocal）。
// 移植真相源：ask-ops/common.py:62-91（validate_host）。
func ValidateHost(host string) error {
	h := strings.TrimSpace(host)
	if h == "" {
		return errors.New("host 为空")
	}
	ip := net.ParseIP(h)
	if ip != nil {
		if h == "0.0.0.0" || h == "255.255.255.255" || ip.IsLinkLocalUnicast() {
			return fmt.Errorf("host %s 为保留/广播/链路本地地址", h)
		}
		return nil
	}
	if _, err := net.LookupIP(h); err != nil {
		// 非 DNS 名：回退查 ssh_config 的 hostname 别名（如容器端口映射场景）
		if resolved := configHostname(h); resolved != "" {
			if _, err := net.LookupIP(resolved); err == nil {
				return nil
			}
		}
		return fmt.Errorf("host %s 无法解析且无 ssh_config 别名", h)
	}
	return nil
}

// ProbeTimeout 探测超时（秒）：env AIOPS_PROBE_TIMEOUT，默认 5.0；
// 未设置或解析失败回退 5.0。默认 5s 覆盖 TCP SYN 重传（约 1s/2s/4s），
// 贴近 SSH 连接超时(15-30s)，过短会在高延迟 WAN 链路误判"不可达"。
// 移植真相源：ask-ops/common.py:94-96（PROBE_TIMEOUT）。
func ProbeTimeout() float64 {
	if v := strings.TrimSpace(os.Getenv("AIOPS_PROBE_TIMEOUT")); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return f
		}
	}
	return 5.0
}

// probeFn CheckHost 的探测入口（可注入，测试隔离真实网络）。
var probeFn = ProbeTCP

// ProbeTCP 纯 TCP 探测 host 的端口可达性：nil=可达；非 nil 为底层拨号错误
// （OSError 等价；业务包装串 "host %s 不可达: ..." 由调用方 ProbeReason 完成，
// ssh_config 的 HostName/Port 覆盖也在该层做——本函数保持纯拨号语义）。
// host 前后空白 strip（Python h=(host or "").strip() 语义）。
// 移植真相源：ask-ops/common.py:135-139（probe_host 的 TCP 分支）。
func ProbeTCP(host string, port int, timeout float64) error {
	h := strings.TrimSpace(host)
	_, err := net.DialTimeout("tcp", net.JoinHostPort(h, strconv.Itoa(port)),
		time.Duration(timeout*float64(time.Second)))
	return err
}

// ProbeReason probe_host 工具（ask-ops tools.py:347-366）的「探测原因」步：
// host 预检校验通过且非本机后的远端分支。返回 "" = 可达；非空为失败原因串，
// 与 CheckHost 的包装串同源（本函数即其单源，CheckHost 内部亦复用）。
// 探测前先取 ssh_config 的 HostName/Port 覆盖（容器端口映射/别名机场景，
// 移植真相源 ask-ops/common.py:110-113）；覆盖后的 h/port 同时进包装串
// （Python f-string 同源）。本函数保持纯 TCP：terminalx/securityx/scriptx 的
// Python 原版 probe 无跳板分支，共用本函数。ask-ops 路径的跳板感知探测
// （ProxyJump 分支，common.py:113-131）见 probejump.go 的 ProbeJumpAware。
// host 前后空白 strip（Python h=(host or "").strip() 语义）。
// 移植真相源：ask-ops/common.py:139（probe_host 的 TCP 分支包装串）。
func ProbeReason(host string) string {
	h := strings.TrimSpace(host)
	cfg := ConfigFor(h) // 单次解析（Python _ssh_config_for(h) 语义）：HostName/Port 覆盖同源
	port := 22
	if cfg.Hostname != "" {
		h = cfg.Hostname
	}
	if cfg.Port != 0 {
		port = cfg.Port
	}
	if err := probeFn(h, port, ProbeTimeout()); err != nil {
		return fmt.Sprintf("host %s 不可达: SSH 端口 %d 连接失败 (%v)", h, port, err)
	}
	return ""
}

// CheckHost host 预检：格式校验 + 远程可达性探测（本地 host 跳过探测）。
// nil=通过；非 nil 的 Error() 与 Python 错误串逐字节一致。
// 移植真相源：ask-ops/common.py:142-150（check_host）。
func CheckHost(host string) error {
	if err := ValidateHost(host); err != nil {
		return err
	}
	if IsLocal(host) {
		return nil
	}
	if reason := ProbeReason(host); reason != "" {
		return errors.New(reason)
	}
	return nil
}
