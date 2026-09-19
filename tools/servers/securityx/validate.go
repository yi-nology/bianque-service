// Package securityx 是 security-assistant 的运行时基座：执行层（RunLocal/
// RunRemote，错误不抛全进 stderr 的 RunResult 语义、行级截断 BoundLines）、
// 探针缓存（CheckHostCached，TTL 10s）、SSH 连接池（Pool/GetConn/Invalidate）
// 与参数校验器（本文件）及统一信封（SOK/SError/SFail）。
//
// 真相源：security-assistant/server.py:274-558（探测缓存/连接池/执行层）、
// security-assistant/_utils.py 全文（信封与校验器）。所有校验器为纯函数。
package securityx

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"git.enjoye.top/enjoydream/bianque/tools/result"
)

// ---- 统一信封（_utils.py:39-51，键序即 struct 字段序） ----

// okEnvelope {"success":true,"message":...,"data":...}
type okEnvelope struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Data    any    `json:"data"`
}

// errEnvelope {"success":false,"message":...,"error":...}
type errEnvelope struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Error   string `json:"error"`
}

// failEnvelope {"success":false,"message":...,"data":{}}（data 恒为空对象）
type failEnvelope struct {
	Success bool     `json:"success"`
	Message string   `json:"message"`
	Data    struct{} `json:"data"`
}

// SOK 成功统一返回（_utils.py:39-41 _ok）。序列化与 Python
// json.dumps(..., ensure_ascii=False) 对齐（result.Marshal 不转义 HTML）。
func SOK(message string, data any) string { return result.Marshal(okEnvelope{true, message, data}) }

// SError 失败统一返回（_utils.py:49-51 _error）：按规范含 error 字段。
// 注：Python 签名 _error(message, error) 双参（server.py 全部调用点 message 与
// error 均不同值，如 _error("path 参数非法", "path 必须为绝对路径，实际: ...")），
// 故 Go 承载为双参——单参形态无法复现信封内容。
func SError(message, errMsg string) string {
	return result.Marshal(errEnvelope{false, message, errMsg})
}

// SFail 失败统一返回（_utils.py:44-46 _fail）：data 恒为 {}。
func SFail(message string) string {
	return result.Marshal(failEnvelope{Success: false, Message: message})
}

// ---- 整数强转（Python int(value) 子集） ----

// pyInt Python int(value) 的 Go 等价（覆盖 JSON 反序列化实际可到达的类型面）：
//   - int / int64 原样；float64 / float32 向零截断（int(3.9)=3）；
//   - bool → 1/0（int(True)=1）；
//   - string → 去首尾空白后十进制解析（int(" 12 ")=12；int("3.7") ValueError；
//     int("") ValueError）；
//   - NaN/Inf → 失败（int(float('nan')) 抛 ValueError）；溢出 int64 的浮点
//     （如 1e100）返回饱和值走调用方的 clamp/下限分支（Python 大整数经
//     v > maximum → clamp，v < minimum → default，方向一致）。
//   - 其余类型 → 失败（TypeError）。
func pyInt(v any) (int, bool) {
	switch x := v.(type) {
	case int:
		return x, true
	case int64:
		return int(x), true
	case int32:
		return int(x), true
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return 0, false
		}
		if x >= math.MaxInt64 {
			return math.MaxInt64, true
		}
		if x <= math.MinInt64 {
			return math.MinInt64, true
		}
		return int(x), true
	case float32:
		return pyInt(float64(x))
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(x))
		return n, err == nil
	}
	return 0, false
}

// ValidateInt 校验整数参数范围（_utils.py:80-100 逐行对齐）——**非对称语义**：
//   - int() 强转失败 → default；
//   - v < min → default（不是 clamp 到 min！Python: v < minimum: return default）；
//   - v > max → clamp 到 max（不是 default！Python: v > maximum: return maximum）；
//   - min ≤ v ≤ max → v。
//
// 移植真相源：_utils.py:80-100（_validate_int）。
func ValidateInt(v any, def, min, max int) int {
	n, ok := pyInt(v)
	if !ok {
		return def
	}
	if n < min {
		return def
	}
	if n > max {
		return max
	}
	return n
}

// ValidateStr 校验可选字符串参数（_utils.py:103-113）：None → ""；str(value)
// 强转（Go 侧 %v，数字形态差异既知不钉——工具 schema 均声明 string）；strip
// 后空 → ""；超长按**字符数**截断（Python len/切片按码点，Go 按字节需转 rune）。
// 移植真相源：_utils.py:103-113（_validate_str）。
func ValidateStr(v any, maxLen int) string {
	var s string
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		s = x
	default:
		s = fmt.Sprintf("%v", x)
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if runes := []rune(s); len(runes) > maxLen {
		s = string(runes[:maxLen])
	}
	return s
}

// _TIME_RE 正则原文（_utils.py:117-122 四分支；分支 4 是分支 1 的子集，
// 按原文保留）：
//
//	^\d{4}-\d{2}-\d{2}([ T]\d{2}:\d{2}(:\d{2})?)?$ | ^(today|yesterday|now|boot)$
//	| ^\d+\s+(second|minute|hour|day|week)s?\s+ago$ | ^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}$
//
// RE2 兼容（无回溯结构）。既知差异：Python \d/\s 默认 Unicode 语义（阿拉伯-
// 印度数字等也匹配），Go 为 ASCII——实际入参为 ASCII 时间串/关键字，不钉。
// Python `$` 可匹配尾随换行前，但入参先经 strip，不可达。
var timeRe = regexp.MustCompile(
	`^\d{4}-\d{2}-\d{2}([ T]\d{2}:\d{2}(:\d{2})?)?$` +
		`|^(today|yesterday|now|boot)$` +
		`|^\d+\s+(second|minute|hour|day|week)s?\s+ago$` +
		`|^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}$`)

// ValidateTime 校验时间参数（_utils.py:125-133 _validate_time）：先按 max_len=64
// 走 ValidateStr（None/strip 空 → ""），命中 _TIME_RE 返回 strip 后的值，否则
// ""。仅格式校验，不做日历校验（2024-13-99 照过——Python re 同源）。
func ValidateTime(s string) string {
	s = ValidateStr(s, 64)
	if s == "" {
		return ""
	}
	if timeRe.MatchString(s) {
		return s
	}
	return ""
}

// ValidatePort 校验端口号 1..65535（_utils.py:136-148）：int() 强转失败或越界
// → None（Go 0）。移植真相源：_utils.py:136-148（_validate_port）。
func ValidatePort(v any) int {
	p, ok := pyInt(v)
	if !ok {
		return 0
	}
	if 1 <= p && p <= 65535 {
		return p
	}
	return 0
}

// ValidatePath 校验文件系统路径（_utils.py:151-158 _validate_path）：strip 后空、
// 含 \x00、非 / 开头 → ""（Python None；非 str 分支在 Go 静态类型下不存在）。
func ValidatePath(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || strings.Contains(s, "\x00") || !strings.HasPrefix(s, "/") {
		return ""
	}
	return s
}
