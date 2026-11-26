// IM 通道配置 DB 化单测（批次九十三）：CRUD 纪律（slug 唯一/不可改/凭证深校验）、
// Resync 闭环联动（DesiredSpecs 期望集随启停/删改变化）、yaml seed 幂等与凭证搬家、
// 审计留痕。批次一百零四叠加团队作用域：成员建管本队/全局仅 admin/凭证可见约束/
// 期望集穿 TeamID。
package im

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/credentials"
	model "git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
	servicetest "git.enjoye.top/enjoydream/bianque/internal/service/servicetest"
	"github.com/glebarez/sqlite"
	"github.com/oagentkit/goagent-kernel/eventbus"
	"gorm.io/gorm"
)

func newImChannelSvc(t *testing.T) (*ImSvc, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "t.db")))
	if err != nil {
		t.Fatalf("sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.Credential{}, &model.Event{}, &model.ImChannel{}, &model.Team{}, &model.TeamMember{}, &model.User{}); err != nil {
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
	svc.SetTeams(identity.NewTeamSvc(db))
	svc.SetResync(func() error { return nil }) // Manager 联动单测在 im 包；此处验证落库/期望集
	return svc, db
}

func TestImChannelCRUDAndAudit(t *testing.T) {
	svc, db := newImChannelSvc(t)
	// 预算 30s（原 5s）：本组用例是 sqlite 支撑的 DB 用例，-race 下全量并行
	// 单例可跑 12s+（实测 make race 全量时 5s 预算被打穿 → 用例假红；
	// 单独跑必绿）。预算是**兜挂死**的，不是断言时序的——给足 race 插桩开销。
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	admin := identity.Viewer{Identity: "tester", Role: bianqueauth.RoleAdmin}
	if _, err := svc.creds.Create(ctx, "lark", "lk1", map[string]string{"app_id": "a", "app_secret": "s"}, nil, "", "", ""); err != nil {
		t.Fatal(err)
	}
	in := ChannelInput{Slug: "lark-main", Kind: "lark", Enabled: true, CredentialRef: "lk1"}
	if err := svc.CreateChannel(ctx, in, admin); err != nil {
		t.Fatalf("create: %v", err)
	}
	// slug 唯一
	if err := svc.CreateChannel(ctx, in, admin); err == nil {
		t.Fatal("重名应拒")
	}
	// kind 白名单 / 凭证深校验
	if err := svc.CreateChannel(ctx, ChannelInput{Slug: "x1", Kind: "wecom", CredentialRef: "lk1"}, admin); err == nil {
		t.Fatal("未知 kind 应拒")
	}
	if err := svc.CreateChannel(ctx, ChannelInput{Slug: "x2", Kind: "lark", CredentialRef: "nope"}, admin); err == nil {
		t.Fatal("凭证不存在应拒")
	}
	if _, err := svc.creds.Create(ctx, "ssh", "host1", map[string]string{"address": "h", "username": "u"}, nil, "", "", ""); err != nil {
		t.Fatal(err)
	}
	if err := svc.CreateChannel(ctx, ChannelInput{Slug: "x3", Kind: "lark", CredentialRef: "host1"}, admin); err == nil {
		t.Fatal("非 lark 类型凭证应拒")
	}
	// update 拒改 slug
	if err := svc.UpdateChannel(ctx, "lark-main", ChannelInput{Slug: "other", Kind: "lark", CredentialRef: "lk1"}, admin); err == nil {
		t.Fatal("改 slug 应拒")
	}
	if err := svc.UpdateChannel(ctx, "lark-main", ChannelInput{Slug: "lark-main", Kind: "lark", Enabled: true,
		Host: "h-up", CredentialRef: "lk1", GroupRouting: "member"}, admin); err != nil {
		t.Fatalf("update: %v", err)
	}
	row, err := repo.GetImChannelBySlug(ctx, db, "lark-main")
	if err != nil || row.Host != "h-up" || row.GroupRouting != "member" || row.Entry != "incident" {
		t.Fatalf("update 落库异常: %+v %v", row, err)
	}
	// 启停 + 删除 + 合并视图
	if err := svc.SetChannelEnabled(ctx, "lark-main", false, admin); err != nil {
		t.Fatalf("disable: %v", err)
	}
	rows, err := svc.Channels(ctx, admin)
	if err != nil || len(rows) != 1 || rows[0].Enabled {
		t.Fatalf("disable 后视图异常: %+v %v", rows, err)
	}
	if err := svc.DeleteChannel(ctx, "lark-main", admin); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if rows, _ := svc.Channels(ctx, admin); len(rows) != 0 {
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
	// 预算 30s（原 5s）：本组用例是 sqlite 支撑的 DB 用例，-race 下全量并行
	// 单例可跑 12s+（实测 make race 全量时 5s 预算被打穿 → 用例假红；
	// 单独跑必绿）。预算是**兜挂死**的，不是断言时序的——给足 race 插桩开销。
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	admin := identity.Viewer{Identity: "tester", Role: bianqueauth.RoleAdmin}
	if _, err := svc.creds.Create(ctx, "lark", "lk1", map[string]string{"app_id": "a", "app_secret": "s"}, nil, "", "", ""); err != nil {
		t.Fatal(err)
	}
	if err := svc.CreateChannel(ctx, ChannelInput{Slug: "on", Kind: "lark", Enabled: true, CredentialRef: "lk1"}, admin); err != nil {
		t.Fatal(err)
	}
	if err := svc.CreateChannel(ctx, ChannelInput{Slug: "off", Kind: "lark", Enabled: false, CredentialRef: "lk1"}, admin); err != nil {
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

// TestImChannelTeamScope 团队作用域（批次一百零四）：成员建管本队、全局仅 admin、
// 他队不可见不可改、凭证可见约束、期望集穿 TeamID。
func TestImChannelTeamScope(t *testing.T) {
	svc, db := newImChannelSvc(t)
	// 预算 30s（原 5s）：本组用例是 sqlite 支撑的 DB 用例，-race 下全量并行
	// 单例可跑 12s+（实测 make race 全量时 5s 预算被打穿 → 用例假红；
	// 单独跑必绿）。预算是**兜挂死**的，不是断言时序的——给足 race 插桩开销。
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	admin := identity.Viewer{Identity: "boss", Role: bianqueauth.RoleAdmin}
	member := identity.Viewer{Identity: "alice", Role: bianqueauth.RoleUser}
	teams := identity.NewTeamSvc(db)
	if _, err := teams.Create(ctx, "sre", "SRE", "boss"); err != nil {
		t.Fatal(err)
	}
	if err := servicetest.CreateLocalUser(ctx, db, "alice"); err != nil {
		t.Fatal(err)
	}
	if err := teams.AddMember(ctx, "sre", "alice", model.TeamRoleMember); err != nil {
		t.Fatal(err)
	}
	if _, err := teams.Create(ctx, "dev", "DEV", "boss"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.creds.Create(ctx, "lark", "lk1", map[string]string{"app_id": "a", "app_secret": "s"}, nil, "", "", ""); err != nil {
		t.Fatal(err)
	}
	// 成员建全局通道：拒
	if err := svc.CreateChannel(ctx, ChannelInput{Slug: "g1", Kind: "lark", Enabled: true, CredentialRef: "lk1"}, member); err == nil {
		t.Fatal("成员建全局通道应拒")
	}
	// 成员挂他队：拒
	if err := svc.CreateChannel(ctx, ChannelInput{Slug: "t1", Kind: "lark", Enabled: true, CredentialRef: "lk1", TeamID: "dev"}, member); err == nil {
		t.Fatal("成员挂他队应拒")
	}
	// 团队不存在：拒
	if err := svc.CreateChannel(ctx, ChannelInput{Slug: "t2", Kind: "lark", Enabled: true, CredentialRef: "lk1", TeamID: "nope"}, member); err == nil {
		t.Fatal("团队不存在应拒")
	}
	// 成员建本队通道：过
	if err := svc.CreateChannel(ctx, ChannelInput{Slug: "sre-ch", Kind: "lark", Enabled: true, CredentialRef: "lk1", TeamID: "sre"}, member); err != nil {
		t.Fatalf("成员建本队通道: %v", err)
	}
	// admin 建全局通道 + 本队通道（对照过滤）
	if err := svc.CreateChannel(ctx, ChannelInput{Slug: "glb-ch", Kind: "lark", Enabled: true, CredentialRef: "lk1"}, admin); err != nil {
		t.Fatalf("admin 建全局: %v", err)
	}
	// 成员改他队（全局）通道：拒
	if err := svc.UpdateChannel(ctx, "glb-ch", ChannelInput{Slug: "glb-ch", Kind: "lark", Enabled: true, CredentialRef: "lk1"}, member); err == nil {
		t.Fatal("成员改全局通道应拒")
	}
	// 成员改本队通道：过
	if err := svc.UpdateChannel(ctx, "sre-ch", ChannelInput{Slug: "sre-ch", Kind: "lark", Enabled: true, CredentialRef: "lk1", TeamID: "sre", Host: "h9"}, member); err != nil {
		t.Fatalf("成员改本队通道: %v", err)
	}
	// 读过滤：admin 全量；成员=全局+本队
	adminRows, err := svc.Channels(ctx, admin)
	if err != nil || len(adminRows) != 2 {
		t.Fatalf("admin 应见两通道: %+v %v", adminRows, err)
	}
	memberRows, err := svc.Channels(ctx, member)
	if err != nil || len(memberRows) != 2 {
		t.Fatalf("成员应见全局+本队两通道: %+v %v", memberRows, err)
	}
	for _, r := range memberRows {
		if r.Slug != "glb-ch" && r.Slug != "sre-ch" {
			t.Fatalf("成员可见集异常: %+v", memberRows)
		}
	}
	if r := memberRows[1]; r.Slug != "sre-ch" || r.TeamID != "sre" {
		t.Fatalf("本队通道形态异常: %+v", r)
	}
	// 凭证可见约束：team 档他队凭证不可引
	if _, err := svc.creds.Create(ctx, "lark", "lk-dev", map[string]string{"app_id": "a", "app_secret": "s"}, nil, model.CredentialScopeTeam, "dev", "boss"); err != nil {
		t.Fatal(err)
	}
	if err := svc.CreateChannel(ctx, ChannelInput{Slug: "sre-ch2", Kind: "lark", Enabled: true, CredentialRef: "lk-dev", TeamID: "sre"}, member); err == nil {
		t.Fatal("引用他队 team 档凭证应拒")
	}
	// 期望集穿 TeamID（产出会话落团的装配源）
	specs, err := svc.DesiredSpecs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	teamIDByID := map[string]string{}
	for _, sp := range specs {
		teamIDByID[sp.ID] = sp.Defaults.TeamID
	}
	if teamIDByID["sre-ch"] != "sre" || teamIDByID["glb-ch"] != "" {
		t.Fatalf("期望集 TeamID 穿链异常: %+v", teamIDByID)
	}
}
