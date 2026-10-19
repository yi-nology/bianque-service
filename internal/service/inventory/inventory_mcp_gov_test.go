// MCP 治理写面测试（批次一百八十七）：激活位/凭证绑定 DB 覆盖——校验矩阵、落库、
// govApply 回调与事件、清单行透出。夹具仿 TestSetMCPServerEnabled（expert_svc_test.go）。
package inventory

import (
	"context"
	"encoding/json"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	servicetest "git.enjoye.top/enjoydream/bianque/internal/service/servicetest"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func strPtr(s string) *string { return &s }

func strSlicePtr(s []string) *[]string { return &s }

// govFixture 包声明条目（FromPack 硬关形态，EffectiveMCPServers 产物）+ conf 原生条目。
// govApply 桩仿组合根真实契约：读覆盖行→ApplyMCPOverlay→回写有效视图（清单行透出
// 依赖此后视图——只 stub 计数会假红）。
func govFixture(t *testing.T) (*InventorySvc, *gorm.DB, *int) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.McpToggle{}, &model.Plugin{}, &model.Event{}); err != nil {
		t.Fatal(err)
	}
	off := false
	mcpConf := map[string]conf.MCPServer{
		"gitlab-ops": {Command: []string{"tools"}, Enabled: &off, FromPack: "gitlab-ops", Credentials: []string{"gitlab:*"}},
		"sysprobe":   {Command: []string{"tools"}},
		"webmcp":     {URL: "http://x/mcp", FromPack: "web-ops", Enabled: &off},
	}
	// 空快照（MCPServers 只读 MCPDisabled/Plug 面；空 Reg 合法）
	reg, err := agents.NewRegistry(nil, 5)
	if err != nil {
		t.Fatal(err)
	}
	store := &agents.SnapshotStore{}
	store.Store(&agents.Snapshot{Reg: reg})
	inv := NewInventorySvc(store, mcpConf, ".", db, nil)
	inv.SetCredTypeOK(func(typ string) bool { return typ == "gitlab" || typ == "ssh" })
	applies := 0
	inv.SetGovApply(func(ctx context.Context) error {
		applies++
		rows, err := repo.ListMcpToggles(ctx, db)
		if err != nil {
			return err
		}
		overlay := map[string]agents.McpOverlay{}
		for _, tg := range rows {
			o := agents.McpOverlay{PackActivated: tg.PackActivated}
			if tg.CredsOverride != "" {
				var refs []string
				if json.Unmarshal([]byte(tg.CredsOverride), &refs) == nil && len(refs) > 0 {
					o.CredsOverride = refs
				}
			}
			overlay[tg.Server] = o
		}
		inv.SetMCPConf(agents.ApplyMCPOverlay(mcpConf, overlay))
		return nil
	})
	inv.SetResync(func() error { return nil })
	return inv, db, &applies
}

func TestMcpGovernanceValidation(t *testing.T) {
	inv, _, applies := govFixture(t)
	ctx := context.Background()
	cases := []struct {
		name   string
		server string
		u      McpGovernanceUpdate
	}{
		{"未知server", "ghost", McpGovernanceUpdate{Activated: servicetest.BoolPtr(true)}},
		{"conf原生激活", "sysprobe", McpGovernanceUpdate{Activated: servicetest.BoolPtr(true)}},
		{"url传输带绑定", "webmcp", McpGovernanceUpdate{Credentials: strSlicePtr([]string{"gitlab:*"})}},
		{"未声明类型", "gitlab-ops", McpGovernanceUpdate{Credentials: strSlicePtr([]string{"ghost:*"})}},
	}
	for _, c := range cases {
		if err := inv.SetMCPServerGovernance(ctx, c.server, c.u, "tester"); err == nil {
			t.Fatalf("%s: 应拒绝", c.name)
		}
	}
	if *applies != 0 {
		t.Fatalf("校验失败路径不得触发 govApply: %d", *applies)
	}
}

func TestMcpGovernanceActivate(t *testing.T) {
	inv, db, applies := govFixture(t)
	ctx := context.Background()
	if err := inv.SetMCPServerGovernance(ctx, "gitlab-ops", McpGovernanceUpdate{Activated: servicetest.BoolPtr(true)}, "tester"); err != nil {
		t.Fatal(err)
	}
	row, err := repo.GetMcpToggle(ctx, db, "gitlab-ops")
	if err != nil || row == nil {
		t.Fatalf("行未落库: %v", err)
	}
	if !row.PackActivated {
		t.Fatal("激活位未落库")
	}
	if *applies != 1 {
		t.Fatalf("govApply 应被调一次: %d", *applies)
	}
	// 清单行透出激活态
	rows, _ := inv.MCPServers(ctx)
	for _, r := range rows {
		if r.Name == "gitlab-ops" {
			if !r.PackActivated || r.FromPack != "gitlab-ops" {
				t.Fatalf("清单行透出缺失: %+v", r)
			}
		}
	}
	// 关激活
	if err := inv.SetMCPServerGovernance(ctx, "gitlab-ops", McpGovernanceUpdate{Activated: servicetest.BoolPtr(false)}, "tester"); err != nil {
		t.Fatal(err)
	}
	row, _ = repo.GetMcpToggle(ctx, db, "gitlab-ops")
	if row.PackActivated {
		t.Fatal("关激活未落库（零值必须可写回——Upsert 全列写回归）")
	}
}

func TestMcpGovernanceCredentials(t *testing.T) {
	inv, db, _ := govFixture(t)
	ctx := context.Background()
	if err := inv.SetMCPServerGovernance(ctx, "gitlab-ops",
		McpGovernanceUpdate{Credentials: strSlicePtr([]string{"gitlab:prod", "ssh:bare"})}, "tester"); err != nil {
		t.Fatal(err)
	}
	row, _ := repo.GetMcpToggle(ctx, db, "gitlab-ops")
	var refs []string
	if err := json.Unmarshal([]byte(row.CredsOverride), &refs); err != nil {
		t.Fatalf("绑定覆盖未按 JSON 落库: %v", err)
	}
	if len(refs) != 2 || refs[0] != "gitlab:prod" {
		t.Fatalf("绑定内容不符: %v", refs)
	}
	// 清单行透出覆盖态
	rows, _ := inv.MCPServers(ctx)
	for _, r := range rows {
		if r.Name == "gitlab-ops" {
			if !r.CredsOverridden || len(r.Credentials) != 2 {
				t.Fatalf("清单行绑定透出缺失: %+v", r)
			}
		}
	}
	// 撤覆盖回定义
	if err := inv.SetMCPServerGovernance(ctx, "gitlab-ops", McpGovernanceUpdate{ClearCredentials: true}, "tester"); err != nil {
		t.Fatal(err)
	}
	row, _ = repo.GetMcpToggle(ctx, db, "gitlab-ops")
	if row.CredsOverride != "" {
		t.Fatalf("撤覆盖未回空: %q", row.CredsOverride)
	}
}

func TestMcpGovernanceEventEmitted(t *testing.T) {
	inv, db, _ := govFixture(t)
	ctx := context.Background()
	if err := inv.SetMCPServerGovernance(ctx, "gitlab-ops", McpGovernanceUpdate{Activated: servicetest.BoolPtr(true)}, "tester"); err != nil {
		t.Fatal(err)
	}
	var n int64
	db.WithContext(ctx).Model(&model.Event{}).Where("type = ?", "mcp_governance").Count(&n)
	if n == 0 {
		t.Fatal("mcp_governance 事件未落库")
	}
}
