package settings

// LLM 设置·env 遮蔽根治单测（批次三百二十二）：215 实弹在案——档案 api_key_env 指向
// 已设置的环境变量时，控制台提交的新密钥被三档回落（env > 提交明文 > 密封旧值）静默
// 遮蔽：保存 200、落库密封、掩码却纹丝不动（掩码/运行链全用 env key），而「测试」按钮
// 带输入框明文直打端点能过——「测试过了保存没用」的割裂假象。修复语义：①写面拒绝
// 遮蔽提交（拒绝不猜，报错含双出路指引）；②视图显性化生效来源（api_key_env_set/
// api_key_source），前端据此警示；③探测回显 key_source（测的是哪把钥匙）。

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	ekiterrors "github.com/oekit/pkg/errors"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/credentials"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func newLLMSettingsSvc(t *testing.T) *SettingsSvc {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Setting{}); err != nil {
		t.Fatal(err)
	}
	key, err := credentials.LoadMasterKey(strings.Repeat("ab", 32), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return NewSettingsSvc(db, &conf.Config{}, key)
}

func baseProfile(name, env, key string) UpdateProfileReq {
	return UpdateProfileReq{
		Name: name, BaseURL: "http://10.20.0.9:8000/v1",
		APIKeyEnv: env, Model: "test-model", APIKey: key,
	}
}

// 遮蔽提交必须被拒绝：env 已设置 + 本次提交新明文密钥 = 保存后新密钥永不生效，
// 写面显式报错（含「清空环境变量名」或「改服务器环境变量」双出路），不得静默吞掉。
func TestUpdateLLMRejectsEnvShadowedNewKey(t *testing.T) {
	t.Setenv("BQ_TEST_LLM_KEY_ENV", "env-effective-key")
	svc := newLLMSettingsSvc(t)
	_, err := svc.UpdateLLM(context.Background(), UpdateLLMReq{
		Profiles: []UpdateProfileReq{baseProfile("default", "BQ_TEST_LLM_KEY_ENV", "freshly-typed-key")},
		Roles:    LLMRoles{Fast: "default"},
	})
	if err == nil {
		t.Fatal("期望报错：env 遮蔽下提交新密钥应被拒绝，实际 nil")
	}
	for _, want := range []string{"遮蔽", "BQ_TEST_LLM_KEY_ENV", "环境变量"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("报错应含 %q 指引，实际: %v", want, err)
		}
	}
	// 类型面（批次四百七十四）：env 遮蔽是用户输入校验拒绝，必须以 BizError(400)
	// 出服务层——裸 error 会被 mw.Fail 拍平成 500，双出路指引全丢。
	var be *ekiterrors.BizError
	if !errors.As(err, &be) {
		t.Fatalf("env 遮蔽拒绝应以 *ekiterrors.BizError 出服务层，实际 %T：%v", err, err)
	}
	if be.HTTPCode != 400 {
		t.Fatalf("HTTPCode 应为 400，实际 %d", be.HTTPCode)
	}
}

// 守门（修复前后都必须过）：env 供钥档案不带新密钥的正常保存不受影响——
// 拒绝只打击「遮蔽提交」这一种组合，不伤及 env 通道的既有工作流。
func TestUpdateLLMAllowsEnvProfileWithoutNewKey(t *testing.T) {
	t.Setenv("BQ_TEST_LLM_KEY_ENV", "env-effective-key")
	svc := newLLMSettingsSvc(t)
	v, err := svc.UpdateLLM(context.Background(), UpdateLLMReq{
		Profiles: []UpdateProfileReq{baseProfile("default", "BQ_TEST_LLM_KEY_ENV", "")},
		Roles:    LLMRoles{Fast: "default"},
	})
	if err != nil {
		t.Fatalf("env 供钥+未提交新密钥应正常保存: %v", err)
	}
	if len(v.Profiles) != 1 || !v.Profiles[0].APIKeySet {
		t.Fatalf("env key 应判定 api_key_set=true: %+v", v.Profiles)
	}
}

// 守门：清空档案的环境变量名字段后，提交的新密钥即走密封通道正常生效（方案 A 路径）。
func TestUpdateLLMNewKeyEffectiveWhenEnvFieldCleared(t *testing.T) {
	t.Setenv("BQ_TEST_LLM_KEY_ENV", "env-effective-key")
	svc := newLLMSettingsSvc(t)
	v, err := svc.UpdateLLM(context.Background(), UpdateLLMReq{
		Profiles: []UpdateProfileReq{baseProfile("default", "", "sealed-new-key")},
		Roles:    LLMRoles{Fast: "default"},
	})
	if err != nil {
		t.Fatalf("env 字段留空+提交新密钥应正常保存: %v", err)
	}
	if !strings.HasSuffix(v.Profiles[0].APIKeyMasked, "-key") {
		t.Fatalf("掩码应显示新提交密钥的尾缀，实际: %s", v.Profiles[0].APIKeyMasked)
	}
}

// 视图显性化：每档案回显生效密钥来源（env|sealed|none）与 env 是否在场——
// 遮蔽状态必须在读面可见，前端才能事前警示而非事后猜。
func TestGetLLMProfileKeySourceVisibility(t *testing.T) {
	t.Setenv("BQ_TEST_LLM_KEY_ENV", "env-effective-key")
	svc := newLLMSettingsSvc(t)
	_, err := svc.UpdateLLM(context.Background(), UpdateLLMReq{
		Profiles: []UpdateProfileReq{
			baseProfile("p-env", "BQ_TEST_LLM_KEY_ENV", ""),    // env 已设 → source=env
			baseProfile("p-sealed", "BQ_TEST_UNSET_ENV", "sk"), // env 名指向未设变量+密封 → sealed
		},
		Roles: LLMRoles{Fast: "p-env"},
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := svc.GetLLM(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]ProfileView{}
	for _, p := range got.Profiles {
		byName[p.Name] = p
	}
	if p := byName["p-env"]; !p.APIKeyEnvSet || p.APIKeySource != "env" {
		t.Fatalf("p-env 应为 env_set=true/source=env: %+v", p)
	}
	if p := byName["p-sealed"]; p.APIKeyEnvSet || p.APIKeySource != "sealed" {
		t.Fatalf("p-sealed 应为 env_set=false/source=sealed: %+v", p)
	}
	// 保存后的回显视图（UpdateLLM 出参）与 GetLLM 同源同语义。
	upd, err := svc.UpdateLLM(context.Background(), UpdateLLMReq{
		Profiles: []UpdateProfileReq{baseProfile("p-none", "", "")},
		Roles:    LLMRoles{Fast: "p-none"},
	})
	if err == nil {
		// 无密钥档案 usable()=false → mock 链，允许保存；来源必须显形 none。
		if p := upd.Profiles[0]; p.APIKeySource != "none" || p.APIKeySet {
			t.Fatalf("p-none 应为 source=none/api_key_set=false: %+v", p)
		}
	}
}

// 探测来源标注契约：输入框明文=submitted（测的是未保存的新钥匙）；回落生效值时
// 区分 env/sealed/none——前端据此标注「测的是哪把钥匙」，消除测试与生效的割裂。
func TestProbeKeySource(t *testing.T) {
	cases := []struct {
		reqKey string
		envSet bool
		effKey string
		want   string
	}{
		{"typed-key", true, "env-key", "submitted"},
		{"typed-key", false, "", "submitted"},
		{"", true, "env-key", "env"},
		{"", false, "sealed-key", "sealed"},
		{"", false, "", "none"},
	}
	for _, c := range cases {
		if got := probeKeySource(c.reqKey, c.envSet, c.effKey); got != c.want {
			t.Fatalf("probeKeySource(%q,%v,%q)=%q，期望 %q", c.reqKey, c.envSet, c.effKey, got, c.want)
		}
	}
}
