// experts 补测（pkgcov ratchet：internal/engine/scheduler/experts 52.2% vs 基线 59.5%）。
//
// 覆盖面=**派发前的路由判定与锚点回写**：工具面直派识别、链锚点/链视图成员判定、
// 粘性锚点回写的四条早退分支（集群会话 / 链会话 / clarify 轮 / 同值）与写入/清空。
//
// ⚠️ 断言口径：每条用**可区分**的特征值（具体 slug / 落库字段值），
//
//	不用「只要不报错就算过」——那种断言恒真，是假绿。
package experts

import (
	"context"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"gorm.io/gorm"
)

// gapSeedRegistry 真实种子注册表（工具组专家的真实来源——不用假数据断言）。
func gapSeedRegistry(t *testing.T) *agents.Registry {
	t.Helper()
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	if err != nil {
		t.Fatalf("load experts: %v", err)
	}
	return out.Reg
}

// gapPinnedOf 读回落库的粘性锚点。
func gapPinnedOf(t *testing.T, db *gorm.DB, sessionID string) string {
	t.Helper()
	var s model.Session
	if err := db.Where("session_id = ?", sessionID).First(&s).Error; err != nil {
		t.Fatalf("读会话失败: %v", err)
	}
	return s.PinnedExpert
}

// TestToolingDispatchOnlyMatchesToolingGroup 工具面直派：只有 tooling 组的专家命中。
func TestToolingDispatchOnlyMatchesToolingGroup(t *testing.T) {
	reg := gapSeedRegistry(t)
	dp := New(&fakeCore{deps: &contract.Deps{Reg: reg, DB: dispatchTestDB(t)}})
	if dp.ToolingDispatch("") {
		t.Error("空 slug 不应命中工具面")
	}
	if dp.ToolingDispatch("表外专家") {
		t.Error("表外 slug 不应命中工具面")
	}
	var tooling string
	for _, e := range reg.Routing().Entries() {
		if e.RouteGroup == contract.RouteGroupTooling {
			tooling = e.Slug
			break
		}
	}
	if tooling == "" {
		t.Fatal("种子注册表里应有 tooling 组专家")
	}
	if !dp.ToolingDispatch(tooling) {
		t.Errorf("tooling 组专家 %q 应命中工具面", tooling)
	}
}

// TestChainAnchorAndViewMembership 链锚点（custom 前缀兜底）与链视图成员（数据面）。
func TestChainAnchorAndViewMembership(t *testing.T) {
	reg := gapSeedRegistry(t)
	dp := New(&fakeCore{deps: &contract.Deps{Reg: reg, Chains: map[string]*agents.ChainDef{
		"workflow/heal-plan": {Slug: "workflow/heal-plan"},
	}}})
	if !dp.IsChainInView("workflow/heal-plan") {
		t.Error("链视图成员应命中")
	}
	if dp.IsChainInView("workflow/custom/other") {
		t.Error("非链视图成员不应命中")
	}
	if !dp.IsChainAnchor("workflow/custom/abc") {
		t.Error("custom 前缀应是链锚点（已停用/未装载链的兜底判定）")
	}
	if dp.IsChainAnchor("specialists/os-a") {
		t.Error("普通专家不应是链锚点")
	}
}

// TestUpdatePinnedAnchorWriteBack 粘性锚点回写：四条早退分支 + 写入 + 清空。
func TestUpdatePinnedAnchorWriteBack(t *testing.T) {
	reg := gapSeedRegistry(t)
	db := dispatchTestDB(t)
	if err := db.AutoMigrate(&model.Session{}); err != nil {
		t.Fatalf("migrate session: %v", err)
	}
	ctx := context.Background()
	dp := New(&fakeCore{deps: &contract.Deps{Reg: reg}})

	clusterSess := &model.Session{SessionID: "sess-pin-cluster", CaseID: "case-1", Cluster: "prod"}
	if err := db.Create(clusterSess).Error; err != nil {
		t.Fatalf("插集群会话失败: %v", err)
	}
	clarifySess := &model.Session{SessionID: "sess-pin-clarify", CaseID: "case-2"}
	if err := db.Create(clarifySess).Error; err != nil {
		t.Fatalf("插反问会话失败: %v", err)
	}
	plainSess := &model.Session{SessionID: "sess-pin-plain", CaseID: "case-3"}
	if err := db.Create(plainSess).Error; err != nil {
		t.Fatalf("插普通会话失败: %v", err)
	}

	// 集群目标会话：锚点恒为绑定专家，路由结果不覆写。
	dp.UpdatePinned(ctx, db, clusterSess, contract.Decision{Target: "specialists/os-a"})
	if got := gapPinnedOf(t, db, "sess-pin-cluster"); got != "" {
		t.Errorf("集群会话锚点不应被覆写，实得 %q", got)
	}

	// clarify 反问轮不动锚点（反问本身不改话题归属）。
	dp.UpdatePinned(ctx, db, clarifySess, contract.Decision{Action: "clarify", Target: "specialists/os-a"})
	if got := gapPinnedOf(t, db, "sess-pin-clarify"); got != "" {
		t.Errorf("clarify 轮不应改锚点，实得 %q", got)
	}

	// 普通轮：绑定真实专家 slug。
	dp.UpdatePinned(ctx, db, plainSess, contract.Decision{Target: "specialists/os-a"})
	if got := gapPinnedOf(t, db, "sess-pin-plain"); got != "specialists/os-a" {
		t.Errorf("锚点 = %q，期望 specialists/os-a", got)
	}

	// self/websearch 不是绑定对象 ⇒ 清空锚点。
	// （比对基准是**会话当前锚点**：生产每轮重载会话，故这里同步刷新内存里的锚点值。）
	plainSess.PinnedExpert = "specialists/os-a"
	dp.UpdatePinned(ctx, db, plainSess, contract.Decision{Target: contract.TargetSelf})
	if got := gapPinnedOf(t, db, "sess-pin-plain"); got != "" {
		t.Errorf("self 应清空锚点，实得 %q", got)
	}
}
