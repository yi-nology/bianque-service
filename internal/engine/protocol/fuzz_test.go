package protocol_test

// 解析面 fuzz（批次二百九十八，差距审计 P2-11）：ParseReport / ValidateStructured 的
// 永不 panic 不变量——畸形 JSON/深嵌套/巨串/非法 UTF-8 都只许返回 error 不许崩。
// go test 常规跑动子集（种子语料），go test -fuzz 全量（CI 不跑全量，本地排障用）。

import (
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"
)

func FuzzParseReport(f *testing.F) {
	f.Add(`{"agent_name":"a","conclusion":"c","summary":"s","confidence":"high"}`)
	f.Add(`{"agent_name":"a","evidence":[{"tool":"t","snippet":"s","interpretation":"i"}]}`)
	f.Add(`not-json`)
	f.Add(``)
	f.Add(`{"recommendation":{"action":"none","steps":["x"]},"decision":"none"}`)
	f.Add("{\"agent_name\":\"\\u0000x\"}")
	f.Add(`[[[[[[[[[[[[[[[[]]]]]]]]]]]]]]]`)
	f.Fuzz(func(t *testing.T, raw string) {
		rep, err := protocol.ParseReport(raw)
		if err == nil && rep == nil {
			t.Fatal("ParseReport 不得同时返回 nil report 与 nil error")
		}
	})
}

func FuzzValidateStructured(f *testing.F) {
	// 语料形态对齐 serverkit 注册表信封（structuredContent 主通道）与双写兼容（无=放行）。
	f.Add(`{"type":"object","properties":{"a":{"type":"string"}}}`, `{"structuredContent":{"a":"x"}}`)
	f.Add(`{"type":"object","properties":{"a":{"type":"string"}}}`, `{"content":[{"type":"text","text":"x"}]}`)
	f.Add(`not-a-schema`, `not-an-envelope`)
	f.Add(``, ``)
	f.Add(`{"type":"object"}`, `{"structuredContent":null}`)
	f.Fuzz(func(t *testing.T, schemaSrc, envelope string) {
		_ = protocol.ValidateStructured(schemaSrc, envelope) // 永不 panic；error 返回合法
	})
}
