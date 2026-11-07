package mcpclient

import (
	"context"
	"fmt"
	"os/exec"
	"sort"
	"strings"
	"time"

	"github.com/oagentkit/mcpkit/mcp"
	"github.com/oagentkit/runtime/procx"
	ekitcache "github.com/oekit/pkg/cache"
	ekitstringx "github.com/oekit/pkg/stringx"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
)

// 检查器缓存原语（TTL + 失败短 TTL + 刷新进行中并发合并 + 时钟注入）单源
// ekit/pkg/cache.Checker（ekit v0.34.0 起收编——本文件此前的双份手写实现随删，
// 含「二次等待者假成功」的母本缺陷一并消除）。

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
			cmd := exec.CommandContext(ctxRun, cfg.Command[0], "selfcheck", name)
			// 与 mcp 装配面同一份环境语义（批次五百零一）：cfg.Env 已是
			// 「纯名=按名透传 / KEY=VALUE=字面注入」，procx.ChildEnv 逐字对应；
			// 不继承全量父环境（父进程有 BQ_* 凭证）。
			cmd.Env = procx.ChildEnv(cfg.Env)
			out, err := cmd.CombinedOutput()
			cancel()
			if err != nil {
				problems = append(problems, fmt.Sprintf("%s: %v: %s", name, err,
					ekitstringx.TruncEllipsis(strings.TrimSpace(string(out)), 160)))
			}
		}
		if len(problems) > 0 {
			return fmt.Errorf("mcp selfcheck 失败: %s", strings.Join(problems, "; "))
		}
		return nil
	}

	return ekitcache.NewChecker(refresh, ttl, failTTL, ekitcache.WithClock(now)).Check
}

// PingHealth url 模式 server 的探活检查器（批次五十三续，接 agentkit v0.10.18
// pool.PingServer/Tools 能力）：url server 无 selfcheck 子命令可跑（如 k8sgpt
// serve --mcp），此前完全跳过健康检查——崩溃后 /health 依旧全绿（无声死亡），
// 靠首次诊断踩雷才暴露。本检查器经 pool.Tools 强制建连 + tools/list 往返实测，
// 失败（进程死/网络断/未激活即 conf 硬关不会进池）如实上报。TTL 缓存与并发
// 合并语义同 SelfcheckHealth；失败短 TTL（恢复不被旧失败多压一个周期）。
// pool 为 nil（无 url server 场景）时调用方不应注册本检查器。
// agentkit v0.11：Tools 返回 ToolsResult——被容忍的 server 级失败在 Failed 面
// （err 只剩调用方取消类），探活须两者并判，否则死 server 误报健康。
func PingHealth(pool *mcp.Pool, servers []string, ttl time.Duration, now func() time.Time) func(ctx context.Context) error {
	failTTL := ttl
	if failTTL > 10*time.Second {
		failTTL = 10 * time.Second
	}
	sort.Strings(servers)

	probe := func(ctx context.Context) error {
		var problems []string
		for _, name := range servers {
			ctxRun, cancel := context.WithTimeout(ctx, 15*time.Second)
			res, err := pool.Tools(ctxRun, []mcp.ToolSpec{ToolSpecAllFor(name)})
			cancel()
			if err != nil {
				problems = append(problems, fmt.Sprintf("%s: %v", name, err))
				continue
			}
			if ferr, ok := res.Failed[name]; ok {
				problems = append(problems, fmt.Sprintf("%s: %v", name, ferr))
			}
		}
		if len(problems) > 0 {
			return fmt.Errorf("url MCP 探活失败: %s", strings.Join(problems, "; "))
		}
		return nil
	}

	return ekitcache.NewChecker(probe, ttl, failTTL, ekitcache.WithClock(now)).Check
}
