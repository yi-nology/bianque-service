// mcpcall — e2e/devtools 用 MCP 客户端（批次九十六）：对 bianque MCP Server 形态
// 发 Streamable HTTP JSON-RPC。用法：
//
//	mcpcall -addr 127.0.0.1:8976 -token tok tools/list
//	mcpcall -addr ... -token ... tools/call -name create_session -args '{"entry":"query","input":"x"}'
//
// 输出：单行 JSON（tools/list=工具名数组；tools/call=结果文本原文；create/get 等同
// tools/call）——断言按字面量 grep（jx 同哲学）。stderr 走诊断。仅供测试，非产品客户端。
package main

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

func main() {
	addr := flag.String("addr", "127.0.0.1:8976", "MCP Server 地址（host:port）")
	token := flag.String("token", "", "Bearer token")
	flag.Parse()
	args := flag.Args()
	if len(args) < 1 {
		fmt.Fprintln(os.Stderr, `用法: mcpcall [-addr] [-token] tools/list | tools/call -name X [-args '{"k":"v"}']`)
		os.Exit(2)
	}
	method := args[0]

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	cl, err := client.NewStreamableHttpClient("http://"+*addr+"/mcp", // mcp-go StreamableHTTPServer 缺省端点 /mcp
		transport.WithHTTPHeaders(map[string]string{"Authorization": "Bearer " + *token}))
	if err != nil {
		fmt.Fprintln(os.Stderr, "client:", err)
		os.Exit(1)
	}

	initReq := mcp.InitializeRequest{}
	initReq.Params.ProtocolVersion = mcp.LATEST_PROTOCOL_VERSION
	initReq.Params.ClientInfo = mcp.Implementation{Name: "mcpcall", Version: "0.1.0"}
	if _, err := cl.Initialize(ctx, initReq); err != nil {
		fmt.Fprintln(os.Stderr, "initialize:", err)
		os.Exit(1)
	}

	switch method {
	case "tools/list":
		res, err := cl.ListTools(ctx, mcp.ListToolsRequest{})
		if err != nil {
			fmt.Fprintln(os.Stderr, "tools/list:", err)
			os.Exit(1)
		}
		names := make([]string, 0, len(res.Tools))
		for _, tl := range res.Tools {
			names = append(names, tl.Name)
		}
		out, _ := json.Marshal(names)
		fmt.Println(string(out))
	case "tools/call":
		fs := flag.NewFlagSet("tools/call", flag.ExitOnError)
		name := fs.String("name", "", "工具名")
		rawArgs := fs.String("args", "{}", "工具参数 JSON")
		_ = fs.Parse(args[1:])
		if *name == "" {
			fmt.Fprintln(os.Stderr, "tools/call 需 -name")
			os.Exit(2)
		}
		var callArgs map[string]any
		if err := json.Unmarshal([]byte(*rawArgs), &callArgs); err != nil {
			fmt.Fprintln(os.Stderr, "args JSON 非法:", err)
			os.Exit(2)
		}
		req := mcp.CallToolRequest{}
		req.Params.Name = *name
		req.Params.Arguments = callArgs
		res, err := cl.CallTool(ctx, req)
		if err != nil {
			fmt.Fprintln(os.Stderr, "tools/call:", err)
			os.Exit(1)
		}
		if len(res.Content) == 0 {
			fmt.Fprintln(os.Stderr, "空结果")
			os.Exit(1)
		}
		if tc, ok := res.Content[0].(mcp.TextContent); ok {
			fmt.Println(tc.Text)
			return
		}
		out, _ := json.Marshal(res.Content)
		fmt.Println(string(out))
	default:
		fmt.Fprintln(os.Stderr, "未知 method:", method)
		os.Exit(2)
	}
}
