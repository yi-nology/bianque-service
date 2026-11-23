// cron 工具层的**缺口补齐**：未装配 / 无会话归属 / 成功回显 三条契约。
//
// ⚠️ 与 cron_test.go 的分工：cron_test.go（批609）已钉 create 全路径、pause_self
//
//	成功与业务失败、list 空表、update 缺 ID、五工具装配；本文件只补它没覆盖到的
//	分支——两条线不重复断言同一路径，避免两份替身/两份断言互相遮蔽。
//
// ⚠️ 断言口径：每条都用**可区分**的特征串（stub 的错误文本 / 载荷里的 id /
//
//	stub 记下的入参），不用「只要不报错就算过」——那种断言恒真，是假绿。
//
// ⚠️ 参数面说明：eino 的 InvokableRun 只做 JSON 反序列化，**不做 jsonschema 校验**
//
//	（schema 只随 Info() 作为 LLM 可见的入参说明）⇒ 「automation_id 必填」等
//	兜底分支在工具层是可达的，可以直接测。
package tools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// portNotReached 哨兵串：装在 port 的错误上。若「拒绝路径」误触达了 port，
// 输出里就会出现这个串——断言「输出不含它」即证明 port 未被调用。
const portNotReached = "PORT-SHOULD-NOT-BE-CALLED"

// decodeCronOut 解工具输出为 JSON 对象（成功路径按字段断言，不依赖键序）。
func decodeCronOut(t *testing.T, out string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("工具输出不是 JSON: %v（输出 %q）", err, out)
	}
	return m
}

// cronToolErrText 取失败观察里的 error 文本。
func cronToolErrText(t *testing.T, out string) string {
	t.Helper()
	m := decodeCronOut(t, out)
	s, _ := m["error"].(string)
	return s
}

// ---- cron_list ----

func TestCronListFailsClosedWithoutPort(t *testing.T) {
	list, err := NewCronList(nil)
	if err != nil {
		t.Fatalf("构造 cron_list 失败: %v", err)
	}
	out, err := list.InvokableRun(cronTestCtx("sess-1"), `{}`)
	if err != nil {
		t.Fatalf("工具不应返回协议错误: %v", err)
	}
	if s := cronToolErrText(t, out); !strings.Contains(s, "cron_list 未装配执行缝") {
		t.Errorf("error = %q，期望含「cron_list 未装配执行缝」", s)
	}
}

func TestCronListRefusesWithoutSessionMeta(t *testing.T) {
	port := &fakeCronPort{listErr: errors.New(portNotReached)}
	list, err := NewCronList(port)
	if err != nil {
		t.Fatalf("构造失败: %v", err)
	}
	out, err := list.InvokableRun(context.Background(), `{}`)
	if err != nil {
		t.Fatalf("工具不应返回协议错误: %v", err)
	}
	if s := cronToolErrText(t, out); !strings.Contains(s, "无法归属会话") {
		t.Errorf("error = %q，期望含「无法归属会话」", s)
	}
	if strings.Contains(out, portNotReached) {
		t.Errorf("拒绝路径不得触达 port（输出 %q）", out)
	}
}

func TestCronListSurfacesPortErrorAsObservation(t *testing.T) {
	port := &fakeCronPort{listErr: errors.New("身份不可管理")}
	list, err := NewCronList(port)
	if err != nil {
		t.Fatalf("构造失败: %v", err)
	}
	out, err := list.InvokableRun(cronTestCtx("sess-1"), `{}`)
	if err != nil {
		t.Fatalf("业务失败不得冒泡成协议错误: %v", err)
	}
	if s := cronToolErrText(t, out); !strings.Contains(s, "身份不可管理") {
		t.Errorf("error = %q，期望含业务原因「身份不可管理」", s)
	}
}

func TestCronListRowsAreReturned(t *testing.T) {
	port := &fakeCronPort{listed: []CronSummary{{AutomationID: "auto-9", Title: "巡检", Status: "active"}}}
	list, err := NewCronList(port)
	if err != nil {
		t.Fatalf("构造失败: %v", err)
	}
	out, err := list.InvokableRun(cronTestCtx("sess-1"), `{}`)
	if err != nil {
		t.Fatalf("工具不应返回协议错误: %v", err)
	}
	m := decodeCronOut(t, out)
	if m["ok"] != true {
		t.Fatalf("ok = %v，期望 true（输出 %q）", m["ok"], out)
	}
	rows, _ := m["automations"].([]any)
	if len(rows) != 1 {
		t.Fatalf("automations 条数 = %d，期望 1（输出 %q）", len(rows), out)
	}
	first, _ := rows[0].(map[string]any)
	if first["automation_id"] != "auto-9" {
		t.Errorf("行内 automation_id = %v，期望 auto-9", first["automation_id"])
	}
	if port.lastSess != "sess-1" {
		t.Errorf("port 收到的会话 = %q，期望 sess-1", port.lastSess)
	}
}

// ---- cron_update ----

func TestCronUpdateFailsClosedWithoutPort(t *testing.T) {
	upd, err := NewCronUpdate(nil)
	if err != nil {
		t.Fatalf("构造 cron_update 失败: %v", err)
	}
	out, err := upd.InvokableRun(cronTestCtx("sess-1"), `{"automation_id":"auto-1"}`)
	if err != nil {
		t.Fatalf("工具不应返回协议错误: %v", err)
	}
	if s := cronToolErrText(t, out); !strings.Contains(s, "cron_update 未装配执行缝") {
		t.Errorf("error = %q，期望含「cron_update 未装配执行缝」", s)
	}
}

func TestCronUpdateRefusesWithoutSessionMeta(t *testing.T) {
	port := &fakeCronPort{updateErr: errors.New(portNotReached)}
	upd, err := NewCronUpdate(port)
	if err != nil {
		t.Fatalf("构造失败: %v", err)
	}
	out, err := upd.InvokableRun(context.Background(), `{"automation_id":"auto-1"}`)
	if err != nil {
		t.Fatalf("工具不应返回协议错误: %v", err)
	}
	if s := cronToolErrText(t, out); !strings.Contains(s, "无法归属会话") {
		t.Errorf("error = %q，期望含「无法归属会话」", s)
	}
	if strings.Contains(out, portNotReached) {
		t.Errorf("拒绝路径不得触达 port（输出 %q）", out)
	}
}

func TestCronUpdateSuccessEchoesAutomationID(t *testing.T) {
	port := &fakeCronPort{}
	upd, err := NewCronUpdate(port)
	if err != nil {
		t.Fatalf("构造失败: %v", err)
	}
	out, err := upd.InvokableRun(cronTestCtx("sess-1"), `{"automation_id":"auto-7","title":"新名"}`)
	if err != nil {
		t.Fatalf("工具不应返回协议错误: %v", err)
	}
	m := decodeCronOut(t, out)
	if m["ok"] != true {
		t.Fatalf("ok = %v，期望 true（输出 %q）", m["ok"], out)
	}
	if m["automation_id"] != "auto-7" {
		t.Errorf("automation_id = %v，期望回显 auto-7", m["automation_id"])
	}
	if port.lastUpdate.AutomationID != "auto-7" {
		t.Errorf("port 收到的 automation_id = %q，期望 auto-7", port.lastUpdate.AutomationID)
	}
	if port.lastUpdate.Title != "新名" {
		t.Errorf("port 收到的 title = %q，期望「新名」", port.lastUpdate.Title)
	}
	if port.lastSess != "sess-1" {
		t.Errorf("port 收到的会话 = %q，期望 sess-1", port.lastSess)
	}
}

// ---- cron_delete ----

func TestCronDeleteFailsClosedWithoutPort(t *testing.T) {
	del, err := NewCronDelete(nil)
	if err != nil {
		t.Fatalf("构造 cron_delete 失败: %v", err)
	}
	out, err := del.InvokableRun(cronTestCtx("sess-1"), `{"automation_id":"auto-1"}`)
	if err != nil {
		t.Fatalf("工具不应返回协议错误: %v", err)
	}
	if s := cronToolErrText(t, out); !strings.Contains(s, "cron_delete 未装配执行缝") {
		t.Errorf("error = %q，期望含「cron_delete 未装配执行缝」", s)
	}
}

func TestCronDeleteRefusesWithoutSessionMeta(t *testing.T) {
	port := &fakeCronPort{deleteErr: errors.New(portNotReached)}
	del, err := NewCronDelete(port)
	if err != nil {
		t.Fatalf("构造失败: %v", err)
	}
	out, err := del.InvokableRun(context.Background(), `{"automation_id":"auto-1"}`)
	if err != nil {
		t.Fatalf("工具不应返回协议错误: %v", err)
	}
	if s := cronToolErrText(t, out); !strings.Contains(s, "无法归属会话") {
		t.Errorf("error = %q，期望含「无法归属会话」", s)
	}
	if strings.Contains(out, portNotReached) {
		t.Errorf("拒绝路径不得触达 port（输出 %q）", out)
	}
}

func TestCronDeleteSuccessEchoesAutomationID(t *testing.T) {
	port := &fakeCronPort{}
	del, err := NewCronDelete(port)
	if err != nil {
		t.Fatalf("构造失败: %v", err)
	}
	out, err := del.InvokableRun(cronTestCtx("sess-1"), `{"automation_id":"auto-7"}`)
	if err != nil {
		t.Fatalf("工具不应返回协议错误: %v", err)
	}
	m := decodeCronOut(t, out)
	if m["ok"] != true {
		t.Fatalf("ok = %v，期望 true（输出 %q）", m["ok"], out)
	}
	if m["automation_id"] != "auto-7" {
		t.Errorf("automation_id = %v，期望回显 auto-7", m["automation_id"])
	}
	if m["message"] != "已删除" {
		t.Errorf("message = %v，期望「已删除」", m["message"])
	}
	if port.lastDelete != "auto-7" {
		t.Errorf("port 收到的 automation_id = %q，期望 auto-7", port.lastDelete)
	}
	if port.lastSess != "sess-1" {
		t.Errorf("port 收到的会话 = %q，期望 sess-1", port.lastSess)
	}
}

// ---- cron_pause_self ----

func TestCronPauseSelfFailsClosedWithoutPort(t *testing.T) {
	pause, err := NewCronPauseSelf(nil)
	if err != nil {
		t.Fatalf("构造 cron_pause_self 失败: %v", err)
	}
	out, err := pause.InvokableRun(cronTestCtx("sess-1"), `{}`)
	if err != nil {
		t.Fatalf("工具不应返回协议错误: %v", err)
	}
	if s := cronToolErrText(t, out); !strings.Contains(s, "cron_pause_self 未装配执行缝") {
		t.Errorf("error = %q，期望含「cron_pause_self 未装配执行缝」", s)
	}
}

func TestCronPauseSelfRefusesWithoutSessionMeta(t *testing.T) {
	port := &fakeCronPort{pauseErr: errors.New(portNotReached)}
	pause, err := NewCronPauseSelf(port)
	if err != nil {
		t.Fatalf("构造失败: %v", err)
	}
	out, err := pause.InvokableRun(context.Background(), `{}`)
	if err != nil {
		t.Fatalf("工具不应返回协议错误: %v", err)
	}
	if s := cronToolErrText(t, out); !strings.Contains(s, "无法归属会话") {
		t.Errorf("error = %q，期望含「无法归属会话」", s)
	}
	if strings.Contains(out, portNotReached) {
		t.Errorf("拒绝路径不得触达 port（输出 %q）", out)
	}
}
