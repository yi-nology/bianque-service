// trace.go —— 会话执行 Trace 诊断端点（批713，runtime v0.9.0 trace 读模型）。
//
// 产品形态：**平台自我诊断面**——外部监控/工单程序按会话拉「发生了什么」的
// 八问答案（多少次执行/哪个工具最慢/哪次失败/为什么暂停/终态失败原因/token
// 消耗），与扁鹊「望闻问切」同构：医生给自己体检。数据源是内存读模型
// （Collector，不落库不改事件面），进程重启即失——found=false 如实报「无
// 观测数据」，不猜不补。
package extapi

import (
	"net/http"
	"strings"

	"github.com/yi-nology/goagent-runtime/trace"
)

// traceResponse 诊断端点响应：八问答案 + 层级明细（Session→Run→Turn→ToolCall）。
//
// 问5（哪个 Worker 接管）刻意缺席：worker 身份在 kernel taskboard 判据面
// （Owner/Fence），不在事件投影里（trace 包 ADR-0011 同裁决）——观测面不
// 复制判据面，调用方走任务板查询。
type traceResponse struct {
	SessionID string `json:"session_id"`
	// Found 读模型是否有该会话的观测数据（false=进程重启后无存量/会话未产生
	// loop 事件——不是错误，是「无数据」的如实表达）。
	Found bool `json:"found"`
	// ── 八问（issue #42 运营面；问5 见类型注释） ──
	RunCount        int                  `json:"run_count"`                   // 问1：多少次 Run
	SlowestToolCall *trace.ToolCallTrace `json:"slowest_tool_call,omitempty"` // 问3
	Failures        []trace.RunTrace     `json:"failures,omitempty"`          // 问4
	PauseReason     string               `json:"pause_reason,omitempty"`      // 问6：挂起调用 ID（awaiting_approval）
	TerminalFailure string               `json:"terminal_failure,omitempty"`  // 问7：终态 failed 的错误文本
	Usage           traceUsage           `json:"usage"`                       // 问8：token 消耗
	// Runs 层级明细（问2 的数据源：每 Run 的 Turns 数=回合数；调试下钻用）。
	Runs []trace.RunTrace `json:"runs,omitempty"`
}

// traceUsage token 聚合（chat.Usage 无 JSON 标签——本层定形，避免暴露上游
// 字段名漂移面）。
type traceUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

// handleTrace GET /v1/runs/{id}/trace —— 会话执行 Trace 八问诊断。
//
// id=会话 ID（与 /v1/runs/{id} 同一标识面）。鉴权走 Handler 外层 Bearer
// （非 publicPath ⇒ 每请求常量时间比对）；数据面语义：
//   - 会话不存在 → 404（DB 面判定，与 handleRun 同口径）
//   - 会话存在但读模型无数据 → 200 found:false（进程重启/无 loop 事件，
//     内存读模型的如实形态——绝不空 JSON 冒充有数据）
//   - traceC 未装配 → 503（装配缺位，不猜）
func (s *Server) handleTrace(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "缺少 run id"})
		return
	}
	if s.traceC == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "trace 读模型未装配"})
		return
	}
	// 会话存在性走 DB（与 handleRun 同口径）：读模型是内存投影，不能用它
	// 判「会话是否存在」（无数据 ≠ 不存在）。
	if _, _, err := s.sessions.Get(r.Context(), id); err != nil {
		writeErr(w, err)
		return
	}

	st, found := s.traceC.Session(id)
	resp := traceResponse{SessionID: id, Found: found}
	if found {
		resp.RunCount = s.traceC.RunCount(id)
		if sc, ok := s.traceC.SlowestToolCall(id); ok {
			resp.SlowestToolCall = &sc
		}
		resp.Failures = s.traceC.Failures(id)
		if p, ok := s.traceC.PauseReason(id); ok {
			resp.PauseReason = p
		}
		if tf, ok := s.traceC.TerminalFailure(id); ok {
			resp.TerminalFailure = tf
		}
		u := s.traceC.Usage(id)
		resp.Usage = traceUsage{
			PromptTokens: u.PromptTokens, CompletionTokens: u.CompletionTokens,
			TotalTokens: u.TotalTokens,
		}
		resp.Runs = st.Runs
	}
	writeJSON(w, http.StatusOK, resp)
}
