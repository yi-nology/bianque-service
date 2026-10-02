// IM 通道配置 DB 化单测（批次九十三）：CRUD 纪律（slug 唯一/不可改/凭证深校验）、
// Resync 闭环联动（DesiredSpecs 期望集随启停/删改变化）、yaml seed 幂等与凭证搬家、
// 审计留痕。
package service

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/credentials"
	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	model "git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func newImChannelSvc(t *testing.T) (*ImSvc, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "t.db")))
	if err != nil {
		t.Fatalf("sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.Credential{}, &model.Event{}, &model.ImChannel{}); err != nil {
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
	svc := NewImSvc(db, nil, nil, store, bus)
	svc.SetResync(func() error { return nil }) // Manager 联动单测在 im 包；此处验证落库/期望集
	return svc, db
}

func TestImChannelCRUDAndAudit(t *testing.T) {
	svc, db := newImChannelSvc(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := svc.creds.Create(ctx, "lark", "lk1", map[string]string{"app_id": "a", "app_secret": "s"}, nil, "", "", ""); err != nil {
		t.Fatal(err)
	}
	in := ChannelInput{Slug: "lark-main", Kind: "lark", Enabled: true, CredentialRef: "lk1"}
	if err := svc.CreateChannel(ctx, in, "tester"); err != nil {
		t.Fatalf("create: %v", err)
	}
	// slug 唯一
	if err := svc.CreateChannel(ctx, in, "tester"); err == nil {
		t.Fatal("重名应拒")
	}
	// kind 白名单 / 凭证深校验
	if err := svc.CreateChannel(ctx, ChannelInput{Slug: "x1", Kind: "wecom", CredentialRef: "lk1"}, "t"); err == nil {
		t.Fatal("未知 kind 应拒")
	}
	if err := svc.CreateChannel(ctx, ChannelInput{Slug: "x2", Kind: "lark", CredentialRef: "nope"}, "t"); err == nil {
		t.Fatal("凭证不存在应拒")
	}
	if _, err := svc.creds.Create(ctx, "ssh", "host1", map[string]string{"address": "h", "username": "u"}, nil, "", "", ""); err != nil {
		t.Fatal(err)
	}
	if err := svc.CreateChannel(ctx, ChannelInput{Slug: "x3", Kind: "lark", CredentialRef: "host1"}, "t"); err == nil {
		t.Fatal("非 lark 类型凭证应拒")
	}
	// update 拒改 slug
	if err := svc.UpdateChannel(ctx, "lark-main", ChannelInput{Slug: "other", Kind: "lark", CredentialRef: "lk1"}, "t"); err == nil {
		t.Fatal("改 slug 应拒")
	}
	if err := svc.UpdateChannel(ctx, "lark-main", ChannelInput{Slug: "lark-main", Kind: "lark", Enabled: true,
		Host: "h-up", CredentialRef: "lk1", GroupRouting: "member"}, "tester"); err != nil {
		t.Fatalf("update: %v", err)
	}
	row, err := repo.GetImChannelBySlug(ctx, db, "lark-main")
	if err != nil || row.Host != "h-up" || row.GroupRouting != "member" || row.Entry != "incident" {
		t.Fatalf("update 落库异常: %+v %v", row, err)
	}
	// 启停 + 删除 + 合并视图
	if err := svc.SetChannelEnabled(ctx, "lark-main", false, "tester"); err != nil {
		t.Fatalf("disable: %v", err)
	}
	rows, err := svc.Channels(ctx)
	if err != nil || len(rows) != 1 || rows[0].Enabled {
		t.Fatalf("disable 后视图异常: %+v %v", rows, err)
	}
	if err := svc.DeleteChannel(ctx, "lark-main", "tester"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if rows, _ := svc.Channels(ctx); len(rows) != 0 {
		t.Fatalf("删除后应空: %+v", rows)
	}
	// 审计四连
	for _, typ := range []string{"im_channel_created", "im_channel_updated", "im_channel_toggled", "im_channel_deleted"} {
		events, err := repo.ListAuditEvents(ctx, db, "im_channel_", 10, 0)
		if err != nil {
			t.Fatalf("audit: %v", err)
		}
		found := false
		for _, e := range events {
			if e.Type == typ {
				found = true
			}
		}
		if !found {
			t.Fatalf("缺审计事件 %s: %+v", typ, events)
		}
	}
}

func TestImChannelDesiredSpecsFollowsEnabled(t *testing.T) {
	svc, _ := newImChannelSvc(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := svc.creds.Create(ctx, "lark", "lk1", map[string]string{"app_id": "a", "app_secret": "s"}, nil, "", "", ""); err != nil {
		t.Fatal(err)
	}
	if err := svc.CreateChannel(ctx, ChannelInput{Slug: "on", Kind: "lark", Enabled: true, CredentialRef: "lk1"}, "t"); err != nil {
		t.Fatal(err)
	}
	if err := svc.CreateChannel(ctx, ChannelInput{Slug: "off", Kind: "lark", Enabled: false, CredentialRef: "lk1"}, "t"); err != nil {
		t.Fatal(err)
	}
	specs, err := svc.DesiredSpecs(ctx)
	if err != nil || len(specs) != 1 || specs[0].ID != "on" {
		t.Fatalf("期望集应只含启用通道: %+v %v", specs, err)
	}
	if specs[0].NewChannel == nil {
		t.Fatal("NewChannel 闭包缺失")
	}
	ch := specs[0].NewChannel()
	if ch.ID() != "on" || ch.Kind() != "lark" {
		t.Fatalf("闭包产物异常: %s/%s", ch.ID(), ch.Kind())
	}
	// 凭证实例删除后：期望集保留但闭包产物为占位失败通道（错误显形不静默）
	if err := svc.creds.Delete(ctx, "lk1"); err != nil {
		t.Fatal(err)
	}
	specs, _ = svc.DesiredSpecs(ctx)
	ch = specs[0].NewChannel()
	if err := ch.Start(context.Background(), nil); err == nil {
		t.Fatal("凭证缺失应产出失败占位通道")
	}
}

func TestSyncFromConfIdempotentAndCredMigrate(t *testing.T) {
	svc, db := newImChannelSvc(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	t.Setenv("BQ_T_LARK_ID", "cli-conf")
	t.Setenv("BQ_T_LARK_SEC", "sec-conf")
	channels := []conf.IMChannel{
		{ID: "lark-a", Kind: "lark", Enabled: true, AppIDEnv: "BQ_T_LARK_ID", AppSecretEnv: "BQ_T_LARK_SEC"},
		{ID: "lark-b", Kind: "lark", Enabled: true, AppIDEnv: "BQ_T_MISSING", AppSecretEnv: "BQ_T_MISSING2"},
		{ID: "lb", Kind: "loopback", Enabled: true},
	}
	svc.SyncFromConf(ctx, channels)
	svc.SyncFromConf(ctx, channels) // 二次 seed：幂等
	rows, err := repo.ListImChannels(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("应 seed 两行（loopback 不入库）: %+v", rows)
	}
	bySlug := map[string]model.ImChannel{}
	for _, r := range rows {
		bySlug[r.Slug] = r
	}
	a := bySlug["lark-a"]
	if !a.Enabled || a.Source != "conf" || a.CredentialRef != "conf-lark-a" {
		t.Fatalf("lark-a 形态异常: %+v", a)
	}
	cred, err := svc.creds.Get(ctx, "conf-lark-a")
	if err != nil || cred.Type != "lark" {
		t.Fatalf("env 凭证未搬家: %+v %v", cred, err)
	}
	fields, err := svc.creds.DecryptFields(ctx, cred)
	if err != nil || fields["app_id"] != "cli-conf" || fields["app_secret"] != "sec-conf" {
		t.Fatalf("搬家值异常: %+v %v", fields, err)
	}
	if b := bySlug["lark-b"]; b.Enabled || b.CredentialRef != "" {
		t.Fatalf("env 缺失应 disabled 待补: %+v", b)
	}
}
