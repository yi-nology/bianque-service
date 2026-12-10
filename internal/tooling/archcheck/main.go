// archcheck —— 架构治理门禁的**宿主侧薄壳**：判定执行体在 goagent-kernel/archcheck。
//
// # 为什么宿主不再自造执行体
//
// policy 只有一份（docs/architecture-policy.yaml），而判据面曾有两套：宿主一份
// （按源码行文本判 import 禁令）、上游一份（按 AST import 路径判）。两套判据面
// 的差异**不会自己暴露**——两边各跑一遍、各自报绿，门禁看上去一切正常，直到某条
// 规则在某个仓里静默失效。实测过的形态：一条正则尾部带引号，在宿主判据下成立、
// 在上游判据下是「一条都匹配不上」的活规则（门禁照绿，规则从没生效过）。
//
// 判据面统一到上游一份之后，这类漂移**结构上不可能**再发生：全仓只有一份判定
// 实现，改判据就是改上游。
//
// # 宿主还剩什么
//
// 三件事，都不是判定：
//  1. 定位仓库根、按本仓的 policy 位置加载 policy（上游那个「policy 与仓根同层」
//     的找法是为上游仓设计的，本仓 policy 在 docs/ 下）；
//  2. 调上游执行体跑判定（harness.Load / harness.Run）；
//  3. 按既有输出契约渲染（见下）。
//
// # 输出契约（scripts/doctor.sh 的 summary_line 取输出末行作结论行）
//
//   - **末行固定是结论行**（通过 / 未通过 + 阻断数），中间是清单；
//   - 开头一行是覆盖行（执行体 + 规则条数），用来证明「门禁确实跑了、跑了多少条」；
//   - 违规清单、例外回显、阈值清单由上游写（harness.WriteReport）——报告形态在那边
//     维护，宿主再抄一份就是两处报告会漂；
//   - 退出码：0=通过，1=有阻断违规，2=policy 加载/执行/写报告出错。
package archcheck

import (
	"fmt"
	"os"
	"path/filepath"

	ekiterrors "github.com/oekit/pkg/errors"

	harness "github.com/yi-nology/goagent-kernel/archcheck"
)

// policyRelPath policy 文件相对仓库根的位置。
const policyRelPath = "docs/architecture-policy.yaml"

// repoRoot 从当前目录向上找 go.mod 定位仓库根（等价原脚本相对脚本路径定位）。
//
// 判据是 **go.mod** 而不是上游的同名 policy 文件：上游 FindRoot 找的是「与仓根
// 同层的 architecture-policy.yaml」，本仓的 policy 在 docs/ 下——两处都得认得清
// 自己那套找法的前提。
func repoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", ekiterrors.New("未找到 go.mod（请在仓库内运行）")
		}
		dir = parent
	}
}

// Main 是命令行入口：跑全套架构门禁并给退出码。
//
// 参数面只有 --report（看全量违规清单），故手写解析——不是 flag 包的形态。
func Main(args []string) int {
	reportOnly := len(args) > 0 && args[0] == "--report"
	root, err := repoRoot()
	if err != nil {
		fmt.Fprintln(os.Stderr, "archcheck:", err)
		return 2
	}
	pol, err := harness.Load(filepath.Join(root, policyRelPath))
	if err != nil {
		fmt.Fprintln(os.Stderr, "archcheck: 加载 policy:", err)
		return 2
	}
	res, err := harness.Run(root, pol)
	if err != nil {
		fmt.Fprintln(os.Stderr, "archcheck:", err)
		return 2
	}
	// 覆盖行：门禁确实跑了、跑了多少条规则。规则条数取自执行体的清单，不手写——
	// 手写的条数会与实际执行的条数漂移，而「条数对不上」正是「规则悄悄不跑了」
	// 最容易被忽略的表现。
	fmt.Printf("执行体：goagent-kernel/archcheck · 规则 %d 条（policy %d + 上游内建检查 %d：依赖方向 / policy 自检等）\n",
		len(res.Rules), len(pol.Rules), len(res.Rules)-len(pol.Rules))
	if err := harness.WriteReport(os.Stdout, res, harness.ReportOptions{Full: reportOnly}); err != nil {
		fmt.Fprintln(os.Stderr, "archcheck: 写报告:", err)
		return 2
	}
	if res.Blocking > 0 {
		fmt.Printf("\n架构治理检查未通过：%d 项阻断违规。\n", res.Blocking)
		return 1
	}
	if res.Warnings > 0 {
		fmt.Printf("\n架构治理检查通过（%d 项警告级，不阻断）。\n", res.Warnings)
		return 0
	}
	fmt.Println("\n架构治理检查通过。")
	return 0
}
