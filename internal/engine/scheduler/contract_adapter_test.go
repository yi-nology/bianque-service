package scheduler

// 编排契约适配层的对拍测试：证明扁鹊的领域结构（Session / CaseStep / MCP 工具）
// **确实能**满足 harness 的编排契约——这是 L2 能继续下沉的硬前提，
// 编译通不代表语义对，故此处逐条钉住。

import (
	"errors"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	hcontract "github.com/yi-nology/agent-harness/contract"
)

// 编译期断言：适配层真的实现了三个契约面。
// 这行一旦编译不过，说明 harness 契约与宿主结构脱节了。
var (
	_ hcontract.RunContext = (*sessionCtx)(nil)
	_ hcontract.StepSink   = (*stepSink)(nil)
	_ hcontract.ToolBinder = poolBinder{}
)

// ── RunContext ─────────────────────────────────────────────────────

func TestSessionCtxBasicFields(t *testing.T) {
	sess := &model.Session{SessionID: "s1", CaseID: "c1", Status: "created"}
	c := newRunContext(sess)

	if c.ID() != "s1" || c.CaseID() != "c1" || c.Status() != "created" {
		t.Fatalf("基础字段不符: %s/%s/%s", c.ID(), c.CaseID(), c.Status())
	}
	if c.CurrentStep() != "" {
		t.Fatalf("初始当前环节应为空, got %q", c.CurrentStep())
	}
	if err := c.SetCurrentStep("workflow/fault-diagnosis"); err != nil {
		t.Fatalf("推进环节失败: %v", err)
	}
	if c.CurrentStep() != "workflow/fault-diagnosis" {
		t.Fatalf("当前环节未生效: %q", c.CurrentStep())
	}
}

func TestSessionCtxStatusWhitelist(t *testing.T) {
	c := newRunContext(&model.Session{Status: "created"})
	// 编排语义状态全放行
	for _, s := range []string{"running", "waiting_approval", "succeeded", "failed", "cancelled", "timed_out"} {
		if err := c.SetStatus(s); err != nil {
			t.Fatalf("合法状态 %q 被拒: %v", s, err)
		}
	}
	// 非法状态必须拒绝——状态机红线不在适配层被绕过
	if err := c.SetStatus("garbage_state"); err == nil {
		t.Fatal("非法会话状态应被拒（状态机红线）")
	}
	if c.Status() != "timed_out" {
		t.Fatalf("非法写入后状态不应改变, got %q", c.Status())
	}
}

func TestSessionCtxDomainFields(t *testing.T) {
	sess := &model.Session{SessionID: "s1"}
	c := newRunContext(sess)

	// 领域字段：写入后可读回
	if err := c.SetField("host", "web-01.prod"); err != nil {
		t.Fatalf("写 host 失败: %v", err)
	}
	if got, ok := c.Field("host"); !ok || got != "web-01.prod" {
		t.Fatalf("host 读回失败: %q %v", got, ok)
	}
	if sess.Host != "web-01.prod" {
		t.Fatalf("未落到 Session.Host, got %q", sess.Host)
	}
	// 空值字段读作不存在（编排据此走降级）
	sess.PolicyMode = ""
	if _, ok := c.Field("policy_mode"); ok {
		t.Fatal("空领域字段应读作不存在")
	}
}

func TestSessionCtxFieldFailClosed(t *testing.T) {
	c := newRunContext(&model.Session{})
	// **fail-closed 红线**：未知键必须报错，绝不静默吞。
	// 静默吞会让编排以为写成功了，状态在重启后消失且无人察觉。
	if err := c.SetField("totally_unknown_key", "v"); err == nil {
		t.Fatal("未知领域键应被拒（fail-closed），否则写入静默丢失")
	}
	if _, ok := c.Field("totally_unknown_key"); ok {
		t.Fatal("未知键读取应返回 ok=false")
	}
}

// ── StepSink ───────────────────────────────────────────────────────

type fakeRepoDB struct {
	created    []model.CaseStep
	finished   []model.CaseStep
	failCreate bool
}

func (f *fakeRepoDB) CreateCaseStep(s *model.CaseStep) error {
	if f.failCreate {
		return errors.New("建行失败")
	}
	s.ID = uint64(len(f.created) + 1)
	f.created = append(f.created, *s)
	return nil
}

func (f *fakeRepoDB) FinishCaseStep(id uint64, status, agent, report string) error {
	f.finished = append(f.finished, model.CaseStep{ID: id, Status: status, AgentSlug: agent})
	return nil
}

func TestStepSinkOpenFinish(t *testing.T) {
	sess := &model.Session{SessionID: "s1", CaseID: "c1"}
	db := &fakeRepoDB{}
	sink := newStepSink(sess, db)

	ref, err := sink.Open("specialists/memory-analysis", "内存维度")
	if err != nil || ref.ID != 1 || ref.Name != "specialists/memory-analysis" {
		t.Fatalf("建环节失败: %v %+v", err, ref)
	}
	if db.created[0].Status != "running" || db.created[0].SessionID != "s1" {
		t.Fatalf("环节行不对: %+v", db.created[0])
	}
	if err := sink.Finish(ref, "succeeded"); err != nil {
		t.Fatalf("收口失败: %v", err)
	}
	if db.finished[0].Status != "succeeded" {
		t.Fatalf("收口状态不对: %+v", db.finished[0])
	}
}

func TestStepSinkCreateFailure(t *testing.T) {
	sink := newStepSink(&model.Session{SessionID: "s1", CaseID: "c1"}, &fakeRepoDB{failCreate: true})
	if _, err := sink.Open("x", "y"); err == nil {
		t.Fatal("建行失败应透出错误，不得返回零值 StepRef（否则编排会拿着 ID=0 继续跑）")
	}
}

// ToolBinder 的接口形状与语义由 harness/contract 的自检覆盖（假 binder 钉住
// 「server 空必须报错」「allow 为空=全部工具」）。宿主侧的真池接线需要装配态
// scheduler，不在单测范围——此处只保编译期断言在文件头。
