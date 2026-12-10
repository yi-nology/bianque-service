// Package llm 组装 LLM 模型链：缺省快链 + 强模型前缀链（Phase① §2 决策 6）。
// 选链语义对齐 agentkit llm.StageRouter（精确/最长前缀/缺省链）；因 agentrun 直用
// eino BaseChatModel（无 ctx stage 注入），这里按 agent slug 显式选链，接口形态保持一致。
//
// 热换装：路由器整体状态收在 atomic.Pointer[routerState] 里——设置页保存 LLM 配置后
// 重建新路由器经 Replace 原子换入，进行中的调用继续用旧链跑完，新调用即刻走新链
// （spec 2026-09-20-console-settings-page）。
package llm

import (
	"context"
	"os"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"

	einomodel "github.com/cloudwego/eino/components/model"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
	agentkitllm "github.com/oagentkit/llm"
	agentkitwrap "github.com/oagentkit/llm/wrap"
)

// MockEnv 开关：置 "1" 时全链走 mock 桩（测试/演示，不花钱）。
const MockEnv = "BQ_LLM_MOCK"

// CredProfilePrefix 会话选模值的自带端点凭证形态（批次二百五十七，
// spec dialog-zcode-alignment §6「端点/凭证归属」挂账清偿）：model_profile 存
// "cred:<凭证实例名>"——执行期按凭证解析端点+Key+模型现场装链（缓存+变更失效），
// 不混进平台档案快照（BYO 端点不是平台配置面，可见性/热换装/悬空语义各自独立）。
const CredProfilePrefix = "cred:"

// OnModelFailover 模型 failover 观测钩子（main 装配到 metrics；nil=静默）。
// 装饰器本体已沉淀 agentkit/llm.NewFailoverModel（v0.9.4）；钩子留在 bianque 包级，
// main 启动时序（先建路由后注册）经闭包运行时读取保持无关。
var OnModelFailover func(from, to, reason string)

// routerState 路由器不可变快照：换装以整快照原子替换，读侧免锁且单次选链口径一致。
type routerState struct {
	def         einomodel.BaseChatModel
	defName     string
	strong      map[string]einomodel.BaseChatModel // 前缀 → 强模型链（深度思考档）
	strongNames map[string]string                  // 前缀 → 模型名（ModelName 归因/定价用）
	deep        einomodel.BaseChatModel            // 深度档本体（未配=nil）；会话级 thinking=on 的直取链
	deepName    string
	judge       einomodel.BaseChatModel // 合议裁决链（workflow/verdict-judge 专用；nil=回落缺省链）
	judgeName   string
	judgeSlug   string
	mock        bool
	// profiles 全档案链（批次二百五十二 会话级选模）：档案名→完整装饰链（governor/
	// breaker/failover/retry 同构装配）。此前档案→链映射在 roleSpecs 挑完三个角色后
	// 即丢，用户选模无「按档案名取链」入口——本 map 补位，Resolve/HasProfile 同源。
	profiles     map[string]einomodel.BaseChatModel
	profileNames map[string]string // 档案名→实际模型名（llm_usage 归因与 For 同链）
	// 窗口影子表（批三百零二，压力计按模型分档）：与 name 表同构——RoleSpec.ContextTokens
	// 装配期本被丢弃（agentkit 只消费不回读），此处留影子供 WindowFor 查询；
	// 0=该档未设窗口元数据（调用侧回落 conf 平台值）。
	defWindow      int
	deepWindow     int
	judgeWindow    int
	strongWindows  map[string]int // 前缀 → 窗口
	profileWindows map[string]int // 档案名 → 窗口
}

// NamedProfile 用户可选档案档位（批次二百五十二）：Name=档案名（会话存的键），
// Spec=该档案端点/模型/密钥全量。不可用档（缺 key/model）由装配侧跳过——会话选
// 了悬空/停用档案时 Resolve 回落既有角色路由（用户侧 model_fallback 事件显形）。
type NamedProfile struct {
	Name string
	Spec RoleSpec
}

// JudgeSlug 结论合议裁决 agent 的唯一 slug（多模型角色分配中「裁决链」的路由键）。
const JudgeSlug = "workflow/verdict-judge"

// RoleSpec 单角色模型档位：端点 + Key + 模型（fallback 同端点备档）。多模型配置中
// 每个角色（fast 切片 / deep 深度思考 / judge 裁决）独立一份。
type RoleSpec struct {
	BaseURL         string
	APIKey          string
	Model           string
	FallbackModel   string
	ContextTokens   int
	MaxOutputTokens int
	Timeout         time.Duration
}

// usable 角色档位是否具备真实调用前提。
func (r RoleSpec) usable() bool { return r.Model != "" && r.APIKey != "" }

// ModelRouter 按 agent slug 选链：精确命中 → 最长前缀 → 缺省链。
type ModelRouter struct {
	state atomic.Pointer[routerState]
}

// BuildModelRouter 以显式的 LLM 配置 + API Key 装配（run.go 启动传「文件配置+DB 覆盖合并」
// 与解析后的 key；设置页保存后重建亦走此入口）。mock 条件：BQ_LLM_MOCK=1，或 key/模型名空。
func BuildModelRouter(ctx context.Context, llmConf conf.LLMConfig, apiKey string) (*ModelRouter, error) {
	return BuildRoleModelRouter(ctx, llmConf,
		RoleSpec{BaseURL: llmConf.BaseURL, APIKey: apiKey, Model: llmConf.Model,
			FallbackModel: llmConf.FallbackModel, ContextTokens: llmConf.ContextTokens,
			MaxOutputTokens: llmConf.MaxOutputTokens, Timeout: time.Duration(llmConf.Timeout)},
		RoleSpec{BaseURL: llmConf.BaseURL, APIKey: apiKey, Model: llmConf.StrongModel,
			FallbackModel: llmConf.FallbackModel, ContextTokens: llmConf.ContextTokens,
			MaxOutputTokens: llmConf.MaxOutputTokens, Timeout: time.Duration(llmConf.Timeout)},
		RoleSpec{}, nil)
}

// BuildRoleModelRouter 多模型角色装配（settings 页多模型配置）：fast=缺省快链（切片：
// 意图分诊/日常问答/聚合）；deep=深度思考链（StrongPrefixes 前缀的 agent，未配=不分档）；
// judge=合议裁决链（workflow/verdict-judge 专用，未配=回落缺省链）。熔断/failover 全局
// 参数取 base（文件基座）。全局 mock 条件不变：BQ_LLM_MOCK=1 或 fast 档 key/model 缺失；
// deep/judge 档缺 key/model 时可预期降级回落 fast 链。
func BuildRoleModelRouter(ctx context.Context, base conf.LLMConfig, fast, deep, judge RoleSpec, named []NamedProfile) (*ModelRouter, error) {
	if os.Getenv(MockEnv) == "1" || !fast.usable() {
		// defName 给稳定标识（定价表/事件展示用；RunInfo.Type 拿到的是 "MockChatModel" 组件类型）
		return atomicRouterState(&routerState{def: NewMockChatModel(), defName: "mock-model", judgeSlug: JudgeSlug, mock: true}), nil
	}

	gate := NewKeyedGate(base.CallConcurrency)       // 0=不限（直通）；按模型名限在飞（批次四十四）
	rpm := newRPMStore(base.RPMLimit, base.RPMBurst) // nil=不限直通（批739c：nil=链上无此层）

	build := func(spec RoleSpec, modelName string) (einomodel.BaseChatModel, error) {
		p, err := agentkitllm.NewOpenAIProvider(ctx, agentkitllm.OpenAIProviderConfig{
			BaseURL:         spec.BaseURL,
			APIKey:          spec.APIKey,
			Model:           modelName,
			ContextTokens:   spec.ContextTokens,
			MaxOutputTokens: spec.MaxOutputTokens,
			Timeout:         spec.Timeout,
		})
		if err != nil {
			return nil, err
		}
		// 并发治理最内层包装（限的是真实端点在飞调用；failover 切备后备模型按自身
		// 模型名另计额度）。工具参数规范化（批711 D14）贴 provider 内侧——出站历史
		// 的最后一跳，loop/agentrun 全链必经（空/截断/非对象 arguments 在此收敛为
		// "{}"，防网关 400 毒丸历史）。
		return withRPM(agentkitwrap.NewGovernorModel(NewToolArgsModel(p.Model()), modelName, gate), modelName, rpm), nil
	}

	// wrapFailover 主模型 + 备份模型 failover 装饰（fallback 未配置/同名=原样返回）。
	// 装饰器语义见 agentkit/llm：主失败且 ctx 存活即切备，钩子经闭包运行时读包级变量。
	// 熔断（break_model）：连续失败开熔断包在主模型位——冷却期内主模型秒败，failover
	// 直接切备，故障期不再每环节先吃满一次主模型超时。fallback 未配置时不装配（无备
	// 可切，fail-fast 只会让抖动更快变成硬失败）。
	wrapFailover := func(spec RoleSpec, primary einomodel.BaseChatModel, primaryName string) (einomodel.BaseChatModel, error) {
		if spec.FallbackModel == "" || spec.FallbackModel == primaryName {
			return primary, nil
		}
		if base.Breaker.Enable == nil || *base.Breaker.Enable {
			bm := NewBreakerModel(primary, primaryName, base.Breaker.Trip,
				time.Duration(base.Breaker.Cooldown))
			bm.OnOpen = func(modelName, lastErr string) {
				if OnModelBreakerOpen != nil {
					OnModelBreakerOpen(modelName, lastErr)
				}
			}
			primary = bm
		}
		fb, err := build(spec, spec.FallbackModel)
		if err != nil {
			return nil, ekiterrors.Wrap(err, "装配备份模型链")
		}
		fm := agentkitllm.NewFailoverModel(
			agentkitllm.ChainLink{Model: primary, Name: primaryName},
			agentkitllm.ChainLink{Model: fb, Name: spec.FallbackModel},
		)
		fm.OnFailover = func(from, to, reason string) {
			if OnModelFailover != nil {
				OnModelFailover(from, to, reason)
			}
		}
		return fm, nil
	}

	defRaw, err := build(fast, fast.Model)
	if err != nil {
		return nil, ekiterrors.Wrap(err, "装配缺省模型链")
	}
	def, err := wrapFailover(fast, defRaw, fast.Model)
	if err != nil {
		return nil, err
	}
	def = NewRetryModel(def, fast.Model) // 429 退避（二百二十九；最外层——退避不占并发令牌）
	st := &routerState{def: def, defName: fast.Model, defWindow: fast.ContextTokens, judgeSlug: JudgeSlug}

	// 深度思考档：deep 缺 key/model（未配档）=不分档；否则前缀注册。
	if deep.usable() {
		smRaw, err := build(deep, deep.Model)
		if err != nil {
			return nil, ekiterrors.Wrap(err, "装配强模型链")
		}
		sm, err := wrapFailover(deep, smRaw, deep.Model)
		if err != nil {
			return nil, err
		}
		sm = NewRetryModel(sm, deep.Model)                                       // 429 退避（二百二十九）
		st.deep, st.deepName, st.deepWindow = sm, deep.Model, deep.ContextTokens // 会话级 thinking=on 直取（P2-4）
		// 前缀注册（治理敏感/生成类 agent；数据化到 etc llm.strong_prefixes，空=内置默认）。
		prefixes := base.StrongPrefixes
		if len(prefixes) == 0 {
			prefixes = defaultStrongPrefixes
		}
		st.strong = make(map[string]einomodel.BaseChatModel, len(prefixes))
		st.strongNames = make(map[string]string, len(prefixes))
		st.strongWindows = make(map[string]int, len(prefixes))
		for _, p := range prefixes {
			st.strong[p] = sm
			st.strongNames[p] = deep.Model
			st.strongWindows[p] = deep.ContextTokens
		}
	}

	// 裁决档：judge 缺 key/model =回落缺省链。
	if judge.usable() {
		jmRaw, err := build(judge, judge.Model)
		if err != nil {
			return nil, ekiterrors.Wrap(err, "装配裁决模型链")
		}
		jm, err := wrapFailover(judge, jmRaw, judge.Model)
		if err != nil {
			return nil, err
		}
		jm = NewRetryModel(jm, judge.Model) // 429 退避（二百二十九）
		st.judge = jm
		st.judgeName = judge.Model
		st.judgeWindow = judge.ContextTokens
	}

	// 全档案链（批次二百五十二 会话级选模）：每个可用档案按 fast 同款装饰装配
	// （governor→breaker/failover→retry）；不可用档（缺 key/model）跳过——Resolve
	// 命中不了即回落角色路由，悬空显形归调度侧 model_fallback 事件，装配面不报错
	// （档案数量小且低频保存，重复端点链独立实例可接受）。
	if len(named) > 0 {
		st.profiles = make(map[string]einomodel.BaseChatModel, len(named))
		st.profileNames = make(map[string]string, len(named))
		st.profileWindows = make(map[string]int, len(named))
		for _, np := range named {
			if np.Name == "" || !np.Spec.usable() {
				continue
			}
			pRaw, err := build(np.Spec, np.Spec.Model)
			if err != nil {
				return nil, ekiterrors.Wrapf(err, "装配档案链 %s", np.Name)
			}
			p, err := wrapFailover(np.Spec, pRaw, np.Spec.Model)
			if err != nil {
				return nil, ekiterrors.Wrapf(err, "装配档案链 %s 备档", np.Name)
			}
			st.profiles[np.Name] = NewRetryModel(p, np.Spec.Model)
			st.profileNames[np.Name] = np.Spec.Model
			st.profileWindows[np.Name] = np.Spec.ContextTokens
		}
	}
	return atomicRouterState(st), nil
}

// atomicRouterState 组装单状态路由器（构造捷径）。
func atomicRouterState(st *routerState) *ModelRouter {
	r := &ModelRouter{}
	r.state.Store(st)
	return r
}

// Replace 原子换入另一路由器的状态快照（设置页热更新）：旧链上进行中的调用不受影响，
// 此后的 For/ModelName 全部走新链。
func (r *ModelRouter) Replace(other *ModelRouter) {
	if other == nil || other == r {
		return
	}
	r.state.Store(other.state.Load())
}

// defaultStrongPrefixes 强模型链默认前缀（治理敏感/生成类 agent）——etc llm.strong_prefixes
// 可覆盖（2026-09-12 审查：原为硬编码两键，无法经配置调档）。
var defaultStrongPrefixes = []string{"workflow/heal-plan", "specialists/security-assistant"}

// NewStaticRouter 测试装配：单一模型充当全部链。
func NewStaticRouter(m einomodel.BaseChatModel) *ModelRouter {
	return atomicRouterState(&routerState{def: m, defName: "static"})
}

// BuildSpecChain 单档案链装配原语（批次二百五十七 用户自带端点）：RoleSpec →
// governor→breaker/failover→retry 全装饰链，与 BuildRoleModelRouter 内部同款——
// 凭证解析出的 spec 在执行期按需装链走此入口，不混进平台档案快照（BYO 端点不是
// 平台配置面，热换装/悬空回落/可见性过滤语义各自独立）。base 取全局并发/熔断参数；
// 并发闸门独立实例（自带端点与平台端点额度互不侵占——用户慢网关不该卡住平台快链）。
func BuildSpecChain(ctx context.Context, base conf.LLMConfig, spec RoleSpec) (einomodel.BaseChatModel, string, error) {
	if !spec.usable() {
		return nil, "", ekiterrors.New("档案档位不可用（缺模型名或密钥）")
	}
	gate := NewKeyedGate(base.CallConcurrency)
	rpm := newRPMStore(base.RPMLimit, base.RPMBurst) // nil=不限直通（批739c）
	build := func(modelName string) (einomodel.BaseChatModel, error) {
		p, err := agentkitllm.NewOpenAIProvider(ctx, agentkitllm.OpenAIProviderConfig{
			BaseURL: spec.BaseURL, APIKey: spec.APIKey, Model: modelName,
			ContextTokens: spec.ContextTokens, MaxOutputTokens: spec.MaxOutputTokens, Timeout: spec.Timeout,
		})
		if err != nil {
			return nil, err
		}
		// 工具参数规范化（批711 D14）同主链：贴 provider 内侧，出站最后一跳。
		return withRPM(agentkitwrap.NewGovernorModel(NewToolArgsModel(p.Model()), modelName, gate), modelName, rpm), nil
	}
	primary, err := build(spec.Model)
	if err != nil {
		return nil, "", ekiterrors.Wrap(err, "装配自带端点主链")
	}
	if spec.FallbackModel != "" && spec.FallbackModel != spec.Model {
		if base.Breaker.Enable == nil || *base.Breaker.Enable {
			bm := NewBreakerModel(primary, spec.Model, base.Breaker.Trip, time.Duration(base.Breaker.Cooldown))
			bm.OnOpen = func(modelName, lastErr string) {
				if OnModelBreakerOpen != nil {
					OnModelBreakerOpen(modelName, lastErr)
				}
			}
			primary = bm
		}
		fb, err := build(spec.FallbackModel)
		if err != nil {
			return nil, "", ekiterrors.Wrap(err, "装配自带端点备链")
		}
		fm := agentkitllm.NewFailoverModel(
			agentkitllm.ChainLink{Model: primary, Name: spec.Model},
			agentkitllm.ChainLink{Model: fb, Name: spec.FallbackModel},
		)
		fm.OnFailover = func(from, to, reason string) {
			if OnModelFailover != nil {
				OnModelFailover(from, to, reason)
			}
		}
		primary = fm
	}
	return NewRetryModel(primary, spec.Model), spec.Model, nil
}

// bestPrefixKey 最长前缀键：For/ModelName 共用的选链内核（精确命中由调用方先查）。
// 同长度两个不同前缀不可能同时命中同一 slug，遍历顺序无关、结果确定。
func bestPrefixKey[T any](m map[string]T, slug string) (string, bool) {
	bestLen := 0
	bestKey, found := "", false
	for prefix := range m {
		if len(prefix) > bestLen && strings.HasPrefix(slug, prefix) {
			bestKey, bestLen, found = prefix, len(prefix), true
		}
	}
	return bestKey, found
}

// For 按 slug 选模型链（裁决精确 → 强链精确 → 最长前缀 → 缺省）。
func (r *ModelRouter) For(slug string) einomodel.BaseChatModel {
	st := r.state.Load()
	if st.judge != nil && slug == st.judgeSlug {
		return st.judge
	}
	if m, ok := st.strong[slug]; ok {
		return m
	}
	if key, ok := bestPrefixKey(st.strong, slug); ok {
		return st.strong[key]
	}
	return st.def
}

// ModelName 按 slug 返回实际使用的模型名（与 For 同一选链逻辑）——llm_usage 归因与
// 定价键用（eino RunInfo.Type 只给组件类型如 "OpenAI"，拿不到模型名）。
func (r *ModelRouter) ModelName(slug string) string {
	st := r.state.Load()
	if st.judge != nil && slug == st.judgeSlug {
		return st.judgeName
	}
	if name, ok := st.strongNames[slug]; ok {
		return name
	}
	if key, ok := bestPrefixKey(st.strongNames, slug); ok {
		return st.strongNames[key]
	}
	return st.defName
}

// Resolve 按会话级思考档位+选模档案解析模型链（P2-4；批次二百五十二扩 profile 参）：
// profile 非空且已装配=恒该档案链（用户显式选择优先，压过 thinking；裁决 slug 除外——
// judge 链是治理件，合议质量不随会话选模漂移）；off=恒快档（关深度思考链）；on=恒
// 深度档（未配 deep 档回落快档）；auto/空=既有前缀路由。profile 悬空（档案被删/停用/
// key 摘除）=静默按既有规则回落，调用侧以 HasProfile 判据发 model_fallback 事件显形。
// 返回 (model, name)，runner 侧以返回值同时驱动调用与 llm_usage 归因，保证调用与账本同链。
// 档位实现为模型链切换（deep/fast 角色档）；供应商 thinking 参数直传（GLM
// enable_thinking / DeepSeek thinking 等）经 agentkit v0.14.5 起的 per-request
// extra_body 通道可选叠加——见 runner.modelOptionsFor 与 conf llm.*_extra_body，
// 二者可并用，缺省关=只换链。
func (r *ModelRouter) Resolve(slug, thinking, profile string) (einomodel.BaseChatModel, string) {
	st := r.state.Load()
	if profile != "" && slug != st.judgeSlug {
		if m, ok := st.profiles[profile]; ok {
			return m, st.profileNames[profile]
		}
	}
	switch thinking {
	case "off":
		return st.def, st.defName
	case "on":
		if st.deep != nil {
			return st.deep, st.deepName
		}
		return st.def, st.defName
	}
	return r.For(slug), r.ModelName(slug)
}

// WindowFor 按解析链取上下文窗口元数据（批三百零二，压力计按模型分档）：与 Resolve
// 同一选链优先级（profile>thinking 档>judge/前缀路由），返回该档 RoleSpec.ContextTokens
// （0=未设，调用侧回落 conf scheduler.context_window_tokens 平台值）。
func (r *ModelRouter) WindowFor(slug, thinking, profile string) int {
	st := r.state.Load()
	if profile != "" && slug != st.judgeSlug {
		if w, ok := st.profileWindows[profile]; ok {
			return w
		}
	}
	switch thinking {
	case "off":
		return st.defWindow
	case "on":
		if st.deep != nil {
			return st.deepWindow
		}
		return st.defWindow
	}
	if st.judge != nil && slug == st.judgeSlug {
		return st.judgeWindow
	}
	if w, ok := st.strongWindows[slug]; ok {
		return w
	}
	if key, ok := bestPrefixKey(st.strongWindows, slug); ok {
		return st.strongWindows[key]
	}
	return st.defWindow
}

// HasProfile 档案名是否在已装配链中（批次二百五十二）：悬空判据单源——调度侧发
// model_fallback 事件与 service 写面校验同用此谓词。
func (r *ModelRouter) HasProfile(name string) bool {
	st := r.state.Load()
	_, ok := st.profiles[name]
	return ok
}

// ProfileModel 档案名对应模型名（无=空串；用户面清单标注用）。
func (r *ModelRouter) ProfileModel(name string) string {
	st := r.state.Load()
	return st.profileNames[name]
}

// ProfileNames 已装配档案名清单（升序；用户面选模列表单源，批次二百五十二）。
func (r *ModelRouter) ProfileNames() []string {
	st := r.state.Load()
	out := make([]string, 0, len(st.profiles))
	for k := range st.profiles {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Mock 返回是否处于 mock 模式。
func (r *ModelRouter) Mock() bool { return r.state.Load().mock }
