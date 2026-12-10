package promptsurface

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"strings"

	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

// DefaultBaseline 基线文件的仓内路径（相对仓根；CI 与本地同一条）。
const DefaultBaseline = "docs/prompt-budget.tsv"

// baselineHeader 生成基线文件时的文件头。写进文件而不是只写在文档里：
// 改基线的人一定在看这个文件，把纪律放在他要动的地方。
const baselineHeader = `# 模型可见文本面预算基线（prompt-surface-check）
#
# 每行「单元<TAB>字节」。单元 = agent slug，或保留键：
#   @soul       平台灵魂段（Runner.assemble 前置于所有专家 prompt）
#   @env-notes  环境事实速查（_shared/env-notes.md；未配置时为空）
#
# 纪律（与 docs/pkgcov.baseline.tsv 同口径）：
#   - 这是**数据**：容差（5% / 至少 256 字节）与未登记上限（32 KiB）在代码里；
#   - 只准通过 prompt-surface-check -update 抬基线；**下降超过容差需 --allow-drop**
#     （否则一次误跑就把地板永久磨低，门禁从此形同虚设）；
#   - 容差内的抖动不回写（噪声不上抬地板，也不往下磨地板）。
#
# 内容单源：本基线锚定**内嵌 seed**（internal/agents/seed/），不是运行时 experts/。
# 上游 bianque-hub 改提示词 → seed-sync → 本门禁在 CI 拦下膨胀。
`

// Main 命令行入口：返回进程退出码（0=通过，1=违规/拒写，2=门禁自身失败）。
//
// 2 与 1 必须分开：把「跑不动」当「有问题」会让人去改提示词，把「有问题」当
// 「跑不动」会让人去修环境——两种告警指向不同的动作，混成一个码就是误导。
func Main(args []string) int {
	fset := flag.NewFlagSet("prompt-surface-check", flag.ExitOnError)
	dir := fset.String("dir", "", "领域包根目录（缺省用内嵌 seed；仅供人工排查，CI 恒用 seed）")
	baselinePath := fset.String("baseline", DefaultBaseline, "基线文件路径")
	update := fset.Bool("update", false, "按当前度量回写基线（只对内置 seed 生效）")
	allowDrop := fset.Bool("allow-drop", false, "配合 -update：允许把基线下调超过容差")
	dump := fset.Bool("dump", false, "只打印度量结果（TSV），不判据")
	if err := fset.Parse(args); err != nil {
		return 2
	}

	fsys, src, err := openDomain(*dir)
	if err != nil {
		return fatalf("✗ %v", err)
	}
	surface, err := Measure(fsys)
	if err != nil {
		return fatalf("✗ 度量模型可见文本面 [%s] 失败: %v", src, err)
	}

	if *dump {
		for _, e := range surface.Entries {
			fmt.Printf("%s\t%d\t%s\n", e.Key, e.Bytes, strings.Join(e.Files(), ","))
		}
		fmt.Printf("# 合计 %d 个单元 / %d 字节 [%s]\n", len(surface.Entries), surface.TotalBytes(), src)
		return 0
	}

	raw, rerr := os.ReadFile(*baselinePath)
	switch {
	case rerr == nil:
	case errors.Is(rerr, fs.ErrNotExist) && *update:
		raw = nil // 首次生成
	case errors.Is(rerr, fs.ErrNotExist):
		return fatalf("✗ 基线文件 %s 不存在：先跑 prompt-surface-check -update 生成并提交"+
			"（缺基线不等于没有约束）", *baselinePath)
	default:
		return fatalf("✗ 读取基线 %s 失败: %v", *baselinePath, rerr)
	}
	base, schemaViolations := ParseBaseline(raw)
	if len(schemaViolations) > 0 {
		report(schemaViolations)
		return fatalf("✗ 基线 %s 不可解析（%d 处）：修好后重跑；坏基线不能当成空基线", *baselinePath, len(schemaViolations))
	}

	if *update {
		if *dir != "" {
			return fatalf("✗ -update 只对内置 seed 生效：运行时目录与 seed 的漂移属 pack-lint sharedDrift 判据，" +
				"拿运行时数字回写 seed 基线等于用漂移改标准")
		}
		res := ApplyUpdate(surface, base, *allowDrop)
		if len(res.Refused) > 0 {
			// 退出码 1 而不是 2：这是**判据判红**（降幅可疑），不是门禁跑不动。
			// 用 2 会让人去查环境，而这里该做的是确认降幅、加 --allow-drop。
			report(res.Refused)
			fmt.Fprintf(os.Stderr, "✗ 拒绝回写基线：%d 处下降超过容差。真降幅请加 --allow-drop（那是显式决定），"+
				"否则一次误跑就把地板永久磨低\n", len(res.Refused))
			return 1
		}
		if err := os.WriteFile(*baselinePath, res.Next.Render(baselineHeader), 0o644); err != nil {
			return fatalf("✗ 写回基线 %s 失败: %v", *baselinePath, err)
		}
		for _, c := range res.Changed {
			fmt.Printf("  · %s\n", c)
		}
		fmt.Printf("✓ 基线已更新 [%s]：%d 条（变更 %d 处）\n", src, len(res.Next.Values), len(res.Changed))
		return 0
	}

	violations := append(schemaViolations, Check(surface, base)...)
	if len(violations) > 0 {
		report(violations)
		return 1
	}
	fmt.Printf("✓ 模型可见文本面通过 [%s]：%d 个 agent + %d 个保留段，合计 %d 字节；基线 %d 条\n",
		src, len(surface.Agents()), len(surface.Entries)-len(surface.Agents()), surface.TotalBytes(), len(base.Values))
	return 0
}

// openDomain 解析度量源：显式 -dir 优先，缺省内嵌 seed。
//
// 缺省**不用** ./experts：门禁要确定性。运行时目录随部署而变，拿它当判据面
// 会让同一次 CI 在不同机器上得出不同结论（本仓 e2e 早已按这条原则沙盘化）。
func openDomain(dir string) (fs.FS, string, error) {
	if dir == "" {
		return agents.SeedFS(), "内嵌 seed", nil
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return nil, "", ekiterrors.Newf("领域包目录 %s 不存在或不是目录", dir)
	}
	return os.DirFS(dir), dir, nil
}

// report 逐条打印违规（stderr：这是诊断流，不是数据流）。
func report(vs []Violation) {
	for _, v := range vs {
		fmt.Fprintf(os.Stderr, "  ✗ %s\n", v.String())
	}
}

// fatalf 打印错误并返回「门禁自身失败」退出码。
//
// 为什么固定 2：可导入包不能自行终结进程（族门面还要收尾）；且「门禁自身失败」
// 必须与「判据判红」分开（见 Main 文档）。
func fatalf(format string, a ...any) int {
	fmt.Fprintf(os.Stderr, format+"\n", a...)
	return 2
}

// Change 一次基线回写的变更项（打印用）。
type Change struct {
	Key    string
	From   int // 0 = 新增
	To     int // 0 = 删除
	Reason string
}

func (c Change) String() string {
	switch {
	case c.From == 0:
		return fmt.Sprintf("%s 新增 %d 字节", c.Key, c.To)
	case c.To == 0:
		return fmt.Sprintf("%s %s（原 %d 字节）", c.Key, c.Reason, c.From)
	default:
		return fmt.Sprintf("%s %s %d → %d 字节", c.Key, c.Reason, c.From, c.To)
	}
}

// UpdateResult 基线回写结果。
type UpdateResult struct {
	Next    *Baseline
	Changed []Change
	Refused []Violation
}

// ApplyUpdate 计算新的基线（纯函数：不碰文件，便于用例直接驱动决策点）。
//
// 五条规则，逐条对应一个失效形态：
//  1. 新增单元 ⇒ 登记（否则它会永远走「未登记」分支）；
//  2. 上涨 ⇒ 抬基线（预算增长必须被记录，否则下次同类增长就没有参照）；
//  3. 持平 / 容差内下降 ⇒ **保持原值**（噪声不上抬也不下磨地板）；
//  4. 下降超过容差 ⇒ 拒写，除非 allowDrop（一键降地板 = 关掉门禁）；
//  5. 幽灵单元 ⇒ 删除（单元已不存在，留着只会让判据空转）。
func ApplyUpdate(s *Surface, base *Baseline, allowDrop bool) UpdateResult {
	next := NewBaseline()
	for _, k := range base.Keys() {
		next.Set(k, base.Values[k])
	}
	res := UpdateResult{Next: next}
	for _, e := range s.Entries {
		cur, ok := next.Get(e.Key)
		switch {
		case !ok:
			next.Set(e.Key, e.Bytes)
			res.Changed = append(res.Changed, Change{Key: e.Key, To: e.Bytes, Reason: "新增"})
		case e.Bytes == cur:
		case e.Bytes > cur:
			next.Set(e.Key, e.Bytes)
			res.Changed = append(res.Changed, Change{Key: e.Key, From: cur, To: e.Bytes, Reason: "上抬"})
		case cur-e.Bytes <= Tolerance(cur):
			// 容差内不动：地板只升不降，噪声不上抬。
		case allowDrop:
			next.Set(e.Key, e.Bytes)
			res.Changed = append(res.Changed, Change{Key: e.Key, From: cur, To: e.Bytes, Reason: "下降（--allow-drop）"})
		default:
			res.Refused = append(res.Refused, Violation{Rule: RuleBudget, Key: e.Key,
				Detail: fmt.Sprintf("基线 %d → 实测 %d，降幅 %d 超过容差 %d；确认是真降幅请加 --allow-drop",
					cur, e.Bytes, cur-e.Bytes, Tolerance(cur))})
		}
	}
	present := map[string]bool{}
	for _, e := range s.Entries {
		present[e.Key] = true
	}
	for _, k := range base.Keys() {
		if present[k] {
			continue
		}
		next.Delete(k)
		res.Changed = append(res.Changed, Change{Key: k, From: base.Values[k], Reason: "删除（单元已不存在）"})
	}
	return res
}
