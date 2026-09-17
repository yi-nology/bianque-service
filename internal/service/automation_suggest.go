package service

// FR-11 对话式定时化建议（spec 2026-09-11-automation）：巡检会话成功后，往该会话时间线
// 发一条 automation_suggested 事件（含可直接建规则的草稿）——前端渲染建议卡，
// 用户点「创建定时任务」走预填抽屉确认。建议只是时间线事件，不自动建规则：
// 排期是人家的运维节奏，确认权在用户。

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"git.enjoye.top/enjoydream/agentkit/textutil"
	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// suggestCronHint 建议卡预填的排期（每天 09:00，本地时区；用户可在抽屉改）。
const suggestCronHint = "0 9 * * *"

// MaybeSuggestAutomation 巡检成功后的定时化建议：满足条件则落一条 automation_suggested
// 事件并广播，返回是否发出。条件（全部满足才建议）：
//  1. 入口 patrol 且终态 succeeded；
//  2. 该会话尚未建议过（事件幂等，重放/重扫安全）；
//  3. 不存在同质（入口+输入+目标机）的启用中规则——已有定时化就别再问。
func (s *AutomationSvc) MaybeSuggestAutomation(ctx context.Context, sess *model.Session) bool {
	if s.bus == nil || sess == nil || sess.Entry != "patrol" || sess.Status != "succeeded" {
		return false
	}
	// 机器会话不反向建议（实弹审计）：自动化自己触发的巡检会话再收「建议定时化」卡
	// 是同义反复——建议只面向人为发起的巡检。
	if strings.HasPrefix(sess.Creator, "automation:") {
		return false
	}
	// 会话原始输入 = 第一条 user_input 事件（原创问原文；Title 是其截断形式）
	input := sess.Title
	if evs, err := repo.ListEventsByType(ctx, s.db, sess.SessionID, eventbus.EventUserInput, 1); err == nil && len(evs) > 0 {
		var p struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(evs[0].Payload, &p) == nil && strings.TrimSpace(p.Text) != "" {
			input = p.Text
		}
	}
	input = strings.TrimSpace(input)
	if input == "" {
		return false
	}
	// 去重①：本会话已建议过
	if evs, err := repo.ListEventsByType(ctx, s.db, sess.SessionID, eventbus.EventAutomationSuggested, 1); err != nil || len(evs) > 0 {
		return false
	}
	// 去重②：同质规则已存在（host 归一：空=localhost）
	host := sess.Host
	if host == "" {
		host = "localhost"
	}
	if exists, err := repo.ExistsSimilarAutomation(ctx, s.db, "patrol", input, host); err != nil || exists {
		return false
	}
	draft := map[string]any{
		"title":     textutil.TruncEllipsis("每日巡检 · "+input, 100),
		"entry":     "patrol",
		"input":     input,
		"host":      host,
		"cron_hint": suggestCronHint,
	}
	if pinned := strings.TrimSpace(sess.PinnedExpert); pinned != "" {
		// 巡检会话绑定的执行专家随建议带入规则（抽屉可改）——定时化的执行者身份不丢。
		draft["expert_slug"] = pinned
	}
	row := model.Event{
		SessionID: sess.SessionID, CaseID: sess.CaseID,
		Type: eventbus.EventAutomationSuggested, Level: "info",
		Payload: repo.MustPayload(draft), CreatedAt: time.Now(),
	}
	if err := repo.InsertEvent(ctx, s.db, &row); err != nil {
		s.warnf("定时化建议落库失败: session=%s err=%v", sess.SessionID, err)
		return false
	}
	s.bus.Broadcast(eventbus.Event{
		ID: row.ID, SessionID: sess.SessionID, CaseID: sess.CaseID,
		Type: row.Type, Level: row.Level, Payload: draft, OccurredAt: row.CreatedAt,
	})
	s.warnf("定时化建议已发: session=%s", sess.SessionID)
	return true
}
