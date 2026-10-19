// Package routecheck 是 bq-routecheck 路由 golden 回归检查器的可导入实现。
//
// 路由 golden 回归检查器（批次一百一十八 B 项）：golden 路由用例
// （internal/engine/scheduler/testdata/golden_routing.yaml）对指定路由表全量重放。
// 与 go test 门禁同数据源；本 CLI 的增量价值 = 指向运行时 experts/ 目录（-dir/-env）
// 校验「改了词面的运行时副本」，以及 CI 外的本地快速反馈。退出码：任一失败=1。
//
// 语义校准模式（-semantic，批次一百一十八 embedding 收尾）：条目描述与 golden 输入各
// 一次批量向量化，进程内算 cosine 矩阵——逐用例 top-1 报告 + 阈值扫描表（每档 min_score
// 的「路由类正确 / 负类误接管」），指导 intent.semantic.min_score 取值。负类 = 概念/禁入
// 用例（want_target=self 或 want_not 在册），达线即误接管。端点从 -env 配置读
// （rag.embedding），或 -semantic-url/-semantic-model/-semantic-dim 覆盖。
// 注意：向量面是「近邻替代物」，校准结论只在同一 embedding 服务上有效；调试用假服务
// （常量向量）的数字无意义，仅供管道验证。
//
// 用法：
//
//	go run ./cmd/tool routecheck                      # 内嵌 seed 路由表（与 go test 门禁等价）
//	go run ./cmd/tool routecheck -dir experts         # 运行时领域包目录
//	go run ./cmd/tool routecheck -golden <path>       # 自有用例集
//	go run ./cmd/tool routecheck -env local -semantic            # 语义校准（读 etc/config-local.yaml）
//	go run ./cmd/tool routecheck -semantic -semantic-url http://...:9999/v1 -semantic-model bge-m3 -semantic-dim 1024
//
// 入口形态（批次三百五十六 cmd 入口收拢）：实现下沉为可导入包，Main(args) 返回
// 退出码；命令行面由 internal/tooling 族门面分发（bianque tool routecheck …）。
package routecheck

import (
	"context"
	"flag"
	"fmt"
	"io/fs"
	"math"
	"os"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/oagentkit/rag"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
)

type goldenCase struct {
	Name       string   `yaml:"name"`
	Input      string   `yaml:"input"`
	WantTarget string   `yaml:"want_target"`
	WantPlan   *bool    `yaml:"want_plan,omitempty"`
	WantSource string   `yaml:"want_source,omitempty"`
	WantAction string   `yaml:"want_action,omitempty"`
	WantNot    []string `yaml:"want_not,omitempty"`
}

type goldenFile struct {
	Cases []goldenCase `yaml:"cases"`
}

// Main 是命令行入口：解析参数并执行，返回进程退出码（0=成功，1=失败）。
//
// 参数面用独立 FlagSet 而非全局 flag——族门面把多个工具塞进同一个二进制，全局
// flag 集会让同名 flag 互相覆盖（flag redefined panic），且各工具的 flag 语义
// 互不相干。
//
// FlagSet 变量名取 fset（不是 fs）：本包已 import "io/fs"（下用 fsys fs.FS），
// 同名会遮蔽包名。
func Main(args []string) int {
	fset := flag.NewFlagSet("routecheck", flag.ExitOnError)
	dir := fset.String("dir", "", "领域包根目录（缺省尝试 ./experts，不存在则回退内嵌 seed）")
	golden := fset.String("golden", "internal/engine/scheduler/testdata/golden_routing.yaml", "golden 用例集路径")
	env := fset.String("env", "", "加载 etc/config-<name>.yaml（-semantic 时取 rag.embedding；专家目录随之）")
	semantic := fset.Bool("semantic", false, "语义校准模式：批量向量化+top-1 报告+阈值扫描")
	semURL := fset.String("semantic-url", "", "覆盖 embedding base_url（OpenAI 兼容 /v1 根）")
	semModel := fset.String("semantic-model", "", "覆盖 embedding 模型名")
	semDim := fset.Int("semantic-dim", 0, "覆盖向量维度")
	semKeyEnv := fset.String("semantic-key-env", "", "覆盖 API key 的环境变量名")
	semInstr := fset.String("semantic-instruction", "", "覆盖查询侧 instruction 前缀（指令感知模型校准；缺省取 conf intent.semantic.query_instruction）")
	if err := fset.Parse(args); err != nil {
		return 2
	}

	raw, err := os.ReadFile(*golden)
	if err != nil {
		return fatalf("golden 用例读取失败: %v", err)
	}
	var gf goldenFile
	if err := yaml.Unmarshal(raw, &gf); err != nil {
		return fatalf("golden 用例解析失败: %v", err)
	}

	var cfg *conf.Config
	if *env != "" {
		cfg, err = conf.LoadFrom(*env)
		if err != nil {
			return fatalf("加载配置 etc/config-%s.yaml: %v", *env, err)
		}
		if *dir == "" {
			*dir = cfg.Experts.Dir
		}
	}

	var fsys fs.FS
	src := "内嵌 seed"
	switch {
	case *dir != "":
		if _, err := os.Stat(*dir); err != nil {
			return fatalf("领域包目录 %s 不存在", *dir)
		}
		fsys, src = os.DirFS(*dir), *dir
	default:
		if _, err := os.Stat("experts"); err == nil {
			fsys, src = os.DirFS("experts"), "experts"
		} else {
			fsys = agents.SeedFS()
		}
	}
	outcome, err := agents.LoadExperts(fsys, 5)
	if err != nil {
		return fatalf("领域包加载失败 [%s]: %v", src, err)
	}

	if *semantic {
		return runSemanticCalibration(outcome.Table, gf.Cases, cfg, *semURL, *semModel, *semDim, *semKeyEnv, *semInstr)
	}

	router, err := scheduler.NewIntentRouter(nil, outcome.Table)
	if err != nil {
		return fatalf("路由器装配失败: %v", err)
	}

	failed := 0
	for _, c := range gf.Cases {
		dec := router.Classify(context.Background(), c.Input)
		bad := ""
		switch {
		case c.WantTarget != "" && dec.Target != c.WantTarget:
			bad = fmt.Sprintf("target=%s 期望 %s", dec.Target, c.WantTarget)
		case len(c.WantNot) > 0 && contains(c.WantNot, dec.Target):
			bad = fmt.Sprintf("target=%s 命中禁入名单", dec.Target)
		case c.WantPlan != nil && dec.WantPlan != *c.WantPlan:
			bad = fmt.Sprintf("want_plan=%v 期望 %v", dec.WantPlan, *c.WantPlan)
		case c.WantSource != "" && dec.Source != c.WantSource:
			bad = fmt.Sprintf("source=%s 期望 %s", dec.Source, c.WantSource)
		case c.WantAction != "" && dec.Action != c.WantAction:
			bad = fmt.Sprintf("action=%q 期望 %q", dec.Action, c.WantAction)
		}
		if bad != "" {
			failed++
			fmt.Printf("  ✗ %s\n      input=%q\n      %s（reason=%s）\n", c.Name, c.Input, bad, dec.Reason)
		}
	}
	if failed > 0 {
		return fatalf("✗ 路由 golden 回归 %d/%d 失败 [%s]", failed, len(gf.Cases), src)
	}
	fmt.Printf("✓ 路由 golden 回归全绿 [%s]：%d cases\n", src, len(gf.Cases))
	return 0
}

// semScore 单用例对单条目的相似度判定（校准报告行）。
type semScore struct {
	caseIdx int
	slug    string
	prio    string
	score   float64
}

// runSemanticCalibration 语义校准（-semantic）：条目描述与 golden 输入各一次批量向量化
// （网络面 2 次调用），其余纯进程内——阈值扫描零额外成本。判定口径：路由类（want_target
// 为具体 slug）top-1 达线且等于期望=对；负类（want_target=self/空或 want_not 在册）top-1
// 达线即误接管（期望语义层让位给词表守卫）。min_score 取「路由类正确不降 + 负类误接管=0」
// 的最高档，再留 0.05 安全边。
//
// 返回退出码（0=校准跑完，1=配置不全/向量化失败）——不自行终结进程（族门面还要收尾）。
func runSemanticCalibration(tbl *agents.RoutingTable, cases []goldenCase, cfg *conf.Config,
	urlFlag, modelFlag string, dimFlag int, keyEnvFlag string, instrFlag string) int {
	baseURL, keyEnv, model, dim := semConf(cfg, urlFlag, modelFlag, dimFlag, keyEnvFlag)
	if baseURL == "" || model == "" || dim <= 0 {
		return fatalf("embedding 配置不全（-env 的 rag.embedding 或 -semantic-* 旗标；key 走环境变量 %s）", keyEnv)
	}
	// 查询侧 instruction 前缀（批次二百二十九）：旗标覆盖 > conf（与生产判定同源——
	// 前缀只拼在用例向量化之前，条目向量化不带，镜像 semanticRoute 语义）。
	instr := ""
	if cfg != nil {
		instr = cfg.Intent.Semantic.QueryInstruction
	}
	if instrFlag != "" {
		instr = instrFlag
	}
	emb := rag.NewOpenAIEmbedder(baseURL, os.Getenv(keyEnv), model, dim)
	ctx := context.Background()

	type entry struct {
		slug, prio string
	}
	var entries []entry
	var texts []string
	for _, e := range tbl.Entries() {
		desc := e.RouteDesc
		if desc == "" {
			desc = fmt.Sprintf("%s（触发词：%s）", strings.Join(e.Domain, "/"), strings.Join(e.RouteKeywords, "/"))
		}
		if len(e.RouteKeywords) > 0 {
			desc += "\n触发词：" + strings.Join(e.RouteKeywords, "、")
		}
		texts = append(texts, desc)
		entries = append(entries, entry{e.Slug, e.RoutePriority})
	}
	var inputs []string
	for _, c := range cases {
		in := strings.ToLower(c.Input)
		if instr != "" {
			in = instr + in
		}
		inputs = append(inputs, in)
	}
	evs, err := emb.Embed(ctx, texts)
	if err != nil {
		return fatalf("条目向量化失败: %v", err)
	}
	ivs, err := emb.Embed(ctx, inputs)
	if err != nil {
		return fatalf("用例向量化失败: %v", err)
	}
	fmt.Printf("== 语义校准 [endpoint=%s model=%s dim=%d query_instruction=%q] ==\n条目向量 %d + 用例向量 %d（各一次批量调用）\n\n",
		baseURL, model, dim, instr, len(entries), len(inputs))

	// 相似度矩阵：每用例对全部条目排序取 top-1。
	tops := make([]semScore, len(cases))
	for i, iv := range ivs {
		var scores []semScore
		for j, ev := range evs {
			if s := cosine(iv, ev); s > 0 {
				scores = append(scores, semScore{i, entries[j].slug, entries[j].prio, s})
			}
		}
		sort.Slice(scores, func(a, b int) bool { return scores[a].score > scores[b].score })
		if len(scores) > 0 {
			tops[i] = scores[0]
		}
	}

	fmt.Printf("%-28s %-34s %s\n", "用例", "top-1 条目", "cosine  判定")
	for i, c := range cases {
		negative := isNegativeCase(c)
		top := tops[i]
		verdict := "✗ 无候选"
		if top.slug != "" {
			if negative {
				verdict = fmt.Sprintf("负类（达线即误接管，现 %.2f）", top.score)
			} else if top.slug == c.WantTarget {
				verdict = "✓ top-1 命中期望"
			} else {
				verdict = fmt.Sprintf("✗ top-1 偏离（期望 %s）", c.WantTarget)
			}
		}
		fmt.Printf("%-28s %-34s %.3f    %s\n", c.Name, top.slug, top.score, verdict)
	}

	// 阈值扫描：0.30→0.85 步长 0.05。路由类正确 = 达线且 top-1 命中期望；负类误接管 = 达线。
	fmt.Printf("\n== 阈值扫描 ==\n%-10s %-14s %-14s\n", "min_score", "路由类正确", "负类误接管")
	type sweepRow struct {
		th    float64
		right int
		miss  int
	}
	var rows []sweepRow
	pos, neg := 0, 0
	for _, c := range cases {
		if isNegativeCase(c) {
			neg++
		} else {
			pos++
		}
	}
	for th := 0.30; th <= 0.8501; th += 0.05 {
		row := sweepRow{th: th}
		for i, c := range cases {
			top := tops[i]
			if top.slug == "" {
				continue
			}
			pass := top.score >= th
			if isNegativeCase(c) {
				if pass {
					row.miss++
				}
			} else if pass && top.slug == c.WantTarget {
				row.right++
			}
		}
		rows = append(rows, row)
		fmt.Printf("%-10.2f %-14s %-14s\n", th,
			fmt.Sprintf("%d/%d", row.right, pos), fmt.Sprintf("%d/%d", row.miss, neg))
	}
	// 建议档：负类零误接管前提下路由类正确数最高的最高阈值。
	best := -1
	bestRight := -1
	for i, r := range rows {
		if r.miss == 0 && r.right >= bestRight {
			best, bestRight = i, r.right
		}
	}
	if best >= 0 && pos > 0 {
		fmt.Printf("\n建议 intent.semantic.min_score: %.2f（路由类 %d/%d、负类零误接管；上生产前留 0.05 安全边）\n",
			rows[best].th, rows[best].right, pos)
	} else {
		fmt.Println("\n无满足「负类零误接管」的档位——条目描述与负类输入在该 embedding 模型上区分度不足，先换模型再校准")
	}

	// 自混淆审计：条目两两 cosine ≥ 建议档的冲突对——这类对无论阈值如何校准都会互相
	// 干扰（查询落到两者任意措辞上都可能摇摆），需要词表消歧、描述改写或合并处理。
	if best < 0 {
		return 0
	}
	th := rows[best].th
	type pair struct {
		a, b  string
		score float64
	}
	var conf []pair
	for i := range evs {
		for j := i + 1; j < len(evs); j++ {
			if s := cosine(evs[i], evs[j]); s >= th {
				conf = append(conf, pair{entries[i].slug, entries[j].slug, s})
			}
		}
	}
	sort.Slice(conf, func(a, b int) bool { return conf[a].score > conf[b].score })
	fmt.Printf("\n== 自混淆审计（条目对 cosine ≥ %.2f）==\n共 %d 对\n", th, len(conf))
	for i, c := range conf {
		if i >= 25 {
			fmt.Printf("…（其余 %d 对略）\n", len(conf)-25)
			break
		}
		fmt.Printf("%.3f  %s  ↔  %s\n", c.score, c.a, c.b)
	}
	return 0
}

// isNegativeCase 负类：概念/自答（期望语义层让位）或禁入名单用例——语义层达线接管即误。
func isNegativeCase(c goldenCase) bool {
	if c.WantTarget == "" || c.WantTarget == "self" {
		return true
	}
	return len(c.WantNot) > 0
}

// semConf 校准端点配置：-semantic-* 旗标逐项覆盖 -env 的 rag.embedding。
func semConf(cfg *conf.Config, urlFlag, modelFlag string, dimFlag int, keyEnvFlag string) (baseURL, keyEnv, model string, dim int) {
	if cfg != nil {
		// 与生产 newSemanticEmbedder 同解析序：语义层覆盖段优先，配置不全回落 rag.embedding 三主
		ec := cfg.Intent.Semantic.Embedding
		if ec.BaseURL == "" || ec.APIKeyEnv == "" || ec.Model == "" || ec.Dim <= 0 {
			ec = cfg.RAG.Embedding
		}
		baseURL, keyEnv, model, dim = ec.BaseURL, ec.APIKeyEnv, ec.Model, ec.Dim
	}
	if urlFlag != "" {
		baseURL = urlFlag
	}
	if modelFlag != "" {
		model = modelFlag
	}
	if dimFlag > 0 {
		dim = dimFlag
	}
	if keyEnvFlag != "" {
		keyEnv = keyEnvFlag
	}
	return
}

// cosine 向量夹角余弦（零向量/维度不齐=0；与 scheduler.semantic 同式）。
func cosine(a, b []float32) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / math.Sqrt(na*nb)
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// fatalf 打印错误并返回退出码 1。
//
// 为什么不 os.Exit：可导入包不能自行终结进程——族门面（internal/tooling）还要
// 收尾（汇总退出码），退出决策归调用方。退出码语义沿用原 CLI：任一失败=1。
func fatalf(format string, a ...any) int {
	fmt.Fprintf(os.Stderr, format+"\n", a...)
	return 1
}
