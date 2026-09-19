// Package repo GORM 数据访问（双方言共用：SQLite standalone / PostgreSQL cluster，PHASE1_PLAN §6.0）。
//
// 本包按聚合拆文件（同包纯函数，零行为语义）：
//
//	repo_session.go    会话生命周期/输入队列/认领/摘要投影
//	repo_step.go       环节 CRUD 与状态机守卫迁移
//	repo_event.go      事件 append-only 读写与审计流
//	repo_approval.go   审批单 CAS 决策/过期/令牌核销
//	repo_usage.go      总览聚合投影（状态分布/用量/专家分布/趋势行）
//	repo_toggle.go     专家/MCP 插拔启停 upsert
//	repo_automation.go 定时规则与运行记录（锚点 CAS 续约）
//	repo_notify.go     终态通知与身份违规推送的扫描兜底游标
//	repo_chain.go      诊断链模板
//
// 约定：本文件只放跨聚合共用件（404 构造、事件载荷兜底）。
package repo

import (
	"encoding/json"
	"fmt"

	ekiterrors "git.enjoye.top/enjoydream/ekit/pkg/errors"
)

// notFoundf 构造 404 业务错误（ekit BizError，handler 层 mw.Fail 直接按 HTTPCode 落 404）。
func notFoundf(format string, args ...any) error {
	return ekiterrors.NewNotFoundError("repo: " + fmt.Sprintf(format, args...))
}

// MustPayload 任意值转 JSON（失败回退为字符串值），事件载荷兜底。
func MustPayload(v any) json.RawMessage {
	if raw, ok := v.(json.RawMessage); ok {
		return raw
	}
	data, err := json.Marshal(v)
	if err != nil {
		data, _ = json.Marshal(map[string]string{"error": fmt.Sprintf("marshal payload: %v", err)})
	}
	return data
}

// ─── 分页钳制单源（spec 2026-09-20-backend-integration-round3 §4）───
// 两种口径是刻意并存不是待统一：回落型用于历史流水（越界视为非法输入给缺省），
// 钳制型是方案审批列表的 idl 契约口径（越界取上限，契约测试按此产用例）。

const (
	pageDefaultLimit = 50
	pageMaxLimit     = 200
)

// ClampLimitFallback 回落型 limit 钳制（审计事件/自动化运行历史）：非正或越上限 → 缺省 50。
func ClampLimitFallback(limit int) int {
	if limit <= 0 || limit > pageMaxLimit {
		return pageDefaultLimit
	}
	return limit
}

// ClampLimitCap 钳制型 limit（方案审批列表，idl 契约口径）：非正 → 缺省 50，越上限钳 200。
func ClampLimitCap(limit int) int {
	if limit <= 0 {
		return pageDefaultLimit
	}
	if limit > pageMaxLimit {
		return pageMaxLimit
	}
	return limit
}

// ClampOffset offset 非负钳制（负值在 SQL 层是错误而非空页）。
func ClampOffset(offset int) int {
	if offset < 0 {
		return 0
	}
	return offset
}
