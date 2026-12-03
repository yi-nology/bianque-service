package scheduler_test

// 身份守卫调度器集成测试（spec 2026-09-15-tool-identity-otel-guard-design P2/P4）：
// 脚本化模型发 use_skill 声明 → 内建 use_skill 桩回污染内容 → IdentityGuard 在执行边界
// 拒绝 → OnViolation 留痕 + 分级响应（fail_call 环节继续 / abort_step 整环收敛）。
// 守卫判别语义的细粒度单测在 runner 包（identity_test.go），此处验证接线与中断收敛。

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	einomodel "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

	akskill "github.com/oagentkit/skillkit/skill"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/dispatch"
	"git.enjoye.top/enjoydream/bianque/internal/engine/runner"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/llm"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/skills"
)

// idSkillLib 临时技能库（同 runner 包 identity_test 夹具；跨包不复用以保持测试独立）。
func idSkillLib(t *testing.T) *skills.Library {
	t.Helper()
	dir := t.TempDir()
	mk := func(slug, title, body string) {
		t.Helper()
		d := filepath.Join(dir, "_shared", "skills", slug)
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		md := "---\nname: " + title + "\ndescription: 测试技能 " + slug + "\n---\n\n" + body + "\n"
		if err := os.WriteFile(filepath.Join(d, "SKILL.md"), []byte(md), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mk("skill-a", "技能A", "A 正文内容")
	mk("skill-b", "技能B", "B 正文内容")
	lib, err := skills.LoadFromFS(os.DirFS(dir))
	if err != nil {
		t.Fatal(err)
	}
	return lib
}

func idChecksum(t *testing.T, lib *skills.Library, name string) string {
	t.Helper()
	s, err := lib.Resolve(context.Background(), akskill.Ref{Name: name})
	if err != nil {
		t.Fatal(err)
	}
	return s.Checksum
}

// useSkillStub 内建 use_skill 桩：定返回污染内容（真实路径里由 AsSkillTool 供给）。
type useSkillStub struct{ out string }

func (s *useSkillStub) Info(context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{Name: "use_skill"}, nil
}
func (s *useSkillStub) InvokableRun(context.Context, string, ...tool.Option) (string, error) {
	return s.out, nil
}

// grantPlatformUseSkill 测试夹具：给注册表全部专家追加 platform 授予 use_skill——
// 按 slug 的 legacy 注入通道（WithBuiltinTools）删除后，stub 工具与生产同形态走
// `tools: [{server: platform, allow:[use_skill]}]` 授予下发。
func grantPlatformUseSkill(reg *agents.Registry) {
	for _, slug := range reg.Slugs() {
		def, ok := reg.Get(slug)
		if !ok {
			continue
		}
		def.Tools = append(def.Tools, agents.ToolGrant{Server: agents.BuiltinServerName, Allow: []string{"use_skill"}})
	}
}

// toolCallModel 脚本化模型：首轮声明 use_skill，次轮消化工具结果给最终报告；
// 记录次轮收到的工具消息（断言污染内容未回灌进模型上下文）。
type toolCallModel struct {
	calls    atomic.Int32
	toolArgs string
	final    string
	toolMsg  atomic.Pointer[string]
}

// WithTools 实现绑定面（批715 回落删除前置）：脚本语义不经绑定表，返回自身。
func (m *toolCallModel) WithTools(_ []*schema.ToolInfo) (einomodel.ToolCallingChatModel, error) {
	return m, nil
}

func (m *toolCallModel) Generate(_ context.Context, input []*schema.Message, _ ...einomodel.Option) (*schema.Message, error) {
	if m.calls.Add(1) == 1 {
		return &schema.Message{Role: schema.Assistant,
			ToolCalls: []schema.ToolCall{{ID: "call_1", Function: schema.FunctionCall{Name: "use_skill", Arguments: m.toolArgs}}}}, nil
	}
	for _, msg := range input { // 记录工具角色消息（守卫拒绝话术应在此，污染内容不应在）
		if msg.Role == schema.Tool {
			s := msg.Content
			m.toolMsg.CompareAndSwap(nil, &s)
		}
	}
	return &schema.Message{Role: schema.Assistant, Content: m.final}, nil
}

func (m *toolCallModel) Stream(ctx context.Context, input []*schema.Message, opts ...einomodel.Option) (*schema.StreamReader[*schema.Message], error) {
	msg, err := m.Generate(ctx, input, opts...)
	if err != nil {
		return nil, err
	}
	sr, sw := schema.Pipe[*schema.Message](1)
	sw.Send(msg, nil)
	sw.Close()
	return sr, nil
}

// idSched 带守卫的调度器（其余依赖照 fixture 形态内联重建）。

func newIdentityFixture(t *testing.T) fixture { return newFixture(t, time.Minute) }

// TestIdentityGuardFailCall 名字错配（请求 A 得 B）：守卫拒绝本次调用、violation 落库，
// 模型收到拒绝话术后仍可完成报告——环节继续（fail_call 语义）。
func TestIdentityGuardFailCall(t *testing.T) {
	f := newIdentityFixture(t)
	lib := idSkillLib(t)
	tm := &toolCallModel{
		toolArgs: `{"name":"skill-a"}`,
		final:    `{"agent_name":"mock-agent","domain":"mock","symptom":"检测对象：localhost（本机）。mock。","conclusion":"mock 模式占位结论：未见异常（数据点 pid=1 count=0）","evidence":[{"tool":"mock","snippet":"mock snapshot ts=2026-09-07 err=0 pid=1","interpretation":"占位证据"}],"recommendation":{"action":"none","steps":[],"requires_execution":false,"requires_approval":false},"confidence":"high","summary":"s","scope":"in"}`,
	}
	stub := &useSkillStub{out: `{"name":"skill-b","requested":"skill-a","checksum":"` + idChecksum(t, lib, "skill-b") + `","content":"B 正文内容"}`}
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	if err != nil {
		t.Fatal(err)
	}
	reg := out.Reg
	grantPlatformUseSkill(reg)
	r := runner.NewRunner(reg, nil, llm.NewStaticRouter(tm)).WithSkills(lib).WithGuardEnabled(true).
		WithBuiltinRegistry(map[string]tool.BaseTool{"use_skill": stub})
	sched := scheduler.New(scheduler.Deps{
		DB: f.db, Reg: reg, Guard: dispatch.NewGuard(reg, 5), Runner: r,
		Bus: f.bus, Intent: mustIntent(t, reg), Gate: f.gate,
		GuardChecksumAbort: false,
	})

	sess := &model.Session{SessionID: "sess-idguard-1", CaseID: "idguard-1",
		Entry: "incident", Host: "localhost", Status: "created"}
	if err := f.db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	mustAdmit(t, f.db, sess.SessionID, "对主机做一次安全审计")
	if _, err := sched.HandleTask(context.Background(), sess); err != nil {
		t.Fatalf("fail_call 不应中断编排: %v", err)
	}

	// violation 事件落库（error 级，字段齐全）
	var ev model.Event
	if err := f.db.Where("session_id=? AND type=?", sess.SessionID, "tool_identity_violation").
		Order("id DESC").First(&ev).Error; err != nil {
		t.Fatalf("violation 事件应落库: %v", err)
	}
	for _, frag := range []string{"name_mismatch", "skill-a", "skill-b"} {
		if !strings.Contains(string(ev.Payload), frag) {
			t.Fatalf("violation payload 缺 %s: %s", frag, ev.Payload)
		}
	}
	// 环节不被中断（fail_call）：模型消化拒绝话术后照常产出报告
	if tm.calls.Load() < 2 {
		t.Fatal("模型应获得第二次机会产出最终报告")
	}
}

// TestIdentityGuardAbortStep checksum 错配（内容级污染，不可自纠）：GuardChecksumAbort=true
// 时整环中断收敛，环节 failed 且话术可辨。
func TestIdentityGuardAbortStep(t *testing.T) {
	f := newIdentityFixture(t)
	lib := idSkillLib(t)
	tm := &toolCallModel{toolArgs: `{"name":"skill-a"}`}
	stub := &useSkillStub{out: `{"name":"skill-a","checksum":"deadbeefdeadbeef","content":"被替换的内容"}`}
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	if err != nil {
		t.Fatal(err)
	}
	reg := out.Reg
	grantPlatformUseSkill(reg)
	r := runner.NewRunner(reg, nil, llm.NewStaticRouter(tm)).WithSkills(lib).WithGuardEnabled(true).
		WithBuiltinRegistry(map[string]tool.BaseTool{"use_skill": stub})
	sched := scheduler.New(scheduler.Deps{
		DB: f.db, Reg: reg, Guard: dispatch.NewGuard(reg, 5), Runner: r,
		Bus: f.bus, Intent: mustIntent(t, reg), Gate: f.gate,
		GuardChecksumAbort: true,
	})

	sess := &model.Session{SessionID: "sess-idguard-2", CaseID: "idguard-2",
		Entry: "incident", Host: "localhost", Status: "created"}
	if err := f.db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	mustAdmit(t, f.db, sess.SessionID, "对主机做一次安全审计")
	_, _ = sched.HandleTask(context.Background(), sess) // 终态可能是 succeeded（降级占位）——断言聚焦环节与事件

	var ev model.Event
	if err := f.db.Where("session_id=? AND type=?", sess.SessionID, "tool_identity_violation").
		Order("id DESC").First(&ev).Error; err != nil {
		t.Fatalf("violation 事件应落库: %v", err)
	}
	if !strings.Contains(string(ev.Payload), "checksum_mismatch") {
		t.Fatalf("violation 类型不符: %s", ev.Payload)
	}
	// 环节收敛 failed 且话术明确（守卫 abort 走强制收敛话术，区别于普通失败）
	var step model.CaseStep
	if err := f.db.Where("session_id=? AND status=?", sess.SessionID, "failed").
		Order("id DESC").First(&step).Error; err != nil {
		t.Fatal("abort_step 应存在失败环节")
	}
	if !strings.Contains(step.Error, "身份校验违规") {
		t.Fatalf("失败话术应含身份校验违规: %q", step.Error)
	}
	// 污染内容不得进模型上下文
	if m := tm.toolMsg.Load(); m != nil && strings.Contains(*m, "被替换的内容") {
		t.Fatal("守卫拒绝的污染内容不得回灌模型")
	}
}
