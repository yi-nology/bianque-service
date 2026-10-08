package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/agentkit/knowledge/rag"
)

// TestGroupDedupKB 同输入多案例（标题行组键）挤占 topK 的去重：超采样后组内保首个，
// 结果多样性恢复；非案例格式（无「# 」标题行）不受影响。
func TestGroupDedupKB(t *testing.T) {
	dir := t.TempDir()
	write := func(name, title, body string) {
		content := "# 案例 1008-" + name + "：" + title + "\n\n" + body + "\n"
		if err := os.WriteFile(filepath.Join(dir, name+".md"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// 同组三份（同输入反复归档的常态）+ 他组一份（正文含 OOM 保证召回位次）
	write("a", "OOM 排查", "内存 OOM 告警排查：容器被内核杀死，dmesg 记录 oom-killer 事件")
	write("b", "oom 排查", "另一轮 OOM 排查：java 进程堆外内存膨胀触发 oom-killer")
	write("c", "OOM 排查", "第三轮 OOM 排查：缓存无上限增长导致 oom-killer 介入")
	write("d", "磁盘满了怎么清理", "磁盘清理：OOM 主机同时伴随磁盘写满，日志轮转配置缺失")

	l, err := rag.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	g := &groupDedupKB{inner: l, kbDir: dir}
	chunks, err := g.Retrieve(context.Background(), "OOM 排查 oom-killer", 2, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(chunks) != 2 {
		t.Fatalf("期望 2 条，得 %d", len(chunks))
	}
	groupOf := func(i int) string {
		f := chunks[i].Metadata["file"]
		if strings.HasPrefix(f, "d.md") {
			return "磁盘"
		}
		return "oom组"
	}
	if groupOf(0) == groupOf(1) {
		t.Fatalf("top2 应跨组（去重失效）: %v %v", chunks[0].Metadata["file"], chunks[1].Metadata["file"])
	}
	// 对照：裸 Local 同查询 top2 全是同组（重复挤位实锤，也防测试永真）
	raw, err := l.Retrieve(context.Background(), "OOM 排查 oom-killer", 2, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) == 2 && strings.HasPrefix(raw[0].Metadata["file"], "d.") {
		t.Fatalf("夹具预期同组文件包揽 top2，实得 %v", raw[0].Metadata["file"])
	}
	// AsTool 重建（非 nil 即可——eino 工具构造在 agentkit 侧已有覆盖）
	if g.AsTool() == nil {
		t.Fatal("AsTool 不应为 nil")
	}
}
