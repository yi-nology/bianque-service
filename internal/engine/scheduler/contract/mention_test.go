package contract

import (
	"strings"
	"testing"
)

// TestParseMentions 词表与形态钉死（M1b-2）：三类型闭集/空名段拒/未知 type 透传/
// 非标记零解析/多标记保序。
func TestParseMentions(t *testing.T) {
	// 三类型各一
	refs := ParseMentions("看下 [@skill:nginx-trouble] 再查 [@knowledge:磁盘 IO 高] 和 [@file:abc123def]")
	if len(refs) != 3 {
		t.Fatalf("want 3 refs, got %d: %+v", len(refs), refs)
	}
	want := []MentionRef{
		{Type: "skill", Name: "nginx-trouble"},
		{Type: "knowledge", Name: "磁盘 IO 高"},
		{Type: "file", Name: "abc123def"},
	}
	for i, w := range want {
		if refs[i] != w {
			t.Fatalf("ref[%d] want %+v got %+v", i, w, refs[i])
		}
	}
	// 专家不在词表（钉扎语义不走标记）
	if refs := ParseMentions("[@expert:kylin]"); len(refs) != 0 {
		t.Fatalf("expert must not parse (pinned semantic), got %+v", refs)
	}
	// 空名段拒
	if refs := ParseMentions("[@skill:]"); len(refs) != 0 {
		t.Fatalf("empty name must not parse, got %+v", refs)
	}
	// 空白名段裁剪后合法
	if refs := ParseMentions("[@skill: nginx-fix ]"); len(refs) != 1 || refs[0].Name != "nginx-fix" {
		t.Fatalf("trim name: %+v", refs)
	}
	// 非标记零解析
	if refs := ParseMentions("普通文本，无标记 [@unknown:x] #/path"); len(refs) != 0 {
		t.Fatalf("non-marker input must not parse, got %+v", refs)
	}
	// 多标记保序（含重复）
	refs = ParseMentions("[@skill:a] mid [@file:f1] end [@skill:a]")
	if len(refs) != 3 || refs[0].Name != "a" || refs[2].Name != "a" {
		t.Fatalf("order+duplicates: %+v", refs)
	}
	// 提示词污染防护：解析器不修改输入（fail-open 只读面）
	in := "prefix [@skill:x] suffix"
	_ = ParseMentions(in)
	if !strings.Contains(in, "[@skill:x]") {
		t.Fatal("parser must not mutate input")
	}
}
