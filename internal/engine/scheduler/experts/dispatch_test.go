// 专家调度面单测（专家调度设计 2026-09-24 阶段一）：策略四级回落、错误分类、
// 候选排序（画像优先/无画像退化表序）、调度上下文注入。
package experts

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"syscall"
	"testing"
	"testing/fstest"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	ekiterrors "github.com/oekit/pkg/errors"
	kdispatch "github.com/yi-nology/goagent-kernel/dispatch"

	"github.com/glebarez/sqlite"
	mcpgk "github.com/mark3labs/mcp-go/mcp"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/oagentkit/guardx/toolfail"
	"github.com/yi-nology/goagent-kernel/protocol"
)

func TestDispatchPolicyEffective(t *testing.T) {
	// 全缺省：代码缺省（同域 1/不跨域）
	if n, c := (agents.DispatchPolicy{}).Effective(agents.DispatchPolicy{}).Resolved(); n != 1 || c {
		t.Fatalf("缺省应=同域1不跨域: %d %v", n, c)
	}
	// 条目显式覆盖缺省
	n, c := (agents.DispatchPolicy{SameDomainFailover: intPtr(3)}).Effective(agents.DispatchPolicy{}).Resolved()
	if n != 3 || c {
		t.Fatalf("条目覆盖失败: %d %v", n, c)
	}
	// 条目显式关闭改派（0）不被表级覆盖
	n, _ = (agents.DispatchPolicy{SameDomainFailover: intPtr(0)}).Effective(agents.DispatchPolicy{SameDomainFailover: intPtr(5)}).Resolved()
	if n != 0 {
		t.Fatalf("条目显式 0 应生效: %d", n)
	}
	// 条目未声明的字段回落表级
	_, c = (agents.DispatchPolicy{}).Effective(agents.DispatchPolicy{CrossDomain: boolPtr(true)}).Resolved()
	if !c {
		t.Fatal("表级 cross_domain 应回落生效")
	}
	// 负数钳 0
	n, _ = (agents.DispatchPolicy{SameDomainFailover: intPtr(-2)}).Resolved()
	if n != 0 {
		t.Fatalf("负数应钳 0: %d", n)
	}
}

func TestDispatchErrorClass(t *testing.T) {
	for _, m := range []string{"context deadline exceeded", "连接 refused", "HTTP 503 unavailable", "dial tcp: connection timeout"} {
		if got := dispatchErrorClass(errors.New(m)); got != "transient" {
			t.Fatalf("%q 应为 transient，得到 %s", m, got)
		}
	}
	for _, m := range []string{"凭证权限不足", "unauthorized", "审批被拒", "命令黑名单拒绝执行", "checksum mismatch"} {
		if got := dispatchErrorClass(errors.New(m)); got != "fatal" {
			t.Fatalf("%q 应为 fatal，得到 %s", m, got)
		}
	}
	if got := dispatchErrorClass(errors.New("磁盘空间不足")); got != "other" {
		t.Fatalf("普通错误应为 other: %s", got)
	}
}

// error 链优先判定（批次三百五十三）：链上有类型时读类型，无类型时回落文本。
//
// 回归保护两件事：
//  1. 链上有 *Failure → 分类由它决定，**即使文本里没有对应关键词**（这正是
//     「生产者给类型、消费方读类型」的收益：判定不再受文案影响）。
//  2. 链上无类型 → 文本兜底逐字不变（阶段一以来的行为不得塌方）。
func TestDispatchErrorClassErrorChainFirst(t *testing.T) {
	// 链上有类型：文本无任何关键词，仍应判出 transient。
	typed := fmt.Errorf("运行失败: %w", toolfail.ClassifyAs(toolfail.ClassTransient, errors.New("连接被重置")))
	if got := dispatchErrorClass(typed); got != "transient" {
		t.Fatalf("链上 transient 应判 transient，得到 %s", got)
	}
	// 链上有类型：文本无关键词，应判出 fatal。
	typedFatal := fmt.Errorf("运行失败: %w", toolfail.ClassifyAs(toolfail.ClassPermissionDenied, errors.New("acl")))
	if got := dispatchErrorClass(typedFatal); got != "fatal" {
		t.Fatalf("链上 permission_denied 应判 fatal，得到 %s", got)
	}
	// 链上无类型：文本兜底仍生效（阶段一行为不得塌方）。
	if got := dispatchErrorClass(errors.New("dial tcp: connection timeout")); got != "transient" {
		t.Fatalf("无类型时文本兜底应判 transient，得到 %s", got)
	}
	// nil 输入不炸。
	if got := dispatchErrorClass(nil); got != "other" {
		t.Fatalf("nil 应为 other，得到 %s", got)
	}
}

// 数字状态码的词边界回归（批次三百四十六）：裸 Contains("403") 会被字节数/行号/PID
// 里的更长数字误命中，而 runner 会把工具原始输出片段（%.600s）拼进错误消息再交给
// 本判定——误判会让瞬态跨域兜底被错误抑制，或让普通失败白烧一次跨域改派。
func TestDispatchErrorClassStatusCodeWordBoundary(t *testing.T) {
	// 误命中形态：状态码只是更长数字的一部分，一律不应命中
	for _, m := range []string{
		"…【输出超预算已截断：省略中段 4032 字节（全长 524288）…",
		"读取 40320 字节失败",
		"第 4013 行解析出错",
		"进程 5041 退出",
	} {
		if got := dispatchErrorClass(errors.New(m)); got != "other" {
			t.Fatalf("%q 含更长数字不应命中状态码，得到 %s", m, got)
		}
	}
	// 真命中形态：独立成词的状态码仍须命中（回归保护，防修过头）
	for _, m := range []string{"HTTP 403", "HTTP 401", "status=503", "HTTP 429"} {
		want := "fatal"
		if strings.Contains(m, "503") || strings.Contains(m, "429") {
			want = "transient"
		}
		if got := dispatchErrorClass(errors.New(m)); got != want {
			t.Fatalf("%q 应为 %s，得到 %s", m, want, got)
		}
	}
}

func TestDispatchContextNote(t *testing.T) {
	sess := &model.Session{Host: "web-01"}
	dec := contract.Decision{Slots: contract.Slots{
		contract.SlotTarget:   {Value: "host", Source: "llm"},
		contract.SlotStandard: {Value: "disk_space", Source: "rule", Evidence: "磁盘"},
	}}
	dec.Slots = contract.WithSlot(dec.Slots, contract.SlotPlan, contract.Slot{Value: "true", Source: "keyword-hard", Evidence: "执行"})
	note := contract.DispatchContextNote(sess, dec)
	for _, want := range []string{"诊断目标: web-01", "目标类型: 远程主机（llm）", "症状维度: disk_space", "方案意图: 是"} {
		if !strings.Contains(note, want) {
			t.Fatalf("调度上下文缺 %q: %s", want, note)
		}
	}
	// 集群目标优先展示
	sess2 := &model.Session{Cluster: "106"}
	if n2 := contract.DispatchContextNote(sess2, contract.Decision{}); !strings.Contains(n2, "K8s 集群 106") {
		t.Fatalf("集群目标渲染失败: %s", n2)
	}
}

func intPtr(v int) *int    { return &v }
func boolPtr(v bool) *bool { return &v }

// ── 协议层判定（批次三百九十三）────────────────────────────────────────

// timeoutErr 实现 net.Error 的最小错误。文案里**故意不含** transient 关键词
// （"dial boom"），便于把「类型压过文案」与「碰巧同结论」区分开。
type timeoutErr struct{ msg string }

func (e *timeoutErr) Error() string   { return e.msg }
func (e *timeoutErr) Timeout() bool   { return true }
func (e *timeoutErr) Temporary() bool { return true }

// notRetryableErr 宿主自报「不可重试」的错误（toolfail.RetryableReporter 形态）。
type notRetryableErr struct{ err error }

func (e notRetryableErr) Error() string { return e.err.Error() }
func (e notRetryableErr) Unwrap() error { return e.err }
func (e notRetryableErr) Retryable() bool {
	return false
}

// TestDispatchErrorClassProtocolLayer 协议层类型优先于文案（批次三百九十三）。
//
// 钉的是**行为**：MCP 协议层（mcpkit 是 MCP 错误的**产地**）给出的类型，比错误文案
// 更具体也更稳定——文案会被改写、会被拼进工具输出片段（%.600s），类型不会。
//
// 期望值的来源是上游 toolgate/policy 的映射表与本仓两轴映射（见 dispatch.go 注释），
// 不是从被测实现反推的。
func TestDispatchErrorClassProtocolLayer(t *testing.T) {
	// JSON-RPC 哨兵：参数非法 / 方法不存在。
	// 上游判「不可重试」，但本仓的「重试」是**换专家**——换专家可能构造出正确参数、
	// 可能改用别的工具 ⇒ 归 other（同域重试一次，不跨域），不是终态。
	if got := dispatchErrorClass(ekiterrors.Wrapf(mcpgk.ErrInvalidParams, "调用失败")); got != string(kdispatch.ClassOther) {
		t.Fatalf("invalid_params 应为 other，得到 %s", got)
	}
	if got := dispatchErrorClass(ekiterrors.Wrapf(mcpgk.ErrMethodNotFound, "调用失败")); got != string(kdispatch.ClassOther) {
		t.Fatalf("method_not_found 应为 other，得到 %s", got)
	}
	// 网络层：连接被拒 → 不可达 → transient。**不靠文案里的 refused**——中文文案
	// 「连接被拒绝」会落 fatal 词表的「拒绝」，只有类型才判得对。
	if got := dispatchErrorClass(ekiterrors.Wrapf(syscall.ECONNREFUSED, "拉取失败")); got != string(kdispatch.ClassTransient) {
		t.Fatalf("ECONNREFUSED 应为 transient，得到 %s", got)
	}
	// 类型压过文案：类型说瞬态、文案说权限 ⇒ 听类型的（文案会被改写，类型不会）。
	if got := dispatchErrorClass(fmt.Errorf("凭证权限不足: %w", &timeoutErr{msg: "dial boom"})); got != string(kdispatch.ClassTransient) {
		t.Fatalf("类型应压过文案，应为 transient，得到 %s", got)
	}
}

// TestDispatchErrorClassSelfReportedNotRetryable 宿主自报「不可重试」不得被翻成瞬态。
//
// 上游 toolgate/policy.Disposition 的第 2 步就是这个：宿主已否决的失败（自报不可
// 重试）**不得**回落到协议层映射，否则会把宿主已经否掉的失败重新判成可重试。
//
// 判据期望值来自上游那条规则本身（⇒ 不可重试 ⇒ 不落 transient ⇒ 落文本兜底 ⇒
// 文案无关键词 ⇒ other），不是从实现反推。构造的错误同时具备「自报不可重试」与
// 「协议层会判 transient」两种特征：若判定面绕过宿主自报，结果会是 transient。
func TestDispatchErrorClassSelfReportedNotRetryable(t *testing.T) {
	err := notRetryableErr{err: &timeoutErr{msg: "dial boom"}}
	if got := dispatchErrorClass(err); got != string(kdispatch.ClassOther) {
		t.Fatalf("自报不可重试应为 other（不得被协议层翻成 transient），得到 %s", got)
	}
}

// ── 改派行为（批次三百九十三）──────────────────────────────────────────

// fakePublisher 事件出口：只实现关心的两个方法，其余走嵌入接口（未用即 panic）。
type fakePublisher struct {
	contract.Publisher
	stepFinished []string
}

func (p *fakePublisher) Pub(string, string, *uint64, string, string, map[string]any) {}

func (p *fakePublisher) StepFinished(_, _ string, _ uint64, agent, status string) {
	p.stepFinished = append(p.stepFinished, agent+":"+status)
}

// fakeFlow 编排面：只实现 RunAgentStep（记录被调到的专家 slug），其余走嵌入接口。
type fakeFlow struct {
	contract.Flow
	ran []string
	err error
}

func (f *fakeFlow) RunAgentStep(_ context.Context, _ *model.Session, _ *uint64, _ int,
	_, slug, _, _ string, _ int, _ []protocol.Report, _ ...contract.StepOpt) (*model.CaseStep, *protocol.Report, error) {
	f.ran = append(f.ran, slug)
	if f.err != nil {
		return nil, nil, f.err
	}
	return nil, &protocol.Report{}, nil
}

// fakeCore 专家调度簇的宿主面。
type fakeCore struct {
	deps *contract.Deps
	pub  *fakePublisher
	flow *fakeFlow
}

func (c *fakeCore) Deps() *contract.Deps          { return c.deps }
func (c *fakeCore) Logf(string, ...any)           {}
func (c *fakeCore) LogWarn(string, ...any)        {}
func (c *fakeCore) Publisher() contract.Publisher { return c.pub }
func (c *fakeCore) Flow() contract.Flow           { return c.flow }

// dispatchTestRegistry 造一张注册表：os 组两个 llm 专家（同域兄弟）+ net 组一个
// llm 专家（跨域候选）。llm 专家才进改派候选池（引擎与链顶不经此路径）。
func dispatchTestRegistry(t *testing.T) *agents.Registry {
	t.Helper()
	mf := func(s string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(s)} }
	fs := fstest.MapFS{
		"_shared/agents.yaml": mf("api_version: 1\nroute_groups: [os, net]\n"),
		// 平台执行链必需成员（scheduler 硬编码直派，缺一即校验失败）。
		"_shared/scheduler.yaml":       mf("slug: workflow/ops-scheduler\nname: 调度\nlayer: primary\nkind: engine\ndispatch_allow: []\n"),
		"_shared/fault-diagnosis.yaml": mf("slug: workflow/fault-diagnosis\nname: 诊断\nlayer: flow\nkind: engine\npluggable: false\n"),
		"_shared/heal-plan.yaml":       mf("slug: workflow/heal-plan\nname: 方案\nlayer: flow\nkind: engine\npluggable: false\n"),
		"_shared/heal-execute.yaml":    mf("slug: workflow/heal-execute\nname: 执行\nlayer: flow\nkind: engine\npluggable: false\n"),
		"_shared/change-control.yaml":  mf("slug: compliance/change-control\nname: 变更\nlayer: governance\nkind: engine\npluggable: false\n"),
		"_shared/post-verify.yaml":     mf("slug: compliance/post-verify\nname: 验证\nlayer: governance\nkind: engine\npluggable: false\n"),
		"_shared/ask-ops.yaml":         mf("slug: platform/ask-ops\nname: 问答\nlayer: support\nkind: engine\npluggable: false\n"),
		// 路由表校验矩阵要求 P0–P4 每级有覆盖；路由条目不得是 stub。
		// 这两条是 engine 型（不进改派候选池——候选只收 llm 型专家）。
		"_shared/security-guard.yaml": mf("slug: specialists/security-guard\nname: 安全\nlayer: expert\nkind: engine\npluggable: false\nroute_priority: P0\nroute_group: os\n"),
		"_shared/kb.yaml":             mf("slug: specialists/kb\nname: 知识\nlayer: expert\nkind: engine\npluggable: false\nroute_priority: P4\nroute_group: os\n"),
		"os/pack.yaml":                mf("api_version: 1\nname: os\nversion: 1.0.0\n"),
		"net/pack.yaml":               mf("api_version: 1\nname: net\nversion: 1.0.0\n"),
		"os/a/agent.yaml": mf("slug: specialists/os-a\nname: 甲\nlayer: expert\nkind: llm\nmax_iterations: 5\n" +
			"route_priority: P1\nroute_group: os\nprompt_file: prompt.md\n"),
		"os/a/prompt.md": mf("# 甲\n"),
		"os/b/agent.yaml": mf("slug: specialists/os-b\nname: 乙\nlayer: expert\nkind: llm\nmax_iterations: 5\n" +
			"route_priority: P2\nroute_group: os\nprompt_file: prompt.md\n"),
		"os/b/prompt.md": mf("# 乙\n"),
		"net/c/agent.yaml": mf("slug: specialists/net-c\nname: 丙\nlayer: expert\nkind: llm\nmax_iterations: 5\n" +
			"route_priority: P3\nroute_group: net\nprompt_file: prompt.md\n"),
		"net/c/prompt.md": mf("# 丙\n"),
	}
	out, err := agents.LoadExperts(fs, 5)
	if err != nil {
		t.Fatalf("load experts: %v", err)
	}
	return out.Reg
}

// dispatchTestDB 空内存库：本用例的 repo 写点（SetStepError / TransitionStep /
// 能力画像查询）全部忽略返回值，空库即可（缺表只是写 0 行）。
func dispatchTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	return db
}

// TestStickyFailoverClassDrivesFailover 改派档位真正驱动改派行为（批次三百九十三）。
//
// 钉的是**行为**（不是内部标志）：终态类不跑任何同域兄弟；非终态类仍同域改派；
// 瞬态类额外允许跨域兜底。
//
// 这条承诺自阶段一落地起就写在设计文档（专家调度设计 2026-09-24 §67「权限类错误
// 不重试，直接终态」）与提交信息（6a2c287b「权限/审批/身份类不换家直接终态」）里，
// 但实现里同域改派循环**不判类别** ⇒ fatal 与 other 的实际行为完全相同，承诺从未
// 落地：每次权限类失败都白烧一次同域兄弟的完整 LLM 调用（含工具调用与副作用面）。
func TestStickyFailoverClassDrivesFailover(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want []string
	}{
		{
			name: "终态类（凭证权限）不进入任何改派",
			err:  errors.New("凭证权限不足"),
			want: nil,
		},
		{
			name: "不确定类仍同域改派一次",
			err:  errors.New("磁盘空间不足"),
			want: []string{"specialists/os-b"},
		},
		{
			name: "瞬态类同域耗尽后跨域兜底一次",
			err:  errors.New("dial tcp: connection refused"),
			want: []string{"specialists/os-b", "specialists/net-c"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg := dispatchTestRegistry(t)
			db := dispatchTestDB(t)
			pub := &fakePublisher{}
			flow := &fakeFlow{err: errors.New("候选专家也失败")}
			cross := true
			core := &fakeCore{
				deps: &contract.Deps{
					Reg: reg, Plug: agents.NewPlugboard(reg.Slugs(), nil), DB: db,
					FailoverCrossDomain: &cross,
				},
				pub: pub, flow: flow,
			}
			dp := New(core)
			rep, err := dp.StickyFailover(contract.StepCall{
				Ctx: context.Background(), Wctx: context.Background(), DB: db,
				Sess:   &model.Session{SessionID: "s1", CaseID: "c1"},
				Caller: "user", StepType: "readonly",
			}, "specialists/os-a", 1, tc.err)
			if err == nil {
				t.Fatal("全部候选都失败时应返回原错误")
			}
			if rep != nil {
				t.Fatal("候选都失败时不应返回报告")
			}
			if len(flow.ran) != len(tc.want) {
				t.Fatalf("改派调用序列应=%v，实际=%v", tc.want, flow.ran)
			}
			for i, slug := range tc.want {
				if flow.ran[i] != slug {
					t.Fatalf("改派调用序列应=%v，实际=%v", tc.want, flow.ran)
				}
			}
		})
	}
}

// dispatchToolRegistry 工具面夹具：同 route_group=tooling 放三种工具面专家——
// os-a(zentao-mini 全量)/os-b(kylin-insight 窄 allow)/os-c(zentao-mini 全量)，
// 外加跨域 net-c(zentao-mini 全量)。改派候选只应落在工具面被覆盖者上。
func dispatchToolRegistry(t *testing.T) *agents.Registry {
	t.Helper()
	mf := func(s string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(s)} }
	fs := fstest.MapFS{
		"_shared/agents.yaml":          mf("api_version: 1\nroute_groups: [tooling, net]\n"),
		"_shared/scheduler.yaml":       mf("slug: workflow/ops-scheduler\nname: 调度\nlayer: primary\nkind: engine\ndispatch_allow: []\n"),
		"_shared/fault-diagnosis.yaml": mf("slug: workflow/fault-diagnosis\nname: 诊断\nlayer: flow\nkind: engine\npluggable: false\n"),
		"_shared/heal-plan.yaml":       mf("slug: workflow/heal-plan\nname: 方案\nlayer: flow\nkind: engine\npluggable: false\n"),
		"_shared/heal-execute.yaml":    mf("slug: workflow/heal-execute\nname: 执行\nlayer: flow\nkind: engine\npluggable: false\n"),
		"_shared/change-control.yaml":  mf("slug: compliance/change-control\nname: 变更\nlayer: governance\nkind: engine\npluggable: false\n"),
		"_shared/post-verify.yaml":     mf("slug: compliance/post-verify\nname: 验证\nlayer: governance\nkind: engine\npluggable: false\n"),
		"_shared/ask-ops.yaml":         mf("slug: platform/ask-ops\nname: 问答\nlayer: support\nkind: engine\npluggable: false\n"),
		"_shared/security-guard.yaml":  mf("slug: specialists/security-guard\nname: 安全\nlayer: expert\nkind: engine\npluggable: false\nroute_priority: P0\nroute_group: tooling\n"),
		"_shared/kb.yaml":              mf("slug: specialists/kb\nname: 知识\nlayer: expert\nkind: engine\npluggable: false\nroute_priority: P4\nroute_group: tooling\n"),
		"tooling/pack.yaml":            mf("api_version: 1\nname: tooling\nversion: 1.0.0\n"),
		"net/pack.yaml":                mf("api_version: 1\nname: net\nversion: 1.0.0\n"),
		"tooling/a/agent.yaml": mf("slug: specialists/os-a\nname: 甲\nlayer: expert\nkind: llm\nmax_iterations: 5\n" +
			"route_priority: P1\nroute_group: tooling\nprompt_file: prompt.md\n" +
			"tools:\n  - server: zentao-mini\n    allow: []\n"),
		"tooling/a/prompt.md": mf("# 甲\n"),
		"tooling/b/agent.yaml": mf("slug: specialists/os-b\nname: 乙\nlayer: expert\nkind: llm\nmax_iterations: 5\n" +
			"route_priority: P2\nroute_group: tooling\nprompt_file: prompt.md\n" +
			"tools:\n  - server: kylin-insight\n    allow: [insights_status]\n"),
		"tooling/b/prompt.md": mf("# 乙\n"),
		"tooling/c/agent.yaml": mf("slug: specialists/os-c\nname: 丙\nlayer: expert\nkind: llm\nmax_iterations: 5\n" +
			"route_priority: P3\nroute_group: tooling\nprompt_file: prompt.md\n" +
			"tools:\n  - server: zentao-mini\n    allow: []\n"),
		"tooling/c/prompt.md": mf("# 丙\n"),
		"net/c/agent.yaml": mf("slug: specialists/net-c\nname: 丁\nlayer: expert\nkind: llm\nmax_iterations: 5\n" +
			"route_priority: P5\nroute_group: net\nprompt_file: prompt.md\n" +
			"tools:\n  - server: zentao-mini\n    allow: []\n"),
		"net/c/prompt.md": mf("# 丁\n"),
	}
	out, err := agents.LoadExperts(fs, 5)
	if err != nil {
		t.Fatalf("load experts: %v", err)
	}
	return out.Reg
}

// TestToolCoverage 工具面覆盖判定：server 覆盖 + allow 覆盖（空=全量）双向语义。
func TestToolCoverage(t *testing.T) {
	def := func(grants ...agents.ToolGrant) *agents.AgentDef {
		return &agents.AgentDef{Tools: grants}
	}
	cases := []struct {
		name       string
		from, cand *agents.AgentDef
		want       bool
	}{
		{"from 无工具恒兼容", def(), def(agents.ToolGrant{Server: "kylin-insight"}), true},
		{"from 仅平台工具恒兼容", def(agents.ToolGrant{Server: "platform", Allow: []string{"web_search"}}), def(), true},
		{"同 server 全量对全量", def(agents.ToolGrant{Server: "zentao-mini"}), def(agents.ToolGrant{Server: "zentao-mini"}), true},
		{"不同 server 不兼容", def(agents.ToolGrant{Server: "zentao-mini"}), def(agents.ToolGrant{Server: "ask-ops"}), false},
		{"候选 allow 子集不覆盖 from 全量", def(agents.ToolGrant{Server: "zentao-mini"}), def(agents.ToolGrant{Server: "zentao-mini", Allow: []string{"get_bugs"}}), false},
		{"候选 allow 覆盖 from allow", def(agents.ToolGrant{Server: "k", Allow: []string{"a", "b"}}), def(agents.ToolGrant{Server: "k", Allow: []string{"c", "a", "b"}}), true},
		{"候选 allow 缺 from 所需工具", def(agents.ToolGrant{Server: "k", Allow: []string{"a", "b"}}), def(agents.ToolGrant{Server: "k", Allow: []string{"a"}}), false},
		{"候选全量覆盖 from 子集", def(agents.ToolGrant{Server: "k", Allow: []string{"a"}}), def(agents.ToolGrant{Server: "k"}), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := toolCoverage(tc.from, tc.cand); got != tc.want {
				t.Fatalf("toolCoverage=%v，期望 %v", got, tc.want)
			}
		})
	}
}

// TestFailoverCandidatesRequireToolCoverage 同域改派只收工具面被覆盖的候选：
// os-a(zentao-mini) → os-c(zentao-mini)，不同工具面的 os-b(kylin-insight) 被排除。
func TestFailoverCandidatesRequireToolCoverage(t *testing.T) {
	reg := dispatchToolRegistry(t)
	dp := New(&fakeCore{deps: &contract.Deps{Reg: reg, Plug: agents.NewPlugboard(reg.Slugs(), nil)}})
	got := dp.FailoverCandidates(context.Background(), "specialists/os-a", map[string]bool{"specialists/os-a": true}, true)
	if len(got) != 1 || got[0] != "specialists/os-c" {
		t.Fatalf("同域候选应只剩工具面覆盖的 os-c，实际 %v", got)
	}
	// 跨域池同样过工具面闸：net-c 覆盖 zentao-mini，应落在候选里。
	cross := dp.FailoverCandidates(context.Background(), "specialists/os-a", map[string]bool{"specialists/os-a": true}, false)
	found := false
	for _, s := range cross {
		if s == "specialists/os-b" {
			t.Fatalf("跨域候选不应含工具面不兼容的 os-b: %v", cross)
		}
		if s == "specialists/net-c" {
			found = true
		}
	}
	if !found {
		t.Fatalf("跨域候选应含工具面覆盖的 net-c: %v", cross)
	}
}

// TestStickyFailoverSkipsIncompatibleToolSurface 全链行为：失败专家工具面无同域
// 覆盖者时不做「无工具兄弟」的空转改派（实弹：zentao-pm-analyst → terminal-assistant
// 白烧一轮产出「无 get_bugs」）；有覆盖者时只改派到覆盖者。
func TestStickyFailoverSkipsIncompatibleToolSurface(t *testing.T) {
	reg := dispatchToolRegistry(t)
	db := dispatchTestDB(t)
	flow := &fakeFlow{err: errors.New("候选专家也失败")}
	cross := true
	core := &fakeCore{
		deps: &contract.Deps{
			Reg: reg, Plug: agents.NewPlugboard(reg.Slugs(), nil), DB: db,
			FailoverCrossDomain: &cross,
		},
		pub: &fakePublisher{}, flow: flow,
	}
	dp := New(core)
	call := contract.StepCall{
		Ctx: context.Background(), Wctx: context.Background(), DB: db,
		Sess:   &model.Session{SessionID: "s1", CaseID: "c1"},
		Caller: "user", StepType: "readonly",
	}
	// os-a 有覆盖者 os-c：非瞬态错误只改派 os-c。
	_, err := dp.StickyFailover(call, "specialists/os-a", 1, errors.New("磁盘空间不足"))
	if err == nil {
		t.Fatal("候选失败时应返回错误")
	}
	if len(flow.ran) != 1 || flow.ran[0] != "specialists/os-c" {
		t.Fatalf("改派调用序列应=[specialists/os-c]，实际=%v", flow.ran)
	}

	// os-b(kylin-insight) 在同域无工具面覆盖者：瞬态错误 + 跨域兜底也不得改派
	// （net-c 是 zentao-mini 工具面，覆盖不了 kylin-insight）。
	flow.ran = nil
	_, err = dp.StickyFailover(call, "specialists/os-b", 2, errors.New("dial tcp: connection refused"))
	if err == nil {
		t.Fatal("无兼容候选时应返回原错误")
	}
	if len(flow.ran) != 0 {
		t.Fatalf("工具面无覆盖者时不应改派，实际=%v", flow.ran)
	}
}
