// 批666 reload 面接线：POST /experts/reload 在专家重载成功后同步插件登记对账——
// 退役 core 行（内嵌 seed 已不分发该包）当场清行 + 缺行/指纹自愈（fill/refresh 同在
// Reconcile），「reload 清行」承诺在 API 面落地（插件页「重载」按钮即此端点）。
// 夹具照抄 expert 包 svcFor（内存库 + 真实 seed 目录），seed 相对路径按本包 cwd 三级上溯。
package bianque

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service"
)

// TestReloadExpertsPrunesRetiredPack reload 端点端到端：退役 core 行（obs-insight，
// 批661 已不在内嵌 seed）在 reload 后被清行并透出 warn；顺带 fill 证明对账整链真跑
// （在册 core 包缺行被补上——手动放包目录后 reload 即出卡，不必等重启）。
func TestReloadExpertsPrunesRetiredPack(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.ExpertToggle{}, &model.McpToggle{}, &model.Plugin{}, &model.Event{}); err != nil {
		t.Fatal(err)
	}
	seedDir, err := filepath.Abs(filepath.Join("..", "..", "..", "internal", "agents", "seed"))
	if err != nil {
		t.Fatal(err)
	}
	// 判据前提（防漂移）：obs-insight 已退役不在 seed；os-basics 在册。
	if _, err := os.Stat(filepath.Join(seedDir, "obs-insight", "pack.yaml")); err == nil {
		t.Fatal("前提失效：obs-insight 又回内嵌 seed？清行判据钉的是它已退役（批661）")
	}
	if _, err := os.Stat(filepath.Join(seedDir, "os-basics", "pack.yaml")); err != nil {
		t.Fatal("前提失效：os-basics 不在内嵌 seed？fill 判据面漂移")
	}
	// 退役包登记行在位（= 批661 手工删行之前的状态）。
	if err := repo.UpsertPlugin(context.Background(), db, &model.Plugin{Name: "obs-insight",
		Source: agents.PackSourceCore, Version: "0.1.4", APIVersion: 1,
		Fingerprint: "b09bad8d5df1"}); err != nil {
		t.Fatal(err)
	}
	// 服务装配：与 svcFor 同款（bus/reload 钩子 nil；Reload 自身会 Store 新快照）。
	out, err := agents.LoadExperts(os.DirFS(seedDir), 8)
	if err != nil {
		t.Fatalf("seed 加载: %v", err)
	}
	store := &agents.SnapshotStore{}
	store.Store(&agents.Snapshot{Reg: out.Reg, Table: out.Table, Metas: out.Metas, Skills: out.Skills})
	svcExperts := service.NewExpertSvc(db, nil, store, seedDir, 8)
	svcPlugins := service.NewPluginSvc(db, store, seedDir)

	oldExperts, oldPlugins, oldAuthn := deps.Experts, deps.Plugins, deps.Authn
	deps.Experts, deps.Plugins, deps.Authn = svcExperts, svcPlugins, nil
	defer func() { deps.Experts, deps.Plugins, deps.Authn = oldExperts, oldPlugins, oldAuthn }()

	c := &app.RequestContext{}
	ReloadExperts(context.Background(), c)
	if got := c.Response.StatusCode(); got != 200 {
		t.Fatalf("reload 应 200, got %d body=%s", got, c.Response.Body())
	}
	body := string(c.Response.Body())
	// 清行透出：warn 指名退役包（用户在插件页重载即见，不必等重启）。
	if !strings.Contains(body, "已清除退役包登记行") || !strings.Contains(body, "obs-insight") {
		t.Fatalf("warn 应含退役包清行透出, body=%s", body)
	}
	// 行已清。
	row, err := repo.GetPlugin(context.Background(), db, "obs-insight")
	if err != nil {
		t.Fatal(err)
	}
	if row != nil {
		t.Fatal("reload 后退役 core 行不得残留")
	}
	// fill 顺带自愈：在册 core 包缺行被补上（对账整链真跑，不只 prune 分支）。
	if row, err := repo.GetPlugin(context.Background(), db, "os-basics"); err != nil || row == nil {
		t.Fatalf("fill 应补上在册包登记行, row=%v err=%v", row, err)
	}
}
