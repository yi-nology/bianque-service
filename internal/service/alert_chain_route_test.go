package service

// 告警→链 conf 路由表匹配单测（spec 2026-09-18-chain-v2-workflow §13.2）：首条命中、
// 空 severity/source 任意匹配、labels 全键值命中、无命中空串。

import (
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
)

func TestMatchChainRoute(t *testing.T) {
	svc := &AlertSvc{chainRoutes: []conf.AlertChainRoute{
		{Severity: "critical", Chain: "workflow/custom/p1"},
		{Source: "zabbix", Labels: map[string]string{"team": "db"}, Chain: "workflow/custom/p2"},
		{Labels: map[string]string{"host": "h1", "env": "prod"}, Chain: "workflow/custom/p3"},
		{Chain: "workflow/custom/catchall"},
		{Chain: ""}, // 空 chain 规则跳过
	}}
	in := AlertInput{Severity: "critical", Source: "alertmanager", Labels: map[string]string{"host": "h1", "env": "prod"}}
	// 首条命中优先（critical 规则在前）
	if got := svc.matchChainRoute(in); got != "workflow/custom/p1" {
		t.Fatalf("应命中首条 critical 规则: %s", got)
	}
	// 非 critical 落到 labels 全匹配
	in.Severity = "warning"
	if got := svc.matchChainRoute(in); got != "workflow/custom/p3" {
		t.Fatalf("应命中 labels 全匹配规则: %s", got)
	}
	// labels 部分命中不算
	in.Labels = map[string]string{"host": "h1"}
	if got := svc.matchChainRoute(in); got != "workflow/custom/catchall" {
		t.Fatalf("部分命中应跳过、落 catchall: %s", got)
	}
	// source 匹配
	in2 := AlertInput{Severity: "info", Source: "zabbix", Labels: map[string]string{"team": "db"}}
	if got := svc.matchChainRoute(in2); got != "workflow/custom/p2" {
		t.Fatalf("应命中 source+labels 规则: %s", got)
	}
	// 全不命中专用规则 → 落 catchall（兜底规则语义）
	in3 := AlertInput{Severity: "info", Source: "unknown", Labels: map[string]string{}}
	if got := svc.matchChainRoute(in3); got != "workflow/custom/catchall" {
		t.Fatalf("应落 catchall 兜底规则: %s", got)
	}
	// 空规则表 → 空
	empty := &AlertSvc{}
	if got := empty.matchChainRoute(in); got != "" {
		t.Fatalf("空规则表应返回空: %s", got)
	}
}
