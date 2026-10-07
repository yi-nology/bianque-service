package scheduler

// 链断点续跑单测（批次三十八）：锚点匹配复用 / 换输入重置 / 跑完删锚点。
// 与 compact_internal_test 同一套 in-package 打法：真实 SQLite + mock LLM。

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/dispatch"
	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"
	"git.enjoye.top/enjoydream/bianque/internal/engine/runner"
	"git.enjoye.top/enjoydream/bianque/internal/llm"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

const chainResumeSlug = "workflow/custom/t-resume"

func chainResumeFixture(t *testing.T) (*Scheduler, *gorm.DB, *atomic.Int64) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("打开内存库失败: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.Session{}, &model.ChainResume{}, &model.CaseStep{}, &model.Event{}); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	reg := out.Reg
	if err != nil {
		t.Fatalf("注册表加载失败: %v", err)
	}
	var calls atomic.Int64
	m := llm.NewMockChatModel()
	m.Reply = func(string) string {
		calls.Add(1)
		return llm.MockReplyText()
	}
	ch := &agents.ChainDef{Slug: chainResumeSlug, Steps: []agents.ChainStep{
		{Agent: "specialists/memory-analysis", Instruction: "内存分析 {{input}}"},
		{Agent: "specialists/io-analysis", Instruction: "IO 分析 {{input}}"},
	}}
	// 链顶合成 def 并入注册表喂 Guard（与 run.go「可派发不可路由」同语义）。双注册表：
	// WithExtraDefs 产出的合并表丢失 assets（既有装配问题，与本批无关），Runner 仍持
	// 原表——叶子专家的提示词解析不受影响。
	guardReg, err := reg.WithExtraDefs([]*agents.AgentDef{agents.ChainTopDef(ch)})
	if err != nil {
		t.Fatalf("链顶 def 并入失败: %v", err)
	}
	s := New(Deps{DB: db, Bus: eventbus.New(), Reg: guardReg,
		Guard: dispatch.NewGuard(guardReg, 5), Runner: runner.NewRunner(reg, nil, llm.NewStaticRouter(m)),
		Chains: map[string]*agents.ChainDef{chainResumeSlug: ch}})
	return s, db, &calls
}

func TestChainResumeReuse(t *testing.T) {
	s, db, calls := chainResumeFixture(t)
	ctx := context.Background()
	_ = repo.CreateSession(ctx, db, &model.Session{SessionID: "s1", CaseID: "c1", Status: model.SessionCreated})
	ch := s.d().Chains[chainResumeSlug]

	// 锚点：节点 0 已完成（同链+同输入）
	row := &model.ChainResume{SessionID: "s1", ChainSlug: chainResumeSlug, InputSHA: chainInputHash("同一输入")}
	repo.SetChainResumeNodes(row, []repo.ChainResumeNode{{Path: "0", Ref: "specialists/memory-analysis",
		Report: `{"agent_name":"specialists/memory-analysis","domain":"内存","symptom":"x","conclusion":"上轮内存结论：RSS 峰值 92%","confidence":"high","summary":"上轮内存分析已完成","scope":"in"}`}})
	_ = repo.SaveChainResume(ctx, db, row)

	sess := &model.Session{SessionID: "s1", CaseID: "c1", Status: model.SessionRunning}
	rep, err := s.runPackChain(ctx, sess, "同一输入", "同一输入", ch, false)
	if err != nil || rep == nil {
		t.Fatalf("续跑链应成功收敛: %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("节点 0 复用后只应烧一次 LLM（节点 1）: calls=%d", calls.Load())
	}
	// 复用留痕
	// payload 列为 BLOB（json.RawMessage），LIKE 须先 CAST 成 TEXT
	var evs []model.Event
	if err := db.Where("type = ? AND CAST(payload AS TEXT) LIKE ?", eventbus.EventChainNode, "%reused%").Find(&evs).Error; err != nil || len(evs) != 1 {
		t.Fatalf("reused 节点事件应恰 1 条: %d %v", len(evs), err)
	}
	// 跑完删锚点
	if row, _ := repo.GetChainResume(ctx, db, "s1"); row != nil {
		t.Fatalf("链跑完应删锚点: %+v", row)
	}
	// 聚合报告应包含复用节点的结论（上轮发现没丢）
	if !strings.Contains(protocol.Render(rep), "RSS 峰值 92%") {
		t.Fatalf("聚合证据应含复用节点发现: %v", rep.Evidence)
	}
}

func TestChainResumeInputMismatchResets(t *testing.T) {
	s, db, calls := chainResumeFixture(t)
	ctx := context.Background()
	_ = repo.CreateSession(ctx, db, &model.Session{SessionID: "s1", CaseID: "c1", Status: model.SessionCreated})
	row := &model.ChainResume{SessionID: "s1", ChainSlug: chainResumeSlug, InputSHA: chainInputHash("旧输入")}
	repo.SetChainResumeNodes(row, []repo.ChainResumeNode{{Path: "0", Ref: "specialists/memory-analysis",
		Report: `{"agent_name":"specialists/memory-analysis","domain":"内存","symptom":"x","conclusion":"旧结论","confidence":"high","summary":"旧","scope":"in"}`}})
	_ = repo.SaveChainResume(ctx, db, row)

	sess := &model.Session{SessionID: "s1", CaseID: "c1", Status: model.SessionRunning}
	if _, err := s.runPackChain(ctx, sess, "换了的新输入", "换了的新输入", s.d().Chains[chainResumeSlug], false); err != nil {
		t.Fatalf("换输入重跑应成功: %v", err)
	}
	if calls.Load() != 2 {
		t.Fatalf("换输入后两个节点都应真跑: calls=%d", calls.Load())
	}
	if row, _ := repo.GetChainResume(ctx, db, "s1"); row != nil {
		t.Fatalf("跑完应删锚点: %+v", row)
	}
}

func TestChainResumeProgressKeptOnError(t *testing.T) {
	// 编排中途被打断（ctx 取消）：锚点行保留已完成节点，供显式续跑
	s, db, _ := chainResumeFixture(t)
	ctx := context.Background()
	_ = repo.CreateSession(ctx, db, &model.Session{SessionID: "s1", CaseID: "c1", Status: model.SessionCreated})
	sess := &model.Session{SessionID: "s1", CaseID: "c1", Status: model.SessionRunning}
	// 直接调 load+record 的进度语义：模拟节点 0 完成后进程死亡
	st := &chainRunState{chainSlug: chainResumeSlug, input: "x"}
	st.resume, st.resumeRow = s.loadChainResume(ctx, db, "s1", chainResumeSlug, "输入A")
	if len(st.resume) != 0 || st.resumeRow == nil || len(repo.ChainResumeNodes(st.resumeRow)) != 0 {
		t.Fatal("无锚点应返回空复用表+未落库的从零记行")
	}
	s.recordChainResume(sess, st, "0", "specialists/memory-analysis", &protocol.Report{AgentName: "specialists/memory-analysis", Domain: "内存",
		Symptom: "检测对象：localhost。", Conclusion: "上轮内存结论", Confidence: protocol.ConfidenceHigh,
		Summary: "上轮内存分析", Scope: "in"})
	row, err := repo.GetChainResume(ctx, db, "s1")
	if err != nil || row == nil || len(repo.ChainResumeNodes(row)) != 1 {
		t.Fatalf("节点完成应落锚点行: %v %+v", err, row)
	}
	// 换输入 → 锚点重置
	if st.resume, st.resumeRow = s.loadChainResume(ctx, db, "s1", chainResumeSlug, "输入B"); len(st.resume) != 0 {
		t.Fatal("换输入不应复用")
	}
	if row, _ := repo.GetChainResume(ctx, db, "s1"); row != nil {
		t.Fatal("换输入应删旧锚点")
	}
}
