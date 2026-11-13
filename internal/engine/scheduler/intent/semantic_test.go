// 语义路由层测试（批次一百一十八 A 项）：面构建/命中接管/不过线旁路/向量化失败旁路/
// 插拔闸门即时生效 + 置信度门槛可配（D 项）。向量桩按调用形态区分：多文本=面构建（
// one-hot 逐条分配），单文本=分类输入（脚本序列）。
package intent_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/intent"

	"github.com/oagentkit/rag"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

// semStub 向量桩：面构建（len(texts)>1）给第 i 条文本 one-hot(i)（维度=条数，条目间
// 两两正交——胜者由输入向量唯一点名）；分类输入按 inputQueue 依序消费（nil=模拟端点故障）。
// lastInputs 捕获最近一次单文本调用的原文（instruction 前缀断言面，批次二百二十九）。
type semStub struct {
	inputQueue [][]float32
	buildCalls int
	inCalls    int
	lastInputs []string
}

func (s *semStub) Embed(_ context.Context, texts []string) ([][]float32, error) {
	if len(texts) > 1 {
		s.buildCalls++
		out := make([][]float32, len(texts))
		for i := range out {
			v := make([]float32, len(texts))
			v[i] = 1
			out[i] = v
		}
		return out, nil
	}
	s.inCalls++
	s.lastInputs = texts
	if len(s.inputQueue) == 0 {
		return nil, errors.New("stub 队列耗尽")
	}
	v := s.inputQueue[0]
	s.inputQueue = s.inputQueue[1:]
	if v == nil {
		return nil, errors.New("embedding 端点不可达")
	}
	return [][]float32{v}, nil
}

func (s *semStub) Dim() int { return 0 } // 桩维度随构建动态，路由面不消费 Dim

// newSemanticRouter 装配确定性路由器（无 LLM）；stub 非 nil 时装配语义面（真表+向量桩）。
// 注意 stub 判空须在接口转换前——typed-nil 包进 rag.Embedder 后 != nil。
func newSemanticRouter(t *testing.T, stub *semStub, minScore float64) (*intent.IntentRouter, *agents.Registry) {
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
	if stub != nil {
		if err := r.SetSemanticFace(stub, minScore, ""); err != nil {
			t.Fatalf("语义面装配失败: %v", err)
		}
	}
	return r, reg
}

func traceLayers(dec contract.Decision) []string {
	var out []string
	for _, n := range dec.Trace {
		out = append(out, n.Layer)
	}
	return out
}

// TestSemanticOffByDefault 未装配语义面时 Classify 完全无感知：trace 无 semantic 节点，
// 行为与既有决策链逐字节一致（零行为退化门禁）。
func TestSemanticOffByDefault(t *testing.T) {
	r := testRouter(t)
	dec := r.Classify(context.Background(), "负载曲线异常")
	for _, l := range traceLayers(dec) {
		if l == "semantic" {
			t.Fatalf("未装配语义面却出现 semantic 留痕: %+v", dec.Trace)
		}
	}
}

// TestSemanticHitTakesOverBeforeTail 语义过线即接管：胜于词表尾段与 LLM 面（本例输入
// 同时含 ask-ops 词面词「负载」，若语义层未接管词表层会命中）——胜者由输入向量点名的
// 首条目唯一确定。
func TestSemanticHitTakesOverBeforeTail(t *testing.T) {
	r, reg := newSemanticRouter(t, nil, 0.5)
	n := len(reg.Routing().Entries())
	iv := make([]float32, n)
	iv[0] = 1
	stub := &semStub{inputQueue: [][]float32{iv}} // 输入 one-hot 点名构建序首条 → cosine=1.0 唯一胜者
	if err := r.SetSemanticFace(stub, 0.5, ""); err != nil {
		t.Fatal(err)
	}
	dec := r.Classify(context.Background(), "负载高") // 词面词在场也要被语义层抢跑
	if dec.Source != "semantic" {
		t.Fatalf("期望语义层接管，got source=%s target=%s", dec.Source, dec.Target)
	}
	found := false
	for _, n := range dec.Trace {
		if n.Layer == "semantic" && n.Winner {
			found = true
		}
	}
	if !found {
		t.Fatalf("缺 semantic winner 节点: %+v", dec.Trace)
	}
}

// TestSemanticMissFallsThrough 不过线旁路：语义节点留痕（miss），决策落回词表尾段。
func TestSemanticMissFallsThrough(t *testing.T) {
	r, reg := newSemanticRouter(t, nil, 0.5)
	stub := &semStub{inputQueue: [][]float32{make([]float32, len(reg.Routing().Entries()))}} // 零向量与所有条目正交
	if err := r.SetSemanticFace(stub, 0.5, ""); err != nil {
		t.Fatal(err)
	}
	dec := r.Classify(context.Background(), "负载曲线异常")
	if dec.Source == "semantic" {
		t.Fatalf("正交向量不应被语义层接管: %+v", dec)
	}
	found := false
	for _, n := range dec.Trace {
		if n.Layer == "semantic" && !n.Hit {
			found = true
		}
	}
	if !found {
		t.Fatalf("缺 semantic miss 留痕: %+v", dec.Trace)
	}
	if dec.Target == "" {
		t.Fatal("旁路后应落词表尾段产出目标")
	}
}

// TestSemanticErrorBypasses 向量化失败旁路：留痕 error，决策链照常（embedding 端点故障
// 不影响路由可用性）。
func TestSemanticErrorBypasses(t *testing.T) {
	r, reg := newSemanticRouter(t, nil, 0.5)
	if err := r.SetSemanticFace(&semStub{inputQueue: [][]float32{nil}}, 0.5, ""); err != nil {
		t.Fatal(err)
	}
	_ = reg
	dec := r.Classify(context.Background(), "负载曲线异常")
	if dec.Source == "semantic" {
		t.Fatalf("向量化失败不应产出语义决策: %+v", dec)
	}
	found := false
	for _, n := range dec.Trace {
		if n.Layer == "semantic" && strings.Contains(n.Detail, "不可达") {
			found = true
		}
	}
	if !found {
		t.Fatalf("缺语义层错误留痕: %+v", dec.Trace)
	}
	if dec.Target == "" {
		t.Fatal("旁路后应落词表尾段产出目标")
	}
}

// TestSemanticPlugGate 插拔闸门即时生效：语义面构建时不看插拔视图（跨 SwapPlug 存活），
// 被禁条目在命中判定时被过滤——最高分候选被禁应顺位取下一个启用条目，而非漏派或打回。
func TestSemanticPlugGate(t *testing.T) {
	r, reg := newSemanticRouter(t, nil, 0.5)
	n := len(reg.Routing().Entries())
	iv := make([]float32, n)
	iv[0] = 1
	stub := &semStub{inputQueue: [][]float32{iv}}
	if err := r.SetSemanticFace(stub, 0.5, ""); err != nil {
		t.Fatal(err)
	}
	var slugs []string
	for _, e := range reg.Routing().Entries() {
		slugs = append(slugs, e.Slug)
	}
	first := slugs[0]
	// 停用首条目后，同样本只余 plugNote（其余条目正交不过线）→ 旁路落词表。
	r.SetPlug(agents.NewPlugboard(slugs, map[string]bool{first: true}))
	dec := r.Classify(context.Background(), "负载曲线异常")
	if dec.Source == "semantic" {
		t.Fatalf("被禁条目不得经语义层接管: %+v", dec)
	}
	plugNoted := false
	for _, n := range dec.Trace {
		if n.Layer == "plug" && strings.Contains(n.Detail, first) {
			plugNoted = true
		}
	}
	if !plugNoted {
		t.Fatalf("被禁最高分候选缺插拔留痕: %+v", dec.Trace)
	}
}

// TestSemanticFaceBuildFailureCloses 端点故障时面构建失败=层关闭（后续 Classify 不再
// 尝试，旁路路径零开销）。
func TestSemanticFaceBuildFailureCloses(t *testing.T) {
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	reg := out.Reg
	if err != nil {
		t.Fatal(err)
	}
	r, err := intent.NewIntentRouter(nil, reg.Routing())
	if err != nil {
		t.Fatal(err)
	}
	if err := r.SetSemanticFace(failEmbedder{}, 0.5, ""); err == nil {
		t.Fatal("面构建失败应返回错误")
	}
	dec := r.Classify(context.Background(), "负载曲线异常")
	for _, l := range traceLayers(dec) {
		if l == "semantic" {
			t.Fatalf("面已关闭不应有 semantic 留痕: %+v", dec.Trace)
		}
	}
}

type failEmbedder struct{}

func (failEmbedder) Embed(context.Context, []string) ([][]float32, error) {
	return nil, errors.New("端点不可达")
}
func (failEmbedder) Dim() int { return 3 }

// 编译期契约：语义面装配接受 rag.Embedder 形态（生产=rag.NewOpenAIEmbedder）。
var _ rag.Embedder = (*semStub)(nil)

// TestMinConfidenceConfigurable 置信度门槛可配（批次一百一十八 D 项）：非法值拒绝且不
// 改状态；合法值生效于后续面重建（门槛是 agentkit router 构造参数，热更须重建）。
func TestMinConfidenceConfigurable(t *testing.T) {
	r := testRouter(t) // nil chatModel：确定性模式，门槛只存不建面
	if err := r.SetMinConfidence(0); err == nil {
		t.Fatal("0 应被拒绝")
	}
	if err := r.SetMinConfidence(1.0); err == nil {
		t.Fatal("1.0 应被拒绝（开区间）")
	}
	if err := r.SetMinConfidence(0.75); err != nil {
		t.Fatalf("合法门槛不应报错: %v", err)
	}
}

// TestSemanticQueryInstructionPrefix（批次二百二十九）：queryInstr 只拼在判定时输入
// 向量化之前——条目预计算（buildCalls 路径）原文不带前缀；前缀非空时单文本调用收到
// 「指令+原文」。空 instr 维持裸原文（bge 类非指令模型语义零变化）。
func TestSemanticQueryInstructionPrefix(t *testing.T) {
	r, reg := newSemanticRouter(t, nil, 0.5)
	n := len(reg.Routing().Entries())
	iv := make([]float32, n)
	iv[0] = 1
	stub := &semStub{inputQueue: [][]float32{iv}}
	const instr = "Instruct: 运维问题专家路由\nQuery: "
	if err := r.SetSemanticFace(stub, 0.5, instr); err != nil {
		t.Fatal(err)
	}
	buildTexts := n + 1 // 面构建一次批量调用（条目数条）
	if stub.buildCalls != 1 {
		t.Fatalf("面构建应恰一次批量调用，got %d", stub.buildCalls)
	}
	_ = buildTexts
	_ = r.Classify(context.Background(), "负载高")
	if len(stub.lastInputs) != 1 {
		t.Fatalf("判定应恰一次单文本向量化，got %d", len(stub.lastInputs))
	}
	if got := stub.lastInputs[0]; got != instr+"负载高" {
		t.Fatalf("查询侧应带前缀: %q", got)
	}
	// 空前缀=裸原文（现状语义）
	stub2 := &semStub{inputQueue: [][]float32{iv}}
	if err := r.SetSemanticFace(stub2, 0.5, ""); err != nil {
		t.Fatal(err)
	}
	_ = r.Classify(context.Background(), "负载高")
	if len(stub2.lastInputs) != 1 || stub2.lastInputs[0] != "负载高" {
		t.Fatalf("空前缀应保持裸原文: %q", stub2.lastInputs)
	}
}

// TestSemanticYieldsToExplicitDomainKeyword 显式域词一致性（第四处同语义，2026-10-12
// sess-1012-4uv5fmqv 实弹回归钉）：输入显式点名某条目 route_keyword 复合短语时，语义面
// 近邻即便过线且指向**其他**条目也必须让位——落确定性面由显式域词优先层路由到属主。
// 实弹形态：「Kylin Insights查询：…」被 cosine 0.66 劫去 k8s-health 弹十一集群反问墙。
func TestSemanticYieldsToExplicitDomainKeyword(t *testing.T) {
	r, reg := newSemanticRouter(t, nil, 0.5)
	const owner = "specialists/k8s-health" // 「k8s集群诊断」属主（seed 实表）
	entries := reg.Routing().Entries()
	if _, ok := reg.Routing().BySlug(owner); !ok {
		t.Skipf("seed 表无 %s，跳过", owner)
	}
	idx := -1
	for i, e := range entries {
		if e.Slug != owner {
			idx = i
			break
		}
	}
	if idx < 0 {
		t.Fatal("路由表不足两条目，无法构造异属主命中")
	}
	iv := make([]float32, len(entries))
	iv[idx] = 1 // one-hot 点名非属主条目 → cosine=1.0 过线
	if err := r.SetSemanticFace(&semStub{inputQueue: [][]float32{iv}}, 0.5, ""); err != nil {
		t.Fatal(err)
	}
	dec := r.Classify(context.Background(), "k8s集群诊断：看看节点状态")
	if dec.Source == "semantic" {
		t.Fatalf("显式域词在场，语义面不应接管: target=%s reason=%s", dec.Target, dec.Reason)
	}
	if dec.Target != owner {
		t.Fatalf("应让位后由确定性面路由到属主 %s，got %s (source=%s)", owner, dec.Target, dec.Source)
	}
	yielded, semWin := false, false
	for _, n := range dec.Trace {
		if n.Layer != "semantic" {
			continue
		}
		if strings.Contains(n.Detail, "让位") {
			yielded = true
		}
		if n.Winner {
			semWin = true
		}
	}
	if !yielded || semWin {
		t.Fatalf("应有让位留痕且无语义 winner 节点: %+v", dec.Trace)
	}
}

// TestSemanticKeepsTakeoverOnSameOwner 点名条目与语义命中同属主时保持接管：省一次 LLM
// 分类的加速语义零退化（让位只针对劫持，不针对同向命中）。
func TestSemanticKeepsTakeoverOnSameOwner(t *testing.T) {
	r, reg := newSemanticRouter(t, nil, 0.5)
	const owner = "specialists/k8s-health"
	entries := reg.Routing().Entries()
	idx := -1
	for i, e := range entries {
		if e.Slug == owner {
			idx = i
			break
		}
	}
	if idx < 0 {
		t.Skipf("seed 表无 %s，跳过", owner)
	}
	iv := make([]float32, len(entries))
	iv[idx] = 1
	if err := r.SetSemanticFace(&semStub{inputQueue: [][]float32{iv}}, 0.5, ""); err != nil {
		t.Fatal(err)
	}
	dec := r.Classify(context.Background(), "k8s集群诊断：看看节点状态")
	if dec.Source != "semantic" || dec.Target != owner {
		t.Fatalf("同属主应保持语义接管，got source=%s target=%s", dec.Source, dec.Target)
	}
}
