package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 这份用例覆盖 policy 的**加载面**（LoadPolicy）与行过滤器的解码面
// （decodeLineFilters）——两者此前零覆盖，于是「仓内单源 policy 能不能被
// 自己的加载器读懂」「YAML 里写的行过滤器有没有真的接上导出面」这两件事
// 无人查。

// TestLoadPolicyReadsFile 加载器能从文件读出完整 policy。
func TestLoadPolicyReadsFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "policy.yaml")
	if err := os.WriteFile(path, []byte(minPolicy), 0o644); err != nil {
		t.Fatal(err)
	}
	pol, err := LoadPolicy(path)
	if err != nil {
		t.Fatalf("LoadPolicy: %v", err)
	}
	if pol.Public.Repo != "github.com/tuxbuddy/bianque" {
		t.Fatalf("公仓身份 = %q", pol.Public.Repo)
	}
	if len(pol.Forbidden) != 2 || len(pol.Rewrite) != 1 {
		t.Fatalf("规则解析数不对: forbidden=%d rewrite=%d", len(pol.Forbidden), len(pol.Rewrite))
	}
	if pol.ManagedManifest == "" {
		t.Fatal("manifest 缺省值缺失")
	}
}

// TestLoadPolicyMissingFileFails 读不到 policy 必须报错——不得静默用空策略
// （空策略 = 什么都禁不住 = 门禁形同虚设）。
func TestLoadPolicyMissingFileFails(t *testing.T) {
	_, err := LoadPolicy(filepath.Join(t.TempDir(), "absent.yaml"))
	if err == nil {
		t.Fatal("policy 文件读不到必须报错")
	}
	if !strings.Contains(err.Error(), "read policy") {
		t.Fatalf("错误应指明是读取失败: %v", err)
	}
}

// TestLoadPolicyShippedFileParses 仓内单源 policy 必须能被自己的加载器读懂。
//
// 这条是**两侧同源**的契约：内仓同步器与公仓 CI 复验面用的是同一份文件，
// 加载器读不懂就等于两侧口径已经分叉（而那时两边都还是绿的）。
func TestLoadPolicyShippedFileParses(t *testing.T) {
	pol, err := LoadPolicy(filepath.Join("..", "..", "..", "oss-sync-policy.yaml"))
	if err != nil {
		t.Fatalf("仓内 policy 解析失败: %v", err)
	}
	if pol.Public.Repo != "github.com/tuxbuddy/bianque" {
		t.Fatalf("公仓身份 = %q", pol.Public.Repo)
	}
	if len(pol.Rewrite) == 0 {
		t.Fatal("仓内 policy 的 rewrite 规则不得为空")
	}
	if len(pol.Exclude) == 0 {
		t.Fatal("仓内 policy 的 exclude 清单不得为空")
	}
}

// TestParsePolicyDecodesLineFilters 行过滤器是自由键值对，解码要逐条落位。
func TestParsePolicyDecodesLineFilters(t *testing.T) {
	raw := "public:\n" +
		"  repo: github.com/tuxbuddy/bianque\n" +
		"rewrite:\n" +
		"  - from: a\n" +
		"    to: b\n" +
		"line_filters:\n" +
		"  Makefile: 'deploy-215'\n" +
		"  secrets.txt: 'AKIA[0-9A-Z]+'\n"
	pol, err := ParsePolicy([]byte(raw))
	if err != nil {
		t.Fatalf("ParsePolicy: %v", err)
	}
	if len(pol.LineFilters) != 2 {
		t.Fatalf("line_filters = %d 条: %+v", len(pol.LineFilters), pol.LineFilters)
	}
	if pol.LineFilters["Makefile"] != "deploy-215" {
		t.Fatalf("Makefile 过滤器 = %q", pol.LineFilters["Makefile"])
	}
	if pol.LineFilters["secrets.txt"] != "AKIA[0-9A-Z]+" {
		t.Fatalf("secrets.txt 过滤器 = %q", pol.LineFilters["secrets.txt"])
	}
}

// TestLineFilterFromYAMLAppliesOnExport 从 YAML 一路走到导出结果：解码出来的
// 过滤器必须**真的生效**——否则「解码对了但没接上导出面」这类漂移无人查。
func TestLineFilterFromYAMLAppliesOnExport(t *testing.T) {
	pol, err := ParsePolicy([]byte("public:\n" +
		"  repo: github.com/tuxbuddy/bianque\n" +
		"rewrite:\n" +
		"  - from: x\n" +
		"    to: y\n" +
		"line_filters:\n" +
		"  Makefile: 'deploy-215'\n"))
	if err != nil {
		t.Fatal(err)
	}
	tree, err := Export(miniRepo(t), pol)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	mf, ok := tree["Makefile"]
	if !ok {
		t.Fatalf("Makefile 未导出: %+v", tree)
	}
	if strings.Contains(string(mf), "deploy-215") {
		t.Fatalf("行过滤器未生效: %q", mf)
	}
	if !strings.Contains(string(mf), "keep") {
		t.Fatalf("行过滤器误删了不该删的行: %q", mf)
	}
}
