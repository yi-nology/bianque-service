package service

// 恢复面冲突分类守门（批次一百三十三）：biz_code 段稳定（4090~4092）、HTTP 恒 409、
// 构造单源不得漂移——消费方（控制台/IM/webhook）按 code 分流，改值即破坏契约。

import (
	"errors"
	"testing"

	ekiterrors "git.enjoye.top/enjoydream/ekit/pkg/errors"
)

func TestConflictTaxonomyStable(t *testing.T) {
	cases := []struct {
		name string
		err  error
		biz  int
	}{
		{"no_pending", errNoPending("会话已终态"), BizConflictNoPending},
		{"in_flight", errInFlight("他副本编排中"), BizConflictInFlight},
		{"stale_state", errStaleState("状态已变化"), BizConflictStaleState},
	}
	for _, c := range cases {
		var be *ekiterrors.BizError
		if !errors.As(c.err, &be) {
			t.Fatalf("%s: 应为 BizError，得 %T", c.name, c.err)
		}
		if be.BizCode != c.biz {
			t.Errorf("%s: biz_code 漂移 want=%d got=%d", c.name, c.biz, be.BizCode)
		}
		if be.HTTPCode != 409 {
			t.Errorf("%s: HTTP 恒 409，得 %d", c.name, be.HTTPCode)
		}
	}
	if BizConflictNoPending != 4090 || BizConflictInFlight != 4091 || BizConflictStaleState != 4092 {
		t.Fatal("冲突 biz_code 值段不得变更（消费方契约）")
	}
}
