// Package kbclean 是 bq-kbclean 知识库治理工具的可导入实现。
//
// 背景（fa389c7 e2e 全沙盘化之前）：e2e 与本机实例共享 ./knowledge——e2e 会话的
// mock 报告被飞轮归档进 cases/ 并索引进共享 Milvus 集合，真实案例检索被淹没
// （K2 假失败的根因面）。本工具把「e2e 起源」的归档找出来：磁盘删除 + Milvus
// 按 file 字段定点 DeleteFile（不重建集合、不动真实归档）。
//
// e2e 起源判定（两源并集，均为候选、dry-run 可过目）：
//  1. data-e2e-*/bianque.db 的 bq_session.case_id——e2e 数据目录里的会话产出是
//     最硬的证据（飞轮归档文件名=case_id）；
//  2. 正文 mock 标记兜底——捕获未留 DB 的历史 mock 归档。
//
// 缺省 dry-run 只出清点报告；--apply 执行磁盘删除（--milvus-addr 非空时同步清
// Milvus；集合缺省 agentkit_knowledge）。
//
// 入口形态（批次三百五十六 cmd 入口收拢）：实现下沉为可导入包，Main(args) 返回
// 退出码；命令行面由 internal/tooling 族门面分发（bianque tool kbclean …）。
package kbclean

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/glebarez/sqlite"
	milvusClient "github.com/milvus-io/milvus-sdk-go/v2/client"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/kbgroup"
)

// mockMarkers 生成器固定话术（非泛词）——真实案例引用 mock 报告全文才会误中，
// 逐条收紧自「mock 模式」泛匹配（2026-10-01 收紧：样例核验生成器三句式+段头）。
var mockMarkers = []string{
	"mock 模式占位结论",
	"mock 模式固定回复",
	"[mock] 占位证据",
	"## mock-agent",
	"BQ_LLM_MOCK",
}

// Main 是命令行入口：解析参数并执行，返回进程退出码（0=成功，1=失败）。
//
// 参数面用独立 FlagSet 而非全局 flag——族门面把多个工具塞进同一个二进制，全局
// flag 集会让同名 flag 互相覆盖（flag redefined panic），且各工具的 flag 语义
// 互不相干。
func Main(args []string) int {
	fs := flag.NewFlagSet("kbclean", flag.ExitOnError)
	kbDir := fs.String("knowledge", "knowledge", "知识库根目录（cases/ 之下为归档）")
	dbGlob := fs.String("e2e-glob", "data-e2e-*/bianque.db", "e2e 数据库 glob（会话 case_id 采集源）")
	milvusAddr := fs.String("milvus-addr", "", "Milvus 地址（空=只清盘不清向量库），如 127.0.0.1:19530")
	collection := fs.String("collection", "agentkit_knowledge", "Milvus 集合名（缺省与平台一致）")
	apply := fs.Bool("apply", false, "执行清理（缺省 dry-run 只出清点报告）")
	dedupe := fs.Bool("dedupe", false, "知识组存量压缩模式：同用户输入（组键单源 internal/kbgroup）超 --keep 份删旧留新（缺省 dry-run）——215 实测 4441 份仅 259 组、>94% 索引行是重复副本挤占检索 topK（docs/RAG_ASSESSMENT_20261008.md）")
	keep := fs.Int("keep", 3, "--dedupe 模式每组保留的最新份数（mtime 序）")
	filesFrom := fs.String("files-from", "", "从清单文件恢复执行（每行一个 cases/ 相对路径；磁盘已删容忍，Milvus 照删）——清理中断续跑")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	// 知识组存量压缩（批次二百二十七）：写入侧飞轮饱和闸只止血不回收，超限存量
	// 在此按组清偿。与 e2e 清理模式互斥（判定轴不同：组键 vs 起源标记）。
	if *dedupe {
		if *filesFrom != "" {
			return fatal(fmt.Errorf("--dedupe 与 --files-from 互斥"))
		}
		if err := dedupeFlow(*kbDir, *keep, *apply, *milvusAddr, *collection); err != nil {
			return fatal(err)
		}
		return 0
	}

	// 断点续跑：磁盘阶段可能已在前次执行完成，仅剩 Milvus 欠账——按清单直接进入
	// 清理阶段，不重扫知识库（重扫会把已删文件误判为「无可清理」）。
	if *filesFrom != "" {
		raw, err := os.ReadFile(*filesFrom)
		if err != nil {
			return fatal(err)
		}
		var names []string
		for _, line := range strings.Split(string(raw), "\n") {
			if line = strings.TrimSpace(line); line != "" {
				names = append(names, line)
			}
		}
		fmt.Printf("续跑清单：%s → %d 项\n", *filesFrom, len(names))
		if !*apply {
			fmt.Println("dry-run：加 --apply 执行。")
			return 0
		}
		deleted := 0
		for _, name := range names {
			if err := os.Remove(filepath.Join(*kbDir, filepath.FromSlash(name))); err != nil && !os.IsNotExist(err) {
				fmt.Printf("  磁盘删除失败 %s: %v\n", name, err)
				continue
			}
			deleted++
		}
		fmt.Printf("磁盘阶段完成（容忍已删）：%d/%d\n", deleted, len(names))
		if *milvusAddr != "" {
			if err := milvusPurge(*milvusAddr, *collection, names); err != nil {
				return fatal(err)
			}
		}
		return 0
	}

	e2eCases, err := collectE2ECaseIDs(*dbGlob)
	if err != nil {
		return fatal(err)
	}
	fmt.Printf("e2e 数据源：%s → 采集到 %d 个 case_id\n", *dbGlob, len(e2eCases))

	files, stats, err := classify(*kbDir, e2eCases)
	if err != nil {
		return fatal(err)
	}
	fmt.Printf("知识库 %s/cases：e2e 起源 %d / mock 标记 %d / 保留 %d（共 %d）\n",
		*kbDir, stats.e2eOrigin, stats.mockMarked, stats.keep, stats.total)

	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		fmt.Printf("  %-6s %s\n", files[name], name)
	}
	if len(files) == 0 {
		fmt.Println("无可清理项。")
		return 0
	}
	if !*apply {
		fmt.Printf("\ndry-run：加 --apply 执行（磁盘删除 %d 个文件", len(files))
		if *milvusAddr != "" {
			fmt.Printf(" + Milvus %s 集合 %s 定点删除", *milvusAddr, *collection)
		}
		fmt.Println("）。")
		return 0
	}

	deleted := 0
	for _, name := range names {
		if err := os.Remove(filepath.Join(*kbDir, filepath.FromSlash(name))); err != nil {
			fmt.Printf("  磁盘删除失败 %s: %v\n", name, err)
			continue
		}
		deleted++
	}
	fmt.Printf("磁盘删除完成：%d/%d\n", deleted, len(names))
	if *milvusAddr != "" {
		if err := milvusPurge(*milvusAddr, *collection, names); err != nil {
			return fatal(err)
		}
	}
	return 0
}

// dedupeFlow 知识组存量压缩：组内 mtime 降序保留最新 --keep 份，其余删盘 + Milvus
// 定点删（复用 milvusPurge）。无组键（非案例格式）文件不参与。
func dedupeFlow(kbDir string, keepN int, apply bool, milvusAddr, collection string) error {
	casesDir := filepath.Join(kbDir, "cases")
	entries, err := os.ReadDir(casesDir)
	if err != nil {
		return fmt.Errorf("读 %s: %w", casesDir, err)
	}
	type entry struct {
		name string
		mod  time.Time
	}
	groups := map[string][]entry{}
	total := 0
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		total++
		key := kbgroup.KeyFromDoc(filepath.Join(casesDir, e.Name()))
		if key == "" {
			continue
		}
		mod := time.Time{}
		if info, ierr := e.Info(); ierr == nil {
			mod = info.ModTime()
		}
		groups[key] = append(groups[key], entry{e.Name(), mod})
	}
	var del []string
	overGroups := 0
	for _, es := range groups {
		if len(es) <= keepN {
			continue
		}
		overGroups++
		slices.SortFunc(es, func(a, b entry) int {
			if a.mod.After(b.mod) {
				return -1
			}
			if a.mod.Before(b.mod) {
				return 1
			}
			return 0
		})
		for _, e := range es[keepN:] {
			del = append(del, "cases/"+e.name)
		}
	}
	slices.Sort(del)
	fmt.Printf("知识库 %s/cases：%d 文件 / %d 组；超限组 %d（keep=%d），将清理 %d 份重复\n",
		kbDir, total, len(groups), overGroups, keepN, len(del))
	for _, n := range del {
		fmt.Printf("  %-6s %s\n", "dup", n)
	}
	if len(del) == 0 {
		fmt.Println("无超限重复。")
		return nil
	}
	if !apply {
		fmt.Printf("\ndry-run：加 --apply 执行（磁盘删除 %d 个文件", len(del))
		if milvusAddr != "" {
			fmt.Printf(" + Milvus %s 集合 %s 定点删除", milvusAddr, collection)
		}
		fmt.Println("）。")
		return nil
	}
	deleted := 0
	for _, name := range del {
		if err := os.Remove(filepath.Join(kbDir, filepath.FromSlash(name))); err != nil && !os.IsNotExist(err) {
			fmt.Printf("  磁盘删除失败 %s: %v\n", name, err)
			continue
		}
		deleted++
	}
	fmt.Printf("磁盘删除完成：%d/%d\n", deleted, len(del))
	if milvusAddr != "" {
		if err := milvusPurge(milvusAddr, collection, del); err != nil {
			return err
		}
	}
	return nil
}

// collectE2ECaseIDs 扫 e2e 数据库的 bq_session，采集 session_id 与 case_id 两口径
// （归档文件名=case_id；两口径都收防历史格式漂移）。
//
// 坏库容错（2026-10-20 实弹）：e2e 跑批中断会留下空/半初始化库（缺 bq_session 表），
// 一个坏库直接 return err 会让整轮清点 exit 1（实测 5 个坏库 → 整轮失败），
// 且失败信息完全不提真正原因。故单库读取失败一律打印跳过，不阻断整轮。
func collectE2ECaseIDs(glob string) (map[string]bool, error) {
	out := map[string]bool{}
	dbs, _ := filepath.Glob(glob)
	for _, dbPath := range dbs {
		db, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{Logger: logger.Discard})
		if err != nil {
			fmt.Printf("  跳过不可读库 %s: %v\n", dbPath, err)
			continue
		}
		var ids []string
		if err := db.Raw("SELECT session_id FROM bq_session UNION SELECT case_id FROM bq_session WHERE case_id != ''").Scan(&ids).Error; err != nil {
			fmt.Printf("  跳过表不可用的库 %s: %v\n", dbPath, err)
			closeDB(db)
			continue
		}
		closeDB(db)
		for _, id := range ids {
			if id != "" {
				out[id] = true
			}
		}
	}
	return out, nil
}

// closeDB 关掉 gorm 底层连接池（gorm.DB 本身无 Close 方法）。
func closeDB(db *gorm.DB) {
	if db == nil {
		return
	}
	if sqlDB, err := db.DB(); err == nil {
		_ = sqlDB.Close()
	}
}

func classify(kbDir string, e2eCases map[string]bool) (map[string]string, stats, error) {
	var st stats
	out := map[string]string{}
	casesDir := filepath.Join(kbDir, "cases")
	entries, err := os.ReadDir(casesDir)
	if err != nil {
		return nil, st, fmt.Errorf("读 %s: %w", casesDir, err)
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		st.total++
		id := strings.TrimSuffix(e.Name(), ".md")
		if e2eCases[id] {
			out["cases/"+e.Name()] = "e2e"
			st.e2eOrigin++
			continue
		}
		raw, err := os.ReadFile(filepath.Join(casesDir, e.Name()))
		if err != nil {
			continue
		}
		if hasMockMarker(string(raw)) {
			out["cases/"+e.Name()] = "mock"
			st.mockMarked++
			continue
		}
		st.keep++
	}
	return out, st, nil
}

func hasMockMarker(content string) bool {
	for _, m := range mockMarkers {
		if strings.Contains(content, m) {
			return true
		}
	}
	return false
}

// milvusPurge 按 file 字段批量表达式删除（`file in [...]` 分块直连 SDK——单条
// DeleteFile 走查询删除在万级条目下小时级，实弹在案；批量 expr 数十次调用收口）。
func milvusPurge(addr, collection string, files []string) error {
	if len(files) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	cli, err := milvusClient.NewClient(ctx, milvusClient.Config{Address: addr})
	if err != nil {
		return fmt.Errorf("连接 Milvus: %w", err)
	}
	defer func() { _ = cli.Close() }()
	const chunk = 500
	ok := 0
	for start := 0; start < len(files); start += chunk {
		end := min(start+chunk, len(files))
		quoted := make([]string, 0, end-start)
		for _, f := range files[start:end] {
			quoted = append(quoted, `"`+strings.ReplaceAll(f, `"`, `\"`)+`"`)
		}
		expr := fmt.Sprintf("file in [%s]", strings.Join(quoted, ","))
		if err := cli.Delete(ctx, collection, "", expr); err != nil {
			fmt.Printf("  Milvus 批量删除失败（%d 条，自 %s）: %v\n", end-start, files[start], err)
			continue
		}
		ok += end - start
	}
	fmt.Printf("Milvus 批量删除完成：%d/%d（集合 %s）\n", ok, len(files), collection)
	return nil
}

type stats struct {
	total, e2eOrigin, mockMarked, keep int
}

// fatal 打印错误并返回退出码 1。
//
// 为什么不 os.Exit：可导入包不能自行终结进程——族门面（internal/tooling）还要
// 收尾（如释放资源、汇总退出码），退出决策归调用方。
func fatal(err error) int {
	fmt.Fprintln(os.Stderr, "错误:", err)
	return 1
}
