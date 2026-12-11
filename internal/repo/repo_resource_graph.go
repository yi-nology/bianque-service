// repo_resource_graph.go —— 被诊断资源的使用聚合（批次四百四十八）。
//
// # 为什么要有这个面
//
// 平台**没有**「主机/集群清单」——它不维护已知资源表（资源由每次诊断经 MCP（sysprobe）
// 即时发现，落在会话的 host/cluster 列上）。⇒ 「被诊断资源」这个概念**只能从诊断
// 行为里长出来**：某次诊断在某个目标上跑了 ⇒ 那个目标才是「被诊断过的资源」。
//
// ⇒ 聚合面 = 「专家 × 被诊断资源」的使用矩阵（会话数 / 失败数 / 最近一次），它是
// 资源知识图谱的**边**，也是每个资源的**大盘信息**来源。
//
// ⚠️ 口径（与总览面一致）：creator 非空 ⇒ 只统计该作者的会话（��� admin 视角）；
// 空 ⇒ 全量。
package repo

import (
	"context"
	"database/sql/driver"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"

	"gorm.io/gorm"
)

// FlexTime 聚合结果里的时间列（本仓单源：聚合 SQL 的时间列统一扫本类型，勿在消费方再写第二份）（**方言容忍**）。
//
// ⭐ 为什么需要它：SQLite 的聚合函数（MAX）**绕过驱动的时间转换** ⇒ MAX(created_at)
// 以**字符串**返回；而 PG 返回 time.Time ⇒ 同一个 Scan 目标两种形态 ⇒ 直接扫
// *time.Time 会 unsupported Scan（**与 repo_event.go 的 LastEventAt 同一个坑**，
// 那里已实弹过一次：2026-09-10 恢复循环因此永远 continue 跳过、搁浅会话永不回收）。
// ⇒ 扫进本类型（实现 sql.Scanner），两种形态都收；字符串走 ParseEventTime（多格式
// 解析的既有单源）。
type FlexTime struct {
	T time.Time
}

// Scan 实现 sql.Scanner（接受 time.Time / string / []byte / nil）。
func (f *FlexTime) Scan(src any) error {
	switch v := src.(type) {
	case nil:
		f.T = time.Time{}
		return nil
	case time.Time:
		f.T = v
		return nil
	case string:
		t, err := ParseEventTime(v)
		if err != nil {
			return err
		}
		f.T = t
		return nil
	case []byte:
		t, err := ParseEventTime(string(v))
		if err != nil {
			return err
		}
		f.T = t
		return nil
	default:
		return ekiterrors.Newf("flexTime: 未知的时间类型 %T", src)
	}
}

// Value 实现 driver.Valuer（gorm 认它是「可扫可写的普通值类型」；只实现 Scanner
// 时 gorm 会把该字段当成关系字段而报错「invalid field found for struct's field」）。
func (f FlexTime) Value() (driver.Value, error) { return f.T, nil }

// ResourceUsageRow 「专家 × 被诊断资源」的一行聚合。
type ResourceUsageRow struct {
	// Agent 专家 slug（bq_case_step.agent_slug）。
	Agent string
	// Host 被诊断机器（bq_session.host；空=本机）。
	Host string
	// Cluster 被诊断集群（bq_session.cluster；空=非集群目标）。
	Cluster string
	// Sessions 覆盖该（专家,资源）组合的**去重会话数**。
	Sessions int64
	// Steps 环节总数（同一会话可多环节）。
	Steps int64
	// Failed 失败环节数。
	Failed int64
	// LastAt 最近一次使用时刻。
	LastAt time.Time
}

// ResourceUsageSince 窗口内「专家 × 被诊断资源」的使用聚合。
//
// limit=行数上限（防大库全量展开——图谱面只需 Top N）。
func ResourceUsageSince(ctx context.Context, db *gorm.DB, since time.Time, creator string, limit int) ([]ResourceUsageRow, error) {
	limit = clampLimitDefault(limit, 200)
	q := db.WithContext(ctx).Table("bq_case_step AS st").
		Select("st.agent_slug AS agent, s.host AS host, s.cluster AS cluster, "+
			"COUNT(DISTINCT st.session_id) AS sessions, COUNT(*) AS steps, "+
			"COALESCE(SUM(CASE WHEN st.status = ? THEN 1 ELSE 0 END), 0) AS failed, "+
			"MAX(st.created_at) AS last_at", "failed").
		Joins("JOIN bq_session AS s ON s.session_id = st.session_id").
		Where("st.agent_slug <> '' AND st.created_at >= ?", since)
	if creator != "" {
		q = q.Where("s.creator = ?", creator)
	}
	// 扫进中间结构：时间列走 FlexTime（方言容忍），其余直扫。
	var rows []struct {
		Agent    string
		Host     string
		Cluster  string
		Sessions int64
		Steps    int64
		Failed   int64
		LastAt   FlexTime
	}
	err := q.Group("st.agent_slug, s.host, s.cluster").
		Order("sessions DESC, steps DESC").
		Limit(limit).
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]ResourceUsageRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, ResourceUsageRow{
			Agent: r.Agent, Host: r.Host, Cluster: r.Cluster,
			Sessions: r.Sessions, Steps: r.Steps, Failed: r.Failed, LastAt: r.LastAt.T,
		})
	}
	return out, nil
}
