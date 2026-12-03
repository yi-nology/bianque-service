// approval 补测（pkgcov ratchet：internal/service/approval 60.9% vs 基线 69.8%）。
//
// 覆盖面=**宿主适配与产品面**（状态机内核在上游 gopkg/approval，另有用例）：
// 读回镜面（超时/快速通道/提问窗）、执行凭据签发与绑定、会话授权、审批单列表与
// 方案哈希、防过期判定、待批单取消。
//
// ⚠️ 断言口径：每条用**可区分**的特征串（具体文案 / 具体字段值），
//
//	不用「只要不报错就算过」——那种断言恒真，是假绿。
package approval

import (
	"context"
	"strings"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/approvaltoken"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	gapproval "github.com/yi-nology/gopkg/approval"
)

// TestApprovalMirrorSeams 读回镜面：唯一写入口是 Set*，读回值必须与写入一致。
func TestApprovalMirrorSeams(t *testing.T) {
	svc, _, _ := dsFixture(t, 2, "restart")

	// 超时：只认正值（≤0 不改生效值）。
	svc.SetTimeout(7 * time.Minute)
	if got := svc.Timeout(); got != 7*time.Minute {
		t.Errorf("Timeout = %v，期望 7m", got)
	}
	svc.SetTimeout(0)
	if got := svc.Timeout(); got != 7*time.Minute {
		t.Errorf("SetTimeout(0) 不应改生效值，Timeout = %v", got)
	}

	// 快速通道：关闭回 (0,0)；开启回落缺省档；再关闭摘除。
	if to, risk := svc.FastTrackParams(); to != 0 || risk != 0 {
		t.Errorf("关闭时应回 (0,0)，实得 (%v,%d)", to, risk)
	}
	svc.SetFastTrack(true, 0, 0)
	to, risk := svc.FastTrackParams()
	if to != gapproval.DefaultFastTrackTimeout || risk != gapproval.DefaultFastTrackMaxRisk {
		t.Errorf("缺省档 = (%v,%d)，期望 (%v,%d)", to, risk,
			gapproval.DefaultFastTrackTimeout, gapproval.DefaultFastTrackMaxRisk)
	}
	svc.SetFastTrack(false, 0, 0)
	if to, risk := svc.FastTrackParams(); to != 0 || risk != 0 {
		t.Errorf("关闭后应回 (0,0)，实得 (%v,%d)", to, risk)
	}

	// 提问卡窗口：配置后读回配置值。
	svc.SetAskTimeout(3 * time.Minute)
	if got := svc.askWindow(); got != 3*time.Minute {
		t.Errorf("askWindow = %v，期望 3m", got)
	}

	// 审计面注入位（nil=no-op，装配期调用不得炸）。
	svc.SetAudit(nil)
}

// TestApprovalNewSecretIsRandom 缺省密钥必须随机（重启后未消费凭据校验必然失败）。
func TestApprovalNewSecretIsRandom(t *testing.T) {
	s1 := NewApprovalSecret()
	s2 := NewApprovalSecret()
	if s1 == "" || s2 == "" {
		t.Fatal("缺省密钥不应为空")
	}
	if s1 == s2 {
		t.Error("两次生成的密钥应不同（随机）")
	}
}

// TestApprovalRenderAskUserText 提问卡纯文本形态（问题 + 序号选项）。
func TestApprovalRenderAskUserText(t *testing.T) {
	got := renderAskUserText("要继续吗？", []string{"继续", "停"})
	if !strings.Contains(got, "要继续吗？") {
		t.Errorf("应含问题原文: %q", got)
	}
	if !strings.Contains(got, "1. 继续") || !strings.Contains(got, "2. 停") {
		t.Errorf("选项应带序号: %q", got)
	}
}

// TestApprovalExpiredFor deny-by-default 判定：仅「已过期 + 批准」算过期。
func TestApprovalExpiredFor(t *testing.T) {
	expired := &model.Approval{ExpiresAt: time.Now().Add(-time.Minute)}
	if !ExpiredFor(expired, "approved") {
		t.Error("过期单 + approved 应判过期")
	}
	fresh := &model.Approval{ExpiresAt: time.Now().Add(time.Minute)}
	if ExpiredFor(fresh, "approved") {
		t.Error("未过期单不应判过期")
	}
	if ExpiredFor(expired, "rejected") {
		t.Error("拒绝类决策不触发过期判定")
	}
}

// TestApprovalMintExecToken 执行凭据：未批准不签（deny by default）；签出的凭据
// 必须绑定 host/审批单/命令集（approve-what-you-execute）。
func TestApprovalMintExecToken(t *testing.T) {
	svc, _, aid := dsFixture(t, 2, "restart")
	ctx := context.Background()
	cmds := []string{"systemctl restart app"}

	if _, err := svc.MintExecToken(ctx, aid, "", cmds); err == nil {
		t.Error("缺 host 应拒签")
	}
	if _, err := svc.MintExecToken(ctx, aid, "localhost", nil); err == nil {
		t.Error("缺命令集应拒签")
	}
	if _, err := svc.MintExecToken(ctx, "不存在的单", "localhost", cmds); err == nil {
		t.Error("单据不存在应拒签")
	}
	if _, err := svc.MintExecToken(ctx, aid, "localhost", cmds); err == nil {
		t.Error("未批准单应拒签")
	} else if !strings.Contains(err.Error(), "不可签发执行凭据") {
		t.Errorf("err = %q，期望含「不可签发执行凭据」", err.Error())
	}

	if ok, err := svc.DecideSystem(ctx, aid, "approved", "补测：批准后签发"); err != nil || !ok {
		t.Fatalf("代批失败: ok=%v err=%v", ok, err)
	}
	tok, err := svc.MintExecToken(ctx, aid, "localhost", cmds)
	if err != nil {
		t.Fatalf("签发失败: %v", err)
	}
	if tok == "" {
		t.Fatal("凭据为空")
	}
	p, err := approvaltoken.Verify("test-secret", tok, "localhost", aid, cmds, time.Now())
	if err != nil {
		t.Fatalf("凭据校验失败: %v", err)
	}
	if p.ApprovalID != aid || p.Host != "localhost" {
		t.Errorf("载荷绑定不对: %+v", p)
	}
	if p.CmdHash != CanonicalCmdHash(cmds) {
		t.Errorf("cmd_hash = %q，期望 %q", p.CmdHash, CanonicalCmdHash(cmds))
	}
	if _, err := approvaltoken.Verify("test-secret", tok, "localhost", aid, []string{"rm -rf /"}, time.Now()); err == nil {
		t.Error("命令集不同不应通过校验（approve-what-you-execute）")
	}
}

// TestApprovalGrantSessionSameAndAll 会话授权：L4 恒拒；同类授权幂等保留首任操作者。
func TestApprovalGrantSessionSameAndAll(t *testing.T) {
	svc, db, _ := dsFixture(t, 2, "restart")
	ctx := context.Background()
	if err := db.AutoMigrate(&model.SessionGrant{}); err != nil {
		t.Fatalf("migrate session_grant: %v", err)
	}

	if err := svc.GrantSessionSame(ctx, "sess-1", "restart", "admin", gapproval.RiskL4); err == nil {
		t.Error("L4 不应支持会话同类授权")
	}
	if err := svc.GrantSessionAll(ctx, "sess-1", "admin", gapproval.RiskL4); err == nil {
		t.Error("L4 不应支持会话全部放行授权")
	}
	if err := svc.GrantSessionSame(ctx, "", "restart", "admin", 1); err == nil {
		t.Error("空会话应拒")
	}
	if err := svc.GrantSessionSame(ctx, "sess-1", "", "admin", 1); err == nil {
		t.Error("空方案类型应拒")
	}
	if err := svc.GrantSessionAll(ctx, "", "admin", 1); err == nil {
		t.Error("空会话应拒")
	}

	if err := svc.GrantSessionSame(ctx, "sess-1", "restart", "admin-a", 1); err != nil {
		t.Fatalf("同类授权失败: %v", err)
	}
	if err := svc.GrantSessionSame(ctx, "sess-1", "restart", "admin-b", 1); err != nil {
		t.Fatalf("重复授予应幂等: %v", err)
	}
	g, err := repo.GetSessionGrant(ctx, db, "sess-1", "restart")
	if err != nil || g == nil {
		t.Fatalf("取授权失败: err=%v", err)
	}
	if g.Approver != "admin-a" {
		t.Errorf("重复授予应保留首任操作者，实得 %q", g.Approver)
	}
	if err := svc.GrantSessionAll(ctx, "sess-1", "admin", 1); err != nil {
		t.Fatalf("全部放行授权失败: %v", err)
	}
}

// TestApprovalListAndPlanHash 审批单列表（状态/提审人过滤）与方案哈希防原样重提。
func TestApprovalListAndPlanHash(t *testing.T) {
	svc, db, aid := dsFixture(t, 2, "restart")
	ctx := context.Background()

	rows, total, err := svc.List(ctx, "", "", 10, 0)
	if err != nil {
		t.Fatalf("List 失败: %v", err)
	}
	if total != 1 || len(rows) != 1 {
		t.Fatalf("应列出 1 张单（total=%d len=%d）", total, len(rows))
	}
	if rows[0].ApprovalID != aid {
		t.Errorf("审批单号 = %q，期望 %q", rows[0].ApprovalID, aid)
	}
	if _, total, err = svc.List(ctx, "pending", "", 10, 0); err != nil || total != 1 {
		t.Errorf("按状态过滤应命中 1 张，实得 total=%d err=%v", total, err)
	}
	if _, total, err = svc.List(ctx, "approved", "", 10, 0); err != nil || total != 0 {
		t.Errorf("按状态过滤应命中 0 张，实得 total=%d err=%v", total, err)
	}
	if _, total, err = svc.List(ctx, "", rows[0].CreatedBy, 10, 0); err != nil || total != 1 {
		t.Errorf("按提审人过滤应命中 1 张，实得 total=%d err=%v", total, err)
	}
	if _, total, err = svc.List(ctx, "", "别人", 10, 0); err != nil || total != 0 {
		t.Errorf("他人提审的单不应可见，实得 total=%d err=%v", total, err)
	}

	a, err := repo.GetApproval(ctx, db, aid)
	if err != nil {
		t.Fatalf("取单失败: %v", err)
	}
	same, err := svc.HasSamePlanHash(ctx, a.CaseID, a.PlanHash)
	if err != nil || !same {
		t.Errorf("同方案哈希应命中，实得 same=%v err=%v", same, err)
	}
	diff, err := svc.HasSamePlanHash(ctx, a.CaseID, "别的哈希")
	if err != nil || diff {
		t.Errorf("不同方案哈希不应命中，实得 same=%v err=%v", diff, err)
	}
}

// TestApprovalCancelPending 待批单取消：只允许 pending → cancelled 一次迁移。
func TestApprovalCancelPending(t *testing.T) {
	svc, db, aid := dsFixture(t, 2, "restart")
	ctx := context.Background()

	ok, err := svc.CancelPending(ctx, aid, "user-a", "用户取消")
	if err != nil || !ok {
		t.Fatalf("取消待批单失败: ok=%v err=%v", ok, err)
	}
	a, err := repo.GetApproval(ctx, db, aid)
	if err != nil {
		t.Fatalf("取单失败: %v", err)
	}
	if a.Status != "cancelled" {
		t.Errorf("状态 = %q，期望 cancelled", a.Status)
	}
	if ok, _ := svc.CancelPending(ctx, aid, "user-a", "再取消"); ok {
		t.Error("二次取消应失败")
	}
}
