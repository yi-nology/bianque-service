// cron 五工具的参数面/ctx 归属/业务失败观察形态判定（批609 T7）。防递归/配额语义在
// adapter(T8)测——这里只钉 tools 层把 port 错误包成 JSON 观察(errorAsObservation 语义)。
package tools

import (
	"context"
	"errors"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/mcpclient"
)

// fakeCronPort 记录式替身。
//
// 记录面扩到全方法（会话归属 + update/delete 入参）：工具层契约要证明的是
// 「port 收到的会话与入参对得上」——只回放结果、不记录入参的替身证不了这一点。
type fakeCronPort struct {
	created    CronCreated
	createErr  error
	listed     []CronSummary
	listErr    error
	updateErr  error
	deleteErr  error
	pauseErr   error
	lastCreate CronCreateSpec
	lastUpdate CronUpdateSpec
	lastDelete string
	lastSess   string
}

func (f *fakeCronPort) Create(_ context.Context, sessionID string, spec CronCreateSpec) (CronCreated, error) {
	f.lastSess = sessionID
	f.lastCreate = spec
	return f.created, f.createErr
}
func (f *fakeCronPort) List(_ context.Context, sessionID string) ([]CronSummary, error) {
	f.lastSess = sessionID
	return f.listed, f.listErr
}
func (f *fakeCronPort) Update(_ context.Context, sessionID string, spec CronUpdateSpec) error {
	f.lastSess = sessionID
	f.lastUpdate = spec
	return f.updateErr
}
func (f *fakeCronPort) Delete(_ context.Context, sessionID, automationID string) error {
	f.lastSess = sessionID
	f.lastDelete = automationID
	return f.deleteErr
}
func (f *fakeCronPort) PauseSelf(_ context.Context, sessionID string) error {
	f.lastSess = sessionID
	return f.pauseErr
}

func cronTestCtx(sessionID string) context.Context {
	return mcpclient.WithRequestMeta(context.Background(), map[string]any{
		mcpclient.MetaSessionID: sessionID,
	})
}

func TestCronCreateSuccess(t *testing.T) {
	port := &fakeCronPort{created: CronCreated{AutomationID: "auto-x", Title: "早巡", Status: "active"}}
	tool, err := NewCronCreate(port)
	if err != nil {
		t.Fatal(err)
	}
	out, err := tool.InvokableRun(cronTestCtx("sess-1"), `{"title":"早巡","trigger_type":"cron","cron_expr":"0 9 * * *","input":"巡检"}`)
	if err != nil {
		t.Fatalf("成功路径不应返 error: %v", err)
	}
	if !strings.Contains(out, "auto-x") {
		t.Fatalf("出参应含 automation_id: %s", out)
	}
	if port.lastSess != "sess-1" {
		t.Fatalf("port 应拿到会话归属: %q", port.lastSess)
	}
	if port.lastCreate.CronExpr != "0 9 * * *" {
		t.Fatalf("spec 应透传 cron_expr: %+v", port.lastCreate)
	}
}

func TestCronCreateQuotaErrorBecomesObservation(t *testing.T) {
	// 配额/校验失败=业务失败:不返 error,包成 JSON 观察回喂 LLM(errorAsObservation)。
	port := &fakeCronPort{createErr: errors.New("自动化规则数已达上限（200），请先清理")}
	tool, _ := NewCronCreate(port)
	out, err := tool.InvokableRun(cronTestCtx("sess-1"), `{"title":"x","trigger_type":"cron","cron_expr":"0 9 * * *","input":"y"}`)
	if err != nil {
		t.Fatalf("业务失败不应冒泡 error: %v", err)
	}
	if !strings.Contains(out, "上限") || !strings.Contains(out, `"ok":false`) {
		t.Fatalf("应包成含原因的观察: %s", out)
	}
}

func TestCronCreateMissingSession(t *testing.T) {
	port := &fakeCronPort{}
	tool, _ := NewCronCreate(port)
	out, err := tool.InvokableRun(context.Background(), `{"title":"x","trigger_type":"cron","cron_expr":"0 9 * * *","input":"y"}`)
	if err != nil {
		t.Fatalf("不应返 error: %v", err)
	}
	if !strings.Contains(out, "session") {
		t.Fatalf("应提示缺会话归属: %s", out)
	}
	if port.lastSess != "" {
		t.Fatal("无会话时 port 不应被调用")
	}
}

func TestCronCreateNilPort(t *testing.T) {
	tool, _ := NewCronCreate(nil)
	out, err := tool.InvokableRun(cronTestCtx("sess-1"), `{"title":"x","trigger_type":"cron","cron_expr":"0 9 * * *","input":"y"}`)
	if err != nil || !strings.Contains(out, "未装配") {
		t.Fatalf("缺 port 应返回「未装配」观察: out=%s err=%v", out, err)
	}
}

func TestCronPauseSelfSuccess(t *testing.T) {
	port := &fakeCronPort{}
	tool, _ := NewCronPauseSelf(port)
	out, err := tool.InvokableRun(cronTestCtx("sess-auto"), `{}`)
	if err != nil || !strings.Contains(out, "已暂停") {
		t.Fatalf("pause_self 成功: out=%s err=%v", out, err)
	}
}

func TestCronPauseSelfErrorBecomesObservation(t *testing.T) {
	// 普通会话 pause_self 拒=业务观察(说明原因),不冒泡。
	port := &fakeCronPort{pauseErr: errors.New("本会话不是定时任务派生，无任务可停")}
	tool, _ := NewCronPauseSelf(port)
	out, err := tool.InvokableRun(cronTestCtx("sess-manual"), `{}`)
	if err != nil {
		t.Fatalf("不应冒泡: %v", err)
	}
	if !strings.Contains(out, `"ok":false`) {
		t.Fatalf("应包成观察: %s", out)
	}
}

func TestCronListEmptyReturnsArray(t *testing.T) {
	port := &fakeCronPort{listed: nil}
	tool, _ := NewCronList(port)
	out, err := tool.InvokableRun(cronTestCtx("sess-1"), `{}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `"automations":[]`) {
		t.Fatalf("空列表应返回空数组非 null: %s", out)
	}
}

func TestCronUpdateRequiresID(t *testing.T) {
	port := &fakeCronPort{}
	tool, _ := NewCronUpdate(port)
	out, err := tool.InvokableRun(cronTestCtx("sess-1"), `{"title":"x"}`)
	if err != nil || !strings.Contains(out, "automation_id 必填") {
		t.Fatalf("缺 ID 应观察提示: out=%s err=%v", out, err)
	}
}

func TestCronToolsReturnsFive(t *testing.T) {
	tools, err := NewCronTools(&fakeCronPort{})
	if err != nil {
		t.Fatal(err)
	}
	if len(tools) != 5 {
		t.Fatalf("应五工具: %d", len(tools))
	}
}

// 连败数透传（批681）：cron_list 出参带 consecutive_failures，agent 可据此 pause_self。
func TestCronListCarriesConsecutiveFailures(t *testing.T) {
	port := &fakeCronPort{listed: []CronSummary{{AutomationID: "a1", ConsecutiveFailures: 4}}}
	tool, err := NewCronList(port)
	if err != nil {
		t.Fatal(err)
	}
	out, err := tool.InvokableRun(cronTestCtx("sess-1"), `{}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `"consecutive_failures":4`) {
		t.Fatalf("连败数未透传: %s", out)
	}
}
