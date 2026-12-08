// 交付分析（LoopForge Observability「交付」Tab 对齐）：
// 需求 → 已派发 → 执行成功 → 已交付 四段漏斗 + 按负责人/来源/工作流下钻 + 明细。
//
// 口径（诚实面）：
//   - delivered = requirement.delivery_state=delivered（交付判定单源；与看板一致）；
//   - dispatched = 至少有一条 session 通过 requirement_id 回链；
//   - succeeded = 至少一条回链 session status=succeeded；
//   - 无 PR/MR 阶段（平台尚未接仓库 PR 状态），漏斗只到「已交付」，不伪造 PR 段；
//   - 作用域沿用需求列表（admin 全量；普通用户 creator OR 团队成员）。
package requirement

import (
	"context"
	"fmt"
	"sort"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
)

// DeliveryFunnel 四段漏斗（窗口内创建的需求）。
type DeliveryFunnel struct {
	Total      int `json:"total"`
	Dispatched int `json:"dispatched"`
	Succeeded  int `json:"succeeded"`
	Delivered  int `json:"delivered"`
	Reopened   int `json:"reopened"`
}

// DeliveryOwnerRow 按负责人聚合。
type DeliveryOwnerRow struct {
	Owner       string  `json:"owner"`
	Total       int     `json:"total"`
	InProgress  int     `json:"in_progress"`
	Delivered   int     `json:"delivered"`
	DeliveryPct float64 `json:"delivery_pct"`
}

// DeliverySourceRow 按来源通道聚合。
type DeliverySourceRow struct {
	Source     string `json:"source"`
	Total      int    `json:"total"`
	Dispatched int    `json:"dispatched"`
	Delivered  int    `json:"delivered"`
}

// DeliveryChainRow 按绑定工作流聚合。
type DeliveryChainRow struct {
	ChainSlug   string  `json:"chain_slug"`
	Total       int     `json:"total"`
	Dispatched  int     `json:"dispatched"`
	Succeeded   int     `json:"succeeded"`
	Delivered   int     `json:"delivered"`
	DeliveryPct float64 `json:"delivery_pct"`
}

// DeliveryDetailRow 需求级明细（最新会话状态派生）。
type DeliveryDetailRow struct {
	ID                 uint      `json:"id"`
	Title              string    `json:"title"`
	Owner              string    `json:"owner"`
	Status             string    `json:"status"`
	DeliveryState      string    `json:"delivery_state"`
	SourceType         string    `json:"source_type"`
	ChainSlug          string    `json:"chain_slug"`
	LatestSessionState string    `json:"latest_session_state"`
	SessionCount       int       `json:"session_count"`
	UpdatedAt          time.Time `json:"updated_at"`
}

// DeliveryAnalytics 交付分析响应。
type DeliveryAnalytics struct {
	Days        int                 `json:"days"`
	GeneratedAt string              `json:"generated_at"`
	Funnel      DeliveryFunnel      `json:"funnel"`
	ByOwner     []DeliveryOwnerRow  `json:"by_owner"`
	BySource    []DeliverySourceRow `json:"by_source"`
	ByChain     []DeliveryChainRow  `json:"by_chain"`
	Details     []DeliveryDetailRow `json:"details"`
}

// DeliveryAnalytics 聚合窗口内交付漏斗与下钻（作用域=需求列表）。
func (s *RequirementSvc) DeliveryAnalytics(ctx context.Context, v identity.Viewer, days int) (*DeliveryAnalytics, error) {
	if days <= 0 || days > 365 {
		days = 30
	}
	since := time.Now().AddDate(0, 0, -days)
	scoped, owner, slugs := s.listScope(ctx, v)
	rows, err := repo.ListRequirementsSince(scoped, s.db, since, owner, slugs, 2000)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(rows))
	byID := make(map[uint]*model.Requirement, len(rows))
	for i := range rows {
		ids = append(ids, reqIDString(rows[i].ID))
		byID[rows[i].ID] = &rows[i]
	}
	// 回链会话（状态派生只读；可见性前述已由需求作用域收敛）。
	states, err := repo.SessionStatesByRequirement(scoped, s.db, ids)
	if err != nil {
		return nil, err
	}
	sessCount := map[string]int{}
	succeeded := map[string]bool{}
	latest := map[string]string{} // states 已按 id DESC：首见即最新
	for _, st := range states {
		rid := st.RequirementID
		sessCount[rid]++
		if latest[rid] == "" {
			latest[rid] = st.Status
		}
		if st.Status == model.SessionSucceeded {
			succeeded[rid] = true
		}
	}

	out := &DeliveryAnalytics{Days: days, GeneratedAt: time.Now().Format(time.RFC3339),
		ByOwner: []DeliveryOwnerRow{}, BySource: []DeliverySourceRow{}, ByChain: []DeliveryChainRow{}, Details: []DeliveryDetailRow{}}
	owners := map[string]*DeliveryOwnerRow{}
	sources := map[string]*DeliverySourceRow{}
	chains := map[string]*DeliveryChainRow{}
	for i := range rows {
		r := &rows[i]
		rid := reqIDString(r.ID)
		out.Funnel.Total++
		if sessCount[rid] > 0 {
			out.Funnel.Dispatched++
		}
		if succeeded[rid] {
			out.Funnel.Succeeded++
		}
		if r.DeliveryState == model.ReqDeliveryDelivered {
			out.Funnel.Delivered++
		}
		if r.DeliveryState == model.ReqDeliveryReopened {
			out.Funnel.Reopened++
		}
		ownerKey := r.Owner
		if ownerKey == "" {
			ownerKey = "未指派"
		}
		or := owners[ownerKey]
		if or == nil {
			or = &DeliveryOwnerRow{Owner: ownerKey}
			owners[ownerKey] = or
		}
		or.Total++
		if r.Status == model.ReqStatusInProgress {
			or.InProgress++
		}
		if r.DeliveryState == model.ReqDeliveryDelivered {
			or.Delivered++
		}
		sr := sources[r.SourceType]
		if sr == nil {
			sr = &DeliverySourceRow{Source: r.SourceType}
			sources[r.SourceType] = sr
		}
		sr.Total++
		if sessCount[rid] > 0 {
			sr.Dispatched++
		}
		if r.DeliveryState == model.ReqDeliveryDelivered {
			sr.Delivered++
		}
		if r.ChainSlug != "" {
			cr := chains[r.ChainSlug]
			if cr == nil {
				cr = &DeliveryChainRow{ChainSlug: r.ChainSlug}
				chains[r.ChainSlug] = cr
			}
			cr.Total++
			if sessCount[rid] > 0 {
				cr.Dispatched++
			}
			if succeeded[rid] {
				cr.Succeeded++
			}
			if r.DeliveryState == model.ReqDeliveryDelivered {
				cr.Delivered++
			}
		}
		out.Details = append(out.Details, DeliveryDetailRow{
			ID: r.ID, Title: r.Title, Owner: r.Owner, Status: r.Status,
			DeliveryState: r.DeliveryState, SourceType: r.SourceType, ChainSlug: r.ChainSlug,
			LatestSessionState: latest[rid], SessionCount: sessCount[rid], UpdatedAt: r.UpdatedAt,
		})
	}
	for _, o := range owners {
		if o.Total > 0 {
			o.DeliveryPct = float64(o.Delivered) * 100 / float64(o.Total)
		}
		out.ByOwner = append(out.ByOwner, *o)
	}
	for _, c := range chains {
		if c.Total > 0 {
			c.DeliveryPct = float64(c.Delivered) * 100 / float64(c.Total)
		}
		out.ByChain = append(out.ByChain, *c)
	}
	for _, s := range sources {
		out.BySource = append(out.BySource, *s)
	}
	sort.Slice(out.ByOwner, func(i, j int) bool {
		if out.ByOwner[i].Total != out.ByOwner[j].Total {
			return out.ByOwner[i].Total > out.ByOwner[j].Total
		}
		return out.ByOwner[i].Owner < out.ByOwner[j].Owner
	})
	sort.Slice(out.BySource, func(i, j int) bool {
		if out.BySource[i].Total != out.BySource[j].Total {
			return out.BySource[i].Total > out.BySource[j].Total
		}
		return out.BySource[i].Source < out.BySource[j].Source
	})
	sort.Slice(out.ByChain, func(i, j int) bool {
		if out.ByChain[i].Total != out.ByChain[j].Total {
			return out.ByChain[i].Total > out.ByChain[j].Total
		}
		return out.ByChain[i].ChainSlug < out.ByChain[j].ChainSlug
	})
	sort.Slice(out.Details, func(i, j int) bool { return out.Details[i].UpdatedAt.After(out.Details[j].UpdatedAt) })
	if len(out.Details) > 50 {
		out.Details = out.Details[:50]
	}
	return out, nil
}

// reqIDString 需求 ID → 会话回链键（bq_session.requirement_id 十进制串，单源）。
func reqIDString(id uint) string { return fmt.Sprintf("%d", id) }
