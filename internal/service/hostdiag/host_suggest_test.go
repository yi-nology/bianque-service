// HostSvc.Suggest 单测：三源聚合（会话/记忆/凭据）、属主收口、优先级合并去重。
package hostdiag

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func newSuggestSvc(t *testing.T) (*HostSvc, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "t.db")))
	if err != nil {
		t.Fatalf("sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.Session{}, &model.MemoryAtom{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	svc := NewHostSvc(nil)
	svc.SetDB(db)
	return svc, db
}

func TestHostSuggestAggregatesAndOwnFilter(t *testing.T) {
	svc, db := newSuggestSvc(t)
	ctx := context.Background()
	now := time.Now()
	mk := func(sid, creator, host, cluster string) {
		if err := db.Create(&model.Session{SessionID: sid, Creator: creator, Host: host, Cluster: cluster, CreatedAt: now}).Error; err != nil {
			t.Fatal(err)
		}
	}
	mk("s1", "alice", "web-1", "")
	mk("s2", "alice", "db-1", "106")
	mk("s3", "bob", "web-2", "")
	db.Create(&model.MemoryAtom{SubjectKind: "host", Subject: "web-1", Status: "active", Signature: "sig-1"})
	db.Create(&model.MemoryAtom{SubjectKind: "host", Subject: "mem-host", Status: "active", Signature: "sig-2"})

	svc.SetCredSource(func(ctx context.Context, v identity.Viewer) ([]string, []string) {
		return []string{"web-1", "ssh-host"}, []string{"106", "kube-2"}
	})

	admin := identity.Viewer{Identity: "root", Role: bianqueauth.RoleAdmin}
	got := svc.Suggest(ctx, admin)
	hostByName := map[string]HostSuggestItem{}
	for _, h := range got.Hosts {
		hostByName[h.Host] = h
	}
	// 五主机全量（admin 不设属主过滤）+ 优先级：web-1 凭据源压过会话源
	if _, ok := hostByName["web-2"]; !ok {
		t.Fatal("admin 应看到 bob 的会话主机 web-2")
	}
	if h := hostByName["web-1"]; h.Source != "credential" {
		t.Fatalf("web-1 应取 credential 优先级来源: %+v", h)
	}
	if h := hostByName["ssh-host"]; h.Source != "credential" {
		t.Fatalf("凭据主机应收录: %+v", h)
	}
	if h := hostByName["mem-host"]; h.Source != "memory" {
		t.Fatalf("记忆锚点应收录: %+v", h)
	}
	if len(got.Clusters) != 2 {
		t.Fatalf("集群应去重合并为 [106 kube-2]: %v", got.Clusters)
	}

	alice := identity.Viewer{Identity: "alice"}
	got = svc.Suggest(ctx, alice)
	_, hasBobHost := map[string]bool{}, false
	for _, h := range got.Hosts {
		if h.Host == "web-2" {
			hasBobHost = true
		}
	}
	if hasBobHost {
		t.Fatal("非 admin 不应看到他人会话主机 web-2")
	}
	clusters := map[string]bool{}
	for _, c := range got.Clusters {
		clusters[c] = true
	}
	if len(clusters) != 2 { // 106（凭据）+ 106（alice 会话）去重后 1 + kube-2 = 2
		t.Fatalf("alice 集群应去重为 2 项: %v", got.Clusters)
	}
}

func TestHostSuggestEmptySourcesDegrades(t *testing.T) {
	svc := NewHostSvc(nil)
	got := svc.Suggest(context.Background(), identity.Viewer{Identity: "anyone"})
	if len(got.Hosts) != 0 || len(got.Clusters) != 0 {
		t.Fatalf("未装配源应返回空清单: %+v", got)
	}
}
