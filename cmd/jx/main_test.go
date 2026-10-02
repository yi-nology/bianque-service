package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPySemantics(t *testing.T) {
	v, err := decode(strings.NewReader(`{"b":true,"f":3.0,"n":7,"s":"x","a":["p","q"],"nil":null}`))
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		path, want string
	}{
		{"b", "True"}, {"f", "3.0"}, {"n", "7"}, {"s", "x"},
		{"a", "['p', 'q']"}, {"nil", ""}, {"missing", ""},
	}
	for _, c := range cases {
		if got := pyPrint(nav(v, c.path)); got != c.want {
			t.Errorf("get %s = %q, want %q", c.path, got, c.want)
		}
	}
}

func TestFiltersAndPick(t *testing.T) {
	v, _ := decode(strings.NewReader(`{"l":[{"s":"a","ok":true},{"s":"b","ok":false}]}`))
	if got := len(filterList(nav(v, "l"), []string{"ok=true"})); got != 1 {
		t.Errorf("filter ok=true → %d, want 1", got)
	}
	if got := pyPrint(nav(v, "l[1]")); got != "{'ok': False, 's': 'b'}" {
		t.Errorf("l[1] = %q", got)
	}
}

func TestBodyExtra(t *testing.T) {
	obj := map[string]any{"entry": "incident", "input": "查一下", "host": "localhost"}
	merged := map[string]any{}
	for k, v := range obj {
		merged[k] = v
	}
	if err := json.Unmarshal([]byte(`{"policy_mode":"auto"}`), &merged); err != nil {
		t.Fatal(err)
	}
	if merged["policy_mode"] != "auto" || merged["input"] != "查一下" {
		t.Fatalf("merge 结果异常: %v", merged)
	}
}
