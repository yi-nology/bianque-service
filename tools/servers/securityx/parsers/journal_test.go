package parsers

import (
	"reflect"
	"testing"
)

func strPtr(s string) *string { return &s }
func intPtr(i int) *int       { return &i }

// TestParseJournalLine 两种时间戳形态（ISO T/空格 + 可选 +HHMM | syslog 缩写
// 月）与负例。期望值全部经 python3 实跑 _parsers.py 取证。
func TestParseJournalLine(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want *JournalLine
	}{
		{"ISO+时区+pid", "2024-06-01T12:30:45+0800 myhost sshd[1234]: Accepted password for root",
			&JournalLine{Timestamp: "2024-06-01T12:30:45+0800", Host: "myhost", Program: "sshd", PID: strPtr("1234"), Message: "Accepted password for root"}},
		{"syslog 双空格补位日+pid", "Jun  1 12:30:45 myhost cron[7]: (root) CMD (ls /)",
			&JournalLine{Timestamp: "Jun  1 12:30:45", Host: "myhost", Program: "cron", PID: strPtr("7"), Message: "(root) CMD (ls /)"}},
		{"ISO 空格分隔无时区无 pid", "2024-06-01 12:30:45 h1 kernel: boot msg",
			&JournalLine{Timestamp: "2024-06-01 12:30:45", Host: "h1", Program: "kernel", PID: nil, Message: "boot msg"}},
		{"ISO T 分隔无时区", "2024-06-01T12:30:45 h1 systemd: Started Session.",
			&JournalLine{Timestamp: "2024-06-01T12:30:45", Host: "h1", Program: "systemd", PID: nil, Message: "Started Session."}},
		{"message 含冒号方括号", "2024-06-01T12:30:45+0800 h1 prog: msg with: colon and [brackets]",
			&JournalLine{Timestamp: "2024-06-01T12:30:45+0800", Host: "h1", Program: "prog", PID: nil, Message: "msg with: colon and [brackets]"}},
		{"syslog 单空格日", "Jun 1 12:30:45 h p: single-space month",
			&JournalLine{Timestamp: "Jun 1 12:30:45", Host: "h", Program: "p", PID: nil, Message: "single-space month"}},
		// 负例（Python None → Go nil）
		{"不可解析", "not a journal line", nil},
		{"空串", "", nil},
		{"空 pid 括号（ident 无法越过 [）", "2024-06-01T12:30:45+0800 h1 prog[]: empty pid brackets", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := ParseJournalLine(c.in)
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("ParseJournalLine(%q) = %+v, want %+v", c.in, got, c.want)
			}
		})
	}
}

// TestParseLogLines keyword 大小写不敏感子串过滤、空行跳过、失败行 raw 回退、
// 每条尾附 source/type（_parsers.py:41-62）。
func TestParseLogLines(t *testing.T) {
	t.Run("keyword 大小写不敏感 + raw 回退 + source/type", func(t *testing.T) {
		in := "2024-06-01T12:30:45+0800 h sshd[1]: ok ssh here\n\nnoise line\nplain sshd talk\n"
		got := ParseLogLines(in, "journal", "auth", "SSH")
		want := []any{
			JournalLogEntry{
				JournalLine: JournalLine{Timestamp: "2024-06-01T12:30:45+0800", Host: "h", Program: "sshd", PID: strPtr("1"), Message: "ok ssh here"},
				Source:      "journal",
				Type:        "auth",
			},
			RawLogEntry{RawEntry: RawEntry{Raw: "plain sshd talk"}, Source: "journal", Type: "auth"},
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("ParseLogLines = %+v, want %+v", got, want)
		}
	})
	t.Run("空输出 → 空列表", func(t *testing.T) {
		if got := ParseLogLines("", "s", "t", ""); len(got) != 0 {
			t.Fatalf("ParseLogLines(\"\") = %+v, want 空", got)
		}
	})
	t.Run("全不可解析 → 全 raw", func(t *testing.T) {
		got := ParseLogLines("bad line\n", "s", "t", "")
		want := []any{RawLogEntry{RawEntry: RawEntry{Raw: "bad line"}, Source: "s", Type: "t"}}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("ParseLogLines = %+v, want %+v", got, want)
		}
	})
	t.Run("keyword 空串（Python falsy）→ 不过滤", func(t *testing.T) {
		got := ParseLogLines("line1\n", "s", "t", "")
		want := []any{RawLogEntry{RawEntry: RawEntry{Raw: "line1"}, Source: "s", Type: "t"}}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("ParseLogLines = %+v, want %+v", got, want)
		}
	})
}
