// 领域包加载器的测试共用装配：真实 seed 全量加载（外测包共享）。
package agents_test

import (
	"os"
	"path/filepath"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

// loadSeed 加载真实 seed 领域包（替代旧 LoadFS 内嵌装配路径）。
func loadSeed(t *testing.T, maxDepth int) *agents.Registry {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join(".", "seed"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("seed 目录不可达: %v", err)
	}
	reg, tbl, _, _, _, err := agents.LoadExperts(os.DirFS(dir), maxDepth)
	if err != nil {
		t.Fatalf("seed 加载失败: %v", err)
	}
	_ = tbl // reg.Routing() 已由 LoadExperts 挂载
	return reg
}
