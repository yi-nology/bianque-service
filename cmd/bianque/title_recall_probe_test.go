// 标题召回探针（opt-in）：BQ_TITLE_PROBE=1 时从仓库 knowledge/ 采样 300 篇，
// 用「H1 剥案例编号」当查询，量 titleRecallKB 的同组召回率。缺省跳过——
// 需要真实语料与秒级 Local 建库，不属于常规单测。基线/兜底数字见断言注释。
package main

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	rag "github.com/oagentkit/rag"

	"git.enjoye.top/enjoydream/bianque/internal/kbgroup"
)

func TestTitleRecallCorpusProbe(t *testing.T) {
	if os.Getenv("BQ_TITLE_PROBE") == "" {
		t.Skip("set BQ_TITLE_PROBE=1")
	}
	src := filepath.Join("..", "..", "knowledge")
	var docs []string
	_ = filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !strings.HasSuffix(strings.ToLower(p), ".md") {
			return nil
		}
		rel, err := filepath.Rel(src, p)
		if err == nil {
			docs = append(docs, filepath.ToSlash(rel))
		}
		return nil
	})
	sort.Strings(docs)
	stride := len(docs) / 300
	var sample []string
	for i := 0; i < len(docs); i += stride {
		sample = append(sample, docs[i])
	}
	dir := t.TempDir()
	for _, rel := range sample {
		data, err := os.ReadFile(filepath.Join(src, filepath.FromSlash(rel)))
		if err != nil {
			continue
		}
		dst := filepath.Join(dir, filepath.FromSlash(rel))
		_ = os.MkdirAll(filepath.Dir(dst), 0o755)
		_ = os.WriteFile(dst, data, 0o644)
	}
	l, err := rag.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	l.Rescan()
	w := newTitleRecallKB(l, dir, nil)
	ctx := context.Background()
	hit, total := 0, 0
	for _, rel := range sample {
		data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			continue
		}
		q := ""
		for _, line := range strings.Split(string(data), "\n") {
			t := strings.TrimSpace(line)
			if strings.HasPrefix(t, "# ") {
				q = strings.TrimSpace(strings.TrimPrefix(t, "# "))
				break
			}
		}
		for _, sep := range []string{"：", ":"} {
			if parts := strings.SplitN(q, sep, 2); len(parts) == 2 && strings.HasPrefix(parts[0], "案例") {
				q = strings.TrimSpace(parts[1])
				break
			}
		}
		if q == "" {
			continue
		}
		total++
		chunks, err := w.Retrieve(ctx, q, 5, nil)
		if err != nil {
			t.Fatal(err)
		}
		wantKey := kbgroup.KeyFromDoc(filepath.Join(dir, filepath.FromSlash(rel)))
		for _, c := range chunks {
			gotKey := kbgroup.KeyFromDoc(filepath.Join(dir, filepath.FromSlash(c.Metadata["file"])))
			if strings.Contains(c.Metadata["heading"], q) || strings.Contains(q, c.Metadata["heading"]) || (wantKey != "" && gotKey == wantKey) {
				hit++
				break
			}
		}
	}
	t.Logf("title recall: %d/%d (%.1f%%)", hit, total, float64(hit)*100/float64(total))
	// 准入线：标题即查询（剥案例编号）时，同组文档必须几乎全召回。基线（无兜底）
	// 实测 20.5% 源文件 / 1.0% 标题块；加了兜底后 302/302。低于 90% 说明索引/
	// 匹配逻辑回归（如标题抽取、IDF 门槛、腾位截断）。
	if total > 0 && float64(hit)/float64(total) < 0.9 {
		t.Fatalf("title recall %.1f%% < 90%%", float64(hit)*100/float64(total))
	}
}
