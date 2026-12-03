package writeowner

// 命令行入口：0 = 通过，1 = 违规，2 = 自身失败（声明/扫描面不成立）。
//
// 退出码分三档而不是两档：2 表示**判据自己没跑成**。把「跑不动」混进 1（违规），
// 会让「本来就有违规」的仓在扫描失效时看起来照常，而把 2 混进 0 就是静默跳过——
// 本仓已有 docs/VULN_ALLOWLIST.txt 的先例（未装 govulncheck ⇒ exit 2 明确报错）。

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
)

// Main 命令行入口。
func Main(args []string) int {
	flags := flag.NewFlagSet("write-owner-check", flag.ContinueOnError)
	root := flags.String("root", ".", "仓根目录")
	policy := flags.String("policy", "docs/write-owners.yaml", "写者声明文件（相对仓根）")
	modelDir := flags.String("model", "internal/model", "model 包源码目录（相对仓根）")
	dump := flags.Bool("dump", false, "打印全部可识别的写点与盲区（排障用，不阻断）")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	regPath := *policy
	if !filepath.IsAbs(regPath) {
		regPath = filepath.Join(*root, regPath)
	}
	reg, err := LoadRegistry(regPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "写者单源门禁失败：%v\n", err)
		return 2
	}
	md := *modelDir
	if !filepath.IsAbs(md) {
		md = filepath.Join(*root, md)
	}
	scan, err := ScanWrites(*root, md)
	if err != nil {
		fmt.Fprintf(os.Stderr, "写者单源门禁失败：%v\n", err)
		return 2
	}
	if *dump {
		for _, w := range scan.Writes {
			fmt.Printf("  %s.%s  %s  %s:%d  [%s]\n", w.Table, w.Column, w.Pkg, w.File, w.Line, w.Form)
		}
		for _, u := range scan.Unresolved {
			fmt.Printf("  [盲区] %s\n", u)
		}
	}
	violations := Check(scan, reg)
	fmt.Printf("写者单源门禁：扫描 %d 文件 / 写调用 %d 处（可识别 %d、盲区 %d）/ 登记列 %d 条\n",
		scan.Files, scan.WriteCalls, len(scan.Writes), len(scan.Unresolved), len(reg.Owners))
	if len(violations) == 0 {
		return 0
	}
	fmt.Fprintf(os.Stderr, "写者单源门禁失败：%d 处\n\n", len(violations))
	for _, v := range violations {
		fmt.Fprintf(os.Stderr, "  %s %s\n     %s\n", v.Rule, v.Column, v.Detail)
	}
	return 1
}
