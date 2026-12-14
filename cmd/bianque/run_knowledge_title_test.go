// 标题召回兜底单测：标题行不进 rag.Local 打分（rag v0.13.x），本包装
// 用标题/小标题词面补回真实正文；作用域闸与点名过滤必须保持既有语义。
package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cloudwego/eino/components/tool"
	rag "github.com/oagentkit/rag"
)

type fakeKB struct {
	chunks []rag.Chunk
	err    error
	calls  int
	topK   int
	filter rag.Filter
}

func (f *fakeKB) Retrieve(_ context.Context, _ string, topK int, filter rag.Filter) ([]rag.Chunk, error) {
	f.calls++
	f.topK = topK
	f.filter = filter
	return f.chunks, f.err
}

func (f *fakeKB) AsTool() tool.BaseTool { return nil }

func writeDoc(t *testing.T, dir, rel, body string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestTitleRecallRescuesTitleOnlyMatch(t *testing.T) {
	dir := t.TempDir()
	writeDoc(t, dir, "cases/0901-oom.md", "# 案例 0901-oom：内存 OOM 排查\n\n内存不足时先看 dmesg 与 OOM killer 记录。\n")
	w := newTitleRecallKB(&fakeKB{}, dir, nil)
	chunks, err := w.Retrieve(context.Background(), "OOM 排查", 5, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(chunks) != 1 {
		t.Fatalf("want 1 rescued chunk, got %d", len(chunks))
	}
	if chunks[0].Metadata["file"] != "cases/0901-oom.md" {
		t.Fatalf("file=%q", chunks[0].Metadata["file"])
	}
	if !strings.Contains(chunks[0].Content, "内存不足") {
		t.Fatalf("content=%q", chunks[0].Content)
	}
	if !strings.HasPrefix(chunks[0].ID, "title-recall:") {
		t.Fatalf("id=%q", chunks[0].ID)
	}
}

func TestTitleRecallSkipsAlreadyCoveredFile(t *testing.T) {
	dir := t.TempDir()
	writeDoc(t, dir, "cases/0901-oom.md", "# 案例 0901-oom：内存 OOM 排查\n\n内存不足时先看 dmesg。\n")
	base := []rag.Chunk{{ID: "base#0", Content: "正文", Metadata: map[string]string{"file": "cases/0901-oom.md", "heading": "案例 0901-oom：内存 OOM 排查"}}}
	w := newTitleRecallKB(&fakeKB{chunks: base}, dir, nil)
	chunks, err := w.Retrieve(context.Background(), "OOM 排查", 5, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(chunks) != 1 || chunks[0].ID != "base#0" {
		t.Fatalf("want base only, got %+v", chunks)
	}
}

func TestTitleRecallScopeGate(t *testing.T) {
	dir := t.TempDir()
	writeDoc(t, dir, "teams/blue/0901-oom.md", "# 案例 0901-oom：内存 OOM 排查\n\n内存不足时先看 dmesg。\n")
	w := newTitleRecallKB(&fakeKB{}, dir, func(_ context.Context, rel string) bool {
		return !strings.HasPrefix(rel, "teams/blue/")
	})
	chunks, err := w.Retrieve(context.Background(), "OOM 排查", 5, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(chunks) != 0 {
		t.Fatalf("scope gate leaked: %+v", chunks)
	}
}

func TestTitleRecallRespectsPointFilter(t *testing.T) {
	dir := t.TempDir()
	writeDoc(t, dir, "cases/0901-oom.md", "# 案例 0901-oom：内存 OOM 排查\n\n内存不足时先看 dmesg。\n")
	f := &fakeKB{}
	w := newTitleRecallKB(f, dir, nil)
	chunks, err := w.Retrieve(context.Background(), "OOM 排查", 5, rag.Filter{"file": "cases/0901-oom.md"})
	if err != nil {
		t.Fatal(err)
	}
	if len(chunks) != 0 {
		t.Fatalf("point filter should not rescue, got %+v", chunks)
	}
	if f.filter["file"] != "cases/0901-oom.md" {
		t.Fatalf("filter not forwarded: %+v", f.filter)
	}
}

func TestTitleRecallPicksMatchingSection(t *testing.T) {
	dir := t.TempDir()
	writeDoc(t, dir, "host.md", "# 主机排查手册\n\n总览。\n\n## 磁盘\n\n磁盘满时看 df -h。\n\n## 内存\n\n内存不足时看 OOM killer 记录。\n")
	w := newTitleRecallKB(&fakeKB{}, dir, nil)
	chunks, err := w.Retrieve(context.Background(), "内存", 5, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(chunks) != 1 {
		t.Fatalf("want 1 chunk, got %d", len(chunks))
	}
	if !strings.Contains(chunks[0].Content, "OOM killer") || strings.Contains(chunks[0].Content, "df -h") {
		t.Fatalf("wrong section: %q", chunks[0].Content)
	}
	if chunks[0].Metadata["heading"] != "内存" {
		t.Fatalf("heading=%q", chunks[0].Metadata["heading"])
	}
}

func TestTitleRecallNoFalsePositive(t *testing.T) {
	dir := t.TempDir()
	writeDoc(t, dir, "nginx.md", "# nginx 502 排查\n\n检查 upstream 与 error.log。\n")
	w := newTitleRecallKB(&fakeKB{}, dir, nil)
	chunks, err := w.Retrieve(context.Background(), "redis 慢查询", 5, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(chunks) != 0 {
		t.Fatalf("unexpected rescue: %+v", chunks)
	}
}

func TestTitleRecallAsTool(t *testing.T) {
	dir := t.TempDir()
	writeDoc(t, dir, "a.md", "# A\n\n正文。\n")
	w := newTitleRecallKB(&fakeKB{}, dir, nil)
	if tl := w.AsTool(); tl == nil {
		t.Fatal("AsTool nil")
	}
}

func TestHeadingLevel(t *testing.T) {
	cases := map[string]int{"# a": 1, "## b": 2, "### c": 3, "#### d": 0, "#a": 0, "text": 0}
	for line, want := range cases {
		if got := headingLevel(line); got != want {
			t.Errorf("headingLevel(%q)=%d want %d", line, got, want)
		}
	}
}
