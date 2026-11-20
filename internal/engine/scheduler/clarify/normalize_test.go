package clarify

// 归一层的**宿主侧**单测（渲染与反问消解留在编排侧；词面/LLM 面的槽位取数已随
// intent 包迁走，其单测见 internal/engine/scheduler/intent/normalize_test.go）。
//
// 拆包纪律：跨包的 _test.go 不可互相 import，故「被测函数在哪个包，测试就在哪个包」——
// 本文件只测留在本包的 resolveTermAnswer / standardNote / termEntryByWord / 反问闸门。
import (
	"context"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/intent"
)

// termTestTable 归一单测词表（与 seed/_shared/term_map.yaml 同构的子集）。
// 与 intent 包那份是**夹具复制**（跨包不可 import 对方的 _test.go）——词表数据同源，
// 被测行为仍只有一份实现。
func termTestTable() *agents.RoutingTable {
	return &agents.RoutingTable{TermMap: []agents.TermEntry{
		{Word: "磁盘空间不足", Dimension: "disk_space", Terms: []string{"磁盘使用率", "inode 使用率"}},
		{Word: "磁盘满", Dimension: "disk_space", Terms: []string{"磁盘使用率", "inode 使用率", "大文件定位"}},
		{Word: "内存泄漏", Dimension: "memory", Terms: []string{"内存水位", "进程 RSS 排查"}},
		{Word: "负载", Dimension: "system_load", Terms: []string{"系统负载 load average", "CPU 利用率"},
			Vague: true, Clarify: &agents.TermClarify{Question: "负载高具体指哪类资源紧张？",
				Options: []string{"CPU", "内存", "磁盘 IO"}, Fallback: "不清楚，全面查"}},
	}}
}

func TestResolveTermAnswer(t *testing.T) {
	e, _ := termEntryByWord(termTestTable(), "负载")
	if e == nil || e.Clarify == nil {
		t.Fatal("词条缺失")
	}
	cases := []struct {
		answer         string
		refined        string
		fallback, want bool
	}{
		{"第一个", "CPU", false, true},
		{"第2个", "内存", false, true},
		{"选项三", "磁盘 IO", false, true},
		{"内存", "内存", false, true},
		{"帮我看看磁盘io", "磁盘 IO", false, true},
		{"不清楚，全面查", "", true, true},
		{"不清楚", "", true, true},
		{"看看日志吧", "", false, false},
		{"第五个", "", false, false},
		{"", "", false, false},
	}
	for _, c := range cases {
		refined, fallback, ok := resolveTermAnswer(e, c.answer)
		if ok != c.want || (ok && (refined != c.refined || fallback != c.fallback)) {
			t.Fatalf("resolve(%q) = (%q,%v,%v) want (%q,%v,%v)", c.answer, refined, fallback, ok, c.refined, c.fallback, c.want)
		}
	}
}

func TestResolveTermAnswerNil(t *testing.T) {
	if _, _, ok := resolveTermAnswer(nil, "CPU"); ok {
		t.Fatal("nil 词条不应衔接")
	}
	nonVague, _ := termEntryByWord(termTestTable(), "磁盘满")
	if _, _, ok := resolveTermAnswer(nonVague, "CPU"); ok {
		t.Fatal("无 clarify 模板不应衔接")
	}
}

func TestStandardNote(t *testing.T) {
	tbl := termTestTable()
	got := standardNote(tbl, contract.Slots{contract.SlotStandard: {Value: "system_load", Source: "rule", Evidence: "负载"}})
	want := "【症状标准化】（系统补充，仅供分析参考，以用户原始表述为准）\n" +
		"维度: system_load（来源: 词表命中「负载」）\n" +
		"标准术语: 系统负载 load average、CPU 利用率"
	if got != want {
		t.Fatalf("渲染不符:\n got=%q\nwant=%q", got, want)
	}
	// LLM 面：术语取该维度全部词条并集。
	got = standardNote(tbl, contract.Slots{contract.SlotStandard: {Value: "disk_space", Source: "llm", Evidence: "disk_space"}})
	if !strings.Contains(got, "来源: 语义推断") || !strings.Contains(got, "大文件定位") {
		t.Fatalf("LLM 面渲染不符: %q", got)
	}
	// 细分行 + 用户澄清来源。
	got = standardNote(tbl, contract.Slots{contract.SlotStandard: {Value: "system_load:CPU", Source: "clarify", Evidence: "负载"}})
	if !strings.Contains(got, "来源: 用户澄清") || !strings.Contains(got, "细分: CPU") {
		t.Fatalf("clarify 渲染不符: %q", got)
	}
	// 无槽位 = 空（flowInput 与现状逐字节一致）。
	if got := standardNote(tbl, contract.Slots{}); got != "" {
		t.Fatalf("无槽位应为空: %q", got)
	}
}

func TestTermEntryByWord(t *testing.T) {
	tbl := termTestTable()
	if e, ok := termEntryByWord(tbl, "负载"); !ok || e.Dimension != "system_load" {
		t.Fatalf("回查失败: %+v", e)
	}
	if _, ok := termEntryByWord(nil, "负载"); ok {
		t.Fatal("nil 表应未命中")
	}
	if _, ok := termEntryByWord(tbl, "不存在"); ok {
		t.Fatal("未知词应未命中")
	}
}

func TestMaybeTermClarifyGate(t *testing.T) {
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	reg := out.Reg
	if err != nil {
		t.Fatalf("LoadFS: %v", err)
	}
	ir, err := intent.NewIntentRouter(nil, reg.Routing())
	if err != nil {
		t.Fatalf("router: %v", err)
	}
	s := New(fakeCore{deps: &contract.Deps{Reg: reg, Intent: ir}})
	mk := func() *contract.Decision {
		return &contract.Decision{Target: contract.TargetFault, Slots: contract.Slots{contract.SlotStandard: {Value: "system_load", Source: "rule", Evidence: "负载"}}}
	}
	dec := mk()
	if !s.maybeTermClarify(context.Background(), dec, "", "", false) {
		t.Fatal("故障链+vague 应触发反问")
	}
	ps := contract.ParsePendingState(dec.Clarify)
	if dec.Action != "clarify" || ps.Kind != contract.PendingTerm || ps.Word != "负载" || ps.Orig != "workflow/fault-diagnosis" || ps.Plan != "0" || dec.Target != contract.TargetSelf || len(dec.Options) != 4 {
		t.Fatalf("反问改写不符: %+v", dec)
	}
	if s.maybeTermClarify(context.Background(), mk(), "负载", "", false) {
		t.Fatal("suppress 同词应抑制")
	}
	dec = mk()
	dec.Target = contract.TargetPatrol
	if s.maybeTermClarify(context.Background(), dec, "", "", false) {
		t.Fatal("巡检不问")
	}
	dec = mk()
	dec.Target = contract.TargetAskOps
	if s.maybeTermClarify(context.Background(), dec, "", "", false) {
		t.Fatal("无方案意图的兜底不问")
	}
	// 显式指令守卫：路由词在场（巡检→system-patrol）时模糊词是产出对象，不反问
	//（实弹回归：e2e A29/A35「执行例行巡检并输出负载结论」曾被劫持为反问）。
	dec = mk()
	if s.maybeTermClarify(context.Background(), dec, "", "执行例行巡检并输出负载结论", false) {
		t.Fatal("显式工作流指令在场不应反问")
	}
	dec = mk()
	if !s.maybeTermClarify(context.Background(), dec, "", "服务器负载很高，帮我执行修复", false) {
		t.Fatal("无路由词的故障/方案场景应反问")
	}
	dec = mk()
	dec.Slots[contract.SlotStandard] = contract.Slot{Value: "system_load:CPU", Source: "rule", Evidence: "负载"}
	if s.maybeTermClarify(context.Background(), dec, "", "", false) {
		t.Fatal("已细分不问")
	}
	dec = mk()
	dec.Slots[contract.SlotStandard] = contract.Slot{Value: "system_load", Source: "llm", Evidence: "system_load"}
	if s.maybeTermClarify(context.Background(), dec, "", "", false) {
		t.Fatal("LLM 面槽位无模板不问")
	}
	// 自主压缩交互（批次一百六十一）：机器身份会话首轮跳过标准化反问——模糊维度不
	// 臆测细分，以现有信息随链下发；Autonomy 标记留痕。
	dec = mk()
	if s.maybeTermClarify(context.Background(), dec, "", "", true) {
		t.Fatal("自主轮应跳过标准化反问")
	}
	if dec.Autonomy != AutonomyTermSkipped || dec.Action != "" || dec.Target != contract.TargetFault {
		t.Fatalf("自主跳过应原决策直通+标记: %+v", dec)
	}
	// 追加三勘误：反问资格不成立时自主轮不得打标——标记语义=「反事实反问存在且被
	// 压缩」，无槽位（本就无反问资格）打标=观测面膨胀（深挖自审实锤）。
	dec = mk()
	dec.Slots = contract.Slots{}
	if s.maybeTermClarify(context.Background(), dec, "", "", true) {
		t.Fatal("无标准化槽位不问")
	}
	if dec.Autonomy != "" {
		t.Fatalf("资格不成立不应打标: %+v", dec)
	}
}
