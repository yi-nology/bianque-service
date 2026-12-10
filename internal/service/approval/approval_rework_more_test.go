package approval

// approval_rework_more_test.go —— 审批节点级退回重跑入口（#26）的覆盖清偿：
// 未装配响亮拒绝 / 装配后委托（含参数透传）。

import (
	"context"
	"errors"
	"testing"
)

// TestReworkUnconfigured 未装配 ReworkApproval ⇒ 明确拒绝（不静默丢弃）。
func TestReworkUnconfigured(t *testing.T) {
	s := &ApprovalSvc{}
	ok, err := s.Rework(context.Background(), "ap-1", "plan", "改方案", "alice")
	if err == nil || ok {
		t.Fatalf("未装配应拒绝: ok=%v err=%v", ok, err)
	}
}

// TestReworkDelegates 装配后委托回调并透传四参。
func TestReworkDelegates(t *testing.T) {
	s := &ApprovalSvc{}
	var gotID, gotNode, gotNote, gotBy string
	s.SetReworkFunc(func(_ context.Context, approvalID, targetNode, note, by string) (bool, error) {
		gotID, gotNode, gotNote, gotBy = approvalID, targetNode, note, by
		return true, nil
	})
	ok, err := s.Rework(context.Background(), "ap-9", "n3", "回退重跑", "bob")
	if err != nil || !ok {
		t.Fatalf("委托应成功: ok=%v err=%v", ok, err)
	}
	if gotID != "ap-9" || gotNode != "n3" || gotNote != "回退重跑" || gotBy != "bob" {
		t.Fatalf("参数透传不符: %s %s %s %s", gotID, gotNode, gotNote, gotBy)
	}

	// 委托失败的透传：回调错误原样上抛。
	s.SetReworkFunc(func(context.Context, string, string, string, string) (bool, error) {
		return false, errors.New("编排忙")
	})
	if ok, err := s.Rework(context.Background(), "ap-9", "n3", "", "bob"); ok || err == nil {
		t.Fatalf("回调失败应原样上抛: ok=%v err=%v", ok, err)
	}
}
