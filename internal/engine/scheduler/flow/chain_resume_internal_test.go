package flow

// 链断点续跑单测（批次三十八）：锚点匹配复用 / 换输入重置 / 跑完删锚点。
// 与 compact_internal_test 同一套 in-package 打法：真实 SQLite + mock LLM。

import (
	"context"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/dispatch"
	"git.enjoye.top/enjoydream/bianque/internal/engine/runner"
	"git.enjoye.top/enjoydream/bianque/internal/llm"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/yi-nology/goagent-kernel/eventbus"
	"github.com/yi-nology/goagent-kernel/protocol"
)

const chainResumeSlug = "workflow/custom/t-resume"

func chainResumeFixture(t *testing.T) (*Engine, *gorm.DB, *atomic.Int64) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("打开内存库失败: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	// EngineSnapshot：wf 快照 mysql 模式（chain.wf_store=mysql）落 bq_engine_snapshot
	//（迁移 M1 深水区复用批714 的 kernel StoreCAS GORM 实现）。
	if err := db.AutoMigrate(&model.Session{}, &model.FinalizeOutbox{}, &model.ChainResume{}, &model.CaseStep{}, &model.Event{}, &model.EngineSnapshot{}); err != nil {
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
	// 图模型链（v3）：v2 树执行面已退役（spec 2026-10-22 §5.9），依赖它的判据
	// 一并迁到图模型——**续跑锚点从层级 path 变成 node_id**（稳定，不随插删节点漂）。
	ch := &agents.ChainDef{Slug: chainResumeSlug, Graph: &agents.GraphDef{
		Version: agents.GraphVersion,
		Nodes: []agents.GraphNode{
			{ID: "n1", Type: agents.GraphNodeAgent, Agent: "specialists/memory-analysis", Instruction: "内存分析 {{sys.input}}"},
			{ID: "n2", Type: agents.GraphNodeAgent, Agent: "specialists/io-analysis", Instruction: "IO 分析 {{sys.input}}"},
		},
		Edges: []agents.GraphEdge{{From: "n1", To: "n2"}},
	}}
	// 链顶合成 def 并入注册表喂 Guard（与 run.go「可派发不可路由」同语义）。双注册表：
	// 合并表与 Runner 原表并存——叶子专家的提示词解析不受影响。
	guardReg, skipped := reg.WithExtraDefsLenient([]*agents.AgentDef{agents.ChainTopDef(ch)})
	if len(skipped) > 0 {
		t.Fatalf("链顶 def 并入被跳过: %v", skipped)
	}
	s := newFakeCore(&contract.Deps{DB: db, Bus: eventbus.New(), Reg: guardReg,
		Guard: dispatch.NewGuard(guardReg, 5), Runner: runner.NewRunner(reg, nil, llm.NewStaticRouter(m)),
		Chains: map[string]*agents.ChainDef{chainResumeSlug: ch}})
	return s, db, &calls
}

func TestChainResumeReuse(t *testing.T) {
	s, db, calls := chainResumeFixture(t)
	ctx := context.Background()
	_ = repo.CreateSession(ctx, db, &model.Session{SessionID: "s1", CaseID: "c1", Status: model.SessionCreated})
	ch := s.c.Deps().Chains[chainResumeSlug]

	// 锚点：节点 0 已完成（同链+同输入）
	row := &model.ChainResume{SessionID: "s1", ChainSlug: chainResumeSlug, InputSHA: chainInputHash("同一输入")}
	repo.SetChainResumeNodes(row, []repo.ChainResumeNode{{Path: "n1", Ref: "specialists/memory-analysis",
		Report: `{"agent_name":"specialists/memory-analysis","domain":"内存","symptom":"x","conclusion":"上轮内存结论：RSS 峰值 92%","confidence":"high","summary":"上轮内存分析已完成","scope":"in"}`}})
	_ = repo.SaveChainResume(ctx, db, row)

	sess := &model.Session{SessionID: "s1", CaseID: "c1", Status: model.SessionRunning}
	rep, err := s.RunPackChain(ctx, sess, "同一输入", "同一输入", ch, false)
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
	repo.SetChainResumeNodes(row, []repo.ChainResumeNode{{Path: "n1", Ref: "specialists/memory-analysis",
		Report: `{"agent_name":"specialists/memory-analysis","domain":"内存","symptom":"x","conclusion":"旧结论","confidence":"high","summary":"旧","scope":"in"}`}})
	_ = repo.SaveChainResume(ctx, db, row)

	sess := &model.Session{SessionID: "s1", CaseID: "c1", Status: model.SessionRunning}
	if _, err := s.RunPackChain(ctx, sess, "换了的新输入", "换了的新输入", s.c.Deps().Chains[chainResumeSlug], false); err != nil {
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
	st := &contract.ChainRunState{ChainSlug: chainResumeSlug, Input: "x"}
	st.Resume, st.ResumeRow = s.loadChainResume(ctx, db, "s1", chainResumeSlug, "输入A", liveGraphNodeIDs(s.c.Deps().Chains[chainResumeSlug].Graph))
	if len(st.Resume) != 0 || st.ResumeRow == nil || len(repo.ChainResumeNodes(st.ResumeRow)) != 0 {
		t.Fatal("无锚点应返回空复用表+未落库的从零记行")
	}
	s.recordChainResume(sess, st, "n1", "specialists/memory-analysis", &protocol.Report{AgentName: "specialists/memory-analysis", Domain: "内存",
		Symptom: "检测对象：localhost。", Conclusion: "上轮内存结论", Confidence: protocol.ConfidenceHigh,
		Summary: "上轮内存分析", Scope: "in"})
	row, err := repo.GetChainResume(ctx, db, "s1")
	if err != nil || row == nil || len(repo.ChainResumeNodes(row)) != 1 {
		t.Fatalf("节点完成应落锚点行: %v %+v", err, row)
	}
	// 换输入 → 锚点重置
	if st.Resume, st.ResumeRow = s.loadChainResume(ctx, db, "s1", chainResumeSlug, "输入B", liveGraphNodeIDs(s.c.Deps().Chains[chainResumeSlug].Graph)); len(st.Resume) != 0 {
		t.Fatal("换输入不应复用")
	}
	if row, _ := repo.GetChainResume(ctx, db, "s1"); row != nil {
		t.Fatal("换输入应删旧锚点")
	}
}

func TestChainResumePrunesStalePaths(t *testing.T) {
	// 链定义被编辑（节点增删）既不改 chainSlug 也不改输入哈希，走不到整体重置分支——
	// 锚点里已不在链图内的 path 必须被裁掉，否则随编辑次数单调膨胀。
	s, db, _ := chainResumeFixture(t)
	ctx := context.Background()
	_ = repo.CreateSession(ctx, db, &model.Session{SessionID: "s1", CaseID: "c1", Status: model.SessionCreated})
	// 夹具链 2 个节点 → 活锚点仅 "n1" 与 "n2"（node_id 口径）
	row := &model.ChainResume{SessionID: "s1", ChainSlug: chainResumeSlug, InputSHA: chainInputHash("同一输入")}
	repo.SetChainResumeNodes(row, []repo.ChainResumeNode{
		{Path: "n1", Ref: "specialists/memory-analysis", Report: `{"agent_name":"a","domain":"d","symptom":"x","conclusion":"活条目","confidence":"high","summary":"活","scope":"in"}`},
		{Path: "gone", Ref: "specialists/deleted-node", Report: `{"agent_name":"b","domain":"d","symptom":"x","conclusion":"陈旧条目","confidence":"high","summary":"旧","scope":"in"}`},
		{Path: "old-branch", Ref: "specialists/deleted-branch", Report: `{"agent_name":"c","domain":"d","symptom":"x","conclusion":"陈旧分支条目","confidence":"high","summary":"旧","scope":"in"}`},
	})
	_ = repo.SaveChainResume(ctx, db, row)

	resume, got := s.loadChainResume(ctx, db, "s1", chainResumeSlug, "同一输入", liveGraphNodeIDs(s.c.Deps().Chains[chainResumeSlug].Graph))
	if len(resume) != 1 {
		t.Fatalf("复用表应只留链图内的活条目 1 条，实得 %d: %+v", len(resume), resume)
	}
	if n, ok := resume["n1"]; !ok || n.Ref != "specialists/memory-analysis" {
		t.Fatalf("活条目 path=n1 应保留（node_id 口径）: %+v", resume)
	}
	if _, ok := resume["7"]; ok {
		t.Fatal("已删节点的陈旧条目不应进复用表")
	}
	if _, ok := resume["3/branch/1/0"]; ok {
		t.Fatal("已删并行分支的陈旧条目不应进复用表")
	}
	// 落库行同步裁剪（recordChainResume 按行增量覆写，不裁就会一直带着陈旧条目落库）
	nodes := repo.ChainResumeNodes(got)
	if len(nodes) != 1 || nodes[0].Path != "n1" {
		t.Fatalf("锚点行应只留活条目 1 条: %+v", nodes)
	}
}

// 读失败 ≠ 无锚点：真读错误时必须返回 nil 行（禁用本轮记录），否则末尾 upsert 会用
// 空行覆盖用户已有的续跑进度——存量锚点静默丢失。
func TestChainResumeReadFailureKeepsAnchor(t *testing.T) {
	s, db, _ := chainResumeFixture(t)
	ctx := context.Background()
	_ = repo.CreateSession(ctx, db, &model.Session{SessionID: "s1", CaseID: "c1", Status: model.SessionCreated})
	row := &model.ChainResume{SessionID: "s1", ChainSlug: chainResumeSlug, InputSHA: chainInputHash("同一输入")}
	repo.SetChainResumeNodes(row, []repo.ChainResumeNode{{Path: "n1", Ref: "specialists/memory-analysis",
		Report: `{"agent_name":"a","domain":"d","symptom":"x","conclusion":"存量进度","confidence":"high","summary":"存","scope":"in"}`}})
	_ = repo.SaveChainResume(ctx, db, row)

	// 造真读失败：锚点表不存在（firstOrNil 对「无记录」返 (nil,nil)、对真错误返 (nil,err)）
	if err := db.Migrator().DropTable(&model.ChainResume{}); err != nil {
		t.Fatalf("删表造故障失败: %v", err)
	}
	resume, got := s.loadChainResume(ctx, db, "s1", chainResumeSlug, "同一输入", liveGraphNodeIDs(s.c.Deps().Chains[chainResumeSlug].Graph))
	if len(resume) != 0 {
		t.Fatalf("读失败不应给出可复用条目: %+v", resume)
	}
	if got != nil {
		t.Fatalf("读失败必须返回 nil 行（recordChainResume 见 nil 即不落库），实得 %+v", got)
	}
	// recordChainResume 在 nil 行下必须直接返回，不产生任何写入
	sess := &model.Session{SessionID: "s1", CaseID: "c1", Status: model.SessionRunning}
	st := &contract.ChainRunState{ChainSlug: chainResumeSlug, Input: "x", ResumeRow: got, Resume: resume}
	s.recordChainResume(sess, st, "0", "specialists/memory-analysis", &protocol.Report{Summary: "不该落库"})
}
