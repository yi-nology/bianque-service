package settings

// 治理写面校验 + 显式 0 存活 + 精确时长回落（批次四百七十二）。
//
// 钉三件事：
// ① 写面拒绝「0/空串没有业务语义」的字段（approval/fast_track/top_k/notify_channel）——
//    「缺省」只属于文件基座，别让下游静默归一把显式 0 偷换成缺省值；
// ② 有真实 0 语义的字段照收（session 关墙钟/step 不限/min_score 全命中），
//    且显式 0 能活到执行侧闭包（不被 govBase/SetSemanticFace 二次归一改写）；
// ③ 回落基座用**精确时长**（conf 可配 30s，整分钟视图截断成 0 不能变成「不推」——
//    回落不回到底）。

import (
	"context"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/service/approval"
)

// ① 0/空串无业务语义的字段：显式提交即拒。
func TestGovWriteFaceRejectsMeaninglessZeroAndEmpty(t *testing.T) {
	cases := []struct {
		name string
		req  UpdateGovReq
	}{
		{"approval_timeout=0", UpdateGovReq{ApprovalTimeoutMinutes: pi(0)}},
		{"approval_timeout=1441", UpdateGovReq{ApprovalTimeoutMinutes: pi(1441)}},
		{"fast_track_timeout=0", UpdateGovReq{FastTrackTimeoutMinutes: pi(0)}},
		{"fast_track_max_risk=0", UpdateGovReq{FastTrackMaxRisk: pi(0)}},
		{"fast_track_max_risk=5", UpdateGovReq{FastTrackMaxRisk: pi(5)}},
		{"websearch_top_k=0", UpdateGovReq{WebsearchTopK: pi(0)}},
		{"websearch_top_k=21", UpdateGovReq{WebsearchTopK: pi(21)}},
		{"notify_channel 空串", UpdateGovReq{NotifyChannel: ps("")}},
		{"notify_channel 非枚举", UpdateGovReq{NotifyChannel: ps("telegram")}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := newGovSettingsSvc(t, nil)
			if _, err := svc.UpdateGovernance(context.Background(), tc.req); err == nil {
				t.Fatalf("应拒绝 %s（0/空串对这些字段没有业务语义）", tc.name)
			}
			// 被拒的写入不得落覆盖层。
			g, err := svc.GetGovernance(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(g.OverriddenFields) != 0 {
				t.Fatalf("被拒写入不应落覆盖层: %v", g.OverriddenFields)
			}
		})
	}
}

// ② 真实 0 语义照收，且显式 0 活到执行侧闭包（不被二次归一改写成缺省值）。
func TestGovWriteFaceAcceptsRealZeroSemantics(t *testing.T) {
	svc := newGovSettingsSvc(t, nil)
	gotScore := -1.0
	svc.AttachRoutingControls(func(_ bool, minScore float64) { gotScore = minScore }, nil)
	g, err := svc.UpdateGovernance(context.Background(), UpdateGovReq{
		SessionTimeoutMinutes: pi(0), StepTimeoutSeconds: pi(0), SemanticMinScore: pf(0),
	})
	if err != nil {
		t.Fatalf("真实 0 语义字段应照收: %v", err)
	}
	if g.SemanticMinScore != 0 {
		t.Fatalf("显式 min_score=0（全命中）被改写成 %v", g.SemanticMinScore)
	}
	if g.sessionTimeout != 0 || g.stepTimeout != 0 {
		t.Fatalf("session/step 显式 0（关墙钟/不限）被改写: %v/%v", g.sessionTimeout, g.stepTimeout)
	}
	if gotScore != 0 {
		t.Fatalf("显式 0 应活到执行侧闭包，got %v", gotScore)
	}
	// 覆盖态如实上报（0 是钉住的显式值，不是缺席）。
	want := map[string]bool{"session_timeout_minutes": true, "step_timeout_seconds": true, "semantic_min_score": true}
	for _, f := range g.OverriddenFields {
		delete(want, f)
	}
	if len(want) != 0 {
		t.Fatalf("显式 0 字段应上报为覆盖: 缺 %v（实际 %v）", want, g.OverriddenFields)
	}
}

// ③ 回落基座推**精确时长**：conf 30s/90s 的基座在覆盖层清空后必须精确回灌执行侧——
// 旧实现按整分钟视图推（30s 截断成 0 ⇒ >0 守卫跳过 ⇒ 保持旧覆盖值=回落不回到底）。
func TestGovApprovalTimeoutPreciseFallback(t *testing.T) {
	svc := newGovSettingsSvc(t, func(c *conf.Config) {
		c.Approval.Timeout = conf.Duration(30 * time.Second)
		c.Approval.FastTrack.Enabled = true
		c.Approval.FastTrack.Timeout = conf.Duration(90 * time.Second)
		c.Approval.FastTrack.MaxRisk = 1
	})
	approvals := approval.NewApprovalSvc(nil, nil, time.Minute, "test-secret")
	svc.AttachGovernance(approvals, nil, nil)

	// 显式钉住：10 分钟 / 2 分钟。
	if _, err := svc.UpdateGovernance(context.Background(), UpdateGovReq{
		ApprovalTimeoutMinutes: pi(10), FastTrackTimeoutMinutes: pi(2),
	}); err != nil {
		t.Fatal(err)
	}
	if approvals.Timeout() != 10*time.Minute {
		t.Fatalf("显式 10 分钟未生效: %v", approvals.Timeout())
	}
	if ft, _ := approvals.FastTrackParams(); ft != 2*time.Minute {
		t.Fatalf("显式 2 分钟未生效: %v", ft)
	}

	// 全缺席=全回落基座 ⇒ 精确 30s/90s（不是保持 10min/2min，也不是被分钟截断跳过）。
	if _, err := svc.UpdateGovernance(context.Background(), UpdateGovReq{}); err != nil {
		t.Fatal(err)
	}
	if approvals.Timeout() != 30*time.Second {
		t.Fatalf("回落不回到底: 期望 30s, got %v", approvals.Timeout())
	}
	if ft, _ := approvals.FastTrackParams(); ft != 90*time.Second {
		t.Fatalf("快速档回落不回到底: 期望 90s, got %v", ft)
	}
	// 生效视图按整分钟展示（截断只影响显示）；精确值在私有字段供执行侧。
	g, err := svc.GetGovernance(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if g.approvalTimeout != 30*time.Second || g.fastTrackTimeout != 90*time.Second {
		t.Fatalf("精确值应保留: %v/%v", g.approvalTimeout, g.fastTrackTimeout)
	}
}
