// 技能预算治理测试（批次五十三）：清单降级三态 + use_skill 全文截断。
package runner

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/agentkit/skill"
)

func TestRenderSkillListFull(t *testing.T) {
	metas := []skill.Meta{{Name: "sop", Title: "sop", Description: "处置标准"}}
	out := renderSkillList(metas, 0) // 0=不限
	if !strings.Contains(out, "sop") || !strings.Contains(out, "处置标准") {
		t.Fatalf("不限预算应为全额形态: %q", out)
	}
	if out2 := renderSkillList(metas, 10_000); out2 != out {
		t.Fatalf("预算充足应与全额一致")
	}
}

func TestRenderSkillListDegradeToNames(t *testing.T) {
	metas := make([]skill.Meta, 0, 50)
	for i := range 50 {
		metas = append(metas, skill.Meta{Name: "skill-" + strings.Repeat("x", i%7) + string(rune('a'+i%26)) + itoa(i),
			Title: "t", Description: strings.Repeat("很长的描述内容", 30)})
	}
	full := renderSkillList(metas, 0)
	degraded := renderSkillList(metas, len(full)/2)
	if strings.Contains(degraded, "很长的描述内容") {
		t.Fatalf("降级形态不应含描述: %q", degraded[:200])
	}
	if !strings.Contains(degraded, "已降级为纯名单") {
		t.Fatalf("降级形态缺声明: %q", degraded[:200])
	}
	// 全部名字仍在（纯名单不丢技能名）。
	for _, m := range metas {
		if !strings.Contains(degraded, m.Name) {
			t.Fatalf("降级形态丢技能名 %s", m.Name)
		}
	}
}

func TestRenderSkillListTruncates(t *testing.T) {
	metas := make([]skill.Meta, 0, 200)
	for i := range 200 {
		metas = append(metas, skill.Meta{Name: itoa(i) + "-aaaaaaaaaa", Title: "t", Description: "d"})
	}
	out := renderSkillList(metas, 300)
	if !strings.Contains(out, "已截断") {
		t.Fatalf("极端超限应有截断声明: %q", out)
	}
	if len(out) > 600 {
		t.Fatalf("截断后仍超预算: %d", len(out))
	}
}

func TestSkillContentCapTool(t *testing.T) {
	big, _ := json.Marshal(map[string]any{"name": "big", "content": strings.Repeat("A", 5000)})
	wrapped := skillContentCapTool{cap: 1000, InvokableTool: fakeTool{out: string(big)}}
	out, err := wrapped.InvokableRun(context.Background(), "{}")
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatalf("出参非 JSON: %v", err)
	}
	content, _ := payload["content"].(string)
	if len(content) >= 5000 || !strings.Contains(content, "已截断") {
		t.Fatalf("content 应截断并声明: %d 字节", len(content))
	}
	if payload["name"] != "big" {
		t.Fatalf("其余字段应保留: %v", payload["name"])
	}
	// 小内容透传不变形。
	small := skillContentCapTool{cap: 1000, InvokableTool: fakeTool{out: `{"name":"small","content":"tiny"}`}}
	out2, _ := small.InvokableRun(context.Background(), "{}")
	if !strings.Contains(out2, "tiny") || strings.Contains(out2, "已截断") {
		t.Fatalf("小内容应原样: %q", out2)
	}
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b [20]byte
	pos := len(b)
	for i > 0 {
		pos--
		b[pos] = byte('0' + i%10)
		i /= 10
	}
	return string(b[pos:])
}
