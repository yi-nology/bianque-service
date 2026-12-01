// HostSvc.Suggest 主机/集群建议清单（表单下拉数据源）：聚合三事实源——
//
//	① 历史会话目标主机/集群（bq_session，按查看者收口：本人会话；admin 全量）
//	② 记忆锚点（bq_memory_atom，host kind）
//	③ 凭证实例名（SSH 别名 / kubeconfig 集群，经组合根注入的凭据源闭包，按查看者可见性收口）
//
// 只读聚合面，不改任何写路径；列表按「最近使用降序 + 去重」输出，前端 AutoComplete 直用。
package hostdiag

import (
	"context"
	"github.com/oekit/gormx/tenant"
	"sort"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
)

// CredSourceFn 凭证实例名源（组合根注入）：SSH 凭证实例名 + kubeconfig 凭证实例名，
// 内部按查看者可见性收口（与凭证页 List 同口径）。可 nil（未装配=两源为空）。
type CredSourceFn = func(ctx context.Context, v identity.Viewer) (hosts []string, clusters []string)

// hostSuggestRow 会话目标聚合行。LastUsed 走 repo.FlexTime（聚合列方言容忍单源）。
type hostSuggestRow struct {
	Host     string        `gorm:"column:host"`
	LastUsed repo.FlexTime `gorm:"column:last_used"`
}

// HostSuggestItem 主机建议项（handler → 前端）。
type HostSuggestItem struct {
	Host     string `json:"host"`
	Source   string `json:"source"`    // session|memory|credential
	LastUsed int64  `json:"last_used"` // 最近使用（unix 秒，0=未知）
}

// HostSuggestView 主机+集群建议（handler → 前端）。
type HostSuggestView struct {
	Hosts    []HostSuggestItem `json:"hosts"`
	Clusters []string          `json:"clusters"`
}

// SetDB 注入 DB（会话/记忆聚合源）。nil=两源为空（纯凭据源模式，测试用）。
func (s *HostSvc) SetDB(db *gorm.DB) { s.db = db }

// SetCredSource 注入凭证实例名源（组合根闭包）。
func (s *HostSvc) SetCredSource(fn CredSourceFn) { s.credSource = fn }

// suggestCap 单源上限（防长尾膨胀；合并去重后仍按 last_used 降序截断到 200）。
const suggestCap = 200

// Suggest 主机/集群建议清单。DB/凭据源未装配时返回空清单（不报错——下拉降级为自由输入）。
func (s *HostSvc) Suggest(ctx context.Context, v identity.Viewer) HostSuggestView {
	out := HostSuggestView{Hosts: []HostSuggestItem{}, Clusters: []string{}}
	if s == nil {
		return out
	}
	// 凭据源（SSH 别名 = 平台侧登记的目标名册；kubeconfig 实例 = 集群名册）
	if s.credSource != nil {
		ssh, kube := s.credSource(ctx, v)
		for _, h := range ssh {
			if h != "" {
				out.Hosts = append(out.Hosts, HostSuggestItem{Host: h, Source: "credential"})
			}
		}
		out.Clusters = append(out.Clusters, kube...)
	}
	// 会话历史目标（本人会话；admin 全量）：host 与 cluster 两维。
	if s.db != nil {
		own := func(q *gorm.DB) *gorm.DB {
			if v.Admin() {
				return q
			}
			return q.Where("creator = ?", v.Identity)
		}
		var hostRows []hostSuggestRow
		// 批733 豁免：host 候选是按 host 聚合的跨会话面（GROUP BY host）+ own() 手挂
		// creator 过滤——tenant 谓词与本 own() 同值叠加无害，但 admin 分支需要跨用户
		// ⇒ 整面 WithoutScope，隔离语义由 own() 单源承担。
		hostQ := own(s.db.WithContext(tenant.WithoutScope(ctx)).Model(&model.Session{}).
			Select("host, MAX(created_at) AS last_used").
			Where("host != ''")).Group("host").Limit(suggestCap).
			Order("last_used DESC")
		if err := hostQ.Scan(&hostRows).Error; err == nil {
			for _, r := range hostRows {
				out.Hosts = append(out.Hosts, HostSuggestItem{Host: r.Host, Source: "session", LastUsed: r.LastUsed.T.Unix()})
			}
		}
		var clusterRows []hostSuggestRow
		clusterQ := own(s.db.WithContext(tenant.WithoutScope(ctx)).Model(&model.Session{}).
			Select("cluster, MAX(created_at) AS last_used").
			Where("cluster != ''")).Group("cluster").Limit(suggestCap).
			Order("last_used DESC")
		if err := clusterQ.Scan(&clusterRows).Error; err == nil {
			for _, r := range clusterRows {
				out.Clusters = append(out.Clusters, r.Host)
			}
		}
		// 记忆锚点（host kind；运维事实属平台面，与 Recall 注入口径一致）
		if subs, err := repo.ListMemorySubjects(ctx, s.db, suggestCap); err == nil {
			for _, su := range subs {
				if su.SubjectKind == "host" && su.Subject != "" {
					out.Hosts = append(out.Hosts, HostSuggestItem{Host: su.Subject, Source: "memory", LastUsed: tsOf(su.UpdatedAt)})
				}
			}
		}
	}
	// 合并去重（同 host 多源时取「最近使用」最大者，source 取首个最高优先级来源）：
	// 优先级 credential > session > memory——凭据名册是运维显式登记，最可信。
	out.Hosts = mergeHosts(out.Hosts)
	out.Clusters = uniqStrings(out.Clusters)
	if len(out.Hosts) > suggestCap {
		out.Hosts = out.Hosts[:suggestCap]
	}
	if len(out.Clusters) > suggestCap {
		out.Clusters = out.Clusters[:suggestCap]
	}
	return out
}

// mergeHosts 按 host 去重合并（last_used 取最大；source 取最高优先级来源）。
func mergeHosts(items []HostSuggestItem) []HostSuggestItem {
	idx := map[string]int{}
	out := make([]HostSuggestItem, 0, len(items))
	for _, it := range items {
		if i, ok := idx[it.Host]; ok {
			if it.LastUsed > out[i].LastUsed {
				out[i].LastUsed = it.LastUsed
			}
			if sourceRank(it.Source) < sourceRank(out[i].Source) {
				out[i].Source = it.Source
			}
			continue
		}
		idx[it.Host] = len(out)
		out = append(out, it)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].LastUsed != out[j].LastUsed {
			return out[i].LastUsed > out[j].LastUsed
		}
		return out[i].Host < out[j].Host
	})
	return out
}

// sourceRank 来源优先级：credential(0) > session(1) > memory(2)；未知=3。
func sourceRank(s string) int {
	switch s {
	case "credential":
		return 0
	case "session":
		return 1
	case "memory":
		return 2
	}
	return 3
}

// uniqStrings 保序去重。
func uniqStrings(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// tsOf 解析 repo 聚合行的 updated_at 字符串（解析失败=0；多格式解析单源 repo.ParseEventTime）。
func tsOf(s string) int64 {
	t, err := repo.ParseEventTime(s)
	if err != nil {
		return 0
	}
	return t.Unix()
}
