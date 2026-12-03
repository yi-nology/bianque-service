package tenantpolicy

// 清单 ↔ 注册表一致性门禁（tenant_gate 登记面收编的宿主侧闭环，issue #177）。
//
// 三段判据链：模型 AST ↔ docs/tenant_tables.txt（architecture-check 的
// tenant_gate 判据 4-6）+ 本文件的「清单 ↔ 注册表」⇒ 等价于旧
// internal/tooling/tenantcheck 的「模型 ↔ 注册表」直判。清单漂移即红——
// 「登记面与代码面谁走了谁都不行」，与 shared_surfaces 的存在性核对同族。

import (
	"os"
	"sort"
	"strings"
	"testing"
)

// manifestPath 清单文件（相对本包：internal/tenantpolicy → 仓根/docs）。
const manifestPath = "../../docs/tenant_tables.txt"

// TestManifestMatchesRegistry docs/tenant_tables.txt 必须与注册表逐名一致。
//
// 判据双向：注册表有而清单无（architecture-check 会把全部模型判成
// tenant-policy-missing——假红）；清单有而注册表无（会把登记面判成
// tenant-policy-drift——同样是假红）。假红是门禁的头号死法，所以这里宁可
// 在 go test 就红，也不让 architecture-check 去报一个看不懂的错。
func TestManifestMatchesRegistry(t *testing.T) {
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("读清单失败（先 go run ./cmd/tool tenant-manifest -o %s 生成）: %v", manifestPath, err)
	}
	manifest := map[string]bool{}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		manifest[line] = true
	}
	registered := map[string]bool{}
	for _, tbl := range Tables() {
		registered[tbl] = true
	}

	var missing, extra []string
	for tbl := range registered {
		if !manifest[tbl] {
			missing = append(missing, tbl)
		}
	}
	for tbl := range manifest {
		if !registered[tbl] {
			extra = append(extra, tbl)
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)
	if len(missing) > 0 || len(extra) > 0 {
		t.Fatalf("清单与注册表漂移（重生成：go run ./cmd/tool tenant-manifest -o %s）：\n"+
			"  注册表有、清单无（%d）: %v\n  清单有、注册表无（%d）: %v",
			manifestPath, len(missing), missing, len(extra), extra)
	}
}
