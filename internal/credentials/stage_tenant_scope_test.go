package credentials

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/oekit/gormx/tenant"
)

// 回归（2026-12-21 43 实弹）：批733 收编 gormx/tenant 后，后台 staging 裸 ctx 的
// tenant.FromContext 归一为 "default" ⇒ 谓词 creator='default' 把 admin 建的行全滤掉
// ⇒ 所有 stdio MCP server 的 credentials staging 空转（boot 的 credentials_staged
// 事件 staged:null、env_keys 空；zentao-mini get_products 报 unsupported protocol
// scheme ""）。Stager 两个宿主缝必须 tenant.WithoutScope。
func TestStageIgnoresCreatorTenantPredicate(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "t.db")))
	if err != nil {
		t.Fatalf("sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.Credential{}); err != nil {
		t.Fatal(err)
	}
	repo.EnableCreatorScope(db) // 生产同款：creator 强制谓词回调
	key, err := LoadMasterKey(strings.Repeat("ab", 32), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(db, key, loadBuiltin(t))
	ctx := context.Background()
	// gormx v0.22 起 ctx 无租户声明 fail-closed（ErrNoTenant），夹具建模改为显式
	// 桶：建行走 admin 桶（行 creator 显式 admin，回填不生效），读前提用显式 Default
	// 桶——语义与旧「裸 ctx=Default 桶」等价。
	if _, err := store.Create(tenant.NewContext(ctx, "admin"), "ssh", "host-01", map[string]string{
		"address": "10.1.1.39", "username": "ops", "private_key": "KP",
	}, nil, "global", "", "admin"); err != nil {
		t.Fatal(err)
	}
	// 夹具前提：Default 租户桶经谓词看不到 admin 行——若这步不成立说明
	// 夹具没走上生产同款谓词路径，回归就无意义。
	if rows, err := store.List(tenant.NewContext(ctx, tenant.Default)); err != nil || len(rows) != 0 {
		t.Fatalf("夹具前提失效：Default 桶应被 creator 谓词滤掉 admin 行，得到 %d（err=%v）", len(rows), err)
	}
	st, err := NewStager(loadBuiltin(t), store, filepath.Join(t.TempDir(), "run", "credentials"), "inst-a")
	if err != nil {
		t.Fatal(err)
	}
	out, err := st.Stage(ctx, "ask-ops", []string{"ssh:*"})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Staged) != 1 || len(out.Env) == 0 {
		t.Fatalf("Stager 应在 creator 谓词下仍能物化 admin 行（WithoutScope）：staged=%v env=%v", out.Staged, out.Env)
	}
	// 变更重放同口径（RestageBindings 走同一宿主缝）。
	if _, outs, failed := st.RestageBindings(ctx); failed["ask-ops"] != nil || len(outs["ask-ops"].Env) == 0 {
		t.Fatalf("RestageBindings 同须 WithoutScope：failed=%v", failed)
	}
}
