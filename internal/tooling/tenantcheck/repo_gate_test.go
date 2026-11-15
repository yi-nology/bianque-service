package tenantcheck

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// repoRoot 定位仓根（本包位于 internal/tooling/tenantcheck）。
func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := findRepoRoot(".")
	if err != nil {
		t.Fatalf("定位仓根失败: %v", err)
	}
	return root
}

// TestRepoGate 仓级门禁：真实仓内不得有租户表登记缺口。
//
// 这道测试就是「漏登记即红」的落地点——它随 `go test ./internal/...` 跑。
//
// ⚠️ 读面证据 / Viewer 丢弃 / 登记面漂移三条已由 architecture-check 的
// tenant_gate 判据承接（批次五百八十一收编），本测试只覆盖剩下的 RLS 登记面。
func TestRepoGate(t *testing.T) {
	rep, err := Check(repoRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range rep.Violations {
		t.Errorf("租户表登记缺口: %s", v)
	}
	if len(rep.Violations) > 0 {
		t.Fatalf("租户表登记门禁: %d 处缺口", len(rep.Violations))
	}
	if rep.TenantTableCount == 0 {
		t.Fatalf("租户表数为 0——判据面退化成永不报警（推导失效？）")
	}
}

// TestRepoGateTeeth 牙齿自测：把仓内模型层复制到临时目录，注入一个
// 「带 TeamID 但未在 tenantpolicy 登记」的模型，断言门禁**抓住**它。
//
// 没有这一步，门禁可能因为「判据面推导失效」而恒绿（形同虚设）。
func TestRepoGateTeeth(t *testing.T) {
	src := repoRoot(t)
	dst := t.TempDir()
	copyTree(t, filepath.Join(src, "internal/model"), filepath.Join(dst, "internal/model"))
	// 注入探针：带 TeamID（租户域）+ TableName（可解析表名）+ 未登记。
	probe := `package model

// LeakProbe 变异探针：带 TeamID 却未在 tenantpolicy 登记（门禁必须抓住它）。
type LeakProbe struct {
	ID     string
	TeamID string
}

func (LeakProbe) TableName() string { return "bq_leak_probe_unregistered" }
`
	writeFixture(t, dst, "internal/model/leakprobe.go", probe)

	rep, err := Check(dst)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, v := range rep.Violations {
		if v.Rule == RulePolicyMissing && strings.Contains(v.File, "leakprobe.go") {
			found = true
			t.Logf("门禁抓住变异: %s", v)
		}
	}
	if !found {
		t.Fatalf("门禁未抓住未登记探针（规则 %s）——判据面可能已失效；实际违反: %v",
			RulePolicyMissing, rulesOf(rep))
	}
}

// copyTree 递归复制 .go 源文件（非测试文件）。
func copyTree(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, rerr := filepath.Rel(src, p)
		if rerr != nil {
			return rerr
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		in, oerr := os.Open(p)
		if oerr != nil {
			return oerr
		}
		defer in.Close()
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		out, cerr := os.Create(target)
		if cerr != nil {
			return cerr
		}
		defer out.Close()
		_, werr := io.Copy(out, in)
		return werr
	})
	if err != nil {
		t.Fatal(err)
	}
}
