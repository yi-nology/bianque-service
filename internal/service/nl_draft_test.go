package service

// 自然语言创建单测（批次一百七十九）：假模型桩 + NewStaticRouter——验证抽取归一
// （trigger/entry 白名单、cron 预验、围栏剥离）与未装配/空入参守卫。LLM 真实抽取质量
// 由 215 生产实弹验证（fast 档），单测钉行为契约。

import (
	"context"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/service/automation"
	"git.enjoye.top/enjoydream/bianque/internal/service/chain"

	einomodel "github.com/cloudwego/eino/components/model"
	einoschema "github.com/cloudwego/eino/schema"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/llm"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// nlStubModel 意图分类桩同款（Generate+Stream 双实现，回复固定脚本）。
type nlStubModel struct{ reply string }

func (m *nlStubModel) Generate(_ context.Context, _ []*einoschema.Message, _ ...einomodel.Option) (*einoschema.Message, error) {
	return &einoschema.Message{Role: einoschema.Assistant, Content: m.reply}, nil
}

func (m *nlStubModel) Stream(_ context.Context, _ []*einoschema.Message, _ ...einomodel.Option) (*einoschema.StreamReader[*einoschema.Message], error) {
	sr, sw := einoschema.Pipe[*einoschema.Message](1)
	sw.Send(&einoschema.Message{Role: einoschema.Assistant, Content: m.reply}, nil)
	sw.Close()
	return sr, nil
}

// nlSeqModel 按调用次序换剧本的桩（自修轮测试：首轮坏稿、修复轮好稿；越界复用末句）。
type nlSeqModel struct {
	replies []string
	calls   int
}

func (m *nlSeqModel) Generate(_ context.Context, _ []*einoschema.Message, _ ...einomodel.Option) (*einoschema.Message, error) {
	i := m.calls
	m.calls++
	if i >= len(m.replies) {
		i = len(m.replies) - 1
	}
	return &einoschema.Message{Role: einoschema.Assistant, Content: m.replies[i]}, nil
}

func (m *nlSeqModel) Stream(_ context.Context, _ []*einoschema.Message, _ ...einomodel.Option) (*einoschema.StreamReader[*einoschema.Message], error) {
	sr, sw := einoschema.Pipe[*einoschema.Message](1)
	sw.Send(&einoschema.Message{Role: einoschema.Assistant, Content: m.replies[0]}, nil)
	sw.Close()
	return sr, nil
}

func newChainNlSvc(t *testing.T, mdl einomodel.BaseChatModel) *chain.ChainSvc {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.ChainTemplate{}); err != nil {
		t.Fatal(err)
	}
	svc := chain.NewChainSvc(db, nil, nil)
	svc.SetNlLLM(llm.NewStaticRouter(mdl))
	svc.SetNlRoster(func() []string { return []string{"specialists/memory-analysis — 内存分析Agent"} })
	svc.SetRegistered(func(slug string) bool { return slug == "specialists/memory-analysis" })
	return svc
}

// 自修轮（批次一百八十二）：首稿编 slug 未过校验 → 失败清单喂回修正 → 修复稿过校验
// → ok=true。两段式校验/查重对修复稿同规。
func TestChainNlDraftSelfRepair(t *testing.T) {
	mdl := &nlSeqModel{replies: []string{
		"slug: workflow/custom/nl-test\nname: NL链\nversion: 3\nnodes:\n  - id: n1\n    type: agent\n    agent: specialists/ghost\n    instruction: x\nedges: []\n",
		"slug: workflow/custom/nl-test\nname: NL链\nversion: 3\nnodes:\n  - id: n1\n    type: agent\n    agent: specialists/memory-analysis\n    instruction: 分析 {{input}}\nedges: []\n",
	}}
	svc := newChainNlSvc(t, mdl)
	d, err := svc.NlDraft(context.Background(), "先做内存分析")
	if err != nil {
		t.Fatal(err)
	}
	if mdl.calls != 2 {
		t.Fatalf("首稿失败应触发自修轮（2 次 LLM 调用），实calls=%d", mdl.calls)
	}
	if !d.OK || !strings.Contains(d.SpecYAML, "specialists/memory-analysis") {
		t.Fatalf("修复稿应 ok=true: %+v", d)
	}
}

// 自修轮仍失败：以修复轮清单回显（ok=false），话术标注已自动重试。
func TestChainNlDraftRepairStillBad(t *testing.T) {
	mdl := &nlSeqModel{replies: []string{
		"slug: workflow/custom/nl-test\nname: NL链\nversion: 3\nnodes:\n  - id: n1\n    type: agent\n    agent: specialists/ghost\n    instruction: x\nedges: []\n",
		"slug: workflow/custom/nl-test\nname: NL链\nversion: 3\nnodes:\n  - id: n1\n    type: agent\n    agent: specialists/another-ghost\n    instruction: x\nedges: []\n",
	}}
	svc := newChainNlSvc(t, mdl)
	d, err := svc.NlDraft(context.Background(), "编一个链")
	if err != nil {
		t.Fatal(err)
	}
	if mdl.calls != 2 || d.OK || len(d.Issues) == 0 || !strings.Contains(d.Issues[0], "another-ghost") {
		t.Fatalf("修复稿仍坏应以修复轮清单回显: calls=%d %+v", mdl.calls, d)
	}
	if !strings.Contains(d.Message, "自动重试") {
		t.Fatalf("话术应标注已自动重试: %q", d.Message)
	}
}

func TestAutomationNlDraftExtraction(t *testing.T) {
	svc := &automation.AutomationSvc{}
	svc.SetNlLLM(llm.NewStaticRouter(&nlStubModel{reply: "```json\n{\"title\":\"每天巡检\",\"trigger_type\":\"cron\",\"cron_expr\":\"0 9 * * *\",\"entry\":\"patrol\",\"input\":\"执行例行巡检\",\"host\":\"\"}\n```"}))
	d, err := svc.NlDraft(context.Background(), "每天早上九点巡检一下")
	if err != nil {
		t.Fatal(err)
	}
	if !d.OK || d.Title != "每天巡检" || d.CronExpr != "0 9 * * *" || d.Entry != "patrol" {
		t.Fatalf("抽取归一异常: %+v", d)
	}
}

func TestAutomationNlDraftNormalize(t *testing.T) {
	// entry 白名单外回落 patrol；trigger 白名单外回落 cron。
	svc := &automation.AutomationSvc{}
	svc.SetNlLLM(llm.NewStaticRouter(&nlStubModel{reply: `{"title":"t","trigger_type":"monthly","cron_expr":"@daily","entry":"hack","input":""}`}))
	d, err := svc.NlDraft(context.Background(), "每天检查一次")
	if err != nil {
		t.Fatal(err)
	}
	if d.Entry != "patrol" || d.TriggerType != "cron" {
		t.Fatalf("白名单回落异常: %+v", d)
	}
}

func TestAutomationNlDraftBadCron(t *testing.T) {
	svc := &automation.AutomationSvc{}
	svc.SetNlLLM(llm.NewStaticRouter(&nlStubModel{reply: `{"title":"t","trigger_type":"cron","cron_expr":"每秒钟","entry":"patrol"}`}))
	d, err := svc.NlDraft(context.Background(), "每秒检查")
	if err != nil {
		t.Fatal(err)
	}
	if d.OK || d.Message == "" {
		t.Fatalf("非法 cron 应 ok=false 带话术: %+v", d)
	}
}

func TestAutomationNlDraftGuardrails(t *testing.T) {
	svc := &automation.AutomationSvc{}
	// 未装配
	if _, err := svc.NlDraft(context.Background(), "x"); err == nil || !strings.Contains(err.Error(), "未装配") {
		t.Fatalf("nil 路由应报未装配: %v", err)
	}
	svc.SetNlLLM(llm.NewStaticRouter(&nlStubModel{reply: "不是 json"}))
	if d, err := svc.NlDraft(context.Background(), "每天巡检"); err != nil || d.OK || d.Message == "" {
		t.Fatalf("坏 JSON 应 ok=false 带话术: %+v err=%v", d, err)
	}
	if _, err := svc.NlDraft(context.Background(), "  "); err == nil {
		t.Fatal("空入参应拒")
	}
}

func TestChainNlDraftExtraction(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.ChainTemplate{}); err != nil {
		t.Fatal(err)
	}
	svc := chain.NewChainSvc(db, nil, nil)
	svc.SetNlLLM(llm.NewStaticRouter(&nlStubModel{reply: "slug: workflow/custom/nl-test\nname: NL链\nversion: 3\nnodes:\n  - id: n1\n    type: agent\n    agent: specialists/memory-analysis\n    instruction: 分析 {{input}}\nedges: []\n"}))
	svc.SetNlRoster(func() []string { return []string{"specialists/memory-analysis — 内存分析Agent"} })
	// registered 缝放行（名册内专家）
	svc.SetRegistered(func(slug string) bool { return slug == "specialists/memory-analysis" })
	d, err := svc.NlDraft(context.Background(), "先做内存分析再通知我")
	if err != nil {
		t.Fatal(err)
	}
	_ = err
	if !d.OK || !strings.Contains(d.SpecYAML, "workflow/custom/nl-test") {
		t.Fatalf("合法草稿应 ok=true: %+v", d)
	}
}

func TestChainNlDraftIssues(t *testing.T) {
	svc := chain.NewChainSvc(nil, nil, nil)
	// 专家不在名册（registered 缝拒）→ issues 回显
	svc.SetNlLLM(llm.NewStaticRouter(&nlStubModel{reply: "slug: workflow/custom/nl-test\nname: NL链\nversion: 3\nnodes:\n  - id: n1\n    type: agent\n    agent: specialists/ghost\n    instruction: x\nedges: []\n"}))
	svc.SetNlRoster(func() []string { return []string{"specialists/memory-analysis — 内存分析Agent"} })
	svc.SetRegistered(func(slug string) bool { return slug == "specialists/memory-analysis" })
	d, err := svc.NlDraft(context.Background(), "编一个链")
	if err != nil {
		t.Fatal(err)
	}
	if d.OK || len(d.Issues) == 0 {
		t.Fatalf("未注册专家应 issues 回显: %+v", d)
	}
	// 非 YAML
	svc2 := chain.NewChainSvc(nil, nil, nil)
	svc2.SetNlLLM(llm.NewStaticRouter(&nlStubModel{reply: "这不是 yaml: ["}))
	svc2.SetNlRoster(func() []string { return []string{"x — y"} })
	d2, err := svc2.NlDraft(context.Background(), "编一个链")
	if err != nil || d2.OK || len(d2.Issues) == 0 {
		t.Fatalf("坏 YAML 应 issues 回显: %+v err=%v", d2, err)
	}
	// 未装配
	svc3 := chain.NewChainSvc(nil, nil, nil)
	if _, err := svc3.NlDraft(context.Background(), "x"); err == nil || !strings.Contains(err.Error(), "未装配") {
		t.Fatalf("nil 缝应报未装配: %v", err)
	}
}

func TestChainNlDraftDuplicateSlug(t *testing.T) {
	// 同名查重前置（批次一百七十九深测补）：撞已有模板 → issues 显形不进画布。
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.ChainTemplate{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.ChainTemplate{ID: "cht-x", Slug: "workflow/custom/nl-test", Name: "已有链", Enabled: false}).Error; err != nil {
		t.Fatal(err)
	}
	svc := chain.NewChainSvc(db, nil, nil)
	svc.SetNlLLM(llm.NewStaticRouter(&nlStubModel{reply: "slug: workflow/custom/nl-test\nname: NL链\nversion: 3\nnodes:\n  - id: n1\n    type: agent\n    agent: specialists/memory-analysis\n    instruction: x\nedges: []\n"}))
	svc.SetNlRoster(func() []string { return []string{"specialists/memory-analysis — 内存分析Agent"} })
	svc.SetRegistered(func(slug string) bool { return slug == "specialists/memory-analysis" })
	d, err := svc.NlDraft(context.Background(), "编一个链")
	if err != nil || d.OK || len(d.Issues) == 0 || !strings.Contains(d.Issues[0], "同名工作流已存在") {
		t.Fatalf("同名 slug 应前置显形: %+v err=%v", d, err)
	}
}
