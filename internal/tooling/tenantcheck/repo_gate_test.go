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

// TestRepoGate 仓级门禁：真实仓内不得有租户隔离缺口。
//
// 这道测试就是「漏拼即红」的落地点——它随 `go test ./internal/...` 跑，
// 因此被 `make check` 的 cover-gate 覆盖（cover-gate 只跑 ./internal/...，
// 仓根 package main 的测试进不了它）。
func TestRepoGate(t *testing.T) {
	rep, err := Check(repoRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range rep.Violations {
		t.Errorf("租户隔离缺口: %s", v)
	}
	if len(rep.Violations) > 0 {
		t.Fatalf("租户隔离门禁: %d 处缺口", len(rep.Violations))
	}
	if rep.SurfaceCount == 0 {
		t.Fatalf("租户读面数为 0——判据面退化成永不报警（推导失效？）")
	}
}

// TestRepoGateTeeth 牙齿自测：把仓内模型层+服务层复制到临时目录，注入一个
// 「返回租户数据却无隔离判定」的探针函数，断言门禁**抓住**它。
//
// 没有这一步，门禁可能因为「判据面推导失效」而恒绿（形同虚设）。
// 注意：探针文件必须落在**不受共享判定面漂移检查影响**的位置，否则会被
// 判据 3 先行短路（退出码/红点会指向错的地方）。
func TestRepoGateTeeth(t *testing.T) {
	src := repoRoot(t)
	dst := t.TempDir()
	for _, dir := range []string{"internal/model", "internal/service"} {
		copyTree(t, filepath.Join(src, dir), filepath.Join(dst, dir))
	}
	// 注入探针：返回租户数据（model.Session 带 TeamID）却无任何隔离判定证据。
	probe := `package identity

import (
	"context"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// LeakProbe 变异探针：故意漏拼的租户读面（门禁必须抓住它）。
func LeakProbe(ctx context.Context, v Viewer) ([]*model.Session, error) {
	_ = v
	return nil, nil
}
`
	writeFixture(t, dst, "internal/service/identity/leakprobe.go", probe)

	rep, err := Check(dst)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, v := range rep.Violations {
		if v.Rule == RuleSurfaceMissing && strings.Contains(v.File, "leakprobe.go") {
			found = true
			t.Logf("门禁抓住变异: %s", v)
		}
	}
	if !found {
		t.Fatalf("门禁未抓住漏拼探针（规则 %s）——判据面可能已失效；实际违反: %v",
			RuleSurfaceMissing, rulesOf(rep))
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
