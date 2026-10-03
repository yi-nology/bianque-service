package serverkit

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
	jsonschema "github.com/santhosh-tekuri/jsonschema/v6"

	"git.enjoye.top/enjoydream/bianque/tools/result"
)

// TestStructuredRawResultDoubleWrite 双通道同源字节：text 镜像与 structuredContent
// 出自同一次 result.Marshal，线上 MarshalJSON 两通道值逐字节一致（契约文档「传输层」）。
func TestStructuredRawResultDoubleWrite(t *testing.T) {
	for _, payload := range []string{
		result.OK(result.ShellData{Stdout: "out", Stderr: "err", ExitCode: 0}),
		result.Err(result.CodeHostUnreachable, "unreachable", "check host"),
		result.ConfirmationRequired("abc123", "high", "需要确认"),
	} {
		res := StructuredRawResult(payload)
		tc, ok := res.Content[0].(mcp.TextContent)
		if !ok {
			t.Fatalf("content[0] 类型 %T, want mcp.TextContent", res.Content[0])
		}
		if tc.Text != payload {
			t.Errorf("text 镜像漂移: got %q", tc.Text)
		}
		if string(res.RawStructuredContent) != payload {
			t.Errorf("structuredContent 与内层信封不同字节: got %q", res.RawStructuredContent)
		}
		if res.IsError {
			t.Error("业务信封不得置 isError（业务失败在信封内，不在传输层）")
		}
		// 线上形态：agentkit 侧 json.Marshal(result) 的 structuredContent 字段
		var wire struct {
			Content []mcp.TextContent `json:"content"`
			Struct  json.RawMessage   `json:"structuredContent"`
		}
		b, err := json.Marshal(res)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		if err := json.Unmarshal(b, &wire); err != nil {
			t.Fatalf("unmarshal wire: %v", err)
		}
		if len(wire.Content) != 1 || wire.Content[0].Text != payload {
			t.Errorf("线上 content 镜像漂移: %+v", wire.Content)
		}
		if string(wire.Struct) != payload {
			t.Errorf("线上 structuredContent 漂移: got %q", wire.Struct)
		}
	}
}

// TestSchemasConformance 声明 schema 与内层信封形态对拍（服务端 MUST conform 的
// 兜底）：正例=terminal 三形态 + probe 四分支全过；反例=缺 required 键必须被拒。
func TestSchemasConformance(t *testing.T) {
	shellOK := []string{
		result.OK(result.ShellData{Stdout: "o", Stderr: "", ExitCode: 0}),
		result.OK(result.ShellData{Stdout: "", Stderr: "boom", ExitCode: 2}), // exit≠0 仍 _ok
		result.Err(result.CodeBlacklisted, "rm -rf /", "不要这么干"),
		result.Err(result.CodeInvalidParams, "缺参", ""), // suggestion 空串键必须保留
		result.ConfirmationRequired("abcd", "medium", "写操作待确认"),
	}
	shellBad := []string{
		`{"success":true}`, // 缺 data 三键
		`{"success":true,"data":{"stdout":"o","stderr":"e"}}`,  // 缺 exit_code
		`{"success":false,"error":{"code":"X","message":"m"}}`, // 缺 suggestion
		`{"success":false}`, // 三形态皆不匹配
	}
	validate(t, "SchemaShellExec", SchemaShellExec, shellOK, shellBad)

	probeOK := []string{
		`{"local":true,"reachable":true,"host":"h"}`,
		`{"local":false,"reachable":false,"host":"h","reason":"timeout"}`,
		`{"local":false,"reachable":false,"reason":"host 为空"}`, // 空 host 分支 host 缺省
		`{"local":false,"reachable":true,"host":"h"}`,
	}
	probeBad := []string{
		`{"local":true}`,                    // 缺 reachable
		`{"reachable":false,"local":"yes"}`, // local 类型漂移
		`{"local":false,"reachable":false,"extra":1}`,
	}
	validate(t, "SchemaProbeHost", SchemaProbeHost, probeOK, probeBad)
}

func validate(t *testing.T, name, schemaJSON string, okCases, badCases []string) {
	t.Helper()
	doc, err := jsonschema.UnmarshalJSON(strings.NewReader(schemaJSON))
	if err != nil {
		t.Fatalf("%s 编译失败: %v", name, err)
	}
	c := jsonschema.NewCompiler()
	if err := c.AddResource("schema.json", doc); err != nil {
		t.Fatalf("%s 编译失败: %v", name, err)
	}
	sch, err := c.Compile("schema.json")
	if err != nil {
		t.Fatalf("%s 编译失败: %v", name, err)
	}
	validateCase := func(instance string, wantOK bool) {
		t.Helper()
		var v any
		if err := json.Unmarshal([]byte(instance), &v); err != nil {
			t.Fatalf("%s 实例非 JSON: %v", name, err)
		}
		err := sch.Validate(v)
		switch {
		case wantOK && err != nil:
			t.Errorf("%s 正例被拒: %v\n%s", name, err, instance)
		case !wantOK && err == nil:
			t.Errorf("%s 反例放行:\n%s", name, instance)
		}
	}
	for _, c := range okCases {
		validateCase(c, true)
	}
	for _, c := range badCases {
		validateCase(c, false)
	}
}
