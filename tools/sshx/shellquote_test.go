package sshx

import "testing"

// --- ShellQuote：shlex.quote 等价（security _run_remote 的 argv 引用） ---

// 期望值全部按 CPython shlex.quote 逐一核对（shlex.py:_quote/_find_unsafe，
// _find_unsafe = re.compile(r'[^\w@%+=:,./-]', re.ASCII)）。
func TestShellQuote(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"ls", "ls"},                   // 纯安全字符原样
		{"file.txt", "file.txt"},       // ./- 均安全
		{"a=b", "a=b"},                 // = 安全
		{"1.5", "1.5"},                 // 数字加点安全
		{"-x", "-x"},                   // 连字符开头安全
		{"10.0.0.1:22", "10.0.0.1:22"}, // : 安全
		{"", "''"},                     // 空串 → ''
		{"a b", "'a b'"},               // 空格 → 单引号包裹
		{"foo$bar", "'foo$bar'"},       // $ 不安全
		{"it's", `'it'"'"'s'`},         // 内嵌单引号 shlex 拼接语义
		{"~", "'~'"},                   // ~ 不安全
		{"!", "'!'"},                   // ! 不安全
		{"*", "'*'"},                   // glob 元字符
		{"a\tb", "'a\tb'"},             // tab 不安全
		{"é", "'é'"},                   // re.ASCII：非 ASCII 一律不安全
		{"中文", "'中文'"},                 // 同上
		{"a`b", "'a`b'"},               // 反引号
		{"(/)", "'(/)'"},               // 括号斜杠
		{"a" + "\n" + "b", "'a\nb'"},   // 换行
		{"2024-01-01 10:00:00", "'2024-01-01 10:00:00'"}, // security 时间参数典型形态
	}
	for _, c := range cases {
		if got := ShellQuote(c.in); got != c.want {
			t.Errorf("ShellQuote(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
