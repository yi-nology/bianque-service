package credential

// 批次二百五十七 用户自带 LLM 端点凭证面单测：llm_api 实例的解析（存在/启用/类型/
// 作用域/字段/netguard 五闸）、写面可见性、/models 清单合并（viewer 过滤+前缀形态）、
// 缓存键新鲜度（Update 轮换→键变）。

import (
	"strings"
	"testing"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/llm"
	model "git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
)

// newBYOFixture 凭证夹具+会话面（newCredSvc 只迁凭证两表；解析缝的 user/team 作用域
// 校验要读 bq_session 行——补迁补种两行属主各异会话）。
func newBYOFixture(t *testing.T) (*CredentialSvc, *gorm.DB) {
	t.Helper()
	svc, db, _ := newCredSvc(t)
	if err := db.AutoMigrate(&model.Session{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&model.Session{SessionID: "byo-s1", CaseID: "c1", Creator: "u1", Status: "running"})
	db.Create(&model.Session{SessionID: "byo-s2", CaseID: "c1", Creator: "u2", Status: "running"})
	return svc, db
}

func viewerUser(name string) identity.Viewer { return identity.Viewer{Identity: name, Role: "user"} }
func viewerAdmin() identity.Viewer           { return identity.Viewer{Identity: "root", Role: "admin"} }

func createBYOCred(t *testing.T, svc *CredentialSvc, name, scope, teamID, operator string) {
	t.Helper()
	v := viewerAdmin()
	if scope == model.CredentialScopeUser {
		v = viewerUser(operator)
	}
	_, err := svc.Create(t.Context(), "llm_api", name, map[string]string{
		"base_url": "http://10.99.0.1:18999/v1", "api_key": "sk-test-123", "model": "my-model",
	}, nil, operator, scope, teamID, v)
	if err != nil {
		t.Fatalf("创建 llm_api 凭证失败: %v", err)
	}
}

func TestBYOResolveAndVisibility(t *testing.T) {
	svc, _ := newBYOFixture(t)
	createBYOCred(t, svc, "my-gpt", model.CredentialScopeUser, "", "u1")

	// 属主会话：解析成功且键含实例名。
	tgt, err := svc.ResolveLLMCredential(t.Context(), "my-gpt", "byo-s1")
	if err != nil {
		t.Fatalf("属主会话解析应成功: %v", err)
	}
	if !strings.Contains(tgt.Key, "my-gpt@") || tgt.Model != "my-model" || tgt.Spec.APIKey != "sk-test-123" {
		t.Fatalf("解析产物不符: %+v", tgt)
	}
	// 他人会话：user 作用域拒。
	if _, err := svc.ResolveLLMCredential(t.Context(), "my-gpt", "byo-s2"); err == nil {
		t.Fatal("user 凭证非属主会话应拒")
	}
	// 无会话上下文（控制台面）：非 global 拒。
	if _, err := svc.ResolveLLMCredential(t.Context(), "my-gpt", ""); err == nil {
		t.Fatal("user 凭证无会话上下文应拒")
	}
	// 不存在=错误；写面可见性按 viewer 分档。
	if _, err := svc.ResolveLLMCredential(t.Context(), "ghost", "byo-s1"); err == nil {
		t.Fatal("不存在凭证应拒")
	}
	if !svc.LLMCredentialVisibleTo(t.Context(), "my-gpt", viewerUser("u1")) ||
		!svc.LLMCredentialVisibleTo(t.Context(), "my-gpt", viewerAdmin()) ||
		svc.LLMCredentialVisibleTo(t.Context(), "my-gpt", viewerUser("u2")) {
		t.Fatal("可见性分档不符（本人/admin 可见，他人不可见）")
	}
	if !svc.LLMCredentialExists(t.Context(), "my-gpt") || svc.LLMCredentialExists(t.Context(), "ghost") {
		t.Fatal("exists 判定不符")
	}
	// /models 清单合并：本人含 cred: 前缀项，他人不含。
	opts := svc.LLMCredentialOptions(t.Context(), viewerUser("u1"))
	if len(opts) != 1 || opts[0].Name != llm.CredProfilePrefix+"my-gpt" || opts[0].Model != "my-model" {
		t.Fatalf("属主清单不符: %+v", opts)
	}
	if got := svc.LLMCredentialOptions(t.Context(), viewerUser("u2")); len(got) != 0 {
		t.Fatalf("他人清单应为空: %+v", got)
	}
}

func TestBYOCacheKeyFreshnessOnRotate(t *testing.T) {
	svc, _ := newBYOFixture(t)
	createBYOCred(t, svc, "rot-cred", "", "", "root") // global（admin 建）

	t1, err := svc.ResolveLLMCredential(t.Context(), "rot-cred", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Update(t.Context(), "rot-cred", map[string]string{"api_key": "sk-rotated-456"}, nil, "root"); err != nil {
		t.Fatal(err)
	}
	t2, err := svc.ResolveLLMCredential(t.Context(), "rot-cred", "")
	if err != nil {
		t.Fatal(err)
	}
	if t1.Key == t2.Key {
		t.Fatal("轮换密钥后缓存键必须变化（内容变键必变契约）")
	}
	if t2.Spec.APIKey != "sk-rotated-456" {
		t.Fatalf("解析应取新密钥: %s", t2.Spec.APIKey)
	}
}

func TestBYOStopAndWrongType(t *testing.T) {
	svc, _ := newBYOFixture(t)
	createBYOCred(t, svc, "off-cred", "", "", "root")
	if _, err := svc.SetEnabled(t.Context(), "off-cred", false, "root"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ResolveLLMCredential(t.Context(), "off-cred", ""); err == nil {
		t.Fatal("停用凭证应拒解析")
	}
	// 非 llm_api 类型拒。
	if _, err := svc.Create(t.Context(), "ssh", "ssh-x", map[string]string{"address": "10.0.0.1", "username": "root", "password": "p"}, nil, "root", "", "", viewerAdmin()); err != nil {
		t.Fatalf("建 ssh 夹具失败: %v", err)
	}
	if _, err := svc.ResolveLLMCredential(t.Context(), "ssh-x", ""); err == nil {
		t.Fatal("非 llm_api 类型应拒")
	}
}

// TestLLMCredContextWindow 批三百零二：context_window 可选字段→RoleSpec.ContextTokens
// （空/非法=0 未设回落 conf 平台值；凭证路由此前窗口无来源）。
func TestLLMCredContextWindow(t *testing.T) {
	full := map[string]string{"base_url": "http://x/v1", "api_key": "k", "model": "m"}
	sp, err := llmCredFields(full)
	if err != nil || sp.ContextTokens != 0 {
		t.Fatalf("未设应为 0: %+v err=%v", sp, err)
	}
	full["context_window"] = " 128000 "
	sp, err = llmCredFields(full)
	if err != nil || sp.ContextTokens != 128000 {
		t.Fatalf("应读入窗口元数据: %+v err=%v", sp, err)
	}
	for _, bad := range []string{"", "abc", "-5", "0"} {
		m := map[string]string{"base_url": "http://x/v1", "api_key": "k", "model": "m", "context_window": bad}
		if sp, err := llmCredFields(m); err != nil || sp.ContextTokens != 0 {
			t.Fatalf("非法值 %q 应作 0 未设: %+v err=%v", bad, sp, err)
		}
	}
}
