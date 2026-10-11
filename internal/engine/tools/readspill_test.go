// read_spill 测试（批次二百八十五，对标 deepseek-harness spill seam 检索闭环）：
// 会话内分页取回 / 跨会话与路径穿越拒绝 / 无会话归属拒绝 / limit 钳制 / eof 语义。
package tools

import (
	"context"
	"encoding/json"
	"git.enjoye.top/enjoydream/bianque/internal/spill"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cloudwego/eino/components/tool"
)

// spillFixture 造 spillRoot/<session>/x-spill.txt 存档，返回工具与根目录。
func spillFixture(t *testing.T, sessionID, content string) (tool.InvokableTool, string) {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, sessionID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "x-spill.txt"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	tt, err := NewReadSpill(root)
	if err != nil {
		t.Fatal(err)
	}
	return tt, root
}

// runSpill 调用工具并解析 JSON 回包（失败也走 JSON 文本回包是本工具纪律）。
func runSpill(t *testing.T, tt tool.InvokableTool, ctx context.Context, argsJSON string) map[string]any {
	t.Helper()
	out, err := tt.InvokableRun(ctx, argsJSON)
	if err != nil {
		t.Fatalf("InvokableRun 不应返回 error（失败走 JSON 回包）: %v", err)
	}
	var got map[string]any
	if uerr := json.Unmarshal([]byte(out), &got); uerr != nil {
		t.Fatalf("回包非 JSON: %q (%v)", out, uerr)
	}
	return got
}

func TestReadSpillPagedRetrieval(t *testing.T) {
	content := strings.Repeat("甲", 30) + strings.Repeat("乙", 30) // 各 90 字节
	tt, _ := spillFixture(t, "sess-rs", content)
	ctx := mkMetaCtx("sess-rs")

	got := runSpill(t, tt, ctx, `{"name":"x-spill.txt","offset":0,"limit":90}`)
	if got["ok"] != true || got["total"] != float64(len(content)) {
		t.Fatalf("首页元数据不符: %v", got)
	}
	if s, _ := got["content"].(string); !strings.HasPrefix(s, "甲") || strings.Contains(s, "乙") {
		t.Fatalf("首页内容错: %q", s)
	}
	if got["eof"] != false || got["next_offset"] != float64(90) {
		t.Fatalf("续页指引不符: %v", got)
	}

	got = runSpill(t, tt, ctx, `{"name":"x-spill.txt","offset":90,"limit":90}`)
	if got["eof"] != true {
		t.Fatalf("尾页应 eof: %v", got)
	}
	if s, _ := got["content"].(string); !strings.HasPrefix(s, "乙") {
		t.Fatalf("尾页内容错: %q", s)
	}
}

func TestReadSpillGuards(t *testing.T) {
	tt, root := spillFixture(t, "sess-rs", "payload")
	ctx := mkMetaCtx("sess-rs")

	cases := []struct {
		name, args, want string
	}{
		{"路径穿越（上级目录）", `{"name":"../sess-other/y.txt"}`, "定位符非法"},
		{"绝对路径", `{"name":"` + filepath.Join(root, "sess-rs", "x-spill.txt") + `"}`, "定位符非法"},
		{"空定位符", `{"name":""}`, "定位符非法"},
		{"不存在存档", `{"name":"nope-spill.txt"}`, "存档不存在"},
	}
	for _, c := range cases {
		got := runSpill(t, tt, ctx, c.args)
		if got["ok"] != false {
			t.Fatalf("%s 应拒绝: %v", c.name, got)
		}
		if errStr, _ := got["error"].(string); !strings.Contains(errStr, c.want) {
			t.Fatalf("%s 错误文案不符（want %q）: %v", c.name, c.want, got)
		}
	}

	// 无会话归属：拒绝执行（不可归属=不可隔离）。
	got := runSpill(t, tt, context.Background(), `{"name":"x-spill.txt"}`)
	if got["ok"] != false || !strings.Contains(got["error"].(string), "无法归属会话") {
		t.Fatalf("无会话归属应拒绝: %v", got)
	}

	// 跨会话：sess-other 的 ctx 读不到 sess-rs 的存档（目录隔离）。
	got = runSpill(t, tt, mkMetaCtx("sess-other"), `{"name":"x-spill.txt"}`)
	if got["ok"] != false || !strings.Contains(got["error"].(string), "存档不存在") {
		t.Fatalf("跨会话应查无存档: %v", got)
	}
}

func TestReadSpillLimitClamp(t *testing.T) {
	tt, _ := spillFixture(t, "sess-rs", strings.Repeat("a", 40000))
	ctx := mkMetaCtx("sess-rs")

	got := runSpill(t, tt, ctx, `{"name":"x-spill.txt","limit":999999}`)
	if got["bytes"] != float64(spill.MaxLimit) {
		t.Fatalf("limit 应钳在 %d，得 %v", spill.MaxLimit, got["bytes"])
	}
	got = runSpill(t, tt, ctx, `{"name":"x-spill.txt"}`)
	if got["bytes"] != float64(spill.DefaultLimit) {
		t.Fatalf("缺省 limit 应为 %d，得 %v", spill.DefaultLimit, got["bytes"])
	}
}

// spillRoot 未装配（空）：如实回包不假成功。
func TestReadSpillNoRoot(t *testing.T) {
	tt, err := NewReadSpill("")
	if err != nil {
		t.Fatal(err)
	}
	got := runSpill(t, tt, mkMetaCtx("sess-x"), `{"name":"a-spill.txt"}`)
	if got["ok"] != false || !strings.Contains(got["error"].(string), "spill 面未装配") {
		t.Fatalf("空根目录应如实拒绝: %v", got)
	}
}
