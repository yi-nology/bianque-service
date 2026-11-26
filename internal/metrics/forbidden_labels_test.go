package metrics

// 指标标签的**无界基数**门禁（批次五百八十三）。
//
// 背景（批次五百八十一提的 kernel issue #178 / 批次五百八十二升级红利）：kernel
// metrics.ForbiddenLabels 把「看起来像维度、实则无界」的键列成禁区（session_id /
// agent_slug / payload / run_id / task_id / key / resource）。彼时它的 Validate
// 只认 kernel 自有指标名 ⇒ 宿主指标用不上这条判据；上游 #178 已拆出
// CheckLabels（只判禁区、与登记表无关），本文件**扫本包的指标定义源码取键、
// 逐键调上游 CheckLabels**——判据执行体单源 = kernel，宿主只供扫描面。
//
// 为什么扫源码而不是查运行时：promauto 的 *Vec 不导出 label 名；而源码里
// `[]string{...}` 是唯一事实源，读它意味着新增指标自动入面——不需要维护第二份
// 清单（维护第二份清单就是本仓反复治理的「两份真相必漂」）。
//
// 本轮实弹：`bianque_intents_total{target=<agent slug>}` 与禁区清单的 agent_slug
// 同形（专家目录会增长）⇒ 已改为有界三值 `target_kind`（self|agent|none）。
//
// # 判据面只到「键」，不到「值」
//
// kernel 的 `SpecSet`（v0.39）能给值域声明，但它的 `LabelDim.Values` 是**封闭枚举**
// （无 open 域）⇒ 本仓 `model` / `from` / `to` 这类配置驱动的维度声明不了，整体收编
// 不可行。故分工是：
//   - **键**：本文件扫源码，禁掉 kernel 的禁区键（会话/运行/任务 ID、agent_slug、
//     幂等键…）——键是硬违例，机械可判；
//   - **值**：埋点侧用**封闭词表**收口（如 background.go 的 intentTargetKind
//     只吐 self|agent|none，并有单测钉住）；动态维度（模型名等）保持原样，
//     其基数由配置面控制。

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	kmetrics "github.com/oagentkit/goagent-kernel/metrics"
)

// metricLabel 一处指标 label 声明（file:line + 指标名 + 键）。
type metricLabel struct {
	pos    string
	metric string
	key    string
}

// vecConstructors 带 label 维度的指标构造器（只有这些接受 []string label 表）。
var vecConstructors = map[string]bool{
	"NewCounterVec":   true,
	"NewGaugeVec":     true,
	"NewHistogramVec": true,
	"NewSummaryVec":   true,
}

// scanLabelKeys 从一个已解析文件的 AST 里取出全部 Vec 指标定义的 label 键。
//
// 形态：promauto.With(reg).NewXxxVec(prometheus.XxxOpts{Name: "..."}, []string{"a","b"})
// ⇒ 取最后一个实参（字符串切片字面量）与第一实参里的 Name 字段。
func scanLabelKeys(fset *token.FileSet, file *ast.File) []metricLabel {
	var out []metricLabel
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || !vecConstructors[sel.Sel.Name] || len(call.Args) < 2 {
			return true
		}
		name := optsName(call.Args[0])
		keys, ok := stringSlice(call.Args[len(call.Args)-1])
		if !ok {
			return true
		}
		line := fset.Position(call.Pos()).Line
		for _, k := range keys {
			out = append(out, metricLabel{
				pos:    filepath.Base(fset.Position(call.Pos()).Filename) + ":" + strconv.Itoa(line),
				metric: name,
				key:    k,
			})
		}
		return true
	})
	return out
}

// optsName 取 CompositeLit 里的 `Name: "..."` 字段值。
func optsName(expr ast.Expr) string {
	lit, ok := expr.(*ast.CompositeLit)
	if !ok {
		return "<unknown>"
	}
	for _, elt := range lit.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		id, ok := kv.Key.(*ast.Ident)
		if !ok || id.Name != "Name" {
			continue
		}
		if s, ok := kv.Value.(*ast.BasicLit); ok && s.Kind == token.STRING {
			if v, err := strconv.Unquote(s.Value); err == nil {
				return v
			}
		}
	}
	return "<unknown>"
}

// stringSlice 取 `[]string{"a","b"}` 字面量里的字符串。
func stringSlice(expr ast.Expr) ([]string, bool) {
	lit, ok := expr.(*ast.CompositeLit)
	if !ok {
		return nil, false
	}
	var out []string
	for _, elt := range lit.Elts {
		b, ok := elt.(*ast.BasicLit)
		if !ok || b.Kind != token.STRING {
			continue
		}
		if v, err := strconv.Unquote(b.Value); err == nil {
			out = append(out, v)
		}
	}
	return out, true
}

// TestNoForbiddenMetricLabels 判据：本包任何指标的 label 键都不得落在 kernel
// metrics.ForbiddenLabels（无界基数清单）。
//
// 判定面走上游 CheckLabels（issue #178 收编）：清单与判语是 kernel 的单一真源，
// 本文件只负责「扫出本包埋点用到的键」这宿主侧的一半。
func TestNoForbiddenMetricLabels(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	var all []metricLabel
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("解析 %s: %v", name, err)
		}
		all = append(all, scanLabelKeys(fset, file)...)
	}
	if len(all) == 0 {
		t.Fatal("扫描面为空——判据退化成永不报警（构造器形态变了？）")
	}

	for _, l := range all {
		if err := kmetrics.CheckLabels(kmetrics.Labels{l.key: ""}); err != nil {
			t.Errorf("%s [%s] 用 %q 当 label——%v（有界词表请按维度收敛，无界明细走事件/日志面）",
				l.pos, l.metric, l.key, err)
		}
	}
}

// TestForbiddenLabelScannerTeeth 牙齿自测：合成一段含 `agent_slug` 的指标定义，
// 扫描器必须抓住它（否则「本包零命中」可能只是扫描器瞎了）。
func TestForbiddenLabelScannerTeeth(t *testing.T) {
	src := `package metrics

import "github.com/prometheus/client_golang/prometheus/promauto"

var bad = promauto.With(nil).NewCounterVec(struct{}{}, []string{"agent_slug", "status"})
var good = promauto.With(nil).NewCounterVec(struct{}{}, []string{"status"})
`
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "synthetic.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	got := scanLabelKeys(fset, file)
	hit := false
	for _, l := range got {
		if l.key == "agent_slug" {
			hit = true
		}
	}
	if !hit {
		t.Fatalf("扫描器未抓到合成的 agent_slug label（判据无牙）：%v", got)
	}
	// 两条定义共 3 个键：agent_slug + status（bad）、status（good）。
	if len(got) != 3 {
		t.Fatalf("应取到 3 个 label 键，实际 %v", got)
	}
}
