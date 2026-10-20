package scheduler

// 批C（批次二百八十六）压缩面扩容+请求存档单测：
//   - 折叠触发时【本轮工具关键发现】槽确实进入压缩环节 prompt（captureModel 捕获实证）；
//   - requestSnapshotSink：开关门控（关=nil 零开销）、落库字段、写侧会话保留修剪。
//
// 「roundToolFindings 确定性精选」的簇内单测已随 compact 簇下沉（该方法无跨簇调用者，
// 不进窄接口——见 compact/round_findings_internal_test.go）。

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	einomodel "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/dispatch"
	"git.enjoye.top/enjoydream/bianque/internal/engine/runner"
	"git.enjoye.top/enjoydream/bianque/internal/llm"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/yi-nology/agent-harness/eventbus"
)

// captureModel 委托 mock 并捕获最后一次用户侧 prompt（折叠环节输入实证用）。
type captureModel struct {
	inner  einomodel.BaseChatModel
	prompt atomic.Value // string
}

func (m *captureModel) capture(input []*schema.Message) {
	for _, msg := range input {
		if msg.Role == schema.User && msg.Content != "" {
			m.prompt.Store(msg.Content)
		}
	}
}

func (m *captureModel) Generate(ctx context.Context, input []*schema.Message,
	opts ...einomodel.Option) (*schema.Message, error) {
	m.capture(input)
	return m.inner.Generate(ctx, input, opts...)
}

func (m *captureModel) Stream(ctx context.Context, input []*schema.Message,
	opts ...einomodel.Option) (*schema.StreamReader[*schema.Message], error) {
	m.capture(input)
	return m.inner.Stream(ctx, input, opts...)
}

// insertTestEvent 按序落一条事件（id 自增=时序锚点语义与生产一致）。
func insertTestEvent(t *testing.T, db *gorm.DB, sessionID, typ, payload string) {
	t.Helper()
	row := &model.Event{SessionID: sessionID, CaseID: "c1", Type: typ, Level: "info",
		Payload: repo.MustPayload(map[string]any{})}
	if payload != "" {
		row.Payload = []byte(payload)
	}
	if err := repo.InsertEvent(context.Background(), db, row); err != nil {
		t.Fatal(err)
	}
}

// 折叠触发时【本轮工具关键发现】槽进入压缩环节 prompt（低阈值必触发；captureModel 实证）。
func TestFoldPromptCarriesToolFindings(t *testing.T) {
	db := compactTestDB(t)
	cap := &captureModel{inner: llm.NewMockChatModel()}
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	if err != nil {
		t.Fatalf("注册表加载失败: %v", err)
	}
	reg := out.Reg
	s := New(Deps{DB: db, Bus: eventbus.New(), Reg: reg,
		Guard: dispatch.NewGuard(reg, 5), Runner: runner.NewRunner(reg, nil, llm.NewStaticRouter(cap)),
		CompactThresholdTokens: 10})

	insertTestEvent(t, db, "s1", eventbus.EventTurnStarted, "")
	insertTestEvent(t, db, "s1", eventbus.EventToolResult, `{"tool":"get_logs","result":"fatal: disk read error on /dev/sda"}`)

	s.Compactor().FoldHistoryOnOverwrite(db, &model.Session{SessionID: "s1", CaseID: "c1", FinalReport: longCJKReport("结论A", 30)})

	prompt, _ := cap.prompt.Load().(string)
	if prompt == "" {
		t.Fatal("压缩环节未发起（prompt 未捕获）")
	}
	if !strings.Contains(prompt, "【本轮工具关键发现】") {
		t.Fatalf("折叠 prompt 应含工具发现槽: %q", prompt)
	}
	if !strings.Contains(prompt, "get_logs=") || !strings.Contains(prompt, "disk read error") {
		t.Fatalf("折叠 prompt 应含精选片段: %q", prompt)
	}
	row, _ := repo.GetSessionCompact(context.Background(), db, "s1")
	if row == nil || !strings.Contains(row.Summary, "压缩摘要") {
		t.Fatalf("mock 摘要应照常写入（发现槽不破坏折叠）: %+v", row)
	}
}

func TestRequestSnapshotSinkGateAndPrune(t *testing.T) {
	db := compactTestDB(t)
	if err := db.AutoMigrate(&model.RequestSnapshot{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	sess := &model.Session{SessionID: "s1", CaseID: "c1"}

	// 开关门控：缺省关=nil（runner 侧判 nil 不回调，零开销）。
	off := New(Deps{DB: db, Bus: eventbus.New()})
	if off.flow().requestSnapshotSink(sess, 1, "a") != nil {
		t.Fatal("RequestSnapshot 关闭时 sink 应为 nil")
	}

	s := New(Deps{DB: db, Bus: eventbus.New(), RequestSnapshot: true})
	sink := s.flow().requestSnapshotSink(sess, 7, "specialists/memory-analysis")
	sink("SYSTEM 全文", "QUERY 全文")
	rows, err := repo.ListRequestSnapshots(ctx, db, "s1", 0)
	if err != nil || len(rows) != 1 {
		t.Fatalf("应落 1 份存档: n=%d err=%v", len(rows), err)
	}
	if rows[0].Agent != "specialists/memory-analysis" || rows[0].StepID != 7 ||
		rows[0].System != "SYSTEM 全文" || rows[0].Query != "QUERY 全文" ||
		rows[0].Chars != len([]rune("SYSTEM 全文"))+len([]rune("QUERY 全文")) {
		t.Fatalf("存档字段不符: %+v", rows[0])
	}

	// 写侧会话保留修剪：超量写后钳在 repo 侧保留上限（16 份）。
	for i := 0; i < 25; i++ {
		sink("S", "Q")
	}
	rows, _ = repo.ListRequestSnapshots(ctx, db, "s1", 0)
	if len(rows) != 16 {
		t.Fatalf("存档应修剪保留 16 份，得 %d", len(rows))
	}
}
