package chainmigrate

// 链模板模型迁移工具的端到端判据（spec 2026-10-22 §5.9）。
//
// 判据盯三件事：①迁移前**不动库**（dry-run）；②迁移后可被引擎解析回图模型；
// ③幂等（重跑不重复改、不报错）。

import (
	"context"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

const v2Spec = `slug: workflow/custom/demo
name: demo
steps:
  - agent: specialists/io-analysis
    instruction: "分析 {{input}}"
  - type: condition
    when: {field: confidence, op: eq, value: low}
    then:
      - type: approval
        prompt: "继续？"
    else: []
  - type: notify
    message: "完成"
`

func fixture(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("开库失败: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.ChainTemplate{}); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	row := &model.ChainTemplate{
		ID: "cht-1", Slug: "workflow/custom/demo", Name: "demo",
		Spec: []byte(v2Spec), Enabled: true, TeamID: "t1", CreatedBy: "admin",
	}
	if err := db.Create(row).Error; err != nil {
		t.Fatalf("造模板失败: %v", err)
	}
	return db
}

func readSpec(t *testing.T, db *gorm.DB) string {
	t.Helper()
	var row model.ChainTemplate
	if err := db.Where("id = ?", "cht-1").First(&row).Error; err != nil {
		t.Fatalf("读模板失败: %v", err)
	}
	return string(row.Spec)
}

// TestChainMigrateDryRunKeepsDB dry-run 不写库。
func TestChainMigrateDryRunKeepsDB(t *testing.T) {
	db := fixture(t)
	if code := run(context.Background(), db, false); code != 0 {
		t.Fatalf("dry-run 应成功，实际退出码 %d", code)
	}
	if got := readSpec(t, db); got != v2Spec {
		t.Fatalf("dry-run 不应改库，实际 spec 已变: %q", got)
	}
}

// TestChainMigrateApplyWritesGraph apply 后库里是 v3 图模型，且能解析回图。
func TestChainMigrateApplyWritesGraph(t *testing.T) {
	db := fixture(t)
	if code := run(context.Background(), db, true); code != 0 {
		t.Fatalf("apply 应成功，实际退出码 %d", code)
	}
	spec := readSpec(t, db)
	def, err := agents.ParseChainDefYAML([]byte(spec))
	if err != nil {
		t.Fatalf("迁移后 spec 应可解析: %v", err)
	}
	if !def.IsGraph() {
		t.Fatalf("迁移后应是 v3 图模型")
	}
	// 4 个节点：agent + condition + then 分支的 approval + 收尾 notify。
	if len(def.Graph.Nodes) != 4 {
		t.Fatalf("应迁出 4 个节点，实际 %d", len(def.Graph.Nodes))
	}
	// 引擎侧口径：图必须自洽（过图级校验）。
	if probs := agents.ValidateGraph(def.Graph); len(probs) > 0 {
		t.Fatalf("迁移结果应通过图级校验: %v", probs)
	}
}

// TestChainMigrateIsIdempotent 幂等：再跑一次不报错、spec 不变。
func TestChainMigrateIsIdempotent(t *testing.T) {
	db := fixture(t)
	if code := run(context.Background(), db, true); code != 0 {
		t.Fatalf("首次 apply 应成功，实际 %d", code)
	}
	first := readSpec(t, db)
	if code := run(context.Background(), db, true); code != 0 {
		t.Fatalf("二次 apply 应成功（幂等），实际 %d", code)
	}
	if second := readSpec(t, db); second != first {
		t.Fatalf("幂等重跑后 spec 应逐字不变:\n%s\n---\n%s", first, second)
	}
}
