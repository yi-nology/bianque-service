package intent

// 决策快路径（System One 协议判定模型）：**协议与口径下沉上游，编排留宿主**。
//
// # 分工（谁 owns 什么）
//
//	上游 github.com/oagentkit/llm/decision   协议客户端 + 校准置信口径 + mock + 预热
//	上游 github.com/oagentkit/agent/router   判定面窄接口（DecisionFace）
//	本仓（本文件）                            题目组装（槽位语义是本仓的）+ 门槛/回落/影子
//	                                          + 决策树留痕 + 指标
//
// 为什么编排留宿主而不是直接用上游 router 的决策面：本仓的意图路由是**六层决策链**
// （硬规则 → 消歧 → P0 → 语义层 → 决策面 → LLM 面 → 词表 → 兜底），且**在
// mock/确定性模式下根本没有 LLM 面**（chatModel=nil ⇒ 上游 router 实例不存在）——
// 快路径必须能在没有 LLM 时独立成立（e2e 与本地演示都跑 mock 档）。
//
// 但**接口不重造**：本仓的适配器实现上游的 `agentkitrouter.DecisionFace` 窄接口，
// 同一份实现既能接本仓的六层链，也能插进上游 router（其它宿主直接复用）。
//
// # 纪律
//
//   - **fail-open**：端点故障/超时/低置信 ⇒ 回落 LLM 面（决策面是加速件，
//     **不得阻断主链**）。
//   - **口径单源**：置信度一律取上游 `decision.Answer.EffectiveConfidence()`
//     （本地按 Jev 公开公式从概率分布算——两端后端口径不一，见上游包注释）。
//   - **槽位不猜**：每个槽位只在**该题置信度达标**时填；不达标即留空（与 LLM 面
//     「不确定时省略本槽」同语义）。词表槽位恒优先（治本）。
//   - **留痕可归因**：决策树 layer="decision"，与 LLM 面 layer="llm" 区分。

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/oagentkit/textx/textutil"

	agentkitrouter "github.com/oagentkit/agent/router"
	"github.com/oagentkit/llm/decision"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/metrics"
)

// 决策快路径生效模式（与 conf decision.mode 同名同值）。
const (
	decisionModeOff    = "off"
	decisionModeShadow = "shadow"
	decisionModeActive = "active"
)

// decisionSlotSource 决策面填的槽位来源标记（与 LLM 面的 "llm" 区分——
// 「谁填的」是复盘的第一维度）。
const decisionSlotSource = "decision"

// DefaultDecisionTimeout 决策快路径单次调用缺省上限。
//
// **为什么是 30s 而不是「毫秒级」的 5s**：决策模型**本地推理**是毫秒级，但**端点
// 首次启动要加载检查点**（自托管 Laya 实测数十秒~数分钟），超时给小了的后果很
// 隐蔽：首轮必然回落 LLM 面 ⇒ 表现为「配了决策模型但路由一点没变」的**静默假
// 生效**。30s 仍**小于 LLM 面的 60s**（决策面是加速件的前提是它更快）。
const DefaultDecisionTimeout = 30 * time.Second

// DefaultDecisionMinConfidence 决策快路径**缺省采纳门槛**（conf
// decision.min_confidence 未配置时用这个；0=未配置，不是「门槛为零」）。
//
// 为什么需要缺省：conf 的 min_confidence 是 0 值字段（未配置即 0），装配侧若把 0
// 当非法值拒掉，就会出现**「配了 base_url + mode 却完全不生效」**——只留一行 WARN。
//
// 为什么是 0.5：门槛比的是 Jev 口径的**分布集中度**，候选越多、同一 p_top 折出的
// 置信度越低——意图路由面候选≈数十个专家，0.5 约等于「p_top > 53%」
// （公式 (N·p_top−1)/(N−1)=0.5、N=20 反解）。比 LLM 面缺省 0.6 略宽，因为决策
// 模型的候选集天然更大、折算后置信度天然更低。
const DefaultDecisionMinConfidence = 0.5

// DecisionFaceSpec 决策快路径装配参数（由装配层从 conf 映射）。
type DecisionFaceSpec struct {
	// Client 决策模型客户端（上游 System One 客户端；nil=不装配）。
	Client *decision.Client
	// Mode 生效模式：off | shadow | active。
	Mode string
	// MinConfidence 采纳门槛（0=未配置 ⇒ 用缺省 DefaultDecisionMinConfidence）。
	MinConfidence float64
	// Timeout 单次调用上限（0=缺省 DefaultDecisionTimeout）。
	Timeout time.Duration
}

// decisionFace 决策快路径快照（不可变，atomic 换入）。
type decisionFace struct {
	adapter *decisionFaceAdapter
	mode    string
	minConf float64
	timeout time.Duration
	shadow  bool
	active  bool
}

// decisionFaceAdapter 把上游 System One 客户端适配成上游 router 的
// `DecisionFace` 窄接口——**接口单源在上游**，本仓不重造。
//
// 题目组装是本仓的事（槽位语义是本仓的）：路由候选集 ⇒ 一道 choice；四类槽位 ⇒
// 各自的题型（plan 是是否题、target/task/standard 是选择���）。
type decisionFaceAdapter struct {
	client *decision.Client
	// dims 标准维度清单（standard_symptom 槽的候选）。
	dims []string
	// minConf 槽位置信门槛（低于则该槽留空——**不猜**）。
	minConf float64
}

// Classify 判定一次：state + 候选集 + 槽位规格 → 路由与槽位。
//
// 实现约定（上游 DecisionFace 接口）：
//   - Route 必须是候选集里的某个名字（不在表内由调用方拒）；
//   - Confidence 是**校准置信度**（0-1，越大越确信）；
//   - contract.Slots 只含本仓配置过的槽位名（其余一律丢弃）。
func (a *decisionFaceAdapter) Classify(ctx context.Context, state string,
	routes []agentkitrouter.Route, slots []agentkitrouter.SlotSpec) (agentkitrouter.Decision, error) {
	if a == nil || a.client == nil {
		return agentkitrouter.Decision{}, decision.ErrNotConfigured
	}
	questions := map[string]decision.Question{}
	criteria := make(map[string]string, len(routes))
	for _, rt := range routes {
		criteria[rt.Name] = rt.Description
	}
	questions["route"] = decision.Question{
		Type:         decision.TypeChoice,
		Instructions: "用户这句话应该由哪个专家/链承接？只从候选清单里选一个。",
		Criteria:     criteria,
	}
	// 槽位题：按槽位名映射到题型（本仓语义）。
	for _, s := range slots {
		switch s.Name {
		case contract.SlotPlan:
			questions[s.Name] = decision.Question{
				Type: decision.TypeNoul,
				// 问法按「类别特征」写（不是动作指令）——实测：动作指令式问法会让
				// 决策模型把标签读成「要执行的动作」从而退化常量输出（准确率
				// 12.7%）；类别特征式则 81%+（详见 decisioncheck 的二分类 golden 集）。
				Instructions: "这句话的诉求属于哪一类：要求产出方案/处置/修复/执行变更动作（是），还是纯咨询/查询现状/解释概念（否）？",
			}
		case contract.SlotTarget:
			questions[s.Name] = decision.Question{
				Type:         decision.TypeChoice,
				Instructions: "用户输入指向的诊断目标类型：host=远程主机（含主机名/IP）| k8s=K8s 集群或 Pod | local=本机 | none=未提及目标。",
				Criteria: map[string]string{
					"host":  "远程主机（含主机名/IP）",
					"k8s":   "K8s 集群或 Pod",
					"local": "本机",
					"none":  "未提及目标",
				},
			}
		case contract.SlotTask:
			questions[s.Name] = decision.Question{
				Type:         decision.TypeChoice,
				Instructions: "任务性质：execute=要求动手执行/变更操作 | assess=评估可行性/方案建议/做法咨询类开放问题 | answer=纯知识问答。",
				Criteria: map[string]string{
					contract.TaskNatureExecute: "要求动手执行/变更操作",
					contract.TaskNatureAssess:  "评估可行性/方案建议/做法咨询类开放问题",
					contract.TaskNatureAnswer:  "纯知识问答",
				},
			}
		case contract.SlotStandard:
			if len(a.dims) == 0 {
				continue
			}
			dc := make(map[string]string, len(a.dims))
			for _, d := range a.dims {
				dc[d] = d
			}
			questions[s.Name] = decision.Question{
				Type:         decision.TypeChoice,
				Instructions: "用户输入症状对应的标准运维维度键（只能从此清单选一；无匹配就不选）。",
				Criteria:     dc,
			}
		}
	}
	res, err := a.client.Decide(ctx, decision.Request{State: state, Questions: questions})
	if err != nil {
		return agentkitrouter.Decision{}, err
	}
	out := agentkitrouter.Decision{Reason: "决策模型判定"}
	routeAns, hasRoute := res.Answer("route")
	if hasRoute {
		out.Route = routeAns.Choice
		if c, ok := routeAns.EffectiveConfidence(); ok {
			out.Confidence = c
		}
	}
	// 槽位：只在**该题置信度达标**时填（不猜）。
	out.Slots = a.slotAnswers(res, slots)
	return out, nil
}

// slotAnswers 逐槽位取答案：置信度不达标的槽位**留空**（与 LLM 面同语义）。
func (a *decisionFaceAdapter) slotAnswers(res *decision.Result, slots []agentkitrouter.SlotSpec) map[string]string {
	out := map[string]string{}
	for _, s := range slots {
		ans, ok := res.Answer(s.Name)
		if !ok {
			continue
		}
		conf, has := ans.EffectiveConfidence()
		if !has || conf < a.minConf {
			continue
		}
		switch s.Name {
		case contract.SlotPlan:
			if ans.Noul == nil {
				continue
			}
			v := "false"
			if *ans.Noul >= 0.5 {
				v = "true"
			}
			out[s.Name] = v
		case contract.SlotTarget:
			if ans.Choice != "" {
				out[s.Name] = strings.ToLower(ans.Choice)
			}
		case contract.SlotTask:
			if ans.Choice != "" {
				out[s.Name] = strings.ToLower(ans.Choice)
			}
		case contract.SlotStandard:
			if ans.Choice != "" {
				out[s.Name] = ans.Choice
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// SetDecisionFace 装配/热换决策快路径。mode=off 或 client=nil ⇒ 关闭（装配面
// 落态指标 off）。**决策面未装不影响 LLM 面**（两条链独立）。
func (r *IntentRouter) SetDecisionFace(spec DecisionFaceSpec) error {
	mode := strings.ToLower(strings.TrimSpace(spec.Mode))
	switch mode {
	case "", decisionModeOff:
		r.decFace.Store(nil)
		metrics.SetDecisionState("off")
		return nil
	case decisionModeShadow, decisionModeActive:
	default:
		return fmt.Errorf("decision.mode 非法: %q（off|shadow|active）", spec.Mode)
	}
	if spec.Client == nil {
		return fmt.Errorf("decision 模式已开但未装配客户端（base_url 未配？）")
	}
	minConf := spec.MinConfidence
	if minConf < 0 || minConf > 1 {
		return fmt.Errorf("decision.min_confidence 非法: %v（0-1 闭区间；0=未配置，用缺省 %.2f）",
			spec.MinConfidence, DefaultDecisionMinConfidence)
	}
	if minConf == 0 {
		minConf = DefaultDecisionMinConfidence // 未配置 ⇒ 缺省门槛（不是「门槛为零」）
	}
	timeout := spec.Timeout
	if timeout <= 0 {
		timeout = DefaultDecisionTimeout
	}
	r.decFace.Store(&decisionFace{
		adapter: &decisionFaceAdapter{
			client:  spec.Client,
			dims:    r.table.TermDimensions(),
			minConf: minConf,
		},
		mode:    mode,
		minConf: minConf,
		timeout: timeout,
		shadow:  mode == decisionModeShadow,
		active:  mode == decisionModeActive,
	})
	metrics.SetDecisionState(mode)
	return nil
}

// decisionFaceNow 当前决策面快照（nil=未装配）。
func (r *IntentRouter) decisionFaceNow() *decisionFace { return r.decFace.Load() }

// classifyDecisionFace 决策快路径判定。ok=true 时 dec 为最终决策。
//
// 回落条件（任一命中即回落 LLM 面，**决策面不得阻断主链**）：端点失败/超时、
// 路由题缺失或不在候选集、路由题置信度低于门槛、影子模式。
func (r *IntentRouter) classifyDecisionFace(ctx context.Context, input, lower string,
	en func(string) bool, kwSlots contract.Slots, trace *[]contract.TraceNode) (contract.Decision, bool) {
	face := r.decisionFaceNow()
	if face == nil {
		return contract.Decision{}, false
	}
	routes, byPath := buildRoutes(r.table, en)
	if len(routes) == 0 {
		*trace = append(*trace, contract.TraceNode{Layer: "decision", Label: "决策面",
			Detail: "无候选路由（路由表为空），不调用"})
		return contract.Decision{}, false
	}
	start := time.Now()
	dctx, cancel := context.WithTimeout(ctx, face.timeout)
	res, err := face.adapter.Classify(dctx, input, routes, routerSlots(r.table))
	cancel()
	elapsed := time.Since(start)
	if err != nil {
		detail := "决策模型调用失败：" + textutil.TruncEllipsis(err.Error(), 120)
		if errors.Is(err, context.DeadlineExceeded) {
			detail = fmt.Sprintf("决策模型超时（%s），回落 LLM 面", face.timeout)
		}
		metrics.ObserveDecision("error", elapsed.Seconds())
		*trace = append(*trace, contract.TraceNode{Layer: "decision", Label: "决策面", Detail: detail})
		return contract.Decision{}, false
	}
	if res.Route == "" {
		metrics.ObserveDecision("low", elapsed.Seconds())
		*trace = append(*trace, contract.TraceNode{Layer: "decision", Label: "决策面",
			Detail: "路由题未答，回落 LLM 面"})
		return contract.Decision{}, false
	}
	if res.Confidence < face.minConf {
		metrics.ObserveDecision("low", elapsed.Seconds())
		*trace = append(*trace, contract.TraceNode{Layer: "decision", Label: "决策面",
			Detail: fmt.Sprintf("路由题置信度不足（%.2f < 门槛 %.2f），回落 LLM 面", res.Confidence, face.minConf)})
		return contract.Decision{}, false
	}
	target, known := byPath[res.Route]
	if !known {
		metrics.ObserveDecision("low", elapsed.Seconds())
		*trace = append(*trace, contract.TraceNode{Layer: "decision", Label: "决策面",
			Detail: "路由名「" + res.Route + "」不在候选集，回落 LLM 面"})
		return contract.Decision{}, false
	}
	// 槽位：决策面给的值（已按置信度门槛过滤）+ 词表槽位（治本，恒优先）。
	decSlots := kwSlots
	for name, val := range res.Slots {
		if _, filled := decSlots[name]; filled {
			continue
		}
		if decSlots == nil {
			decSlots = contract.Slots{}
		}
		// 值形态校验复用 LLM 面的解析器（同一套枚举口径），但**来源标 decision**
		// ——「谁填的」是复盘的第一维度，标错来源等于把决策面的判定记到 LLM 头上。
		switch name {
		case contract.SlotPlan:
			if s, ok := LLMPlanSlot(val); ok {
				s.Source = decisionSlotSource
				decSlots[name] = s
			}
		case contract.SlotTarget:
			if s, ok := LLMTargetKindSlot(val); ok {
				s.Source = decisionSlotSource
				decSlots[name] = s
			}
		case contract.SlotTask:
			if s, ok := LLMTaskSlot(val); ok {
				s.Source = decisionSlotSource
				decSlots[name] = s
			}
		case contract.SlotStandard:
			if s, ok := llmStandardSlot(val, r.stdDims()); ok {
				s.Source = decisionSlotSource
				decSlots[name] = s
			}
		}
	}
	if face.shadow {
		metrics.ObserveDecision("shadow", elapsed.Seconds())
		*trace = append(*trace, contract.TraceNode{Layer: "decision",
			Label: "决策面 → " + res.Route, Hit: true, Target: target.slug,
			Detail: fmt.Sprintf("影子模式（只记不采）：决策 conf=%.2f → %s（%s）", res.Confidence, res.Route, target.slug)})
		return contract.Decision{}, false
	}
	metrics.ObserveDecision("hit", elapsed.Seconds())
	// 仲裁：与 LLM 面同一套词表仲裁纪律（高优先级词表命中可翻案）。
	if d, arbitrated := r.closeLLMWin(lower, en, trace, "decision", res.Route, target.slug, target.priority,
		res.Confidence, "决策模型判定", false, decSlots, kwSlots); arbitrated {
		return d, true
	}
	return contract.Decision{Priority: target.priority, Target: target.slug, WantPlan: decSlots.PlanTrue(),
		Slots:  decSlots,
		Reason: fmt.Sprintf("决策模型分类 conf=%.2f %s", res.Confidence, res.Route),
		Source: "decision", Trace: *trace}, true
}
