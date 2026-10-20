package credential

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/credentials"
	model "git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	identity "git.enjoye.top/enjoydream/bianque/internal/service/identity"
	"github.com/glebarez/sqlite"
	"github.com/yi-nology/agent-harness/eventbus"
	"gorm.io/gorm"
)

func newCredSvc(t *testing.T) (*CredentialSvc, *gorm.DB, *eventbus.Bus) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "t.db")))
	if err != nil {
		t.Fatalf("sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.Credential{}, &model.Event{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	reg, errs := credentials.NewRegistry()
	if len(errs) != 0 {
		t.Fatalf("registry: %v", errs)
	}
	key, err := credentials.LoadMasterKey(strings.Repeat("ab", 32), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	bus := eventbus.New()
	store := credentials.NewStore(db, key, reg)
	return NewCredentialSvc(db, bus, reg, store, key, nil), db, bus
}

func TestCredentialSvcCreateAndAudit(t *testing.T) {
	svc, db, _ := newCredSvc(t)
	// 预算 30s（原 5s）：本组用例是 sqlite 支撑的 DB 用例，-race 下全量并行
	// 单例可跑 12s+（实测 make race 全量时 5s 预算被打穿 → 用例假红；
	// 单独跑必绿）。预算是**兜挂死**的，不是断言时序的——给足 race 插桩开销。
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	row, err := svc.Create(ctx, "ssh", "kylin-39", map[string]string{"address": "10.1.1.39", "username": "ops"}, nil, "tester", "", "", adminViewerOf())
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if row.Name != "kylin-39" || !row.Enabled {
		t.Fatalf("行形态异常: %+v", row)
	}
	// 审计事件落库
	events, err := repo.ListAuditEvents(ctx, db, "credential_", 10, 0)
	if err != nil || len(events) != 1 || events[0].Type != "credential_created" {
		t.Fatalf("审计事件异常: %v %v", err, events)
	}
	// 重名 → ErrDuplicate（handler 映射 409）
	if _, err := svc.Create(ctx, "ssh", "kylin-39", map[string]string{"address": "x", "username": "y"}, nil, "t", "", "", adminViewerOf()); !errors.Is(err, credentials.ErrDuplicate) {
		t.Fatalf("应 ErrDuplicate: %v", err)
	}
	// 未知类型上抛
	if _, err := svc.Create(ctx, "mysql", "m1", map[string]string{}, nil, "t", "", "", adminViewerOf()); err == nil {
		t.Fatal("未知类型应报错")
	}
}

func TestCredentialSvcTestDegrades(t *testing.T) {
	svc, db, _ := newCredSvc(t)
	// 预算 30s（原 5s）：本组用例是 sqlite 支撑的 DB 用例，-race 下全量并行
	// 单例可跑 12s+（实测 make race 全量时 5s 预算被打穿 → 用例假红；
	// 单独跑必绿）。预算是**兜挂死**的，不是断言时序的——给足 race 插桩开销。
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if _, err := svc.Create(ctx, "ssh", "kylin-39", map[string]string{"address": "10.1.1.39", "username": "ops"}, nil, "t", "", "", adminViewerOf()); err != nil {
		t.Fatal(err)
	}
	// pool=nil：ssh 可测试但设施不可用 → Supported=true, OK=false
	res, err := svc.Test(ctx, "kylin-39", "t")
	if err != nil || !res.Supported || res.OK || res.Reason == "" {
		t.Fatalf("nil pool 降级异常: %+v %v", res, err)
	}
	// kubeconfig：2026-09-21 起类型声明了 HTTP 测试（${kubeconfig_server} 自动提取）——
	// fixture 的 kubeconfig 无合法 server → Supported=true, OK=false（探测不可达，留痕）。
	if _, err := svc.Create(ctx, "kubeconfig", "prod", map[string]string{"kubeconfig": "k"}, nil, "t", "", "", adminViewerOf()); err != nil {
		t.Fatal(err)
	}
	res2, err := svc.Test(ctx, "prod", "t")
	if err != nil || !res2.Supported || res2.OK || res2.Reason == "" {
		t.Fatalf("kubeconfig 可达性测试降级异常: %+v %v", res2, err)
	}
	events, _ := repo.ListAuditEvents(ctx, db, "credential_tested", 10, 0)
	if len(events) != 2 {
		t.Fatalf("tested 事件数 = %d（ssh + kubeconfig 各一条）", len(events))
	}
}

func TestCredentialSvcDeleteStagedHint(t *testing.T) {
	svc, db, _ := newCredSvc(t)
	// 预算 30s（原 5s）：本组用例是 sqlite 支撑的 DB 用例，-race 下全量并行
	// 单例可跑 12s+（实测 make race 全量时 5s 预算被打穿 → 用例假红；
	// 单独跑必绿）。预算是**兜挂死**的，不是断言时序的——给足 race 插桩开销。
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if _, err := svc.Create(ctx, "ssh", "kylin-39", map[string]string{"address": "10.1.1.39", "username": "ops"}, nil, "t", "", "", adminViewerOf()); err != nil {
		t.Fatal(err)
	}
	// 未装配 Stager：staged_servers 为空但不报错
	staged, err := svc.Delete(ctx, "kylin-39", "t")
	if err != nil || len(staged) != 0 {
		t.Fatalf("delete: %v %v", staged, err)
	}
	events, _ := repo.ListAuditEvents(ctx, db, "credential_deleted", 10, 0)
	if len(events) != 1 {
		t.Fatalf("deleted 事件缺失: %d", len(events))
	}
	// List 形态：masked 已解析、labels 已拆
	if _, err := svc.Create(ctx, "ssh", "b", map[string]string{"address": "h", "username": "u"}, []string{"lab"}, "t", "", "", adminViewerOf()); err != nil {
		t.Fatal(err)
	}
	rows, err := svc.List(ctx, identity.Viewer{Role: bianqueauth.RoleAdmin})
	if err != nil || len(rows) != 1 {
		t.Fatalf("list: %v %v", rows, err)
	}
	if rows[0].Labels[0] != "lab" {
		t.Fatalf("labels 解析异常: %v", rows[0].Labels)
	}
}
