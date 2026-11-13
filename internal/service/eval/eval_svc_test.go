package eval

// 评测在线化单测（批次九十七，G5）：TSV 导入（含表头/容错/golden 路由回填）→ 运行
// 顺序回放（mock 会话经 SessionSvc 真治理链）→ 路由判分/成本快照/取消语义。

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/yi-nology/agent-harness/eventbus"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/service/session"
)

func newEvalSvc(t *testing.T) (*EvalSvc, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.Session{}, &model.SessionInput{}, &model.SessionTarget{},
		&model.Event{}, &model.CaseStep{}, &model.EvalSet{}, &model.EvalRun{}, &model.EvalCaseResult{}); err != nil {
		t.Fatal(err)
	}
	sessions := session.NewSessionSvc(db, scheduler.New(contract.Deps{DB: db, Bus: eventbus.New()}), nil)
	return NewEvalSvc(db, sessions), db
}

const evalTSV = "id\tentry\thost\tinput\thint\n" +
	"cpu-load\tincident\tlocalhost\t负载持续 3.0 排查\tos-basics 负载判定\n" +
	"concept-x\tquery\t\t容量怎么估算\t概念类\n"

func TestImportSetTSV(t *testing.T) {
	svc, db := newEvalSvc(t)
	set, err := svc.ImportSetTSV(context.Background(), "golden-子集", evalTSV, "boss", "")
	if err != nil {
		t.Fatal(err)
	}
	if set.CaseCount != 2 {
		t.Fatalf("应 2 案例得 %d", set.CaseCount)
	}
	cases, err := svc.GetSetCases(context.Background(), set.ID)
	if err != nil || len(cases) != 2 {
		t.Fatalf("取案例失败: %v", err)
	}
	// golden id 回填期望路由
	if c := cases[0]; c.ID != "cpu-load" || len(c.ExpectRoutes) == 0 {
		t.Fatalf("golden 期望路由未回填: %+v", c)
	}
	// 非 golden id 无回填
	if c := cases[1]; len(c.ExpectRoutes) != 0 {
		t.Fatalf("非 golden id 不应回填: %+v", c)
	}
	// 第 6 列 expect_routes 显式声明（分号分隔，中英分号都收；缺列=金标准回填——批次一百六十八）
	tsv6 := "id\tentry\thost\tinput\thint\texpect_routes\n" +
		"case-a\tquery\t\t磁盘满了怎么查\t\t specialists/disk-analysis； workflow/system-patrol \n" +
		"case-b\tincident\tlocalhost\tOOM 排查\n"
	set6, err := svc.ImportSetTSV(context.Background(), "六列子集", tsv6, "boss", "")
	if err != nil {
		t.Fatal(err)
	}
	cases6, err := svc.GetSetCases(context.Background(), set6.ID)
	if err != nil || len(cases6) != 2 {
		t.Fatalf("六列导入失败: %v", err)
	}
	if c := cases6[0]; len(c.ExpectRoutes) != 2 || c.ExpectRoutes[0] != "specialists/disk-analysis" || c.ExpectRoutes[1] != "workflow/system-patrol" {
		t.Fatalf("六列显式期望路由未解析: %+v", c)
	}
	if c := cases6[1]; len(c.ExpectRoutes) != 0 {
		t.Fatalf("缺第 6 列应回填金标准或为空，不该报错: %+v", c)
	}
	// 重名拒
	if _, err := svc.ImportSetTSV(context.Background(), "golden-子集", evalTSV, "boss", ""); err == nil {
		t.Fatal("重名应拒")
	}
	// 空集拒
	if _, err := svc.ImportSetTSV(context.Background(), "empty", "id\tentry\thost\tinput\thint\n", "boss", ""); err == nil {
		t.Fatal("空集应拒")
	}
	_ = db
}

func TestEvalRunLifecycle(t *testing.T) {
	svc, db := newEvalSvc(t)
	// 测试缝：无调度器的 service 夹具里即时收敛（生产留 nil 走轮询路径）
	svc.SetWaitTerminal(func(ctx context.Context, db *gorm.DB, sessionID string) (*model.Session, error) {
		return &model.Session{SessionID: sessionID, Status: model.SessionSucceeded,
			PromptTokens: 100, CompletionTokens: 50, LLMCalls: 2}, nil
	})
	_ = db
	ctx := context.Background()
	set, err := svc.ImportSetJSON(ctx, "smoke", json.RawMessage(
		`[{"id":"case-a","entry":"query","input":"MCP 形态探针"},{"id":"case-b","entry":"query","input":"第二条探针","expect_routes":["specialists/ghost"]}]`), "boss", "")
	if err != nil {
		t.Fatalf("JSON 导入失败: %v", err)
	}
	run, err := svc.StartRun(ctx, set.ID, "单测跑", "boss")
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != model.EvalRunRunning || run.Total != 2 {
		t.Fatalf("running 行形态错: %+v", run)
	}
	// 轮询至终态（mock 会话秒级）
	deadline := time.Now().Add(60 * time.Second)
	var got *model.EvalRun
	var cases []model.EvalCaseResult
	for time.Now().Before(deadline) {
		got, cases, err = svc.GetRun(ctx, run.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != model.EvalRunRunning {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if got == nil || got.Status != model.EvalRunSucceeded || got.Done != 2 {
		t.Fatalf("终态错: %+v", got)
	}
	if len(cases) != 2 {
		t.Fatalf("结果行应 2 条得 %d", len(cases))
	}
	for _, c := range cases {
		if c.SessionID == "" || c.Status != model.SessionSucceeded {
			t.Fatalf("案例结果形态错: %+v", c)
		}
		if c.PromptTokens != 100 {
			t.Fatalf("成本快照缺失: %+v", c)
		}
	}
	// 路由判分：case-a 无期望=不命中；case-b 期望 ghost=必不命中（判分不炸）
	if cases[0].RouteHit || cases[1].RouteHit {
		t.Fatalf("无 ghost 专家时不应命中: %+v %+v", cases[0], cases[1])
	}
	// 串行单飞：运行终态后再跑可重启；重复 StartRun 冲突语义只在 running 态成立
	run2, err := svc.StartRun(ctx, set.ID, "第二轮", "boss")
	if err != nil {
		t.Fatalf("终态后应可再跑: %v", err)
	}
	deadline = time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		got2, _, err := svc.GetRun(ctx, run2.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got2.Status != model.EvalRunRunning {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	// 取消终态运行 → 冲突
	if err := svc.Cancel(ctx, run.ID); err == nil {
		t.Fatal("终态运行取消应冲突")
	}
	// 不存在集/运行 404
	if _, err := svc.StartRun(ctx, 99999, "", "boss"); err == nil {
		t.Fatal("不存在集应 404")
	}
	if _, _, err := svc.GetRun(ctx, 99999); err == nil {
		t.Fatal("不存在运行应 404")
	}
}
