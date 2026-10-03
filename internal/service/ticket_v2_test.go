package service

// 工单 v2 单测（批次一百零一续）：Jira 创建/流转/搜索三原语（httptest 假端点）。

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func jiraV2Fixture(t *testing.T) (*TicketSvc, *TicketTarget, *[]string, *[]string) {
	t.Helper()
	var calls, bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		buf := make([]byte, 2048)
		n, _ := r.Body.Read(buf)
		calls = append(calls, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
		bodies = append(bodies, string(buf[:n]))
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/rest/api/2/issue":
			_, _ = w.Write([]byte(`{"id":"10001","key":"PROJ-9"}`))
		case r.Method == http.MethodPost && strings.Contains(r.URL.Path, "/transitions"):
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/rest/api/2/search":
			_, _ = w.Write([]byte(`{"issues":[{"key":"PROJ-1","fields":{"summary":"s1","status":{"name":"Open"}}},{"key":"PROJ-2","fields":{"summary":"s2","status":{"name":"Done"}}}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	tgt := &TicketTarget{Adapter: TicketJira, BaseURL: srv.URL, Cred: "ops:token-1", AllowLoopback: true}
	svc := NewTicketSvc()
	return svc, tgt, &calls, &bodies
}

func TestCreateJiraIssue(t *testing.T) {
	svc, tgt, calls, bodies := jiraV2Fixture(t)
	key, err := svc.CreateJiraIssue(context.Background(), *tgt, "PROJ", "Bug",
		"网关 5xx 激增", "根因：连接池打满。建议扩容并观察。")
	if err != nil || key != "PROJ-9" {
		t.Fatalf("创建失败: key=%s err=%v", key, err)
	}
	body := (*bodies)[0]
	if !strings.Contains(body, `"project"`) || !strings.Contains(body, `"Bug"`) || !strings.Contains(body, "网关 5xx 激增") {
		t.Fatalf("fields 缺项: %s", body)
	}
	// 缺 project 拒
	if _, err := svc.CreateJiraIssue(context.Background(), *tgt, "", "Bug", "s", "d"); err == nil {
		t.Fatal("缺 project 应拒")
	}
	_ = calls
}

func TestTransitionJiraIssue(t *testing.T) {
	svc, tgt, calls, _ := jiraV2Fixture(t)
	before := len(*calls)
	if err := svc.TransitionJiraIssue(context.Background(), *tgt, "PROJ-9", "31"); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != before+1 {
		t.Fatalf("流转未发起（%d→%d）", before, len(*calls))
	}
	// 缅参拒
	if err := svc.TransitionJiraIssue(context.Background(), *tgt, "", "31"); err == nil {
		t.Fatal("缺 issue_key 应拒")
	}
}

func TestSearchJiraIssues(t *testing.T) {
	svc, tgt, calls, _ := jiraV2Fixture(t)
	issues, err := svc.SearchJiraIssues(context.Background(), *tgt, `project=PROJ AND status="Open"`, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) != 2 || issues[0].Key != "PROJ-1" || issues[1].Status != "Done" {
		t.Fatalf("搜索形态错: %+v", issues)
	}
	last := (*calls)[len(*calls)-1]
	if !strings.Contains(last, "jql=") || !strings.Contains(last, "maxResults=10") {
		t.Fatalf("搜索参数错: %s", last)
	}
	// 缺 jql 拒
	if _, err := svc.SearchJiraIssues(context.Background(), *tgt, "", 10); err == nil {
		t.Fatal("缺 jql 应拒")
	}
}
