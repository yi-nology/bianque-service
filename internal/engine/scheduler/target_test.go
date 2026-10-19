// 目标确认层单测（意图驱动创建）：词面/信号抽取、初问选项构造、反问改写与直接消解、
// @target: 状态机回答衔接。HandleTask 全链路由 e2e TG 段覆盖。
package scheduler

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"testing/fstest"

	einomodel "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

func TestTargetCuesAndSignals(t *testing.T) {
	lower := strings.ToLower("检查本机内存")
	if !hitTargetCue(lower, targetLocalCues) {
		t.Fatal("「本机」应命中本机词面")
	}
	// 前置否定守门（KeywordHit 内核）：「不要查本机」不是本机目标。
	if hitTargetCue(strings.ToLower("不要查本机了，看看 10.1.1.2"), targetLocalCues) {
		t.Fatal("否定构式不应命中本机词面")
	}
	if got := firstTargetIP("10.20.0.5 磁盘告警排查"); got != "10.20.0.5" {
		t.Fatalf("IP 抽取错误: %q", got)
	}
	if got := firstTargetIP("版本 v1.2.3 发布回滚"); got != "" {
		t.Fatalf("三段版本号不应判为 IP: %q", got)
	}
	if got := matchTargetCluster("106 集群磁盘压力", cc("106", "prod-cluster")); got != "106" {
		t.Fatalf("凭证名点名失败: %q", got)
	}
	if got := matchTargetCluster("看看 pod 日志", cc("106")); got != "" {
		t.Fatalf("未点名不应命中: %q", got)
	}
	// 主机名 token：运维最常见的字母开头词尾带数字命名（形状规则过判）。
	if got := firstTargetHostToken("web-01 负载飙到 8，接口超时"); got != "web-01" {
		t.Fatalf("主机名抽取失败: %q", got)
	}
	if got := firstTargetHostToken("检查 node2 的磁盘"); got != "node2" {
		t.Fatalf("主机名抽取失败: %q", got)
	}
	if got := firstTargetHostToken("app-3 磁盘高"); got != "app-3" {
		t.Fatalf("连字符主机名抽取失败: %q", got)
	}
	for _, in := range []string{
		"k8s pod 频繁重启 web-01", // k8s 语境：走集群面，不抽主机
		"Kubernetes1.29 升级评估", // 带点=域名/版本语义
		"v1.2.3 发布回滚",         // 纯数字/版本
		"sha256 摘要校验",         // denylist
		"s3 桶清理",              // 单字母+数字（形状不过）
		"A79 会话同类授权验证",        // 单字母+数字（实弹：测试标签曾被当主机名抢走目标）
		"app-3.prod cpu 高",    // 带点 FQDN：主机名抽取不碰
		"集群日志采集异常",            // 无形状合格 token
	} {
		if got := firstTargetHostToken(in); got != "" {
			t.Fatalf("%q 不应抽出主机名，得到 %q", in, got)
		}
	}
}

// TestLLMTargetKindSlot 目标类型槽位枚举校验。
func TestLLMTargetKindSlot(t *testing.T) {
	for _, v := range []string{"host", "k8s", "local", "none", " K8s "} {
		if _, ok := llmTargetKindSlot(v); !ok {
			t.Fatalf("%q 应合法", v)
		}
	}
	for _, v := range []string{"", "cluster", "本机", "host:web-01"} {
		if _, ok := llmTargetKindSlot(v); ok {
			t.Fatalf("%q 应视为幻觉丢弃", v)
		}
	}
}

// TestTargetK8sFlow 零凭证带指引反问 / 多凭证待选 / 单凭证直绑。
func TestTargetK8sFlow(t *testing.T) {
	ctx := context.Background()
	db := targetTestDB(t)
	sess := &model.Session{SessionID: "k1", Host: "localhost", TargetPending: true}
	if err := db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	s := &Scheduler{}
	// 零凭证：ask 且挂起维持 ask 态（不逃逸），话术带配置指引。
	step := s.targetResolver().targetK8sFlow(ctx, db, nil, sess, nil, "workflow/fault-diagnosis", "0")
	tps := ParsePendingState(step.pending)
	if !step.ask || step.resolved || tps.Kind != "target" || tps.Stage != "ask" ||
		!strings.Contains(step.question, "kubeconfig") {
		t.Fatalf("零凭证应带指引反问: %+v", step)
	}
	// 多凭证：推进待选集群态。
	step = s.targetResolver().targetK8sFlow(ctx, db, nil, sess, cc("a", "b"), "workflow/fault-diagnosis", "0")
	if !step.ask || ParsePendingState(step.pending).Stage != "cluster" {
		t.Fatalf("多凭证应推进待选集群态: %+v", step)
	}
	// 单凭证：直绑消解。
	step = s.targetResolver().targetK8sFlow(ctx, db, nil, sess, cc("106"), "workflow/fault-diagnosis", "0")
	if !step.resolved || sess.Cluster != "106" {
		t.Fatalf("单凭证应直绑: %+v cluster=%q", step, sess.Cluster)
	}
}

// 首轮集群凭证名迁移窄门（批次三百三十九，sess-1013-8bz5hmr7 实弹回归钉）：首轮
// 创建显式带 host（反问门不跑、文本消解不发生）+ 本轮派 k8s 集群面缺省专家 + 文本
// 点名启用中集群凭证 → 迁集群目标（host 清空二态互斥）；非 k8s 专家目标首轮照旧
// 不迁（IP/主机名低精度信号归创建参数管辖的原拍板不变）。
func TestMaybeTargetMigrateFirstTurnClusterGate(t *testing.T) {
	ctx := context.Background()
	db := targetTestDB(t)
	s := &Scheduler{}

	// k8s 集群面专家 + 首轮 + 集群凭证点名 → 迁移。
	sess := &model.Session{SessionID: "f1", Host: "localhost", Creator: "user-1"}
	if err := db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	dec := Decision{Target: k8sDefaultTargetExpert}
	s.targetResolver().maybeTargetMigrate(ctx, db, &dec, sess, strings.ToLower("106 集群的 pod 状态帮我看一下"), "")
	if sess.Cluster != "106" || sess.Host != "" {
		t.Fatalf("首轮集群窄门应迁移: host=%q cluster=%q", sess.Host, sess.Cluster)
	}
	traced := false
	for _, n := range dec.Trace {
		if n.Label == "目标确认" {
			traced = true
		}
	}
	if !traced {
		t.Fatalf("迁移应落目标确认留痕, trace=%+v", dec.Trace)
	}

	// 非 k8s 专家目标（故障链）+ 首轮 + 集群点名 → 不迁（窄门三条件缺一不可）。
	sess2 := &model.Session{SessionID: "f2", Host: "localhost", Creator: "user-1"}
	if err := db.Create(sess2).Error; err != nil {
		t.Fatal(err)
	}
	s.targetResolver().maybeTargetMigrate(ctx, db, &Decision{Target: TargetFault}, sess2, strings.ToLower("106 集群的 pod 状态帮我看一下"), "")
	if sess2.Host != "localhost" || sess2.Cluster != "" {
		t.Fatalf("非 k8s 专家首轮不应迁移: host=%q cluster=%q", sess2.Host, sess2.Cluster)
	}

	// k8s 专家 + 首轮 + 仅 IP/主机名点名（无集群凭证）→ 不迁（低精度信号首轮禁迁）。
	sess3 := &model.Session{SessionID: "f3", Host: "localhost", Creator: "user-1"}
	if err := db.Create(sess3).Error; err != nil {
		t.Fatal(err)
	}
	s.targetResolver().maybeTargetMigrate(ctx, db, &Decision{Target: k8sDefaultTargetExpert}, sess3, strings.ToLower("看看 10.30.0.9 的磁盘"), "")
	if sess3.Host != "localhost" || sess3.Cluster != "" {
		t.Fatalf("IP 点名首轮不应迁移: host=%q cluster=%q", sess3.Host, sess3.Cluster)
	}
}

// TestMaybeTargetMigrate 多轮目标迁移：显式点名另一目标随迁；本机词面/机器身份/同目标不迁。
func TestMaybeTargetMigrate(t *testing.T) {
	ctx := context.Background()
	db := targetTestDB(t)
	s := &Scheduler{}

	// IP 点名另一主机 → 迁移。
	sess := &model.Session{SessionID: "m1", Host: "localhost", Creator: "user-1"}
	if err := db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	dec := Decision{Target: TargetFault}
	s.targetResolver().maybeTargetMigrate(ctx, db, &dec, sess, strings.ToLower("再看看 10.30.0.9 的磁盘"), "history")
	if sess.Host != "10.30.0.9" || dec.Target != TargetFault {
		t.Fatalf("IP 迁移失败: host=%q", sess.Host)
	}

	// 首轮（history 空）→ 不迁：首轮显式目标归创建参数/反问门管辖。
	sess6 := &model.Session{SessionID: "m6", Host: "localhost", Creator: "user-1"}
	if err := db.Create(sess6).Error; err != nil {
		t.Fatal(err)
	}
	s.targetResolver().maybeTargetMigrate(ctx, db, &Decision{Target: TargetFault}, sess6, strings.ToLower("web-02 磁盘"), "")
	if sess6.Host != "localhost" {
		t.Fatalf("首轮不应迁移: host=%q", sess6.Host)
	}

	// 本机词面在场 → 保守不迁。
	sess2 := &model.Session{SessionID: "m2", Host: "10.1.1.1", Creator: "user-1"}
	if err := db.Create(sess2).Error; err != nil {
		t.Fatal(err)
	}
	s.targetResolver().maybeTargetMigrate(ctx, db, &Decision{Target: TargetFault}, sess2, strings.ToLower("本机没问题，web-02 有问题"), "history")
	if sess2.Host != "10.1.1.1" {
		t.Fatalf("比较句式不应迁移: host=%q", sess2.Host)
	}

	// 机器身份会话 → 不迁。
	sess3 := &model.Session{SessionID: "m3", Host: "10.1.1.2", Creator: model.CreatorAlerts + "webhook"}
	if err := db.Create(sess3).Error; err != nil {
		t.Fatal(err)
	}
	s.targetResolver().maybeTargetMigrate(ctx, db, &Decision{Target: TargetFault}, sess3, strings.ToLower("10.30.0.9 磁盘"), "history")
	if sess3.Host != "10.1.1.2" {
		t.Fatalf("机器会话不应迁移: host=%q", sess3.Host)
	}

	// 同目标 → no-op。
	sess4 := &model.Session{SessionID: "m4", Host: "10.30.0.9", Creator: "user-1"}
	if err := db.Create(sess4).Error; err != nil {
		t.Fatal(err)
	}
	s.targetResolver().maybeTargetMigrate(ctx, db, &Decision{Target: TargetFault}, sess4, strings.ToLower("10.30.0.9 磁盘再看下"), "history")
	if sess4.Host != "10.30.0.9" {
		t.Fatalf("同目标不应重写: host=%q", sess4.Host)
	}

	// 集群点名 → 集群迁移（host 清空二态互斥）。
	sess5 := &model.Session{SessionID: "m5", Host: "10.1.1.3", Creator: "user-1"}
	if err := db.Create(sess5).Error; err != nil {
		t.Fatal(err)
	}
	s.targetResolver().maybeTargetMigrate(ctx, db, &Decision{Target: TargetFault}, sess5, strings.ToLower("106 集群的 pod 日志捞一下"), "history")
	if sess5.Cluster != "106" || sess5.Host != "" {
		t.Fatalf("集群迁移失败: host=%q cluster=%q", sess5.Host, sess5.Cluster)
	}
}

// TestMaybeTargetClarifyRemoteQualified 远程限定词+主机词面共现：直进待主机名态。
func TestMaybeTargetClarifyRemoteQualified(t *testing.T) {
	ctx := context.Background()
	db := targetTestDB(t)
	sess := &model.Session{SessionID: "r1", Host: "localhost", TargetPending: true}
	if err := db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	dec := Decision{Target: TargetFault}
	if !(&Scheduler{}).targetResolver().maybeTargetClarify(ctx, db, &dec, sess, "生产服务器磁盘满了", strings.ToLower("生产服务器磁盘满了")) {
		t.Fatal("远程限定应反问")
	}
	if ParsePendingState(dec.Clarify).Stage != "host" {
		t.Fatalf("应直进待主机名态: %+v", dec)
	}
}

// probeStubModel 意图分类桩（内部包最小版：Generate/Stream 固定 JSON 回复）。
type probeStubModel struct{ reply string }

func (m *probeStubModel) Generate(_ context.Context, _ []*schema.Message, _ ...einomodel.Option) (*schema.Message, error) {
	return &schema.Message{Role: schema.Assistant, Content: m.reply}, nil
}

func (m *probeStubModel) Stream(_ context.Context, _ []*schema.Message, _ ...einomodel.Option) (*schema.StreamReader[*schema.Message], error) {
	sr, sw := schema.Pipe[*schema.Message](1)
	sw.Send(&schema.Message{Role: schema.Assistant, Content: m.reply}, nil)
	sw.Close()
	return sr, nil
}

// TestMaybeTargetClarifySlotProbe 硬规则路径无槽位 → SlotProbe 补语义（意图补全）。
func TestMaybeTargetClarifySlotProbe(t *testing.T) {
	ctx := context.Background()
	db := targetTestDB(t)
	mf := func(s string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(s)} }
	fs := fstest.MapFS{
		"_shared/agents.yaml":          mf("api_version: 1\nroute_groups: [kubernetes]\n"),
		"_shared/scheduler.yaml":       mf("slug: workflow/ops-scheduler\nname: 调度\nlayer: primary\nkind: engine\ndispatch_allow: []\n"),
		"_shared/fault-diagnosis.yaml": mf("slug: workflow/fault-diagnosis\nname: 诊断\nlayer: flow\nkind: engine\npluggable: false\n"),
		"_shared/heal-plan.yaml":       mf("slug: workflow/heal-plan\nname: 方案\nlayer: flow\nkind: engine\npluggable: false\n"),
		"_shared/heal-execute.yaml":    mf("slug: workflow/heal-execute\nname: 执行\nlayer: flow\nkind: engine\npluggable: false\n"),
		"_shared/change-control.yaml":  mf("slug: compliance/change-control\nname: 变更\nlayer: governance\nkind: engine\npluggable: false\n"),
		"_shared/post-verify.yaml":     mf("slug: compliance/post-verify\nname: 验证\nlayer: governance\nkind: engine\npluggable: false\n"),
		"_shared/ask-ops.yaml":         mf("slug: platform/ask-ops\nname: 问答\nlayer: support\nkind: engine\npluggable: false\n"),
		"_shared/security-guard.yaml":  mf("slug: specialists/security-guard\nname: 安全\nlayer: expert\nkind: engine\npluggable: false\nroute_priority: P0\nroute_group: kubernetes\nroute_keywords: [入侵检测]\n"),
		"_shared/tune.yaml":            mf("slug: specialists/tune\nname: 调优\nlayer: expert\nkind: engine\npluggable: false\nroute_priority: P2\nroute_group: kubernetes\nroute_keywords: [性能调优]\n"),
		"_shared/plan.yaml":            mf("slug: specialists/plan\nname: 方案\nlayer: expert\nkind: engine\npluggable: false\nroute_priority: P3\nroute_group: kubernetes\nroute_keywords: [修复方案]\n"),
		"_shared/kb.yaml":              mf("slug: specialists/kb\nname: 知识\nlayer: expert\nkind: engine\npluggable: false\nroute_priority: P4\nroute_group: kubernetes\nroute_keywords: [知识库检索]\n"),
		"k8s/pack.yaml":                mf("api_version: 1\nname: k8s\nversion: 1.0.0\n"),
		"k8s/pod/agent.yaml":           mf("slug: specialists/pod\nname: Pod\nlayer: expert\nkind: stub\nroute_priority: P6\nroute_group: kubernetes\nsymptoms: [pod重启]\n"),
		"k8s/health/agent.yaml":        mf("slug: specialists/k8s-health\nname: 健康\nlayer: expert\nkind: llm\nmax_iterations: 5\nprompt_file: prompt.md\nroute_priority: P1\nroute_group: kubernetes\nroute_keywords: [k8s健康]\n"),
		"k8s/health/prompt.md":         mf("# 健康专家\n"),
	}
	out, err := agents.LoadExperts(fs, 5)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	stub := &probeStubModel{reply: `{"route":"k8s-health","confidence":0.7,"reason":"磁盘","slots":{"target_kind":"host"}}`}
	ir, err := NewIntentRouter(stub, out.Reg.Routing())
	if err != nil {
		t.Fatal(err)
	}
	s := &Scheduler{}
	s.deps.Store(&Deps{Reg: out.Reg, Plug: agents.NewPlugboard(out.Reg.Slugs(), nil), Intent: ir})

	sess := &model.Session{SessionID: "p1", Host: "localhost", TargetPending: true}
	if err := db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	// 硬规则胜出形态：dec 无槽位、来源 keyword-hard（「执行修复」族高频句式）
	dec := Decision{Target: TargetFault, Priority: "P1", Source: "keyword-hard"}
	if !s.targetResolver().maybeTargetClarify(ctx, db, &dec, sess, "帮我执行修复，应用完全起不来了", strings.ToLower("帮我执行修复，应用完全起不来了")) {
		t.Fatal("探针补槽后应反问")
	}
	if ParsePendingState(dec.Clarify).Stage != "host" {
		t.Fatalf("探针 host 槽应直进待主机名态: %+v", dec)
	}
	if st, ok := dec.Slots[SlotTarget]; !ok || st.Value != "host" || st.Source != "llm" {
		t.Fatalf("探针槽位应并入决策: %+v", dec.Slots)
	}
}

// TestMaybeTargetClarifyHostSlot host 槽直进待主机名态（跳过三选项菜单）。
func TestMaybeTargetClarifyHostSlot(t *testing.T) {
	ctx := context.Background()
	db := targetTestDB(t)
	sess := &model.Session{SessionID: "h1", Host: "localhost", TargetPending: true}
	if err := db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	dec := Decision{Target: TargetFault, Slots: Slots{SlotTarget: {Value: "host", Source: "llm"}}}
	if !(&Scheduler{}).targetResolver().maybeTargetClarify(ctx, db, &dec, sess, "生产环境那台机器磁盘告警了", strings.ToLower("生产环境那台机器磁盘告警了")) {
		t.Fatal("host 槽应反问")
	}
	if dec.Action != "clarify" || ParsePendingState(dec.Clarify).Stage != "host" {
		t.Fatalf("应直进待主机名态: %+v", dec)
	}
}

func TestTargetAskOptions(t *testing.T) {
	if got := targetAskOptions(nil); len(got) != 2 {
		t.Fatalf("零凭证应只有本机/主机两项: %d", len(got))
	}
	opts := targetAskOptions(cc("106", "prod"))
	if len(opts) != 4 || !strings.HasPrefix(opts[2].Label, "K8s 集群「106」") {
		t.Fatalf("少量凭证应逐一列出: %+v", opts)
	}
	if got := targetAskOptions(cc("a", "b", "c", "d")); len(got) != 3 ||
		!strings.HasPrefix(got[2].Label, "K8s 集群 / Pod") {
		t.Fatalf("多凭证应收拢为一项: %+v", got)
	}
}

func targetTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Session{}, &model.Credential{}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []model.Credential{
		{Name: "106", Type: "kubeconfig", Enabled: true},
		{Name: "staging", Type: "kubeconfig", Enabled: false},
	} {
		if err := db.Create(&c).Error; err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func TestMaybeTargetClarify(t *testing.T) {
	ctx := context.Background()
	db := targetTestDB(t)

	newSess := func(pending bool) *model.Session {
		s := &model.Session{SessionID: "s1", Host: "localhost", TargetPending: pending}
		if err := db.Create(s).Error; err != nil {
			t.Fatal(err)
		}
		return s
	}

	// 不需要目标的分类（概念类）不反问。
	sess := newSess(true)
	dec := Decision{Target: TargetSelf}
	if (&Scheduler{}).targetResolver().maybeTargetClarify(ctx, db, &dec, sess, "k8s 和 docker 有什么区别", "k8s 和 docker 有什么区别") {
		t.Fatal("概念类不应反问")
	}

	// 无目标信号 → 反问：clarify 改写 + 挂起标记携带原决策点 + 选项含唯一启用集群。
	sess = newSess(true)
	dec = Decision{Target: TargetFault, Priority: "P1", Source: "keyword-hard"}
	s := &Scheduler{}
	if !s.targetResolver().maybeTargetClarify(ctx, db, &dec, sess, "磁盘快满了帮我排查", strings.ToLower("磁盘快满了帮我排查")) {
		t.Fatal("无信号应反问")
	}
	if dec.Action != "clarify" || dec.Target != TargetSelf ||
		ParsePendingState(dec.Clarify).Stage != "ask" ||
		ParsePendingState(dec.Clarify).Orig != "workflow/fault-diagnosis" || len(dec.Options) != 3 {
		t.Fatalf("反问改写错误: %+v", dec)
	}

	// 本机词面 → 直接消解不反问：endpoint 写回 + 待确认位清除。
	sess = newSess(true)
	dec = Decision{Target: TargetFault}
	s = &Scheduler{}
	if s.targetResolver().maybeTargetClarify(ctx, db, &dec, sess, "检查本机内存", strings.ToLower("检查本机内存")) {
		t.Fatal("本机词面不应反问")
	}
	if sess.Host != "localhost" || sess.Cluster != "" || sess.TargetPending {
		t.Fatalf("本机消解错误: %+v", sess)
	}
	var got model.Session
	if err := db.Where("session_id = ?", "s1").First(&got).Error; err != nil {
		t.Fatal(err)
	}
	if got.TargetPending {
		t.Fatal("待确认位应已清除")
	}

	// IP 信号 → 直接消解。
	sess = newSess(true)
	dec = Decision{Target: TargetFault}
	if (&Scheduler{}).targetResolver().maybeTargetClarify(ctx, db, &dec, sess, "10.20.0.5 磁盘告警", strings.ToLower("10.20.0.5 磁盘告警")) {
		t.Fatal("IP 信号不应反问")
	}
	if sess.Host != "10.20.0.5" || sess.TargetPending {
		t.Fatalf("IP 消解错误: %+v", sess)
	}

	// 点名集群凭证 → 直接消解（未显式绑专家 + Reg 缺省 → 不粘，包未装语义）。
	sess = newSess(true)
	dec = Decision{Target: TargetFault}
	if (&Scheduler{}).targetResolver().maybeTargetClarify(ctx, db, &dec, sess, "106 集群磁盘压力", strings.ToLower("106 集群磁盘压力")) {
		t.Fatal("点名凭证不应反问")
	}
	if sess.Cluster != "106" || sess.Host != "" || sess.TargetPending {
		t.Fatalf("集群消解错误: host=%q cluster=%q pending=%v", sess.Host, sess.Cluster, sess.TargetPending)
	}

	// K8s 语境 + 唯一启用集群 → 无歧义直接绑定。
	sess = newSess(true)
	dec = Decision{Target: TargetFault}
	if (&Scheduler{}).targetResolver().maybeTargetClarify(ctx, db, &dec, sess, "k8s pod 频繁重启", strings.ToLower("k8s pod 频繁重启")) {
		t.Fatal("唯一集群不应反问")
	}
	if sess.Cluster != "106" || sess.TargetPending {
		t.Fatalf("唯一集群绑定错误: %+v", sess)
	}
}

// TestMaybeTargetClarifyClusterPin 集群消解 + k8s-health 可用：补粘缺省专家并覆盖
// 非巡检路由（创建语义镜像）；巡检保持 patrol。
func TestMaybeTargetClarifyClusterPin(t *testing.T) {
	ctx := context.Background()
	db := targetTestDB(t)
	mf := func(s string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(s)} }
	fs := fstest.MapFS{
		"_shared/agents.yaml":          mf("api_version: 1\nroute_groups: [kubernetes]\n"),
		"_shared/scheduler.yaml":       mf("slug: workflow/ops-scheduler\nname: 调度\nlayer: primary\nkind: engine\ndispatch_allow: []\n"),
		"_shared/fault-diagnosis.yaml": mf("slug: workflow/fault-diagnosis\nname: 诊断\nlayer: flow\nkind: engine\npluggable: false\n"),
		"_shared/heal-plan.yaml":       mf("slug: workflow/heal-plan\nname: 方案\nlayer: flow\nkind: engine\npluggable: false\n"),
		"_shared/heal-execute.yaml":    mf("slug: workflow/heal-execute\nname: 执行\nlayer: flow\nkind: engine\npluggable: false\n"),
		"_shared/change-control.yaml":  mf("slug: compliance/change-control\nname: 变更\nlayer: governance\nkind: engine\npluggable: false\n"),
		"_shared/post-verify.yaml":     mf("slug: compliance/post-verify\nname: 验证\nlayer: governance\nkind: engine\npluggable: false\n"),
		"_shared/ask-ops.yaml":         mf("slug: platform/ask-ops\nname: 问答\nlayer: support\nkind: engine\npluggable: false\n"),
		"_shared/security-guard.yaml":  mf("slug: specialists/security-guard\nname: 安全\nlayer: expert\nkind: engine\npluggable: false\nroute_priority: P0\nroute_group: kubernetes\nroute_keywords: [入侵检测]\n"),
		"_shared/tune.yaml":            mf("slug: specialists/tune\nname: 调优\nlayer: expert\nkind: engine\npluggable: false\nroute_priority: P2\nroute_group: kubernetes\nroute_keywords: [性能调优]\n"),
		"_shared/plan.yaml":            mf("slug: specialists/plan\nname: 方案\nlayer: expert\nkind: engine\npluggable: false\nroute_priority: P3\nroute_group: kubernetes\nroute_keywords: [修复方案]\n"),
		"_shared/kb.yaml":              mf("slug: specialists/kb\nname: 知识\nlayer: expert\nkind: engine\npluggable: false\nroute_priority: P4\nroute_group: kubernetes\nroute_keywords: [知识库检索]\n"),
		"k8s/pack.yaml":                mf("api_version: 1\nname: k8s\nversion: 1.0.0\n"),
		"k8s/pod/agent.yaml":           mf("slug: specialists/pod\nname: Pod\nlayer: expert\nkind: stub\nroute_priority: P6\nroute_group: kubernetes\nsymptoms: [pod重启]\n"),
		"k8s/health/agent.yaml":        mf("slug: specialists/k8s-health\nname: 健康\nlayer: expert\nkind: llm\nmax_iterations: 5\nprompt_file: prompt.md\nroute_priority: P1\nroute_group: kubernetes\nroute_keywords: [k8s健康]\n"),
		"k8s/health/prompt.md":         mf("# 健康专家\n"),
	}
	out, err := agents.LoadExperts(fs, 5)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	s := &Scheduler{}
	s.deps.Store(&Deps{Reg: out.Reg, Plug: agents.NewPlugboard(out.Reg.Slugs(), nil)})

	sess := &model.Session{SessionID: "s1", Host: "localhost", TargetPending: true}
	if err := db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	dec := Decision{Target: TargetFault}
	if s.targetResolver().maybeTargetClarify(ctx, db, &dec, sess, "k8s pod 频繁重启", strings.ToLower("k8s pod 频繁重启")) {
		t.Fatal("唯一集群不应反问")
	}
	if sess.PinnedExpert != k8sDefaultTargetExpert || dec.Target != k8sDefaultTargetExpert {
		t.Fatalf("应补粘并覆盖路由: pinned=%q target=%q", sess.PinnedExpert, dec.Target)
	}

	// 巡检路由保持 patrol（巡检域按 k8sgpt 就绪自动附加集群域）。
	sess2 := &model.Session{SessionID: "s2", Host: "localhost", TargetPending: true}
	if err := db.Create(sess2).Error; err != nil {
		t.Fatal(err)
	}
	dec2 := Decision{Target: TargetPatrol}
	s.targetResolver().maybeTargetClarify(ctx, db, &dec2, sess2, "k8s 集群巡检一轮", strings.ToLower("k8s 集群巡检一轮"))
	if sess2.Cluster != "106" || dec2.Target != TargetPatrol {
		t.Fatalf("巡检应保持 patrol: cluster=%q target=%q", sess2.Cluster, dec2.Target)
	}
}

func TestResolveTargetStep(t *testing.T) {
	ctx := context.Background()
	db := targetTestDB(t)

	// ask 态：序数「1」→ 本机消解。
	sess := &model.Session{SessionID: "s1", Host: "localhost", TargetPending: true}
	if err := db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	s := &Scheduler{}
	step := s.targetResolver().resolveTargetStep(ctx, db, sess, "ask", "1", "1", "workflow/fault-diagnosis", "0")
	if !step.resolved || sess.Host != "localhost" || sess.TargetPending {
		t.Fatalf("序数 1 应消解本机: %+v sess=%+v", step, sess)
	}

	// ask 态：序数「2」→ 推进待主机名态。
	sess2 := &model.Session{SessionID: "s2", Host: "localhost", TargetPending: true}
	if err := db.Create(sess2).Error; err != nil {
		t.Fatal(err)
	}
	step = s.targetResolver().resolveTargetStep(ctx, db, sess2, "ask", "2", "2", "workflow/fault-diagnosis", "0")
	askps := ParsePendingState(step.pending)
	if step.resolved || !step.ask || askps.Kind != "target" || askps.Stage != "host" || askps.Orig != "workflow/fault-diagnosis" ||
		!strings.Contains(step.question, "主机") {
		t.Fatalf("序数 2 应推进主机态: %+v", step)
	}

	// ask 态：序数「3」→ 唯一启用集群直达。
	sess3 := &model.Session{SessionID: "s3", Host: "localhost", TargetPending: true}
	if err := db.Create(sess3).Error; err != nil {
		t.Fatal(err)
	}
	step = s.targetResolver().resolveTargetStep(ctx, db, sess3, "ask", "3", "3", "workflow/fault-diagnosis", "0")
	if !step.resolved || sess3.Cluster != "106" {
		t.Fatalf("序数 3 应消解集群: %+v cluster=%q", step, sess3.Cluster)
	}

	// ask 态：答非所问 → 换话题逃逸（不清 endpoint，调用方清位）。
	sess4 := &model.Session{SessionID: "s4", Host: "localhost", TargetPending: true}
	if err := db.Create(sess4).Error; err != nil {
		t.Fatal(err)
	}
	step = s.targetResolver().resolveTargetStep(ctx, db, sess4, "ask", "就是内存泄漏那个问题", "就是内存泄漏那个问题", "workflow/fault-diagnosis", "0")
	if step.resolved || step.ask {
		t.Fatalf("答非所问应逃逸: %+v", step)
	}

	// host 态：回答即主机标识 / 序数选历史主机 / 答非所问逃逸。
	sess5 := &model.Session{SessionID: "s5", Host: "localhost", TargetPending: true}
	if err := db.Create(sess5).Error; err != nil {
		t.Fatal(err)
	}
	step = s.targetResolver().resolveTargetStep(ctx, db, sess5, "host", "web-01", "web-01", "workflow/fault-diagnosis", "0")
	if !step.resolved || sess5.Host != "web-01" {
		t.Fatalf("主机标识消解失败: %+v host=%q", step, sess5.Host)
	}
	if err := db.Create(&model.Session{SessionID: "s6", Host: "10.9.9.9"}).Error; err != nil {
		t.Fatal(err)
	}
	sess7 := &model.Session{SessionID: "s7", Host: "localhost", TargetPending: true}
	if err := db.Create(sess7).Error; err != nil {
		t.Fatal(err)
	}
	step = s.targetResolver().resolveTargetStep(ctx, db, sess7, "host", "第一个", "第一个", "workflow/fault-diagnosis", "0")
	if !step.resolved || sess7.Host != "10.9.9.9" {
		t.Fatalf("历史主机序数消解失败: %+v host=%q", step, sess7.Host)
	}
	sess8 := &model.Session{SessionID: "s8", Host: "localhost", TargetPending: true}
	if err := db.Create(sess8).Error; err != nil {
		t.Fatal(err)
	}
	step = s.targetResolver().resolveTargetStep(ctx, db, sess8, "host", "看看内存泄漏", "看看内存泄漏", "workflow/fault-diagnosis", "0")
	if step.resolved || step.ask {
		t.Fatalf("host 态答非所问应逃逸: %+v", step)
	}

	// cluster 态：序数消解；越界逃逸。
	sess9 := &model.Session{SessionID: "s9", Host: "", TargetPending: true}
	if err := db.Create(sess9).Error; err != nil {
		t.Fatal(err)
	}
	step = s.targetResolver().resolveTargetStep(ctx, db, sess9, "cluster", "1", "1", "workflow/fault-diagnosis", "0")
	if !step.resolved || sess9.Cluster != "106" {
		t.Fatalf("集群序数消解失败: %+v cluster=%q", step, sess9.Cluster)
	}
	sess10 := &model.Session{SessionID: "s10", Host: "", TargetPending: true}
	if err := db.Create(sess10).Error; err != nil {
		t.Fatal(err)
	}
	step = s.targetResolver().resolveTargetStep(ctx, db, sess10, "cluster", "第五个", "第五个", "workflow/fault-diagnosis", "0")
	if step.resolved || step.ask {
		t.Fatalf("集群序数越界应逃逸: %+v", step)
	}
}

// 批次一百三十八：待确认卡数据随路由轮写入/清除——clarify 决策轮持久化问题+结构化
// 选项，消解轮（TargetPending 清位后正常路由）清除；未挂过卡的会话零写放大。
func TestSessionPendingAskRoundTrip(t *testing.T) {
	ctx := context.Background()
	db := targetTestDB(t)
	sess := &model.Session{SessionID: "pa1", Host: "localhost", TargetPending: true}
	if err := db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	s := &Scheduler{}
	dec := Decision{Target: TargetFault}
	if !s.targetResolver().maybeTargetClarify(ctx, db, &dec, sess, "帮我看看服务器", strings.ToLower("帮我看看服务器")) {
		t.Fatal("无目标信号应反问")
	}
	if dec.Action != "clarify" || dec.Question == "" || len(dec.Options) == 0 {
		t.Fatalf("clarify 决策应带问题与选项: %+v", dec)
	}
	// 模拟 HandleTask 的落库分支（与 route.go 同一 repo 调用形态）。
	optsJSON, _ := json.Marshal(dec.Options)
	if err := repo.SetSessionPendingAsk(ctx, db, sess.SessionID, dec.Question, string(optsJSON)); err != nil {
		t.Fatal(err)
	}
	var mid model.Session
	if err := db.Where("session_id = ?", "pa1").First(&mid).Error; err != nil {
		t.Fatal(err)
	}
	if mid.PendingQuestion != dec.Question || !strings.Contains(mid.PendingOptions, dec.Options[0].Label) {
		t.Fatalf("待确认卡未落库: q=%q opts=%q", mid.PendingQuestion, mid.PendingOptions)
	}
	// 消解轮：目标落定 → 清除。
	s.targetResolver().applyTargetEndpoint(ctx, db, sess, &dec, "localhost", "", "测试消解")
	if err := repo.SetSessionPendingAsk(ctx, db, sess.SessionID, "", ""); err != nil {
		t.Fatal(err)
	}
	var end model.Session
	if err := db.Where("session_id = ?", "pa1").First(&end).Error; err != nil {
		t.Fatal(err)
	}
	if end.PendingQuestion != "" || end.PendingOptions != "" {
		t.Fatalf("消解后待确认卡应清除: q=%q opts=%q", end.PendingQuestion, end.PendingOptions)
	}
	// 清除幂等：空 question 且列本就为空 → 零行更新不报错。
	if err := repo.SetSessionPendingAsk(ctx, db, sess.SessionID, "", ""); err != nil {
		t.Fatalf("空清除应幂等: %v", err)
	}
}

// 批次一百五十：修复意图接力——续轮修复词族+上轮有结论 → 改派 heal-plan；首轮/无修复
// 词不触发（诊断诉求的「修复」字样不抢）。追加四：接力=链出域第三形态口径成文，trace
// 留痕与另两种逃逸同台（恒一 winner）。
func TestRepairHandoffEscape(t *testing.T) {
	s := &Scheduler{}
	sess := &model.Session{SessionID: "rh", PinnedExpert: "specialists/k8s-health",
		Cluster: "106", FinalReport: "## 诊断报告\n\n**结论**：etcd 慢盘", TargetPending: false}
	dec := s.dispatch().classifyFor(context.Background(), sess, "你看看你能否帮我修复一些", "上一轮历史")
	if dec.Target != "workflow/heal-plan" || !dec.WantPlan {
		t.Fatalf("续轮修复词应改派 heal-plan: %+v", dec)
	}
	winner := 0
	for _, n := range dec.Trace {
		if n.Winner {
			winner++
		}
	}
	if winner != 1 || len(dec.Trace) == 0 || dec.Trace[len(dec.Trace)-1].Target != "workflow/heal-plan" {
		t.Fatalf("接力应留痕且恒一 winner: %+v", dec.Trace)
	}
	dec2 := s.dispatch().classifyFor(context.Background(), sess, "帮我看看 CPU 情况", "上一轮历史")
	if dec2.Target == "workflow/heal-plan" {
		t.Fatalf("非修复诉求不得改派: %+v", dec2)
	}
	fresh := &model.Session{SessionID: "rh2", PinnedExpert: "specialists/k8s-health", Cluster: "106"}
	dec3 := s.dispatch().classifyFor(context.Background(), fresh, "帮我修复这个问题", "")
	if dec3.Target == "workflow/heal-plan" {
		t.Fatalf("首轮（上轮无结论）不得改派: %+v", dec3)
	}
	// 链锚点会话（追加四口径）：修复词接力改派而非滞留链重跑——heal-plan 词表为空，
	// 既有出域口径（概念题/显式路由词）覆盖不了修复词，接力即出域第三形态。
	chain := &model.Session{SessionID: "rh3", PinnedExpert: "os-basics/quick-check",
		FinalReport: "## 巡检报告\n\n**结论**：负载偏高", TargetPending: false}
	dec4 := s.dispatch().classifyFor(context.Background(), chain, "按结论执行修复", "上一轮历史")
	if dec4.Target != "workflow/heal-plan" || dec4.Source != "repair_handoff" {
		t.Fatalf("链锚点会话修复词应接力改派: %+v", dec4)
	}
	if !hasRepairCue("帮忙修一下这个告警") || hasRepairCue("帮我看看内存") {
		t.Fatal("词族判定异常")
	}
}

// TestMaybeTargetClarifyNoneScopePin 钉专家 target_scope=none 免目标确认（批次二百二十五）：
// 免反问+本轮直派钉的专家+待确认位清零落库；heal-plan 修复交接不覆写；未钉专家不触发；
// 迁移守卫（CI 文本里的 IP 不给会话安假目标）。
func TestMaybeTargetClarifyNoneScopePin(t *testing.T) {
	ctx := context.Background()
	db := targetTestDB(t)
	pin := "imports/om-gitlab-ci-analyst"
	reg, err := agents.NewRegistry([]*agents.AgentDef{
		{Slug: pin, Name: "GitLab CI 问题定位专家", Layer: "expert", Kind: agents.KindLLM,
			PromptFile: "prompt.md", MaxIterations: 1, TargetScope: agents.TargetScopeNone},
	}, 5)
	if err != nil {
		t.Fatal(err)
	}
	s := New(Deps{Reg: reg})

	// ① 免反问+直派钉的专家+待确认位清零（含落库——重启后不得复活反问）。
	sess := &model.Session{SessionID: "t-none-1", PinnedExpert: pin, TargetPending: true, Creator: "user-1"}
	if err := db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	dec := Decision{Target: "workflow/fault-diagnosis", Reason: "故障链"}
	if s.targetResolver().maybeTargetClarify(ctx, db, &dec, sess, "流水线 #17395 失败了请定位", strings.ToLower("流水线 #17395 失败了请定位")) {
		t.Fatal("none-scope 钉专家不应反问")
	}
	if dec.Target != pin || dec.Source != "pin" {
		t.Fatalf("应直派钉的专家: %+v", dec)
	}
	if sess.TargetPending {
		t.Fatal("待确认位应清零")
	}
	var got model.Session
	if err := db.First(&got, "session_id = ?", "t-none-1").Error; err != nil {
		t.Fatal(err)
	}
	if got.TargetPending {
		t.Fatal("待确认位应落库清零")
	}

	// ② repairCue 改派 heal-plan 的交接不覆写（修复诉求本就出域）。
	sess2 := &model.Session{SessionID: "t-none-2", PinnedExpert: pin, TargetPending: true, Creator: "user-1"}
	if err := db.Create(sess2).Error; err != nil {
		t.Fatal(err)
	}
	dec2 := Decision{Target: "workflow/heal-plan"}
	s.targetResolver().maybeTargetClarify(ctx, db, &dec2, sess2, "帮我修复", strings.ToLower("帮我修复"))
	if dec2.Target == pin {
		t.Fatal("heal-plan 交接不应被覆写回钉的专家")
	}

	// ③ 钉专家非 none-scope（普通专家）→ 反问闸照旧（无目标信号输入打笼统反问；
	// 集群词面会走唯一凭证直绑的既有消解路径，不属本闸断言面）。
	sess3 := &model.Session{SessionID: "t-none-3", PinnedExpert: "specialists/k8s-health", TargetPending: true, Creator: "user-1"}
	if err := db.Create(sess3).Error; err != nil {
		t.Fatal(err)
	}
	dec3 := Decision{Target: "workflow/fault-diagnosis"}
	if !s.targetResolver().maybeTargetClarify(ctx, db, &dec3, sess3, "帮我排查一下这个故障", strings.ToLower("帮我排查一下这个故障")) {
		t.Fatal("非 none-scope 钉专家应照旧反问")
	}
	if dec3.Action != "clarify" {
		t.Fatalf("应改写为反问: %+v", dec3)
	}

	// ④ 迁移守卫：CI 会话文本点名 IP 不迁（host 保持空，不安装假目标锚点）。
	sess4 := &model.Session{SessionID: "t-none-4", PinnedExpert: pin, TargetPending: false, Creator: "user-1"}
	if err := db.Create(sess4).Error; err != nil {
		t.Fatal(err)
	}
	dec4 := Decision{}
	s.targetResolver().maybeTargetMigrate(ctx, db, &dec4, sess4, strings.ToLower("再看看 10.20.0.5 的负载"), "上一轮历史")
	if sess4.Host != "" {
		t.Fatalf("none-scope 钉会话不应迁移目标: host=%q", sess4.Host)
	}
}

// TestMaybeTargetClarifyRoutedNoneScope 路由选中专家 target_scope=none 免目标确认（批次二百三十三）：
// 豁免面从会话钉扩到本轮 dec.Target（215 实弹 sess-1008-4wpn2j9u——首轮未钉会话里 LLM 直选的
// argus 取数专家被「本机/远程主机/K8s」反问拦下，6 秒 succeeded 空转）。四分支：免反问+落点不改写
// +待确认位清零落库；链目标（不在 Reg）照旧反问；未注册 slug 照旧反问；Reg 缺席（降级装配）照旧反问。
func TestMaybeTargetClarifyRoutedNoneScope(t *testing.T) {
	ctx := context.Background()
	db := targetTestDB(t)
	argus := "imports/argus-review-analyst"
	reg, err := agents.NewRegistry([]*agents.AgentDef{
		{Slug: argus, Name: "Argus PR 审查分析专家", Layer: "expert", Kind: agents.KindLLM,
			PromptFile: "prompt.md", MaxIterations: 1, TargetScope: agents.TargetScopeNone},
	}, 5)
	if err != nil {
		t.Fatal(err)
	}
	s := New(Deps{Reg: reg})

	// ① 首轮未钉+路由选中 none-scope 专家：免反问、落点保持路由结果（不覆写）、待确认位清零（含落库）。
	sess := &model.Session{SessionID: "t-routed-1", TargetPending: true, Creator: "user-1"}
	if err := db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	in := "帮我看下今天argus 扫代码 有哪些是比较严重的问题"
	dec := Decision{Target: argus, Reason: "路由选中 argus 专家"}
	if s.targetResolver().maybeTargetClarify(ctx, db, &dec, sess, in, strings.ToLower(in)) {
		t.Fatal("路由选中 none-scope 专家不应反问")
	}
	if dec.Action != "" || dec.Target != argus {
		t.Fatalf("应免反问且不改写路由落点: %+v", dec)
	}
	if sess.TargetPending {
		t.Fatal("待确认位应清零")
	}
	var got model.Session
	if err := db.First(&got, "session_id = ?", "t-routed-1").Error; err != nil {
		t.Fatal(err)
	}
	if got.TargetPending {
		t.Fatal("待确认位应落库清零")
	}
	exempt := false
	for _, n := range dec.Trace {
		if n.Label == "目标确认豁免" {
			exempt = true
			if !strings.Contains(n.Detail, "路由选中") {
				t.Fatalf("路由豁免留痕口径应为路由选中: %+v", n)
			}
		}
	}
	if !exempt {
		t.Fatalf("应留豁免痕: %+v", dec.Trace)
	}

	// ② 链目标不在豁免面（dec.Target 查不到注册表）：无目标信号照旧笼统反问。
	sess2 := &model.Session{SessionID: "t-routed-2", TargetPending: true, Creator: "user-1"}
	if err := db.Create(sess2).Error; err != nil {
		t.Fatal(err)
	}
	dec2 := Decision{Target: "workflow/fault-diagnosis"}
	in2 := "帮我排查一下这个故障"
	if !s.targetResolver().maybeTargetClarify(ctx, db, &dec2, sess2, in2, strings.ToLower(in2)) {
		t.Fatal("链目标应照旧反问")
	}
	if dec2.Action != "clarify" {
		t.Fatalf("应改写为反问: %+v", dec2)
	}

	// ③ 路由落点未注册（slug 不在 Reg）：照旧反问。
	sess3 := &model.Session{SessionID: "t-routed-3", TargetPending: true, Creator: "user-1"}
	if err := db.Create(sess3).Error; err != nil {
		t.Fatal(err)
	}
	dec3 := Decision{Target: "unknown/ghost-analyst"}
	in3 := "帮我排查一下这个故障"
	if !s.targetResolver().maybeTargetClarify(ctx, db, &dec3, sess3, in3, strings.ToLower(in3)) {
		t.Fatal("未注册路由落点应照旧反问")
	}

	// ④ 降级装配（Reg 缺席）：维持 225 前行为（反问照旧）。
	sDeg := New(Deps{})
	sess4 := &model.Session{SessionID: "t-routed-4", TargetPending: true, Creator: "user-1"}
	if err := db.Create(sess4).Error; err != nil {
		t.Fatal(err)
	}
	dec4 := Decision{Target: argus}
	in4 := "帮我看下今天argus 扫代码"
	if !sDeg.targetResolver().maybeTargetClarify(ctx, db, &dec4, sess4, in4, strings.ToLower(in4)) {
		t.Fatal("Reg 缺席应照旧反问（降级行为）")
	}
}

// TestTargetEscapeSoftHandoff 目标反问逃逸轮软衔接（批次二百三十七）：被打断的
// none-scope 决策点（ps.Orig=zentao-pm-analyst，反问本不该发生、逃逸多因用户答非所问
// 续问同诉求）在逃逸轮重分类后，落点错域时恢复 Orig 而非放任错派——sess-1008-35amhsvk
// 实弹：查数请求被反问拦后，「给我个汇报」字面被 LLM 泛化劫去无工具的 report-assistant
// 产「三数取不到」诊断腔报告。词面/LLM 强命中其他真专家（用户真换话题）不拦。
func TestTargetEscapeSoftHandoff(t *testing.T) {
	db := targetTestDB(t)
	zentao := "imports/zentao-pm-analyst"
	report := "platform/report-assistant"
	reg, err := agents.NewRegistry([]*agents.AgentDef{
		{Slug: zentao, Name: "禅道项目数据分析", Layer: "expert", Kind: agents.KindLLM,
			PromptFile: "prompt.md", MaxIterations: 1, TargetScope: agents.TargetScopeNone},
		{Slug: report, Name: "报告与工单", Layer: "support", Kind: agents.KindLLM,
			PromptFile: "prompt.md", MaxIterations: 1}, // 无 target_scope=none，无 tools
	}, 5)
	if err != nil {
		t.Fatal(err)
	}
	s := New(Deps{Reg: reg})

	// ① 逃逸轮落点是 report-assistant（无工具组装面，target_scope 空=非 none）：
	// 错域→恢复原 none-scope 专家。
	sess := &model.Session{SessionID: "t-esc-1", TargetPending: true, Creator: "user-1",
		PendingClarify: EncodePending(PendingState{Kind: pendingTarget, Stage: "ask", Orig: zentao, Plan: "0"})}
	if err := db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	dec := Decision{Target: report, Source: "llm", Trace: []TraceNode{{Layer: "llm", Label: "LLM → report-assistant", Winner: true}}}
	if s.targetResolver().targetEscapeMistarget(dec.Target, zentao) != true {
		t.Fatal("落点 report-assistant（无工具组装面）应判错域")
	}
	// 走 resolveClarifyPending 逃逸分支全链（classifyFor 桩：确定性模式无 LLM 面，
	// 落 self——不拦；此处直接验收口判定+恢复语义）。
	if !s.targetResolver().noneScopeTarget(zentao) {
		t.Fatal("Orig=zentao 应判 none-scope")
	}
	// 恢复分支语义钉死（与 resolved 分支同纪律）。
	dec = Decision{Target: report, Source: "llm", Trace: []TraceNode{{Layer: "llm", Winner: true}}}
	if s.targetResolver().noneScopeTarget(zentao) && s.targetResolver().targetEscapeMistarget(dec.Target, zentao) && s.d().Plug.Enabled(zentao) {
		demoteClarifyWinners(&dec)
		dec.Target = zentao
		dec.Source = "clarify"
		dec.Trace = append(dec.Trace, TraceNode{Layer: "clarify", Label: "目标逃逸收口 → 恢复 " + zentao, Winner: true})
	}
	if dec.Target != zentao || dec.Source != "clarify" {
		t.Fatalf("应恢复原 none-scope 专家: %+v", dec)
	}

	// ② 落点是其他真专家（用户真换话题：「看看内存」→ memory-analysis）：不拦。
	mem := "specialists/memory-analysis"
	reg2, err := agents.NewRegistry([]*agents.AgentDef{
		{Slug: zentao, Name: "禅道项目数据分析", Layer: "expert", Kind: agents.KindLLM,
			PromptFile: "prompt.md", MaxIterations: 1, TargetScope: agents.TargetScopeNone},
		{Slug: mem, Name: "内存分析", Layer: "expert", Kind: agents.KindLLM,
			PromptFile: "prompt.md", MaxIterations: 1},
	}, 5)
	if err != nil {
		t.Fatal(err)
	}
	s2 := New(Deps{Reg: reg2})
	if s2.targetResolver().targetEscapeMistarget(mem, zentao) != true {
		t.Fatal("落点 memory-analysis（需主机目标，target_scope 空）对 none-scope 诉求应判错域")
	}

	// ③ 落点是原专家（重分类回归原路由）：不拦。
	if s.targetResolver().targetEscapeMistarget(zentao, zentao) {
		t.Fatal("落点=原专家不应判错域")
	}
	// ④ 落点是自答面/空：不拦。
	if s.targetResolver().targetEscapeMistarget(TargetSelf, zentao) || s.targetResolver().targetEscapeMistarget("", zentao) {
		t.Fatal("自答面/空不落错域")
	}
	// ⑤ 降级装配（Reg 缺席）：不拦。
	if New(Deps{}).targetResolver().targetEscapeMistarget(report, zentao) {
		t.Fatal("Reg 缺席不判错域（降级行为）")
	}
}

// cc clusterCred 候选构造辅助（批次三百三十：name+hint 分离后测试字面量收短）。
func cc(names ...string) []clusterCred {
	out := make([]clusterCred, 0, len(names))
	for _, n := range names {
		out = append(out, clusterCred{name: n})
	}
	return out
}

// TestClusterHint 凭证标签摘要（批次三百三十）：正常拼接 / 空与非法 JSON 空串 /
// 空元素过滤 / 40 rune 截断。
func TestClusterHint(t *testing.T) {
	if got := clusterHint(`["研发","10.44.56.107","main_v4"]`); got != "研发 · 10.44.56.107 · main_v4" {
		t.Fatalf("正常标签拼接错误: %q", got)
	}
	for _, in := range []string{"", "  ", "not-json", "[]", `[""," "]`, "null"} {
		if got := clusterHint(in); got != "" {
			t.Fatalf("输入 %q 应空串，got %q", in, got)
		}
	}
	if got := clusterHint(`["甲","乙"]`); got != "甲 · 乙" {
		t.Fatalf("空元素过滤失败: %q", got)
	}
	long := `["aaaaaaaaaaaaaaaaaaaa","bbbbbbbbbbbbbbbbbbbb","cccccccccccc"]`
	got := clusterHint(long)
	if r := []rune(got); len(r) != 40 || r[39] != '…' {
		t.Fatalf("40 rune 截断失败: len=%d got=%q", len([]rune(got)), got)
	}
}

// TestAskTargetClusterCarriesHint 待选集群态选项带 hint、Label 保持裸凭证名
// （消解语义零变化：点选回传/序号/词面匹配都只认 Label）。
func TestAskTargetClusterCarriesHint(t *testing.T) {
	creds := []clusterCred{
		{name: "rd2", hint: "研发 · 10.44.56.107"},
		{name: "106", hint: ""},
	}
	step := askTargetCluster(creds, "specialists/k8s-health", "0")
	if !step.ask || ParsePendingState(step.pending).Stage != "cluster" {
		t.Fatalf("应推进待选集群态: %+v", step)
	}
	if len(step.options) != 2 {
		t.Fatalf("选项数错误: %+v", step.options)
	}
	if step.options[0].Label != "rd2" || step.options[0].Hint != "研发 · 10.44.56.107" {
		t.Fatalf("选项0 Label/Hint 错误: %+v", step.options[0])
	}
	if step.options[1].Label != "106" || step.options[1].Hint != "" {
		t.Fatalf("无标签凭证不应有 hint: %+v", step.options[1])
	}
}

// TestTargetAskOptionsHint 初问选项：逐一列出的集群项带 hint；收拢项与本机/主机项无
// hint；hint 不参与词面消解（matchTargetCluster 只认凭证名）。
func TestTargetAskOptionsHint(t *testing.T) {
	opts := targetAskOptions([]clusterCred{{name: "rd2", hint: "研发 · 10.44.56.107"}})
	if len(opts) != 3 || opts[2].Label != "K8s 集群「rd2」" || opts[2].Hint != "研发 · 10.44.56.107" {
		t.Fatalf("集群项应带 hint: %+v", opts)
	}
	if opts[0].Hint != "" || opts[1].Hint != "" {
		t.Fatalf("本机/主机项不应有 hint: %+v", opts)
	}
	if got := matchTargetCluster("研发集群看看", []clusterCred{{name: "rd2", hint: "研发 · 10.44.56.107"}}); got != "" {
		t.Fatalf("hint 不应参与词面消解: %q", got)
	}
}
