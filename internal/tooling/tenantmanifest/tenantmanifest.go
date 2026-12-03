// Package tenantmanifest 从 internal/tenantpolicy 注册表 dump 租户表清单
// （docs/tenant_tables.txt），供 architecture-check 的 tenant_gate 登记面
// 判据（tenant-policy-missing / tenant-policy-drift / tenant-table-name-missing）
// 消费。清单 ↔ 注册表的一致性由 internal/tenantpolicy/manifest_sync_test.go 判定。
//
// 历史：这三条判据原由 internal/tooling/tenantcheck 自造执行体直判「模型 ↔
// 注册表」；上游 goagent-kernel tenant_gate 收编（#177）后改为
// 「模型 AST ↔ 本清单」（上游判）+「本清单 ↔ 注册表」（本仓测试判）两段，
// 自造执行体整体删除——两份执行体判同一片代码的技术债就此清偿。
package tenantmanifest

import (
	"flag"
	"fmt"
	"os"

	"git.enjoye.top/enjoydream/bianque/internal/tenantpolicy"
)

// Main 是命令行入口（`go run ./cmd/tool tenant-manifest`）：把注册表的表名
// 清单打到 stdout（含头注释）。重定向到 docs/tenant_tables.txt 即重生成。
func Main(args []string) int {
	fs := flag.NewFlagSet("tenant-manifest", flag.ContinueOnError)
	out := fs.String("o", "", "输出文件（缺省 stdout）")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	w := os.Stdout
	if *out != "" {
		f, err := os.Create(*out)
		if err != nil {
			fmt.Fprintln(os.Stderr, "tenant-manifest:", err)
			return 1
		}
		defer f.Close()
		w = f
	}
	fmt.Fprint(w, header)
	for _, t := range tenantpolicy.Tables() {
		fmt.Fprintln(w, t)
	}
	return 0
}

// header 是清单头注释（写进文件，人读说明怎么重生成、谁在判一致性）。
const header = `# 租户表登记面清单（tenant_gate 判据 4-6 的 manifest，issue #177）。
#
# 每行一个物理表名。**与 internal/tenantpolicy 注册表的一致性由
# internal/tenantpolicy/manifest_sync_test.go 机器判定**（不一致即红）。
# 重生成：go run ./cmd/tool tenant-manifest > docs/tenant_tables.txt
#
# 为什么需要这份清单：宿主 RLS 注册表是 Go 符号（tenantpolicy.Tables()），
# 架构门禁的执行体（goagent-kernel/archcheck）调不到；这份 dump 是两者之间的
# 适配面。登记面三条判据（tenant-policy-missing / tenant-policy-drift /
# tenant-table-name-missing）由 architecture-check 在「模型 AST ↔ 本清单」上
# 双向核对，本清单 ↔ 注册表由上述测试闭环 —— 三段链等价于旧 tenantcheck 的
# 「模型 ↔ 注册表」直判。
`
