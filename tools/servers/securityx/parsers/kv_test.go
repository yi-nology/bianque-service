package parsers

import (
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/tools/result"
)

// TestKV KV 保序映射本体：插入序、重复键原位覆盖、Get/Len、MarshalJSON 非
// HTML 转义语义（<、>、& 原样，对齐 result.Marshal / Python
// ensure_ascii=False——内层默认 json.Marshal 会转 \u003c 且外层不还原）。
func TestKV(t *testing.T) {
	kv := NewKV()
	kv.Set("Z", "last-key-first-pos")
	kv.Set("A", "<pattern> & more")
	kv.Set("Z", "overwritten-in-place") // 重复键：位置不变（首位）、值更新
	if kv.Len() != 2 {
		t.Fatalf("Len = %d, want 2", kv.Len())
	}
	if v, ok := kv.Get("Z"); !ok || v != "overwritten-in-place" {
		t.Fatalf("Get(Z) = (%q, %v), want overwritten-in-place", v, ok)
	}
	got := result.Marshal(kv)
	want := `{"Z":"overwritten-in-place","A":"<pattern> & more"}`
	if got != want {
		t.Fatalf("Marshal = %s, want %s", got, want)
	}
	if strings.Contains(got, `\u003c`) || strings.Contains(got, `\u0026`) {
		t.Fatalf("Marshal 含 HTML 转义: %s", got)
	}
	t.Run("nil KV → null", func(t *testing.T) {
		var nilKV *KV
		if got := result.Marshal(nilKV); got != "null" {
			t.Fatalf("Marshal(nil) = %s, want null", got)
		}
	})
}
