// normalize.go — 任意 Go 载荷 → PII 脱敏器认识的「纯数据结构」树。
//
// # 为什么需要（kernel v0.42 pii#295 的宿主侧配套）
//
// `pii.ApplyValue` 只对**登记的容器形状**逐值脱敏；未登记形状（命名 map/slice 类型、
// 结构体、结构体切片、`[]byte`…）一律整段替换成 `"[redacted]"` + blocked。fail-closed
// 的方向是对的（脱敏器不能对看不懂的载荷保证扫过每一个字符串），但本仓的事件载荷大量
// 是**命名类型/结构体**：`contract.Slots`（`map[string]Slot`）、`[]contract.TraceNode`、
// 意图决策的 `Options`……升级 kernel v0.43 后，调度面 5 个用例的红形态就是
// `"slots":"[redacted]"` / `"trace":"[redacted]"`——正常数据被整段打成红块。
//
// 归一化**不放松**脱敏：结构体展开成 map 后，每个字符串都真的过了一遍规则，
// 比「看不懂就整段丢弃」扫得更全（也更可读）。它只改变**形状**，不改变值。
//
// # 归一化口径
//
// 输出只含 `map[string]any` / `[]any` / `string` / `bool` / 数值 / `nil`：
//
//   - 命名 map/slice 类型按其底层种类展开（`contract.Slots` → `map[string]any`）；
//   - 结构体走 **JSON 编解码**展开（尊重 json tag/omitempty/自定义 Marshaler）——
//     这正是载荷最终进 `bq_event` 的形态，避免「归一化值与落库值两套」；
//   - `json.RawMessage` 先尝试解成 JSON 值（嵌入而非二次引号），解不动退化为字符串；
//   - 其余 `[]byte` 转字符串；函数/通道等不可序列化值转 `fmt.Sprint`（不静默丢）。
package redact

import (
	"encoding/json"
	"fmt"
	"reflect"
)

// NormalizePayload 把任意载荷值归一成纯数据树（见文件头）。
//
// 入参为 `map[string]any` 时返回同类型（调用方不必二次断言）；其余值返回可 JSON
// 序列化的纯值。
func NormalizePayload(v any) any {
	return normalizeValue(reflect.ValueOf(v))
}

var rawMessageType = reflect.TypeOf(json.RawMessage(nil))

func normalizeValue(rv reflect.Value) any {
	if !rv.IsValid() {
		return nil
	}
	// json.RawMessage（命名 []byte）先按 JSON 值展开，保持「嵌入」语义。
	if rv.Type() == rawMessageType {
		raw, _ := rv.Interface().(json.RawMessage)
		if len(raw) == 0 {
			return nil
		}
		var out any
		if err := json.Unmarshal(raw, &out); err == nil {
			return out
		}
		return string(raw)
	}
	switch rv.Kind() {
	case reflect.Interface, reflect.Pointer:
		if rv.IsNil() {
			return nil
		}
		return normalizeValue(rv.Elem())
	case reflect.Map:
		if rv.IsNil() {
			return nil
		}
		out := make(map[string]any, rv.Len())
		iter := rv.MapRange()
		for iter.Next() {
			key := iter.Key()
			var k string
			if key.Kind() == reflect.String {
				k = key.String()
			} else {
				k = fmt.Sprint(key.Interface())
			}
			out[k] = normalizeValue(iter.Value())
		}
		return out
	case reflect.Slice:
		if rv.IsNil() {
			return nil
		}
		if rv.Type().Elem().Kind() == reflect.Uint8 {
			return string(rv.Bytes())
		}
		out := make([]any, rv.Len())
		for i := range out {
			out[i] = normalizeValue(rv.Index(i))
		}
		return out
	case reflect.Array:
		out := make([]any, rv.Len())
		for i := range out {
			out[i] = normalizeValue(rv.Index(i))
		}
		return out
	case reflect.Struct:
		// JSON 往返：与落库形态单源，且天然处理嵌套命名类型。
		b, err := json.Marshal(rv.Interface())
		if err != nil {
			return fmt.Sprint(rv.Interface())
		}
		var out any
		if err := json.Unmarshal(b, &out); err != nil {
			return string(b)
		}
		return out
	case reflect.String:
		return rv.String()
	case reflect.Bool:
		return rv.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int()
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return rv.Uint()
	case reflect.Float32, reflect.Float64:
		return rv.Float()
	default:
		// 函数/通道/复杂数等不可 JSON 序列化的值：转文本（不静默丢）。
		return fmt.Sprint(rv.Interface())
	}
}
