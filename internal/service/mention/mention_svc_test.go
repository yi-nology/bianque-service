package mention

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
	if err := db.AutoMigrate(&model.Attachment{}); err != nil {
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
