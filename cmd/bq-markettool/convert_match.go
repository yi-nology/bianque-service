// 员工↔技能匹配启发式（自 convert.go 拆出）：域/别名词派生、token 化亲和匹配
// （matchSkills 五档）与规范化重名消解。
package main

import (
	"sort"
	"strings"
)

func employeeDomain(name string) string {
	for _, suffix := range []string{"运维员工", "员工", "运维"} {
		name = strings.TrimSpace(strings.Replace(name, suffix, "", 1))
	}
	if name == "" {
		return "openocta"
	}
	return name
}

// bareRouteDenylist 禁入 route_keywords 的裸泛词（2026-09-19 关键词纪律 + 2026-09-24
// 实弹复发：「什么是 Kubernetes」被亲和补挂的裸词 P6 劫持到 k8s 员工，概念题抢跑成
// 专家咨询）。这些词跨域语义过载——保留在员工产品词（employeeTokens，技能亲和匹配用）
// 与全名短语里，只是不再单独成为路由词；具体产品名（nginx/redis/mysql）语义足够窄，
// 不在拦截面。
var bareRouteDenylist = map[string]bool{
	"kubernetes": true, "k8s": true, "pod": true, "pods": true,
	"docker": true, "container": true, "linux": true, "unix": true,
	"集群": true, "容器": true, "监控": true, "日志": true, "网络": true, "数据库": true,
}

// employeeAliases 员工名派生口语路由词：全名、去尾缀核心词、ASCII 小写形态。
// 例：「Kubernetes 运维员工」→ [Kubernetes 运维员工]（核心词 Kubernetes/kubernetes 是
// 裸泛词，按词表纪律不再单独产出——2026-09-24 A27 劫持复发，引擎侧概念题守卫兜底
// 已装包，本过滤防 convert 再生成）。「Nginx 运维员工」→ […, Nginx, nginx]（具体产品词
// 语义窄，保留单字路由能力）。
func employeeAliases(name string) []string {
	core := employeeDomain(name)
	aliases := []string{name}
	if core != name && !bareRouteDenylist[strings.ToLower(core)] {
		aliases = append(aliases, core)
		if low := strings.ToLower(core); low != core {
			aliases = append(aliases, low)
		}
	}
	return aliases
}

// dedupeStrings 字符串去重（保序）。
func dedupeStrings(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// employeeTokens 员工标识/名 → 产品词集合（小写；strip -employee 后按 -/空格/下划线切分，
// 另配常见缩写别名展开，如 k8s ↔ kubernetes）。
func employeeTokens(id, name string) []string {
	id = strings.TrimSuffix(id, "-employee")
	id = strings.ReplaceAll(id, "_", "-")
	toks := map[string]bool{}
	for _, t := range strings.FieldsFunc(id+" "+name, func(r rune) bool {
		return r == '-' || r == ' ' || r == '_' || r == '/' || r == '.'
	}) {
		t = strings.ToLower(t)
		if len(t) < 3 {
			continue // 短词（ci/db）泛匹配噪声大，弃用
		}
		if t == "运维" || t == "employee" {
			continue
		}
		toks[t] = true
		switch t { // 缩写别名双向展开
		case "k8s":
			toks["kubernetes"] = true
		case "kubernetes":
			toks["k8s"] = true
		case "es":
			toks["elasticsearch"] = true
		case "elk":
			toks["elk"] = true
		}
	}
	out := make([]string, 0, len(toks))
	for t := range toks {
		out = append(out, t)
	}
	return out
}

// matchSkills 亲和匹配：员工产品词命中技能索引（子串包含）即候选，按命中词数
// 降序取前 cap 个（缺省 12）——控制单专家 on_demand 清单规模。
func (c *convertCtx) matchSkills(id, name string, existing []string) []string {
	toks := employeeTokens(id, name)
	if len(toks) == 0 {
		return nil
	}
	have := map[string]bool{}
	for _, r := range existing {
		have[strings.ToLower(r)] = true
	}
	type cand struct {
		name  string
		score int
	}
	var cands []cand
	for n, hay := range c.skillHay {
		if have[strings.ToLower(n)] {
			continue
		}
		score := 0
		for _, t := range toks {
			if strings.Contains(hay, t) {
				score++
			}
		}
		if score > 0 {
			cands = append(cands, cand{n, score})
		}
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].score > cands[j].score })
	const capN = 12
	if len(cands) > capN {
		cands = cands[:capN]
	}
	out := make([]string, 0, len(cands))
	for _, cd := range cands {
		out = append(out, cd.name)
	}
	return out
}

// convertStandaloneSkills 阶段①：镜像独立技能逐条落地（skip 清单/正文空 → 跳过留痕；
// 冲突名 → uniqueName 改名留痕；curation override 补齐 frontmatter + patch 追加）。
