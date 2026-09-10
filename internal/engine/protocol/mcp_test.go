package protocol

import "testing"

func TestUnwrapMCPText(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"信封单条", `{"content":[{"type":"text","text":"inner data"}]}`, "inner data"},
		{"信封多条取首个非空", `{"content":[{"type":"text","text":""},{"type":"text","text":"second"}]}`, "second"},
		{"非信封 JSON 原样", `{"loadavg":"0.52"}`, `{"loadavg":"0.52"}`},
		{"纯文本原样", "plain output", "plain output"},
		{"信封全空回原样", `{"content":[{"type":"text","text":""}]}`, `{"content":[{"type":"text","text":""}]}`},
		{"坏 JSON 原样", `{broken`, `{broken`},
	}
	for _, c := range cases {
		if got := UnwrapMCPText(c.in); got != c.want {
			t.Errorf("%s: UnwrapMCPText(%q) = %q, want %q", c.name, c.in, got, c.want)
		}
	}
}
