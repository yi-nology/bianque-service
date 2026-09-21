package scheduler

import "testing"

func TestEstimateTokens(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want func(int) bool
	}{
		{"空串", "", func(n int) bool { return n == 0 }},
		{"纯 ASCII 按字符÷3", "abcdefghij", func(n int) bool { return n >= 3 && n <= 5 }},
		{"中文按 2 倍字符计", "一二三四五六", func(n int) bool { return n >= 4 && n <= 6 }},
		{"混合文本", "cpu 使用率 92%，负载过高", func(n int) bool { return n >= 8 && n <= 20 }},
		{"全角标点加权", "！！！", func(n int) bool { return n >= 2 && n <= 3 }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := EstimateTokens(c.in); !c.want(got) {
				t.Fatalf("EstimateTokens(%q) = %d, 超出预期区间", c.in, got)
			}
		})
	}
}

func TestEstimateTokensCJKHeavierThanASCII(t *testing.T) {
	// 同字符数下中文估算应显著高于英文（2 倍单位口径）
	en := EstimateTokens("abcdefghijklmn")
	zh := EstimateTokens("一二三四五六七八九十" + "一二三四")
	if zh <= en {
		t.Fatalf("中文估算 %d 应高于等长英文 %d", zh, en)
	}
}
