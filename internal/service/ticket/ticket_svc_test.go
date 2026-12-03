package ticket

// 工单回写单测（批次九十九，G8）：Jira REST 评论（Basic 认证/路径/脱敏）与
// PagerDuty Events v2 备注（dedup/routing key）；netguard 负例与错误信封。

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPostJiraComment(t *testing.T) {
	var gotAuth, gotPath, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		buf := make([]byte, 1024)
		n, _ := r.Body.Read(buf)
		gotBody = string(buf[:n])
		_, _ = w.Write([]byte(`{"id":"10000"}`))
	}))
	defer srv.Close()

	svc := NewTicketSvc()
	ctx := context.Background()
	ack, err := svc.PostComment(ctx, TicketTarget{
		Adapter: TicketJira, BaseURL: srv.URL, Cred: "ops@example.com:apitoken", IssueKey: "PROJ-7", AllowLoopback: true,
	}, TicketPayload{SessionID: "sess-1", Status: "succeeded", Title: "5xx 排查",
		Summary: "根因是网关连接池打满，token sk-live-9 不外泄", URL: "http://x/console"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ack, "PROJ-7") {
		t.Fatalf("ack 形态错: %s", ack)
	}
	if gotPath != "/rest/api/2/issue/PROJ-7/comment" {
		t.Fatalf("jira 路径错: %s", gotPath)
	}
	if !strings.HasPrefix(gotAuth, "Basic ") {
		t.Fatalf("Basic 认证缺失: %q", gotAuth)
	}
	if !strings.Contains(gotBody, "扁鹊诊断") || !strings.Contains(gotBody, "sess-1") {
		t.Fatalf("回写体缺正文: %s", gotBody)
	}
	// 脱敏语义注记：commentBody 走 pii.Redact(logredact.Redact(…))（批次二百七十八，
	// 凭据形态+PII 价值面双层；无字段名上下文=直通形态）——字段名感知脱敏在事件
	// payload 层（MustPayload/RedactValue）已由上游承担；回写体断言只核「正文四段
	// 完整」，PII 打码单测见 TestCommentBodyPIIMask。
	// 非法适配器
	if _, err := svc.PostComment(ctx, TicketTarget{Adapter: "servicenow"}, TicketPayload{}); err == nil {
		t.Fatal("非法适配器应拒")
	}
	// netguard 负例：元数据地址
	if _, err := svc.PostComment(ctx, TicketTarget{Adapter: TicketJira,
		BaseURL: "http://169.254.169.254", Cred: "a:b", IssueKey: "X-1"}, TicketPayload{}); err == nil {
		t.Fatal("元数据地址应被出站守卫拒")
	}
	// 上游 500 → 错误信封
	srv.Close()
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(500)
	}))
	defer srv2.Close()
	if _, err := svc.PostComment(ctx, TicketTarget{Adapter: TicketJira,
		BaseURL: srv2.URL, Cred: "a:b", IssueKey: "X-1", AllowLoopback: true}, TicketPayload{}); err == nil ||
		!strings.Contains(err.Error(), "500") {
		t.Fatalf("上游 500 应显形: %v", err)
	}
}

func TestPostPagerDutyNote(t *testing.T) {
	var gotBody string
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		buf := make([]byte, 1024)
		n, _ := r.Body.Read(buf)
		gotBody = string(buf[:n])
		gotPath = r.URL.Path
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()

	oldPD := pdURL
	pdURL = srv.URL + "/v2/en/note"
	defer func() { pdURL = oldPD }()
	svc := NewTicketSvc()
	ack, err := svc.PostComment(context.Background(), TicketTarget{
		Adapter: TicketPagerDuty, Cred: "routing-key-1", AllowLoopback: true,
	}, TicketPayload{SessionID: "sess-9", Status: "succeeded", Title: "t", Summary: "s"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ack, "pagerduty") {
		t.Fatalf("ack 形态错: %s", ack)
	}
	if !strings.Contains(gotBody, "routing-key-1") || !strings.Contains(gotBody, "sess-9") {
		t.Fatalf("payload 缺 routing_key/dedup_key: %s", gotBody)
	}
	if gotPath != "/v2/en/note" {
		t.Fatalf("Events v2 路径错: %s", gotPath)
	}
	// 缺 routing key
	if _, err := svc.PostComment(context.Background(), TicketTarget{Adapter: TicketPagerDuty},
		TicketPayload{}); err == nil {
		t.Fatal("缺 routing key 应拒")
	}
}

// TestCommentBodyPIIMask 外发正文 PII 价值面打码（批次二百七十八）：工单回写
// 出平台边界（Jira/PagerDuty），手机号/身份证不得原文外送。
func TestCommentBodyPIIMask(t *testing.T) {
	body := commentBody(TicketPayload{Title: "工单", SessionID: "sess-1", Status: "succeeded",
		Summary: "用户 13812345678 报障，登记号 11010519491231002X，订单 123456789012345678 无关"})
	if strings.Contains(body, "13812345678") || strings.Contains(body, "11010519491231002X") {
		t.Fatalf("外发正文 PII 未打码: %s", body)
	}
	// 身份证形态随 kernel v0.43：只留前 4 位（上游把尾部两位也打掉了，更严）。
	if !strings.Contains(body, "138****5678") || !strings.Contains(body, "1101**************") {
		t.Fatalf("应保打码形态: %s", body)
	}
	if !strings.Contains(body, "123456789012345678") {
		t.Fatalf("无关长数字串被误伤: %s", body)
	}
}
