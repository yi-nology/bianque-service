// Package decisioncheck 是决策面（System One 协议判定模型）的**门槛标定器**。
//
// # 为什么需要它
//
// 决策面接进意图路由后，「门槛取多少」是**唯一不能拍脑袋**的参数：
// 门槛太低 ⇒ 自信但判错 ⇒ 走错专家（返工成本吞掉收益）；门槛太高 ⇒ 快路径
// 形同虚设（省不下一次 LLM 调用）。而门槛的语义是**分布集中度**（上游
// `decision.Answer.EffectiveConfidence`），**随候选集规模变化**——候选集一变，
// 同一个门槛值的含义就变了 ⇒ 门槛**不可跨候选集移植**，必须随当前路由表重新标定。
//
// 本工具做三件事：
//  1. 用**真实决策端点**重放 golden 决策集（输入 → 期望路由），产出逐用例判定
//     （选中路由 + 校准置信度）；
//  2. 扫**门槛档位**，输出每档的覆盖 / 命中 / **误接管**（达门槛但选错）；
//  3. 给**推荐门槛** = 误接管为 0 的最高覆盖档（零误派优先，覆盖次之）——
//     与 routecheck 语义路由的取档口径同款（那里是「负类零误接管的最高档再留
//     0.05 安全边」）。
//
// # 边界
//
//   - **需要真实端点**（托管 Jev 或自托管 Laya）：mock 出来的答案恒定，标定不出
//     任何东西（mock 验接线，标定验质量——同 `BQ_LLM_MOCK` 纪律）。
//   - **候选集来自当前路由表**（同平台装配面）：路由表变了，标定结论要重跑。
//   - 本工具是**报告器**，不是门禁：它不判「好/坏」，只给数据与推荐值——门槛是
//     业务取舍（错派 vs 覆盖），由人拍板。
package decisioncheck

import (
	"context"
	"flag"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"sort"
	"strings"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"

	"gopkg.in/yaml.v3"

	"github.com/oagentkit/llm/decision"
	"github.com/oagentkit/textx/textutil"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/conf"
)

// goldenFile golden 决策集文件形态。
type goldenFile struct {
	// Question 可选：**自带问法**（缺省=路由问法：choice over 当前路由表候选集）。
	//
	// 为什么要有它：实测（2026-10-23）决策模型的判定质量**由问法决定**，而不是由
	// 任务决定——同一个二分类任务，criteria 描述写成「动作指令」（「可以直接回答
	// 的…」/「需要派专家的…」）时模型恒选同一个标签（准确率 12.7%，退化常量输出）；
	// 写成「类别特征」（「询问概念、原理、定义…」/「描述故障、异常、容量、性能…」）
	// 时准确率 81.0% 且顺序无关 ⇒ **描述写法必须可复现、可版本化**，不能藏在
	// 调用点代码里。
	Question *goldenQuestion `yaml:"question"`
	Cases    []goldenCase    `yaml:"cases"`
}

// goldenQuestion golden 文件自带的问题规格（题型 + 问法 + 候选）。
type goldenQuestion struct {
	Type         string            `yaml:"type"`
	Instructions string            `yaml:"instructions"`
	Criteria     map[string]string `yaml:"criteria"`
}

// goldenCase 一条用例：输入 → 期望路由（**路由名**= RouteTail(slug)）。
type goldenCase struct {
	Name      string `yaml:"name"`
	Input     string `yaml:"input"`
	WantRoute string `yaml:"want_route"`
	Comment   string `yaml:"comment"`
}

// result 一条用例的判定结果。
type result struct {
	Case    goldenCase
	Chosen  string
	Conf    float64
	HasConf bool
	Err     error
	Elapsed time.Duration
}

// thresholdStats 某门槛档的统计。
type thresholdStats struct {
	Threshold float64
	Covered   int     // 达门槛的用例数
	Hit       int     // 达门槛且选对
	Misroute  int     // 达门槛但选错（**误接管**）
	Total     int     // 总用例数
	Evaluated int     // 成功判定的用例数（端点失败的不计）
	Accuracy  float64 // 命中 / 覆盖（覆盖为 0 时 0）
	Coverage  float64 // 覆盖 / 可判定
}

// Main 是命令行入口：解析参数并执行，返回进程退出码（0=成功，1=失败）。
//
// 参数面用独立 FlagSet（族门面把多个工具塞进同一二进制，全局 flag 会互相覆盖）。
func Main(args []string) int {
	fset := flag.NewFlagSet("decisioncheck", flag.ExitOnError)
	golden := fset.String("golden", "internal/engine/scheduler/testdata/golden_decision.yaml", "golden 决策用例集路径")
	env := fset.String("env", "", "加载 etc/config-<name>.yaml（取 decision 段与专家目录）")
	dir := fset.String("dir", "", "领域包根目录（缺省尝试 ./experts，不存在则回退内嵌 seed）")
	url := fset.String("decision-url", "", "覆盖决策端点 base_url（System One 根，不含 /v1/systemone）")
	model := fset.String("decision-model", "", "覆盖模型/检查点名")
	keyEnv := fset.String("decision-key-env", "", "覆盖 API key 的环境变量名")
	thresholds := fset.String("thresholds", "0.3,0.4,0.5,0.6,0.7", "门槛扫描档位（逗号分隔）")
	if err := fset.Parse(args); err != nil {
		return 2
	}

	raw, err := os.ReadFile(*golden)
	if err != nil {
		return fatalf("golden 决策集读取失败: %v", err)
	}
	var gf goldenFile
	if err := yaml.Unmarshal(raw, &gf); err != nil {
		return fatalf("golden 决策集解析失败: %v", err)
	}
	if len(gf.Cases) == 0 {
		return fatalf("golden 决策集为空: %s", *golden)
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

	// 决策端点配置：命令行覆盖 > conf 的 decision 段。
	baseURL, apiKeyEnv, mdl := "", "", ""
	if cfg != nil {
		baseURL, apiKeyEnv, mdl = cfg.Decision.BaseURL, cfg.Decision.DecisionAPIKeyEnv(), cfg.Decision.Model
	}
	if *url != "" {
		baseURL = *url
	}
	if *model != "" {
		mdl = *model
	}
	if *keyEnv != "" {
		apiKeyEnv = *keyEnv
	}
	if baseURL == "" {
		return fatalf("未指定决策端点（-decision-url 或 -env <配置档> 的 decision.base_url）")
	}

	// 候选集 = 当前路由表（同平台装配面）：路由名 → 描述。
	fsys, src := loadExperts(*dir)
	outcome, err := agents.LoadExperts(fsys, 5)
	if err != nil {
		return fatalf("加载领域包失败: %v", err)
	}
	routes := routeCandidates(outcome)
	if len(routes) == 0 {
		return fatalf("路由表为空（源=%s）", src)
	}

	client, err := decision.New(decision.Config{
		BaseURL: baseURL,
		APIKey:  os.Getenv(apiKeyEnv),
		Model:   mdl,
		Timeout: 120 * time.Second,
	})
	if err != nil {
		return fatalf("决策端点客户端构造失败: %v", err)
	}

	ts, err := parseThresholds(*thresholds)
	if err != nil {
		return fatalf("门槛档位解析失败: %v", err)
	}

	results := replay(client, routes, gf.Cases, gf.Question)
	stats := sweep(results, ts)

	// 全部用例判定失败 ⇒ **无数据**：标定不出任何东西，直接失败（比出一份零覆盖的
	// 报告强——那份报告看着像「没有误派」，实则端点根本没通）。
	evaluated := 0
	for _, r := range results {
		if r.Err == nil {
			evaluated++
		}
	}
	if evaluated == 0 {
		return fatalf("全部 %d 条用例判定失败（端点不可用或协议不匹配）——标定无数据，不出报告", len(results))
	}

	fmt.Printf("决策面门槛标定报告（端点=%s 模型=%s 候选集=%d 条 用例=%d 条）\n",
		baseURL, orNone(mdl), len(routes), len(gf.Cases))
	fmt.Println()
	fmt.Println("── 逐用例判定 ──")
	for _, r := range results {
		if r.Err != nil {
			fmt.Printf("  %-40s 判定失败: %v\n", truncate(r.Case.Name, 40), r.Err)
			continue
		}
		mark := " "
		if r.Chosen != r.Case.WantRoute {
			mark = "✗"
		}
		fmt.Printf("  %s %-40s 选中=%-22s 期望=%-22s conf=%.3f (%v)\n",
			mark, truncate(r.Case.Name, 40), truncate(r.Chosen, 22), r.Case.WantRoute, r.Conf, r.Elapsed.Round(time.Millisecond))
	}
	fmt.Println()
	fmt.Println("── 门槛扫描表 ──")
	fmt.Printf("  %-10s %-8s %-8s %-10s %-10s %-10s\n", "门槛", "覆盖", "命中", "误接管", "准确率", "覆盖率")
	for _, s := range stats {
		fmt.Printf("  %-10.2f %-8d %-8d %-10d %-9.1f%% %-9.1f%%\n",
			s.Threshold, s.Covered, s.Hit, s.Misroute, s.Accuracy*100, s.Coverage*100)
	}
	fmt.Println()
	if rec, ok := recommend(stats); ok {
		fmt.Printf("推荐门槛 = %.2f（误接管 %d 条；先零误派、再取最高覆盖）\n", rec.Threshold, rec.Misroute)
	} else {
		fmt.Println("推荐门槛 = 无（各档都有误接管——先看逐用例判定，候选集描述或问法可能需要调整）")
	}
	// 次要口径：最高准确率档。**不是推荐**（零误派那条才是）——只是把「若业务愿意
	// 接受 N 条误接管，最优档在哪」摆在明面上，避免人自己从表里猜。
	if best, ok := bestAccuracy(stats); ok {
		fmt.Printf("最高准确率档 = %.2f（准确率 %.1f%%，覆盖 %d 条，误接管 %d 条；是否接受误接管由业务定）\n",
			best.Threshold, best.Accuracy*100, best.Covered, best.Misroute)
	}
	return 0
}

// replay 用真实端点重放全部用例。q 非 nil 时用 golden 自带问法，否则用路由问法。
func replay(client *decision.Client, routes map[string]string, cases []goldenCase, q *goldenQuestion) []result {
	criteria := make(map[string]string, len(routes))
	maps.Copy(criteria, routes)
	question := decision.Question{
		Type:         decision.TypeChoice,
		Instructions: "用户这句话应该由哪个专家/链承接？只从候选清单里选一个。",
		Criteria:     criteria,
	}
	if q != nil {
		question = decision.Question{
			Type:         decision.QuestionType(q.Type),
			Instructions: q.Instructions,
			Criteria:     q.Criteria,
		}
	}
	out := make([]result, 0, len(cases))
	for _, c := range cases {
		start := time.Now()
		res, err := client.Decide(context.Background(), decision.Request{
			State:     c.Input,
			Questions: map[string]decision.Question{"route": question},
		})
		r := result{Case: c, Elapsed: time.Since(start)}
		if err != nil {
			r.Err = err
			out = append(out, r)
			continue
		}
		if a, ok := res.Answer("route"); ok {
			r.Chosen = a.Choice
			if conf, has := a.EffectiveConfidence(); has {
				r.Conf, r.HasConf = conf, true
			}
		}
		out = append(out, r)
	}
	return out
}

// sweep 按门槛档位统计。
func sweep(results []result, thresholds []float64) []thresholdStats {
	out := make([]thresholdStats, 0, len(thresholds))
	for _, t := range thresholds {
		s := thresholdStats{Threshold: t}
		for _, r := range results {
			if r.Err != nil {
				continue
			}
			s.Evaluated++
			if !r.HasConf || r.Conf < t {
				continue
			}
			s.Covered++
			if r.Chosen == r.Case.WantRoute {
				s.Hit++
			} else {
				s.Misroute++
			}
		}
		s.Total = len(results)
		if s.Covered > 0 {
			s.Accuracy = float64(s.Hit) / float64(s.Covered)
		}
		if s.Evaluated > 0 {
			s.Coverage = float64(s.Covered) / float64(s.Evaluated)
		}
		out = append(out, s)
	}
	return out
}

// recommend 推荐门槛 = **误接管为 0 的最高覆盖档**（零误派优先，覆盖次之）。
//
// 没有零误接管的档 ⇒ 返回 false（推荐「无」）——此时应当先看逐用例判定（候选集
// 描述或问法需要调整），而不是硬挑一个会误派的门槛。
func recommend(stats []thresholdStats) (thresholdStats, bool) {
	best, ok := thresholdStats{}, false
	for _, s := range stats {
		if s.Misroute > 0 {
			continue
		}
		if s.Covered == 0 {
			// 覆盖为 0 的档位**不是推荐值**：它「零误接管」是因为什么都没采纳
			// （空推荐比不推荐更坏——照着它设门槛 = 快路径永不生效，且报告看着像
			// 「没有误派」）。
			continue
		}
		if !ok || s.Covered > best.Covered || (s.Covered == best.Covered && s.Threshold > best.Threshold) {
			best, ok = s, true
		}
	}
	return best, ok
}

// bestAccuracy 最高准确率档（覆盖为 0 的档位不参与——它没有准确率可言）。
func bestAccuracy(stats []thresholdStats) (thresholdStats, bool) {
	best, ok := thresholdStats{}, false
	for _, s := range stats {
		if s.Covered == 0 {
			continue
		}
		if !ok || s.Accuracy > best.Accuracy ||
			(s.Accuracy == best.Accuracy && s.Covered > best.Covered) {
			best, ok = s, true
		}
	}
	return best, ok
}

// routeCandidates 从路由表派生决策面候选集（路由名 → 描述）——与平台装配面同源
// （决策面只看得到路由名与描述；slug 尾段即路由名）。
func routeCandidates(outcome *agents.LoadOutcome) map[string]string {
	out := map[string]string{}
	for _, e := range outcome.Reg.Routing().Entries() {
		name := agents.RouteTail(e.Slug)
		if name == "" {
			continue
		}
		desc := e.RouteDesc
		if desc == "" {
			desc = fmt.Sprintf("%s（触发词：%s）", strings.Join(e.Domain, "/"), strings.Join(e.RouteKeywords, "/"))
		}
		out[name] = desc
	}
	return out
}

// loadExperts 选专家包来源：指定目录 > ./experts > 内嵌 seed。
func loadExperts(dir string) (fsys fs.FS, src string) {
	if dir != "" {
		if _, err := os.Stat(dir); err != nil {
			fatalf("领域包目录 %s 不存在", dir)
		}
		return os.DirFS(dir), dir
	}
	if _, err := os.Stat("experts"); err == nil {
		return os.DirFS("experts"), "experts"
	}
	return agents.SeedFS(), "内嵌 seed"
}

// parseThresholds 解析门槛档位（逗号分隔，0-1）。
func parseThresholds(raw string) ([]float64, error) {
	var out []float64
	for part := range strings.SplitSeq(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		var f float64
		if _, err := fmt.Sscanf(part, "%g", &f); err != nil {
			return nil, ekiterrors.Newf("档位 %q 不是数字", part)
		}
		if f < 0 || f > 1 {
			return nil, ekiterrors.Newf("档位 %v 越界（0-1）", f)
		}
		out = append(out, f)
	}
	if len(out) == 0 {
		return nil, ekiterrors.New("没有有效档位")
	}
	sort.Float64s(out)
	return out, nil
}

// truncate 截断（表格对齐用；总宽钉 n：n-1 内容 + 省略号。口径单源 =
// textutil.TruncEllipsis（批次四百七十九收编），其截断时宽为 n+1 会错格，
// 故取 n-1 档；n<=1 与负数不 panic——上游按空串/省略号处理）。
func truncate(s string, n int) string { return textutil.TruncEllipsis(s, n-1) }

// orNone 空串兜底（展示用）。
func orNone(s string) string {
	if strings.TrimSpace(s) == "" {
		return "(服务端自选)"
	}
	return s
}

// fatalf 致命错误：打印到 stderr 并返回退出码 1。
func fatalf(format string, args ...any) int {
	fmt.Fprintf(os.Stderr, "decisioncheck: "+format+"\n", args...)
	return 1
}
