// mcpcall — e2e/devtools 用 MCP 客户端（批次九十六）：对 bianque MCP Server 形态
// 发 Streamable HTTP JSON-RPC。用法：
//
//	mcpcall -addr 127.0.0.1:8976 -token tok tools/list
//	mcpcall -addr ... -token ... tools/call -name create_session -args '{"entry":"query","input":"x"}'
//
// 输出：单行 JSON（tools/list=工具名数组；tools/call=结果文本原文；create/get 等同
// tools/call）——断言按字面量 grep（jx 同哲学）。stderr 走诊断。仅供测试，非产品客户端。
//
// 入口形态（批次三百五十六 cmd 入口收拢）：实现下沉为可导入包，Main(args) 返回
// 退出码；命令行面由 internal/e2etool 族门面分发（bianque e2e mcpcall …）。
package mcpcall

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/client/transport"
	"github.com/mark3labs/mcp-go/mcp"
)

// Main 是命令行入口：发一次 MCP 调用并打印结果，返回进程退出码。
func Main(args []string) int {
	fs := flag.NewFlagSet("mcpcall", flag.ExitOnError)
	addr := fs.String("addr", "127.0.0.1:8976", "MCP Server 地址（host:port）")
	token := fs.String("token", "", "Bearer token")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	rest := fs.Args()
	if len(rest) < 1 {
		fmt.Fprintln(os.Stderr, `用法: mcpcall [-addr] [-token] tools/list | tools/call -name X [-args '{"k":"v"}']`)
		return 2
	}
	args = rest
	method := args[0]

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	cl, err := client.NewStreamableHttpClient("http://"+*addr+"/mcp", // mcp-go StreamableHTTPServer 缺省端点 /mcp
		transport.WithHTTPHeaders(map[string]string{"Authorization": "Bearer " + *token}))
	if err != nil {
		fmt.Fprintln(os.Stderr, "client:", err)
		return 1
	}

	initReq := mcp.InitializeRequest{}
	initReq.Params.ProtocolVersion = mcp.LATEST_PROTOCOL_VERSION
	initReq.Params.ClientInfo = mcp.Implementation{Name: "mcpcall", Version: "0.1.0"}
	if _, err := cl.Initialize(ctx, initReq); err != nil {
		fmt.Fprintln(os.Stderr, "initialize:", err)
		return 1
	}

	switch method {
	case "tools/list":
		res, err := cl.ListTools(ctx, mcp.ListToolsRequest{})
		if err != nil {
			fmt.Fprintln(os.Stderr, "tools/list:", err)
			return 1
		}
		names := make([]string, 0, len(res.Tools))
		for _, tl := range res.Tools {
			names = append(names, tl.Name)
		}
		out, _ := json.Marshal(names)
		fmt.Println(string(out))
	case "tools/call":
		// 独立 FlagSet（不叫 fs：与外层同名 FlagSet 同作用域会重声明）——
		// tools/call 的 -name/-args 是**本次调用的**参数，与全局 -addr/-token 无关。
		cfs := flag.NewFlagSet("tools/call", flag.ExitOnError)
		name := cfs.String("name", "", "工具名")
		rawArgs := cfs.String("args", "{}", "工具参数 JSON")
		_ = cfs.Parse(args[1:])
		if *name == "" {
			fmt.Fprintln(os.Stderr, "tools/call 需 -name")
			return 2
		}
		var callArgs map[string]any
		if err := json.Unmarshal([]byte(*rawArgs), &callArgs); err != nil {
			fmt.Fprintln(os.Stderr, "args JSON 非法:", err)
			return 2
		}
		req := mcp.CallToolRequest{}
		req.Params.Name = *name
		req.Params.Arguments = callArgs
		res, err := cl.CallTool(ctx, req)
		if err != nil {
			fmt.Fprintln(os.Stderr, "tools/call:", err)
			return 1
		}
		if len(res.Content) == 0 {
			fmt.Fprintln(os.Stderr, "空结果")
			return 1
		}
		if tc, ok := res.Content[0].(mcp.TextContent); ok {
			fmt.Println(tc.Text)
			return 0
		}
		out, _ := json.Marshal(res.Content)
		fmt.Println(string(out))
	default:
		fmt.Fprintln(os.Stderr, "未知 method:", method)
		return 2
	}
	return 0
}
