package agents

// WithExtraEntries 单测（spec 2026-09-18-chain-v2-workflow §13.1）：slug/尾段/同优先级
// 冲突=错误，跨优先级=警告，P6 裸泛词拒绝，合并后 P0→P6 稳定重排。

import (
	"strings"
	"testing"
)

func baseTable() *RoutingTable {
	return &RoutingTable{
		Agents: []*RouteEntry{
			{Slug: "specialists/io-analysis", RoutePriority: "P6", RouteKeywords: []string{"iowait高"}, Symptoms: []string{"磁盘"}},
			{Slug: "workflow/fault-diagnosis", RoutePriority: "P1", RouteKeywords: []string{"宕机"}},
		},
	}
}

func build(t *RoutingTable) *RoutingTable {
	t.entries = t.Agents
	t.bySlug = map[string]*RouteEntry{}
	for _, e := range t.entries {
		t.bySlug[e.Slug] = e
	}
	return t
}

func TestWithExtraEntriesOK(t *testing.T) {
	base := build(baseTable())
	out, warns, err := base.WithExtraEntries([]*RouteEntry{
		{Slug: "workflow/custom/e2e", RoutePriority: "P6", RouteKeywords: []string{"e2e分诊"}},
		{Slug: "workflow/custom/urgent", RoutePriority: "P1", RouteKeywords: []string{"紧急磁盘分诊"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	// 跨优先级冲突（紧急磁盘分诊 vs io-analysis 的「磁盘」symptom？——symptom 词「磁盘」
	// 不是「紧急磁盘分诊」的完整词，contains 语义在 KeywordHit 不在本表检查：这里查的是
	// 完全同词。无同词 → 零警告）
	if len(warns) != 0 {
		t.Fatalf("不应有警告: %v", warns)
	}
	// 重排：P1 在 P6 前；同优先级既有在前、追加在后
	order := ""
	for _, e := range out.entries {
		order += e.Slug + ","
	}
	if order != "workflow/fault-diagnosis,workflow/custom/urgent,specialists/io-analysis,workflow/custom/e2e," {
		t.Fatalf("排序不符: %s", order)
	}
	if e, ok := out.BySlug("workflow/custom/e2e"); !ok || e.RoutePriority != "P6" {
		t.Fatal("bySlug 未建索引")
	}
	if out.Agents[len(out.Agents)-1].Slug != "workflow/custom/urgent" {
		t.Fatal("Agents 应含追加条目")
	}
}

func TestWithExtraEntriesConflicts(t *testing.T) {
	base := build(baseTable())
	// slug 冲突
	if _, _, err := base.WithExtraEntries([]*RouteEntry{{Slug: "specialists/io-analysis", RoutePriority: "P6", RouteKeywords: []string{"x"}}}); err == nil {
		t.Fatal("slug 冲突应报错")
	}
	// 同优先级关键词冲突 → 错误（用非泛词「iowait高」——「磁盘」会先撞裸泛词检查）
	if _, _, err := base.WithExtraEntries([]*RouteEntry{{Slug: "workflow/custom/a", RoutePriority: "P6", RouteKeywords: []string{"iowait高"}}}); err == nil || !strings.Contains(err.Error(), "同优先级") {
		t.Fatalf("同优先级冲突应报错: %v", err)
	}
	// 跨优先级关键词冲突 → 警告不报错
	_, warns, err := base.WithExtraEntries([]*RouteEntry{{Slug: "workflow/custom/b", RoutePriority: "P1", RouteKeywords: []string{"磁盘"}}})
	if err != nil || len(warns) == 0 || !strings.Contains(warns[0], "跨层重复") {
		t.Fatalf("跨层冲突应仅警告: %v %v", warns, err)
	}
	// P6 裸泛词
	if _, _, err := base.WithExtraEntries([]*RouteEntry{{Slug: "workflow/custom/c", RoutePriority: "P6", RouteKeywords: []string{bareWords[0]}}}); err == nil || !strings.Contains(err.Error(), "裸泛词") {
		t.Fatalf("P6 裸泛词应报错: %v", err)
	}
	// 非法优先级
	if _, _, err := base.WithExtraEntries([]*RouteEntry{{Slug: "workflow/custom/d", RoutePriority: "P9", RouteKeywords: []string{"x"}}}); err == nil {
		t.Fatal("非法优先级应报错")
	}
	// LLM 路由名尾段冲突：specialists/io-analysis 与 custom/io-analysis 同尾段
	if _, _, err := base.WithExtraEntries([]*RouteEntry{{Slug: "workflow/custom/io-analysis", RoutePriority: "P5", RouteKeywords: []string{"尾段冲突词"}}}); err == nil || !strings.Contains(err.Error(), "路由名冲突") {
		t.Fatalf("尾段冲突应报错: %v", err)
	}
	// 空追加 = 原表返回
	if out, warns, err := base.WithExtraEntries(nil); out != base || warns != nil || err != nil {
		t.Fatal("空追加应原样返回")
	}
	// 基表不可变：冲突失败后原表条目数不变
	if n := len(base.entries); n != 2 {
		t.Fatalf("失败路径不应改动基表: %d", n)
	}
}
