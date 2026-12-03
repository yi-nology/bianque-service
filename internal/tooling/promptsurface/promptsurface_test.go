package promptsurface

import (
	"os"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

// entry 造一个最小条目（字节数由文本实际长度决定，避免手写字面量对不上）。
func entry(key, text string) Entry {
	return Entry{Key: key, Bytes: len(text), Text: text}
}

// base 造一份基线。
func baseOf(kv map[string]int) *Baseline {
	b := NewBaseline()
	for k, v := range kv {
		b.Set(k, v)
	}
	return b
}

func hasRule(vs []Violation, rule, key string) bool {
	for _, v := range vs {
		if v.Rule == rule && (key == "" || v.Key == key) {
			return true
		}
	}
	return false
}

// 判据一：预算。上界取「基线 + 容差」，边界值必须放行（否则等于零容差）。
func TestCheckBudgetBoundary(t *testing.T) {
	// 上界**写死 356**（基线 100 + 容差地板 256）而不是调用 Allowed 现算：
	// 若在这里用 Allowed，把容差改成 0 的变异会跟着改上界，用例照样绿——
	// 变异必须打在判据真正读取的量上（AGENTS.md「变异要打在决策点上」）。
	const allowed = 356
	at := entry("x", strings.Repeat("a", allowed))
	over := entry("x", strings.Repeat("a", allowed+1))
	b := baseOf(map[string]int{"x": 100})

	if vs := Check(&Surface{Entries: []Entry{at}}, b); hasRule(vs, RuleBudget, "x") {
		t.Fatalf("恰好等于上界应放行（容差=0 会让每次措辞优化都红）: %v", vs)
	}
	vs := Check(&Surface{Entries: []Entry{over}}, b)
	if !hasRule(vs, RuleBudget, "x") {
		t.Fatalf("超上界 1 字节应红: %v", vs)
	}
}

// 判据一（续）：未登记基线的单元受绝对上限约束，而不是无条件放行。
func TestCheckNewUnitCeiling(t *testing.T) {
	small := entry("new", strings.Repeat("a", 1024))
	if vs := Check(&Surface{Entries: []Entry{small}}, NewBaseline()); !hasRule(vs, RuleBaselineMissing, "new") {
		t.Fatalf("未登记基线应红 baseline-missing: %v", vs)
	}
	big := entry("new", strings.Repeat("a", NewAgentCeiling+1))
	if vs := Check(&Surface{Entries: []Entry{big}}, NewBaseline()); !hasRule(vs, RuleBudget, "new") {
		t.Fatalf("未登记且超上限应红 budget（默认不是放行）: %v", vs)
	}
}

// 判据二：未完成标记。
func TestCheckUnfinishedMarkers(t *testing.T) {
	vs := Check(&Surface{Entries: []Entry{entry("x", "第一行\n第二步 TODO 补样例\n")}}, NewBaseline())
	if !hasRule(vs, RuleMarker, "x") {
		t.Fatalf("TODO 应红: %v", vs)
	}
	var found bool
	for _, v := range vs {
		if v.Rule == RuleMarker && strings.Contains(v.Detail, "第 2 行") {
			found = true
		}
	}
	if !found {
		t.Fatalf("应在第 2 行报出标记位置: %v", vs)
	}
	if vs := Check(&Surface{Entries: []Entry{entry("x", "结论待补充")}}, NewBaseline()); !hasRule(vs, RuleMarker, "x") {
		t.Fatalf("中文标记应红: %v", vs)
	}
}

// 判据二（负对照）：**「占位」不是标记**——seed 里有 6 处正当用法
// （「token 一律占位引用」）。把它当标记就是假红，假红会逼人加豁免。
// 小写 todo 同样不判：那是示例命令里的内容，不是未完成标记。
func TestCheckMarkerNegativeControls(t *testing.T) {
	clean := []string{
		"拿到 token 一律用 $ARGUS_API_TOKEN 占位，不回显",
		"示例：todo list 输出为空说明清单已清",
		"TODOLIST 是另一个人写的模块名",
	}
	for _, text := range clean {
		if vs := Check(&Surface{Entries: []Entry{entry("x", text)}}, NewBaseline()); hasRule(vs, RuleMarker, "x") {
			t.Fatalf("%q 不应判为未完成标记: %v", text, vs)
		}
	}
}

// 判据三：未渲染模板。prompt 面没有渲染器，{{x}} 只会原样进上下文。
func TestCheckUnrenderedTemplate(t *testing.T) {
	vs := Check(&Surface{Entries: []Entry{entry("x", "按 {{project.path}} 定位")}}, NewBaseline())
	if !hasRule(vs, RuleTemplate, "x") {
		t.Fatalf("未渲染模板应红: %v", vs)
	}
}

// 判据四：includes 重复注入（含路径归一：./prompt.md 与 prompt.md 是同一文件）。
func TestCheckDuplicateIncludes(t *testing.T) {
	if vs := Check(&Surface{Entries: []Entry{{Key: "x", Bytes: 10, Text: "abc",
		Includes: []string{"a.md", "a.md"}}}}, NewBaseline()); !hasRule(vs, RuleDupInclude, "x") {
		t.Fatalf("重复 include 应红: %v", vs)
	}
	if vs := Check(&Surface{Entries: []Entry{{Key: "x", Bytes: 10, Text: "abc",
		PromptFile: "prompt.md", Includes: []string{"./prompt.md"}}}}, NewBaseline()); !hasRule(vs, RuleDupInclude, "x") {
		t.Fatalf("主文件又被列进 includes 应红（同段文本注入两次）: %v", vs)
	}
	if vs := Check(&Surface{Entries: []Entry{{Key: "x", Bytes: 10, Text: "abc",
		Includes: []string{"a.md", "b.md"}}}}, NewBaseline()); hasRule(vs, RuleDupInclude, "x") {
		t.Fatalf("不同 include 不应红: %v", vs)
	}
}

// 判据五：扫描面失效与幽灵条目。
func TestCheckEmptyScan(t *testing.T) {
	// 只有保留段 = 一个 agent 都没扫到 ⇒ 扫描失效不能表现为通过。
	s := &Surface{Entries: []Entry{entry(KeySoul, "灵魂"), entry(KeyEnvNotes, "")}}
	if vs := Check(s, baseOf(map[string]int{KeySoul: 6, KeyEnvNotes: 0})); !hasRule(vs, RuleEmptyScan, "") {
		t.Fatalf("零 agent 应红 empty-scan: %v", vs)
	}
}

func TestCheckBaselineGhost(t *testing.T) {
	s := &Surface{Entries: []Entry{entry("agent-a", "正文")}}
	b := baseOf(map[string]int{"agent-a": 6, "agent-removed": 100})
	if vs := Check(s, b); !hasRule(vs, RuleBaselineGhost, "agent-removed") {
		t.Fatalf("幽灵条目应红（否则 budget 对它空转）: %v", vs)
	}
}

// nil 基线 = 空基线（不是 panic，也不是「没有约束」）：语义上它让每个单元都
// 走「未登记」分支，于是门禁仍然会红——「读不到基线」绝不能表现为通过。
func TestCheckNilBaseline(t *testing.T) {
	vs := Check(&Surface{Entries: []Entry{entry("a", "正文")}}, nil)
	if !hasRule(vs, RuleBaselineMissing, "a") {
		t.Fatalf("nil 基线应走未登记分支: %v", vs)
	}
}

// 基线文件解析：坏了不能当成空基线。
func TestParseBaselineSchema(t *testing.T) {
	_, vs := ParseBaseline([]byte("# 注释\n\nagent-a\t100\n没有制表符\nagent-b\tNaN\nagent-c\t-5\nagent-a\t9\n"))
	want := map[string]string{
		"agent-a": "重复登记",
		"没有制表符":   "缺少 TAB",
		"agent-b": "字节数非法",
		"agent-c": "字节数非法",
	}
	got := map[string]string{}
	for _, v := range vs {
		if v.Rule != RuleBaselineSchema {
			t.Fatalf("意外判据: %v", v)
		}
		got[v.Key] = v.Detail
	}
	if len(got) != len(want) {
		t.Fatalf("违规条数 %d，期望 %d：%v", len(got), len(want), vs)
	}
	for k, frag := range want {
		if !strings.Contains(got[k], frag) {
			t.Fatalf("%q 的说明应含 %q，实际 %q", k, frag, got[k])
		}
	}
}

// 0 字节是合法值：@env-notes 未配置时确实是 0，且必须留在基线里——
// 「今天为空」不是隐藏它的理由，否则它涨起来时没有基线可比。
func TestParseBaselineZeroAllowed(t *testing.T) {
	b, vs := ParseBaseline([]byte("@env-notes\t0\n"))
	if len(vs) != 0 {
		t.Fatalf("0 字节应合法: %v", vs)
	}
	if n, ok := b.Get(KeyEnvNotes); !ok || n != 0 {
		t.Fatalf("0 字节条目未保留: %d %v", n, ok)
	}
}

func TestRenderParseRoundTrip(t *testing.T) {
	b := baseOf(map[string]int{"b-agent": 200, "@soul": 1045, "a-agent": 10})
	raw := b.Render("# header\n")
	got, vs := ParseBaseline(raw)
	if len(vs) != 0 {
		t.Fatalf("回写结果应可再解析: %v", vs)
	}
	if len(got.Values) != len(b.Values) {
		t.Fatalf("条目数不一致: %v vs %v", got.Values, b.Values)
	}
	for k, v := range b.Values {
		if n, ok := got.Get(k); !ok || n != v {
			t.Fatalf("%s: %d → %d (%v)", k, v, n, ok)
		}
	}
}

// 回写决策点：五条规则逐条钉住。
func TestApplyUpdateRules(t *testing.T) {
	s := &Surface{Entries: []Entry{
		entry("raised", strings.Repeat("a", 500)),  // 上涨
		entry("noise", strings.Repeat("a", 300)),   // 容差内下降（基线 400）
		entry("dropped", strings.Repeat("a", 100)), // 超容差下降（基线 1000）
		entry("brand-new", strings.Repeat("a", 50)),
	}}
	b := baseOf(map[string]int{"raised": 100, "noise": 400, "dropped": 1000, "gone": 999})

	res := ApplyUpdate(s, b, false)
	if len(res.Refused) != 1 || res.Refused[0].Key != "dropped" {
		t.Fatalf("超容差下降应被拒: %v", res.Refused)
	}
	if n, _ := res.Next.Get("raised"); n != 500 {
		t.Fatalf("上涨应抬基线: %d", n)
	}
	if n, _ := res.Next.Get("noise"); n != 400 {
		t.Fatalf("容差内下降不得下磨地板: %d", n)
	}
	if n, _ := res.Next.Get("brand-new"); n != 50 {
		t.Fatalf("新单元应登记: %d", n)
	}
	if _, ok := res.Next.Get("gone"); ok {
		t.Fatal("幽灵条目应删除（留着会让判据空转）")
	}

	allowed := ApplyUpdate(s, b, true)
	if len(allowed.Refused) != 0 {
		t.Fatalf("--allow-drop 应放行: %v", allowed.Refused)
	}
	if n, _ := allowed.Next.Get("dropped"); n != 100 {
		t.Fatalf("--allow-drop 应写入真实值: %d", n)
	}
}

// 集成：度量真内嵌 seed。这条同时钉住「装配口径来自 agents.LoadExperts」——
// 若改成自己解析 yaml，条目数/字节数会与 Registry.Prompt 对不上。
func TestMeasureSeed(t *testing.T) {
	s, err := Measure(agents.SeedFS())
	if err != nil {
		t.Fatalf("度量: %v", err)
	}
	if n := len(s.Agents()); n < 10 {
		t.Fatalf("只扫到 %d 个 agent——扫描面失效（seed 布局变了？）", n)
	}
	keys := map[string]bool{}
	for _, e := range s.Entries {
		keys[e.Key] = true
		if e.Bytes != len(e.Text) {
			t.Fatalf("%s: 字节数与文本长度不一致 %d vs %d", e.Key, e.Bytes, len(e.Text))
		}
	}
	for _, k := range []string{KeySoul, KeyEnvNotes} {
		if !keys[k] {
			t.Fatalf("保留段 %s 必须登记（它与 agent prompt 花同一份上下文预算）", k)
		}
	}
	for _, e := range s.Agents() {
		if e.Bytes == 0 {
			t.Fatalf("%s: kind=llm 的模型可见文本为空", e.Key)
		}
	}
}

// 集成：已提交的基线必须与当前 seed 一致。
//
// 这条是「改提示词忘跑 -update」的兜底——CI 里 make prompt-surface-check 会红，
// 但单包测试也要能独立发现问题（否则改了 seed 的人只看单包测试会以为没事）。
func TestBaselineMatchesSeed(t *testing.T) {
	raw, err := os.ReadFile("../../../docs/prompt-budget.tsv")
	if err != nil {
		t.Fatalf("读基线失败（缺失=门禁没有地板）: %v", err)
	}
	b, schema := ParseBaseline(raw)
	if len(schema) != 0 {
		t.Fatalf("基线不可解析: %v", schema)
	}
	s, err := Measure(agents.SeedFS())
	if err != nil {
		t.Fatalf("度量: %v", err)
	}
	if vs := Check(s, b); len(vs) != 0 {
		var lines []string
		for _, v := range vs {
			lines = append(lines, v.String())
		}
		t.Fatalf("基线已漂移，跑 go run ./cmd/tool prompt-surface-check -update 后复核：\n%s",
			strings.Join(lines, "\n"))
	}
}

// 门禁自身失败与判据判红必须是两个退出码（2 vs 1）：
// 混成一个，人就会去改提示词来修环境问题。
func TestMainMissingBaselineExits2(t *testing.T) {
	dir := t.TempDir()
	if code := Main([]string{"-baseline", dir + "/absent.tsv"}); code != 2 {
		t.Fatalf("缺基线应 exit 2（自身失败），实际 %d", code)
	}
}
