package mention

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	rag "github.com/oagentkit/rag"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func fixture(t *testing.T) (*Svc, string) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Attachment{}, &model.Requirement{}, &model.Session{},
		&model.ChainTemplate{}, &model.Automation{}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	return New(db, nil, nil, dir), dir
}

// TestRenderBlockNoMarker zero markers = empty block (skip concat).
func TestRenderBlockNoMarker(t *testing.T) {
	svc, _ := fixture(t)
	if got := svc.RenderBlock(context.Background(), "s1", "普通输入"); got != "" {
		t.Fatalf("want empty, got %q", got)
	}
}

// TestRenderBlockNilFacesPlaceholder nil faces = deterministic placeholders (fail-open).
func TestRenderBlockNilFacesPlaceholder(t *testing.T) {
	svc, _ := fixture(t)
	got := svc.RenderBlock(context.Background(), "s1", "看 [@skill:x] 和 [@knowledge:y]")
	if !strings.Contains(got, "技能库未装配") || !strings.Contains(got, "知识检索面未装配") {
		t.Fatalf("placeholders expected, got %q", got)
	}
	if !strings.HasPrefix(got, "【用户引用资源】") {
		t.Fatalf("block header expected, got %q", got)
	}
}

// TestRenderBlockFileSessionScope file refs: session-bound text inlined (capped),
// foreign/absent fileID = placeholder (existence not leaked), binary = placeholder.
func TestRenderBlockFileSessionScope(t *testing.T) {
	svc, dir := fixture(t)
	ctx := context.Background()
	// bound text attachment
	body := "nginx worker_connections 1024"
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	row := &model.Attachment{FileID: "fid-ok", SessionID: "s1", Creator: "alice",
		Filename: "nginx.conf", MimeType: "text/plain", Kind: "text",
		Size: int64(len(body)), Path: "a.txt"}
	if err := svc.db.Create(row).Error; err != nil {
		t.Fatal(err)
	}
	got := svc.RenderBlock(ctx, "s1", "查 [@file:fid-ok]")
	if !strings.Contains(got, body) || !strings.Contains(got, "nginx.conf") {
		t.Fatalf("bound text expected, got %q", got)
	}
	// foreign session = refusal placeholder (no content leak)
	got = svc.RenderBlock(ctx, "s2", "查 [@file:fid-ok]")
	if strings.Contains(got, body) {
		t.Fatalf("foreign session must not leak content: %q", got)
	}
	// binary kind
	if err := svc.db.Model(&model.Attachment{}).Where("file_id = ?", "fid-ok").
		Update("kind", "image").Error; err != nil {
		t.Fatal(err)
	}
	got = svc.RenderBlock(ctx, "s1", "查 [@file:fid-ok]")
	if !strings.Contains(got, "二进制内容不内联") {
		t.Fatalf("binary placeholder expected, got %q", got)
	}
}

// TestRenderBlockDedup duplicate markers render once.
func TestRenderBlockDedup(t *testing.T) {
	svc, dir := fixture(t)
	if err := os.WriteFile(filepath.Join(dir, "b.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := svc.db.Create(&model.Attachment{FileID: "fid-d", SessionID: "s1",
		Filename: "b.txt", Kind: "text", Path: "b.txt"}).Error; err != nil {
		t.Fatal(err)
	}
	got := svc.RenderBlock(context.Background(), "s1", "[@file:fid-d] again [@file:fid-d]")
	if strings.Count(got, "附件 b.txt 全文") != 1 {
		t.Fatalf("dedup expected, got %q", got)
	}
}

// TestKnowledgeRetrieveWired rag wired = chunks joined.
func TestKnowledgeRetrieveWired(t *testing.T) {
	db, _ := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	_ = db
	svc := New(nil, nil, fakeKB{}, "")
	got, _ := svc.Resolve(context.Background(), "s1", mkRef("knowledge", "io 高"))
	if !strings.Contains(got, "[1] chunk-one") || !strings.Contains(got, "[2] chunk-two") {
		t.Fatalf("chunks expected, got %q", got)
	}
}

type fakeKB struct{ rag.KnowledgeService }

func (f fakeKB) Retrieve(_ context.Context, _ string, _ int, _ rag.Filter) ([]rag.Chunk, error) {
	return []rag.Chunk{{Content: "chunk-one"}, {Content: "chunk-two"}}, nil
}

func mkRef(typ, name string) MentionRef {
	return MentionRef{Type: typ, Name: name}
}

// TestRenderBlockFileTruncated 超预算文本附件 = rune 对齐截断 + 尾注（TruncBytes
// 收编后的分支判据：字节预算不变、多字节字符不切碎、预算外字节不外泄）。
func TestRenderBlockFileTruncated(t *testing.T) {
	svc, dir := fixture(t)
	head := strings.Repeat("汉", InjectMaxBytes/3) // 全多字节：预算边界恰在字符中间
	sentinel := "SENTINEL_BEYOND_BUDGET_尾"
	body := head + sentinel
	if err := os.WriteFile(filepath.Join(dir, "big.txt"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	row := &model.Attachment{FileID: "fid-big", SessionID: "s1", Creator: "alice",
		Filename: "big.txt", MimeType: "text/plain", Kind: "text",
		Size: int64(len(body)), Path: "big.txt"}
	if err := svc.db.Create(row).Error; err != nil {
		t.Fatal(err)
	}
	got := svc.RenderBlock(context.Background(), "s1", "查 [@file:fid-big]")
	if !strings.Contains(got, "…（已截断，完整文件可通过平台下载）") {
		t.Fatalf("truncation notice expected, got %q", got[:min(len(got), 120)])
	}
	if strings.Contains(got, "SENTINEL_BEYOND_BUDGET") {
		t.Fatalf("bytes beyond budget must not leak into the block")
	}
}

// TestRenderBlockRequirementAndRun @需求/@运行（LoopForge @引用对齐）：同创建者/同团队可见，
// 他团队一律占位不泄露内容；无效编号/缺失当前会话 fail-closed。
func TestRenderBlockRequirementAndRun(t *testing.T) {
	svc, _ := fixture(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(svc.db.Create(&model.Session{SessionID: "s1", CaseID: "c1", Creator: "alice", TeamID: "t1", Title: "当前会话", Status: model.SessionRunning}).Error)
	must(svc.db.Create(&model.Session{SessionID: "s2", CaseID: "c2", Creator: "bob", TeamID: "t1", Title: "磁盘满排查", Status: model.SessionSucceeded, Host: "web-01", FinalReport: "## 结论\n磁盘已满，建议清理日志。"}).Error)
	must(svc.db.Create(&model.Session{SessionID: "s3", CaseID: "c3", Creator: "carol", TeamID: "t2", Title: "外部会话", Status: model.SessionSucceeded, FinalReport: "机密终报"}).Error)
	reqTeam := &model.Requirement{Title: "支付网关升级", Status: model.ReqStatusInProgress, Priority: model.ReqPriorityHigh, Owner: "bob", Creator: "bob", TeamID: "t1", ChainSlug: "disk-full"}
	reqPrivate := &model.Requirement{Title: "外部需求", Status: model.ReqStatusOpen, Priority: model.ReqPriorityLow, Creator: "carol", TeamID: "t2"}
	must(svc.db.Create(reqTeam).Error)
	must(svc.db.Create(reqPrivate).Error)
	must(svc.db.Model(&model.Session{}).Where("session_id = ?", "s2").Update("requirement_id", fmt.Sprintf("%d", reqTeam.ID)).Error)

	got := svc.RenderBlock(ctx, "s1", fmt.Sprintf("参考 [@requirement:%d] 与 [@run:s2]", reqTeam.ID))
	for _, want := range []string{"支付网关升级", "负责人 bob", "绑定工作流 disk-full", "关联会话 1 个", "磁盘满排查", "主机 web-01", "终报摘要", "磁盘已满"} {
		if !strings.Contains(got, want) {
			t.Fatalf("want %q in block, got %q", want, got)
		}
	}

	got = svc.RenderBlock(ctx, "s1", fmt.Sprintf("[@requirement:%d] [@run:s3]", reqPrivate.ID))
	if strings.Contains(got, "外部需求") || strings.Contains(got, "外部会话") || strings.Contains(got, "机密终报") {
		t.Fatalf("foreign resources leaked: %q", got)
	}
	if strings.Count(got, "未找到或不可见") != 2 {
		t.Fatalf("foreign placeholders expected twice, got %q", got)
	}

	if got := svc.RenderBlock(ctx, "s1", "[@requirement:abc]"); !strings.Contains(got, "编号无效") {
		t.Fatalf("invalid number placeholder expected, got %q", got)
	}
	if got := svc.RenderBlock(ctx, "missing-session", fmt.Sprintf("[@requirement:%d]", reqTeam.ID)); strings.Contains(got, "支付网关升级") {
		t.Fatalf("missing current session must fail closed: %q", got)
	}
}

// TestParseMentionsRequirementRun 新类型解析：requirement/run/chain/automation/host/cluster 进词表。
func TestParseMentionsRequirementRun(t *testing.T) {
	refs := ParseMentions("看 [@requirement:7] [@run:sess-1225-abcd] [@chain:disk-full] [@automation:auto-1] [@host:node-1] [@cluster:prod]")
	if len(refs) != 6 {
		t.Fatalf("want 6 refs, got %+v", refs)
	}
	want := []MentionRef{
		{Type: "requirement", Name: "7"},
		{Type: "run", Name: "sess-1225-abcd"},
		{Type: "chain", Name: "disk-full"},
		{Type: "automation", Name: "auto-1"},
		{Type: "host", Name: "node-1"},
		{Type: "cluster", Name: "prod"},
	}
	for i, w := range want {
		if refs[i] != w {
			t.Fatalf("ref[%d] want %+v got %+v", i, w, refs[i])
		}
	}
}

// TestRenderBlockChainAutomationTargets 工作流/定时任务/主机/集群引用解析 + 团队隔离 +
// 当前目标 vs 外部引用标注。
func TestRenderBlockChainAutomationTargets(t *testing.T) {
	svc, _ := fixture(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(svc.db.Create(&model.Session{SessionID: "s1", CaseID: "c1", Creator: "alice", TeamID: "t1",
		Host: "node-1", Cluster: "prod-cluster", Title: "当前会话", Status: model.SessionRunning}).Error)
	must(svc.db.Create(&model.ChainTemplate{ID: "chain-1", Slug: "disk-full", Name: "磁盘满排查",
		Description: "容量巡检与清理建议", Enabled: true, TeamID: "t1", CreatedBy: "bob"}).Error)
	must(svc.db.Create(&model.ChainTemplate{ID: "chain-2", Slug: "foreign-chain", Name: "外部链",
		TeamID: "t2", CreatedBy: "carol"}).Error)
	runAt := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	must(svc.db.Create(&model.Automation{ID: "auto-1", Title: "每夜巡检", TriggerType: "cron",
		CronExpr: "0 2 * * *", Entry: "patrol", Host: "node-1", Input: "检查磁盘并汇报",
		Status: "active", TeamID: "t1", CreatedBy: "bob"}).Error)
	must(svc.db.Create(&model.Automation{ID: "auto-2", Title: "一次性任务", TriggerType: "run_at",
		RunAt: &runAt, TeamID: "t2", CreatedBy: "carol"}).Error)

	got := svc.RenderBlock(ctx, "s1", "用 [@chain:disk-full] 和 [@automation:auto-1] 看 [@host:node-1] [@cluster:prod-cluster]")
	for _, want := range []string{"磁盘满排查", "容量巡检与清理建议", "每夜巡检", "0 2 * * *", "入口 patrol", "检查磁盘并汇报", "当前会话目标主机", "当前会话目标集群"} {
		if !strings.Contains(got, want) {
			t.Fatalf("want %q in block, got %q", want, got)
		}
	}

	got = svc.RenderBlock(ctx, "s1", "[@chain:foreign-chain] [@automation:auto-2] 看 [@host:other] [@cluster:other-cluster]")
	if strings.Contains(got, "外部链") || strings.Contains(got, "一次性任务") {
		t.Fatalf("foreign chain/automation leaked: %q", got)
	}
	if strings.Count(got, "未找到或不可见") != 2 {
		t.Fatalf("foreign placeholders expected twice, got %q", got)
	}
	if !strings.Contains(got, "引用目标，非当前会话诊断目标") || !strings.Contains(got, "主机 other") || !strings.Contains(got, "集群 other-cluster") {
		t.Fatalf("external target annotation expected, got %q", got)
	}
	if got := svc.RenderBlock(ctx, "missing-session", "[@chain:disk-full]"); strings.Contains(got, "磁盘满排查") {
		t.Fatalf("missing current session must fail closed: %q", got)
	}
}
