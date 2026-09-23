package mcpclient

import (
	"context"
	"fmt"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"

	agentkitmcp "git.enjoye.top/enjoydream/agentkit/mcp"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
)

// SelfcheckHealth 返回工具面健康检查器（ekit health.NamedChecker 形态，main 注册为
// "mcp-tools" 检查项）：对 command 模式的 enabled server 逐个跑
// `<binary> selfcheck <server>`——不发生 MCP 握手，本地毫秒级完成，替代启动期
// 等 tools/list 往返的粗探测。url 模式（远程 MCP）与 disabled server 跳过
// （selfcheck 仅限本地二进制）。TTL 缓存避免 /health 轮询放大子进程拉起；
// 刷新进行中的并发调用合并等待同一次刷新（N 个 server 挂起时一轮刷新可达 10N 秒
// ≫ TTL，无合并则 LB 每 1-5s 探活会并发拉起多轮全量自检子进程）；失败结果用短
// TTL 缓存（失败多为瞬时，恢复后不该被旧失败多压一整个 TTL）。任一 server 自检
// 失败 → 聚合错误（/health 该检查项显 error）；全过 → nil。
func SelfcheckHealth(cfgs map[string]conf.MCPServer, ttl time.Duration, now func() time.Time) func(ctx context.Context) error {
	failTTL := ttl
	if failTTL > 10*time.Second {
		failTTL = 10 * time.Second
	}

	refresh := func(ctx context.Context) error {
		names := make([]string, 0, len(cfgs))
		for name := range cfgs {
			names = append(names, name)
		}
		sort.Strings(names)
		var problems []string
		for _, name := range names {
			cfg := cfgs[name]
			if !cfg.IsEnabled() || cfg.URL != "" || len(cfg.Command) == 0 {
				continue
			}
			ctxRun, cancel := context.WithTimeout(ctx, 10*time.Second)
			out, err := exec.CommandContext(ctxRun, cfg.Command[0], "selfcheck", name).CombinedOutput()
			cancel()
			if err != nil {
				problems = append(problems, fmt.Sprintf("%s: %v: %s", name, err, firstRunes(string(out), 160)))
			}
		}
		if len(problems) > 0 {
			return fmt.Errorf("mcp selfcheck 失败: %s", strings.Join(problems, "; "))
		}
		return nil
	}

	type result struct{ err error }
	var mu sync.Mutex
	var validUntil time.Time
	var cachedErr error
	var inflight chan result

	return func(ctx context.Context) error {
		mu.Lock()
		if now().Before(validUntil) {
			err := cachedErr
			mu.Unlock()
			return err
		}
		if inflight != nil {
			// 刷新进行中：等待同一次刷新的结果，不再叠加一轮子进程 fan-out。
			ch := inflight
			mu.Unlock()
			select {
			case r := <-ch:
				return r.err
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		ch := make(chan result, 1)
		inflight = ch
		mu.Unlock()

		err := refresh(ctx)

		mu.Lock()
		cachedErr = err
		validUntil = now().Add(ttl)
		if err != nil {
			validUntil = now().Add(failTTL)
		}
		inflight = nil
		mu.Unlock()
		ch <- result{err}
		close(ch)
		return err
	}
}

// firstRunes 按字符截断（错误摘要入健康结果，防输出刷屏）。
func firstRunes(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return string(r)
}

// PingHealth url 模式 server 的探活检查器（批次五十三续，接 agentkit v0.10.18
// pool.PingServer/Tools 能力）：url server 无 selfcheck 子命令可跑（如 k8sgpt
// serve --mcp），此前完全跳过健康检查——崩溃后 /health 依旧全绿（无声死亡），
// 靠首次诊断踩雷才暴露。本检查器经 pool.Tools 强制建连 + tools/list 往返实测，
// 失败（进程死/网络断/未激活即 conf 硬关不会进池）如实上报。TTL 缓存与并发
// 合并语义同 SelfcheckHealth；失败短 TTL（恢复不被旧失败多压一个周期）。
// pool 为 nil（无 url server 场景）时调用方不应注册本检查器。
func PingHealth(pool *agentkitmcp.Pool, servers []string, ttl time.Duration, now func() time.Time) func(ctx context.Context) error {
	failTTL := ttl
	if failTTL > 10*time.Second {
		failTTL = 10 * time.Second
	}
	sort.Strings(servers)

	probe := func(ctx context.Context) error {
		var problems []string
		for _, name := range servers {
			ctxRun, cancel := context.WithTimeout(ctx, 15*time.Second)
			_, err := pool.Tools(ctxRun, []agentkitmcp.ToolSpec{{Server: name}})
			cancel()
			if err != nil {
				problems = append(problems, fmt.Sprintf("%s: %v", name, err))
			}
		}
		if len(problems) > 0 {
			return fmt.Errorf("url MCP 探活失败: %s", strings.Join(problems, "; "))
		}
		return nil
	}

	type result struct{ err error }
	var mu sync.Mutex
	var validUntil time.Time
	var cachedErr error
	var inflight chan result

	return func(ctx context.Context) error {
		mu.Lock()
		if now().Before(validUntil) {
			err := cachedErr
			mu.Unlock()
			return err
		}
		if inflight != nil {
			ch := inflight
			mu.Unlock()
			r := <-ch
			return r.err
		}
		inflight = make(chan result, 1)
		mu.Unlock()

		err := probe(ctx)

		mu.Lock()
		cachedErr = err
		if err != nil {
			validUntil = now().Add(failTTL)
		} else {
			validUntil = now().Add(ttl)
		}
		ch := inflight
		inflight = nil
		mu.Unlock()
		ch <- result{err}
		return err
	}
}
