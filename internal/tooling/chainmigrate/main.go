// Package chainmigrate 是 bq-chainmigrate 链模板模型迁移工具的可导入实现。
//
// 背景（spec 2026-10-22-workflow-orchestration-v3-design §5.9）：工作流编排从
// **v2 树模型**（嵌套 steps）换代到 **v3 图模型**（nodes + edges）。链模板是
// **用户自建内容**（不是代码），改代码不会自动兼容——存量模板必须被显式转换。
//
// 工具做三件事：
//  1. 读出全部链模板，逐条按 v2→v3 规则转换（转换规则在 internal/agents，
//     与引擎共用一条法律）；
//  2. 转换结果过图级校验（agents.ValidateGraph）——**不自洽的结果一律不写库**；
//  3. 写回（--apply）。
//
// 缺省 dry-run：只出清点报告（哪些会迁、迁成什么样、哪些迁不了），不写库。
// 幂等：已是 v3 的模板原样跳过，可安全重跑。
//
// 用法:
//
//	bianque tool chainmigrate --apply
//	go run ./cmd/tool chainmigrate --apply
//
// 退出码：0=成功（含 dry-run）；1=有模板迁不了或写库失败。
package chainmigrate

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// Main 工具入口（返回退出码）。
func Main(args []string) int {
	fs := flag.NewFlagSet("chainmigrate", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	apply := fs.Bool("apply", false, "真正写库（缺省只出清点报告）")
	env := fs.String("env", "", "配置环境名（缺省走 conf.Load 的默认）")
	dbPath := fs.String("db", "", "直接指定 SQLite 库路径（覆盖配置；PG 部署不适用）")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg, err := loadConf(*env, *dbPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "加载配置失败: %v\n", err)
		return 1
	}
	db, err := repo.Open(cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "开库失败: %v\n", err)
		return 1
	}
	return run(context.Background(), db, *apply)
}

// loadConf 装载配置（--db 覆盖 SQLite 路径）。
func loadConf(env, dbPath string) (*conf.Config, error) {
	var cfg *conf.Config
	var err error
	if env != "" {
		cfg, err = conf.LoadFrom(env)
	} else {
		cfg, err = conf.Load()
	}
	if err != nil {
		return nil, err
	}
	if dbPath != "" {
		cfg.Storage.Mode = "sqlite"
		cfg.Storage.SQLite.Path = dbPath
	}
	return cfg, nil
}

// run 迁移主流程。
func run(ctx context.Context, db *gorm.DB, apply bool) int {
	var rows []model.ChainTemplate
	if err := db.Find(&rows).Error; err != nil {
		fmt.Fprintf(os.Stderr, "读链模板失败: %v\n", err)
		return 1
	}
	if len(rows) == 0 {
		fmt.Println("没有链模板，无需迁移。")
		return 0
	}
	var migrated, skipped, failed int
	for _, r := range rows {
		// 已是图模型 ⇒ 幂等跳过。
		if def, err := agents.ParseChainDefYAML([]byte(r.Spec)); err == nil && def.IsGraph() {
			skipped++
			fmt.Printf("· %s：已是 v3 图模型，跳过\n", r.Slug)
			continue
		}
		def, err := agents.ParseChainDefYAML([]byte(r.Spec))
		if err != nil {
			failed++
			fmt.Printf("✗ %s：解析失败（不迁）：%v\n", r.Slug, err)
			continue
		}
		g, probs := agents.MigrateChainToGraph(def)
		if len(probs) > 0 {
			failed++
			fmt.Printf("✗ %s：迁移未通过（不迁）：%s\n", r.Slug, strings.Join(probs, "；"))
			continue
		}
		raw, err := yaml.Marshal(g)
		if err != nil {
			failed++
			fmt.Printf("✗ %s：序列化失败（不迁）：%v\n", r.Slug, err)
			continue
		}
		// 回读自检：写库前确认写出去的东西能被解析回同一张图（防止序列化丢字段）。
		back, err := agents.ParseChainDefYAML(raw)
		if err != nil || back == nil || back.Graph == nil ||
			len(back.Graph.Nodes) != len(g.Nodes) || len(back.Graph.Edges) != len(g.Edges) {
			failed++
			fmt.Printf("✗ %s：迁移结果回读自检不通过（不迁）\n", r.Slug)
			continue
		}
		migrated++
		fmt.Printf("→ %s：v2 树 %d 步 → v3 图 %d 节点 %d 边\n",
			r.Slug, countTreeSteps(def), len(g.Nodes), len(g.Edges))
		if !apply {
			fmt.Printf("    （dry-run：未写库）\n")
			continue
		}
		if err := db.Model(&model.ChainTemplate{}).Where("id = ?", r.ID).
			Update("spec", string(raw)).Error; err != nil {
			failed++
			fmt.Printf("✗ %s：写库失败：%v\n", r.Slug, err)
			continue
		}
		fmt.Printf("    已写库\n")
	}
	fmt.Printf("\n合计：待迁/已迁 %d，已是 v3 跳过 %d，失败 %d（apply=%v）\n",
		migrated, skipped, failed, apply)
	if failed > 0 {
		return 1
	}
	return 0
}

// countTreeSteps v2 树的扁平节点数（清点用）。
func countTreeSteps(def *agents.ChainDef) int {
	n := 0
	agents.WalkChainSteps(def.Steps, func(agents.ChainStep) { n++ })
	return n
}
