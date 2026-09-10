package search

import (
	"os"
	"testing"
	"time"
)

// TestLiveSearxng 实弹验证（mcpclient/smoke_test 同模式）：默认跳过，配 BQ_LIVE_SEARXNG=<base_url> 启用。
// 例：起本地实例后 `BQ_LIVE_SEARXNG=http://127.0.0.1:8889 go test ./internal/search/ -run TestLiveSearxng -v`。
func TestLiveSearxng(t *testing.T) {
	base := os.Getenv("BQ_LIVE_SEARXNG")
	if base == "" {
		t.Skip("未配置 BQ_LIVE_SEARXNG，跳过实弹")
	}
	s := NewSearxng(base, 15*time.Second)
	got, err := s.Search(t.Context(), "linux oom killed process 排查", 5)
	if err != nil {
		t.Fatalf("实弹检索失败: %v", err)
	}
	if len(got) == 0 {
		t.Fatal("实弹检索应命中结果")
	}
	for _, r := range got {
		if r.Title == "" || r.URL == "" {
			t.Fatalf("结果字段缺失: %+v", r)
		}
	}
	t.Logf("实弹命中 %d 条，首条: %s | %s", len(got), got[0].Title, got[0].URL)
}
