package flow

import "testing"

// 直答正文开头 Markdown 标题剥离：接在「**结论**：」同行会被渲染成行内噪声。
func TestStripLeadingHeading(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"无标题原样", "先给结论。\n\n- 要点一", "先给结论。\n\n- 要点一"},
		{"剥离开头标题", "## 直接结论\n\nTCP 三次握手用于同步序列号。", "TCP 三次握手用于同步序列号。"},
		{"多标题与空行", "\n# 标题\n\n## 小节标题\n正文", "正文"},
		{"正文中间标题保留", "首段。\n\n## 小节\n内容", "首段。\n\n## 小节\n内容"},
		{"剥离重复结论前缀", "结论：结论：幂等性是指同一操作执行多次结果一致。", "幂等性是指同一操作执行多次结果一致。"},
		{"标题加结论前缀一起剥", "## 直接结论\n\n**结论**：答案是 42", "答案是 42"},
		{"纯空白", "   \n", ""},
	}
	for _, tc := range cases {
		if got := stripLeadingHeading(tc.in); got != tc.want {
			t.Errorf("%s: got %q want %q", tc.name, got, tc.want)
		}
	}
}
