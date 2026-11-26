package verify

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	agentkitmcp "github.com/oagentkit/mcpkit/mcp"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/oagentkit/goagent-kernel/eventbus"
	"github.com/oagentkit/goagent-kernel/protocol"
)

// invokableStub 假可调用工具（eino InvokableTool 契约：调用入参透传给断言用）。
type invokableStub struct {
	text  string
	last  string
	calls int
}

func (f *invokableStub) Info(_ context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{Name: "stub"}, nil
}

func (f *invokableStub) InvokableRun(_ context.Context, args string, _ ...tool.Option) (string, error) {
	f.calls++
	f.last = args
	return f.text, nil
}

// recoveryFixtureSvc 恢复确认测试夹具：内存库 + 澄清面替身 + 两缝注入。
type recoveryFixtureSvc struct {
	v      *Verifier
	db     *gorm.DB
	tools  map[string]tool.InvokableTool
	change *agents.ChangeDef
}

func newRecoveryFixture(t *testing.T) (*recoveryFixtureSvc, *model.Session, func()) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.Event{}, &model.Session{}, &model.FinalizeOutbox{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	sess := &model.Session{SessionID: "sess-recovery-1", CaseID: "case-x", Status: model.SessionRunning, Host: "web-1"}
	if err := db.Create(sess).Error; err != nil {
		t.Fatalf("seed session: %v", err)
	}
	fx := &recoveryFixtureSvc{db: db, tools: map[string]tool.InvokableTool{}}
	// Pool 仅作非 nil 门面（工具走缝）；零值安全。
	fx.v = New(fakeCore{deps: &contract.Deps{DB: db, Pool: &agentkitmcp.Pool{}}})
	prevTool, prevChange := recoveryToolFor, recoveryChangeLookup
	recoveryToolFor = func(_ Core, _ context.Context, server string, _ []string) (tool.InvokableTool, error) {
		if it, ok := fx.tools[server]; ok {
			return it, nil
		}
		return nil, fmt.Errorf("server %q 未装配", server)
	}
	recoveryChangeLookup = func(_ Core, _ string) (*agents.ChangeDef, bool) {
		if fx.change != nil {
			return fx.change, true
		}
		return nil, false
	}
	return fx, sess, func() {
		recoveryToolFor, recoveryChangeLookup = prevTool, prevChange
	}
}

func (f *recoveryFixtureSvc) setTool(_ *testing.T, server string, stub tool.InvokableTool) {
	f.tools[server] = stub
}

func (f *recoveryFixtureSvc) setChange(t *testing.T, pack, slug string, cmds, verify []string) {
	t.Helper()
	f.change = &agents.ChangeDef{APIVersion: 1, Slug: slug, Pack: pack, RequestType: "tune", Risk: 2,
		Commands: cmds, VerifyReadonly: verify,
		Params: []agents.ChangeParam{
			{Name: "key", Kind: agents.ChangeParamString, Required: true},
			{Name: "value", Kind: agents.ChangeParamString, Required: true},
		}}
}

func TestVerifyRemediationAlertStillFiring(t *testing.T) {
	s, sess, cancel := newRecoveryFixture(t)
	defer cancel()
	seedAlertEvent(t, s, sess.SessionID, "fp-abc-1")
	// am_alerts 返回含 fingerprint = 仍在 firing
	s.setTool(t, "datasources", &invokableStub{text: `{"alerts":[{"fingerprint":"fp-abc-1","status":"firing"}]}`})
	out := s.v.VerifyRemediation(context.Background(), sess, nil)
	if !out.Degraded {
		t.Fatalf("告警仍在 firing 应降级")
	}
	if !hasInterpretation(out.Evidence, "未通过") {
		t.Fatalf("应含未通过证据: %+v", out.Evidence)
	}
}

func TestVerifyRemediationAlertResolved(t *testing.T) {
	s, sess, cancel := newRecoveryFixture(t)
	defer cancel()
	seedAlertEvent(t, s, sess.SessionID, "fp-abc-2")
	s.setTool(t, "datasources", &invokableStub{text: `{"alerts":[{"fingerprint":"fp-other"}]}`})
	out := s.v.VerifyRemediation(context.Background(), sess, nil)
	if out.Degraded {
		t.Fatalf("告警已解除不应降级")
	}
	if !hasInterpretation(out.Evidence, "已解除") {
		t.Fatalf("应含恢复确认通过证据: %+v", out.Evidence)
	}
}

func TestVerifyRemediationCuratedVerifyFailed(t *testing.T) {
	s, sess, cancel := newRecoveryFixture(t)
	defer cancel()
	s.setChange(t, "db-ops", "pg-kill-idle-backend", []string{"echo apply"}, []string{"psql -c 'SELECT 1'"})
	s.setTool(t, "ask-ops", &invokableStub{text: `{"results":[{"command":"psql","exit_code":1,"output":"connection refused"}]}`})
	plan := &protocol.Report{Recommendation: &protocol.Rec{ChangeRef: "pg-kill-idle-backend", ChangeParams: map[string]string{}}}
	out := s.v.VerifyRemediation(context.Background(), sess, plan)
	if !out.Degraded {
		t.Fatalf("编目只读验证非零应降级")
	}
}

func TestVerifyRemediationCuratedVerifyPassed(t *testing.T) {
	s, sess, cancel := newRecoveryFixture(t)
	defer cancel()
	s.setChange(t, "os-basics", "sysctl-kv-tune", []string{"sysctl -w {{key}}={{value}}"}, []string{"sysctl -n {{key}}"})
	s.setTool(t, "ask-ops", &invokableStub{text: `{"results":[{"command":"sysctl -n","exit_code":0,"output":"4 4 1 7"}]}`})
	plan := &protocol.Report{Recommendation: &protocol.Rec{ChangeRef: "sysctl-kv-tune", ChangeParams: map[string]string{"key": "kernel.printk", "value": "4 4 1 7"}}}
	out := s.v.VerifyRemediation(context.Background(), sess, plan)
	if out.Degraded {
		t.Fatalf("只读验证全零不应降级")
	}
	if !hasInterpretation(out.Evidence, "零退出") {
		t.Fatalf("应含通过证据: %+v", out.Evidence)
	}
}

func TestVerifyRemediationSkips(t *testing.T) {
	s, sess, cancel := newRecoveryFixture(t)
	defer cancel()
	// 无告警来源 + 无编目引用：全跳过，零证据零降级
	out := s.v.VerifyRemediation(context.Background(), sess, &protocol.Report{Recommendation: &protocol.Rec{}})
	if out.Degraded || len(out.Evidence) > 0 {
		t.Fatalf("双跳过应零证据零降级: %+v", out)
	}
}

func seedAlertEvent(t *testing.T, s *recoveryFixtureSvc, sessionID, fingerprint string) {
	t.Helper()
	payload, _ := json.Marshal(map[string]any{"fingerprint": fingerprint})
	ev := &model.Event{SessionID: sessionID, CaseID: "case-x", Type: eventbus.EventAlertReceived,
		Level: "info", Payload: json.RawMessage(payload)}
	if err := repo.InsertEvent(context.Background(), s.db, ev); err != nil {
		t.Fatalf("seed alert event: %v", err)
	}
}

func hasInterpretation(evs []protocol.Evidence, sub string) bool {
	for _, e := range evs {
		if strings.Contains(e.Interpretation, sub) {
			return true
		}
	}
	return false
}
