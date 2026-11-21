package eventgen

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/engine/events"
)

// 生成物必须与 Go 词汇表逐字一致：改了 kinds.go 忘跑 make event-gen ⇒ 这里红。
// （与 ts-gen 同款形态：漂移检查挂在 go test 上，不另设 Makefile 检查目标。）
func TestGeneratedFileUpToDate(t *testing.T) {
	want := Render(events.All())
	got, err := os.ReadFile("../../../../bianque-frontend/src/types/eventkinds.ts")
	if err != nil {
		if os.IsNotExist(err) {
			t.Skip("前端兄弟仓不在位——eventkinds.ts 契约面由 bianque-frontend 仓承接")
		}
		t.Fatalf("读生成物失败（先跑 make event-gen）: %v", err)
	}
	if string(got) != want {
		t.Fatalf("bianque-frontend/src/types/eventkinds.ts 与 Go 词汇表不一致：跑 make event-gen")
	}
}

func TestRenderShape(t *testing.T) {
	out := Render([]string{"b_kind", "a_kind"})
	for _, want := range []string{
		"export const EVENT_KINDS = [",
		"  'b_kind',",
		"  'a_kind',",
		"] as const;",
		"export type EventKind = (typeof EVENT_KINDS)[number];",
		"DO NOT EDIT",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("渲染结果缺少 %q：\n%s", want, out)
		}
	}
	// 顺序按传入顺序（= kinds.go 登记顺序），不得排序：排序会让 diff 与登记行错位。
	if strings.Index(out, "'b_kind'") > strings.Index(out, "'a_kind'") {
		t.Fatal("渲染对输入排序了——应按登记顺序原样输出")
	}
}

// 单引号字符串里的引号/反斜杠必须转义：kinds.go 现由 TestAllShapeIsSnakeCase 限死
// snake_case，但 Render 是导出函数，不能只靠调用方的自律。
func TestRenderEscapesQuotes(t *testing.T) {
	out := Render([]string{"a'b", "c\\d"})
	for _, want := range []string{"'a\\'b',", "'c\\\\d',"} {
		if !strings.Contains(out, want) {
			t.Fatalf("渲染结果缺少转义形态 %q：\n%s", want, out)
		}
	}
}

func TestRenderRejectsEmpty(t *testing.T) {
	if got := Render(nil); got != "" {
		t.Fatalf("空词表应返回空串（调用方据此报错），实际渲染了 %d 字节", len(got))
	}
}

// Main 的结局各钉一条：落盘、--check 一致、--check 漂移、--check 文件缺失。
func TestMainWriteAndCheck(t *testing.T) {
	out := filepath.Join(t.TempDir(), "eventkinds.ts")

	if code := Main([]string{"--out", out}); code != 0 {
		t.Fatalf("生成退出码 = %d，期望 0", code)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("生成后读不到文件: %v", err)
	}
	if string(got) != Render(events.All()) {
		t.Fatal("落盘内容与 Render 不一致")
	}

	if code := Main([]string{"--out", out, "--check"}); code != 0 {
		t.Fatalf("一致时 --check 退出码 = %d，期望 0", code)
	}

	if err := os.WriteFile(out, []byte("// tampered\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code := Main([]string{"--out", out, "--check"}); code == 0 {
		t.Fatal("漂移时 --check 退出码 = 0（假门禁）")
	}

	missing := filepath.Join(t.TempDir(), "absent.ts")
	if code := Main([]string{"--out", missing, "--check"}); code == 0 {
		t.Fatal("文件缺失时 --check 退出码 = 0（假门禁）")
	}
}
