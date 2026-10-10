package scheduler

// 批D（批次二百八十七）请求压力计单测：usage 锚定/启发式双基线取大、窗口关闭零值、
// 高水位预折叠闸（锚定 ≥85% 触发、无锚不误折）。

import (
	"context"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/llm"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// insertUsageEvent 落一条 llm_usage 事件（锚定基线数据源，payload 键与 PublishUsage 同构）。
func insertUsageEvent(t *testing.T, s *Scheduler, sessionID string, promptTokens int) {
	t.Helper()
	row := &model.Event{SessionID: sessionID, CaseID: "c1", Type: eventbus.EventLLMUsage, Level: "info",
		Payload: repo.MustPayload(map[string]any{"prompt_tokens": promptTokens, "model": "m"})}
	if err := repo.InsertEvent(context.Background(), s.d().DB, row); err != nil {
		t.Fatal(err)
	}
}

func TestRequestPressureAnchorVsHeuristic(t *testing.T) {
	db := compactTestDB(t)
	s := New(Deps{DB: db, Bus: eventbus.New()}) // ContextWindowTokens=0 → 缺省 128000
	ctx := context.Background()

	// 锚定主导：真值 100000 > 启发式（900 字符×2/3=600）。
	insertUsageEvent(t, s, "s1", 100000)
	p := s.requestPressure(ctx, db, "s1", 900)
	if p.Tokens != 100000 || p.Baseline != "usage" || p.Window != DefaultContextWindowTokens {
		t.Fatalf("锚定应主导: %+v", p)
	}
	if p.Pct < 0.78 || p.Pct > 0.79 {
		t.Fatalf("窗口占比应 ≈0.78: %v", p.Pct)
	}

	// 启发式主导：本轮表面 300000 字符（×2/3=200000）> 锚定 100000。
	p = s.requestPressure(ctx, db, "s1", 300000)
	if p.Tokens != 200000 || p.Baseline != "estimated" {
		t.Fatalf("启发式应主导: %+v", p)
	}

	// 无锚会话：纯启发式。
	p = s.requestPressure(ctx, db, "s2", 3000)
	if p.Tokens != 2000 || p.Baseline != "estimated" {
		t.Fatalf("无锚应纯启发式: %+v", p)
	}
}

func TestRequestPressureDisabled(t *testing.T) {
	db := compactTestDB(t)
	s := New(Deps{DB: db, Bus: eventbus.New(), ContextWindowTokens: -1})
	insertUsageEvent(t, s, "s1", 100000)
	if p := s.requestPressure(context.Background(), db, "s1", 999999); p.Window != 0 || p.Tokens != 0 {
		t.Fatalf("窗口负值应整体关闭: %+v", p)
	}
	if s.measurePressure(db, "s1", map[string]int{"query": 999999}).Window != 0 {
		t.Fatal("measurePressure 关闭态应零值")
	}
}

// 高水位预折叠闸：压缩面材料未过自身阈值（threshold 巨大）但 usage 锚定 ≥85% 窗口
// → 折叠照常触发（mock 摘要写入）；无锚定则不误折。
func TestPressureHotTriggersFold(t *testing.T) {
	db := compactTestDB(t)
	s := foldTestSched(t, db, llm.NewMockChatModel(), 1<<20) // 阈值巨大：只有高水位闸能触发
	ctx := context.Background()

	// 材料量过 pressureFoldFloor（600 CJK 字符 ≈ 400 估算 token > 200）。
	sess := &model.Session{SessionID: "s1", CaseID: "c1", FinalReport: longCJKReport("结论A", 30)}

	// 无锚定：不折（存量行为——阈值未过）。
	s.foldHistoryOnOverwrite(db, sess)
	row, _ := repo.GetSessionCompact(ctx, db, "s1")
	if row == nil || row.Summary != "" {
		t.Fatalf("无锚定不应触发折叠: %+v", row)
	}

	// 锚定 120000/128000 ≈ 0.94 ≥ 0.85：预折叠触发。
	insertUsageEvent(t, s, "s1", 120000)
	s.foldHistoryOnOverwrite(db, &model.Session{SessionID: "s1", CaseID: "c1", FinalReport: longCJKReport("结论B", 30)})
	row, _ = repo.GetSessionCompact(ctx, db, "s1")
	if row == nil || !strings.Contains(row.Summary, "压缩摘要") {
		t.Fatalf("高水位应触发预折叠: %+v", row)
	}
}

// 材料低于下限：窗口再热也不空折（防「压缩面空但窗口热」的空转 LLM 调用）。
func TestPressureHotRespectsMaterialFloor(t *testing.T) {
	db := compactTestDB(t)
	s := foldTestSched(t, db, llm.NewMockChatModel(), 1<<20)
	insertUsageEvent(t, s, "s1", 127000) // ≈0.99 窗口，极热
	// 材料一行短结论（估算 token 远低于 pressureFoldFloor=200）。
	s.foldHistoryOnOverwrite(db, &model.Session{SessionID: "s1", CaseID: "c1", FinalReport: "## 结论\n磁盘满。"})
	row, _ := repo.GetSessionCompact(context.Background(), db, "s1")
	if row != nil && row.Summary != "" {
		t.Fatalf("材料低于下限不应空折: %+v", row)
	}
}
