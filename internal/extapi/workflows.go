package extapi

import (
	"net/http"
	"strings"
)

// policyPlan 执行策略档：外部程序**没有审批面** ⇒ confirm 类工具只出方案不执行。
//
// 为什么钉 plan 而不是 confirm：confirm 会把会话卡在 waiting_approval（等人批），
// 而挂件/宿主程序里没有人能批 ⇒ 外部调用会永远挂着；full/auto 又等于给外部
// 程序开直执行后门。plan 是唯一自洽的档：诊断照跑（只读工具照常执行），
// 改动类动作仍须人在控制台批。
const policyPlan = "plan"

// handleWorkflows 工作流清单（挂件的选择器 + 宿主程序的发现面）。
//
// 口径：机器身份视角（零 Viewer）⇒ 平台全局链 + 包声明链；**团队私有链不外露**
// （外部接入面是平台级能力面，不按调用方团队过滤——但也不替调用方泄露他人团队
// 的工作流）。
func (s *Server) handleWorkflows(w http.ResponseWriter, r *http.Request) {
	if s.chains == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "工作流面未装配"})
		return
	}
	rows, err := s.chains.List(r.Context(), machineViewer())
	if err != nil {
		writeErr(w, err)
		return
	}
	out := WorkflowList{Workflows: make([]Workflow, 0, len(rows))}
	for _, t := range rows {
		src := "custom"
		if strings.HasPrefix(t.CreatedBy, "pack:") {
			src = "pack"
		}
		out.Workflows = append(out.Workflows, Workflow{
			Slug:        t.Slug,
			Name:        t.Name,
			Description: t.Description,
			Enabled:     t.Enabled,
			Source:      src,
		})
	}
	// 变量词表：与控制台同一份（agents.GraphVarKeysView 单源）——宿主程序要按
	// 工作流能产出的键去解读报告，词表必须与平台一致，不能各写一份。
	kv := s.chains.VarKeys()
	out.Vars = VarView{NodeKeys: kv.NodeKeys, SysVars: kv.SysVars}
	writeJSON(w, http.StatusOK, out)
}

// handleCreateRun 启动一次工作流运行（entry=chain，治理链零旁路）。
//
// 工作流标识来自路径段（REST 形态，需 %2F 编码）或请求体 workflow 字段（主推形态：
// slug 含斜杠，走路径要么编码要么匹配不上）。
//
// 走 chain.ChainSvc.RunWith 而不是 sessions.Create：模板查找（DB + 包声明链）、
// 停用闸、链触发审计事件都在服务层单源——外部接入面不自己拼一套。
func (s *Server) handleCreateRun(w http.ResponseWriter, r *http.Request) {
	if s.chains == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "工作流面未装配"})
		return
	}
	var req RunRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	slug := strings.TrimSpace(r.PathValue("slug"))
	if slug == "" {
		slug = strings.TrimSpace(req.Workflow)
	}
	if slug == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "缺少工作流标识（workflow）"})
		return
	}
	input := strings.TrimSpace(req.Input)
	if input == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "input 必填（工作流的输入面）"})
		return
	}
	host := strings.TrimSpace(req.Host)
	cluster := strings.TrimSpace(req.Cluster)
	if host != "" && cluster != "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "host 与 cluster 互斥（单机目标 or 集群目标）"})
		return
	}
	sess, err := s.chains.RunWith(r.Context(), slug, input, host, cluster, policyPlan, machineCreator())
	if err != nil {
		writeErr(w, err)
		return
	}
	if req.Wait {
		view, _ := s.waitRunView(r.Context(), sess.SessionID, waitSeconds(req.TimeoutSeconds))
		writeJSON(w, http.StatusOK, view)
		return
	}
	writeJSON(w, http.StatusAccepted, s.buildView(sess, nil))
}
