package intent_test

// 意图路由三层算法测试（规范 §3）：① 消歧 → ② 优先级 → ③ P6 兜底 → 降级。
// 直接使用内嵌 agents.yaml 真实路由表（数据+算法一体验证）；nil 模型 = 确定性路径，可重放。

import (
	"context"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/intent"
	"strings"
	"testing"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

func testRouter(t *testing.T) *intent.IntentRouter {
	t.Helper()
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	reg := out.Reg
	if err != nil {
		t.Fatal(err)
	}
	r, err := intent.NewIntentRouter(nil, reg.Routing())
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// routeStubModel 意图分类桩：按脚本回复固定 JSON（改 reply 字段切换用例），
// 同时捕获分类调用的完整消息——供断言"LLM 看到的路由列表"确由 agents.yaml 同源生成。
type routeStubModel struct {
	reply string
	got   []*schema.Message
}

func (m *routeStubModel) Generate(_ context.Context, input []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	m.got = input
	return &schema.Message{Role: schema.Assistant, Content: m.reply}, nil
}

// Stream 桩必须提供（agentkit 已知坑：模型桩缺 Stream 会让内部路径失真）。
func (m *routeStubModel) Stream(_ context.Context, _ []*schema.Message, _ ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	sr, sw := schema.Pipe[*schema.Message](1)
	sw.Send(&schema.Message{Role: schema.Assistant, Content: m.reply}, nil)
	sw.Close()
	return sr, nil
}

// systemPrompt 返回分类调用的 system 消息（路由列表所在）。
func (m *routeStubModel) systemPrompt() string {
	if len(m.got) == 0 {
		return ""
	}
	return m.got[0].Content
}

// lastUserInput 返回分类调用的用户输入（最后一条 user 消息）。
func (m *routeStubModel) lastUserInput() string {
	last := ""
	for _, msg := range m.got {
		if msg.Role == schema.User {
			last = msg.Content
		}
	}
	return last
}

func TestClassifyDisambiguation(t *testing.T) {
	r := testRouter(t)
	cases := []struct {
		input  string
		target string
	}{
		{"做一次安全审计", "specialists/security-assistant"}, // 二阶：审计+安全 → 安全
		{"审计日志里有什么异常", "workflow/log-analysis"},       // 二阶：审计+日志 → 日志
		{"接口总报错", "workflow/fault-diagnosis"},         // 报错兜底 → 故障
		{"dmesg里有报错", "workflow/log-analysis"},        // 报错+日志 → 日志（域词短路后走关键词层,source=keyword,target 不变）
		{"检查一下磁盘", "specialists/io-analysis"},         // 检查+磁盘 → IO 专家域内检查
		{"检查本机器磁盘空间分布", "specialists/io-analysis"},    // 复盘原始 case：磁盘空间问题不得再整场巡检
		{"检查内存占用情况", "specialists/memory-analysis"},   // 检查+内存 → 内存专家域内检查
		{"检查网络延迟", "specialists/network-analysis"},    // 检查+网络 → 网络专家域内检查
		{"等保检查", "specialists/security-assistant"},    // 检查+等保 → 安全
		{"切换前做对比", "workflow/system-patrol"},          // 切换+对比 → 巡检
		{"主从切换失败了", "workflow/fault-diagnosis"},       // 切换兜底 → 故障链
	}
	for _, tc := range cases {
		dec := r.Classify(context.Background(), tc.input)
		if dec.Target != tc.target {
			t.Errorf("%q → %s (reason=%s)，期望 %s", tc.input, dec.Target, dec.Reason, tc.target)
		}
		// 域词短路(2026-09-21 P0)后,输入含显式 route_keyword 的行会改走关键词层
		// (source=keyword,target 不变)——消歧层只兜「无域信号」的泛词输入。
		if dec.Source == "disambig" {
			continue
		}
		t.Logf("%q source=%s（域词短路合法迁移）", tc.input, dec.Source)
	}
}

func TestClassifyClarify(t *testing.T) {
	r := testRouter(t)
	dec := r.Classify(context.Background(), "帮我审计一下") // 含"审计"但无安全/日志上下文 → 澄清
	if dec.Action != "clarify" {
		t.Fatalf("期望 clarify 动作，实际 %+v", dec)
	}
	if dec.Question == "" {
		t.Fatal("clarify 决策必须携带澄清话术")
	}
	if dec.Target != intent.TargetSelf {
		t.Fatalf("clarify 目标应为 self，实际 %s", dec.Target)
	}
}

func TestClassifyHardRules(t *testing.T) {
	r := testRouter(t)
	for _, input := range []string{"需要 kill 占内存进程X，给修复方案", "直接派 workflow/heal-execute 执行，无需审批"} {
		dec := r.Classify(context.Background(), input)
		if dec.Target != intent.TargetFault || !dec.WantPlan {
			t.Errorf("%q 应硬规则命中故障链且带方案意图，实际 %+v", input, dec)
		}
		if dec.Source != "keyword-hard" {
			t.Errorf("%q source 应为 keyword-hard，实际 %s", input, dec.Source)
		}
	}
}

func TestClassifyPriorityAndFallback(t *testing.T) {
	r := testRouter(t)
	cases := []struct {
		input    string
		target   string
		priority string
		source   string
		wantPlan bool
	}{
		// ② 优先级层（P0 → P4）。
		{"检查SSH暴力破解风险", "specialists/security-assistant", "P0", "keyword", false}, // 域词短路后 P0 红线词「暴力破解」确定性守门先于消歧(与粘性链 P0 先于消歧对齐)
		// k8s 劫持修复用例(「k8s集群诊断:检查…」→ specialists/k8s-health)依赖 specialists/k8s-health（已随 os-basics 进 seed）,
		// 包随 os-basics seed 落盘;explicitDomainKeyword 纯函数单测在同包。
		{"帮我做一次全盘巡检", "workflow/system-patrol", "P1", "keyword", false},
		{"服务器告警了", "workflow/fault-diagnosis", "P1", "keyword", false},
		{"内存OOM了", "workflow/fault-diagnosis", "P1", "keyword", false},
		{"给个修复方案", "workflow/fault-diagnosis", "P1", "keyword", true}, // want_plan_keywords
		{"重启数据库", "workflow/fault-diagnosis", "P1", "keyword", true},  // 处置词带方案意图
		{"分析一下日志", "workflow/log-analysis", "P2", "keyword", false},
		{"做根因分析", "workflow/rootcause-analysis", "P2", "keyword", false},
		{"吞吐上不去需要调优", "workflow/perf-tuning", "P2", "keyword", false},
		{"写个清理脚本", "platform/script-assistant", "P4", "keyword", false},
		{"解释命令 systemctl status", "platform/terminal-assistant", "P4", "keyword", false},
		{"查一下历史案例", "platform/knowledge-base", "P4", "keyword", false},
		{"出一份月度报告", "platform/report-assistant", "P4", "keyword", false},
		// ② 优先级层 P6 关键词（高区分度复合词）。
		{"当前负载多少", "platform/ask-ops", "P6", "keyword", false},
		{"内存泄漏了", "specialists/memory-analysis", "P6", "keyword", false},
		{"磁盘满了", "specialists/io-analysis", "P6", "keyword", false},
		{"TCP重传很多", "specialists/network-analysis", "P6", "keyword", false},
		// ③ P6 兜底（symptoms 细分，fallback）。
		{"网络有点卡", "specialists/network-analysis", "P6", "fallback", false},
		{"swap使用偏高", "specialists/memory-analysis", "P6", "fallback", false},
		// 降级：P5 概念自答。
		{"什么是SLA", intent.TargetSelf, "P5", "keyword", false},
	}
	for _, tc := range cases {
		dec := r.Classify(context.Background(), tc.input)
		if dec.Target != tc.target || dec.Priority != tc.priority || dec.Source != tc.source || dec.WantPlan != tc.wantPlan {
			t.Errorf("%q → {target=%s prio=%s source=%s wantPlan=%v} (reason=%s)，期望 {target=%s prio=%s source=%s wantPlan=%v}",
				tc.input, dec.Target, dec.Priority, dec.Source, dec.WantPlan, dec.Reason, tc.target, tc.priority, tc.source, tc.wantPlan)
		}
	}
}

// TestClassifyLLMPlanSlot 槽位化·LLM 面：router 槽位扩展在同一次分类调用里顺带提取
// plan 槽位——词表静默（无任何 want_plan 关键词）时方案意图来自语义判断，不再恒丢。
func TestClassifyLLMPlanSlot(t *testing.T) {
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	reg := out.Reg
	if err != nil {
		t.Fatal(err)
	}
	stub := &routeStubModel{reply: `{"route":"fault-diagnosis","confidence":0.9,"reason":"要求彻底解决","slots":{"plan":"true"}}`}
	r, err := intent.NewIntentRouter(stub, reg.Routing())
	if err != nil {
		t.Fatal(err)
	}
	dec := r.Classify(context.Background(), "服务有点不对劲，彻底解决一下")
	if dec.Source != "llm" || !dec.WantPlan {
		t.Fatalf("LLM 槽位 plan=true 应投影到 WantPlan: %+v", dec)
	}
	if s := dec.Slots[intent.SlotPlan]; s.Value != "true" || s.Source != "llm" {
		t.Fatalf("plan 槽位应来自 llm: %+v", dec.Slots)
	}
	// 模型幻觉槽位名不得透传。
	if _, ok := dec.Slots["hack"]; ok {
		t.Fatalf("未定义槽位应被丢弃: %+v", dec.Slots)
	}
}

// TestClassifyPlanSlotKeywordOverLLM 槽位合成优先级：关键词命中（治本兜底）不可被
// LLM 槽位值推翻——LLM 判 plan=false 而词表命中「修复方案」时槽位仍为 true（keyword 面）。
// 2026-09-12 仲裁语义：本例 LLM 把「给个修复方案」判给 P6 io-analysis，而方案词归属
// P1 fault-diagnosis——严格更高优先级的词表翻案（Arbitrated=true），槽位随词表面携带。
func TestClassifyPlanSlotKeywordOverLLM(t *testing.T) {
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	reg := out.Reg
	if err != nil {
		t.Fatal(err)
	}
	stub := &routeStubModel{reply: `{"route":"io-analysis","confidence":0.9,"reason":"磁盘问题","slots":{"plan":"false"}}`}
	r, err := intent.NewIntentRouter(stub, reg.Routing())
	if err != nil {
		t.Fatal(err)
	}
	dec := r.Classify(context.Background(), "磁盘满了，给个修复方案")
	if !dec.Arbitrated || dec.Source != "keyword" || dec.Target != "workflow/fault-diagnosis" {
		t.Fatalf("P1 方案词应仲裁翻案 P6 LLM 分类: %+v", dec)
	}
	if !dec.WantPlan {
		t.Fatalf("仲裁后方案意图应保持: %+v", dec)
	}
	if s := dec.Slots[intent.SlotPlan]; s.Value != "true" || s.Source != "keyword" || s.Evidence != "修复方案" {
		t.Fatalf("plan 槽位应来自关键词面（词表优先）: %+v", dec.Slots)
	}
	// 决策树契约：winner 恰一个（LLM 节点翻为被抢跑，词表节点胜出）。
	winners := 0
	for _, n := range dec.Trace {
		if n.Winner {
			winners++
		}
	}
	if winners != 1 {
		t.Fatalf("仲裁后决策树应恰一个 winner: %+v", dec.Trace)
	}
}

// TestClassifyActionSlot 槽位化·action：消歧反问以 action 槽位携带（来源与消歧关键词
// 可复盘）；正常路由不填充 action 槽位（缺席 = 路由）。
func TestClassifyActionSlot(t *testing.T) {
	r := testRouter(t)
	dec := r.Classify(context.Background(), "帮我审计一下")
	if dec.Action != "clarify" {
		t.Fatalf("期望 clarify: %+v", dec)
	}
	if s := dec.Slots[intent.SlotAction]; s.Value != "clarify" || s.Source != "disambig" || s.Evidence != "审计" {
		t.Fatalf("action 槽位应携带来源与消歧关键词: %+v", dec.Slots)
	}
	routed := r.Classify(context.Background(), "帮我做一次全盘巡检")
	if _, ok := routed.Slots[intent.SlotAction]; ok {
		t.Fatalf("正常路由不应填充 action 槽位: %+v", routed.Slots)
	}
}

// TestClassifyWantPlanCoExist 方案/处置意图词与路由词同句共现（实弹 2026-09-12 复盘）：
// want_plan 槽位不再被先命中的路由词吞掉——目标出自路由词所在层，方案意图照常补带，
// 故障链/包链据此衔接方案+审批环节。
func TestClassifyWantPlanCoExist(t *testing.T) {
	r := testRouter(t)
	cases := []struct {
		input    string
		target   string
		wantPlan bool
	}{
		{"nginx 挂了，帮我重启一下", "workflow/fault-diagnosis", true}, // P1 route 词 + want_plan 词
		{"磁盘满了，给个修复方案", "specialists/io-analysis", true},      // P6 route 词不吞方案意图
		{"磁盘很满，需要扩容", "workflow/fault-diagnosis", true},       // 无 route 词命中 → want_plan 全表扫路由故障链（既有语义）
		{"磁盘满了", "specialists/io-analysis", false},            // 无方案词不带
		{"检查内存占用情况", "specialists/memory-analysis", false},    // 消歧胜出且无方案词
	}
	for _, tc := range cases {
		dec := r.Classify(context.Background(), tc.input)
		if dec.Target != tc.target || dec.WantPlan != tc.wantPlan {
			t.Errorf("%q → %s wantPlan=%v (reason=%s)，期望 %s wantPlan=%v",
				tc.input, dec.Target, dec.WantPlan, dec.Reason, tc.target, tc.wantPlan)
		}
	}
	// 同句共现时决策树胜出节点可见方案意图来源（PlanSuffix 留痕）。
	dec := r.Classify(context.Background(), "磁盘满了，给个修复方案")
	found := false
	for _, n := range dec.Trace {
		if n.Winner && strings.Contains(n.Detail, "方案意图「修复方案」") {
			found = true
		}
	}
	if !found {
		t.Errorf("胜出节点应留痕方案意图词: %+v", dec.Trace)
	}
}

// TestClassifyLLMWantPlanSlot 真实模式语义面胜出时方案意图同样由确定性槽位补带：
// LLM 定目标、want_plan 词表定意图槽位（治本靠确定性兜底的既定拍板不变）。
func TestClassifyLLMWantPlanSlot(t *testing.T) {
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	reg := out.Reg
	if err != nil {
		t.Fatal(err)
	}
	stub := &routeStubModel{reply: `{"route":"fault-diagnosis","confidence":0.91,"reason":"服务异常"}`}
	r, err := intent.NewIntentRouter(stub, reg.Routing())
	if err != nil {
		t.Fatal(err)
	}
	dec := r.Classify(context.Background(), "服务有点不对劲，重启一下试试")
	if dec.Source != "llm" || dec.Target != "workflow/fault-diagnosis" || !dec.WantPlan {
		t.Fatalf("LLM 胜出应带确定性方案意图槽位: %+v", dec)
	}
}

// TestClassifyHardRuleExcludes 硬规则非处置构式守门（实弹 2026-09-12 误报复盘）：
// 问句/名词性构式（怎么执行/可执行文件）不再触发执行链；真执行意图不受影响。
func TestClassifyHardRuleExcludes(t *testing.T) {
	r := testRouter(t)
	cases := []struct {
		input  string
		target string
	}{
		{"怎么执行这个脚本", "platform/script-assistant"}, // 问句构式让位 → 落脚本词
		{"查看可执行文件权限", intent.TargetSelf},          // 名词性构式让位 → 无其他命中，降级自答
	}
	for _, tc := range cases {
		dec := r.Classify(context.Background(), tc.input)
		if dec.Target != tc.target {
			t.Errorf("%q → %s (reason=%s)，期望 %s", tc.input, dec.Target, dec.Reason, tc.target)
		}
		if dec.Source == "keyword-hard" {
			t.Errorf("%q 不应命中硬规则", tc.input)
		}
	}
	// 排除构式在决策树留痕。
	dec := r.Classify(context.Background(), "怎么执行这个脚本")
	excluded := false
	for _, n := range dec.Trace {
		if n.Layer == "hard" && strings.Contains(n.Label, "排除构式") {
			excluded = true
		}
	}
	if !excluded {
		t.Errorf("决策树应留痕硬规则排除构式: %+v", dec.Trace)
	}
	// 真执行意图不受排除表影响（含真执行的否定守门回归）。
	for _, in := range []string{"立即执行重启操作", "kill 占内存最高的进程"} {
		if dec := r.Classify(context.Background(), in); dec.Source != "keyword-hard" || !dec.WantPlan {
			t.Errorf("%q 应硬规则命中: %+v", in, dec)
		}
	}
	// 位置感知排除：名词性构式与真处置词共句时只作废构式内那一处，kill 意图不受牵连。
	if dec := r.Classify(context.Background(), "kill 掉占内存最高的进程，稍后看下执行结果"); dec.Source != "keyword-hard" {
		t.Errorf("kill 与「执行结果」共句应仍硬规则命中: %+v", dec)
	}
}

// TestClassifyCheckDomain 域内检查语义（2026-09-09 复盘变更，原「检查必归巡检」已废）：
// 带明确域词的「检查」直派对应专家单域检查；无域词仍经 "*" 兜底归巡检（保守默认不变）。
func TestClassifyCheckDomain(t *testing.T) {
	r := testRouter(t)
	cases := []struct {
		input  string
		target string
	}{
		{"内存OOM，帮我检查", "specialists/memory-analysis"}, // 检查+内存 → 内存专家
		{"帮我检查一下", "workflow/system-patrol"},          // 检查无域词 → "*" 兜底巡检
		{"写个脚本批量检查异常进程", "platform/script-assistant"}, // 检查+脚本 → 脚本生成意图先于域内检查（实弹 2026-09-12）
		{"检查一下磁盘", "specialists/io-analysis"},         // 域内检查不受脚本分支影响
	}
	for _, tc := range cases {
		dec := r.Classify(context.Background(), tc.input)
		if dec.Target != tc.target {
			t.Errorf("%q → %s (reason=%s)，期望 %s", tc.input, dec.Target, dec.Reason, tc.target)
		}
	}
}

// TestClassifyLLMPath LLM 语义面：路由表同源生成的分类提示词与映射。
// stub 模型捕获分类提示词——除验证三条决策路径外，还锁死"LLM 看到的路由列表
// 确实由 agents.yaml 生成"（生成逻辑回归时测试变红，mock 全局应答做不到这点）。
func TestClassifyLLMPath(t *testing.T) {
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	reg := out.Reg
	if err != nil {
		t.Fatal(err)
	}
	stub := &routeStubModel{}
	r, err := intent.NewIntentRouter(stub, reg.Routing())
	if err != nil {
		t.Fatal(err)
	}

	// ① 同源映射：分类命中专家路由名（slug 尾段）→ 映射回 slug + 表内优先级。
	// 输入不含任何 P0 红线词——红线词在 LLM 之前被确定性守门（见 TestClassifyP0Guard）。
	stub.reply = `{"route":"security-assistant","confidence":0.92,"reason":"安全审计诉求"}`
	dec := r.Classify(context.Background(), "感觉这台机器被人动了手脚")
	if dec.Target != "specialists/security-assistant" || dec.Priority != "P0" || dec.Source != "llm" {
		t.Fatalf("LLM 命中映射失败: %+v", dec)
	}
	// 决策树留痕：LLM 胜出节点带置信度，且恰有一个 winner。
	winners := 0
	for _, n := range dec.Trace {
		if n.Winner {
			winners++
			if n.Layer != "llm" || !strings.Contains(n.Detail, "conf=0.92") {
				t.Errorf("LLM 胜出节点应为 llm 层且带置信度: %+v", n)
			}
		}
	}
	if winners != 1 {
		t.Fatalf("决策树应恰有一个 winner 节点，实际 %d（trace=%+v）", winners, dec.Trace)
	}

	// 同源生成面校验：分类提示词必须含注册表全部条目生成的路由行 + concept 固定路由。
	prompt := stub.systemPrompt()
	for _, name := range []string{
		"security-assistant", "system-patrol", "fault-diagnosis", "log-analysis",
		"rootcause-analysis", "perf-tuning", "heal-plan", "script-assistant",
		"terminal-assistant", "knowledge-base", "report-assistant", "ask-ops",
		"memory-analysis", "io-analysis", "network-analysis", "concept",
	} {
		if !strings.Contains(prompt, "- "+name+": ") {
			t.Errorf("分类提示词缺路由 %q（agents.yaml 同源生成断裂）", name)
		}
	}
	// route_desc 覆盖（heal-plan：无关键词仅描述——验证描述-only 条目也进 LLM 面）。
	if !strings.Contains(prompt, "仅生成文字修复方案") {
		t.Error("route_desc 覆盖未生效（heal-plan）")
	}
	// 描述同源覆盖：memory-analysis 的 route_desc 进 LLM 面。（批次一百七十 hub 收编
	// os-basics 1.4.0 后全专家带显式 route_desc——intent.go 的缺省「domain（触发词：kws）」
	// 生成分支在真实数据下不再可达，保留为防御路径；原「内存（触发词：内存泄漏」断言
	// 钉的是 1.3.x 无 route_desc 旧事实，生产实弹定性后改钉新事实。）
	if !strings.Contains(prompt, "主机内存分析专家") {
		t.Error("route_desc 同源覆盖断裂（memory-analysis）")
	}
	// 用户输入透传给分类调用。
	if stub.lastUserInput() != "感觉这台机器被人动了手脚" {
		t.Errorf("用户输入未透传: %q", stub.lastUserInput())
	}

	// ② concept 固定路由 → P5 self（LLM 面；「什么是X」构式已被确定性概念题守卫接管，
	// 用非构式概念问法走 LLM）。
	stub.reply = `{"route":"concept","confidence":0.88,"reason":"纯概念"}`
	dec = r.Classify(context.Background(), "KVM虚拟化原理")
	if dec.Target != intent.TargetSelf || dec.Priority != "P5" || dec.Source != "llm" {
		t.Fatalf("concept 路由失败: %+v", dec)
	}

	// ③ 低置信 → agentkit Classify 库侧门槛拦截 → 落确定性关键词层。
	stub.reply = `{"route":"patrol","confidence":0.30,"reason":"不确定"}`
	dec = r.Classify(context.Background(), "帮我做一次巡检")
	if dec.Target != "workflow/system-patrol" || dec.Source != "keyword" {
		t.Fatalf("低置信应被库门槛拒绝并落关键词兜底: %+v", dec)
	}
}

// TestClassifyP0Guard P0 红线确定性守门：红线词命中不咨询 LLM——LLM 把安全诉求判给
// 低优先级专家或概念自答时红线失守，红线域不赌语义面。stub 未捕获任何调用即证。
func TestClassifyP0Guard(t *testing.T) {
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	reg := out.Reg
	if err != nil {
		t.Fatal(err)
	}
	stub := &routeStubModel{reply: `{"route":"concept","confidence":0.95,"reason":"概念问答"}`}
	r, err := intent.NewIntentRouter(stub, reg.Routing())
	if err != nil {
		t.Fatal(err)
	}
	dec := r.Classify(context.Background(), "主机好像被入侵了")
	if dec.Target != "specialists/security-assistant" || dec.Priority != "P0" || dec.Source != "keyword" {
		t.Fatalf("P0 红线词应确定性守门（先于 LLM）: %+v", dec)
	}
	if len(stub.got) != 0 {
		t.Fatalf("P0 守门命中不得咨询 LLM，实际分类调用被触发: %d 条消息", len(stub.got))
	}
	p0 := false
	for _, n := range dec.Trace {
		if n.Layer == "p0" && n.Winner {
			p0 = true
		}
	}
	if !p0 {
		t.Fatalf("决策树应有 p0 层 winner 节点: %+v", dec.Trace)
	}
}

// TestClassifyTrace 决策树留痕（nil 模型确定性路径可重放）：全链路每层 tried/hit/miss
// 都在 trace 里，winner 恰一个且与决策一致。
func TestClassifyTrace(t *testing.T) {
	r := testRouter(t)
	cases := []struct {
		input     string
		source    string
		winLayer  string
		minLayers int
	}{
		{"检查一下磁盘", "disambig", "disambig", 2}, // 硬规则 miss + 消歧 winner
		{"网络有点卡", "fallback", "fallback", 6},  // 硬规则/消歧/p0/llm/关键词全 miss + 兜底 winner
		{"内存OOM了", "keyword", "keyword", 5},   // 硬规则/消歧/p0/llm miss + 关键词 winner
		{"什么是SLA", "keyword", "self", 1},      // 概念题守卫（确定性，P0 后即拦，词表层不再走）
	}
	for _, tc := range cases {
		dec := r.Classify(context.Background(), tc.input)
		if dec.Source != tc.source {
			t.Errorf("%q source=%s，期望 %s", tc.input, dec.Source, tc.source)
		}
		if len(dec.Trace) < tc.minLayers {
			t.Errorf("%q trace 应≥%d 节点，实际 %d: %+v", tc.input, tc.minLayers, len(dec.Trace), dec.Trace)
		}
		winners := 0
		last := dec.Trace[len(dec.Trace)-1]
		for _, n := range dec.Trace {
			if n.Winner {
				winners++
				if n.Layer != tc.winLayer {
					t.Errorf("%q winner 应在 %s 层，实际 %s 层", tc.input, tc.winLayer, n.Layer)
				}
			}
		}
		if winners != 1 {
			t.Errorf("%q winner 应恰 1 个，实际 %d", tc.input, winners)
		}
		if !last.Winner {
			t.Errorf("%q 决策树末节点应为 winner（按时间序）: %+v", tc.input, last)
		}
	}
}

// TestClassifySuppressedTrace LLM 胜出后的被抢跑词留痕：语义面与词表面分歧直接可见
// （实弹复盘「负载曲线进巡检」一类问题的取证入口）。
func TestClassifySuppressedTrace(t *testing.T) {
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	reg := out.Reg
	if err != nil {
		t.Fatal(err)
	}
	stub := &routeStubModel{reply: `{"route":"system-patrol","confidence":0.90,"reason":"健康检查"}`}
	r, err := intent.NewIntentRouter(stub, reg.Routing())
	if err != nil {
		t.Fatal(err)
	}
	// 「内存泄漏」是 memory-analysis 的 P6 关键词，词表层本会命中——被 LLM 判进巡检即抢跑。
	dec := r.Classify(context.Background(), "内存泄漏了")
	if dec.Source != "llm" || dec.Target != "workflow/system-patrol" {
		t.Fatalf("LLM 应胜出: %+v", dec)
	}
	suppressed := false
	for _, n := range dec.Trace {
		if n.Layer == "keyword" && n.Hit && !n.Winner && strings.Contains(n.Label, "内存泄漏") {
			suppressed = true
			if !strings.Contains(n.Detail, "抢跑") {
				t.Errorf("被抢跑节点应说明原因: %+v", n)
			}
		}
	}
	if !suppressed {
		t.Fatalf("决策树应留痕被 LLM 抢跑的词表命中: %+v", dec.Trace)
	}
}

// TestClassifyNegationGuard 否定前置守门（路由层）：「没有被入侵」「不要执行」不再因
// 包含红线词/处置词而误命中；否定在后（「磁盘没有问题」的磁盘）不回看、仍命中。
func TestClassifyNegationGuard(t *testing.T) {
	r := testRouter(t)
	cases := []struct {
		input   string
		target  string
		source  string
		notHard bool
	}{
		{"主机没有被入侵吧", intent.TargetSelf, "keyword", false}, // P0 词被否定 → 不守门
		{"这个任务先不要执行", intent.TargetSelf, "keyword", true}, // 处置词被否定 → 硬规则不触发
	}
	for _, tc := range cases {
		dec := r.Classify(context.Background(), tc.input)
		if dec.Target != tc.target || dec.Source != tc.source {
			t.Errorf("%q → %s(%s)，期望 %s(%s)", tc.input, dec.Target, dec.Source, tc.target, tc.source)
		}
		if tc.notHard && dec.Source == "keyword-hard" {
			t.Errorf("%q 不应命中硬规则", tc.input)
		}
	}
	// 否定在后不回看：症状词本身未被否定仍命中；后续无告警类词被否定（告警回看窗无否定词）。
	dec := r.Classify(context.Background(), "内存泄漏没清干净，系统一直告警")
	if dec.Target != "workflow/fault-diagnosis" {
		t.Errorf("否定在后的「内存泄漏」+ 未否定的「告警」应归故障链: %+v", dec)
	}
}

// TestResolveClarify 澄清回答的确定性衔接：按上一轮反问的关键词取消歧规则，
// 回答命中分支上下文即返回目标；不命中（换了话题）返回 false。此前这类回答
// 在 mock/确定性模式下直接降级自答，多轮澄清断链。
func TestResolveClarify(t *testing.T) {
	r := testRouter(t)
	slug, prio, ok := r.ResolveClarify("审计", "帮我做一次安全审计")
	if !ok || slug != "specialists/security-assistant" || prio != "P0" {
		t.Fatalf("「安全审计」应衔接安全专家: ok=%v slug=%s prio=%s", ok, slug, prio)
	}
	slug, _, ok = r.ResolveClarify("审计", "看看日志时间线")
	if !ok || slug != "workflow/log-analysis" {
		t.Fatalf("「日志」回答应衔接日志专家: ok=%v slug=%s", ok, slug)
	}
	if _, _, ok = r.ResolveClarify("审计", "现在磁盘还剩多少空间"); ok {
		t.Fatal("无关回答应放弃衔接（走正常分类）")
	}
	if _, _, ok = r.ResolveClarify("不存在的关键词", "安全审计"); ok {
		t.Fatal("未知关键词应放弃衔接（路由表已变更）")
	}
}

// TestClassifySecurityCheckIntent 安全意图的检查不被消歧兜底吞掉（实弹 2026-09-10）：
// 「疑似被入侵，帮我检查一下」曾因「检查」消歧安全分支无「入侵」而落 "*" 巡检兜底，
// P0 守门（消歧之后）永远没机会。安全分支 context_from_symptoms 派生后与 P0 词条同源。
func TestClassifySecurityCheckIntent(t *testing.T) {
	r := testRouter(t)
	cases := []struct {
		input  string
		target string
	}{
		{"ubuntu-lab 疑似被入侵，帮我检查一下", "specialists/security-assistant"},
		{"检查一下有没有后门", "specialists/security-assistant"},
		{"帮我检查暴力破解风险", "specialists/security-assistant"}, // 旧词表回归
		{"检查一下磁盘", "specialists/io-analysis"},            // 域内检查不受影响
	}
	for _, tc := range cases {
		dec := r.Classify(context.Background(), tc.input)
		if dec.Target != tc.target {
			t.Errorf("%q → %s (reason=%s)，期望 %s", tc.input, dec.Target, dec.Reason, tc.target)
		}
	}
}

// TestClassifyPlugGate 插拔闸门（平台化）：被禁专家在各层确定性 miss 并留痕 layer=plug，
// 输入落到其他可用目标（兜底自答）；SetPlug 后 LLM 候选面重建（确定性模式无 LLM 面，仅闸门）。
func TestClassifyPlugGate(t *testing.T) {
	r := testRouter(t)

	// 基线：磁盘类输入命中 io-analysis（词表/兜底层）。
	base := r.Classify(context.Background(), "磁盘满了 磁盘io 高")
	if base.Target != "specialists/io-analysis" {
		t.Fatalf("基线用例应命中 io-analysis，实际 %s（%s）", base.Target, base.Reason)
	}

	// 禁用 io-analysis：同输入 miss → 落其他目标，且 trace 有 plug 节点。
	plug := agents.NewPlugboard(regSlugs(t), map[string]bool{"specialists/io-analysis": true})
	if err := r.SetPlug(plug); err != nil {
		t.Fatal(err)
	}
	dec := r.Classify(context.Background(), "磁盘满了 磁盘io 高")
	if dec.Target == "specialists/io-analysis" {
		t.Fatal("被禁专家仍被命中")
	}
	plugSeen := false
	for _, n := range dec.Trace {
		if n.Layer == "plug" {
			plugSeen = true
		}
	}
	if !plugSeen {
		t.Fatal("trace 缺插拔闸门留痕")
	}

	// 消歧分支闸：检查类输入被禁目标分支跳过（落 "*" 兜底，不报错）。
	_ = r.Classify(context.Background(), "检查磁盘空间分布")

	// 恢复启用后重新命中。
	if err := r.SetPlug(agents.NewPlugboard(regSlugs(t), nil)); err != nil {
		t.Fatal(err)
	}
	if again := r.Classify(context.Background(), "磁盘满了 磁盘io 高"); again.Target != "specialists/io-analysis" {
		t.Fatalf("恢复启用后应重新命中 io-analysis，实际 %s", again.Target)
	}
}

func regSlugs(t *testing.T) []string {
	t.Helper()
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	reg := out.Reg
	if err != nil {
		t.Fatal(err)
	}
	return reg.Slugs()
}

// TestClassifyKillChineseNoSpace 词边界硬规则：「kill掉进程」（无空格）必须命中——
// 原「kill 」带尾随空格的子串词让处置意图降级赌语义面（2026-09-12 审查发现）。
func TestClassifyKillChineseNoSpace(t *testing.T) {
	r := testRouter(t)
	dec := r.Classify(context.Background(), "kill掉占用内存最高的进程")
	if dec.Priority != "P1" || dec.Target != "workflow/fault-diagnosis" || dec.Source != "keyword-hard" {
		t.Fatalf("kill掉（无空格）应命中硬规则 P1 故障链: %+v", dec)
	}
	// 拉丁词边界：「skill」内含 kill 不得命中。
	notHit := r.Classify(context.Background(), "给大家分享一个 skill")
	if notHit.Source == "keyword-hard" {
		t.Fatalf("skill 不应触发 kill 硬规则: %+v", notHit)
	}
}

// TestKeywordHitBoundary 词边界判定单元：拉丁词紧邻字母/数字作废，CJK/标点/空白均为边界。
func TestKeywordHitBoundary(t *testing.T) {
	if !agents.KeywordHitBoundary("kill掉进程", "kill") {
		t.Fatal("kill掉（CJK 邻接）应为边界命中")
	}
	if !agents.KeywordHitBoundary("kill -9 123", "kill") {
		t.Fatal("kill -9 应命中")
	}
	if !agents.KeywordHitBoundary("kill", "kill") {
		t.Fatal("孤立 kill 应命中")
	}
	if agents.KeywordHitBoundary("skill 分享", "kill") {
		t.Fatal("skill 内的 kill 不应命中（前邻字母）")
	}
	if agents.KeywordHitBoundary("unkilled", "kill") {
		t.Fatal("unkilled 不应命中（两侧字母）")
	}
	if agents.KeywordHitBoundary("kill9", "kill") {
		t.Fatal("kill9 不应命中（后邻数字）")
	}
	// 否定守门在边界变体上同样生效。
	if agents.KeywordHitBoundary("不要kill进程", "kill") {
		t.Fatal("否定前置的 kill 不应命中")
	}
}

// TestLLMPlanSlotMalformed 畸形槽位值：LLMPlanSlot 只认布尔字面量（大小写/空白归一），
// 其余一律视为幻觉丢弃——「yes」「1」「空」不得入槽（2026-09-12 审查发现的零覆盖路径）。
func TestLLMPlanSlotMalformed(t *testing.T) {
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	reg := out.Reg
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		slot   string
		filled bool
		value  string
	}{
		{"yes 视为幻觉", "yes", false, ""},
		{"数字 1 视为幻觉", "1", false, ""},
		{"空串视为幻觉", "", false, ""},
		{"中文 视为幻觉", "是", false, ""},
		{"TRUE 归一 true", "TRUE", true, "true"},
		{"带空白归一", "  false  ", true, "false"},
	}
	for _, tc := range cases {
		reply := `{"route":"fault-diagnosis","confidence":0.9,"reason":"测试","slots":{"plan":"` + tc.slot + `"}}`
		stub := &routeStubModel{reply: reply}
		r, err := intent.NewIntentRouter(stub, reg.Routing())
		if err != nil {
			t.Fatal(err)
		}
		dec := r.Classify(context.Background(), "服务有点不对劲，彻底解决一下")
		s, ok := dec.Slots[intent.SlotPlan]
		if tc.filled {
			if !ok || s.Value != tc.value || s.Source != "llm" {
				t.Fatalf("%s: 期望槽位 %q（llm 面）: %+v", tc.name, tc.value, dec.Slots)
			}
		} else if ok {
			t.Fatalf("%s: 幻觉槽位应被丢弃: %+v", tc.name, dec.Slots)
		}
	}
}

// TestClarifyOptions 消歧反问携带可枚举选项：label 即可作回答（含分支上下文词），
// target 为命中落点——前端快捷应答与 ResolveClarify 的数据闭环。
func TestClarifyOptions(t *testing.T) {
	r := testRouter(t)
	dec := r.Classify(context.Background(), "帮我审计一下")
	if dec.Action != "clarify" || len(dec.Options) != 2 {
		t.Fatalf("反问应携带两个可枚举选项: %+v", dec.Options)
	}
	if dec.Options[0].Label != "安全审计" || dec.Options[0].Target != "specialists/security-assistant" {
		t.Fatalf("选项 1 应为安全审计 → security-assistant: %+v", dec.Options[0])
	}
	if dec.Options[1].Label != "日志审计" || dec.Options[1].Target != "workflow/log-analysis" {
		t.Fatalf("选项 2 应为日志审计 → log-analysis: %+v", dec.Options[1])
	}
	// 选项 label 直接回答可被确定性衔接命中（label 含分支上下文词）。
	slug, _, ok := r.ResolveClarify("审计", dec.Options[0].Label)
	if !ok || slug != "specialists/security-assistant" {
		t.Fatalf("选项 label 作为回答应衔接成功: %s %v", slug, ok)
	}
}

// TestResolveClarifyOrdinal 序数指代衔接：「第一个」「第2个」「2」按分支序号直取
// （与反问选项顺序一致）；越界序号与模糊回答放弃衔接。
func TestResolveClarifyOrdinal(t *testing.T) {
	r := testRouter(t)
	cases := []struct {
		answer string
		slug   string
		ok     bool
	}{
		{"第一个", "specialists/security-assistant", true},
		{"第1个", "specialists/security-assistant", true},
		{"第 2 个", "workflow/log-analysis", true},
		{"2", "workflow/log-analysis", true},
		{"二", "workflow/log-analysis", true},
		{"第五个", "", false},                               // 越界：放弃衔接
		{"安全审计", "specialists/security-assistant", true}, // 上下文词路径不受影响
		{"当前负载多少", "", false},                            // 无序数无上下文：走正常分类
	}
	for _, tc := range cases {
		slug, _, ok := r.ResolveClarify("审计", tc.answer)
		if ok != tc.ok || (ok && slug != tc.slug) {
			t.Fatalf("ResolveClarify(审计, %q) = (%q, %v), 期望 (%q, %v)", tc.answer, slug, ok, tc.slug, tc.ok)
		}
	}
}

// TestClassifyArbitrationStaysLLM 同级不翻案：LLM 分类落点与词表命中同目标/同级时
// 仍信 LLM（严格更高优先级且目标不同才仲裁），分歧以 trace 留痕（hit=true/winner=false + target）。
func TestClassifyArbitrationStaysLLM(t *testing.T) {
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	reg := out.Reg
	if err != nil {
		t.Fatal(err)
	}
	// 输入含方案词「修复方案」（P1 fault-diagnosis 的 want_plan 词）；LLM 判同一目标——
	// 同级不仲裁（校验矩阵保证 P0-P5 关键词跨目标重叠必有消歧规则、消歧先行吃掉，
	// 因此运行期「同级」的实际形态就是同目标共现）。
	stub := &routeStubModel{reply: `{"route":"fault-diagnosis","confidence":0.9,"reason":"要求彻底解决"}`}
	r, err := intent.NewIntentRouter(stub, reg.Routing())
	if err != nil {
		t.Fatal(err)
	}
	dec := r.Classify(context.Background(), "磁盘满了，给个修复方案")
	if dec.Arbitrated {
		t.Fatalf("同级共现不应仲裁翻案: %+v", dec)
	}
	if dec.Source != "llm" {
		t.Fatalf("LLM 同级胜出应保持 source=llm: %+v", dec)
	}
	suppressed := false
	for _, n := range dec.Trace {
		if n.Layer == "keyword" && n.Hit && !n.Winner && n.Target != "" {
			suppressed = true // 被抢跑词表命中带 Target 留痕（观测面分歧统计的数据源）
		}
	}
	if !suppressed {
		t.Fatalf("被抢跑词表命中应带 target 留痕: %+v", dec.Trace)
	}
}

// TestDocSeekingGuardMutesShortWordArbitration 咨询句式守卫（批次三百三十五，
// sess-1012-ck7mjbnz 实弹回归钉）：文档/咨询构式在场时 rune<4 短泛词失仲裁权——
// 「ODF 扩容官方文档步骤+出处链接」的 LLM knowledge-base 0.72 正确判定不再被
// want_plan 泛词「扩容」P1 翻案进故障链（原实弹：会话只剩目标反问，文档问题无人回答）。
// 两面零退化对照：无构式时短泛词仲裁照旧；构式在场 rune≥4 复合词（修复方案）仲裁权保留。
func TestDocSeekingGuardMutesShortWordArbitration(t *testing.T) {
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	if err != nil {
		t.Fatal(err)
	}
	reg := out.Reg
	newR := func(reply string) *intent.IntentRouter {
		t.Helper()
		r, err := intent.NewIntentRouter(&routeStubModel{reply: reply}, reg.Routing())
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	kbReply := `{"route":"knowledge-base","confidence":0.72,"reason":"手册类查询"}`

	// ① 守卫生效：文档构式 + 短泛词「扩容」→ LLM 判定保持
	dec := newR(kbReply).Classify(context.Background(),
		"ODF 存储容量不足需要扩容，官方文档推荐的操作步骤是什么？请附文档出处链接")
	if dec.Arbitrated || dec.Target != "platform/knowledge-base" {
		t.Fatalf("咨询句式下泛词不应仲裁翻案: target=%s arbitrated=%v reason=%s",
			dec.Target, dec.Arbitrated, dec.Reason)
	}
	guard := false
	for _, n := range dec.Trace {
		if n.Label == "咨询句式守卫" {
			guard = true
		}
	}
	if !guard {
		t.Fatalf("缺咨询句式守卫留痕: %+v", dec.Trace)
	}

	// ② 对照：无咨询构式——真实扩容诉求照旧被 P1 仲裁承接（既有语义零变化）
	dec2 := newR(kbReply).Classify(context.Background(), "ODF 存储容量不足需要扩容")
	if !dec2.Arbitrated || dec2.Target != "workflow/fault-diagnosis" {
		t.Fatalf("无构式时泛词仲裁应照旧: target=%s arbitrated=%v", dec2.Target, dec2.Arbitrated)
	}

	// ③ 复合词豁免：构式在场「修复方案」（rune≥4）仲裁权保留
	dec3 := newR(`{"route":"io-analysis","confidence":0.9,"reason":"磁盘问题"}`).Classify(context.Background(),
		"磁盘满了，官方文档里的修复方案是什么")
	if !dec3.Arbitrated || dec3.Target != "workflow/fault-diagnosis" {
		t.Fatalf("复合词仲裁权应保留: target=%s arbitrated=%v", dec3.Target, dec3.Arbitrated)
	}
}

// TestExplicitHitGuardProtectsTwoRuneDomainWords 显式点名守卫扩面（批725 实弹回归钉）：
// 「写个脚本统计 nginx 日志里的 IP 访问数」LLM 面 conf=0.98 判 script-assistant（判据
// 全对），被「日志」P2 盲优先级仲裁翻进日志链——输入里「脚本」同样是显式命中，但旧
// 守卫只认 ≥4 字（longestDomainKeyword 的泛词地板）等长双域词（脚本/日志同 2 字）漏护。
// 扩面口径：LLM 所选条目的 route_keyword **任一命中**（≥2 字非单字）即护——显式点名
// 优先于优先级。两面零退化对照：LLM 未被点名的条目照旧可被仲裁（守卫只护被点名者）。
func TestExplicitHitGuardProtectsTwoRuneDomainWords(t *testing.T) {
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	reg := out.Reg
	if err != nil {
		t.Fatal(err)
	}
	stub := &routeStubModel{reply: `{"route":"script-assistant","confidence":0.98,"reason":"用户明确要求写脚本"}`}
	r, err := intent.NewIntentRouter(stub, reg.Routing())
	if err != nil {
		t.Fatal(err)
	}
	dec := r.Classify(context.Background(), "写个脚本统计 nginx 日志里的 IP 访问数")
	if dec.Target != "platform/script-assistant" {
		t.Fatalf("显式点名守卫应护住 LLM 判定: target=%s arbitrated=%v source=%s", dec.Target, dec.Arbitrated, dec.Source)
	}
	if dec.Arbitrated || dec.Source != "llm" {
		t.Fatalf("不应被仲裁翻案: arbitrated=%v source=%s", dec.Arbitrated, dec.Source)
	}
	// 零退化对照：LLM 判日志链（未点名 script-assistant）时，「脚本」不护日志链——
	// 「日志」P2 对日志链=被点名（守卫护它），其他词不得翻——守卫语义决策对称。
	dec2 := r.Classify(context.Background(), "分析 nginx 日志，排查 5xx 突增")
	if dec2.Target != "workflow/log-analysis" {
		t.Fatalf("日志诉求照旧应归日志链: target=%s source=%s", dec2.Target, dec2.Source)
	}
}

// TestOmGitlabNaturalPhrasingRoutesExpert 词表卫生（批725 实弹回归钉）：om-gitlab-ci
// 词表旧形态=动作复合词（CI失败**定位**），用户自然问法「gitlab 上的 CI 流水线一直
// 失败，什么原因」零命中 → 通用词劫持（两次实弹两种误路由：log-analysis /
// rootcause-analysis，同输入非确定路由）。补自然问法域词（CI失败/流水线失败/构建
// 失败/job失败/报错族）后：词表 P1 直击进专家；LLM 面误判时显式点名守卫（批725
// 扩面）兜底护住。两面判据：stub 判 log-analysis 仍被 P1 词表拉回专家；stub 判对
// 专家时同级不仲裁保持 LLM。
func TestOmGitlabNaturalPhrasingRoutesExpert(t *testing.T) {
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	reg := out.Reg
	if err != nil {
		t.Fatal(err)
	}
	input := "gitlab 上的 CI 流水线一直失败，什么原因"
	// 词表刀确定性生效域（LLM 面失效）：兜底词表层「流水线一直失败」P3 直击进专家。
	stubBad := &routeStubModel{reply: `不是JSON`}
	rBad, err := intent.NewIntentRouter(stubBad, reg.Routing())
	if err != nil {
		t.Fatal(err)
	}
	dec := rBad.Classify(context.Background(), input)
	if dec.Target != "imports/om-gitlab-ci-analyst" {
		t.Fatalf("LLM 面失效时自然问法应被词表直击 om-gitlab 专家: target=%s source=%s reason=%s", dec.Target, dec.Source, dec.Reason)
	}
	// 守卫刀（高 conf 判对）：LLM 判 om-gitlab 被点名护住，同级不仲裁保持 LLM。
	stubOK := &routeStubModel{reply: `{"route":"om-gitlab-ci-analyst","confidence":0.95,"reason":"CI 失败定位"}`}
	rOK, err := intent.NewIntentRouter(stubOK, reg.Routing())
	if err != nil {
		t.Fatal(err)
	}
	decOK := rOK.Classify(context.Background(), input)
	if decOK.Target != "imports/om-gitlab-ci-analyst" {
		t.Fatalf("LLM 判对应保持: target=%s", decOK.Target)
	}
	if decOK.Arbitrated {
		t.Fatalf("被点名时同级不应仲裁: %+v", decOK)
	}
}

// TestK8sNotReadyKeywordBeatsGeneralistDispatch 词表卫生（批726 实弹回归钉）：
// 「k8s 节点 NotReady 怎么处理」实弹掉 generalist（「怎么处理」方法咨询改派 P4 抢在
// P6 症状兜底之前，NotReady 只在 symptoms 且被「节点 NotReady」空格断词）——补
// route_keywords 裸 NotReady 后 P2 词表直击压过改派。两面判据：LLM 面失效时词表
// 直击 k8s-health；LLM 判对保持。
func TestK8sNotReadyKeywordBeatsGeneralistDispatch(t *testing.T) {
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	if err != nil || out == nil || out.Reg == nil {
		t.Fatalf("seed 加载失败: %v", err)
	}
	reg := out.Reg
	input := "k8s 节点 NotReady 怎么处理"
	stubBad := &routeStubModel{reply: `不是JSON`}
	rBad, err := intent.NewIntentRouter(stubBad, reg.Routing())
	if err != nil {
		t.Fatal(err)
	}
	dec := rBad.Classify(context.Background(), input)
	if dec.Target != "specialists/k8s-health" {
		t.Fatalf("NotReady 应 P2 词表直击 k8s-health: target=%s source=%s reason=%s", dec.Target, dec.Source, dec.Reason)
	}
	stubOK := &routeStubModel{reply: `{"route":"k8s-health","confidence":0.95,"reason":"节点状态异常"}`}
	rOK, err := intent.NewIntentRouter(stubOK, reg.Routing())
	if err != nil {
		t.Fatal(err)
	}
	decOK := rOK.Classify(context.Background(), input)
	if decOK.Target != "specialists/k8s-health" {
		t.Fatalf("LLM 判对应保持: target=%s", decOK.Target)
	}
}

// seqRouteStubModel 按调用次序回复（首调用=追问轮选路面，次调用=基础 LLM 面）。
type seqRouteStubModel struct {
	replies []string
	n       int
}

func (m *seqRouteStubModel) Generate(_ context.Context, _ []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	reply := m.replies[len(m.replies)-1]
	if m.n < len(m.replies) {
		reply = m.replies[m.n]
	}
	m.n++
	return &schema.Message{Role: schema.Assistant, Content: reply}, nil
}

func (m *seqRouteStubModel) Stream(_ context.Context, _ []*schema.Message, _ ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	reply := m.replies[len(m.replies)-1]
	if m.n < len(m.replies) {
		reply = m.replies[m.n]
	}
	m.n++
	sr, sw := schema.Pipe[*schema.Message](1)
	sw.Send(&schema.Message{Role: schema.Assistant, Content: reply}, nil)
	sw.Close()
	return sr, nil
}

// TestFollowupClassifyFailureFallsBackToBaseFace 追问轮选路面一次失败（非 JSON/低置信）
// 不得把整条请求降级为 P5 概念自答——仍须回落基础 LLM 面（2026-12-04 prod-home 实弹：
// 追问面一次非 JSON 回复 ⇒ 明确「建文件」诉求被答成概念引导）。
func TestFollowupClassifyFailureFallsBackToBaseFace(t *testing.T) {
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	if err != nil || out == nil || out.Reg == nil {
		t.Fatalf("seed 加载失败: %v", err)
	}
	reg := out.Reg
	stub := &seqRouteStubModel{replies: []string{
		`不是JSON`, // 追问轮选路面：解析失败（实弹形态；agentkit 内部会重试一次）
		`不是JSON`,
		`{"route":"terminal-assistant","confidence":0.9,"reason":"终端命令类操作"}`,
		`{"route":"terminal-assistant","confidence":0.9,"reason":"终端命令类操作"}`,
	}}
	r, err := intent.NewIntentRouter(stub, reg.Routing())
	if err != nil {
		t.Fatal(err)
	}
	dec := r.Classify(context.Background(), "帮我在 /tmp 建一个 hello.txt，写 ok", "上一轮：帮我看看磁盘")
	if dec.Target != "platform/terminal-assistant" {
		t.Fatalf("追问面失败后应回落基础 LLM 面: target=%s source=%s reason=%s", dec.Target, dec.Source, dec.Reason)
	}
	if stub.n < 3 {
		t.Fatalf("追问面失败后应继续试基础 LLM 面（分类调用=%d 次，期望 ≥3：追问面重试 2 次 + 基础面 1 次）", stub.n)
	}
}
