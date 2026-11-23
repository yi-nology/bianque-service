// normalize.go 的归一化口径测试（补批596 kernel v0.43 配套新增文件的覆盖——
// 该文件落地后零用例，逐包覆盖率记 31.6%，是 pkgcov ratchet 里最大的单点回退）。
//
// 归一化**不放松脱敏**：结构体展开成 map 后每个字符串都真的过一遍规则，比
// 「看不懂就整段丢弃」扫得更全；它只改形状不改值。所以本测试钉的是**形状**
// 与**不丢值**：命名类型展开、json tag/omitempty 尊重、RawMessage 嵌入、
// 不可序列化值转文本（不静默丢）。
package redact

import (
	"encoding/json"
	"reflect"
	"testing"
)

// 命名 map/slice 类型（脱敏器不认的形状）必须展开成纯数据树。
type slots map[string]int
type trace []string

type slot struct {
	Name string   `json:"name"`
	Tags []string `json:"tags,omitempty"`
	Note string   `json:"-"`
}

func TestNormalizePayloadExpandsNamedTypes(t *testing.T) {
	got := NormalizePayload(slots{"a": 1})
	want := map[string]any{"a": int64(1)}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("命名 map 归一化 = %#v，期望 %#v", got, want)
	}

	got = NormalizePayload(trace{"x", "y"})
	if !reflect.DeepEqual(got, []any{"x", "y"}) {
		t.Errorf("命名 slice 归一化 = %#v，期望 []any{\"x\", \"y\"}", got)
	}
}

func TestNormalizePayloadStructHonorsJSONTags(t *testing.T) {
	got := NormalizePayload(slot{Name: "n", Tags: []string{"t"}, Note: "hidden"})
	want := map[string]any{"name": "n", "tags": []any{"t"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("结构体归一化 = %#v，期望 %#v（json tag/omitempty/- 须尊重）", got, want)
	}

	// omitempty 生效：无 Tags ⇒ 键不出现
	got = NormalizePayload(slot{Name: "n"})
	if !reflect.DeepEqual(got, map[string]any{"name": "n"}) {
		t.Errorf("结构体归一化(omitempty) = %#v，期望仅含 name", got)
	}
}

func TestNormalizePayloadRawMessage(t *testing.T) {
	// 合法 JSON ⇒ 嵌入展开（不是二次引号里的字符串）
	got := NormalizePayload(json.RawMessage(`{"a":1}`))
	if !reflect.DeepEqual(got, map[string]any{"a": float64(1)}) {
		t.Errorf("RawMessage(合法) = %#v，期望展开成 map", got)
	}
	// 解不动 ⇒ 退化为字符串（不丢内容）
	got = NormalizePayload(json.RawMessage(`not-json`))
	if got != "not-json" {
		t.Errorf("RawMessage(非法) = %#v，期望字符串 \"not-json\"", got)
	}
	// 空 RawMessage ⇒ nil
	if got := NormalizePayload(json.RawMessage(nil)); got != nil {
		t.Errorf("RawMessage(空) = %#v，期望 nil", got)
	}
}

func TestNormalizePayloadBytesAndArrays(t *testing.T) {
	if got := NormalizePayload([]byte("hi")); got != "hi" {
		t.Errorf("[]byte 归一化 = %#v，期望字符串 \"hi\"", got)
	}
	if got := NormalizePayload([2]int{1, 2}); !reflect.DeepEqual(got, []any{int64(1), int64(2)}) {
		t.Errorf("数组归一化 = %#v，期望 []any{int64(1), int64(2)}", got)
	}
}

func TestNormalizePayloadNilShapes(t *testing.T) {
	if got := NormalizePayload(nil); got != nil {
		t.Errorf("nil 载荷 = %#v，期望 nil", got)
	}
	var p *int
	if got := NormalizePayload(p); got != nil {
		t.Errorf("nil 指针 = %#v，期望 nil", got)
	}
	var s slots
	if got := NormalizePayload(s); got != nil {
		t.Errorf("nil 命名 map = %#v，期望 nil", got)
	}
	var sl []string
	if got := NormalizePayload(sl); got != nil {
		t.Errorf("nil slice = %#v，期望 nil", got)
	}
}

func TestNormalizePayloadScalarKinds(t *testing.T) {
	n := 7
	if got := NormalizePayload(&n); got != int64(7) {
		t.Errorf("指针解引用 = %#v，期望 int64(7)", got)
	}
	if got := NormalizePayload(uint(3)); got != uint64(3) {
		t.Errorf("uint 归一化 = %#v，期望 uint64(3)", got)
	}
	if got := NormalizePayload(1.5); got != 1.5 {
		t.Errorf("float 归一化 = %#v，期望 1.5", got)
	}
	if got := NormalizePayload(true); got != true {
		t.Errorf("bool 归一化 = %#v，期望 true", got)
	}
	if got := NormalizePayload("s"); got != "s" {
		t.Errorf("string 归一化 = %#v，期望 \"s\"", got)
	}
	// 非字符串键 ⇒ fmt.Sprint 文本化
	if got := NormalizePayload(map[int]string{5: "v"}); !reflect.DeepEqual(got, map[string]any{"5": "v"}) {
		t.Errorf("非字符串键 map = %#v，期望键文本化", got)
	}
}

// 结构体里含不可序列化字段（chan）⇒ JSON 编解码失败 ⇒ 退化为文本（不丢值）。
type chanHolder struct {
	C chan int `json:"c"`
}

func TestNormalizePayloadStructMarshalFailureFallsBackToText(t *testing.T) {
	got := NormalizePayload(chanHolder{C: make(chan int)})
	if _, ok := got.(string); !ok {
		t.Errorf("编解码失败的结构体 = %#v（%T），期望字符串形态", got, got)
	}
}

// Marshal 成功但 Unmarshal 失败（数值越界：1e999 进 any 时 ParseFloat 溢出报错）
// ⇒ 退化为原始 JSON 文本，不丢内容。
type hugeNumber struct{}

func (hugeNumber) MarshalJSON() ([]byte, error) { return []byte("1e999"), nil }

func TestNormalizePayloadStructUnmarshalFailureFallsBackToRawText(t *testing.T) {
	got := NormalizePayload(hugeNumber{})
	if got != "1e999" {
		t.Errorf("解码失败的结构体 = %#v（%T），期望原始文本 \"1e999\"", got, got)
	}
}

func TestNormalizePayloadUnserializableFallsBackToText(t *testing.T) {
	// 函数：JSON 编不动 ⇒ 转文本，不静默丢
	got := NormalizePayload(func() {})
	if _, ok := got.(string); !ok {
		t.Errorf("函数载荷归一化 = %#v（%T），期望字符串形态", got, got)
	}
	// 复数：默认分支 ⇒ fmt.Sprint
	got = NormalizePayload(complex(1, 2))
	if got != "(1+2i)" {
		t.Errorf("复数载荷归一化 = %#v，期望 \"(1+2i)\"", got)
	}
}
