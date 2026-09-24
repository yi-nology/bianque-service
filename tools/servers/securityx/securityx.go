// Package securityx 的 MCP 接线层：security-assistant 十二工具的注册
// （server.py @mcp.tool 定义序）与 security_inspection 统一巡检入口。
//
// 工具描述 = security-assistant/server.py 各 @mcp.tool docstring 首行逐字；
// schema 形态对齐 FastMCP（required 集 = 无默认值参数——host 全工具必填，
// path/grep_file 另加 keyword）。业务错误一律以 SOK/SError/SFail 信封
// （validate.go）经 NewToolResultText 返回、isError=false；仅 host/path/
// keyword 缺失这类 schema 违约走 isError（Python 侧由 FastMCP 入参校验承担，
// 对齐 askops/terminalx 惯例）。
//
// security_inspection 复用进程内 collect payload 函数（不经 MCP 自调用），
// 子项异常 → sections[name] = SFail("subsection %s failed: %v")，不中断整体
// 巡检（server.py:1537-1553 的 try/except 语义以 recover 承载）。
//
// 真相源：security-assistant/server.py:661-1553（十二工具 + 预检）；
// FastMCP("security-mcp")（serverInfo 名，main.go 经 serverkit.RunNamed 接线）。
package securityx

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"git.enjoye.top/enjoydream/bianque/tools/serverkit"
)

// ---- handler 公用 ----

// optInt 可选 int 参数：(值, 是否显式传入且非 null)。JSON null 视同未传
// （Python None 语义）。
func optInt(req mcp.CallToolRequest, key string) (int, bool) {
	v, ok := req.GetArguments()[key]
	if !ok || v == nil {
		return 0, false
	}
	return req.GetInt(key, 0), true
}

// text 载荷响应（isError=false；业务错误同 Python 以信封 JSON 文本承载）。
func text(s string) *mcp.CallToolResult { return mcp.NewToolResultText(s) }

// ---- 十二工具 handler（参数提取 → payload 构建函数）----

func securityLogsHandler() server.ToolHandlerFunc {
	return func(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		host, err := req.RequireString("host")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		lt := req.GetString("log_type", "all")
		if lt == "" { // Python `log_type or "all"`
			lt = "all"
		}
		return text(collectSecurityLogsJSON(host,
			req.GetString("start_time", ""), req.GetString("end_time", ""),
			lt, req.GetString("keyword", ""), req.GetInt("lines", 200))), nil
	}
}

func systemInfoHandler() server.ToolHandlerFunc {
	return func(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		host, err := req.RequireString("host")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		return text(collectSystemInfoJSON(host)), nil
	}
}

func networkStatusHandler() server.ToolHandlerFunc {
	return func(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		host, err := req.RequireString("host")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		port, _ := optInt(req, "port") // 未传 → 0 → ValidatePort None 语义
		return text(collectNetworkStatusJSON(host, req.GetString("interface", ""), port)), nil
	}
}

func serviceInfoHandler() server.ToolHandlerFunc {
	return func(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		host, err := req.RequireString("host")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		return text(collectServiceInfoJSON(host, req.GetString("service_name", ""))), nil
	}
}

func processInfoHandler() server.ToolHandlerFunc {
	return func(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		host, err := req.RequireString("host")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		return text(collectProcessInfoJSON(host, req.GetString("process_name", ""), req.GetInt("top_n", 30))), nil
	}
}

func filesystemHandler() server.ToolHandlerFunc {
	return func(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		host, err := req.RequireString("host")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		return text(collectFilesystemJSON(host,
			req.GetString("path", "/"),
			req.GetBool("scan_suid", true),
			req.GetBool("scan_world_writable", true))), nil
	}
}

func storageHandler() server.ToolHandlerFunc {
	return func(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		host, err := req.RequireString("host")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		return text(collectStorageJSON(host, req.GetString("device", ""))), nil
	}
}

func readFileHandler() server.ToolHandlerFunc {
	return func(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		host, err := req.RequireString("host")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		path, err := req.RequireString("path")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		sl, _ := optInt(req, "start_line") // 未传 → 0 → Python None 语义
		el, _ := optInt(req, "end_line")
		return text(readFileJSON(host, path, sl, el, req.GetInt("max_lines", 200))), nil
	}
}

func tailFileHandler() server.ToolHandlerFunc {
	return func(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		host, err := req.RequireString("host")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		path, err := req.RequireString("path")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		return text(tailFileJSON(host, path, req.GetInt("lines", 200))), nil
	}
}

func grepFileHandler() server.ToolHandlerFunc {
	return func(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		host, err := req.RequireString("host")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		path, err := req.RequireString("path")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		keyword, err := req.RequireString("keyword")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		return text(grepFileJSON(host, path, keyword,
			req.GetBool("ignore_case", true),
			req.GetInt("context", 3), req.GetInt("max_matches", 100))), nil
	}
}

func listDirectoryHandler() server.ToolHandlerFunc {
	return func(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		host, err := req.RequireString("host")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		path, err := req.RequireString("path")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		return text(listDirectoryJSON(host, path,
			req.GetBool("recursive", false),
			req.GetInt("depth", 2), req.GetInt("max_entries", 500))), nil
	}
}

// ---- security_inspection（server.py:1521-1553）----

// inspectData sections 键序 = Python collectors 列表序；值为子项完整信封的
// 原样嵌入（json.RawMessage，与 Python dict 嵌套 dict 的 wire 形态一致）。
type inspectData struct {
	SystemInfo    json.RawMessage `json:"system_info"`
	NetworkStatus json.RawMessage `json:"network_status"`
	Services      json.RawMessage `json:"services"`
	Processes     json.RawMessage `json:"processes"`
	Filesystem    json.RawMessage `json:"filesystem"`
	Storage       json.RawMessage `json:"storage"`
	SecurityLogs  json.RawMessage `json:"security_logs"`
}

// securityInspectionJSON security_inspection 主体：顺序调 7 个进程内 collect
// payload 函数（同 host 经 runFn 复用连接池），任一子项 panic 单独 SFail、
// 不中断整体。
func securityInspectionJSON(host string) string {
	var d inspectData
	run := func(dst *json.RawMessage, name string, fn func(string) string) {
		// Python try/except Exception 的 Go 承载：collect 链路错误不抛
		// （RunResult 错误进 stderr），仅 panic（防御性边界）映射 SFail。
		defer func() {
			if r := recover(); r != nil {
				*dst = json.RawMessage(SFail(fmt.Sprintf("subsection %s failed: %v", name, r)))
			}
		}()
		*dst = json.RawMessage(fn(host))
	}
	run(&d.SystemInfo, "system_info", collectSystemInfoJSON)
	run(&d.NetworkStatus, "network_status", func(h string) string { return collectNetworkStatusJSON(h, "", 0) })
	run(&d.Services, "services", func(h string) string { return collectServiceInfoJSON(h, "") })
	run(&d.Processes, "processes", func(h string) string { return collectProcessInfoJSON(h, "", 30) })
	run(&d.Filesystem, "filesystem", func(h string) string { return collectFilesystemJSON(h, "/", true, true) })
	run(&d.Storage, "storage", func(h string) string { return collectStorageJSON(h, "") })
	run(&d.SecurityLogs, "security_logs", func(h string) string { return collectSecurityLogsJSON(h, "", "", "all", "", 200) })
	return SOK("security inspection completed", d)
}

func securityInspectionHandler() server.ToolHandlerFunc {
	return func(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		host, err := req.RequireString("host")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		return text(securityInspectionJSON(host)), nil
	}
}

// ---- 注册（serverkit 快照即 manifest 单源）----

// Register 注册 security-assistant 的十二工具（顺序对齐 server.py 定义序）。
// 各描述为 server.py @mcp.tool docstring 首行逐字。
func Register(r *serverkit.Registrar) {
	r.Add(mcp.NewTool("collect_security_logs",
		serverkit.ReadOnly(),
		mcp.WithDescription("采集 Linux 主机安全相关日志（结构化）。"),
		mcp.WithString("host", mcp.Required()),
		mcp.WithString("start_time"),
		mcp.WithString("end_time"),
		mcp.WithString("log_type", mcp.DefaultString("all")),
		mcp.WithString("keyword"),
		mcp.WithNumber("lines", mcp.DefaultNumber(200)),
	), securityLogsHandler())

	r.Add(mcp.NewTool("collect_system_info",
		serverkit.ReadOnly(),
		mcp.WithDescription("采集 Linux 主机系统基础信息（结构化）。"),
		mcp.WithString("host", mcp.Required()),
	), systemInfoHandler())

	r.Add(mcp.NewTool("collect_network_status",
		serverkit.ReadOnly(),
		mcp.WithDescription("采集 Linux 主机网络状态（结构化）。"),
		mcp.WithString("host", mcp.Required()),
		mcp.WithString("interface"),
		mcp.WithNumber("port"),
	), networkStatusHandler())

	r.Add(mcp.NewTool("collect_service_info",
		serverkit.ReadOnly(),
		mcp.WithDescription("采集 Linux 主机 systemd 服务信息（结构化）。"),
		mcp.WithString("host", mcp.Required()),
		mcp.WithString("service_name"),
	), serviceInfoHandler())

	r.Add(mcp.NewTool("collect_process_info",
		serverkit.ReadOnly(),
		mcp.WithDescription("采集 Linux 主机进程信息（结构化）。"),
		mcp.WithString("host", mcp.Required()),
		mcp.WithString("process_name"),
		mcp.WithNumber("top_n", mcp.DefaultNumber(30)),
	), processInfoHandler())

	r.Add(mcp.NewTool("collect_filesystem",
		serverkit.ReadOnly(),
		mcp.WithDescription("采集 Linux 主机文件系统安全相关信息（结构化）。"),
		mcp.WithString("host", mcp.Required()),
		mcp.WithString("path", mcp.DefaultString("/")),
		mcp.WithBoolean("scan_suid", mcp.DefaultBool(true)),
		mcp.WithBoolean("scan_world_writable", mcp.DefaultBool(true)),
	), filesystemHandler())

	r.Add(mcp.NewTool("collect_storage",
		serverkit.ReadOnly(),
		mcp.WithDescription("采集 Linux 主机存储信息（结构化）。"),
		mcp.WithString("host", mcp.Required()),
		mcp.WithString("device"),
	), storageHandler())

	r.Add(mcp.NewTool("read_file",
		serverkit.ReadOnly(),
		mcp.WithDescription("读取指定文本文件的内容（结构化）。"),
		mcp.WithString("host", mcp.Required()),
		mcp.WithString("path", mcp.Required()),
		mcp.WithNumber("start_line"),
		mcp.WithNumber("end_line"),
		mcp.WithNumber("max_lines", mcp.DefaultNumber(200)),
	), readFileHandler())

	r.Add(mcp.NewTool("tail_file",
		serverkit.ReadOnly(),
		mcp.WithDescription("读取日志或文本文件最后若干行（结构化）。"),
		mcp.WithString("host", mcp.Required()),
		mcp.WithString("path", mcp.Required()),
		mcp.WithNumber("lines", mcp.DefaultNumber(200)),
	), tailFileHandler())

	r.Add(mcp.NewTool("grep_file",
		serverkit.ReadOnly(),
		mcp.WithDescription("在文本文件中搜索关键字（结构化）。"),
		mcp.WithString("host", mcp.Required()),
		mcp.WithString("path", mcp.Required()),
		mcp.WithString("keyword", mcp.Required()),
		mcp.WithBoolean("ignore_case", mcp.DefaultBool(true)),
		mcp.WithNumber("context", mcp.DefaultNumber(3)),
		mcp.WithNumber("max_matches", mcp.DefaultNumber(100)),
	), grepFileHandler())

	r.Add(mcp.NewTool("list_directory",
		serverkit.ReadOnly(),
		mcp.WithDescription("查看目录内容（结构化）。"),
		mcp.WithString("host", mcp.Required()),
		mcp.WithString("path", mcp.Required()),
		mcp.WithBoolean("recursive", mcp.DefaultBool(false)),
		mcp.WithNumber("depth", mcp.DefaultNumber(2)),
		mcp.WithNumber("max_entries", mcp.DefaultNumber(500)),
	), listDirectoryHandler())

	r.Add(mcp.NewTool("security_inspection",
		serverkit.ReadOnly(),
		mcp.WithDescription("对主机执行统一只读安全数据采集。"),
		mcp.WithString("host", mcp.Required()),
	), securityInspectionHandler())
}
