package repo

// 审批域数据访问的行为判定（覆盖率补齐批次）：
//
// 本文件钉的是**决策点的语义**，不是「CRUD 能不能跑通」：
//  1. approve（带 tokenHash）强制未过期——过期单放行是 deny-by-default 红线洞
//     （超时定时器重启即丢、Sweep 周期窗口内 pending 行仍在）；
//  2. reject（不带 tokenHash）对过期单恒允许（安全方向的显式操作）；
//  3. 决策 CAS：仅 pending 可迁移，他方已决策 ⇒ 零行（调用方回 409）；
//  4. 令牌一次性核销：哈希匹配 + 未使用 + approved 三条件同时成立才核销；
//  5. 过期扫描只捞「pending 且到期」，已决策单不被改写；
//  6. 列表与计数同口径过滤（status/creator），creator 非空时历史匿名单据不可见；
//  7. 防重提哈希：同 case + 同 plan_hash 判重（驳回后原样重提的面）。

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/oekit/gormx/tenant"
	ekiterrors "github.com/oekit/pkg/errors"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// seedApproval 落一张审批单（默认值补齐，避免 not null 列踩空）。
func seedApproval(t *testing.T, ctx context.Context, db *gorm.DB, id, sessionID, creator, status string, expires time.Time) *model.Approval {
	t.Helper()
	a := &model.Approval{
		ApprovalID:  id,
		SessionID:   sessionID,
		CaseID:      "case-" + id,
		PlanHash:    "plan-" + id,
		RequestType: "kill",
		Status:      status,
		CreatedBy:   creator,
		ExpiresAt:   expires,
	}
	if err := CreateApproval(ctx, db, a); err != nil {
		t.Fatalf("落审批单 %s 失败: %v", id, err)
	}
	return a
}

// 判据 1：过期单不得被 approve（带 tokenHash ⇒ 强制 expires_at > now）。
func TestDecideApprovalExpiredCannotBeApproved(t *testing.T) {
	db, ctx := repoFixture(t)
	seedApproval(t, ctx, db, "ap-expired", "s1", "alice", model.ApprovalPending, time.Now().Add(-time.Minute))

	ok, err := DecideApproval(ctx, db, "ap-expired", model.ApprovalApproved, "admin", "同意", "hash-x")
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("过期单不得被批准（deny-by-default 红线）")
	}
	row, err := GetApproval(ctx, db, "ap-expired")
	if err != nil {
		t.Fatal(err)
	}
	if row.Status != model.ApprovalPending {
		t.Fatalf("过期单状态不得被改写: %s", row.Status)
	}
	if row.DecidedBy != "" || row.DecidedAt != nil {
		t.Fatalf("零行决策不得落决策人/决策时间: by=%q at=%v", row.DecidedBy, row.DecidedAt)
	}
	if row.DecideTokenHash != "" {
		t.Fatalf("零行决策不得签发令牌: %q", row.DecideTokenHash)
	}
}

// 判据 1b：未过期单 approve 命中，并落全部决策列（含令牌哈希）。
func TestDecideApprovalFreshApprovalSignsToken(t *testing.T) {
	db, ctx := repoFixture(t)
	seedApproval(t, ctx, db, "ap-fresh", "s1", "alice", model.ApprovalPending, time.Now().Add(time.Hour))

	ok, err := DecideApproval(ctx, db, "ap-fresh", model.ApprovalApproved, "admin", "同意", "hash-ok")
	if err != nil || !ok {
		t.Fatalf("未过期单应可批准: ok=%v err=%v", ok, err)
	}
	row, err := GetApproval(ctx, db, "ap-fresh")
	if err != nil {
		t.Fatal(err)
	}
	if row.Status != model.ApprovalApproved {
		t.Fatalf("状态应迁至 approved: %s", row.Status)
	}
	if row.DecidedBy != "admin" || row.DecisionNote != "同意" {
		t.Fatalf("决策列应落库: by=%q note=%q", row.DecidedBy, row.DecisionNote)
	}
	if row.DecidedAt == nil {
		t.Fatal("决策时间应落库")
	}
	if row.DecideTokenHash != "hash-ok" {
		t.Fatalf("令牌哈希应落库: %q", row.DecideTokenHash)
	}
}

// 判据 2：reject 不签令牌，对过期单恒允许（安全方向的显式操作）。
func TestDecideApprovalRejectAllowedOnExpired(t *testing.T) {
	db, ctx := repoFixture(t)
	seedApproval(t, ctx, db, "ap-exp", "s1", "alice", model.ApprovalPending, time.Now().Add(-time.Hour))

	ok, err := DecideApproval(ctx, db, "ap-exp", model.ApprovalRejected, "admin", "拒绝", "")
	if err != nil || !ok {
		t.Fatalf("过期单应可被拒绝: ok=%v err=%v", ok, err)
	}
	row, err := GetApproval(ctx, db, "ap-exp")
	if err != nil {
		t.Fatal(err)
	}
	if row.Status != model.ApprovalRejected {
		t.Fatalf("状态应迁至 rejected: %s", row.Status)
	}
	if row.DecideTokenHash != "" {
		t.Fatalf("reject 不得签发令牌: %q", row.DecideTokenHash)
	}
}

// 判据 3：决策 CAS——仅 pending 可迁移；他方已决策 ⇒ 零行（竞态失败）。
func TestDecideApprovalOnlyPendingTransitions(t *testing.T) {
	db, ctx := repoFixture(t)
	seedApproval(t, ctx, db, "ap-cas", "s1", "alice", model.ApprovalPending, time.Now().Add(time.Hour))

	if ok, err := DecideApproval(ctx, db, "ap-cas", model.ApprovalApproved, "admin", "同意", "h1"); err != nil || !ok {
		t.Fatalf("首次决策应命中: ok=%v err=%v", ok, err)
	}
	// loser：他方已决策 ⇒ 零行
	ok, err := DecideApproval(ctx, db, "ap-cas", model.ApprovalRejected, "other", "拒绝", "")
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("已决策单不得被二次决策（CAS 守卫失效）")
	}
	row, err := GetApproval(ctx, db, "ap-cas")
	if err != nil {
		t.Fatal(err)
	}
	if row.Status != model.ApprovalApproved || row.DecidedBy != "admin" {
		t.Fatalf("winner 决策不得被 loser 覆盖: status=%s by=%q", row.Status, row.DecidedBy)
	}
}

// 判据 4：令牌一次性核销——哈希匹配 + 未使用 + approved 三条件同时成立。
func TestConsumeTokenOneShot(t *testing.T) {
	db, ctx := repoFixture(t)
	seedApproval(t, ctx, db, "ap-tok", "s1", "alice", model.ApprovalApproved, time.Now().Add(time.Hour))
	if err := db.WithContext(ctx).Model(&model.Approval{}).
		Where("approval_id = ?", "ap-tok").UpdateColumn("decide_token_hash", "hash-1").Error; err != nil {
		t.Fatal(err)
	}

	// 错哈希不核销
	if ok, err := ConsumeToken(ctx, db, "ap-tok", "wrong"); err != nil || ok {
		t.Fatalf("错哈希不得核销: ok=%v err=%v", ok, err)
	}
	// 正确哈希首次核销
	if ok, err := ConsumeToken(ctx, db, "ap-tok", "hash-1"); err != nil || !ok {
		t.Fatalf("首次核销应命中: ok=%v err=%v", ok, err)
	}
	// 二次核销（一次性）必须失败
	if ok, err := ConsumeToken(ctx, db, "ap-tok", "hash-1"); err != nil || ok {
		t.Fatalf("令牌不得二次核销: ok=%v err=%v", ok, err)
	}
	// 非 approved 状态不得核销
	seedApproval(t, ctx, db, "ap-pend", "s1", "alice", model.ApprovalPending, time.Now().Add(time.Hour))
	if err := db.WithContext(ctx).Model(&model.Approval{}).
		Where("approval_id = ?", "ap-pend").UpdateColumn("decide_token_hash", "hash-2").Error; err != nil {
		t.Fatal(err)
	}
	if ok, err := ConsumeToken(ctx, db, "ap-pend", "hash-2"); err != nil || ok {
		t.Fatalf("非 approved 单不得核销: ok=%v err=%v", ok, err)
	}
}

// 判据 5：过期扫描只捞「pending 且到期」，已决策单不被改写。
func TestExpireDueApprovalsOnlyPendingAndDue(t *testing.T) {
	db, ctx := repoFixture(t)
	now := time.Now()
	seedApproval(t, ctx, db, "ap-due", "s1", "alice", model.ApprovalPending, now.Add(-time.Minute))
	seedApproval(t, ctx, db, "ap-fresh", "s1", "alice", model.ApprovalPending, now.Add(time.Hour))
	seedApproval(t, ctx, db, "ap-decided", "s1", "alice", model.ApprovalApproved, now.Add(-time.Minute))

	due, err := ExpireDueApprovals(ctx, db, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 1 || due[0] != "ap-due" {
		t.Fatalf("到期清单应只含 pending 且到期者: %v", due)
	}
	row, err := GetApproval(ctx, db, "ap-due")
	if err != nil {
		t.Fatal(err)
	}
	if row.Status != model.ApprovalExpired {
		t.Fatalf("到期单应置 expired: %s", row.Status)
	}
	dec, err := GetApproval(ctx, db, "ap-decided")
	if err != nil {
		t.Fatal(err)
	}
	if dec.Status != model.ApprovalApproved {
		t.Fatalf("已决策单不得被扫描改写: %s", dec.Status)
	}
	fresh, err := GetApproval(ctx, db, "ap-fresh")
	if err != nil {
		t.Fatal(err)
	}
	if fresh.Status != model.ApprovalPending {
		t.Fatalf("未到期单不得被扫描改写: %s", fresh.Status)
	}
}

// 判据 5b：无到期单时返回 (nil, nil) 而非空切片错误。
func TestExpireDueApprovalsEmptyReturnsNil(t *testing.T) {
	db, ctx := repoFixture(t)
	due, err := ExpireDueApprovals(ctx, db, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if due != nil {
		t.Fatalf("无到期单应返回 nil: %v", due)
	}
}

// 判据 6：ExpireApproval 仅 pending 可置过期（已决策 ⇒ 零行）。
func TestExpireApprovalOnlyPending(t *testing.T) {
	db, ctx := repoFixture(t)
	seedApproval(t, ctx, db, "ap-exp1", "s1", "alice", model.ApprovalPending, time.Now().Add(time.Hour))
	if ok, err := ExpireApproval(ctx, db, "ap-exp1"); err != nil || !ok {
		t.Fatalf("pending 单应可置过期: ok=%v err=%v", ok, err)
	}
	if ok, err := ExpireApproval(ctx, db, "ap-exp1"); err != nil || ok {
		t.Fatalf("已过期单不得重复置过期: ok=%v err=%v", ok, err)
	}
	row, err := GetApproval(ctx, db, "ap-exp1")
	if err != nil {
		t.Fatal(err)
	}
	if row.Status != model.ApprovalExpired {
		t.Fatalf("状态应为 expired: %s", row.Status)
	}
}

// 判据 7：CancelPendingApproval 仅 pending 可取消（他方先行 ⇒ 零行）。
func TestCancelPendingApprovalOnlyPending(t *testing.T) {
	db, ctx := repoFixture(t)
	seedApproval(t, ctx, db, "ap-cancel", "s1", "alice", model.ApprovalPending, time.Now().Add(time.Hour))
	seedApproval(t, ctx, db, "ap-cancel2", "s1", "alice", model.ApprovalApproved, time.Now().Add(time.Hour))

	if ok, err := CancelPendingApproval(ctx, db, "ap-cancel", "alice", "不做了"); err != nil || !ok {
		t.Fatalf("pending 单应可取消: ok=%v err=%v", ok, err)
	}
	if ok, err := CancelPendingApproval(ctx, db, "ap-cancel2", "alice", "不做了"); err != nil || ok {
		t.Fatalf("已决策单不得被取消: ok=%v err=%v", ok, err)
	}
	row, err := GetApproval(ctx, db, "ap-cancel")
	if err != nil {
		t.Fatal(err)
	}
	if row.Status != model.ApprovalCancelled {
		t.Fatalf("状态应为 cancelled: %s", row.Status)
	}
	if row.DecidedBy != "alice" || row.DecisionNote != "不做了" || row.DecidedAt == nil {
		t.Fatalf("取消应落决策列: by=%q note=%q at=%v", row.DecidedBy, row.DecisionNote, row.DecidedAt)
	}
}

// 判据 8：LatestApprovalForSession 取最新一张（id DESC）；无单据 ⇒ 404 业务错误。
func TestLatestApprovalForSessionPicksNewest(t *testing.T) {
	db, ctx := repoFixture(t)
	seedApproval(t, ctx, db, "ap-old", "s1", "alice", model.ApprovalRejected, time.Now().Add(time.Hour))
	seedApproval(t, ctx, db, "ap-new", "s1", "alice", model.ApprovalPending, time.Now().Add(time.Hour))

	got, err := LatestApprovalForSession(ctx, db, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if got.ApprovalID != "ap-new" {
		t.Fatalf("应取最新一张: %s", got.ApprovalID)
	}
	// 无单据 ⇒ 404 业务错误（handler mw.Fail 直接落 404）
	_, err = LatestApprovalForSession(ctx, db, "s-nope")
	if err == nil {
		t.Fatal("无审批单应报错")
	}
	var biz *ekiterrors.BizError
	if !errors.As(err, &biz) || biz.HTTPCode != 404 {
		t.Fatalf("无审批单应为 404 业务错误: %v", err)
	}
}

// 判据 9（批733 换底）：列表与计数同口径；行级隔离 = gormx/tenant 谓词单源——
// admin/后台（WithoutScope）见全量，用户 ctx 只见己单，历史匿名单据（default 桶）
// 对用户不可见。creator 参数保留为签名稳定，不再落 SQL。
func TestListAndCountApprovalsSameFilters(t *testing.T) {
	db, base := tenantFixture(t)
	adminCtx := tenant.WithoutScope(base)
	aliceCtx := tenant.NewContext(base, "alice")
	bobCtx := tenant.NewContext(base, "bob")

	seedApproval(t, aliceCtx, db, "ap-a1", "s1", "alice", model.ApprovalPending, time.Now().Add(time.Hour))
	seedApproval(t, aliceCtx, db, "ap-a2", "s1", "alice", model.ApprovalApproved, time.Now().Add(time.Hour))
	seedApproval(t, bobCtx, db, "ap-b1", "s2", "bob", model.ApprovalPending, time.Now().Add(time.Hour))
	// 历史匿名单据（default 桶）：gormx v0.22 起 Create 回调要求 ctx 声明租户
	// （fail-closed），零值 creator 从 ctx 回填——显式 Default 桶播种，creator
	// 落库为 "default"，与旧「裸 ctx=default 桶」的可观察语义等价。
	seedApproval(t, tenant.NewContext(base, tenant.Default), db, "ap-legacy", "s3", "", model.ApprovalPending, time.Now().Add(time.Hour))

	// admin（WithoutScope）：全量 4 张
	all, err := ListApprovals(adminCtx, db, "", "", 50, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 4 {
		t.Fatalf("admin 全量应含 4 张: %d", len(all))
	}
	nAll, err := CountApprovals(adminCtx, db, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if nAll != 4 {
		t.Fatalf("admin 全量计数应为 4: %d", nAll)
	}

	// 按状态过滤（admin 面）
	pend, err := ListApprovals(adminCtx, db, model.ApprovalPending, "", 50, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(pend) != 3 {
		t.Fatalf("pending 应为 3 张: %d", len(pend))
	}

	// alice：谓词只放己单；历史匿名单据（default 桶）与 bob 单不可见
	mine, err := ListApprovals(aliceCtx, db, "", "", 50, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(mine) != 2 {
		t.Fatalf("alice 名下应为 2 张: %d", len(mine))
	}
	for _, a := range mine {
		if a.CreatedBy != "alice" {
			t.Fatalf("隔离越界: %s", a.CreatedBy)
		}
	}
	nMine, err := CountApprovals(aliceCtx, db, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if nMine != 2 {
		t.Fatalf("alice 计数应为 2: %d", nMine)
	}

	// bob：只见己单 1 张
	bobs, err := ListApprovals(bobCtx, db, "", "", 50, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(bobs) != 1 || bobs[0].CreatedBy != "bob" {
		t.Fatalf("bob 应只见己单 1 张: %d", len(bobs))
	}

	// default 桶 ctx（gormx v0.22 fail-closed，裸 ctx 即 ErrNoTenant）：只命中
	// default 桶行（历史匿名单），不见 alice/bob 单
	bare, err := ListApprovals(tenant.NewContext(base, tenant.Default), db, "", "", 50, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(bare) != 1 || bare[0].ApprovalID != "ap-legacy" {
		t.Fatalf("default 桶应只见匿名单 1 张: %d", len(bare))
	}

	// 分页（admin 面）：limit/offset 生效（新→旧排序）
	page, err := ListApprovals(adminCtx, db, "", "", 2, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(page) != 2 {
		t.Fatalf("分页应返 2 行: %d", len(page))
	}
	if page[0].ApprovalID != "ap-b1" {
		t.Fatalf("排序应为新→旧，offset=1 应跳过最新一张: %s", page[0].ApprovalID)
	}
}
