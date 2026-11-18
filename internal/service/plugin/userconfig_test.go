// 批598E 用户配置读写面测试：存储形态（缺文件=空 map/原子写/权限位）/Set 校验
// （未知键/类型不符/required 缺失拒/required 不可删）/打码回显（真实值不回显）/
// 占位回填（打码往返不覆盖真实值）/审计（键名进、值不进）/config_incomplete 诊断。
// 夹具复用 reconcile_test.go/plugin_svc_test.go 的基件（内存库+临时目录+reload stub）。
package plugin

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/service/audit"
)

// ucSchema 测试用声明面：endpoint(string,required,sensitive) / insecure(bool) /
// poll(number)。
func ucSchema() []agents.PackUserConfigOption {
	return []agents.PackUserConfigOption{
		{Key: "endpoint", Label: "服务端点", Type: "string", Required: true, Sensitive: true},
		{Key: "insecure", Label: "跳过校验", Type: "bool"},
		{Key: "poll", Label: "轮询秒数", Type: "number", Default: 30},
	}
}

// ucFixture 装好「已登记 + 有 schema」的服务（配置目录独立 temp）。包目录落一份
// pack.yaml——诊断装配对 pack.yaml 缺失短路（pack_manifest_missing 优先于配置面
// 观测，包本体已需人工处置时 config_incomplete 是噪声）。
func ucFixture(t *testing.T) (*PluginSvc, string) {
	t.Helper()
	svc, root, _ := pluginFixture(t)
	seedPackDir(t, root, "demo", "1.0.0")
	reg, err := agents.NewRegistry([]*agents.AgentDef{
		{Slug: "specialists/x", Name: "X", Layer: "expert", Kind: agents.KindEngine},
	}, 4)
	if err != nil {
		t.Fatal(err)
	}
	svc.store.Store(&agents.Snapshot{Reg: reg,
		Metas: []agents.PackMeta{{Name: "demo", Source: agents.PackSourceMarket, UserConfig: ucSchema()}}})
	if err := svc.SeedCore(context.Background()); err != nil {
		t.Fatal(err)
	}
	cfgDir := filepath.Join(t.TempDir(), "plugins")
	svc.SetUserConfigDir(cfgDir)
	return svc, cfgDir
}

func TestUserConfigGetMissingFileEmpty(t *testing.T) {
	svc, _ := ucFixture(t)
	values, err := svc.GetUserConfig(context.Background(), "demo")
	if err != nil {
		t.Fatalf("缺文件应为空 map 不是错误: %v", err)
	}
	if len(values) != 0 {
		t.Fatalf("values=%v", values)
	}
}

func TestUserConfigNotAssembled(t *testing.T) {
	svc, _, _ := pluginFixture(t)
	reg, err := agents.NewRegistry([]*agents.AgentDef{
		{Slug: "specialists/x", Name: "X", Layer: "expert", Kind: agents.KindEngine},
	}, 4)
	if err != nil {
		t.Fatal(err)
	}
	svc.store.Store(&agents.Snapshot{Reg: reg,
		Metas: []agents.PackMeta{{Name: "demo", Source: agents.PackSourceMarket, UserConfig: ucSchema()}}})
	if _, err := svc.GetUserConfig(context.Background(), "demo"); err == nil {
		t.Fatal("目录未装配应报错")
	}
	if missing := svc.missingRequiredUserConfig("demo"); missing != nil {
		t.Fatalf("目录未装配诊断判据应不可得（不误报），got %v", missing)
	}
}

func TestUserConfigSetHappyPathAndPerms(t *testing.T) {
	svc, cfgDir := ucFixture(t)
	ctx := context.Background()
	values := map[string]any{"endpoint": "https://k8s.example.com", "insecure": true, "poll": 15}
	if err := svc.SetUserConfig(ctx, "demo", values, "tester"); err != nil {
		t.Fatalf("set: %v", err)
	}
	// 回读 typed。
	got, err := svc.GetUserConfig(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if got["endpoint"] != "https://k8s.example.com" || got["insecure"] != true {
		t.Fatalf("回读: %v", got)
	}
	if n, ok := got["poll"].(int); !ok || n != 15 {
		t.Fatalf("poll 应为 int 15: %#v", got["poll"])
	}
	// 权限位：文件 0600、目录 0700（sensitive 明文落盘，权限收紧到属主）。
	fi, err := os.Stat(filepath.Join(cfgDir, "demo", "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("文件权限 %#o，应 0600", fi.Mode().Perm())
	}
	di, err := os.Stat(filepath.Join(cfgDir, "demo"))
	if err != nil {
		t.Fatal(err)
	}
	if di.Mode().Perm() != 0o700 {
		t.Fatalf("目录权限 %#o，应 0700", di.Mode().Perm())
	}
	// 原子写：无 .tmp 残留。
	entries, _ := os.ReadDir(filepath.Join(cfgDir, "demo"))
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Fatalf("tmp 残留: %v", entries)
		}
	}
}

func TestUserConfigSetValidation(t *testing.T) {
	svc, _ := ucFixture(t)
	ctx := context.Background()
	// 未登记包。
	if err := svc.SetUserConfig(ctx, "ghost", map[string]any{"endpoint": "x"}, "t"); !strings.Contains(err.Error(), "未登记") {
		t.Fatalf("未登记包应拒: %v", err)
	}
	// 未声明 user_config 的包。
	if err := svc.store.Load(); err == nil {
		t.Fatal("快照应就绪")
	}
	if err := svc.SetUserConfig(ctx, "demo", map[string]any{"nope": "x"}, "t"); err == nil || !strings.Contains(err.Error(), "未知配置键") {
		t.Fatalf("未知键应拒: %v", err)
	}
	if err := svc.SetUserConfig(ctx, "demo", map[string]any{"endpoint": "x", "insecure": "not-bool"}, "t"); err == nil || !strings.Contains(err.Error(), "不匹配") {
		t.Fatalf("类型不符应拒: %v", err)
	}
	if err := svc.SetUserConfig(ctx, "demo", map[string]any{"insecure": true}, "t"); err == nil || !strings.Contains(err.Error(), "必填") {
		t.Fatalf("required 缺失应拒: %v", err)
	}
	if err := svc.SetUserConfig(ctx, "demo", map[string]any{"endpoint": nil, "insecure": true}, "t"); err == nil || !strings.Contains(err.Error(), "必填") {
		t.Fatalf("required 置空应拒: %v", err)
	}
	if err := svc.SetUserConfig(ctx, "demo", map[string]any{"endpoint": ""}, "t"); err == nil || !strings.Contains(err.Error(), "必填") {
		t.Fatalf("required 空串应拒（视同缺失）: %v", err)
	}
}

func TestUserConfigMaskedValues(t *testing.T) {
	svc, _ := ucFixture(t)
	ctx := context.Background()
	if err := svc.SetUserConfig(ctx, "demo", map[string]any{"endpoint": "https://secret-host", "insecure": true}, "t"); err != nil {
		t.Fatal(err)
	}
	masked, err := svc.MaskedValues(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if masked["endpoint"] != UserConfigRedacted {
		t.Fatalf("sensitive 应打码: %v", masked["endpoint"])
	}
	if masked["insecure"] != true {
		t.Fatalf("非 sensitive 应明文: %v", masked["insecure"])
	}
	for k, v := range masked {
		if s, ok := v.(string); ok && strings.Contains(s, "secret-host") {
			t.Fatalf("真实值泄漏于 %s: %v", k, masked)
		}
	}
}

func TestUserConfigRedactedPlaceholderRoundTrip(t *testing.T) {
	svc, _ := ucFixture(t)
	ctx := context.Background()
	if err := svc.SetUserConfig(ctx, "demo", map[string]any{"endpoint": "https://secret-host"}, "t"); err != nil {
		t.Fatal(err)
	}
	// 打码回显原样传回 ⇒ 占位=「未改」⇒ 真实值保留。
	if err := svc.SetUserConfig(ctx, "demo", map[string]any{"endpoint": UserConfigRedacted, "insecure": true}, "t"); err != nil {
		t.Fatalf("占位回传应放行: %v", err)
	}
	got, _ := svc.GetUserConfig(ctx, "demo")
	if got["endpoint"] != "https://secret-host" {
		t.Fatalf("真实值被占位覆盖: %v", got["endpoint"])
	}
	if got["insecure"] != true {
		t.Fatalf("其余键应正常写入: %v", got)
	}
	// 占位 + 无现值 ⇒ required 缺失照拒（占位不能当真值混过校验）。
	if err := svc.SetUserConfig(ctx, "demo", map[string]any{"insecure": true}, "t"); err == nil {
		t.Fatal("此处应成功（endpoint 键缺席→required 拒）")
	}
}

func TestUserConfigAuditKeysOnly(t *testing.T) {
	svc, _ := ucFixture(t)
	attachAudit(t, svc)
	ctx := context.Background()
	if err := svc.SetUserConfig(ctx, "demo", map[string]any{"endpoint": "https://secret-host"}, "tester"); err != nil {
		t.Fatal(err)
	}
	rows, err := svc.db.Model(&model.AuditLog{}).Where("action = ?", audit.AuditPluginConfigSet).Rows()
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	found := false
	for rows.Next() {
		var row model.AuditLog
		if err := svc.db.ScanRows(rows, &row); err != nil {
			t.Fatal(err)
		}
		found = true
		detail := string(row.Detail)
		if !strings.Contains(detail, "fields") || !strings.Contains(detail, "endpoint") {
			t.Fatalf("审计应记字段清单: %s", detail)
		}
		if strings.Contains(detail, "secret-host") {
			t.Fatalf("sensitive 值泄漏进审计: %s", detail)
		}
		if row.Actor != "tester" || row.ResourceID != "demo" {
			t.Fatalf("审计归属错误: %+v", row)
		}
	}
	if !found {
		t.Fatal("plugin.config_set 审计行缺失")
	}
}

func TestUserConfigConfigIncompleteDiagnostic(t *testing.T) {
	svc, _ := ucFixture(t)
	ctx := context.Background()
	// 未配置 ⇒ config_incomplete 在（List 面现算）。
	rows, err := svc.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || !rows[0].ConfigIncomplete || !hasDiag(rows[0].Diagnostics, DiagConfigIncomplete) {
		t.Fatalf("required 缺失应显形: %+v %+v", rows, rows[0].Diagnostics)
	}
	d := diagOf(t, rows[0].Diagnostics, DiagConfigIncomplete)
	if d.Severity != DiagSeverityInformational || !strings.Contains(d.Detail, "endpoint") {
		t.Fatalf("诊断形态错误: %+v", d)
	}
	// 无 required 声明的包=永不缺（声明可选键的包不报）。
	reg := svc.store.Load().Reg
	svc.store.Store(&agents.Snapshot{Reg: reg, Metas: []agents.PackMeta{
		{Name: "demo", Source: agents.PackSourceMarket, UserConfig: []agents.PackUserConfigOption{
			{Key: "insecure", Label: "跳过校验", Type: "bool"},
		}}}})
	if _, err := svc.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	rows, _ = svc.List(ctx)
	if rows[0].ConfigIncomplete || hasDiag(rows[0].Diagnostics, DiagConfigIncomplete) {
		t.Fatalf("无 required 声明不应报 incomplete: %+v", rows[0].Diagnostics)
	}
	// 配齐 ⇒ 诊断消。
	svc.store.Store(&agents.Snapshot{Reg: reg, Metas: []agents.PackMeta{
		{Name: "demo", Source: agents.PackSourceMarket, UserConfig: ucSchema()}}})
	if _, err := svc.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if err := svc.SetUserConfig(ctx, "demo", map[string]any{"endpoint": "https://ok", "insecure": true}, "t"); err != nil {
		t.Fatal(err)
	}
	rows, _ = svc.List(ctx)
	if rows[0].ConfigIncomplete || hasDiag(rows[0].Diagnostics, DiagConfigIncomplete) {
		t.Fatalf("配齐后诊断应消: %+v", rows[0].Diagnostics)
	}
	// endpoint 在测试 schema 里是 sensitive ⇒ 回显打码；insecure 非 sensitive 明文。
	if rows[0].UserConfigValues["endpoint"] != UserConfigRedacted {
		t.Fatalf("sensitive 值应打码回显: %v", rows[0].UserConfigValues)
	}
	if rows[0].UserConfigValues["insecure"] != true {
		t.Fatalf("非 sensitive 值应明文回显: %v", rows[0].UserConfigValues)
	}
	if rows[0].UserConfigSchema == nil || len(rows[0].UserConfigSchema) != 3 {
		t.Fatalf("schema 应透出: %+v", rows[0].UserConfigSchema)
	}
}

func TestParseUserConfigValues(t *testing.T) {
	schema := ucSchema()
	out, err := ParseUserConfigValues(schema, map[string]string{
		"endpoint": "https://x", "insecure": "true", "poll": "15"})
	if err != nil {
		t.Fatal(err)
	}
	if out["insecure"] != true {
		t.Fatalf("bool 解析: %#v", out["insecure"])
	}
	if n, ok := out["poll"].(int); !ok || n != 15 {
		t.Fatalf("number 解析: %#v", out["poll"])
	}
	if _, err := ParseUserConfigValues(schema, map[string]string{"insecure": "maybe"}); err == nil || !strings.Contains(err.Error(), "bool") {
		t.Fatalf("bool 解析失败应可读: %v", err)
	}
	if _, err := ParseUserConfigValues(schema, map[string]string{"poll": "abc"}); err == nil || !strings.Contains(err.Error(), "number") {
		t.Fatalf("number 解析失败应可读: %v", err)
	}
	if _, err := ParseUserConfigValues(schema, map[string]string{"ghost": "1"}); err == nil || !strings.Contains(err.Error(), "未知配置键") {
		t.Fatalf("未知键应拒: %v", err)
	}
	// 小数形态。
	out, err = ParseUserConfigValues(schema, map[string]string{"poll": "1.5"})
	if err != nil {
		t.Fatal(err)
	}
	if f, ok := out["poll"].(float64); !ok || f != 1.5 {
		t.Fatalf("小数解析: %#v", out["poll"])
	}
}

func TestUserConfigOfUnregistered(t *testing.T) {
	svc, _ := ucFixture(t)
	_, err := svc.UserConfigOf(context.Background(), "ghost")
	if err == nil {
		t.Fatal("未登记包应报错")
	}
}
