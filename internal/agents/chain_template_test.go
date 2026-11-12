package agents_test

// 链模板变量拼写守门（批次一百二十七）：引擎 chainRender 用 strings.Replacer 精确
// 匹配渲染，拼错的占位符（如 {{followup}} 缺 s）不会报错、会以字面量原样进入下游
// 专家 prompt——pack-lint 与 hub validator 均不校验变量拼写，本测试是唯一闸门。
// 引擎侧新增模板变量时须同步扩充 allow 集合（scheduler/chain_eval.go chainRender）。

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

func TestSeedChainTemplateVariablesKnown(t *testing.T) {
	dir, err := filepath.Abs(filepath.Join(".", "seed"))
	if err != nil {
		t.Fatal(err)
	}
	out, err := agents.LoadExperts(os.DirFS(dir), 4)
	if err != nil {
		t.Fatalf("seed 加载失败: %v", err)
	}
	if len(out.Chains) == 0 {
		t.Fatal("seed 应含至少一条包链")
	}
	allow := map[string]bool{"input": true, "host": true, "summary": true, "followups": true}
	re := regexp.MustCompile(`\{\{\s*(\w+)\s*\}\}`)

	var check func(path string, v any)
	check = func(path string, v any) {
		switch x := v.(type) {
		case string:
			for _, m := range re.FindAllStringSubmatch(x, -1) {
				if !allow[m[1]] {
					t.Errorf("%s: 未知模板变量 {{%s}}（chainRender 不认识，将按字面量进下游 prompt）", path, m[1])
				}
			}
		case map[string]any:
			for k, vv := range x {
				check(path+"."+k, vv)
			}
		case []any:
			for i, vv := range x {
				check(fmt.Sprintf("%s[%d]", path, i), vv)
			}
		}
	}
	for slug, ch := range out.Chains {
		raw, err := json.Marshal(ch)
		if err != nil {
			t.Fatalf("链 %s 序列化失败: %v", slug, err)
		}
		var tree any
		if err := json.Unmarshal(raw, &tree); err != nil {
			t.Fatalf("链 %s 反序列化失败: %v", slug, err)
		}
		check("chain:"+slug, tree)
	}
	if t.Failed() {
		keys := make([]string, 0, len(allow))
		for k := range allow {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		t.Logf("允许的模板变量: %v", keys)
	}
}
