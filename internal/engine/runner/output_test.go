package runner

// A3/A4 输出治理单测（spec 2026-09-14-aiops-uplift-design §3/§4）：
// 预算内逐字节一致 / 超限头尾截断+落盘 / 关闭原样 / UTF-8 边界 / 掩码装饰与报告回填。

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
	got, err := WithOutputBudget(1024, t.TempDir(), RunRequest{SessionID: "s1"}, f).InvokableRun(context.Background(), "")
	if err != nil || got != f.out {
		t.Fatalf("预算内应逐字节一致: %q err=%v", got, err)
	}
}

func TestBudgetDisabled(t *testing.T) {
	f := fakeTool{out: strings.Repeat("x", 100)}
	got, _ := WithOutputBudget(0, t.TempDir(), RunRequest{SessionID: "s1"}, f).InvokableRun(context.Background(), "")
	if got != f.out {
		t.Fatal("budget=0 应原样")
	}
}

func TestBudgetOverflowTruncatesAndSpills(t *testing.T) {
	root := t.TempDir()
	long := strings.Repeat("汉", 1000) // 3000 字节，全合法 UTF-8
	f := fakeTool{out: long}
	req := RunRequest{SessionID: "sess-budget"}
	got, err := WithOutputBudget(1000, root, req, f).InvokableRun(context.Background(), "")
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
