package mcpclient

import (
	"context"
	"fmt"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
)

// SelfcheckHealth 返回工具面健康检查器（ekit health.NamedChecker 形态，main 注册为
// "mcp-tools" 检查项）：对 command 模式的 enabled server 逐个跑
// `<binary> selfcheck <server>`——不发生 MCP 握手，本地毫秒级完成，替代启动期
// 等 tools/list 往返的粗探测。url 模式（远程 MCP）与 disabled server 跳过
// （selfcheck 仅限本地二进制）。TTL 缓存避免 /health 轮询放大子进程拉起。
// 任一 server 自检失败 → 聚合错误（/health 该检查项显 error）；全过 → nil。
func SelfcheckHealth(cfgs map[string]conf.MCPServer, ttl time.Duration, now func() time.Time) func(ctx context.Context) error {
	var mu sync.Mutex
	var checkedAt time.Time
	var cachedErr error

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

	return func(ctx context.Context) error {
		mu.Lock()
		if now().Sub(checkedAt) < ttl {
			err := cachedErr
			mu.Unlock()
			return err
		}
		mu.Unlock()
		err := refresh(ctx)
		mu.Lock()
		checkedAt = now()
		cachedErr = err
		mu.Unlock()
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
