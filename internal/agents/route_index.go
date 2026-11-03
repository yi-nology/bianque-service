// route_index.go — 路由关键词归属索引（跨包冲突预检的查询面）。
//
// 为什么需要它：加载期 registerRouteKeyword 对「**跨包同优先级**重复」的关键词判
// **校验失败**（同包内重复不失败，见该函数语义）。这条失败的后果是**整包装载失败**
// ⇒ 平台起不来，不是"这条路由不准"而是"整个平台不可用"。所以新建专家的关键词
// 必须在落盘前避开——本索引是那条判据的查询面（单源：判据仍在加载期，此处只提供
// "谁占了这个词"的可查视图，不复制判重规则）。
package agents

import (
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

// RouteGroups 读取 <expertsDir>/_shared/agents.yaml 的 route_groups 合法值清单。
//
// 判据单源：加载期用**同一份清单**校验 route_group（routing.go 的 groupSet，
// 由 packs_load 解析同一文件的 route_groups 字段）；此处只提供"合法值有哪些"的
// 查询面，供①创建接口落盘前预检 ②生成提示词告知模型，避免用户/模型编出非法值
// 后才被加载期拒绝（那时是整包加载失败 ⇒ 平台起不来）。
//
// 读不到清单 ⇒ 返回 nil（调用方按"不预检"处理，最终仍由加载器裁决——
// 预检是提前告知，不是判据的复制）。
func RouteGroups(expertsDir string) []string {
	if expertsDir == "" {
		return nil
	}
	raw, err := os.ReadFile(filepath.Join(expertsDir, "_shared", "agents.yaml"))
	if err != nil {
		return nil
	}
	var doc struct {
		RouteGroups []string `yaml:"route_groups"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil
	}
	return doc.RouteGroups
}

// RouteOwner 路由关键词的归属信息。
type RouteOwner struct {
	Pack     string // 占用方所在领域包
	Slug     string // 占用方专家 slug
	Priority string // 占用方的 route_priority（P0-P6）
}

// RouteKeywordOwners 路由关键词→归属索引（route_keywords 与 symptoms 同查——
// 加载期两者一起注册，判重口径相同）。
//
// 首见胜出：同一关键词被多个条目占用时取加载序的第一个，与加载期 kwOwner 的
// "先登记者为准"语义一致（跨包同优先级重复本就是失败态，这里只给归因视图）。
func RouteKeywordOwners(t *RoutingTable) map[string]RouteOwner {
	out := map[string]RouteOwner{}
	if t == nil {
		return out
	}
	for _, e := range t.entries {
		if e == nil {
			continue
		}
		for _, kw := range append(append([]string{}, e.RouteKeywords...), e.Symptoms...) {
			if kw == "" {
				continue
			}
			if _, dup := out[kw]; dup {
				continue
			}
			out[kw] = RouteOwner{Pack: e.pack, Slug: e.Slug, Priority: e.RoutePriority}
		}
	}
	return out
}
