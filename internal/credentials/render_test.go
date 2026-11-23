// 渲染面测试（补批575 gopkg/credstage 收编后本仓两个渲染入口零覆盖——
// pkgcov ratchet 记 Interpolate / KubeconfigServer 两面 0%）。
//
// 本仓只留**名字面**（实现单源在 gopkg/credstage），但渲染结果是用户直接看到的
// 凭据落盘内容：占位符没插上 ⇒ 写进磁盘的是占位符原文；kubeconfig 提取错 server
// ⇒ 工具连错集群。两面都必须有判据。
package credentials

import (
	"testing"
)

func TestInterpolatePlaceholders(t *testing.T) {
	got := Interpolate(
		"host=${name} dir=${staging_dir} user=${user} pass=${pass}",
		"inst1",
		map[string]string{"user": "alice", "pass": "s3cr3t"},
		"/staging/inst1",
	)
	want := "host=inst1 dir=/staging/inst1 user=alice pass=s3cr3t"
	if got != want {
		t.Errorf("Interpolate = %q，期望 %q", got, want)
	}
	// 未知占位符保持原样（不静默抹成空串——留痕便于发现拼错的字段名）
	if got := Interpolate("${unknown}", "n", nil, ""); got != "${unknown}" {
		t.Errorf("未知占位符 = %q，期望原样保留", got)
	}
	// 同一占位符出现多次 ⇒ 全部替换
	if got := Interpolate("${name}/${name}", "x", nil, ""); got != "x/x" {
		t.Errorf("重复占位符 = %q，期望 %q", got, "x/x")
	}
	// 缺字段 ⇒ 保留占位符原样（不插空串，避免把「没配」写成「配成空」）
	if got := Interpolate("user=${user}", "n", map[string]string{"other": "x"}, "/s"); got != "user=${user}" {
		t.Errorf("缺字段时 = %q，期望保留占位符原样", got)
	}
}

func TestKubeconfigServerPicksCurrentContextCluster(t *testing.T) {
	y := "apiVersion: v1\n" +
		"clusters:\n" +
		"- cluster:\n" +
		"    server: https://a.example:6443\n" +
		"  name: c1\n" +
		"- cluster:\n" +
		"    server: https://b.example:6443\n" +
		"  name: c2\n" +
		"contexts:\n" +
		"- context:\n" +
		"    cluster: c2\n" +
		"    user: u\n" +
		"  name: ctx2\n" +
		"current-context: ctx2\n"
	if got := KubeconfigServer(y); got != "https://b.example:6443" {
		t.Errorf("KubeconfigServer(current-context→c2) = %q，期望 %q", got, "https://b.example:6443")
	}

	// 无 current-context ⇒ 回退首个 cluster
	yNoCtx := "apiVersion: v1\n" +
		"clusters:\n" +
		"- cluster:\n" +
		"    server: https://a.example:6443\n" +
		"  name: c1\n" +
		"- cluster:\n" +
		"    server: https://b.example:6443\n" +
		"  name: c2\n"
	if got := KubeconfigServer(yNoCtx); got != "https://a.example:6443" {
		t.Errorf("KubeconfigServer(无 current-context) = %q，期望 %q", got, "https://a.example:6443")
	}

	// 解析失败 ⇒ 空串（不得回退成乱指一个 server）
	if got := KubeconfigServer("::: 这不是 YAML :::"); got != "" {
		t.Errorf("KubeconfigServer(非法 YAML) = %q，期望空串", got)
	}
}
