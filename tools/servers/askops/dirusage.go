// get_dir_usage 目录体积排行：
// 「哪些目录占用最大」的数据源。du -x（不跨文件系统）-d 1（一层子目录）-k（KB 口径
// 便于排序）+ timeout 60 守卫（大目录树半途截断仍有可用排行）；BusyBox/GNU du 双兼容
// （alpine 实测 -d/-k/-x 与 timeout SECS 形均支持）。
package askops

import (
	"context"
	"fmt"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"git.enjoye.top/enjoydream/bianque/tools/result"
	"git.enjoye.top/enjoydream/bianque/tools/serverkit"
	"git.enjoye.top/enjoydream/bianque/tools/sshx"
)

// dirUsageHandler get_dir_usage：check_host → path 绝对路径校验 → shellQuote →
// du 单层排行（timeout 25 守卫与 execBatch 30s 预算对齐——此前内嵌 timeout 60
// 永远轮不到、由内核 30s 硬杀；25s 让 du 优雅截断、管道仍产出部分排行，
// -x 不跨挂载）。
func dirUsageHandler() server.ToolHandlerFunc {
	return func(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		host, err := req.RequireString("host")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		if cerr := checkHostFn(host); cerr != nil {
			return serverkit.StructuredRawResult(result.BareError(cerr.Error())), nil
		}
		path := strings.TrimSpace(req.GetString("path", "/"))
		if path == "" {
			path = "/"
		}
		if !strings.HasPrefix(path, "/") {
			return serverkit.StructuredRawResult(result.BareError("path 必须为绝对路径（以 / 开头）")), nil
		}
		pq := sshx.ShellQuote(path)
		cmd := fmt.Sprintf("timeout 25 du -x -d 1 -k %s 2>/dev/null | sort -rn | head -21", pq)
		return serverkit.Structured(runSelected(host, []cmdEntry{{"dir_usage", cmd}})), nil
	}
}
