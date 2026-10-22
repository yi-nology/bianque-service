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

// ── --status：v2 存量盘点 + 退役前置判定 ─────────────────────────────────

// v3Spec 一条已是图模型的模板 spec。
const v3Spec = `slug: workflow/custom/v3
version: 3
nodes:
  - {id: n1, type: agent, agent: specialists/memory-analysis, instruction: x}
edges: []
`

// TestChainMigrateStatusReportsV2Residue DB 侧还有 v2 模板 ⇒ 退役未就绪（非零退出）。
//
// 这是「v2 执行路径退役」的**闸门**：删 v2 路径前必须先迁完，否则用户自建模板会
// **静默失效**（解析失败的行被跳过+告警，不报错——工作流「悄悄不跑了」）。
func TestChainMigrateStatusReportsV2Residue(t *testing.T) {
	db := fixture(t)
	if code := runStatus(context.Background(), db); code != 1 {
		t.Fatalf("有 v2 模板时 status 应非零退出（退役未就绪），实际 %d", code)
	}
}

// TestChainMigrateStatusReadyWhenAllV3 全部迁完后 ⇒ 退役就绪（零退出）。
func TestChainMigrateStatusReadyWhenAllV3(t *testing.T) {
	db := fixture(t)
	if err := db.Model(&model.ChainTemplate{}).Where("id = ?", "cht-1").
		Update("spec", v3Spec).Error; err != nil {
		t.Fatalf("更新 spec 失败: %v", err)
	}
	if code := runStatus(context.Background(), db); code != 0 {
		t.Fatalf("无 v2 模板时 status 应零退出（退役就绪），实际 %d", code)
	}
}

// TestChainMigrateStatusCountsUnparsableAsV2 解析不了的 spec 计入 v2 残留
// （它要么是坏的 v2，要么是坏了的 v3——两种都得人工看，不能当"已迁移"）。
func TestChainMigrateStatusCountsUnparsableAsV2(t *testing.T) {
	db := fixture(t)
	if err := db.Model(&model.ChainTemplate{}).Where("id = ?", "cht-1").
		Update("spec", "::: 坏 YAML :::").Error; err != nil {
		t.Fatalf("更新 spec 失败: %v", err)
	}
	if code := runStatus(context.Background(), db); code != 1 {
		t.Fatalf("解析不了的 spec 应计入残留（非零退出），实际 %d", code)
	}
}
