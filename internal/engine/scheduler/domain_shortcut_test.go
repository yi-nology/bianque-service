package scheduler

import (
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

// 域词短路纯函数单测(2026-09-21 k8s 106 审计 P0):显式 route_keyword(≥4 rune)命中即
// 消歧让位;短词/停用条目不触发。集成语义(k8s 集群诊断不被「检查」劫持)见 215 实弹。
func TestExplicitDomainKeyword(t *testing.T) {
	entries := []*agents.RouteEntry{
		{Slug: "specialists/k8s-health", RouteKeywords: []string{"k8s集群诊断", "pod驱逐"}, RoutePriority: "P2"},
		{Slug: "workflow/system-patrol", RouteKeywords: []string{"检查健康", "例行巡检"}, RoutePriority: "P1"},
	}
	en := func(string) bool { return true }
	cases := []struct {
		input     string
		wantSlug  string
		wantFound bool
	}{
		{"k8s集群诊断:检查106集群节点健康状态", "specialists/k8s-health", true},  // 多域同现:最长域词胜(k8s集群诊断7>检查健康4)
		{"检查健康", "workflow/system-patrol", true},
		{"pod驱逐了", "specialists/k8s-health", true},
		{"看一下pod", "", false}, // 短词不触发
	}
	for _, tc := range cases {
		slug, _, found := longestDomainKeyword(entries, tc.input, en)
		if found != tc.wantFound || (found && slug != tc.wantSlug) {
			t.Errorf("%q slug=%q found=%v, want %q/%v", tc.input, slug, found, tc.wantSlug, tc.wantFound)
		}
	}
	disabled := func(string) bool { return false }
	if _, _, found := longestDomainKeyword(entries, "k8s集群诊断", disabled); found {
		t.Errorf("停用条目不应触发域词命中")
	}
}
