// 诊断包授权策略段（批次五百一十八）：版本如实上报 + 落后会话口径钉死。
package hostdiag

import (
	"context"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/policyver"
	"git.enjoye.top/enjoydream/bianque/internal/service/servicetest"
)

// TestPolicySectionUnassigned 未装配：如实报「没有登记过策略面」，不得伪造版本。
//
// 伪造（例如给个 "default" 或空串也算 assigned）会让「两机同版」的对比变成假绿，
// 而那正是这个段存在的意义。
func TestPolicySectionUnassigned(t *testing.T) {
	policyver.Reset()
	t.Cleanup(policyver.Reset)
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.Session{}); err != nil {
		t.Fatal(err)
	}
	sec := NewDiagSvc(db, "v").policySection(context.Background())

	if v, _ := sec["version"].(string); v != "" {
		t.Fatalf("未装配不应有版本号, got %q", v)
	}
	if assigned, _ := sec["assigned"].(bool); assigned {
		t.Fatal("未装配时 assigned 必须为 false")
	}
	if _, ok := sec["surfaces"]; ok {
		t.Fatal("未装配不该给出面摘要（没有面可摘）")
	}
	if _, ok := sec["stale_sessions"]; ok {
		t.Fatal("未装配不该给出落后计数（没有「当前版本」可比）")
	}
}

// TestPolicyStaleSessionsCounting 落后会话的**口径**：只数「终态 + 带版本 + 版本不同」。
//
// 三类必须排除，且每一类都单独有夹具（否则口径写错时用例可能仍然绿）：
//   - 运行中：本来就在旧策略下跑完，算进去会让数字恒为正（每改一次策略都在途一批）；
//   - 无版本：本列上线前的存量行，不是「落后」而是「没有版本」；
//   - 同版：正常收敛态。
func TestPolicyStaleSessionsCounting(t *testing.T) {
	const current = "cur0000000001"
	seed := []struct {
		id, status, ver string
	}{
		{"s-old-done", model.SessionSucceeded, "old0000000001"},      // 计
		{"s-old-cancelled", model.SessionCancelled, "old0000000002"}, // 计
		{"s-old-timedout", model.SessionTimedOut, "old0000000002"},   // 计
		{"s-old-running", model.SessionRunning, "old0000000001"},     // 不算：运行中
		{"s-no-version", model.SessionFailed, ""},                    // 不算：无版本
		{"s-current", model.SessionSucceeded, current},               // 不算：同版
	}
	want := int64(3)

	policyver.Reset()
	t.Cleanup(policyver.Reset)
	// 用一个能算出该版本的 Surface 装配（Set 会覆盖 current，故先构造再校核）。
	set := policyver.Set(policyver.Surface{Roles: map[string][]auth.Permission{"admin": {auth.PermAdminManage}}})
	if set.String() == current {
		t.Fatal("夹具版本不应与 Set 结果撞车")
	}
	// 用 Set 的真实结果作为「当前版本」，current 常量仅用于解释语义。
	cur := set.String()

	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.Session{}); err != nil {
		t.Fatal(err)
	}
	for _, s := range seed {
		ver := s.ver
		if s.id == "s-current" {
			ver = cur // 同版行要跟着真实当前版本走
		}
		row := &model.Session{SessionID: s.id, Status: s.status, PolicyVersion: ver}
		// 直插：repo.CreateSession 会给空版本补当前值，那样就造不出「无版本」夹具。
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("插入会话夹具 %s: %v", s.id, err)
		}
	}

	sec := NewDiagSvc(db, "v").policySection(context.Background())
	got, ok := sec["stale_sessions"].(int64)
	if !ok {
		t.Fatalf("stale_sessions 应为 int64: %#v", sec["stale_sessions"])
	}
	if got != want {
		t.Fatalf("落后会话口径不符: got %d want %d（运行中/无版本/同版三类必须排除）", got, want)
	}

	// 面摘要齐全（四块各有一项）——摘要不全会让「变了哪一块」在现场无法判断。
	surfaces, ok := sec["surfaces"].(map[string]any)
	if !ok {
		t.Fatalf("surfaces 缺失或类型不符: %#v", sec["surfaces"])
	}
	for _, k := range []string{"roles", "admission", "tenancy_rules", "guards"} {
		if _, ok := surfaces[k]; !ok {
			t.Fatalf("面摘要缺 %s", k)
		}
	}
}
