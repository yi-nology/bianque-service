// 跳板感知探测：ask-ops 路径 probe_host / check_host 的 ProxyJump 分支
// （Task 24-fix）。Python ask-ops 的 probe_host（common.py:99-139）对带
// ProxyJump 的主机先经 paramiko direct-tcpip 通道探活（_open_jump_channel，
// 跳板 connect timeout=10，仅单层跳板），失败回退 BatchMode ssh 子进程；
// 无跳板主机才纯 TCP。此前 Go 侧缺分支 ②，jump-only 主机的数据工具被
// CheckHost 预检挡死（Task 24 实弹结论）。
//
// 影响面钉死：仅 askops 侧接入（probeReasonFn/checkHostFn）。terminalx/
// securityx/scriptx 的 Python 原版 probe 无跳板分支，继续走 sshx.CheckHost/
// ProbeReason 纯 TCP，行为不变。
//
// 错误串钉点（与 Python 逐字节一致）：
//   - 通道+子进程全败：  "host %s 经跳板探测失败: rc=%d %s"（stderr 截 150 字符）
//   - 子进程超时等异常： "host %s 经跳板探测异常: %v"
//   - 无跳板直连失败：   "host %s 不可达: SSH 端口 %d 连接失败 (%v)"（复用 ProbeReason 单源）
package sshx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

// ProbeJumpAware 跳板感知探测（ask-ops 路径专用）：nil=可达；非 nil 的
// Error() 与 Python probe_host 失败原因串逐字节一致。分支：
//  1. ssh_config 解析（ConfigFor，HostName/Port 覆盖同源）；
//  2. 有 ProxyJump：direct-tcpip 通道探活（跳板 Dial timeout=10 对齐
//     _open_jump_channel）→ 失败回退 ssh 子进程（Python 参数逐字）；
//  3. 无 ProxyJump：纯 TCP（ProbeReason 单源，错误串同 Python TCP 分支）。
//
// 跳板分支的失败原因串用原始 host 入参（Python f-string 同源：check_host
// 传原始值、probe_host 工具传 strip 后值——由调用方决定）。
// 移植真相源：ask-ops/common.py:99-139（probe_host）、:209-232（_open_jump_channel）。
func ProbeJumpAware(host string, timeout float64) error {
	h := strings.TrimSpace(host)
	cfg := ConfigFor(h)
	if cfg.ProxyJump == "" {
		if reason := ProbeReason(host); reason != "" {
			return errors.New(reason)
		}
		return nil
	}
	port := 22
	if cfg.Port != 0 {
		port = cfg.Port
	}
	target := h
	if cfg.Hostname != "" {
		target = cfg.Hostname
	}
	return probeJumpFn(cfg, target, port, host, timeout)
}

// probeJumpFn 跳板分支入口（可注入，测试隔离真实网络/子进程）。
var probeJumpFn = probeJump

// probeJump 分支 ②：先 direct-tcpip 通道探活，成功即可达（Python：chan.close()
// + jc.close() 后 return None）；失败回退 BatchMode ssh 子进程（Python except:
// pass 原样吞掉通道异常，错误串只来自子进程路径；本侧仅留一条 warn 供排障，
// 不改变吞异常语义）。
// 移植真相源：ask-ops/common.py:113-131。
func probeJump(cfg HostCfg, target string, port int, origHost string, timeout float64) error {
	if err := probeJumpChannelFn(cfg, target, port); err == nil {
		return nil
	} else {
		warnf("jump channel probe to %s:%d via %s failed: %v", target, port, jumpAliasOf(cfg.ProxyJump), err)
	}
	return probeJumpSSHFn(cfg.ProxyJump, origHost, timeout)
}

// probeJumpChannelFn direct-tcpip 通道探活（Python _open_jump_channel 等价）：
// 跳板自身经 Dial 建连（认证链/known_hosts/密码全复用 Task 9 语义，timeout=10
// 硬编码对齐 Python connect timeout），其上开 direct-tcpip 通道到目标——
// 通道打开成功即证明"跳板可达且跳板→目标 SSH 端口可达"，无需目标侧认证。
// 通道与跳板连接用完即关（Python chan.close(); jc.close()）。
var probeJumpChannelFn = func(cfg HostCfg, target string, port int) error {
	jumpAlias := jumpAliasOf(cfg.ProxyJump)
	if jumpAlias == "" {
		return errors.New("empty proxyjump")
	}
	jc, err := Dial(jumpAlias, 10) // Python timeout=10 硬编码（同 dialHost 跳板分支）
	if err != nil {
		return err
	}
	ch, in, err := jc.client.OpenChannel("direct-tcpip", newForwardAddr(target, port))
	if err != nil {
		_ = jc.Close() // Python except：关跳板后回退子进程
		return err
	}
	go ssh.DiscardRequests(in) // 通道上的全局请求须排空防阻塞
	_ = ch.Close()
	_ = jc.Close()
	return nil
}

// probeJumpSSHFn BatchMode ssh 子进程探测回退（Python 参数逐字）：
//
//	ssh -o BatchMode=yes -o ConnectTimeout=<max(int(timeout),5)> \
//	    -o StrictHostKeyChecking=accept-new <host> true
//
// subprocess 超时=timeout+5；rc=0 可达；rc!=0 →
// "host %s 经跳板探测失败: rc=%d %s"（stderr 解码后截 150 字符）；超时/
// 启动失败等其他异常 → "host %s 经跳板探测异常: %v"。host 用原始入参
// （ssh CLI 自读 ~/.ssh/config，别名/ProxyJump 由其自身递归——Python 同源）。
var probeJumpSSHFn = func(proxyJump, host string, timeout float64) error {
	_ = proxyJump // Python argv 不含 ProxyJump 值（ssh CLI 自读配置），入参仅为签名完整性
	ctx, cancel := context.WithTimeout(context.Background(),
		time.Duration((timeout+5)*float64(time.Second)))
	defer cancel()
	cmd := exec.CommandContext(ctx, "ssh",
		"-o", "BatchMode=yes",
		"-o", "ConnectTimeout="+strconv.Itoa(max(int(timeout), 5)),
		"-o", "StrictHostKeyChecking=accept-new",
		"--", // 选项终止符：host 以 - 开头也不会被 ssh 当作选项（选项注入防御）
		host, "true")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err == nil {
		return nil
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) && ctx.Err() == nil {
		// rc!=0 正常退出：Python f-string（stderr decode errors=replace 后 [:150]）
		return fmt.Errorf("host %s 经跳板探测失败: rc=%d %s",
			host, ee.ExitCode(), truncateRunes(stderr.String(), 150))
	}
	// 超时被杀（Python subprocess.TimeoutExpired）/ ssh 不存在等 → 异常分支
	return fmt.Errorf("host %s 经跳板探测异常: %v", host, err)
}

// truncateRunes 按字符截断（Python str 切片语义，非字节）。
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
