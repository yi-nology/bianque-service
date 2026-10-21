// Package redact 敏感载荷的**键名面**脱敏（仓内两个「永久留存出口」共用一条规则）。
//
// # 为什么独立成包
//
// 仓内有两个「载荷进永久留存」的出口，威胁模型同款（值本身即敏感、不可撤回）：
//
//   - **事件面**：`bq_event` 永久留存 + SSE 回放（`internal/engine/scheduler/publish`）；
//   - **审计链**：`bq_audit` 永久留存 + 外发 SIEM（`internal/service/audit`）。
//
// 此前**只有审计链有键名面**：事件面只走 `logredact` 的**值模式**（命中
// `"password=xxx"` 这类字符串形态），于是 **map 裸值 `{"password":"x"}` 原样落库并广播**
// ——值形态打不到、键名又没人看 ⇒ 凭据进永久留存面。
//
// 引擎**不得依赖 service**（架构红线）⇒ 规则不能住在审计包里 ⇒ 下沉到本叶子层，
// 两个出口各传自己的「匹配口径 + 掩码字面量」，**规则本身只有一份**。
//
// # 为什么事件面用**精确匹配**而审计链保留**子串匹配**
//
// 发布载荷里有大量**计量字段**：`prompt_tokens` / `completion_tokens` / `cached_tokens` /
// `reasoning_tokens` / `total_tokens` / `window_tokens` / `pressure_tokens` /
// `before_tokens` / `after_tokens`。子串匹配「token」会把这些**全部**打成掩码 ——
// **那是比漏打更坏的数据损坏**（`bq_event` 里的用量数据被毁 ⇒ 计价与评测读到掩码）。
//
// 故：
//   - **事件面 = 精确匹配**（键名恰等于某个敏感名）：只打凭据，不碰计量字段；
//   - **审计链 = 子串匹配**（沿用其迁移前的正则口径，命中面**逐字不变**）：
//     审计载荷里没有计量字段，且它自认「脱敏必须比过程日志更严」。
//
// 两种口径**共用同一份敏感词元表**（`sensitiveTokens`）⇒ 规则单源。
package redact

import "strings"

// sensitiveTokens 敏感词元（**单源**：两种匹配模式共用）。
//
// 词元集与审计链此前的正则
// `(?i)(password|passwd|secret|token|api_?key|access_?key|private_?key|credential)`
// **逐项对应** ⇒ 审计链迁到本包的子串模式后，命中面与迁移前**逐字一致**（零行为变化）。
//
// 为什么是**词元**而不是完整键名清单：`api_?key` 这类写法在正则里表达的是
// 「api_key 与 apikey 都算」⇒ 拆成两个词元，精确与子串两种口径才能共用同一份表。
var sensitiveTokens = []string{
	"password", "passwd", "secret", "token",
	"apikey", "api_key", "accesskey", "access_key",
	"privatekey", "private_key", "credential",
}

// exactSensitiveKeys 精确匹配面**额外**收录的复合名（**只在精确模式下生效**）。
//
// 为什么单列：审计链的子串口径不认这些（迁移必须零行为变化 ⇒ 它的命中面不能变），
// 而事件面可以精确收录 —— 它们都是规范化的凭据名，且**不会**与计量字段撞名
// （计量字段是复数形态 `*_tokens`，精确匹配碰不到）。
//
// 未收录的复合名（如 `db_password`）是**已知的残余缺口**：精确口径下打不到，
// 需要时在此显式登记 ⇒ 登记动作可见，不靠「以后再说」。
var exactSensitiveKeys = []string{
	"passphrase", "credentials", "client_secret", "secret_key",
	"auth_token", "access_token", "refresh_token", "id_token", "bearer",
}

// ExactKey 精确匹配谓词：键名（小写、去首尾空白）**恰等于**某个敏感词元或复合名。
//
// 事件面口径。刻意**不**做子串/后缀启发式 —— 那会把计量字段一起打掉（见包注释）。
func ExactKey(key string) bool {
	k := strings.ToLower(strings.TrimSpace(key))
	for _, t := range sensitiveTokens {
		if k == t {
			return true
		}
	}
	for _, t := range exactSensitiveKeys {
		if k == t {
			return true
		}
	}
	return false
}

// LooseKey 子串匹配谓词：键名（小写）**包含**任一敏感词元。
//
// 审计链迁移前的口径（正则未加锚点 ⇒ 子串命中）。命中面与迁移前**逐字一致**。
func LooseKey(key string) bool {
	k := strings.ToLower(key)
	for _, t := range sensitiveTokens {
		if strings.Contains(k, t) {
			return true
		}
	}
	return false
}

// RedactKeys 递归键名脱敏：命中敏感键 ⇒ **整个值**替换为 mask（值形态无关）；
// 嵌套的 map/slice 下探。
//
// 不改调用方的输入（返回新结构）——事件面要保证「不回写调用方载荷」。
// match 为 nil 时回落精确口径（ExactKey）。
//
// 已知边界：只下探 `map[string]any` 与 `[]any` 两种容器形态；其他容器形态
// （如 `[]map[string]any`）**不递归**（与审计链迁移前的行为一致，避免顺带改它的命中面）。
func RedactKeys(v any, mask string, match func(string) bool) any {
	if match == nil {
		match = ExactKey
	}
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, vv := range t {
			if match(k) {
				out[k] = mask
				continue
			}
			out[k] = RedactKeys(vv, mask, match)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, vv := range t {
			out[i] = RedactKeys(vv, mask, match)
		}
		return out
	default:
		return v
	}
}
