package main

// Milvus 增量重索引台账（批次三百三十五）：sha256 对账跳过未变文件（零 embedding
// 调用）、新增/变更重建、磁盘删除定点清向量行、截断闸保留既索引、失败件不入台账
// （下轮重建）。假 indexer 挂 milvusIndexer 缝——不触真 Milvus/embedding。
import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/ekit/observability/logx"
)

// fakeIndexer 记录三写面调用；failOnce/failAlways 按文件注错。
type fakeIndexer struct {
	mu          sync.Mutex
	indexed     []string
	deleted     []string
	flushes     int
	failOnce    map[string]bool   // 首次 IndexQuiet 报 rate limit，重试成功
	failOnceErr map[string]string // 首次 IndexQuiet 报自定义错误文本，重试成功
	failAlways  map[string]bool   // 恒失败（非瞬态错误，不重试）
}

func (f *fakeIndexer) IndexQuiet(_ context.Context, file, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failAlways[file] {
		return context.DeadlineExceeded
	}
	if msg, ok := f.failOnceErr[file]; ok {
		delete(f.failOnceErr, file)
		return errors.New(msg)
	}
	if f.failOnce[file] {
		delete(f.failOnce, file)
		return errors.New("milvus: rate limit exceeded")
	}
	f.indexed = append(f.indexed, file)
	return nil
}

func (f *fakeIndexer) DeleteFile(_ context.Context, file string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deleted = append(f.deleted, file)
	return nil
}

func (f *fakeIndexer) Flush(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.flushes++
	return nil
}

func (f *fakeIndexer) calls() (indexed, deleted []string, flushes int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.indexed...), append([]string(nil), f.deleted...), f.flushes
}

func writeKbDoc(t *testing.T, dir, rel, body string) {
	t.Helper()
	full := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func sortedEq(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	g := append([]string(nil), got...)
	w := append([]string(nil), want...)
	for i := range g { // 小集合插入排序，免引 sort 噪音
		for j := i + 1; j < len(g); j++ {
			if g[j] < g[i] {
				g[i], g[j] = g[j], g[i]
			}
			if w[j] < w[i] {
				w[i], w[j] = w[j], w[i]
			}
		}
		if g[i] != w[i] {
			return false
		}
	}
	return true
}

// TestRescanMilvusIncremental 首轮全建+次轮全跳+变更/新增/删除三面增量对账。
func TestRescanMilvusIncremental(t *testing.T) {
	dir := t.TempDir()
	log := logx.NewSlogLogger("bianque-test")
	writeKbDoc(t, dir, "a.md", "# A\n内容甲\n")
	writeKbDoc(t, dir, "sub/b.md", "# B\n内容乙\n")
	st := loadKbIndexState(filepath.Join(dir, kbIndexStateName))

	f1 := &fakeIndexer{}
	rescanMilvusIndex(f1, dir, 500, st, log)
	if got, _, fl := f1.calls(); !sortedEq(got, []string{"a.md", "sub/b.md"}) || fl != 1 {
		t.Fatalf("首轮应全量索引 2 件+flush 1 次，得 %v flush=%d", got, fl)
	}
	// 台账落盘：重载后仍命中（跨重启语义）。
	st2 := loadKbIndexState(filepath.Join(dir, kbIndexStateName))
	f2 := &fakeIndexer{}
	rescanMilvusIndex(f2, dir, 500, st2, log)
	if got, _, fl := f2.calls(); len(got) != 0 || fl != 0 {
		t.Fatalf("次轮应零索引零 flush（台账全命中），得 %v flush=%d", got, fl)
	}

	// 变更+新增：只嵌这两件。
	writeKbDoc(t, dir, "a.md", "# A\n内容甲改\n")
	writeKbDoc(t, dir, "c.md", "# C\n内容丙\n")
	f3 := &fakeIndexer{}
	rescanMilvusIndex(f3, dir, 500, st2, log)
	if got, _, _ := f3.calls(); !sortedEq(got, []string{"a.md", "c.md"}) {
		t.Fatalf("第三轮应只索引变更+新增 2 件，得 %v", got)
	}

	// 删除：磁盘消失的文件定点清向量行+台账除名。
	if err := os.Remove(filepath.Join(dir, "c.md")); err != nil {
		t.Fatal(err)
	}
	f4 := &fakeIndexer{}
	rescanMilvusIndex(f4, dir, 500, st2, log)
	if _, del, _ := f4.calls(); !sortedEq(del, []string{"c.md"}) {
		t.Fatalf("第四轮应只清理已删 c.md，得 %v", del)
	}
	st3 := loadKbIndexState(filepath.Join(dir, kbIndexStateName))
	if st3.get("c.md") != "" {
		t.Fatal("已删文件的台账项应被除名")
	}
	if st3.get("a.md") == "" || st3.get("sub/b.md") == "" {
		t.Fatal("在盘文件台账项不应丢失")
	}
}

// TestRescanMilvusFailureSemantics 瞬态错（限流/拒连）重试成功入台账；恒失败不入
// 台账（下轮重建）且 flush 照常（成功件持久化不被失败件拖累）。
func TestRescanMilvusFailureSemantics(t *testing.T) {
	dir := t.TempDir()
	log := logx.NewSlogLogger("bianque-test")
	writeKbDoc(t, dir, "ok.md", "# ok\n")
	writeKbDoc(t, dir, "flaky.md", "# flaky\n")
	writeKbDoc(t, dir, "refused.md", "# refused\n")
	writeKbDoc(t, dir, "bad.md", "# bad\n")
	st := loadKbIndexState(filepath.Join(dir, kbIndexStateName))

	f := &fakeIndexer{
		failOnce: map[string]bool{"flaky.md": true},
		failOnceErr: map[string]string{
			// 215 实弹形态：TEI panic 重启窗内 connection refused（批335）。
			"refused.md": `milvus: embedding 失败: Post "http://tei/v1/embeddings": dial tcp 127.0.0.1:18990: connect: connection refused`,
		},
		failAlways: map[string]bool{"bad.md": true},
	}
	rescanMilvusIndex(f, dir, 500, st, log)
	if got, _, fl := f.calls(); !sortedEq(got, []string{"ok.md", "flaky.md", "refused.md"}) || fl != 1 {
		t.Fatalf("ok+flaky+refused（重试后）应入索引，bad 恒败不入；得 %v flush=%d", got, fl)
	}
	// 失败件不入台账：下轮重扫仍尝试（幂等重建语义）。
	f2 := &fakeIndexer{}
	rescanMilvusIndex(f2, dir, 500, st, log)
	if got, _, _ := f2.calls(); !sortedEq(got, []string{"bad.md"}) {
		t.Fatalf("次轮应只重试 bad.md，得 %v", got)
	}
}

// TestRescanMilvusTruncation 截断闸：超限按 mtime 取最近 N 个；被截断文件不索引
// 也不误删（既无台账又不在收录窗=本轮不触碰）。
func TestRescanMilvusTruncation(t *testing.T) {
	dir := t.TempDir()
	log := logx.NewSlogLogger("bianque-test")
	writeKbDoc(t, dir, "old.md", "# old\n")
	// mtime 拉开：new.md 明确晚于 old.md。
	old := filepath.Join(dir, "old.md")
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}
	writeKbDoc(t, dir, "new.md", "# new\n")
	st := loadKbIndexState(filepath.Join(dir, kbIndexStateName))

	f := &fakeIndexer{}
	rescanMilvusIndex(f, dir, 1, st, log)
	if got, del, _ := f.calls(); !sortedEq(got, []string{"new.md"}) || len(del) != 0 {
		t.Fatalf("maxFiles=1 应只索引最近的 new.md 且零删除，得 indexed=%v deleted=%v", got, del)
	}
}

// TestKbIndexStateCorrupt 台账损坏=空台账安全侧（全量重建，不崩不删）。
func TestKbIndexStateCorrupt(t *testing.T) {
	dir := t.TempDir()
	log := logx.NewSlogLogger("bianque-test")
	writeKbDoc(t, dir, "a.md", "# A\n")
	statePath := filepath.Join(dir, kbIndexStateName)
	if err := os.WriteFile(statePath, []byte("{corrupt!!"), 0o644); err != nil {
		t.Fatal(err)
	}
	st := loadKbIndexState(statePath)
	if st.get("a.md") != "" {
		t.Fatal("损坏台账应视同空台账")
	}
	f := &fakeIndexer{}
	rescanMilvusIndex(f, dir, 500, st, log)
	if got, del, _ := f.calls(); !sortedEq(got, []string{"a.md"}) || len(del) != 0 {
		t.Fatalf("空台账应全量重建且零删除，得 indexed=%v deleted=%v", got, del)
	}
	// 重建后台账恢复可读。
	if st2 := loadKbIndexState(statePath); st2.get("a.md") == "" {
		t.Fatal("重扫后台账应含 a.md")
	}
}
