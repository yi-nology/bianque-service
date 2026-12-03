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
	status := fs.Bool("status", false, "只盘点 v2 存量并给出「v2 执行路径退役前置」判定")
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
	if *status {
		return runStatus(context.Background(), db)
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
		def, err := agents.ParseChainDefYAML([]byte(r.Spec))
		if err == nil && def.IsGraph() {
			// v3 模板：幂等重写 legacy 变量（早期 v3 模板可能还带 {{input}} 等）。
			changed, unresolved := agents.RewriteLegacyVars(def.Graph)
			if len(unresolved) > 0 {
				failed++
				fmt.Printf("✗ %s：legacy 变量无法自动迁移（不改写）：%s\n", r.Slug, strings.Join(unresolved, "；"))
				continue
			}
			if !changed {
				skipped++
				fmt.Printf("· %s：已是 v3 图模型且无 legacy 变量，跳过\n", r.Slug)
				continue
			}
			raw, merr := yaml.Marshal(def.Graph)
			if merr != nil {
				failed++
				fmt.Printf("✗ %s：序列化失败：%v\n", r.Slug, merr)
				continue
			}
			migrated++
			fmt.Printf("→ %s：v3 图 legacy 变量已改写（%d 节点）\n", r.Slug, len(def.Graph.Nodes))
			if apply {
				if uerr := db.Model(&model.ChainTemplate{}).Where("id = ?", r.ID).
					Update("spec", string(raw)).Error; uerr != nil {
					failed++
					fmt.Printf("✗ %s：写库失败：%v\n", r.Slug, uerr)
				}
			}
			continue
		}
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

// runStatus v2 存量盘点 + 「v2 解析面退役前置」判定。
//
// 为什么要有这个面：**退役 v2 解析/校验面的前提是「DB 侧没有 v2 模板了」**——
// 而这个前提**不在代码里、不在文档里**，只在运行库的状态里 ⇒ 靠人记必然漏。
// 本命令把它变成**可查、可判**的事实：
//
//   - DB 侧还有 v2 模板 ⇒ 退役未就绪（模板是用户自建内容，删 v2 解析面会让
//     迁移器失去输入——存量模板连「迁成 v3」这条路都没了）；
//   - DB 侧 v2 = 0 ⇒ 解析面退役就绪（chain_v2 解析/校验 + 本迁移器可一并退役）。
//
// ⚠️ 现状（批715 复核）：**v2 执行路径已在批418 退役**——RunPackChain 对 v2
// 链响亮失败（chain_v2_retire_test 钉判据），execChainSteps 已不存在；本工具
// 早前注释里的「下一批可删 execChainSteps/ChainStep 树面」清单已过时。剩余
// v2 面=解析/校验面（chain_v2.go）+ 迁移器本身，且 ChainStep 类型被 v3 图
// 执行器复用为节点形状（graph_exec GraphNodeToStep）——**不是纯 v2 面，不随
// 解析面退役删除**。
//
// 包侧不在阻塞面：v2 包链在**装载期自动迁移**成图（internal/agents/packs_load.go），
// 且仓内可提交的 chain.yaml 由 guardcheck 的 chain-spec-v3 规则强制 v3。
func runStatus(ctx context.Context, db *gorm.DB) int {
	var rows []model.ChainTemplate
	if err := db.Find(&rows).Error; err != nil {
		fmt.Fprintf(os.Stderr, "读链模板失败: %v\n", err)
		return 1
	}
	var v2, v3 int
	var v2Slugs []string
	for _, r := range rows {
		def, err := agents.ParseChainDefYAML([]byte(r.Spec))
		if err != nil {
			v2++ // 解析不了的行按 v2 计（退役前必须人工看：它要么已被迁成 v3 但坏了，要么是 v2）
			v2Slugs = append(v2Slugs, r.Slug+"（解析失败：不可自动迁移，需人工处理）")
			continue
		}
		if def.IsGraph() {
			v3++
			continue
		}
		v2++
		v2Slugs = append(v2Slugs, r.Slug)
	}
	fmt.Println("=== 工作流编排 v2 存量盘点 ===")
	fmt.Printf("DB 侧（bq_chain_template）：v3 图模型 %d 条 / v2 树模型 %d 条\n", v3, v2)
	for _, s := range v2Slugs {
		fmt.Printf("  v2 待迁：%s\n", s)
	}
	fmt.Println()
	fmt.Println("=== v2 解析面退役前置（执行面已于批418 退役）===")
	if v2 == 0 {
		fmt.Println("✅ DB 侧无 v2 模板 ⇒ 解析面退役就绪（chain_v2 解析/校验 + 本迁移器可一并退役）")
		return 0
	}
	fmt.Printf("❌ DB 侧仍有 %d 条 v2 模板 ⇒ 解析面退役未就绪\n", v2)
	fmt.Println("   迁移命令：bianque tool chain-migrate --apply")
	fmt.Println("   （迁移器靠 v2 解析面输入：模板没迁完就删解析面，存量模板连「迁成 v3」的路都没了）")
	return 1
}

// countTreeSteps v2 树的扁平节点数（清点用）。
func countTreeSteps(def *agents.ChainDef) int {
	n := 0
	agents.WalkChainSteps(def.Steps, func(agents.ChainStep) { n++ })
	return n
}
