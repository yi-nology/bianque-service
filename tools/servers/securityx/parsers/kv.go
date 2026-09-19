package parsers

import (
	"bytes"
	"encoding/json"
)

// KV 保序字符串映射：承载 Python dict 动态键输出的插入序（键序 = 首次出现
// 序，重复键原位覆盖只更新值，对齐 dict 赋值/推导语义）。encoding/json 对
// 普通 map 按键排序序列化，故自实现 MarshalJSON 按插入序输出，供 Task 21
// 直接经 result.Marshal 序列化。
type KV struct {
	keys []string
	vals map[string]string
}

// NewKV 建空 KV。
func NewKV() *KV { return &KV{vals: make(map[string]string)} }

// Set 插入或原位覆盖（Python d[k] = v 语义：新键追加、旧键留位更新）。
func (kv *KV) Set(k, v string) {
	if _, ok := kv.vals[k]; !ok {
		kv.keys = append(kv.keys, k)
	}
	kv.vals[k] = v
}

// Get 取值与存在性。
func (kv *KV) Get(k string) (string, bool) {
	if kv == nil {
		return "", false
	}
	v, ok := kv.vals[k]
	return v, ok
}

// Len 键数。
func (kv *KV) Len() int {
	if kv == nil {
		return 0
	}
	return len(kv.keys)
}

// MarshalJSON 按插入序输出 JSON 对象。键值经 marshalPlainString 编码——不对
// HTML 字符额外转义（<、>、& 原样）：内层若用默认 json.Marshal（escapeHTML=
// true）会输出 \u003c 等，外层 result.Marshal 的 SetEscapeHTML(false) 不会
// 还原，wire 输出将偏离 Python ensure_ascii=False 的原文形态。
func (kv *KV) MarshalJSON() ([]byte, error) {
	if kv == nil {
		return []byte("null"), nil
	}
	var b bytes.Buffer
	b.WriteByte('{')
	for i, k := range kv.keys {
		if i > 0 {
			b.WriteByte(',')
		}
		kb, err := marshalPlainString(k)
		if err != nil {
			return nil, err
		}
		vb, err := marshalPlainString(kv.vals[k])
		if err != nil {
			return nil, err
		}
		b.Write(kb)
		b.WriteByte(':')
		b.Write(vb)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// marshalPlainString 编码单个 JSON 字符串，SetEscapeHTML(false) 与外层
// result.Marshal 语义一致（其余转义——控制字符、引号、反斜杠、\u2028/\u2029
// 等——与 encoding/json 标准行为完全相同）。
func marshalPlainString(s string) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return nil, err
	}
	return b.Bytes()[:b.Len()-1], nil // Encode 尾附 \n
}
