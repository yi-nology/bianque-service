package securityx

import (
	"strings"
	"testing"
)

// ---- 校验器表驱动（移植真相源 security-assistant/_utils.py，逐行核对） ----

// TestValidateInt 非对称语义钉点（_utils.py:80-100）：
//   - int() 强转失败（TypeError/ValueError）→ default
//   - v < minimum → default（不是 clamp 到 min！）
//   - v > maximum → clamp 到 maximum（不是 default！）
func TestValidateInt(t *testing.T) {
	cases := []struct {
		name          string
		v             any
		def, min, max int
		want          int
	}{
		{"范围内整数原样", 7, 5, 1, 10, 7},
		{"字符串数字强转", "12", 5, 1, 100, 12},
		{"字符串前后空白（int() 接受）", "  8  ", 5, 1, 100, 8},
		{"带符号整数", "+3", 5, 1, 100, 3},
		{"浮点截断向零（int(3.9)=3）", 3.9, 5, 1, 100, 3},
		{"负浮点截断向零（int(-3.9)=-3）", -3.9, 5, -100, 100, -3},
		{"布尔（int(True)=1）", true, 5, 1, 100, 1},
		{"nil → default", nil, 5, 1, 100, 5},
		{"非数字字符串 → default", "abc", 5, 1, 100, 5},
		{"小数字符串（int('3.7') ValueError）→ default", "3.7", 5, 1, 100, 5},
		{"空串 → default", "", 5, 1, 100, 5},
		{"列表 → default", []any{1}, 5, 1, 100, 5},
		{"低于下限 → default（非 clamp！非对称语义核心）", 0, 5, 1, 10, 5},
		{"负数低于下限 → default", -5, 5, 1, 10, 5},
		{"字符串负数低于下限 → default", "-5", 5, 1, 10, 5},
		{"恰好下限 → min 本身", 1, 5, 1, 10, 1},
		{"超过上限 → clamp 到 max（非 default！）", 20, 5, 1, 10, 10},
		{"字符串超上限 → clamp 到 max", "99", 5, 1, 10, 10},
		{"恰好上限 → max 本身", 10, 5, 1, 10, 10},
		{"浮点溢出 int64 走 clamp 路径", 1e100, 5, 1, 10, 10},
		{"0 行数（max_lines 下限 1 的真实调用面）", 0, 200, 1, 100000, 200},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := ValidateInt(c.v, c.def, c.min, c.max); got != c.want {
				t.Fatalf("ValidateInt(%v, def=%d, min=%d, max=%d) = %d, want %d",
					c.v, c.def, c.min, c.max, got, c.want)
			}
		})
	}
}

// TestValidateStr _utils.py:103-113：strip 后空 → None（Go ""）；超长按字符截断。
func TestValidateStr(t *testing.T) {
	cases := []struct {
		name   string
		v      any
		maxLen int
		want   string
	}{
		{"常规值去空白", "  hello  ", 1024, "hello"},
		{"nil → 空串", nil, 1024, ""},
		{"空串", "", 1024, ""},
		{"纯空白 → 空串", " \t\n ", 1024, ""},
		{"非字符串 str() 强转", 42, 1024, "42"},
		{"未超长原样", "abc", 5, "abc"},
		{"ASCII 超长截断", "abcdef", 5, "abcde"},
		{"中文按字符数截断（len=字符数，非字节）", "中文中文中文", 3, "中文中"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := ValidateStr(c.v, c.maxLen); got != c.want {
				t.Fatalf("ValidateStr(%v, %d) = %q, want %q", c.v, c.maxLen, got, c.want)
			}
		})
	}
}

// TestValidateTime _utils.py:117-133：_TIME_RE 四分支正则，不匹配 → None（Go ""）。
// 先经 _validate_str(max_len=64)，通过校验返回的是 strip 后的值。
func TestValidateTime(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		// 分支1：ISO 日期 / 可选时间（空格或 T，分钟可选秒）
		{"纯日期", "2024-01-02", "2024-01-02"},
		{"日期+空格+时分", "2024-01-02 10:30", "2024-01-02 10:30"},
		{"日期+T+时分", "2024-01-02T10:30", "2024-01-02T10:30"},
		{"日期+空格+时分秒", "2024-01-02 10:30:45", "2024-01-02 10:30:45"},
		{"日期+T+时分秒", "2024-01-02T10:30:45", "2024-01-02T10:30:45"},
		// 分支2：journalctl 关键字
		{"today", "today", "today"},
		{"yesterday", "yesterday", "yesterday"},
		{"now", "now", "now"},
		{"boot", "boot", "boot"},
		// 分支3：N 单位 ago（s 可选）
		{"秒", "10 seconds ago", "10 seconds ago"},
		{"单数无 s", "1 hour ago", "1 hour ago"},
		{"周", "3 weeks ago", "3 weeks ago"},
		{"分钟多空白", "5 \t minutes ago", "5 \t minutes ago"},
		// 分支4：完整日期时间（分支1 的子集，正则原文保留）
		{"分支四完整时间", "2024-01-02 10:30:45", "2024-01-02 10:30:45"},
		// strip 生效：返回 strip 后的值
		{"前后空白 strip 后返回", "  2024-01-02  ", "2024-01-02"},
		// 不匹配 → ""
		{"非时间串", "not-a-time", ""},
		{"空串", "", ""},
		{"纯空白", "   ", ""},
		{"缺 ago", "5 minutes", ""},
		{"负数分钟（\\d+ 无符号）", "-5 minutes ago", ""},
		{"关键字大小写敏感", "Today", ""},
		{"缺日期段", "2024-01", ""},
		{"缺时分冒号", "2024-01-02 1030", ""},
		{"超出 64 字符（max_len）", strings.Repeat("a", 65), ""},
		{"仅时间无日期", "10:30", ""},
		// 正则仅格式校验，不做日历校验（Python re 同）：13 月照过
		{"非日历合法日期照过（正则语义）", "2024-13-99", "2024-13-99"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := ValidateTime(c.in); got != c.want {
				t.Fatalf("ValidateTime(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

// TestValidatePort _utils.py:136-148：1..65535 外 → None（Go 0）。
func TestValidatePort(t *testing.T) {
	cases := []struct {
		v    any
		want int
	}{
		{22, 22},
		{"2222", 2222},
		{22.9, 22}, // int() 截断
		{0, 0},
		{65535, 65535},
		{65536, 0},
		{-1, 0},
		{nil, 0},
		{"abc", 0},
		{"", 0},
	}
	for _, c := range cases {
		if got := ValidatePort(c.v); got != c.want {
			t.Fatalf("ValidatePort(%v) = %d, want %d", c.v, got, c.want)
		}
	}
}

// TestValidatePath _utils.py:151-158：非 str（Go 无此分支）/strip 后空/含 \x00/
// 非 / 开头 → None（Go ""）。
func TestValidatePath(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"/var/log", "/var/log"},
		{"  /var/log  ", "/var/log"},
		{"relative/path", ""},
		{"", ""},
		{"   ", ""},
		{"/a\x00b", ""},
		{"\x00", ""},
	}
	for _, c := range cases {
		if got := ValidatePath(c.in); got != c.want {
			t.Fatalf("ValidatePath(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// ---- 信封（_utils.py:39-51，键序即字段序，逐字节比对） ----

func TestEnvelopes(t *testing.T) {
	t.Run("SOK 键序 success/message/data", func(t *testing.T) {
		got := SOK("ok", map[string]any{"k": "v"})
		want := `{"success":true,"message":"ok","data":{"k":"v"}}`
		if got != want {
			t.Fatalf("SOK = %s, want %s", got, want)
		}
	})
	t.Run("SError 键序 success/message/error", func(t *testing.T) {
		got := SError("path 参数非法", "path 必须为绝对路径")
		want := `{"success":false,"message":"path 参数非法","error":"path 必须为绝对路径"}`
		if got != want {
			t.Fatalf("SError = %s, want %s", got, want)
		}
	})
	t.Run("SFail data 恒为空对象", func(t *testing.T) {
		got := SFail("bad")
		want := `{"success":false,"message":"bad","data":{}}`
		if got != want {
			t.Fatalf("SFail = %s, want %s", got, want)
		}
	})
	t.Run("不转义 HTML（ensure_ascii=False 等价）", func(t *testing.T) {
		got := SError("<a>", "&")
		want := `{"success":false,"message":"<a>","error":"&"}`
		if got != want {
			t.Fatalf("SError = %s, want %s", got, want)
		}
	})
}
