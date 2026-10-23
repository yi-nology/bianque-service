package credential

// HTTP 探测 headers/method 扩展单测（批次一百八十三）：带鉴权头的探测此前表达不了
//（裸 GET 硬编码，401 也算可达）——扩后 def 可声明 method（GET|HEAD 白名单）与
// headers（${field} 插值），「200=好/401=凭证坏」的鉴权探测成为一等能力。

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/credentials"
	"git.enjoye.top/enjoydream/bianque/internal/egress"
	model "git.enjoye.top/enjoydream/bianque/internal/model"
	identity "git.enjoye.top/enjoydream/bianque/internal/service/identity"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

const probeDefYAML = `api_version: credential.bianque.io/v1
kind: CredentialType
metadata:
  name: probehd
  title: 探头
  maturity: experimental
  category: generic
spec:
  fields:
    - name: base_url
      title: 地址
      kind: string
      required: true
    - name: token
      title: 凭据
      kind: secret
  test:
    http:
      url: "${base_url}/whoami"
      method: HEAD
      headers:
        X-Probe: "${name}"
        Authorization: "Bearer ${token}"
      expect_status: "200"
  inject:
    env:
      - name: X_URL
        value: "${base_url}"
`

func newProbeSvc(t *testing.T, defYAML string) *CredentialSvc {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "probehd.yaml"), []byte(defYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	reg, errs := credentials.NewRegistryFrom(os.DirFS(dir))
	if len(errs) != 0 {
		t.Fatalf("registry: %v", errs)
	}
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "t.db")))
	if err != nil {
		t.Fatalf("sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.Credential{}, &model.Event{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	key, err := credentials.LoadMasterKey(strings.Repeat("cd", 32), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store := credentials.NewStore(db, key, reg)
	svc := NewCredentialSvc(db, nil, reg, store, key, nil)
	// 测试夹具缝：探测目标是 httptest 假服务器（127.0.0.1），而生产面按
	// 「回环=危险」**刻意拒回环**（防 DNS 改口到 127.0.0.1 的 rebinding）
	// ⇒ 不开缝，探测必以「探测不可达」的形式**假红**。
	// ⚠️ 这个缝**只开在测试里**：生产装配不调它（判据见 TestProbePolicyDefaultsToNoLoopback）。
	svc.SetProbeFixture(true)
	return svc
}

// TestProbePolicyDefaultsToNoLoopback 钉住「生产面仍拒回环」这条不变量。
//
// ⭐ 这条判据是本缝的**牙齿**：它断言的是「默认（不显式开缝）时探针面拒回环」，
// 而**不是**「测试能通」——后者只证明缝开着，不能证明缝没被误开到生产。
// 变异验证：把 probePolicy() 里的 fixture 分支去掉 / 把默认值改成 TestFixture
// ⇒ 本用例变红（探针打回环目标被判「被出站守卫拒绝」）。
func TestProbePolicyDefaultsToNoLoopback(t *testing.T) {
	svc := &CredentialSvc{}
	if svc.probePolicy() != egress.PrivateNoLoopback {
		t.Fatalf("生产面放行面必须是 PrivateNoLoopback（拒回环），实得 %+v", svc.probePolicy())
	}
	// 开缝后放行面放宽（但守卫仍在——云元数据/链路本地段仍恒拒）。
	svc.SetProbeFixture(true)
	if svc.probePolicy() != egress.TestFixture() {
		t.Fatalf("测试缝放行面必须是 TestFixture，实得 %+v", svc.probePolicy())
	}
	// 缝放开回环，但**云元数据恒拒**这条不变量不受影响。
	if err := svc.probePolicy().Check("http://169.254.169.254/latest/meta-data/"); err == nil {
		t.Fatal("测试缝也不该放行云元数据地址")
	}
}

func TestCredentialHTTPProbeMethodHeaders(t *testing.T) {
	gotMethod, gotAuth, gotProbe := "", "", ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotAuth, gotProbe = r.Method, r.Header.Get("Authorization"), r.Header.Get("X-Probe")
		if r.Method == http.MethodHead && r.Header.Get("Authorization") == "Bearer tok-1" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	svc := newProbeSvc(t, probeDefYAML)
	// 预算 30s（原 5s）：本组用例是 sqlite 支撑的 DB 用例，-race 下全量并行
	// 单例可跑 12s+（实测 make race 全量时 5s 预算被打穿 → 用例假红；
	// 单独跑必绿）。预算是**兜挂死**的，不是断言时序的——给足 race 插桩开销。
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := svc.Create(ctx, "probehd", "probe-1", map[string]string{"base_url": srv.URL, "token": "tok-1"}, nil, "t", "", "", adminViewerOf()); err != nil {
		t.Fatal(err)
	}
	res, err := svc.Test(ctx, "probe-1", "t")
	if err != nil || !res.Supported || !res.OK {
		t.Fatalf("鉴权探测应通过: %+v err=%v", res, err)
	}
	if gotMethod != http.MethodHead || gotAuth != "Bearer tok-1" || gotProbe != "probe-1" {
		t.Fatalf("method/headers 插值异常: method=%s auth=%q probe=%q", gotMethod, gotAuth, gotProbe)
	}
	// 凭据错误 → 401 → OK=false（裸 GET 时代 401 也算「可达」的假阴性不再有）
	if _, err := svc.Create(ctx, "probehd", "probe-2", map[string]string{"base_url": srv.URL, "token": "wrong"}, nil, "t", "", "", adminViewerOf()); err != nil {
		t.Fatal(err)
	}
	res2, err := svc.Test(ctx, "probe-2", "t")
	if err != nil || !res2.Supported || res2.OK || !strings.Contains(res2.Reason, "401") {
		t.Fatalf("坏凭据应 401 显形: %+v err=%v", res2, err)
	}
}

// method 白名单：def 声明 POST → 加载期校验拒绝（写方法不进测试面）。
func TestCredentialHTTPProbeMethodWhitelist(t *testing.T) {
	bad := strings.Replace(probeDefYAML, "method: HEAD", "method: POST", 1)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "probehd.yaml"), []byte(bad), 0o600); err != nil {
		t.Fatal(err)
	}
	_, errs := credentials.NewRegistryFrom(os.DirFS(dir))
	if len(errs) == 0 || !strings.Contains(errs[0].Error(), "GET|HEAD") {
		t.Fatalf("POST 应被校验拒绝: %v", errs)
	}
}

func adminViewerOf() identity.Viewer {
	return identity.Viewer{Identity: "tester", Role: bianqueauth.RoleAdmin}
}
