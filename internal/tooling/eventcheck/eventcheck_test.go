package eventcheck

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 夹具用普通双引号字符串：反引号原生字符串会让本文件自身成为「载荷字面量扫描」
// 的干扰源，且计划里的拼接写法在多处闭合时极易出错。
const bad = "package sample\n\nfunc f(p *Pub) {\n\tp.Pub(\"s\", \"c\", nil, \"tool_call\", \"info\", map[string]any{\"tool\": \"x\"})\n}\n"

const good = "package sample\n\nfunc f(p *Pub) {\n\tp.PubEvent(\"s\", \"c\", nil, events.ToolCall(\"a\", 1, \"x\", \"c1\", \"{}\"))\n}\n"

func TestCheckFlagsRawPayloadLiteral(t *testing.T) {
	got := Check(map[string][]byte{"internal/x/a.go": []byte(bad)}, nil)
	if len(got) != 1 || !strings.Contains(got[0], "internal/x/a.go") {
		t.Fatalf("应判 1 处裸载荷字面量，实际 %v", got)
	}
}

func TestCheckAllowsConstructorPath(t *testing.T) {
	if got := Check(map[string][]byte{"internal/x/a.go": []byte(good)}, nil); len(got) != 0 {
		t.Fatalf("构造器路径不应被判违规：%v", got)
	}
}

func TestCheckSkipsOwnerPackage(t *testing.T) {
	got := Check(map[string][]byte{"internal/engine/events/payload.go": []byte(bad)}, nil)
	if len(got) != 0 {
		t.Fatalf("载荷归属包不在判据面：%v", got)
	}
}

func TestCheckIgnoresTestFiles(t *testing.T) {
	got := Check(map[string][]byte{"internal/x/a_test.go": []byte(bad)}, nil)
	if len(got) != 0 {
		t.Fatalf("测试文件不在判据面：%v", got)
	}
}

func TestCheckHonoursExactCount(t *testing.T) {
	files := map[string][]byte{"internal/x/a.go": []byte(bad)}
	allow := []Entry{{Path: "internal/x/a.go", Count: 1, Reason: "旁路面未收敛"}}
	if got := Check(files, allow); len(got) != 0 {
		t.Fatalf("计数相符应放行：%v", got)
	}
}

// 计数变大 = 有人新增裸载荷（必须改用构造器，或改登记并写理由）。
func TestCheckRejectsCountGrowth(t *testing.T) {
	grown := strings.Replace(bad, "\n}", "\n\tp.Publish(\"s\", \"c\", nil, \"t\", \"info\", map[string]any{})\n}", 1)
	files := map[string][]byte{"internal/x/a.go": []byte(grown)}
	allow := []Entry{{Path: "internal/x/a.go", Count: 1, Reason: "旁路面未收敛"}}
	got := Check(files, allow)
	if len(got) != 1 || !strings.Contains(got[0], "超出登记计数") {
		t.Fatalf("计数增加应红：%v", got)
	}
}

// 计数变小 = 豁免过期（改了不动登记 ⇒ 免死金牌永久化）。
func TestCheckRejectsStaleEntry(t *testing.T) {
	files := map[string][]byte{"internal/x/a.go": []byte(good)}
	allow := []Entry{{Path: "internal/x/a.go", Count: 1, Reason: "旁路面未收敛"}}
	got := Check(files, allow)
	if len(got) != 1 || !strings.Contains(got[0], "豁免已过期") {
		t.Fatalf("过期豁免应红：%v", got)
	}
}

func TestCheckRejectsEntryWithoutReason(t *testing.T) {
	files := map[string][]byte{"internal/x/a.go": []byte(bad)}
	allow := []Entry{{Path: "internal/x/a.go", Count: 1}}
	got := Check(files, allow)
	if len(got) != 1 || !strings.Contains(got[0], "缺少理由") {
		t.Fatalf("无理由豁免应红：%v", got)
	}
}

func TestCheckRejectsMissingFile(t *testing.T) {
	allow := []Entry{{Path: "internal/gone.go", Count: 1, Reason: "x"}}
	got := Check(map[string][]byte{"internal/x/a.go": []byte(good)}, allow)
	if len(got) != 1 || !strings.Contains(got[0], "不存在") {
		t.Fatalf("登记文件不存在应红：%v", got)
	}
}

func TestParseAllowlist(t *testing.T) {
	text := "# 事件载荷豁免（路径<TAB>计数<TAB>理由）\ninternal/a.go\t2\t旁路面\n"
	got, err := ParseAllowlist(text)
	if err != nil {
		t.Fatalf("解析：%v", err)
	}
	if len(got) != 1 || got[0].Path != "internal/a.go" || got[0].Count != 2 || got[0].Reason != "旁路面" {
		t.Fatalf("解析结果不符：%+v", got)
	}
}

func TestParseAllowlistRejectsBadCount(t *testing.T) {
	if _, err := ParseAllowlist("internal/a.go\tzero\t理由\n"); err == nil {
		t.Fatal("非法计数应报错")
	}
}

// 判据面必须识别「换写法」：map[string]interface{} 与 eventbus.Event{Payload: ...}
// 是同一件事的另外两种形态，漏一种就等于留了一条绕过路。
func TestCheckFlagsAlternateForms(t *testing.T) {
	alt := "package sample\n\nfunc f(p *Pub) {\n" +
		"\tp.Pub(\"s\", \"c\", nil, \"t\", \"info\", map[string]interface{}{\"x\": 1})\n" +
		"\t_ = eventbus.Event{Type: \"t\", Payload: map[string]any{\"y\": 2}}\n}\n"
	got := Check(map[string][]byte{"internal/x/a.go": []byte(alt)}, nil)
	if len(got) != 2 {
		t.Fatalf("应判 2 处（两种形态各一），实际 %d: %v", len(got), got)
	}
}

// 语法坏文件不该让整轮判据崩掉（坏文件由 build 门禁负责）。
func TestCheckToleratesBrokenSyntax(t *testing.T) {
	if got := Check(map[string][]byte{"internal/x/a.go": []byte("package x\nfunc (")}, nil); len(got) != 0 {
		t.Fatalf("语法坏文件应跳过：%v", got)
	}
}

func TestListSortsByPath(t *testing.T) {
	files := map[string][]byte{
		"internal/b/b.go": []byte(bad),
		"internal/a/a.go": []byte(bad),
	}
	got := List(files)
	if len(got) != 2 || got[0].Path != "internal/a/a.go" || got[0].Count != 1 {
		t.Fatalf("List 结果不符：%+v", got)
	}
}

// Main 是全链路（收集 → 解析登记 → 判定 → 退出码）。四个结局各钉一条。
func TestMainEndToEnd(t *testing.T) {
	dir := t.TempDir()
	mustWrite := func(rel, body string) {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	allowPath := filepath.Join(dir, "allow.txt")
	mustWrite("internal/x/a.go", bad)

	// ① 未登记 ⇒ 非零
	mustWrite("allow.txt", "# empty\n")
	if code := Main([]string{"-root", dir, "-allowlist", allowPath}); code == 0 {
		t.Fatal("未登记裸载荷应非零退出")
	}

	// ② --list 出清单（供人补登记）
	if code := Main([]string{"-root", dir, "-allowlist", allowPath, "-list"}); code != 0 {
		t.Fatalf("--list 退出码 = %d", code)
	}

	// ③ 登记相符 ⇒ 零
	mustWrite("allow.txt", "internal/x/a.go\t1\t旁路面未收敛\n")
	if code := Main([]string{"-root", dir, "-allowlist", allowPath}); code != 0 {
		t.Fatal("计数相符应零退出")
	}

	// ④ 登记文件缺失 ⇒ 非零（不能静默当成「没有豁免」而放行）
	if code := Main([]string{"-root", dir, "-allowlist", filepath.Join(dir, "absent.txt")}); code == 0 {
		t.Fatal("登记文件缺失应非零退出")
	}
}
