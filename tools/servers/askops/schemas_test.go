package askops

import (
	"encoding/json"
	"strings"
	"testing"

	jsonschema "github.com/santhosh-tekuri/jsonschema/v6"

	"git.enjoye.top/enjoydream/bianque/tools/result"
	"git.enjoye.top/enjoydream/bianque/tools/serverkit"
)

// TestOutputSchemasConformance 声明 schema 与真实载荷序列化对拍（服务端 MUST
// conform 的兜底，批次一百一十）：正例=各 payload struct 的 Marshal 产物与裸错误
// dict；反例=缺恒在键/类型漂移/多余键必须被拒。
func TestOutputSchemasConformance(t *testing.T) {
	intPtr := func(i int) *int { return &i }

	validateSchema(t, "SchemaRunReadonly", serverkit.SchemaRunReadonly,
		[]string{
			result.Marshal(runReadonlyPayload{Command: "redis-cli INFO | head", Output: "out", ExitCode: intPtr(0), Truncated: false}),
			result.Marshal(runReadonlyPayload{Command: "c", Output: "partial", ExitCode: intPtr(124), Truncated: true, TimedOut: true}),
			result.BareError("host 校验失败"),
		},
		[]string{
			`{"command":"c","output":"o"}`,                            // 缺 truncated（恒在键）
			`{"command":"c","output":"o","truncated":1}`,              // truncated 类型漂移
			`{"command":"c","output":"o","truncated":true,"extra":1}`, // 多余键
			`{"success":true,"data":{}}`,                              // readonly 系是裸载荷，不信封包裹
		})

	validateSchema(t, "SchemaRunReadonlyBatch", serverkit.SchemaRunReadonlyBatch,
		[]string{
			result.Marshal(runReadonlyBatchPayload{Results: []runReadonlyPayload{
				{Command: "c1", Output: "o1", ExitCode: intPtr(0), Truncated: false},
				{Command: "c2", Output: "o2", Truncated: true},
			}}),
		},
		[]string{
			`{}`,                            // 缺 results
			`{"results":[{"command":"c"}]}`, // 项缺 output/truncated
		})

	validateSchema(t, "SchemaRunApproved", serverkit.SchemaRunApproved,
		[]string{
			result.Marshal(runApprovedPayload{Command: "systemctl restart nginx", ApprovalID: "ap-1", Output: "done", ExitCode: intPtr(0), Truncated: false}),
			result.BareError("执行凭据无效"),
		},
		[]string{
			`{"command":"c","output":"o","truncated":false}`,                                   // 缺 approval_id
			`{"command":"c","approval_id":"a","output":"o","truncated":false,"exit_code":"0"}`, // exit_code 类型漂移
		})

	validateSchema(t, "SchemaRunApprovedBatch", serverkit.SchemaRunApprovedBatch,
		[]string{
			result.Marshal(struct {
				Results []runApprovedPayload `json:"results"`
			}{Results: []runApprovedPayload{{Command: "c", ApprovalID: "a", Output: "o", Truncated: false}}}),
		},
		[]string{
			`{"results":[{"command":"c","output":"o"}]}`, // 项缺 approval_id/truncated
		})
}

// validateSchema 编译 schema 后逐例校验（与 serverkit structured_test 同口径的
// 包内副本——sanathosh-tekuri/jsonschema v6，实为客户端 SHOULD 校验的测试态落地）。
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
