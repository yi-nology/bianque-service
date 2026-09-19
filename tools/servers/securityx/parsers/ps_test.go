package parsers

import (
	"testing"
)

// TestParsePS 表头整行跳过、末列保留含空格内容、列数不足行跳过、键序 = fields 顺序。
func TestParsePS(t *testing.T) {
	t.Run("表头跳过 + 末列含空格保留", func(t *testing.T) {
		got := ParsePS("  PID COMMAND ARGS\n    1 systemd /sbin/init splash\n  1234 bash bash -c echo hello world\n", []string{"pid", "comm", "args"})
		if len(got) != 2 {
			t.Fatalf("行数 = %d, want 2", len(got))
		}
		for i, want := range []struct{ k, v string }{
			{"pid", "1"}, {"comm", "systemd"}, {"args", "/sbin/init splash"},
		} {
			if v, ok := got[0].Get(want.k); !ok || v != want.v {
				t.Fatalf("行0 第%d键 %q = (%q, %v), want %q", i, want.k, v, ok, want.v)
			}
		}
		for i, want := range []struct{ k, v string }{
			{"pid", "1234"}, {"comm", "bash"}, {"args", "bash -c echo hello world"},
		} {
			if v, ok := got[1].Get(want.k); !ok || v != want.v {
				t.Fatalf("行1 第%d键 %q = (%q, %v), want %q", i, want.k, v, ok, want.v)
			}
		}
	})
	t.Run("仅表头 → 空列表", func(t *testing.T) {
		if got := ParsePS("  PID\n", []string{"pid", "comm"}); len(got) != 0 {
			t.Fatalf("行数 = %d, want 0", len(got))
		}
	})
	t.Run("列数不足行跳过", func(t *testing.T) {
		if got := ParsePS("header\nshort\n", []string{"pid", "user", "args"}); len(got) != 0 {
			t.Fatalf("行数 = %d, want 0", len(got))
		}
	})
	t.Run("两 fields 恰两列", func(t *testing.T) {
		got := ParsePS("header\n123 onlyone", []string{"pid", "user"})
		if len(got) != 1 {
			t.Fatalf("行数 = %d, want 1", len(got))
		}
		if v, _ := got[0].Get("pid"); v != "123" {
			t.Fatalf("pid = %q, want 123", v)
		}
		if v, _ := got[0].Get("user"); v != "onlyone" {
			t.Fatalf("user = %q, want onlyone", v)
		}
	})
	t.Run("空输出 → 空列表", func(t *testing.T) {
		if got := ParsePS("", []string{"pid"}); len(got) != 0 {
			t.Fatalf("行数 = %d, want 0", len(got))
		}
	})
}
