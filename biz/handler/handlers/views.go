// views.go — 内部实体 → IDL 生成视图的映射（手写文件；字段清单以 idl/bianque.thrift 为准）。
package handlers

import (
	"time"

	handlers "git.enjoye.top/enjoydream/bianque/biz/model/handlers"
	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/service"
)

func toSessionView(s *model.Session) *handlers.SessionView {
	return &handlers.SessionView{
		SessionID:        s.SessionID,
		CaseID:           s.CaseID,
		Owner:            s.Owner,
		Entry:            s.Entry,
		Host:             s.Host,
		Status:           s.Status,
		CurrentStep:      s.CurrentStep,
		Title:            s.Title,
		FinalReport:      s.FinalReport,
		TraceID:          s.TraceID,
		PromptTokens:     s.PromptTokens,
		CompletionTokens: s.CompletionTokens,
		LlmCalls:         s.LLMCalls,
		CostUsd:          s.CostUSD,
	}
}

func toStepViews(steps []model.CaseStep) []*handlers.StepView {
	out := make([]*handlers.StepView, 0, len(steps))
	for i := range steps {
		st := &steps[i]
		parent := int64(0) // 0 = 顶层环节
		if st.ParentStepID != nil {
			parent = int64(*st.ParentStepID)
		}
		out = append(out, &handlers.StepView{
			ID:           int64(st.ID),
			AgentSlug:    st.AgentSlug,
			StepType:     st.StepType,
			Status:       st.Status,
			Error:        st.Error,
			Report:       string(st.ReportJSON), // protocol.Report JSON 串；空=未产出
			ParentStepID: parent,
			Seq:          int32(st.Seq),
			Depth:        int32(st.Depth),
			StartedAt:    optTimeString(st.StartedAt),
			FinishedAt:   optTimeString(st.FinishedAt),
		})
	}
	return out
}

func toApprovalView(a *model.Approval) *handlers.ApprovalView {
	return &handlers.ApprovalView{
		ApprovalID:        a.ApprovalID,
		CaseID:            a.CaseID,
		Status:            a.Status,
		RequestType:       a.RequestType,
		RiskLevel:         int64(a.RiskLevel),
		DecisionNote:      a.DecisionNote,
		SessionID:         a.SessionID,
		LlmRiskAssessment: string(a.LLMRiskAssessment), // JSON 串直读（thrift 无透传类型）
		PlanReport:        string(a.PlanReport),
		ExpiresAt:         a.ExpiresAt.Format(time.RFC3339),
		L4FirstAt:         optTime(a.L4FirstAt),
		DecidedBy:         a.DecidedBy,
		DecidedAt:         optTime(a.DecidedAt),
	}
}

// optTime 可空时间 → RFC3339 串（nil 保持 null/缺省）。
func optTime(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.Format(time.RFC3339)
	return &s
}

// optTimeString 可空时间 → RFC3339 串（nil 返回空串；StepView 起止时间用）。
func optTimeString(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Format(time.RFC3339)
}

// toExpertView 名册行 → thrift 视图（spec 2026-09-10 §5）。
func toExpertView(r service.ExpertRow) *handlers.ExpertView {
	// thrift list 零值 nil 会序列化为 null，前端 .length 直接炸——统一归一空数组。
	keywords, domain, symptoms := r.Keywords, r.Domain, r.Symptoms
	if keywords == nil {
		keywords = []string{}
	}
	if domain == nil {
		domain = []string{}
	}
	if symptoms == nil {
		symptoms = []string{}
	}
	if r.Extras == nil {
		r.Extras = map[string]string{}
	}
	skillViews := make([]*handlers.ExpertSkillView, 0, len(r.Skills))
	refOf := func(name string) (agents.SkillRef, bool) {
		for _, ref := range r.SkillRefs {
			if ref.Name == name {
				return ref, true
			}
		}
		return agents.SkillRef{}, false
	}
	for _, m := range r.Skills {
		view := &handlers.ExpertSkillView{
			Name: m.Name, Description: m.Description,
			Version: m.Version, Maturity: m.Maturity,
			Provides: m.Provides,
		}
		if view.Provides == nil {
			view.Provides = []string{}
		}
		// 文件基座约束随行下发（页面契约清单；挂摘覆盖的技能名可能不在基座，无约束）。
		if ref, ok := refOf(m.Name); ok {
			view.VersionRequired = ref.Version
			view.Optional = ref.Optional
		}
		skillViews = append(skillViews, view)
	}
	grants := r.Grants
	if grants == nil {
		grants = []string{}
	}
	return &handlers.ExpertView{
		Slug:          r.Slug,
		Name:          r.Name,
		Pack:          r.Pack,
		Layer:         r.Layer,
		Kind:          r.Kind,
		RoutePriority: r.Priority,
		RouteGroup:    r.Group,
		RouteKeywords: keywords,
		Domain:        domain,
		Symptoms:      symptoms,
		RouteDesc:     r.RouteDesc,
		Enabled:       r.Enabled,
		Locked:        r.Locked,
		Extras:        r.Extras,
		Skills:        skillViews,
		FileSkills:    r.FileSkills,
		Overridden:    r.Overridden,
		Grants:        grants,
	}
}
