package main

import (
	"os"
	"testing"
)

func TestKnowledgeGroupGate(t *testing.T) {
	dir := t.TempDir()
	cases := dir + "/cases"
	if err := os.MkdirAll(cases, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, title string) {
		content := "# 案例 " + name + "：" + title + "\n\n正文\n"
		if err := os.WriteFile(cases+"/"+name+".md", []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// 存量：同输入（空白差异归一）2 份 + 他组 1 份
	write("0908-a", "OOM 排查")
	write("0908-b", "oom 排查")
	write("0909-c", "磁盘满了怎么清理")

	g := newKnowledgeGroupGate(cases, 3)
	if !g.checkDir(cases, "oom排查") {
		t.Fatal("存量 2/3 应放行")
	}
	g.takeDir(cases, "oom排查")
	if g.checkDir(cases, "oom排查") {
		t.Fatal("第 4 份应被拦（cap=3）")
	}
	if !g.checkDir(cases, "磁盘满了怎么清理") {
		t.Fatal("他组应放行")
	}
	// cap=0 = 去重关闭恒放行
	off := newKnowledgeGroupGate(cases, 0)
	for i := 0; i < 10; i++ {
		if !off.checkDir(cases, "oom排查") {
			t.Fatal("cap=0 应恒放行")
		}
	}
}

func TestKnowledgeGroupGateTeamDirSeparateBuckets(t *testing.T) {
	// 批次二百三十九：团队归档目录与全局 cases/ 各自饱和——同组键在团队目录
	// 计数独立，不挤占全局闸（团队经验池互不干扰）。
	root := t.TempDir()
	global := root + "/cases"
	team := root + "/teams/ops/cases"
	for _, d := range []string{global, team} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	mk := func(dir, name, title string) {
		if err := os.WriteFile(dir+"/"+name+".md", []byte("# 案例 "+name+"："+title+"\n\n正文\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mk(global, "a", "OOM 排查")
	mk(global, "b", "OOM 排查")
	mk(team, "t1", "OOM 排查")

	g := newKnowledgeGroupGate(root, 2)
	if !g.checkDir(team, "oom排查") {
		t.Fatal("团队目录同组 1/2 应放行（团队桶独立计数）")
	}
	if g.checkDir(global, "oom排查") {
		t.Fatal("全局目录同组已达 2/2 应拦截")
	}
}

func TestKnowledgeGroupGateLoadFailureTolerated(t *testing.T) {
	// 目录不存在：闸是增益防线，建不起来=全放行（退回去重前行为）
	g := newKnowledgeGroupGate(t.TempDir()+"/missing", 1)
	if !g.checkDir(t.TempDir()+"/missing", "任意组") {
		t.Fatal("目录缺失应全放行")
	}
}

func TestKnowledgeGroupGateNonCaseFilesIgnored(t *testing.T) {
	dir := t.TempDir() + "/cases"
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// 静态手册无「# 案例」形态：KeyFromDoc 返回空不入计数
	if err := os.WriteFile(dir+"/load-triage.md", []byte("## load-triage\n手册\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir+"/sub.txt", []byte("# 案例 x：忽略非 md\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	g := newKnowledgeGroupGate(dir, 1)
	if !g.checkDir(dir, "忽略非md") {
		t.Fatal("非 md/非案例格式不应入计数")
	}
}
