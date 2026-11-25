package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oagentkit/rag"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/mcpclient"
	"git.enjoye.top/enjoydream/bianque/internal/service/packknowledge"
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

// TestTeamScopeKB 团队作用域包装（批次二百三十九）：有会话 meta 时按 global∪本队
// 过滤（未挂团=仅 global）；meta 缺席=控制台面直通不过滤（handler 按操作者收口）；
// teamOf 未装配直通。
func TestTeamScopeKB(t *testing.T) {
	dir := t.TempDir()
	write := func(rel, body string) {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("## t\n爆盘 排查 "+body+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("g1.md", "全局手册 globaltoken")
	write("teams/teama/a1.md", "A 队手册 atoken")
	write("teams/teamb/b1.md", "B 队手册 btoken")
	l, err := rag.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	l.Rescan()
	teamOf := map[string]string{"sess-a": "teama", "sess-none": ""}
	w := &teamScopeKB{inner: l, teamOf: func(_ context.Context, sid string) string { return teamOf[sid] }}
	meta := func(sid string) context.Context {
		return mcpclient.WithRequestMeta(context.Background(), map[string]any{mcpclient.MetaSessionID: sid})
	}
	filesOf := func(chunks []rag.Chunk) map[string]bool {
		out := map[string]bool{}
		for _, c := range chunks {
			out[c.Metadata["file"]] = true
		}
		return out
	}

	ch, err := w.Retrieve(meta("sess-a"), "爆盘 排查", 3, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := filesOf(ch)
	if len(got) != 2 || !got["g1.md"] || !got["teams/teama/a1.md"] {
		t.Fatalf("A 队会话应见 global∪本队（2 条），得 %v", got)
	}

	ch, err = w.Retrieve(meta("sess-none"), "爆盘 排查", 3, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got = filesOf(ch); len(got) != 1 || !got["g1.md"] {
		t.Fatalf("未挂团会话应仅见 global，得 %v", got)
	}

	ch, err = w.Retrieve(context.Background(), "爆盘 排查", 3, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got = filesOf(ch); len(got) != 3 || !got["teams/teamb/b1.md"] {
		t.Fatalf("无会话 meta（控制台面）应直通全量，得 %v", got)
	}

	passthrough := &teamScopeKB{inner: l}
	if ch, err = passthrough.Retrieve(meta("sess-a"), "爆盘 排查", 3, nil); err != nil {
		t.Fatal(err)
	}
	if got = filesOf(ch); len(got) != 3 {
		t.Fatalf("teamOf 未装配应直通，得 %v", got)
	}
}

// TestPackScopeKB 本人可用面的包停用必须在检索结果上过滤（批 680）：此前只有全局
// 停用会删包知识缓存，用户级「我的插件」关包后 search_knowledge 仍能召回该包语料。
// 非包语料（cases/teams/根手册）无包归属，不受影响；过滤在截断前（不占 topK）。
func TestPackScopeKB(t *testing.T) {
	dir := t.TempDir()
	write := func(rel, body string) {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("## t\n爆盘 排查 "+body+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("packs/os-basics/a.md", "os-basics 磁盘压力一")
	write("packs/os-basics/b.md", "os-basics 磁盘压力二")
	write("packs/other/c.md", "其他包磁盘压力")
	write("cases/c1.md", "历史案例磁盘压力")

	l, err := rag.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	w := &packScopeKB{inner: l}
	base, err := w.Retrieve(context.Background(), "爆盘 排查 磁盘压力", 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(base) != 4 {
		t.Fatalf("无作用域应全量直通: %d", len(base))
	}
	ctx := agents.WithAssetScope(context.Background(), &agents.AssetScope{
		Packs: map[string]bool{"os-basics": true},
	})
	got, err := w.Retrieve(ctx, "爆盘 排查 磁盘压力", 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range got {
		if packknowledge.PackOfDoc(c.Metadata["file"]) == "os-basics" {
			t.Fatalf("被禁用包的语料不应召回: %v", c.Metadata["file"])
		}
	}
	if len(got) != 2 {
		t.Fatalf("应保留其他包+案例两条: %d", len(got))
	}
	// topK=1：禁用包语料不得占位（过滤先于截断）。
	one, err := w.Retrieve(ctx, "爆盘 排查 磁盘压力", 1, nil)
	if err != nil || len(one) != 1 {
		t.Fatalf("topK=1: %v %v", one, err)
	}
	if packknowledge.PackOfDoc(one[0].Metadata["file"]) == "os-basics" {
		t.Fatalf("禁用包语料挤占了 top1: %v", one[0].Metadata["file"])
	}
}
