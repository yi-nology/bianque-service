// tenantmanifest 包测试（补批614 清偿后本包零测试文件——pkgcov ratchet 按
// 新包下限 70% 判红）。
//
// 本包是 CLI 门面：把 internal/tenantpolicy 注册表 dump 成清单文件，供
// architecture-check 的 tenant_gate 登记面消费。**清单 ↔ 注册表的一致性由
// internal/tenantpolicy/manifest_sync_test.go 机器判定**，本测试只钉 CLI 自身的
// 接线：头注释写出、每表一行、输出位置（-o 文件 / stdout）、错误码分流。
package tenantmanifest

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/tenantpolicy"
)

// tableLines 取清单里的表名行（去注释行与空行）。
func tableLines(content string) []string {
	var out []string
	for _, l := range strings.Split(content, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		out = append(out, l)
	}
	return out
}

func TestMainWritesRegistryToOutputFile(t *testing.T) {
	out := filepath.Join(t.TempDir(), "tables.txt")
	if code := Main([]string{"-o", out}); code != 0 {
		t.Fatalf("Main(-o) 退出码 = %d，期望 0", code)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("读清单文件失败: %v", err)
	}
	content := string(b)
	if !strings.HasPrefix(content, "# 租户表登记面清单") {
		t.Errorf("清单未以头注释开头，实际首行 = %q", strings.SplitN(content, "\n", 2)[0])
	}
	got := tableLines(content)
	if len(got) == 0 {
		t.Fatal("清单里没有任何表名行——注册表为空时本测试不可空转")
	}
	if len(got) != len(tenantpolicy.Tables()) {
		t.Errorf("清单表名行数 = %d，期望等于注册表条数 %d", len(got), len(tenantpolicy.Tables()))
	}
}

func TestMainWritesToStdoutWhenNoOutputFlag(t *testing.T) {
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("造管道失败: %v", err)
	}
	os.Stdout = w
	code := Main(nil)
	_ = w.Close()
	os.Stdout = old
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("读 stdout 失败: %v", err)
	}
	if code != 0 {
		t.Fatalf("Main(无参) 退出码 = %d，期望 0", code)
	}
	if len(tableLines(string(b))) == 0 {
		t.Error("stdout 输出里没有表名行")
	}
}

func TestMainInvalidFlagReturnsTwo(t *testing.T) {
	if code := Main([]string{"-no-such-flag"}); code != 2 {
		t.Errorf("Main(非法参数) 退出码 = %d，期望 2", code)
	}
}

func TestMainUnwritableOutputReturnsOne(t *testing.T) {
	bad := filepath.Join(t.TempDir(), "no-such-dir", "tables.txt")
	if code := Main([]string{"-o", bad}); code != 1 {
		t.Errorf("Main(输出目录不存在) 退出码 = %d，期望 1", code)
	}
}
