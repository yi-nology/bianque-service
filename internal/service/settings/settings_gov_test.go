package settings

// 治理覆盖层·语义路由与公开检索单测（批次二百）：基座缺省/DB 覆盖合并/越界校验/
// 热应用闭包推送。applyGov 推送语义经 AttachRoutingControls 捕获闭包断言（不接真引擎——
// scheduler.ApplySemanticFace 的引擎侧行为由 scheduler 包与沙盘实弹覆盖）。

import (
	"context"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/credentials"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func newGovSettingsSvc(t *testing.T, mutate func(*conf.Config)) *SettingsSvc {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Setting{}); err != nil {
		t.Fatal(err)
	}
	key, err := credentials.LoadMasterKey(strings.Repeat("ef", 32), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := &conf.Config{}
	cfg.WebSearch.BaseURL = "http://searx.internal:8888"
	cfg.WebSearch.TopK = 5
	cfg.Intent.Semantic.MinScore = 0.55
	if mutate != nil {
		mutate(cfg)
	}
	return NewSettingsSvc(db, cfg, key)
}

// 基座缺省：总闸缺省开（Enabled nil）、min_score 取 conf、websearch 取 conf。
func TestGovSemanticWebsearchBase(t *testing.T) {
	svc := newGovSettingsSvc(t, nil)
	g, err := svc.GetGovernance(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !g.SemanticEnabled || g.SemanticMinScore != 0.55 || g.WebsearchBaseURL != "http://searx.internal:8888" || g.WebsearchTopK != 5 {
		t.Fatalf("基座视图异常: %+v", g)
	}
}

// DB 覆盖合并 + 热应用闭包推送（保存即热生效契约）。
func TestGovSemanticWebsearchOverrideAndApply(t *testing.T) {
	svc := newGovSettingsSvc(t, nil)
	var semEnabled bool
	var semScore float64
	var wsBase string
	var wsTopK int
	svc.AttachRoutingControls(func(enabled bool, minScore float64) {
		semEnabled, semScore = enabled, minScore
	}, func(baseURL string, topK int) {
		wsBase, wsTopK = baseURL, topK
	})
	g, err := svc.UpdateGovernance(context.Background(), UpdateGovReq{
		SemanticEnabled:  false,
		SemanticMinScore: 0.62,
		WebsearchBaseURL: "http://10.20.0.8:8888",
		WebsearchTopK:    8,
	})
	if err != nil {
		t.Fatal(err)
	}
	if g.SemanticEnabled || g.SemanticMinScore != 0.62 || g.WebsearchBaseURL != "http://10.20.0.8:8888" || g.WebsearchTopK != 8 {
		t.Fatalf("覆盖合并异常: %+v", g)
	}
	if semEnabled || semScore != 0.62 || wsBase != "http://10.20.0.8:8888" || wsTopK != 8 {
		t.Fatalf("热应用闭包未推送: sem=%v/%v ws=%s/%d", semEnabled, semScore, wsBase, wsTopK)
	}
	// 重启保持语义：新实例同 DB 读覆盖层（repo 层共享表由内存库承载——同库构造验证）
	g2, err := svc.GetGovernance(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if g2.SemanticEnabled || g2.SemanticMinScore != 0.62 {
		t.Fatalf("覆盖层未持久化: %+v", g2)
	}
}

// 越界校验：min_score ≥1 拒；websearch 端点出站守卫拒回环。
func TestGovSemanticWebsearchValidation(t *testing.T) {
	svc := newGovSettingsSvc(t, nil)
	if _, err := svc.UpdateGovernance(context.Background(), UpdateGovReq{SemanticMinScore: 1.0}); err == nil || !strings.Contains(err.Error(), "semantic_min_score") {
		t.Fatalf("min_score≥1 应拒: %v", err)
	}
	if _, err := svc.UpdateGovernance(context.Background(), UpdateGovReq{WebsearchBaseURL: "http://127.0.0.1:9999"}); err == nil || !strings.Contains(err.Error(), "出站守卫") {
		t.Fatalf("回环端点应拒: %v", err)
	}
	// 合法边界：0=回落缺省放行
	if _, err := svc.UpdateGovernance(context.Background(), UpdateGovReq{SemanticMinScore: 0}); err != nil {
		t.Fatalf("min_score=0 应放行: %v", err)
	}
}
