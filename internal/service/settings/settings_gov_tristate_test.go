package settings

// 治理覆盖层三态合并判据（批次四百七十一）。
//
// 钉的是「0/空=回落基座」契约缺口的回归：
// 旧实现 UpdateGovernance 把 &req.X 全量写进覆盖层（指针恒非 nil）⇒
// 保存一次即把**所有字段**钉死在提交值上，「回落文件基座」分支从未执行；
// 且旧契约宣称「0=回落」——真按它执行会把显式 0 折算成默认值，
// 抹掉 session_timeout=0 的「关闭墙钟」语义（安全面语义翻转）。
//
// 三态语义（与 idl/settings.thrift 对齐）：
//   nil       = 缺席 ⇒ 回落文件基座（覆盖层不存该键）
//   显式零值  = 该值本身 ⇒ 写覆盖层（0/空串/false 各有各的执行语义）

import (
	"context"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
)

// 显式 0 是「0」本身，不是「回落」信号；缺席才回落。
func TestGovTriStateExplicitZeroNotFallback(t *testing.T) {
	svc := newGovSettingsSvc(t, nil) // 基座 min_score=0.55
	g, err := svc.UpdateGovernance(context.Background(), UpdateGovReq{SemanticMinScore: pf(0)})
	if err != nil {
		t.Fatal(err)
	}
	if g.SemanticMinScore != 0 {
		t.Fatalf("显式 0 被折算成了别的值（0 再次兼任回落信号）: %+v", g)
	}
	if len(g.OverriddenFields) != 1 || g.OverriddenFields[0] != "semantic_min_score" {
		t.Fatalf("显式 0 应记为已覆盖: %+v", g.OverriddenFields)
	}
	// 缺席（全 nil）⇒ 全部回落文件基座
	g2, err := svc.UpdateGovernance(context.Background(), UpdateGovReq{})
	if err != nil {
		t.Fatal(err)
	}
	if g2.SemanticMinScore != 0.55 {
		t.Fatalf("缺席应回落基座 0.55: %+v", g2)
	}
	if len(g2.OverriddenFields) != 0 {
		t.Fatalf("回落后覆盖清单应为空: %+v", g2.OverriddenFields)
	}
}

// 只提交一个字段时，其余字段不得被钉死（旧实现保存一次全字段钉死——死条文回归）。
func TestGovTriStateAbsentFallsBackToBase(t *testing.T) {
	svc := newGovSettingsSvc(t, func(c *conf.Config) { c.Scheduler.SessionTimeout = conf.Duration(30 * time.Minute) })
	g, err := svc.UpdateGovernance(context.Background(), UpdateGovReq{WebsearchTopK: pi(8)})
	if err != nil {
		t.Fatal(err)
	}
	if g.WebsearchTopK != 8 {
		t.Fatalf("显式提交字段应被覆盖: %+v", g)
	}
	// 未提交字段一律回落基座（逐字段断言，防「全量钉死」复辟）
	if g.WebsearchBaseURL != "http://searx.internal:8888" || g.SemanticMinScore != 0.55 ||
		g.WebsearchTopK == 5 || g.SessionTimeoutMinutes != 30 {
		t.Fatalf("缺席字段未回落基座: %+v", g)
	}
	if len(g.OverriddenFields) != 1 || g.OverriddenFields[0] != "websearch_top_k" {
		t.Fatalf("覆盖清单应只含显式提交字段: %+v", g.OverriddenFields)
	}
}

// session_timeout=0 的执行语义=**关闭会话墙钟**（GovSettings 注释）⇒ 显式 0 必须
// 原样保留（含推执行侧的精确时长），不得折算成默认值；缺席才回落基座。
// 这是本缺口里唯一带安全面语义翻转的字段：旧「0=回落默认」契约会把
// 「关闭墙钟」翻译成「30 分钟」或反之，两个方向都是行为面错误。
func TestGovTriStateSessionTimeoutZeroIsOffNotFallback(t *testing.T) {
	svc := newGovSettingsSvc(t, func(c *conf.Config) { c.Scheduler.SessionTimeout = conf.Duration(30 * time.Minute) })
	g, err := svc.UpdateGovernance(context.Background(), UpdateGovReq{SessionTimeoutMinutes: pi(0)})
	if err != nil {
		t.Fatal(err)
	}
	if g.SessionTimeoutMinutes != 0 {
		t.Fatalf("显式 0 被折算（关墙钟语义被抹掉）: %+v", g)
	}
	// 推执行侧用精确时长（applyTimeouts）⇒ 精确值也必须是 0=关闭，不是 30min
	if g.sessionTimeout != 0 {
		t.Fatalf("精确时长未保持关闭语义: %v", g.sessionTimeout)
	}
	// 缺席 ⇒ 回落基座 30 分钟（精确时长同律）
	g2, err := svc.UpdateGovernance(context.Background(), UpdateGovReq{})
	if err != nil {
		t.Fatal(err)
	}
	if g2.SessionTimeoutMinutes != 30 || g2.sessionTimeout != 30*time.Minute {
		t.Fatalf("缺席应回落基座 30 分钟: %+v %v", g2, g2.sessionTimeout)
	}
}

// 布尔显式 false 是「false」本身：基座 true 时显式 false 覆盖、缺席回落 true。
// （旧前端 Switch 二值全量提交 ⇒ 基座开了的开关会被一次无关保存静默压掉——
// 批次四百七十 ⑥ 留账的本体。）
func TestGovTriStateExplicitFalseOverridesBase(t *testing.T) {
	svc := newGovSettingsSvc(t, func(c *conf.Config) { c.Intent.Semantic.Enabled = nil }) // 总闸缺省开
	g, err := svc.UpdateGovernance(context.Background(), UpdateGovReq{SemanticEnabled: pb(false)})
	if err != nil {
		t.Fatal(err)
	}
	if g.SemanticEnabled {
		t.Fatalf("显式 false 被基座 true 压掉: %+v", g)
	}
	g2, err := svc.UpdateGovernance(context.Background(), UpdateGovReq{})
	if err != nil {
		t.Fatal(err)
	}
	if !g2.SemanticEnabled {
		t.Fatalf("缺席应回落基座（开）: %+v", g2)
	}
}
