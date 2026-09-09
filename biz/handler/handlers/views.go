// views.go — 内部实体 → IDL 生成视图的映射（手写文件；字段清单以 idl/bianque.thrift 为准）。
package handlers

import (
	"time"

	handlers "git.enjoye.top/enjoydream/bianque/biz/model/handlers"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func toSessionView(s *model.Session) *handlers.SessionView {
	return &handlers.SessionView{
		SessionID:   s.SessionID,
		CaseID:      s.CaseID,
		Owner:       s.Owner,
		Entry:       s.Entry,
		Host:        s.Host,
		Status:      s.Status,
		CurrentStep: s.CurrentStep,
		Title:       s.Title,
		FinalReport: s.FinalReport,
		TraceID:     s.TraceID,
	}
}

func toStepViews(steps []model.CaseStep) []*handlers.StepView {
	out := make([]*handlers.StepView, 0, len(steps))
	for i := range steps {
		st := &steps[i]
		out = append(out, &handlers.StepView{
			ID:        int64(st.ID),
			AgentSlug: st.AgentSlug,
			StepType:  st.StepType,
			Status:    st.Status,
			Error:     st.Error,
			Report:    string(st.ReportJSON), // protocol.Report JSON 串；空=未产出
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
