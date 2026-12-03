package mention

import (
	"context"
	"testing"
)

// TestParseMentions 词表与形态钉死（M1b-2）：三类型闭集/专家不在词表（钉扎语义不走
// 标记）/空名段拒/空白裁剪/未知 type 透传/多标记保序/解析不改输入。
func TestParseMentions(t *testing.T) {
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
	if refs := ParseMentions("[@expert:kylin]"); len(refs) != 0 {
		t.Fatalf("expert must not parse (pinned semantic), got %+v", refs)
	}
	if refs := ParseMentions("[@skill:]"); len(refs) != 0 {
		t.Fatalf("empty name must not parse, got %+v", refs)
	}
	if refs := ParseMentions("[@skill: nginx-fix ]"); len(refs) != 1 || refs[0].Name != "nginx-fix" {
		t.Fatalf("trim name: %+v", refs)
	}
	if refs := ParseMentions("普通文本，无标记 [@unknown:x] #/path"); len(refs) != 0 {
		t.Fatalf("non-marker input must not parse, got %+v", refs)
	}
	refs = ParseMentions("[@skill:a] mid [@file:f1] end [@skill:a]")
	if len(refs) != 3 || refs[0].Name != "a" || refs[2].Name != "a" {
		t.Fatalf("order+duplicates: %+v", refs)
	}
	in := "prefix [@skill:x] suffix"
	_ = ParseMentions(in)
	if in != "prefix [@skill:x] suffix" {
		t.Fatal("parser must not mutate input")
	}
}

// TestParseMentionsMixedWithExpert 与 @ 专家同句共存（spec 0.3.5A 两义分流）：
// @专家钉扎形态不进词表不产出 ref，同句合法标记照常解析——解析只认 [@type:name]。
func TestParseMentionsMixedWithExpert(t *testing.T) {
	refs := ParseMentions("@kylin 帮我看 [@skill:nginx-trouble]，参考 [@expert:argus] 的意见 [@knowledge:io 调优]")
	if len(refs) != 2 {
		t.Fatalf("expert tokens must be ignored, valid markers parsed: %+v", refs)
	}
	if refs[0] != (MentionRef{Type: "skill", Name: "nginx-trouble"}) ||
		refs[1] != (MentionRef{Type: "knowledge", Name: "io 调优"}) {
		t.Fatalf("wrong refs: %+v", refs)
	}
}

// TestRenderBlockInvalidOnlyPassThrough 钉死 fail-open 只读面（issue #17）：整输入
// 只含不合法形态（未知 type/空名段/@专家钉扎）=零解析零注入（空块），原文随 input
// 原样透传——解析失败永不阻断编排。
func TestRenderBlockInvalidOnlyPassThrough(t *testing.T) {
	svc, _ := fixture(t)
	in := "@kylin 看下 [@expert:argus] 和 [@skill:] 与 [@unknown:z]（无合法标记）"
	if got := svc.RenderBlock(context.Background(), "s1", in); got != "" {
		t.Fatalf("invalid-only input must inject nothing, got %q", got)
	}
	if in != "@kylin 看下 [@expert:argus] 和 [@skill:] 与 [@unknown:z]（无合法标记）" {
		t.Fatal("input must pass through unmutated")
	}
}
