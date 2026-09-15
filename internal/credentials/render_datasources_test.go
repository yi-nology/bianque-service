package credentials

import (
	"strings"
	"testing"
)

// datasources 渲染器：按非空源组合声明 YAML；token 缺省省略行；全空拒绝。
func TestRenderDatasourcesYAML(t *testing.T) {
	out, err := renderDatasourcesYAML("prod", map[string]string{
		"prometheus_url":    "http://prom:9090",
		"prometheus_token":  "tok-1",
		"alertmanager_url":  "http://am:9093",
		"nightingale_url":   "",
		"nightingale_token": "should-be-dropped",
	}, "/staging")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"prometheus:", "url: http://prom:9090", "token: tok-1", "alertmanager:", "url: http://am:9093"} {
		if !strings.Contains(out, want) {
			t.Fatalf("输出缺 %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "nightingale") || strings.Contains(out, "should-be-dropped") {
		t.Fatalf("空源段/孤儿 token 不应输出:\n%s", out)
	}

	if _, err := renderDatasourcesYAML("empty", map[string]string{}, "/staging"); err == nil {
		t.Fatal("全空字段应拒绝（至少一个数据源地址）")
	}
}
