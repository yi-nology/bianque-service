// run_migrate.go — `bianque migrate` 子命令（批次二百六十九，企业级 P0）：
// status/up/down 三动作，版本账本 bq_schema_migrations（框架见 internal/repo/migrate.go）。
// 部署机无 Go 工具链，CLI 随主二进制分发（markettool 子命令同款先例）。
// 升级/回滚剧本见 docs/UPGRADE_ROLLBACK_RUNBOOK.md。
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// migrateMain 子命令入口（返回进程退出码）。用法：
//
//	bianque migrate status [-env local]
//	bianque migrate up     [-env local]          # AutoMigrate 基线 + 全部编号迁移（幂等）
//	bianque migrate down   [-env local] [-to N]  # 逐笔回退（缺省 1 笔；-to 回退到版本 N 为止）
func migrateMain(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "用法: bianque migrate status|up|down [-env local] [-to N]")
		return 2
	}
	action, rest := args[0], args[1:]
	fs := flag.NewFlagSet("migrate", flag.ContinueOnError)
	env := fs.String("env", "local", "配置环境（etc/config-<env>.yaml）")
	to := fs.Int("to", 0, "down 目标版本（回退到该版本为止；0=单步回退一笔）")
	if err := fs.Parse(rest); err != nil {
		return 2
	}
	cfg, err := conf.LoadFrom(*env)
	if err != nil {
		fmt.Fprintf(os.Stderr, "配置加载失败: %v\n", err)
		return 1
	}
	db, err := repo.Open(cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "开库失败: %v\n", err)
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	// 账本表先行（幂等）：status/down 可在全新未迁移库上给出「全 pending」视图
	// 而非 no such table 报错——CLI 是检修工具，对空库要能说话。
	if err := db.AutoMigrate(&model.SchemaMigration{}); err != nil {
		fmt.Fprintf(os.Stderr, "账本表初始化失败: %v\n", err)
		return 1
	}

	switch action {
	case "status":
		rows, err := repo.MigrateStatus(ctx, db)
		if err != nil {
			fmt.Fprintf(os.Stderr, "账本读取失败: %v\n", err)
			return 1
		}
		fmt.Printf("%-8s %-40s %-10s %s\n", "VERSION", "NAME", "STATE", "APPLIED_AT")
		for _, r := range rows {
			state, at := "pending", "-"
			if r.Applied {
				state, at = "applied", r.AppliedAt.Format(time.RFC3339)
			}
			if r.Irreversible {
				state += " (irreversible)"
			}
			fmt.Printf("%-8d %-40s %-10s %s\n", r.Version, r.Name, state, at)
		}
		return 0
	case "up":
		if err := repo.Migrate(ctx, db); err != nil {
			fmt.Fprintf(os.Stderr, "迁移失败: %v\n", err)
			return 1
		}
		fmt.Println("迁移完成（AutoMigrate 基线 + 编号迁移全部应用）")
		return 0
	case "down":
		target := *to
		for {
			rows, err := repo.MigrateStatus(ctx, db)
			if err != nil {
				fmt.Fprintf(os.Stderr, "账本读取失败: %v\n", err)
				return 1
			}
			top := 0
			for _, r := range rows {
				if r.Applied && r.Version > top {
					top = r.Version
				}
			}
			if top == 0 || top <= target {
				fmt.Printf("回退完成（当前账本顶版本 %d，目标 %d）\n", top, target)
				return 0
			}
			if err := repo.MigrateDown(ctx, db); err != nil {
				fmt.Fprintf(os.Stderr, "回退版本 %d 失败: %v\n", top, err)
				return 1
			}
			fmt.Printf("已回退版本 %d\n", top)
		}
	default:
		fmt.Fprintf(os.Stderr, "未知动作 %q（status|up|down）\n", action)
		return 2
	}
}
