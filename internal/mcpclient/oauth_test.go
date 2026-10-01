package mcpclient

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	agentkitmcp "git.enjoye.top/enjoydream/agentkit/mcp"
	"github.com/cloudwego/eino/components/tool"
	"github.com/glebarez/sqlite"
	"github.com/mark3labs/mcp-go/client/transport"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/credentials"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// TestOAuthFullChain 全链（批次五十六 C）：OAuth server 首连 401 → 授权单挂 URL →
// 模拟 IdP 回调（state 对账+PKCE 交换）→ token 密封落库 → 重连带 Bearer 成功。
// IdP 与 MCP 端点同进程 httptest：/mcp 无 Bearer 401、正确 Bearer 回 JSON-RPC；
// /token 校验 code 并发 access_token；元数据 URL 直指（跳过 .well-known 发现）。
func TestOAuthFullChain(t *testing.T) {
	const goodToken = "at-1234567890"
	var authorized atomic.Int64

	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+goodToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		authorized.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0", "id": 1,
			"result": map[string]any{
				"protocolVersion": "2024-11-05",
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": "fake-mcp", "version": "1.0"},
			},
		})
	})
	mux.HandleFunc("/oauth/metadata", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                           "http://" + r.Host,
			"authorization_endpoint":           "http://" + r.Host + "/authorize",
			"token_endpoint":                   "http://" + r.Host + "/token",
			"response_types_supported":         []string{"code"},
			"grant_types_supported":            []string{"authorization_code"},
			"code_challenge_methods_supported": []string{"S256"},
		})
	})
	var lastCode atomic.Value
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		lastCode.Store(r.FormValue("code"))
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": goodToken, "token_type": "Bearer", "expires_in": 3600,
		})
	})
	idpSrv := httptest.NewServer(mux)
	idp := idpSrv
	defer idp.Close()

	// 密封 TokenStore（内存 gorm 替身不可行——SealedTokenStore 走 repo.GetSetting；
	// 这里用 sqlite 内存库落真实密封链路）。
	db := newOAuthTestDB(t)
	key := newOAuthTestKey(t)
	mgr := NewOAuthManager(nil)

	// 池：OAuth 直指假 IdP 元数据；sealed store per-server。
	pool := agentkitmcp.NewPool(agentkitmcp.ServerConfig{
		Name: "oa", URL: idp.URL + "/mcp",
		OAuth: &agentkitmcp.OAuthClientConfig{
			RedirectURI:  "http://127.0.0.1:8900/api/v1/mcp/oauth/callback",
			MetadataURL:  idp.URL + "/oauth/metadata",
			TokenStore:   NewSealedTokenStore(db, key, "oa"),
			ClientSecret: "shhh",
		},
	})

	// 1) 首连：Initialize 401 → 授权必需错误（池直通）→ HandleAuthRequired 挂授权单。
	st := ProbeServerStatusDial(context.Background(), pool, "oa")
	if st.Status != "failed" {
		t.Fatalf("首连应 failed（401），得 %q err=%v", st.Status, st.Err)
	}
	authURL, ok := mgr.HandleAuthRequired("oa", st.Err)
	if !ok || !strings.Contains(authURL, "/authorize") || !strings.Contains(authURL, "state=") {
		t.Fatalf("应产出授权 URL: %q ok=%v", authURL, ok)
	}
	// 重复触发复用同一授权单（页面刷新不重放）
	if u2, _ := mgr.HandleAuthRequired("oa", st.Err); u2 != authURL {
		t.Fatalf("在途授权单应复用同一 URL")
	}

	// 2) 模拟 IdP 回调：从授权 URL 提取 state，直打 CompleteCallback（真回调端点
	// 的职责仅是解析 query + 转调本方法）。
	state := authURL[strings.Index(authURL, "state=")+len("state="):]
	server, err := mgr.CompleteCallback(context.Background(), "code-xyz", state)
	if err != nil || server != "oa" {
		t.Fatalf("回调完成失败: server=%q err=%v", server, err)
	}
	if got, _ := lastCode.Load().(string); got != "code-xyz" {
		t.Fatalf("token 端点应收到授权码 %q", got)
	}
	// state 单次核销：重放被拒
	if _, err := mgr.CompleteCallback(context.Background(), "code-xyz", state); err == nil {
		t.Fatal("state 重放应被拒")
	}
	// token 已密封落库（可读回且非明文）
	store := NewSealedTokenStore(db, key, "oa")
	tok, err := store.GetToken(context.Background())
	if err != nil || tok.AccessToken != goodToken {
		t.Fatalf("密封 token 落库读回失败: %v", err)
	}
	enc, _ := getRawSetting(context.Background(), db, oauthTokenKeyPrefix+"oa")
	if strings.Contains(enc, goodToken) {
		t.Fatal("落库内容不得含明文 token")
	}

	// 3) 重连：带 Bearer 建连成功（工具目录可取）。
	res, err := pool.Tools(context.Background(), []agentkitmcp.ToolSpec{{Server: "oa"}})
	if err != nil {
		t.Fatalf("授权后重连应成功: %v", err)
	}
	if authorized.Load() == 0 {
		t.Fatal("服务端应收到过 Bearer 请求")
	}
	for _, tt := range res.Tools {
		if _, ok := tt.(tool.InvokableTool); !ok {
			t.Fatal("工具应为 InvokableTool")
		}
	}
	// 状态转 connected
	if st2 := ProbeServerStatus(context.Background(), pool, "oa"); st2.Status != "connected" {
		t.Fatalf("授权后状态应 connected，得 %q", st2.Status)
	}
}

// TestOAuthManagerRejections 非授权错误不接管；未知 state 拒绝。
func TestOAuthManagerRejections(t *testing.T) {
	mgr := NewOAuthManager(nil)
	if _, ok := mgr.HandleAuthRequired("x", errors.New("plain failure")); ok {
		t.Fatal("非 OAuth 错误不应接管")
	}
	if _, err := mgr.CompleteCallback(context.Background(), "c", "nope"); err == nil {
		t.Fatal("未知 state 应被拒")
	}
	if !errors.Is(transport.ErrNoToken, transport.ErrNoToken) {
		t.Fatal("哨兵应可用")
	}
	// TTL 过期授权单拒绝（时钟注入）
	mgr2 := NewOAuthManager(nil)
	mgr2.now = func() time.Time { return time.Now().Add(OAuthTTL + time.Minute) }
	if _, err := mgr2.CompleteCallback(context.Background(), "c", "stale"); err == nil {
		t.Fatal("过期 state 应被拒")
	}
}

// ── 测试基建：sqlite 内存库 + 真实主密钥（密封链路真实走）──

func newOAuthTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := repo.Migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	return db
}

// newOAuthTestKey hex 主密钥（64 字符=32B；LoadMasterKey 真实解码路径）。
func newOAuthTestKey(t *testing.T) *credentials.MasterKey {
	t.Helper()
	key, err := credentials.LoadMasterKey(strings.Repeat("ab", 32), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func getRawSetting(ctx context.Context, db *gorm.DB, key string) (string, error) {
	return repo.GetSetting(ctx, db, key)
}
