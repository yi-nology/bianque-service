package service

import (
	"fmt"
	"net/http"
	"strings"
	"time"
)

// Notifier 审批事件通知（PHASE3_PLAN N1）：默认日志后端；webhook URL 配置后转 HTTP POST。
// octopus 模板适配 Phase④；本实现只负责"审批请求发生"这一事实的推送。
type Notifier struct {
	url string // 空 = 仅日志
}

// NewNotifier 构造。
func NewNotifier(url string) *Notifier { return &Notifier{url: url} }

// NotifyApprovalRequested 审批请求通知（fire-and-forget，5s 超时，不阻塞审批主流程）。
func (n *Notifier) NotifyApprovalRequested(approvalID, caseID, requestType string, riskLevel int) {
	if n == nil || n.url == "" {
		return
	}
	body := fmt.Sprintf(`{"type":"approval_requested","approval_id":%q,"case_id":%q,"request_type":%q,"risk_level":%d}`,
		approvalID, caseID, requestType, riskLevel)
	client := &http.Client{Timeout: 5 * time.Second}
	go func() {
		resp, err := client.Post(n.url, "application/json", strings.NewReader(body))
		if err == nil {
			resp.Body.Close()
		}
	}()
}
