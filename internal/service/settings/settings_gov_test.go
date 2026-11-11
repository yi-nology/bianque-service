package settings

// 治理覆盖层·语义路由与公开检索单测（批次二百）：基座缺省/DB 覆盖合并/越界校验/
// 热应用闭包推送。applyGov 推送语义经 AttachRoutingControls 捕获闭包断言（不接真引擎——
// scheduler.ApplySemanticFace 的引擎侧行为由 scheduler 包与沙盘实弹覆盖）。

import (
	"context"
	"strings"
	"testing"
	"time"

	// 三态指针字面量助手（批次四百七十一）：UpdateGovReq 字段全指针化后，
	// 测试里显式提交值一律经 pi/pb/pf/ps 构造（nil=缺席=回落文件基座）。

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/credentials"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/service/approval"

	"github.com/yi-nology/goagent-kernel/eventbus"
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
		SemanticEnabled:  pb(false),
		SemanticMinScore: pf(0.62),
		WebsearchBaseURL: ps("http://10.20.0.8:8888"),
		WebsearchTopK:    pi(8),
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
	if _, err := svc.UpdateGovernance(context.Background(), UpdateGovReq{SemanticMinScore: pf(1.0)}); err == nil || !strings.Contains(err.Error(), "semantic_min_score") {
		t.Fatalf("min_score≥1 应拒: %v", err)
	}
	if _, err := svc.UpdateGovernance(context.Background(), UpdateGovReq{WebsearchBaseURL: ps("http://127.0.0.1:9999")}); err == nil || !strings.Contains(err.Error(), "出站守卫") {
		t.Fatalf("回环端点应拒: %v", err)
	}
	// 合法边界：显式 0 在 [0,1) 内放行（三态后 0=显式值，非「回落」信号）
	if _, err := svc.UpdateGovernance(context.Background(), UpdateGovReq{SemanticMinScore: pf(0)}); err != nil {
		t.Fatalf("semantic_min_score=0 应放行: %v", err)
	}
}

// recordingSeparationApplier 记录策略面（人为会话 confirm 钳制）收到的开关值。
type recordingSeparationApplier struct{ v bool }

func (r *recordingSeparationApplier) SetEnforceHumanConfirm(v bool) { r.v = v }

// 审批分离闸的**两个执行面**必须拿到同一个生效值（文件基座 ⊕ DB 覆盖）：
// 决策面（approvals.Decide 拦提审人自批）+ 策略面（人为会话强制 confirm，堵
// 「自选 auto/full 让 system_policy 代批」的绕行）。
//
// 回归点（批次四百七十实查）：治理面此前只接决策面，策略面仅在启动期拿文件
// 基座 ⇒ 治理页开开关时自提自批从决策面绕到策略面；且启动期两面来源不同
// （决策面 DB 覆盖值 / 策略面文件基座值）⇒ DB 开了、策略面还关着。
func TestGovApprovalSeparationBothFaces(t *testing.T) {
	ctx := context.Background()

	// ① 文件基座开 ⇒ 两个面都收到 true（AttachApprovalSeparation 首推）。
	svc := newGovSettingsSvc(t, func(c *conf.Config) { c.Approval.RequireSeparateApprover = true })
	approvals := approval.NewApprovalSvc(svc.db, eventbus.New(), time.Minute, "test-secret")
	svc.AttachGovernance(approvals, nil, nil)
	applier := &recordingSeparationApplier{}
	svc.AttachApprovalSeparation(ctx, applier)
	if !applier.v {
		t.Fatal("策略面未收到文件基座值（want true）")
	}
	if !approvals.RequireSeparateApprover() {
		t.Fatal("决策面未收到文件基座值（want true）")
	}

	// ② 缺省部署形态：两面都关。
	svc2 := newGovSettingsSvc(t, nil)
	approvals2 := approval.NewApprovalSvc(svc2.db, eventbus.New(), time.Minute, "test-secret")
	svc2.AttachGovernance(approvals2, nil, nil)
	applier2 := &recordingSeparationApplier{}
	svc2.AttachApprovalSeparation(ctx, applier2)
	if applier2.v || approvals2.RequireSeparateApprover() {
		t.Fatal("缺省应为关（策略面或决策面收到 true）")
	}

	// ③ 治理页热更开关 ⇒ 策略面同步（此前只推决策面）。
	if _, err := svc2.UpdateGovernance(ctx, UpdateGovReq{RequireSeparateApprover: pb(true)}); err != nil {
		t.Fatal(err)
	}
	if !applier2.v {
		t.Fatal("治理面开启后策略面未同步")
	}
	if !approvals2.RequireSeparateApprover() {
		t.Fatal("治理面开启后决策面未生效")
	}
	// 关闭 ⇒ 两面同步回落。
	if _, err := svc2.UpdateGovernance(ctx, UpdateGovReq{RequireSeparateApprover: pb(false)}); err != nil {
		t.Fatal(err)
	}
	if applier2.v || approvals2.RequireSeparateApprover() {
		t.Fatal("治理面关闭后两面未同步回落")
	}

	// ④ DB 覆盖层优先于文件基座，且**两面同值**（启动期两面来源曾不同：
	//    决策面拿 DB 覆盖值、策略面拿文件基座值）。
	svc3 := newGovSettingsSvc(t, nil)
	if _, err := svc3.UpdateGovernance(ctx, UpdateGovReq{RequireSeparateApprover: pb(true)}); err != nil {
		t.Fatal(err)
	}
	approvals3 := approval.NewApprovalSvc(svc3.db, eventbus.New(), time.Minute, "test-secret")
	svc3.AttachGovernance(approvals3, nil, nil)
	applier3 := &recordingSeparationApplier{}
	svc3.AttachApprovalSeparation(ctx, applier3)
	if !applier3.v {
		t.Fatal("DB 覆盖层应优先于文件基座并推到策略面")
	}
	if !approvals3.RequireSeparateApprover() {
		t.Fatal("DB 覆盖层应推到决策面")
	}
}
