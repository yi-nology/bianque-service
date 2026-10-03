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

// 批次九十：Loki/ES 源渲染——两段物化、token 带出、缺 token 的段省略 token 行。
func TestRenderDatasourcesLokiElastic(t *testing.T) {
	out, err := renderDatasourcesYAML("obs", map[string]string{
		"prometheus_url": "http://prom:9090",
		"loki_url":       "http://loki:3100",
		"loki_token":     "lk-tok",
		"es_url":         "http://es:9200",
	}, "/staging")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"loki:", "url: http://loki:3100", "token: lk-tok", "elastic:", "url: http://es:9200"} {
		if !strings.Contains(out, want) {
			t.Fatalf("输出缺 %q:\n%s", want, out)
		}
	}
	// es 填了地址没填 token：合法匿名，token 行省略且不出孤儿行
	if strings.Contains(out, "es_token") {
		t.Fatalf("未填 token 不应物化:\n%s", out)
	}
	// 只填 loki_url 一项也应合法（五源任一非空即可）
	if _, err := renderDatasourcesYAML("loki-only", map[string]string{"loki_url": "http://loki:3100"}, "/staging"); err != nil {
		t.Fatalf("仅 Loki 源应合法: %v", err)
	}
}

// n8n 源渲染（n8n-ops 包批次）：url+api_key 两段物化；孤儿 key 不输出。
func TestRenderDatasourcesN8n(t *testing.T) {
	out, err := renderDatasourcesYAML("auto", map[string]string{
		"prometheus_url": "http://prom:9090",
		"n8n_url":        "http://n8n:5678",
		"n8n_api_key":    "nk-1",
	}, "/staging")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"n8n:", "url: http://n8n:5678", "token: nk-1"} {
		if !strings.Contains(out, want) {
			t.Fatalf("输出缺 %q:\n%s", want, out)
		}
	}
	// 只填 n8n_api_key 没填地址：段不输出，token 静默不物化；其余源也空时拒绝
	if _, err := renderDatasourcesYAML("orphan", map[string]string{"n8n_api_key": "nk-2"}, "/staging"); err == nil {
		t.Fatal("孤儿 key 应随全空拒绝")
	}
}
