package credentials

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	model "git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func loadBuiltin(t *testing.T) *Registry {
	t.Helper()
	reg, errs := NewRegistry()
	if len(errs) != 0 {
		t.Fatalf("内建类型加载失败: %v", errs)
	}
	return reg
}

func TestBuiltinTypes(t *testing.T) {
	reg := loadBuiltin(t)
	ssh, ok := reg.Get("ssh")
	if !ok {
		t.Fatal("缺 ssh 类型")
	}
	if !ssh.Testable() || ssh.Spec.Inject.Renderer != "ssh-host" {
		t.Fatal("ssh 类型 test/renderer 声明缺失")
	}
	kc, ok := reg.Get("kubeconfig")
	if !ok {
		t.Fatal("缺 kubeconfig 类型")
	}
	if !kc.Testable() || kc.Spec.Test.HTTP == nil {
		// 2026-09-21 起声明 HTTP 可达性测试（${kubeconfig_server} 自动提取）
		t.Fatal("kubeconfig 类型 test/http 声明缺失")
	}
	if len(reg.List()) != 13 { // ssh/kubeconfig/rag/s3/jumpserver/datasources/lark（九十三）/dingtalk（九十九）/wecom（一百零一）/jira（一百零二）/qq（一百四十三）/wecom_aibot（一百四十六）/http_api（一百八十三 泛型兜底）内建
		t.Fatalf("类型数 = %d", len(reg.List()))
	}
	if ha, ok := reg.Get("http_api"); !ok {
		t.Fatal("缺 http_api 类型（一百八十三 泛型兜底）")
	} else if !ha.Testable() || ha.Category() != "generic" {
		t.Fatalf("http_api 声明异常: testable=%v category=%q", ha.Testable(), ha.Category())
	}
	if ds, ok := reg.Get("datasources"); !ok {
		t.Fatal("缺 datasources 类型（A5 监控数据源）")
	} else if !ds.Testable() {
		t.Fatal("datasources 应 testable（prometheus http 探针）")
	}
	for _, ct := range reg.List() { // 领域分组契约：内建类型必须显式声明 category（hosts/kubernetes/…），空=未分组只留给包类型
		if ct.Category() == "" {
			t.Fatalf("内建类型 %s 缺 category 领域分组", ct.Metadata.Name)
		}
	}
}

func TestRegistryTwoRoundRef(t *testing.T) { // ssh.via 引用 ssh 自身：两轮加载后应通过
	reg := loadBuiltin(t)
	ssh, _ := reg.Get("ssh")
	for _, f := range ssh.Spec.Fields {
		if f.Kind == "credential_ref" && f.RefType != "ssh" {
			t.Fatalf("via ref_type 应解析为 ssh: %q", f.RefType)
		}
	}
}

func TestBadTypeDefCollected(t *testing.T) {
	bad := &fstest.MapFS{
		"broken.yaml": &fstest.MapFile{Data: []byte("api_version: credential.bianque.io/v9\nkind: CredentialType\nmetadata:\n  name: broken\n")},
	}
	_, errs := NewRegistryFrom(bad)
	if len(errs) == 0 {
		t.Fatal("坏类型应收集错误而非 panic")
	}
	if !strings.Contains(errs[0].Error(), "broken") {
		t.Fatalf("错误应指明类型: %v", errs)
	}
}

// TestReloadPacks P3：类型随 pack 分发——新增生效、拒绝覆盖内建、跨包同名字典序、热替换。
func TestReloadPacks(t *testing.T) {
	dir := t.TempDir()
	mk := func(p, name string, title string) string {
		d := filepath.Join(dir, p, "credentials")
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		yaml := "api_version: credential.bianque.io/v1\nkind: CredentialType\nmetadata:\n  name: " + name +
			"\n  title: " + title + "\nspec:\n  fields:\n    - {name: host, title: 主机, kind: string, required: true}\n" +
			"  inject:\n    files:\n      - {path: \"conf/${name}.txt\", mode: \"0600\", content_from: host}\n"
		if err := os.WriteFile(filepath.Join(d, name+".yaml"), []byte(yaml), 0o644); err != nil {
			t.Fatal(err)
		}
		return filepath.Join(d, name+".yaml")
	}
	mk("pack-a", "mysql", "MySQL 凭证")
	mk("pack-b", "mysql", "另一个 MySQL") // 跨包同名：pack-a 字典序生效
	mk("pack-b", "ssh", "内建覆盖尝试")      // 与内建同名：拒绝
	mk("pack-b", "redis", "Redis 凭证")  // 正常新增

	reg := loadBuiltin(t)
	warns := reg.ReloadPacks(dir)
	joined := strings.Join(warns, "\n")
	if !strings.Contains(joined, "ssh") || !strings.Contains(joined, "拒绝覆盖") {
		t.Fatalf("内建覆盖应拒绝: %v", warns)
	}
	if !strings.Contains(joined, "跨包同名") {
		t.Fatalf("跨包同名应告警: %v", warns)
	}
	for _, want := range []string{"mysql", "redis"} {
		if _, ok := reg.Get(want); !ok {
			t.Fatalf("类型 %s 应已注册", want)
		}
	}
	if len(reg.List()) != 15 { // 内建 13（含 datasources[A5]/lark[九十三]/dingtalk[九十九]/wecom[一百零一]/jira[一百零二]/qq[一百四十三]/wecom_aibot[一百四十六]/http_api[一百八十三]）+ mysql+redis
		t.Fatalf("类型数 = %d", len(reg.List()))
	}
	// 热替换-接管：删掉 pack-a 的 mysql → reload → pack-b 同名按字典序接管（仍存在）
	if err := os.Remove(filepath.Join(dir, "pack-a", "credentials", "mysql.yaml")); err != nil {
		t.Fatal(err)
	}
	_ = reg.ReloadPacks(dir)
	if _, ok := reg.Get("mysql"); !ok {
		t.Fatal("pack-a 删除后应由 pack-b 接管同名类型")
	}
	// 热替换-消失：删掉 pack-b 的 redis → reload → redis 消失
	if err := os.Remove(filepath.Join(dir, "pack-b", "credentials", "redis.yaml")); err != nil {
		t.Fatal(err)
	}
	_ = reg.ReloadPacks(dir)
	if _, ok := reg.Get("redis"); ok {
		t.Fatal("唯一来源删除后类型应消失")
	}
	if _, ok := reg.Get("ssh"); !ok {
		t.Fatal("内建不受 pack reload 影响")
	}
}

// TestCrossTypeRefAllowed P3：credential_ref 跨类型放开——引擎层仅要求目标实例存在，不限同类型
// （内建 kubeconfig 无 ref 字段；走 pack 自定义类型表达「隧道凭证引用 ssh 跳板」类组合）。
func TestCrossTypeRefAllowed(t *testing.T) {
	dir := t.TempDir()
	d := filepath.Join(dir, "netpack", "credentials")
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Fatal(err)
	}
	tunnelYaml := "api_version: credential.bianque.io/v1\nkind: CredentialType\nmetadata:\n  name: tunnel\n  title: 隧道凭证\n" +
		"spec:\n  fields:\n    - {name: host, title: 主机, kind: string, required: true}\n" +
		"    - {name: endpoint, title: 出口, kind: credential_ref, ref_type: ssh}\n" +
		"  inject:\n    files:\n      - {path: \"conf/${name}.txt\", mode: \"0600\", content_from: host}\n"
	if err := os.WriteFile(filepath.Join(d, "tunnel.yaml"), []byte(tunnelYaml), 0o644); err != nil {
		t.Fatal(err)
	}
	reg := loadBuiltin(t)
	if warns := reg.ReloadPacks(dir); len(warns) != 0 {
		t.Fatalf("pack 类型加载告警: %v", warns)
	}
	key, _ := LoadMasterKey(strings.Repeat("ab", 32), t.TempDir())
	db := testDB(t)
	s := NewStore(db, key, reg)
	ctx := context.Background()
	if _, err := s.Create(ctx, "ssh", "jump", map[string]string{"address": "10.0.0.2", "username": "u"}, nil, "global", "", "tester"); err != nil {
		t.Fatal(err)
	}
	row, err := s.Create(ctx, "tunnel", "t1", map[string]string{"host": "10.1.1.5", "endpoint": "jump"}, nil, "global", "", "tester")
	if err != nil {
		t.Fatalf("跨类型 ref 应允许: %v", err)
	}
	fields, err := s.DecryptFields(ctx, row)
	if err != nil || fields["endpoint"] != "jump" {
		t.Fatalf("ref 字段应存储: %v %v", fields, err)
	}
	// ref 指向不存在实例仍拒绝（跨类型不豁免存在性）
	if _, err := s.Create(ctx, "tunnel", "t2", map[string]string{"host": "h", "endpoint": "ghost"}, nil, "global", "", "tester"); err == nil {
		t.Fatal("ref 指向不存在实例应拒绝")
	}
}

// testDB 独立 sqlite（store 测试共用）。
func testDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "t.db")))
	if err != nil {
		t.Fatalf("sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.Credential{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}
