// 跨包消费路径测试：以外部包（如 main 的 manifest/selfcheck）视角，
// 只经导出 API——Build / Tools / *server.MCPServer——完成注册与查询，
// 不启动 stdio、拿不到任何未导出符号，证明 Task 5 的消费路径成立。
package serverkit_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"

	"git.enjoye.top/enjoydream/bianque/tools/serverkit"
)

func TestBuildThenToolsAcrossPackages(t *testing.T) {
	srv := serverkit.Build("manifest-probe", "0.1.0", func(r *serverkit.Registrar) {
		r.Add(mcp.NewTool("probe_tool",
			mcp.WithDescription("probe description"),
			mcp.WithString("host", mcp.Required(), mcp.Description("target host")),
		), func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return mcp.NewToolResultText("ok"), nil
		})
	})
	if srv == nil {
		t.Fatal("Build returned nil *server.MCPServer")
	}

	metas := serverkit.Tools("manifest-probe")
	if len(metas) != 1 {
		t.Fatalf("Tools(manifest-probe) after cross-package Build = %d metas, want 1", len(metas))
	}
	if metas[0].Name != "probe_tool" || metas[0].Desc != "probe description" {
		t.Fatalf("Tools(manifest-probe) = %+v, want [{probe_tool probe description}]", metas)
	}

	// 返回的 MCPServer 支持进程内断言（manifest/selfcheck 可继续用 tools/list 核对）。
	resp := srv.HandleMessage(context.Background(),
		json.RawMessage(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	b, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("marshal tools/list response: %v", err)
	}
	var m struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("unmarshal tools/list response %s: %v", b, err)
	}
	if len(m.Result.Tools) != 1 || m.Result.Tools[0].Name != "probe_tool" {
		t.Fatalf("tools/list = %+v, want [probe_tool]", m.Result.Tools)
	}
}
