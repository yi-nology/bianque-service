package clarify

// 自主压缩交互/记忆先读 单测（批次一百六十一；HandleTask 级集成在
// autonomy_flow_test.go，package scheduler_test 共用 newFixture 假 LLM 夹具）。

import (
	"context"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/intent"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func autoTestRouter(t *testing.T) (*Clarifier, *agents.Registry) {
	t.Helper()
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	reg := out.Reg
	if err != nil {
		t.Fatalf("LoadFS: %v", err)
	}
	ir, err := intent.NewIntentRouter(nil, reg.Routing())
	if err != nil {
		t.Fatalf("router: %v", err)
	}
	return New(fakeCore{deps: &contract.Deps{Reg: reg, Intent: ir}}), reg
}

func TestAutonomousTurn(t *testing.T) {
	mk := func(creator string) *model.Session { return &model.Session{Creator: creator} }
	for _, c := range []string{"alerts:webhook", "automation:7", "webhook:src", "ticket:helpdesk"} {
		if !autonomousTurn(mk(c), "") {
			t.Fatalf("机器身份 %q 首轮应判自主轮", c)
		}
	}
	// IM 通道豁免（追加批）：im: 会话首轮输入是真人首问，人在线等回复，不压缩。
	if autonomousTurn(mk("im:wecom-app"), "") {
		t.Fatal("IM 通道会话首问是真人输入，不应判自主轮")
	}
	if autonomousTurn(mk("zhangyi"), "") {
		t.Fatal("人类会话不应判自主轮")
	}
	if autonomousTurn(mk("alerts:webhook"), "上一轮结论") {
		t.Fatal("机器会话人类追答轮（history 非空）不应压缩")
	}
	if autonomousTurn(nil, "") {
		t.Fatal("nil 会话应安全判否")
	}
}

func TestAutoResolveClarify(t *testing.T) {
	s, _ := autoTestRouter(t)
	dec := contract.Decision{
		Priority: "P5", Target: contract.TargetSelf, Action: "clarify",
		Question: "先澄清：您要做的是安全审计还是日志审计？", Clarify: "审计",
		Options: []contract.ClarifyOption{
			{Label: "安全审计", Target: "specialists/security-assistant"},
			{Label: "日志审计", Target: "workflow/log-analysis"},
		},
		Slots:  contract.Slots{contract.SlotAction: {Value: "clarify", Source: "disambig", Evidence: "审计"}},
		Reason: "消歧「审计」无法判定：先澄清：您要做的是安全审计还是日志审计？",
		Trace: []contract.TraceNode{
			{Layer: "disambig", Label: "消歧「审计」", Hit: true},
			{Layer: "disambig", Label: "上下文不足 → 澄清", Hit: true, Winner: true},
		},
	}
	out := s.autoResolveClarify(context.Background(), dec)
	if out.Action != "" || out.Target != "specialists/security-assistant" {
		t.Fatalf("应自动取首选分支直派: %+v", out)
	}
	if out.Autonomy != AutonomyClarifyAuto || !strings.Contains(out.Reason, "自主入口压缩反问") {
		t.Fatalf("压缩标记/理由缺失: %+v", out)
	}
	if out.Question != "" || out.Clarify != "" || len(out.Options) != 0 {
		t.Fatalf("反问残留未清: %+v", out)
	}
	if _, ok := out.Slots[contract.SlotAction]; ok {
		t.Fatal("action=clarify 槽位投影应随消解撤除")
	}
	winner := 0
	var last contract.TraceNode
	for _, n := range out.Trace {
		if n.Winner {
			winner++
			last = n
		}
	}
	if winner != 1 || last.Layer != "dispatch" || last.Target != "specialists/security-assistant" {
		t.Fatalf("决策树应恒一 winner 且为消解节点: n=%d last=%+v", winner, last)
	}
	if !strings.Contains(last.Detail, "安全审计|日志审计") {
		t.Fatalf("候选清单应留痕: %+v", last)
	}
}

func TestAutoResolveClarifyAllDisabledKeepsAsk(t *testing.T) {
	s, reg := autoTestRouter(t)
	plug := agents.NewPlugboard(reg.Slugs(), map[string]bool{
		"specialists/security-assistant": true, "workflow/log-analysis": true})
	s = New(fakeCore{deps: &contract.Deps{Reg: reg, Intent: s.Deps().Intent, Plug: plug}})
	dec := contract.Decision{Action: "clarify", Target: contract.TargetSelf,
		Options: []contract.ClarifyOption{{Label: "安全审计", Target: "specialists/security-assistant"}}}
	if out := s.autoResolveClarify(context.Background(), dec); out.Action != "clarify" {
		t.Fatalf("候选全停用应保留反问: %+v", out)
	}
}

func memoryHintDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Session{}, &model.FinalizeOutbox{}); err != nil {
		t.Fatal(err)
	}
	rows := []model.Session{
		{SessionID: "h1", Host: "web-01", Status: model.SessionSucceeded, PinnedExpert: "workflow/log-analysis"},
		{SessionID: "h2", Host: "web-01", Status: model.SessionSucceeded, PinnedExpert: "workflow/log-analysis"},
		{SessionID: "h3", Host: "web-01", Status: model.SessionSucceeded, PinnedExpert: "specialists/security-assistant"},
		{SessionID: "h4", Host: "web-01", Status: model.SessionFailed, PinnedExpert: "workflow/rootcause-analysis"}, // 非终态成功不计
		{SessionID: "h5", Host: "web-02", Status: model.SessionSucceeded, PinnedExpert: "workflow/system-patrol"},   // 异主机不计
	}
	for i := range rows {
		if err := db.Create(&rows[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func TestMemoryHintFace(t *testing.T) {
	s, _ := autoTestRouter(t)
	db := memoryHintDB(t)
	sess := &model.Session{SessionID: "cur", Host: "web-01", Creator: "alerts:webhook"}
	dec := contract.Decision{Priority: "P5", Target: contract.TargetSelf, Reason: "概念类引导"}

	out := s.memoryHintFace(context.Background(), db, sess, dec)
	if out.Target != "workflow/log-analysis" || out.Source != "memory_hint" || out.Autonomy != AutonomyMemoryHint {
		t.Fatalf("经验应接管（log-analysis 2/3 达下限）: %+v", out)
	}
	if !strings.Contains(out.Reason, "web-01") || !strings.Contains(out.Reason, "workflow/log-analysis") {
		t.Fatalf("理由应写明主机与专家: %q", out.Reason)
	}
	winner := 0
	for _, n := range out.Trace {
		if n.Winner {
			winner++
		}
	}
	if winner != 1 {
		t.Fatalf("接管后决策树应恒一 winner: %d", winner)
	}
}

func TestMemoryHintFaceGates(t *testing.T) {
	s, _ := autoTestRouter(t)
	db := memoryHintDB(t)
	dec := contract.Decision{Priority: "P5", Target: contract.TargetSelf}

	// 下限不达：单次绑定不算经验。
	sess1 := &model.Session{SessionID: "cur", Host: "solo-01", Creator: "alerts:webhook"}
	if err := db.Create(&model.Session{SessionID: "solo1", Host: "solo-01",
		Status: model.SessionSucceeded, PinnedExpert: "workflow/log-analysis"}).Error; err != nil {
		t.Fatal(err)
	}
	if out := s.memoryHintFace(context.Background(), db, sess1, dec); out.Target != contract.TargetSelf {
		t.Fatalf("单次绑定不应接管: %+v", out)
	}
	// 准入形态判定：机器首轮+self 成立；人类会话（概念题引导语义不被经验劫持）与非
	// 首轮否决。总闸（contract.Deps.MemoryHint）在 routeInput 侧双闸，不进本判定。
	if !guardMemoryHintApplicable(sess1, "", contract.Decision{Target: contract.TargetSelf}) {
		t.Fatal("机器首轮+self 应准入")
	}
	if guardMemoryHintApplicable(&model.Session{SessionID: "u1", Host: "web-01"}, "", contract.Decision{Target: contract.TargetSelf}) {
		t.Fatal("人类会话不应准入记忆先读")
	}
	if guardMemoryHintApplicable(&model.Session{SessionID: "m1", Host: "web-01", Creator: "alerts:webhook"}, "上轮", contract.Decision{Target: contract.TargetSelf}) {
		t.Fatal("非首轮不应准入记忆先读")
	}
	if guardMemoryHintApplicable(&model.Session{SessionID: "m2", Host: "web-01", Creator: "alerts:webhook"}, "", contract.Decision{Target: "workflow/log-analysis"}) {
		t.Fatal("已有真实路由不应准入记忆先读")
	}
	// 集群锚点会话（追加三深挖补防）：K8s 告警带 host 标签时不被主机历史经验劫持。
	if guardMemoryHintApplicable(&model.Session{SessionID: "m3", Host: "web-01", Cluster: "prod-cls", Creator: "alerts:webhook"}, "", contract.Decision{Target: contract.TargetSelf}) {
		t.Fatal("集群锚点会话不应准入记忆先读")
	}
}
