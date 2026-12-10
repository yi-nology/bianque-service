package model

// validators_more_test.go —— 词表谓词的覆盖清偿（存量覆盖率清欠）：合法值命中
// 与词表外拒绝双向断言（值取自各词表常量单源，不手抄字符串）。

import (
	"testing"
	"time"
)

func TestValidVocabMore(t *testing.T) {
	t.Run("ValidReqStatus", func(t *testing.T) {
		for _, s := range []string{ReqStatusOpen, ReqStatusInProgress, ReqStatusDone, ReqStatusCancelled, ReqStatusFailed} {
			if !ValidReqStatus(s) {
				t.Fatalf("合法状态 %q 应命中", s)
			}
		}
		if ValidReqStatus("nope") {
			t.Fatal("词表外应拒绝")
		}
	})
	t.Run("ValidReqPriority", func(t *testing.T) {
		for _, s := range []string{ReqPriorityLow, ReqPriorityMedium, ReqPriorityHigh, ReqPriorityUrgent} {
			if !ValidReqPriority(s) {
				t.Fatalf("合法优先级 %q 应命中", s)
			}
		}
		if ValidReqPriority("P9") {
			t.Fatal("词表外应拒绝")
		}
	})
	t.Run("ValidReqSource", func(t *testing.T) {
		for _, s := range []string{ReqSourceWebhook, ReqSourceTicket, ReqSourceIM, ReqSourceManual} {
			if !ValidReqSource(s) {
				t.Fatalf("合法来源 %q 应命中", s)
			}
		}
		if ValidReqSource("nope") {
			t.Fatal("词表外应拒绝")
		}
	})
	t.Run("ValidRSITargetKind", func(t *testing.T) {
		for _, s := range []string{RSITargetExpert, RSITargetSkill, RSITargetChain} {
			if !ValidRSITargetKind(s) {
				t.Fatalf("合法目标 %q 应命中", s)
			}
		}
		if ValidRSITargetKind("nope") {
			t.Fatal("词表外应拒绝")
		}
	})
	t.Run("RSITransitionOK", func(t *testing.T) {
		// 迁移表逐条边（闭集单源）：合法边命中 + 非法/回退边拒绝。
		edges := [][2]string{
			{RSIStateProposed, RSIStateDrafting}, {RSIStateProposed, RSIStateCancelled},
			{RSIStateDrafting, RSIStateVerifying}, {RSIStateDrafting, RSIStateCancelled},
			{RSIStateVerifying, RSIStateTrial}, {RSIStateVerifying, RSIStateDrafting}, {RSIStateVerifying, RSIStateCancelled},
			{RSIStateTrial, RSIStatePublished}, {RSIStateTrial, RSIStateDrafting}, {RSIStateTrial, RSIStateCancelled},
			{RSIStatePublished, RSIStateObserving}, {RSIStatePublished, RSIStateRolledBack},
			{RSIStateObserving, RSIStatePublished}, {RSIStateObserving, RSIStateRolledBack},
		}
		for _, e := range edges {
			if !RSITransitionOK(e[0], e[1]) {
				t.Fatalf("合法迁移 %v 应命中", e)
			}
		}
		if RSITransitionOK(RSIStateCancelled, RSIStateProposed) {
			t.Fatal("终态回退应拒绝")
		}
		if RSITransitionOK("nope", RSIStateDrafting) {
			t.Fatal("词表外来源应拒绝")
		}
	})
	t.Run("RSITerminal", func(t *testing.T) {
		if !RSITerminal(RSIStateRolledBack) || !RSITerminal(RSIStateCancelled) {
			t.Fatal("rolled_back/cancelled 应为终态")
		}
		if RSITerminal(RSIStateProposed) || RSITerminal(RSIStateObserving) {
			t.Fatal("过程态不得判终态")
		}
	})
	t.Run("ValidRunnerKind", func(t *testing.T) {
		for _, s := range []string{RunnerKindPlatform, RunnerKindPersonal, RunnerKindProject} {
			if !ValidRunnerKind(s) {
				t.Fatalf("合法执行机类型 %q 应命中", s)
			}
		}
		if ValidRunnerKind("nope") {
			t.Fatal("词表外应拒绝")
		}
	})
	t.Run("MandateIsRevoked", func(t *testing.T) {
		m := Mandate{}
		if m.IsRevoked() {
			t.Fatal("未吊销应返回 false")
		}
		now := time.Now()
		m.RevokedAt = &now
		if !m.IsRevoked() {
			t.Fatal("已吊销应返回 true")
		}
		var nilM *Mandate
		if nilM.IsRevoked() {
			t.Fatal("nil 接收者应返回 false")
		}
	})
}
