package result

import (
	"strings"
	"testing"
)

func TestOKGolden(t *testing.T) {
	got := OK(map[string]any{"exit_code": 0})
	want := `{"success":true,"data":{"exit_code":0}}`
	if got != want {
		t.Fatalf("got %s want %s", got, want)
	}
}

func TestErrGolden(t *testing.T) {
	got := Err(CodeBlacklisted, "命令被安全策略禁止: rm -rf /", "该命令不可执行，请使用替代方案")
	want := `{"success":false,"error":{"code":"BLACKLISTED","message":"命令被安全策略禁止: rm -rf /","suggestion":"该命令不可执行，请使用替代方案"}}`
	if got != want {
		t.Fatalf("got %s want %s", got, want)
	}
}

func TestErrEmptySuggestionKept(t *testing.T) {
	got := Err(CodeInvalidParams, "x", "")
	if !strings.Contains(got, `"suggestion":""`) { // Python 恒输出该键
		t.Fatalf("suggestion key dropped: %s", got)
	}
}

func TestConfirmationRequiredGolden(t *testing.T) {
	got := ConfirmationRequired("abcd", "high", "执行命令: kill 1")
	want := `{"success":false,"data":{"status":"confirmation_required","token":"abcd","risk":"high","description":"执行命令: kill 1"}}`
	if got != want {
		t.Fatalf("got %s want %s", got, want)
	}
}

func TestMarshalNoHTMLEscape(t *testing.T) {
	if s := Marshal(map[string]any{"h": "<b>&</b>"}); strings.Contains(s, `\u003c`) {
		t.Fatalf("HTML escape leaked: %s", s)
	}
}
