package conf_test

// 定价示例的**币种口径**门禁（批次四百）。
//
// # 缺陷本体
//
// `llm.pricing` 的字段单位是 **USD / 1M tokens**（`conf.ModelPricing` 注释、
// `internal/conf/config.go:34`），但本仓在用的模型（`deepseek-v4.1-flash`、
// `mimo-v2.5-pro`）厂商**按人民币报价**（百炼：输入 ¥2/1M、输出 ¥8/1M 忙时档）。
// 于是 `etc/config-*.yaml` 的定价示例一度把 **¥2/¥8 原样填进标注「USD」的字段**：
//
//	#   deepseek-v4.1-flash:
//	#     input_per_m: 2.0
//	#     output_per_m: 8.0
//
// 照抄即**高估 6.69 倍**（2026-10-22 汇率 CNY→USD = 0.1495）⇒ 成本账虚高，
// 而成本账是定价模型 C 毛利推算的**唯一数字来源**（台账 §2.8 / §8.51）⇒
// 结论层面失真。
//
// # 为什么值得钉一条门禁（而不是「下次注意」）
//
// 这类缺陷的失效形态是**静默的**：数值合法、配置能加载、面板能显示，
// 没有任何一处报错——只有把成本结论拿去谈判/定价时才发现量级错了。
// 而仓内 `llm.pricing` 示例是**运维配价的抄写模板**（5 份 etc 配置同一形态），
// 模板里的错值会被原样复制到生产的 `bq_setting` 覆盖层。
//
// # 判据设计
//
// 判据面 = **仓内 etc 配置的定价示例文本**（含注释态——示例本就是注释，
// 启用与否是运维的选择，门禁只管「示例里的数字对不对」）。
// 真相源 = 本文件内的 `vendorShadowPrice` 表（厂商公开价 + 汇率 + 采集日期）。
//
// 三条约束：
//  1. 示例数值必须**等于**厂商价按当期汇率折算出的美元影子价（容差 1e-6 相对误差）；
//  2. 示例的模型名必须在真相源表里（表外的模型 = 无出处 = 判红，防止「随手编个价」）；
//  3. **判据面不得为空**——扫不到任何定价示例即判红（防「门禁空转一路绿」，
//     与本仓既有门禁的同一纪律：空判据面是最危险的绿）。
//
// # 为什么不校验「配置里实际生效的 pricing」
//
// 生效面（`bq_setting` 覆盖层）在生产库上，本门禁在仓内跑不到；
// 而仓内 etc 配置的 pricing 段**全为注释态**（刻意不预置价格：预置了就变成
// 「平台自己给模型定了价」，与「配了控制台才显示成本估算」的语义相悖）⇒
// 生效面的正确性由启动 WARN（`run.go` 的 `warnUnpricedModels`）+ 事件面
// `cost_unpriced` 三态承担（批次三百九十七已钉），**不重复造第二套判据**。

import (
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// vendorShadowPrice 厂商公开价 → 美元影子价（USD / 1M tokens）真相源。
//
// 采集日期 2026-10-22；汇率 CNY→USD = 0.1495（open.er-api.com 当日报价 0.149493）。
// **折算价是「影子单价」**：厂商按人民币报价、且本仓走的是百炼 Token Plan
// 席位订阅（额度内边际成本 0）⇒ 影子单价用于「若按量付费要花多少」的**可比口径**，
// 不是实际账单（台账 §2.2 / §8.54）。
type shadowPrice struct {
	Model        string
	InputPerM    float64 // 美元 / 1M tokens
	OutputPerM   float64
	CNYPerMInput float64 // 厂商按人民币报价的原值（0 = 厂商本就以美元报价）
	CNYPerMOut   float64
	Source       string
}

var vendorShadowPrice = []shadowPrice{
	{
		Model: "deepseek-v4.1-flash",
		// 百炼按量价忙时档 ¥2/¥8 每百万 token（闲时 ¥1/¥4，08:00–22:00 为忙时）；
		// 2 × 0.1495 = 0.299 ≈ 0.30，8 × 0.1495 = 1.196 ≈ 1.20。
		InputPerM: 0.30, OutputPerM: 1.20,
		CNYPerMInput: 2, CNYPerMOut: 8,
		Source: "阿里云百炼模型定价页（华北2北京，DeepSeek 第三方模型）",
	},
	{
		Model: "qwen3.8-flash",
		// 百炼按量价 ¥0.8/¥2.7 每百万 token（0<Token≤1M，**无峰谷分档**）；
		// 0.8 × 0.1495 = 0.120，2.7 × 0.1495 = 0.404。
		// ⚠ 生产实际在用的两个模型之一（另一个是 deepseek-v4.1-flash）⇒ 必须收进真相源，
		// 否则 scripts/set-pricing-215.sh 配价时无处交叉核对（会拒绝写）。
		InputPerM: 0.12, OutputPerM: 0.40,
		CNYPerMInput: 0.8, CNYPerMOut: 2.7,
		Source: "阿里云百炼模型定价页（华北2北京，qwen3.8-flash，0<Token≤1M）",
	},
	{
		Model: "mimo-v2.5-pro",
		// MiMo 官方美元 list price $1/$3 每百万 token（百炼转售价 ¥7/¥21 ≈ $1.05/$3.14，
		// 量级一致）⇒ 影子价取官方美元价。**厂商本就以美元报价** ⇒ CNY 原值留 0
		// （表示「不适用人民币折算校验」，见 TestVendorShadowPriceArithmetic 的分支）。
		InputPerM: 1.00, OutputPerM: 3.00,
		Source: "MiMo 官方美元 list price（百炼转售价 ¥7/¥21 约合 $1.05/$3.14）",
	},
}

// 定价示例注释块的解析：模型名行 + 其后两行 input/output。
// 例：
//
//	#   deepseek-v4.1-flash:              # 配了控制台才显示成本估算…
//	#     input_per_m: 0.30               # 影子单价：…
//	#     output_per_m: 1.20              # 同上：…
var (
	priceModelRe = regexp.MustCompile(`(?m)^\s*#\s{2,}([A-Za-z0-9][A-Za-z0-9._/-]*):\s*(?:#.*)?$`)
	priceInRe    = regexp.MustCompile(`(?m)^\s*#\s+input_per_m:\s*([0-9.]+)`)
	priceOutRe   = regexp.MustCompile(`(?m)^\s*#\s+output_per_m:\s*([0-9.]+)`)
)

// pricingExample 一条被扫到的定价示例。
type pricingExample struct {
	File   string
	Model  string
	Input  float64
	Output float64
}

// scanPricingExamples 扫一份配置文本里的全部定价示例（注释态）。
func scanPricingExamples(file, src string) []pricingExample {
	var out []pricingExample
	lines := strings.Split(src, "\n")
	for i := 0; i < len(lines); i++ {
		m := priceModelRe.FindStringSubmatch(lines[i])
		if m == nil {
			continue
		}
		model := m[1]
		// 模型名之后两行必须是 input/output（示例块的固定形态）。
		if i+2 >= len(lines) {
			continue
		}
		in := priceInRe.FindStringSubmatch(lines[i+1])
		out2 := priceOutRe.FindStringSubmatch(lines[i+2])
		if in == nil || out2 == nil {
			continue
		}
		var fIn, fOut float64
		if _, err := fmt.Sscanf(in[1], "%g", &fIn); err != nil {
			continue
		}
		if _, err := fmt.Sscanf(out2[1], "%g", &fOut); err != nil {
			continue
		}
		out = append(out, pricingExample{File: file, Model: model, Input: fIn, Output: fOut})
	}
	return out
}

// hasPricingSection 该配置文本里是否出现 pricing 段（注释态也算——示例本就是注释）。
func hasPricingSection(src string) bool {
	for _, line := range strings.Split(src, "\n") {
		if strings.Contains(line, "pricing:") {
			return true
		}
	}
	return false
}

// gitTrackedConfig 该 etc 配置文件是否被 git 跟踪（仓内契约 vs 本机私有文件）。
//
// 用 git ls-files 判定而非读 .gitignore：前者是**事实源**（被跟踪即入库），
// 后者是意图（被忽略未必未跟踪——config-local.yaml 正是「被忽略规则命中但已跟踪」的例外）。
// git 不可用时（源码分发包）返回 true（保守：宁多判不漏判）。
func gitTrackedConfig(root, name string) bool {
	out, err := exec.Command("git", "-C", root, "ls-files", "etc/"+name).Output()
	if err != nil {
		return true // git 不可用 ⇒ 无法判「未跟踪」⇒ 保守按跟踪处理
	}
	return strings.TrimSpace(string(out)) != ""
}

// pricingExampleHosts 仓内**应当带定价示例**的发布物清单。
//
// 为什么用**显式清单**而不是「目录扫描 + 有才查」：
// 「有才查」形态下，示例块被整体删掉（连 `pricing:` 段一起）时，判据扫不到东西
// ⇒ 不报 ⇒ 门禁**静默失效**（实测：删掉 config-analyzer 的整个示例块后判据全绿）。
// 显式清单把「这些文件应当带示例」变成**期望** ⇒ 缺示例即红。
//
// 清单本身要可核对：这些文件在仓内是**跟踪的发布物**（`git ls-files` 命中），
// 且都带 `llm:` 段 ⇒ 配价示例对它们是有效指引。
var pricingExampleHosts = []string{
	"config-analyzer.yaml",
	"config-k8s.yaml",
	"config-local.yaml",
	"config-nomcp.yaml",
	"config-uiopt.yaml",
}

// TestEtcPricingExamplesUseUSDShadowPrice 定价示例必须是「厂商价折算后的美元影子价」。
//
// 变异点：把示例的 input_per_m 改回人民币原值（2.0）⇒ 必须真红。
func TestEtcPricingExamplesUseUSDShadowPrice(t *testing.T) {
	root := filepath.Clean(filepath.Join("..", ".."))
	etcDir := filepath.Join(root, "etc")
	entries, err := os.ReadDir(etcDir)
	if err != nil {
		t.Fatalf("读 %s 失败: %v", etcDir, err)
	}
	var files []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), "config-") || !strings.HasSuffix(e.Name(), ".yaml") {
			continue
		}
		// 只门禁**跟踪的发布物**：etc/config-local-*.yaml 被 .gitignore 排除
		// （config-local.yaml 是既有例外，已跟踪）⇒ 未跟踪文件不是仓内契约，
		// 它的示例形态由本机持有者自己负责，不进仓级门禁。
		if !gitTrackedConfig(root, e.Name()) {
			continue
		}
		files = append(files, filepath.Join(etcDir, e.Name()))
	}
	if len(files) == 0 {
		t.Fatal("etc/ 下没有配置文件——门禁判据面为空，会一路绿")
	}
	truth := map[string]shadowPrice{}
	for _, p := range vendorShadowPrice {
		truth[p.Model] = p
	}

	var scanned int
	var allExamples []pricingExample
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("读 %s 失败: %v", f, err)
		}
		rel, _ := filepath.Rel(root, f)
		examples := scanPricingExamples(rel, string(src))
		scanned += len(examples)
		allExamples = append(allExamples, examples...)
		// **逐文件**断言：文件里出现了 pricing 段，就必须至少有一条**合规示例**。
		// 为什么不能只看全仓总数：全仓计数非零时，个别文件把示例删干净了照样绿
		// （实测：删掉一个文件的示例块，其余文件仍有 ⇒ 判据全绿 ⇒ 门禁失效）。
		// 「某文件的示例被删」正是本门禁要防的退化形态之一。
		if hasPricingSection(string(src)) && len(examples) == 0 {
			t.Errorf("%s: 出现 pricing 段却扫不到任何定价示例——示例形态漂移或被删空，"+
				"门禁在本文件上已失效（请恢复示例或同步改判据）", rel)
			continue
		}
		for _, ex := range examples {
			scanned++
			want, ok := truth[ex.Model]
			if !ok {
				t.Errorf("%s: 定价示例模型 %q 不在真相源表内（厂商价无出处 = 可能随手编价）——"+
					"请在 vendorShadowPrice 补上厂商公开价与出处", rel, ex.Model)
				continue
			}
			if math.Abs(ex.Input-want.InputPerM) > 1e-9 {
				t.Errorf("%s: %s 的 input_per_m = %v，期望 %v（厂商公开价折算的美元影子价，出处：%s）——"+
					"⚠ 厂商按人民币报价，直接填人民币数字会成倍高估（成本账虚高，业务结论失真）",
					rel, ex.Model, ex.Input, want.InputPerM, want.Source)
			}
			if math.Abs(ex.Output-want.OutputPerM) > 1e-9 {
				t.Errorf("%s: %s 的 output_per_m = %v，期望 %v（厂商公开价折算的美元影子价，出处：%s）——"+
					"⚠ 厂商按人民币报价，直接填人民币数字会成倍高估（成本账虚高，业务结论失真）",
					rel, ex.Model, ex.Output, want.OutputPerM, want.Source)
			}
		}
	}
	if scanned == 0 {
		t.Fatal("未扫到任何定价示例——判据面为空，会一路绿（示例形态变了或被删）")
	}

	// **清单驱动**：清单里的每个发布物必须带**至少一条**定价示例。
	// 这是「示例被整体删掉」的唯一拦截点——目录扫描形态下那种删除是静默的
	// （判据扫不到 ⇒ 不报 ⇒ 门禁失效）。
	byFile := map[string]int{}
	for _, ex := range allExamples {
		byFile[ex.File]++
	}
	for _, host := range pricingExampleHosts {
		if byFile[filepath.Join("etc", host)] == 0 {
			t.Errorf("etc/%s：清单登记为「应带定价示例」但扫到 0 条——"+
				"示例被删或形态漂移，门禁在该文件上已失效", host)
		}
	}
}

// TestVendorShadowPriceArithmetic 影子价必须**真由厂商价折算而来**。
//
// 这条是上一条的**前提自检**：若有人把影子价改成任意数字，上一条的
// 「期望值」也跟着漂 ⇒ 门禁就成了一对自说自话的数。此处独立钉住
// 「美元影子价 ≈ 人民币原价 × 汇率」（容差按影子价两位小数取整的舍入区间）。
func TestVendorShadowPriceArithmetic(t *testing.T) {
	const cnyToUSD = 0.1495 // 2026-10-22 汇率（open.er-api.com：0.149493）
	for _, p := range vendorShadowPrice {
		if p.CNYPerMInput == 0 || p.CNYPerMOut == 0 {
			// 厂商本就以美元报价的模型（mimo-v2.5-pro）：无人民币原值可折算，
			// 只验它不是零价（零价 = 免费断言 = 账目缺口的另一种伪装）。
			if p.InputPerM == 0 || p.OutputPerM == 0 {
				t.Errorf("%s: 美元官方价不得为 0（零价=免费断言，掩盖真实成本）", p.Model)
			}
			continue
		}
		wantIn := p.CNYPerMInput * cnyToUSD
		wantOut := p.CNYPerMOut * cnyToUSD
		// 容差 = 折算值四舍五入到两位小数允许的半档（0.005）。
		if math.Abs(p.InputPerM-wantIn) > 0.005 {
			t.Errorf("%s: 美元影子价 input %v 与厂商价 %v 元 × 汇率 %v = %v 不符（超出取整容差 0.005）",
				p.Model, p.InputPerM, p.CNYPerMInput, cnyToUSD, wantIn)
		}
		if math.Abs(p.OutputPerM-wantOut) > 0.005 {
			t.Errorf("%s: 美元影子价 output %v 与厂商价 %v 元 × 汇率 %v = %v 不符（超出取整容差 0.005）",
				p.Model, p.OutputPerM, p.CNYPerMOut, cnyToUSD, wantOut)
		}
	}
}

// TestPricingExampleScannerDetectsRegress 把「判据自己失效」钉住。
//
// 若解析器某天扫不出示例（正则漂移 / 形态变了），主用例会因 scanned==0 判红；
// 但若有人同时把主用例的判红条件也删了，这里仍会红——
// **门禁的失效形态与门禁本身分离**，是本仓反复吃过亏的点（§8.49 断链、
// §8.52 均耗时分母：都是「判据没打到点上」而非「判据没跑」）。
func TestPricingExampleScannerDetectsRegress(t *testing.T) {
	src := "  # pricing:   # 单模型定价（USD / 1M tokens）\n" +
		"  #   deepseek-v4.1-flash:   # 配了控制台才显示成本估算\n" +
		"  #     input_per_m: 0.30\n" +
		"  #     output_per_m: 1.20\n"
	got := scanPricingExamples("t.yaml", src)
	if len(got) != 1 {
		t.Fatalf("应扫到 1 条定价示例，实得 %d: %+v", len(got), got)
	}
	if got[0].Model != "deepseek-v4.1-flash" || got[0].Input != 0.30 || got[0].Output != 1.20 {
		t.Fatalf("扫描结果不符: %+v", got[0])
	}
	// 人民币原值（缺陷形态）必须被扫出来并与期望不符（证明判据能打到点上）。
	bad := scanPricingExamples("t.yaml", strings.ReplaceAll(src, "0.30", "2.0"))
	if len(bad) != 1 || bad[0].Input != 2.0 {
		t.Fatalf("人民币原值形态应被扫出: %+v", bad)
	}
}
