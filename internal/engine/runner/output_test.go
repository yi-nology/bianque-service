package runner

// A3/A4 输出治理单测（spec 2026-09-14-aiops-uplift-design §3/§4）：
// 预算内逐字节一致 / 超限头尾截断+落盘 / 关闭原样 / UTF-8 边界 / 掩码装饰与报告回填。

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"git.enjoye.top/enjoydream/agentkit/logredact"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"
)

type fakeTool struct{ out string }

func (f fakeTool) Info(_ context.Context) (*schema.ToolInfo, error) { return nil, nil }
func (f fakeTool) InvokableRun(_ context.Context, _ string, _ ...tool.Option) (string, error) {
	return f.out, nil
}

func TestBudgetWithinPassThrough(t *testing.T) {
	f := fakeTool{out: "hello 巡检"}
	got, err := WithOutputBudget(1024, t.TempDir(), 0, RunRequest{SessionID: "s1"}, false, f).InvokableRun(context.Background(), "")
	if err != nil || got != f.out {
		t.Fatalf("预算内应逐字节一致: %q err=%v", got, err)
	}
}

func TestBudgetDisabled(t *testing.T) {
	f := fakeTool{out: strings.Repeat("x", 100)}
	got, _ := WithOutputBudget(0, t.TempDir(), 0, RunRequest{SessionID: "s1"}, false, f).InvokableRun(context.Background(), "")
	if got != f.out {
		t.Fatal("budget=0 应原样")
	}
}

func TestBudgetOverflowTruncatesAndSpills(t *testing.T) {
	root := t.TempDir()
	long := strings.Repeat("汉", 1000) // 3000 字节，全合法 UTF-8
	f := fakeTool{out: long}
	req := RunRequest{SessionID: "sess-budget"}
	got, err := WithOutputBudget(1000, root, 0, req, false, f).InvokableRun(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) >= len(long) {
		t.Fatalf("超限应截断: len=%d", len(got))
	}
	if !utf8.ValidString(got) {
		t.Fatal("截断后须仍为合法 UTF-8")
	}
	if !strings.Contains(got, "全文已落盘") {
		t.Fatalf("截断文应带落盘路径提示: %q", got[len(got)-200:])
	}
	matches, _ := filepath.Glob(filepath.Join(root, "sess-budget", "*-spill.txt"))
	if len(matches) != 1 {
		t.Fatalf("应落盘 1 份全文，得 %v", matches)
	}
	raw, _ := os.ReadFile(matches[0])
	if string(raw) != long {
		t.Fatal("落盘应为原始全文")
	}
}

// retrievable=true（agent 被授予 read_spill）：截断提示带 spill 定位符+取回指引，
// 且不泄漏服务器本地路径（模型面只见文件名定位符，批次二百八十五）。
func TestBudgetRetrievableNoteCarriesLocator(t *testing.T) {
	root := t.TempDir()
	f := fakeTool{out: strings.Repeat("y", 3000)}
	got, err := WithOutputBudget(1000, root, 0, RunRequest{SessionID: "sess-spill"}, true, f).InvokableRun(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "read_spill") || !strings.Contains(got, "spill:") {
		t.Fatalf("retrievable 提示应引导 read_spill 取回: %q", got)
	}
	if strings.Contains(got, root) {
		t.Fatalf("retrievable 提示不应泄漏服务器本地路径: %q", got)
	}
	matches, _ := filepath.Glob(filepath.Join(root, "sess-spill", "*-spill.txt"))
	if len(matches) != 1 {
		t.Fatalf("应落盘 1 份全文，得 %v", matches)
	}
	if !strings.Contains(got, filepath.Base(matches[0])) {
		t.Fatalf("提示中的定位符应与落盘文件名一致: %q vs %v", got, matches)
	}
}

// 存档数护栏：单会话目录超过 spillKeepNewest 份时删最旧（长会话不无界增长）。
func TestBudgetSpillPruneGuard(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "sess-prune")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	// 预置 spillKeepNewest 份旧存档（mtime 递增，最旧=第 0 份）。
	for i := 0; i < spillKeepNewest; i++ {
		p := filepath.Join(dir, fmt.Sprintf("%02d-spill.txt", i))
		if err := os.WriteFile(p, []byte("old"), 0o600); err != nil {
			t.Fatal(err)
		}
		mt := time.Now().Add(time.Duration(i) * time.Minute)
		if err := os.Chtimes(p, mt, mt); err != nil {
			t.Fatal(err)
		}
	}
	f := fakeTool{out: strings.Repeat("z", 3000)}
	if _, err := WithOutputBudget(1000, root, 0, RunRequest{SessionID: "sess-prune"}, false, f).InvokableRun(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	ents, _ := os.ReadDir(dir)
	if len(ents) != spillKeepNewest {
		t.Fatalf("存档数应被钳在 %d，得 %d", spillKeepNewest, len(ents))
	}
	if _, err := os.Stat(filepath.Join(dir, "00-spill.txt")); !os.IsNotExist(err) {
		t.Fatal("最旧存档应被清理")
	}
}

func TestRedactMaskAndRestore(t *testing.T) {
	m := logredact.NewMasker()
	m.AddSecret("web-1")
	f := fakeTool{out: "web-1(10.1.1.7) down"}
	masked, _ := WithRedactMask(m, f).InvokableRun(context.Background(), "")
	if strings.Contains(masked, "web-1") || strings.Contains(masked, "10.1.1.7") {
		t.Fatalf("掩码泄漏: %q", masked)
	}
	rep := &protocol.Report{Summary: "主机 «T1»（«T2»）宕机", Conclusion: "检查 «T1»"}
	got := restoredReport(rep, m)
	if got.Summary != "主机 web-1（10.1.1.7）宕机" || got.Conclusion != "检查 web-1" {
		t.Fatalf("报告回填错: %+v", got)
	}
}

func TestRestoredReportNoopWithoutMasker(t *testing.T) {
	rep := &protocol.Report{Summary: "«T1» 原样"}
	if got := restoredReport(rep, nil); got.Summary != rep.Summary {
		t.Fatal("nil masker 应原样")
	}
}
