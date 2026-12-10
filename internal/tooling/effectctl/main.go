// Package effectctl 是副作用队列死信的人工清单与重放工具（批次五百三十八）。
//
// 为什么需要它：死信行「留行不删」的用意是**可以重放**——只留行不给入口，它只是一块
// 墓碑。队列的自动重试到 MaxAttempts 就停（这是对的：不让一条坏行无限轰炸），人工重放
// 是那之后唯一的出口。
//
// 两种模式：
//   - 缺省 list：只读，列出死信行（id/kind/key/attempts/updated_at/last_error）；
//   - requeue：必须显式 --id 或 --all，且缺省 dry-run——加 --apply 才写库。
//
// 方言：--db 指 sqlite 文件（与 storage.sqlite.path 同义），--dsn 指 postgres DSN
// （与 storage.postgres.dsn 同义）；两者都空时用缺省 data/bianque.db。
package effectctl

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"

	"github.com/glebarez/sqlite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// idList 可重复的 --id（flag.Value）。
type idList []uint64

func (l *idList) String() string {
	parts := make([]string, 0, len(*l))
	for _, v := range *l {
		parts = append(parts, strconv.FormatUint(v, 10))
	}
	return strings.Join(parts, ",")
}

func (l *idList) Set(s string) error {
	n, err := strconv.ParseUint(strings.TrimSpace(s), 10, 64)
	if err != nil || n == 0 {
		return ekiterrors.Newf("id 必须是正整数: %q", s)
	}
	*l = append(*l, n)
	return nil
}

// Main 命令行入口：返回进程退出码（0=成功，1=执行失败，2=参数错误）。
func Main(args []string) int {
	sub := "list"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sub = args[0]
		args = args[1:]
	}
	if sub != "list" && sub != "requeue" {
		fmt.Fprintf(os.Stderr, "effectctl: 未知子命令 %q（支持 list / requeue）\n", sub)
		return 2
	}

	fs := flag.NewFlagSet("effectctl", flag.ContinueOnError)
	fs.SetOutput(io.Discard) // 解析错误由本函数统一打印，且不许 os.Exit（工具族共用一个二进制）
	dbPath := fs.String("db", "data/bianque.db", "sqlite 数据库路径（--dsn 非空时忽略）")
	dsn := fs.String("dsn", "", "postgres DSN（与 storage.postgres.dsn 同形）")
	limit := fs.Int("limit", 100, "list 最多列出的行数")
	var ids idList
	fs.Var(&ids, "id", "要重放的行 id（可重复；与 --all 互斥）")
	all := fs.Bool("all", false, "重放全部死信行（与 --id 互斥）")
	apply := fs.Bool("apply", false, "真正执行重放（缺省 dry-run 只打印将重放哪些行）")
	if err := fs.Parse(args); err != nil {
		fmt.Fprintf(os.Stderr, "effectctl: 参数错误: %v\n", err)
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "effectctl: 多余参数: %v\n", fs.Args())
		return 2
	}

	// 参数面先校验、再连库：选择器错了不该先去碰数据库。
	if sub == "requeue" {
		switch {
		case len(ids) > 0 && *all:
			fmt.Fprintln(os.Stderr, "effectctl: --id 与 --all 互斥：要么点名重放，要么显式全量")
			return 2
		case len(ids) == 0 && !*all:
			fmt.Fprintln(os.Stderr, "effectctl: 必须用 --id 点名（可重复）或 --all 显式全量——缺省不猜")
			return 2
		}
	}

	db, err := openDB(*dbPath, *dsn)
	if err != nil {
		return fatal(ekiterrors.Wrap(err, "打开数据库失败"))
	}
	ctx := context.Background()
	if sub == "list" {
		return runList(ctx, db, *limit)
	}
	return runRequeue(ctx, db, ids, *all, *apply)
}

func openDB(path, dsn string) (*gorm.DB, error) {
	if dsn != "" {
		return gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	}
	return gorm.Open(sqlite.Open(path), &gorm.Config{Logger: logger.Discard})
}

func runList(ctx context.Context, db *gorm.DB, limit int) int {
	rows, err := repo.ListDeadLetterEffects(ctx, db, nil, limit)
	if err != nil {
		return fatal(ekiterrors.Wrap(err, "读取死信行失败"))
	}
	if len(rows) == 0 {
		fmt.Println("没有死信行：bq_effect 里没有 not_before 到达死信哨兵的行。")
		return 0
	}
	fmt.Printf("%-8s %-10s %-44s %-9s %-20s %s\n", "ID", "KIND", "KEY", "ATTEMPTS", "UPDATED_AT", "LAST_ERROR")
	for _, r := range rows {
		fmt.Printf("%-8d %-10s %-44s %-9d %-20s %s\n",
			r.ID, r.Kind, clip(r.Key, 44), r.Attempts, r.UpdatedAt.Format("2006-01-02 15:04:05"), clip(r.LastError, 80))
	}
	fmt.Printf("\n合计 %d 条死信行：这些效果已被放弃（自动重试已到上限），可用 requeue 重放。\n", len(rows))
	return 0
}

func runRequeue(ctx context.Context, db *gorm.DB, ids idList, all, apply bool) int {
	var sel []uint64
	if len(ids) > 0 {
		sel = []uint64(ids)
	}
	// dry-run 与 apply 共用同一份候选清单：两边各查一次的话，两次之间新产生的死信会让
	// 「打印的」与「真重放的」不是同一批。
	cands, err := repo.ListDeadLetterEffects(ctx, db, sel, 0)
	if err != nil {
		return fatal(ekiterrors.Wrap(err, "读取死信行失败"))
	}
	if len(cands) == 0 {
		if all {
			fmt.Println("没有死信行可重放。")
		} else {
			fmt.Printf("指定的 %d 个 id 里没有死信行（在途/退避/不存在都不会被重放）。\n", len(ids))
		}
		return 0
	}
	if len(ids) > 0 && len(cands) != len(ids) {
		fmt.Printf("注意：%d 个 id 中有 %d 个不是死信行（在途/退避/不存在），不会被重放。\n",
			len(ids), len(ids)-len(cands))
	}
	if !apply {
		fmt.Println("将重放以下死信行（dry-run，未改动任何行；加 --apply 执行）：")
		for _, r := range cands {
			fmt.Printf("  id=%d kind=%s key=%s attempts=%d\n", r.ID, r.Kind, r.Key, r.Attempts)
		}
		return 0
	}
	now := time.Now()
	n, err := repo.RequeueDeadLetters(ctx, db, sel, now)
	if err != nil {
		return fatal(ekiterrors.Wrap(err, "重放失败"))
	}
	fmt.Printf("已重放 %d 条死信行：attempts 清零、not_before=%s。队列下一轮 poll 会重试。\n",
		n, now.Format("2006-01-02 15:04:05"))
	return 0
}

// clip 按 rune 截断（key/last_error 可能含中文，按字节截会切出半个字）。
func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

func fatal(err error) int {
	fmt.Fprintf(os.Stderr, "effectctl: %v\n", err)
	return 1
}
