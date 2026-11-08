// 授权快照数据访问（批次五百二十六，方案 §3.3）。
//
// 判据面就是那四条不可变纪律：一条 subject 一条快照、撤销只动两列、重复撤销幂等、
// 统计不伪造落后。它们全都是「不报错但事实错」的类型——所以逐条钉。
package repo

import (
	"context"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func mandateRow() *model.Mandate {
	return &model.Mandate{
		SubjectKind: "session", SubjectID: "sess-m1",
		Strength: "explicit", Basis: "admission:listed_addressed",
		ScopeJSON:     `{"source":"lark-1","scope":"im_group"}`,
		PolicyVersion: "aaaa11112222",
		FacetsJSON:    `{"admission":"bbbb11112222"}`,
	}
}

// TestGrantMandateIsUniquePerSubject 同 subject 再立一条必须失败——扩大范围是新会话的事。
func TestGrantMandateIsUniquePerSubject(t *testing.T) {
	db, ctx := repoFixture(t)
	if err := GrantMandate(ctx, db, mandateRow()); err != nil {
		t.Fatalf("首立失败: %v", err)
	}
	dup := mandateRow()
	dup.Strength = "inferred"
	if err := GrantMandate(ctx, db, dup); err == nil {
		t.Fatal("同 subject 重复立必须失败（否则「不可变」只是注释）")
	}
	got, err := GetMandate(ctx, db, "session", "sess-m1")
	if err != nil || got == nil {
		t.Fatalf("读回失败: %v", err)
	}
	if got.Strength != "explicit" {
		t.Fatalf("原快照不得被覆盖，got %q", got.Strength)
	}
}

// TestGetMandateAbsentIsNotError 「没有快照」是正常状态，不是错误。
func TestGetMandateAbsentIsNotError(t *testing.T) {
	db, ctx := repoFixture(t)
	got, err := GetMandate(ctx, db, "session", "nope")
	if err != nil || got != nil {
		t.Fatalf("无快照应 (nil,nil)，got %+v %v", got, err)
	}
}

// TestRevokeMandateTouchesOnlyRevokeColumns 撤销只写两列，历史字段逐字不变。
func TestRevokeMandateTouchesOnlyRevokeColumns(t *testing.T) {
	db, ctx := repoFixture(t)
	orig := mandateRow()
	if err := GrantMandate(ctx, db, orig); err != nil {
		t.Fatalf("立快照失败: %v", err)
	}
	at := time.Now().Truncate(time.Second)
	ok, err := RevokeMandate(ctx, db, "session", "sess-m1", model.MandateRevokePolicyChanged, at)
	if err != nil || !ok {
		t.Fatalf("撤销失败: ok=%v err=%v", ok, err)
	}
	got, _ := GetMandate(ctx, db, "session", "sess-m1")
	if got == nil || got.RevokedAt == nil {
		t.Fatalf("吊销时刻未落: %+v", got)
	}
	if got.RevokeReason != model.MandateRevokePolicyChanged {
		t.Fatalf("吊销原因未落, got %q", got.RevokeReason)
	}
	// 反向：其余字段一个都不许动（不可变纪律的可执行面）。
	if got.Strength != orig.Strength || got.Basis != orig.Basis ||
		got.ScopeJSON != orig.ScopeJSON || got.PolicyVersion != orig.PolicyVersion ||
		got.FacetsJSON != orig.FacetsJSON || got.SubjectKind != orig.SubjectKind ||
		got.SubjectID != orig.SubjectID {
		t.Fatalf("撤销改动了不可变字段：got %+v want %+v", got, orig)
	}
}

// TestRevokeMandateIdempotentKeepsFirstMoment 二次撤销不得覆盖首次吊销时刻与原因。
func TestRevokeMandateIdempotentKeepsFirstMoment(t *testing.T) {
	db, ctx := repoFixture(t)
	if err := GrantMandate(ctx, db, mandateRow()); err != nil {
		t.Fatalf("立快照失败: %v", err)
	}
	first := time.Now().Add(-time.Hour).Truncate(time.Second)
	if ok, err := RevokeMandate(ctx, db, "session", "sess-m1", model.MandateRevokeHuman, first); err != nil || !ok {
		t.Fatalf("首次撤销失败: %v", err)
	}
	ok, err := RevokeMandate(ctx, db, "session", "sess-m1", model.MandateRevokePolicyChanged, time.Now())
	if err != nil {
		t.Fatalf("二次撤销报错: %v", err)
	}
	if ok {
		t.Fatal("二次撤销应返回 false（幂等，且提示调用方没有改动）")
	}
	got, _ := GetMandate(ctx, db, "session", "sess-m1")
	if got.RevokeReason != model.MandateRevokeHuman {
		t.Fatalf("首次原因被覆盖: %q", got.RevokeReason)
	}
	if !got.RevokedAt.Equal(first) {
		t.Fatalf("首次吊销时刻被覆盖: %v want %v", got.RevokedAt, first)
	}
}

// TestMandateStats 总数/已吊销/落后三口径；没有当前版本时不得伪造落后。
func TestMandateStats(t *testing.T) {
	db, ctx := repoFixture(t)
	if err := GrantMandate(ctx, db, mandateRow()); err != nil {
		t.Fatalf("失败: %v", err)
	}
	second := mandateRow()
	second.SubjectID = "sess-m2"
	second.PolicyVersion = "cccc11112222"
	if err := GrantMandate(ctx, db, second); err != nil {
		t.Fatalf("失败: %v", err)
	}
	if _, err := RevokeMandate(ctx, db, "session", "sess-m2", model.MandateRevokeHuman, time.Now()); err != nil {
		t.Fatalf("撤销失败: %v", err)
	}

	total, revoked, stale, err := MandateStats(ctx, db, "aaaa11112222")
	if err != nil {
		t.Fatalf("统计失败: %v", err)
	}
	if total != 2 || revoked != 1 || stale != 0 {
		t.Fatalf("口径不对：total/revoked/stale = %d/%d/%d（期望 2/1/0：已吊销的不算落后）", total, revoked, stale)
	}
	// 换个版本：那条未吊销且版本不同的就是落后候选。
	_, _, stale, err = MandateStats(ctx, db, "dddd11112222")
	if err != nil || stale != 1 {
		t.Fatalf("换版后应 1 条落后，got %d %v", stale, err)
	}
	// 没有当前版本（未装配）⇒ 不得伪造落后。
	_, _, stale, err = MandateStats(ctx, db, "")
	if err != nil || stale != 0 {
		t.Fatalf("未装配时落后应为 0（不伪造告警），got %d %v", stale, err)
	}
}

// TestGrantMandateNilSafe 台账/库缺失不 panic。
func TestGrantMandateNilSafe(t *testing.T) {
	ctx := context.Background()
	if err := GrantMandate(ctx, nil, mandateRow()); err != nil {
		t.Fatalf("nil db 应 no-op，got %v", err)
	}
	if err := GrantMandate(ctx, nil, nil); err != nil {
		t.Fatalf("nil 行应 no-op，got %v", err)
	}
	if ok, err := RevokeMandate(ctx, nil, "session", "s", "human", time.Now()); ok || err != nil {
		t.Fatalf("nil db 撤销应 (false,nil)，got %v %v", ok, err)
	}
}
