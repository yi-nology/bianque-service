package runtimeface

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
	"github.com/eino-contrib/jsonschema"

	"github.com/yi-nology/goagent-runtime/pipeline"
)

// fakeInvokable 可直调工具桩（Info + InvokableRun）。
type fakeInvokable struct {
	name    string
	desc    string
	params  *schema.ParamsOneOf
	gotArgs string
}

func (f *fakeInvokable) Info(_ context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{Name: f.name, Desc: f.desc, ParamsOneOf: f.params}, nil
}

func (f *fakeInvokable) InvokableRun(_ context.Context, args string, _ ...tool.Option) (string, error) {
	f.gotArgs = args
	return "out:" + args, nil
}

// plainInfoTool 只有 Info（非 InvokableTool）——转换必须整体失败（回落判据）。
type plainInfoTool struct{ name string }

func (t plainInfoTool) Info(_ context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{Name: t.name}, nil
}

// jsonSchemaOf 把 JSON Schema 原文解析成 eino ParamsOneOf（json_schema 形态）。
func jsonSchemaOf(t *testing.T, raw string) *schema.ParamsOneOf {
	t.Helper()
	var js jsonschema.Schema
	if err := json.Unmarshal([]byte(raw), &js); err != nil {
		t.Fatalf("构造 jsonschema 失败: %v", err)
	}
	return schema.NewParamsOneOfByJSONSchema(&js)
}

// TestPipelineToolsInvokable 可直调工具：名称/描述/参数模式回转 + Handler 直通。
func TestPipelineToolsInvokable(t *testing.T) {
	const paramsRaw = `{"type":"object","properties":{"text":{"type":"string"}}}`
	fk := &fakeInvokable{
		name:   "echo",
		desc:   "回显入参",
		params: jsonSchemaOf(t, paramsRaw),
	}
	out, err := PipelineTools(context.Background(), []tool.BaseTool{fk})
	if err != nil {
		t.Fatalf("转换失败: %v", err)
	}
	if len(out) != 1 {
		t.Fatalf("应转 1 个工具，got %d", len(out))
	}
	pt := out[0]
	if pt.Name != "echo" || pt.Description != "回显入参" {
		t.Fatalf("名称/描述转换错: %+v", pt)
	}
	var got map[string]any
	if err := json.Unmarshal(pt.Parameters, &got); err != nil {
		t.Fatalf("Parameters 应是合法 JSON Schema: %v", err)
	}
	if got["type"] != "object" {
		t.Fatalf("Parameters 应保留原文语义，got %v", got["type"])
	}
	// Handler 直通：入参原样到 InvokableRun、出参原样回。
	s, err := pt.Handler(context.Background(), []byte(`{"text":"hi"}`))
	if err != nil {
		t.Fatalf("Handler 执行失败: %v", err)
	}
	if s != `out:{"text":"hi"}` || fk.gotArgs != `{"text":"hi"}` {
		t.Fatalf("直通语义破坏: out=%q args=%q", s, fk.gotArgs)
	}
	// Safe 不声明（false=最弱处理，不冒领幂等）。
	if pt.Safe {
		t.Fatal("Safe 不得默认 true（幂等未经宿主断言）")
	}
}

// TestPipelineToolsParamsFormNoSchema params 形态不硬造 Schema（Parameters 缺省）。
func TestPipelineToolsParamsFormNoSchema(t *testing.T) {
	fk := &fakeInvokable{name: "p", params: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{})}
	out, err := PipelineTools(context.Background(), []tool.BaseTool{fk})
	if err != nil {
		t.Fatalf("转换失败: %v", err)
	}
	if out[0].Parameters != nil {
		t.Fatalf("params 形态不得硬造 Schema，got %s", out[0].Parameters)
	}
	// nil ParamsOneOf 同样缺省。
	fk2 := &fakeInvokable{name: "n"}
	out2, err := PipelineTools(context.Background(), []tool.BaseTool{fk2})
	if err != nil || out2[0].Parameters != nil {
		t.Fatalf("无参数模式应缺省: err=%v params=%s", err, out2[0].Parameters)
	}
}

// TestPipelineToolsNonInvokableFail 非可直调工具整体失败（全有或全无——
// 静默丢工具=prompt 通告与能力面失配）。
func TestPipelineToolsNonInvokableFail(t *testing.T) {
	_, err := PipelineTools(context.Background(), []tool.BaseTool{
		&fakeInvokable{name: "ok"},
		plainInfoTool{name: "plain"},
	})
	if err == nil {
		t.Fatal("混入非可直调工具必须整体失败")
	}
}

// TestPipelineToolsEmpty 空面=空结果零错误（无工具环节合法）。
func TestPipelineToolsEmpty(t *testing.T) {
	out, err := PipelineTools(context.Background(), nil)
	if err != nil || len(out) != 0 {
		t.Fatalf("空面应零错误空结果: err=%v len=%d", err, len(out))
	}
}

// TestAliasTools 别名条目化（面2，批669）：别名条目复制规范条目全部规格、
// Handler 直通同一执行体；重名/空名防护生效。
func TestAliasTools(t *testing.T) {
	handler := func(_ context.Context, _ []byte) (string, error) { return "hi", nil }
	base := []pipeline.Tool{{
		Name:        "mcp1.echo",
		Description: "回显",
		Parameters:  []byte(`{"type":"object"}`),
		Safe:        true,
		Handler:     handler,
	}}
	got := AliasTools(base, map[string][]string{"mcp1.echo": {"echo", ""}})
	if len(got) != 2 {
		t.Fatalf("应追加 1 条别名（空名跳过），got %d 条", len(got))
	}
	a := got[1]
	if a.Name != "echo" {
		t.Fatalf("别名条目名应为裸名，got %q", a.Name)
	}
	if a.Description != "回显" || string(a.Parameters) != `{"type":"object"}` || !a.Safe {
		t.Fatalf("别名条目应复制规范条目规格: %+v", a)
	}
	out, err := a.Handler(context.Background(), []byte(`{}`))
	if err != nil || out != "hi" {
		t.Fatalf("别名 Handler 应直通同一执行体: %q %v", out, err)
	}
	// 冲突防护：别名与既有条目同名 ⇒ 跳过（pipeline.New 重名 fail-fast 前置避让）。
	got2 := AliasTools(got, map[string][]string{"mcp1.echo": {"echo"}})
	if len(got2) != 2 {
		t.Fatalf("与既有条目同名的别名必须跳过，got %d 条", len(got2))
	}
}
