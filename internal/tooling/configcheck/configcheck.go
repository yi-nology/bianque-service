// Package configcheck 配置预检工具：升级前**不停机**校验配置与当前版本的兼容性。
//
// # 为什么有这个工具
//
// 配置严格模式（internal/conf/config_strict.go）让未知键**启动即拒**——这是
// 有意的破坏性变更（CHANGELOG 明写「一份写错键的配置会让平台直接起不来」）。
// 但它只在**进程启动那一刻**才生效，而升级手册（docs/UPGRADE_ROLLBACK_RUNBOOK.md
// §2）的序是「备份 → migrate status → 停旧起新 → 观察」——**没有停机前先验
// 配置这一步**。于是运维在停机窗口里换完二进制才发现配置有旧键 → 新版起不来
// → 只能回滚。
//
// 这个工具补的就是那个缺失的「先验」：**升级前**跑一次，报出全部不兼容的键。
//
// # 为什么是「工具」而不是「文档里写一句」
//
// 文档只能提醒，工具能**当场验**。且这个失效面有个特点：它只在「配置与版本
// 不匹配」时触发——本地开发机（配置与代码同版本）永远看不到，出问题时已经在
// 客户现场了。文档提醒解决不了「客户现场才知道」这件事。
//
// # 与 migrate status 的分工
//
//	migrate status  预检 **schema**（旧二进制仍在跑，只读账本）——不可提前验，
//	                 迁移是启动时自动跑的。
//	config check     预检 **配置**（纯读文件，不连 DB、不起服务）——**可以**提前验，
//	                 且这是升级手册里唯一缺的一步。
package configcheck

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
)

// Main 命令行入口（返回进程退出码）。
//
// 退出码约定：0=通过；1=校验未通过（配置与当前版本不兼容）；2=用法错误。
// 「未通过」必须非零——预检脚本（CI / 升级剧本）靠退出码判断，不能靠人眼看输出。
func Main(args []string) int {
	fs := flag.NewFlagSet("config-check", flag.ContinueOnError)
	env := fs.String("env", "local", "环境名（对应 etc/config-<env>.yaml）")
	file := fs.String("file", "", "直接指定配置文件路径（优先于 -env）")
	all := fs.Bool("all", false, "检查 etc/ 下全部 config*.yaml*（仓内配置体检）")
	quiet := fs.Bool("quiet", false, "只输出结论，不逐条列问题")
	fs.Usage = func() {
		fmt.Fprintf(os.Stderr, "用法: bianque tool config-check [-env <环境>] [-file <路径>] [-all] [-quiet]\n\n")
		fmt.Fprintf(os.Stderr, "配置预检：校验配置文件与当前版本的兼容性（未知键/结构错误）。\n")
		fmt.Fprintf(os.Stderr, "纯只读——不连数据库、不起服务、不改任何文件。\n\n")
		fmt.Fprintf(os.Stderr, "退出码: 0=通过 1=未通过 2=用法错误\n\n")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}

	var results []conf.StaticCheckResult
	switch {
	case *file != "":
		results = []conf.StaticCheckResult{conf.StaticCheckFile(*file)}
	case *all:
		paths, err := etcConfigs()
		if err != nil {
			fmt.Fprintf(os.Stderr, "config-check: %v\n", err)
			return 2
		}
		for _, p := range paths {
			results = append(results, conf.StaticCheckFile(p))
		}
	default:
		results = []conf.StaticCheckResult{conf.StaticCheckFile(configPath(*env))}
	}

	failed := 0
	for _, r := range results {
		if !r.OK() {
			failed++
		}
		if *quiet && r.OK() {
			continue
		}
		fmt.Println(r.String())
	}
	if failed > 0 {
		fmt.Fprintf(os.Stderr, "\nconfig-check: %d/%d 份配置未通过（配置与当前版本不兼容；升级前须修正）\n",
			failed, len(results))
		return 1
	}
	if !*quiet {
		fmt.Printf("\nconfig-check: %d 份配置全部通过\n", len(results))
	}
	return 0
}

// configPath 拼配置文件路径（与 conf.LoadFrom 同规则：etc/config-<env>.yaml）。
//
// 相对 cwd 还是相对仓库根？**相对仓库根**——运维在部署机上的 cwd 可能是
// /opt/bianque 也可能是 /tmp，相对 cwd 会让「换个目录跑就找不到配置」变成
// 新的困惑源（且失败形态是「报文件读不到」，看着像配置缺失而不是路径错）。
// 找不到仓库根时回落到相对 cwd（容器里 etc/ 直接挂在工作目录下）。
func configPath(env string) string {
	return filepath.Join(repoRoot(), "etc", "config-"+env+".yaml")
}

// etcConfigs 列 etc/ 下全部配置文件（含 .example 等变体）。
func etcConfigs() ([]string, error) {
	matches, err := filepath.Glob(filepath.Join(repoRoot(), "etc", "config*.yaml*"))
	if err != nil {
		return nil, err
	}
	sort.Strings(matches)
	if len(matches) == 0 {
		return nil, ekiterrors.Newf("etc/ 下没找到配置文件（当前目录 %s 及其上级都没有 etc/）", mustCwd())
	}
	return matches, nil
}

// repoRoot 定位仓库根（向上找含 etc/ 的目录）。
//
// 判据用「含 etc/ 目录」而不是「含 .git」：部署机上二进制常与配置同目录
// （etc/ 就在旁边），没有 .git；而开发机上 etc/ 与 .git 同级，判据一致。
func repoRoot() string {
	dir, err := os.Getwd()
	if err != nil {
		return "."
	}
	for range 8 { // 向上 8 层足够（etc/ → 仓根通常 1–3 层）
		if st, err := os.Stat(filepath.Join(dir, "etc")); err == nil && st.IsDir() {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	// 找不到就回落到 cwd（容器形态：etc/ 挂在工作目录）。
	return mustCwd()
}

// mustCwd 取当前工作目录（取不到时回落到 "."）。
func mustCwd() string {
	dir, err := os.Getwd()
	if err != nil {
		return "."
	}
	return dir
}
