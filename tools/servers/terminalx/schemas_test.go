package terminalx

import (
	"encoding/json"
	"strings"
	"testing"

	jsonschema "github.com/santhosh-tekuri/jsonschema/v6"

	"git.enjoye.top/enjoydream/bianque/tools/result"
	"git.enjoye.top/enjoydream/bianque/tools/serverkit"
)

// TestTerminalSessionSchemaConformance terminal_session 声明 schema 与真实载荷
// 对拍（批次一百一十）：_ok 三 action 数据体 + _err 错误信封全谱；反例=缺键/
// 类型漂移/多余键必须被拒。
func TestTerminalSessionSchemaConformance(t *testing.T) {
	validateSchema(t, "SchemaTerminalSession", serverkit.SchemaTerminalSession,
		[]string{
			result.OK(createdSession{SessionID: "s-1", Host: "web-01"}),
			result.OK(closedSession{Closed: "s-1"}),
			result.OK(sessionList{Sessions: []SessionView{
				{SessionID: "s-1", Host: "web-01", Cwd: "/root", CreatedAt: 1700000000, LastActive: 1700000100},
			}}),
			result.Err(result.CodeSessionNotFound, "会话 s-9 不存在", ""),
		},
		[]string{
			`{"success":true,"data":{"session_id":"s-1"}}`,                                                  // create 形态缺 host
			`{"success":true,"data":{"closed":1}}`,                                                          // closed 类型漂移
			`{"success":true,"data":{"sessions":[{"session_id":"s","host":"h","cwd":"/","created_at":1}]}}`, // 视图缺 last_active
			`{"success":false,"error":{"code":"X","message":"m"}}`,                                          // error 缺 suggestion
			`{"success":true,"data":{"session_id":"s","host":"h"},"note":1}`,                                // 信封多余键
		})
}

// validateSchema 编译 schema 后逐例校验（与 serverkit structured_test 同口径的
// 包内副本）。
func validateSchema(t *testing.T, name, schemaJSON string, okCases, badCases []string) {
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
	check := func(instance string, wantOK bool) {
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
		check(c, true)
	}
	for _, c := range badCases {
		check(c, false)
	}
}
