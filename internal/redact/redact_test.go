package redact

// 键名面脱敏的判据测试（批次三百七十六 · P1-c）：
//
// 钉住三件事：
//  1. **精确口径只打凭据、不碰计量字段**（发布面的关键取舍——子串匹配会把
//     `prompt_tokens` / `total_tokens` 这类用量字段全打成掩码，那是更坏的数据损坏）；
//  2. **子串口径命中面与审计链迁移前逐字一致**（零行为变化）；
//  3. **不改调用方输入**（事件面要求「不回写调用方载荷」）。

import (
	"reflect"
	"regexp"
	"testing"
)

// legacyAuditSensitiveKeyRe 审计链**迁移前**的正则（逐字复制自
// `internal/service/audit/audit_svc.go` 的 `auditSensitiveKeyRe`，批次三百七十六
// 该常量已删除、规则下沉到本包）。
//
// 它在本测试里是**黄金样本**：迁移的契约是「审计链命中面逐字不变」⇒ 子串口径
// `LooseKey` 必须与这条正则**在任意键名上判定一致**。
//
// 为什么把它留在测试里（而不是删干净）：删掉它 ⇒ 「零行为变化」退化成一句注释，
// 无人可验。留着它 ⇒ 任何人改动 `sensitiveTokens` 词元表导致审计链命中面漂移，
// 本用例立刻红。这是**可执行的迁移契约**，不是实现细节的快照。
var legacyAuditSensitiveKeyRe = regexp.MustCompile(
	`(?i)(password|passwd|secret|token|api_?key|access_?key|private_?key|credential)`)

// TestLooseKeyEqualsLegacyAuditRegex 子串口径与审计链迁移前正则**判定等价**。
//
// 样本覆盖三类边界：① 词元本体；② 复合/带前缀名（子串口径的独占形态）；
// ③ 大小写与下划线变体（正则的 `(?i)` 与 `api_?key` 可选下划线语义）。
func TestLooseKeyEqualsLegacyAuditRegex(t *testing.T) {
	keys := []string{
		// 词元本体
		"password", "passwd", "secret", "token", "credential",
		"apikey", "api_key", "accesskey", "access_key", "privatekey", "private_key",
		// 复合/带前缀名（子串口径命中、精确口径打不到）
		"db_password", "user_secret", "token_count", "x_api_key", "my_credentials",
		"hockey_token", "credential_id", "secret_key",
		// 大小写与变体
		"PASSWORD", "Api_Key", "APIKEY", "X-Api-Key", "AccessKey", "Private_Key",
		"Token", "Secret",
		// 相似但**不应**命中的普通键
		"keyword", "reason", "monkey_business", "tool", "status", "agent",
		"private-key", "access-key", "ok_field", "prompt_tokens", "total_tokens",
	}
	for _, k := range keys {
		want := legacyAuditSensitiveKeyRe.MatchString(k)
		if got := LooseKey(k); got != want {
			t.Fatalf("子串口径与审计链迁移前正则判定不一致 %q: LooseKey=%v 旧正则=%v（命中面漂移 ⇒ 审计链行为已变）",
				k, got, want)
		}
	}
}

func TestExactKeyMatchesCredentialNamesOnly(t *testing.T) {
	hit := []string{
		"password", "Password", "PASSWORD", " passwd ", "passphrase",
		"secret", "token", "TOKEN", "apikey", "api_key", "accesskey",
		"access_key", "privatekey", "private_key", "credential", "credentials",
		"client_secret", "secret_key", "auth_token", "access_token",
		"refresh_token", "id_token", "bearer",
	}
	for _, k := range hit {
		if !ExactKey(k) {
			t.Fatalf("精确口径应命中敏感键 %q", k)
		}
	}
	// 计量字段与普通键**不得**命中（发布载荷的用法量字段全在这类里）
	miss := []string{
		"prompt_tokens", "completion_tokens", "cached_tokens", "reasoning_tokens",
		"total_tokens", "window_tokens", "pressure_tokens", "before_tokens",
		"after_tokens", "token_budget_exhausted", "keyword", "key", "reason",
		"tool", "status", "agent",
	}
	for _, k := range miss {
		if ExactKey(k) {
			t.Fatalf("精确口径不应命中 %q（会打坏计量/普通字段）", k)
		}
	}
}

func TestLooseKeyKeepsAuditSemantics(t *testing.T) {
	// 审计链迁移前的正则是**未加锚点的子串**匹配 ⇒ 复合名也命中
	hit := []string{
		"password", "db_password", "user_secret", "token", "token_count",
		"hockey_token", "apikey", "api_key", "x_api_key", "credential",
		"my_credentials", "accesskey", "access_key", "private_key",
	}
	for _, k := range hit {
		if !LooseKey(k) {
			t.Fatalf("子串口径应命中 %q（审计链迁移前会命中）", k)
		}
	}
	miss := []string{"keyword", "reason", "tool", "status", "monkey_business"}
	for _, k := range miss {
		if LooseKey(k) {
			t.Fatalf("子串口径不应命中 %q", k)
		}
	}
}

func TestRedactKeysMasksWholeValueOnSensitiveKey(t *testing.T) {
	in := map[string]any{
		"password":   "hunter2secret",
		"credential": "c1",
		"keep":       "普通文本",
		"nested": map[string]any{
			"secret": "s3cret",
			"fine":   "ok",
		},
		"list": []any{
			map[string]any{"credential": "c1"},
			map[string]any{"fine": "ok"},
		},
	}
	out, _ := RedactKeys(in, "****", ExactKey).(map[string]any)

	if out["password"] != "****" {
		t.Fatalf("敏感键整值应打码: %v", out["password"])
	}
	// 值形态打不到的形态（map 裸值）由键名面兜住
	if out["credential"] != "****" {
		t.Fatalf("map 裸值形态应由键名面兜住: %v", out["credential"])
	}
	if out["keep"] != "普通文本" {
		t.Fatalf("非敏感值不应被改: %v", out["keep"])
	}
	nested, _ := out["nested"].(map[string]any)
	if nested["secret"] != "****" || nested["fine"] != "ok" {
		t.Fatalf("嵌套 map 未正确脱敏: %v", nested)
	}
	list, _ := out["list"].([]any)
	lm, _ := list[0].(map[string]any)
	if lm["credential"] != "****" {
		t.Fatalf("slice 内 map 未脱敏: %v", lm)
	}
	lm2, _ := list[1].(map[string]any)
	if lm2["fine"] != "ok" {
		t.Fatalf("slice 内非敏感字段被误伤: %v", lm2)
	}
}

func TestRedactKeysDoesNotDamageUsageFields(t *testing.T) {
	// **反过度脱敏**的判据：发布载荷的用量字段必须原样留存
	in := map[string]any{
		"prompt_tokens":     1234,
		"completion_tokens": 567,
		"total_tokens":      1801,
		"password":          "hunter2secret",
	}
	out, _ := RedactKeys(in, "****", ExactKey).(map[string]any)
	for _, k := range []string{"prompt_tokens", "completion_tokens", "total_tokens"} {
		if !reflect.DeepEqual(out[k], in[k]) {
			t.Fatalf("计量字段 %q 被误伤: %v（want %v）", k, out[k], in[k])
		}
	}
	if out["password"] != "****" {
		t.Fatalf("凭据应打码: %v", out["password"])
	}
}

func TestRedactKeysDoesNotMutateInput(t *testing.T) {
	in := map[string]any{"password": "hunter2secret", "nested": map[string]any{"secret": "s"}}
	_ = RedactKeys(in, "****", ExactKey)
	if in["password"] != "hunter2secret" {
		t.Fatalf("调用方载荷被就地改写: %v", in["password"])
	}
	n, _ := in["nested"].(map[string]any)
	if n["secret"] != "s" {
		t.Fatalf("调用方嵌套载荷被就地改写: %v", n["secret"])
	}
}

func TestRedactKeysDefaultsToExactOnNilMatcher(t *testing.T) {
	out, _ := RedactKeys(map[string]any{"password": "x", "total_tokens": 5}, "****", nil).(map[string]any)
	if out["password"] != "****" {
		t.Fatalf("nil 匹配器应回落精确口径: %v", out["password"])
	}
	if out["total_tokens"] != 5 {
		t.Fatalf("nil 匹配器回落精确口径时不应误伤计量字段: %v", out["total_tokens"])
	}
}

func TestRedactKeysPassesThroughScalars(t *testing.T) {
	if got := RedactKeys("普通文本", "****", ExactKey); got != "普通文本" {
		t.Fatalf("标量应原样返回: %v", got)
	}
	if got := RedactKeys(nil, "****", ExactKey); got != nil {
		t.Fatalf("nil 应原样返回: %v", got)
	}
}
