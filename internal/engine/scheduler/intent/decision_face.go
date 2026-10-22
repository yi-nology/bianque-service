// 决策模型快路径（System One 协议）：先问决策模型，置信度达标即采；否则回落 LLM 面。
//
// 为什么值得接：意图分类是**平台最热的单点**——每个会话第一轮都要判"这句话该
// 交给哪个专家"。LLM 判这件事要几十秒级延迟 + 一次模型调用费，而它的产出只是
// 一个**有限候选集里的单选 + 若干正交槽位**——正是决策模型（choice/score/noul
// 三原语）的主场：一次前向 pass 答完全部问题，输出还带**校准置信度**。
//
// 三态模式（conf decision.mode，缺省 off）：
//   - off     不调用（缺省）——决策面是**行为面变更**，不动既有链路。
//   - shadow  照常调用但**只记不采**：结果进指标与决策树，行为面零变更。
//     上线前的标准姿势：先跑 shadow 看一致率与延迟，再切 active。
//   - active  达门槛即采纳。
//
// 纪律：
//   - **fail-open**：端点不可用/超时/低置信/题面缺失 ⇒ 一律回落 LLM 面。
//     决策模型是加速件，**不得阻断主链**。
//   - **候选集同源**：路由候选取 buildRoutes（与 LLM 面同一份 RoutingTable 派生），
//     不另造一份路由表——两份候选集必然漂移。
//   - **槽位不猜**：槽位值只在**该题置信度达标**时填；不达标即留空（与 LLM 面
//     「不确定时省略本槽」同语义）。确定性词表槽位恒优先（治本，语义面不可推翻）。
//   - **留痕可归因**：决策树 layer="decision"，与 LLM 面 layer="llm" 区分。
//   - **门槛比的是集中度不是 p_top**：选择题的置信度按 (N·p_top−1)/(N−1) 折算，
//     候选路由越多，同一 p_top 折出的置信度越低（专家面 N≈数十 ⇒ 0.6 门槛约需
//     p_top≈0.66）。调门槛前先看这条。
package intent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/oagentkit/textx/textutil"

	"git.enjoye.top/enjoydream/bianque/internal/decision"
	"git.enjoye.top/enjoydream/bianque/internal/metrics"
)

// 决策快路径生效模式（与 conf decision.mode 同名同值）。
const (
	decisionModeOff    = "off"
	decisionModeShadow = "shadow"
	decisionModeActive = "active"
)

// DefaultDecisionTimeout 决策快路径单次调用缺省上限。
//
// **为什么是 30s 而不是「毫秒级」的 5s**（真机实弹 2026-10-23）：决策模型**本地推理**
// 是毫秒级，但**端点首次加载检查点**要几十秒（自托管 Laya 首条请求实测把 4 条
// 输入全打成超时——等的就是模型加载）。超时给小了的后果很隐蔽：首轮必然回落
// LLM 面 ⇒ 表现为「配了决策模型但路由一点没变」的**静默假生效**，而指标上只看到
// decision_total{error} 在涨。
//
// 30s 的取舍：仍**小于 LLM 面的 60s**（决策模型是加速件的前提是它更快），但足够
// 覆盖端点冷启动；配了 conf decision.timeout 则以配置为准。
const DefaultDecisionTimeout = 30 * time.Second

// DefaultDecisionMinConfidence 决策面**缺省采纳门槛**（conf decision.min_confidence
// 未配置时用这个；0=未配置，不是「门槛为零」）。
//
// 为什么需要缺省：conf 的 min_confidence 是 0 值字段（未配置即 0），而装配侧若把 0
// 当非法值拒掉，就会出现**「配了 base_url + mode 却完全不生效」**——只留一行 WARN，
// 而用户看到的是「决策模型配好了，路由一点没变」（静默假生效的典型形态）。
//
// 为什么是 0.5：门槛比的是 Jev 口径的分布集中度，**候选越多、同一 p_top 折出的
// 置信度越低**——意图路由面候选≈数十个专家，0.5 门槛约等于「p_top > 53%」
// （公式 (N·p_top−1)/(N−1)=0.5、N=20 反解）。比 LLM 面的缺省 0.6 略宽，因为
// 决策模型的候选集天然更大、折算后置信度天然更低。
const DefaultDecisionMinConfidence = 0.5

// decisionFaceSpec 决策快路径装配参数（由装配层从 conf 映射）。
type DecisionFaceSpec struct {
	// Client 决策模型客户端（nil=不装配决策面）。
	Client *decision.Client
	// Mode 生效模式：off | shadow | active。
	Mode string
	// MinConfidence 采纳门槛（0-1）。低于门槛 ⇒ 回落 LLM 面。
	MinConfidence float64
	// Timeout 单次调用上限（0=缺省 5s）。
	Timeout time.Duration
}

// decisionFace 决策快路径快照（不可变，atomic 换入）。
type decisionFace struct {
	client  *decision.Client
	mode    string
	minConf float64
	timeout time.Duration
	shadow  bool
	active  bool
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
		return errors.New("decision 模式已开但未装配客户端（base_url 未配？）")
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
		client:  spec.Client,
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

// decisionQuestions 组题：一次前向 pass 答完「选谁 + 四个正交槽位」。
//
// 候选路由与 LLM 面同源（buildRoutes）；槽位题面照抄 routerSlotSpecs 的语义
// （同一个口径两个执行体——否则两面对同一句话给出不同的槽位含义）。
func (r *IntentRouter) decisionQuestions(en func(string) bool) (map[string]decision.Question, map[string]llmTarget, bool) {
	routes, byPath := buildRoutes(r.table, en)
	if len(routes) == 0 {
		return nil, nil, false
	}
	criteria := make(map[string]string, len(routes)+1)
	for _, rt := range routes {
		criteria[rt.Name] = rt.Description
	}
	// concept 伪路由：与 LLM 面同款（纯概念问答，不产出脚本/命令）。
	criteria["concept"] = "纯概念问答（如「什么是 LVM」），不产出脚本/命令，也不涉及具体主机"
	byPath["concept"] = llmTarget{slug: TargetSelf, priority: "P5"}

	questions := map[string]decision.Question{
		"route": {
			Type:         decision.TypeChoice,
			Instructions: "用户这句话应该由哪个专家/链承接？只从候选清单里选一个。",
			Criteria:     criteria,
		},
		"plan": {
			Type:         decision.TypeNoul,
			Instructions: "用户是否要求产出方案/处置/修复/执行变更动作？纯咨询、查询现状、解释概念为否。",
		},
		"target": {
			Type:         decision.TypeChoice,
			Instructions: "用户输入指向的诊断目标类型：host=远程主机（含主机名/IP）| k8s=K8s 集群或 Pod | local=本机 | none=未提及目标。",
			Criteria: map[string]string{
				"host":  "远程主机（含主机名/IP）",
				"k8s":   "K8s 集群或 Pod",
				"local": "本机",
				"none":  "未提及目标",
			},
		},
		"task": {
			Type:         decision.TypeChoice,
			Instructions: "任务性质：execute=要求动手执行/变更操作 | assess=评估可行性/方案建议/做法咨询类开放问题 | answer=纯知识问答。",
			Criteria: map[string]string{
				"execute": "要求动手执行/变更操作",
				"assess":  "评估可行性/方案建议/做法咨询类开放问题",
				"answer":  "纯知识问答",
			},
		},
	}
	if dims := r.table.TermDimensions(); len(dims) > 0 {
		dc := make(map[string]string, len(dims))
		for _, d := range dims {
			dc[d] = d
		}
		questions[SlotStandard] = decision.Question{
			Type:         decision.TypeChoice,
			Instructions: "用户输入症状对应的标准运维维度键（只能从此清单选一；无匹配就不选）。",
			Criteria:     dc,
		}
	}
	return questions, byPath, true
}

// classifyDecisionFace 决策快路径判定。ok=true 时 dec 为最终决策。
//
// 回落条件（任一命中即回落 LLM 面，**决策模型不得阻断主链**）：端点失败/超时、
// 路由题缺失或不在候选集、路由题置信度低于门槛、影子模式。
func (r *IntentRouter) classifyDecisionFace(ctx context.Context, input, lower string,
	en func(string) bool, kwSlots Slots, trace *[]TraceNode) (Decision, bool) {
	face := r.decisionFaceNow()
	if face == nil {
		return Decision{}, false
	}
	questions, byPath, ok := r.decisionQuestions(en)
	if !ok {
		*trace = append(*trace, TraceNode{Layer: "decision", Label: "决策面",
			Detail: "无候选路由（路由表为空），不调用"})
		return Decision{}, false
	}
	start := time.Now()
	dctx, cancel := context.WithTimeout(ctx, face.timeout)
	res, err := face.client.Decide(dctx, decision.Request{State: input, Questions: questions})
	cancel()
	elapsed := time.Since(start)
	if err != nil {
		detail := "决策模型调用失败：" + textutil.TruncEllipsis(err.Error(), 120)
		if errors.Is(err, context.DeadlineExceeded) {
			detail = fmt.Sprintf("决策模型超时（%s），回落 LLM 面", face.timeout)
		}
		metrics.ObserveDecision("error", elapsed.Seconds())
		*trace = append(*trace, TraceNode{Layer: "decision", Label: "决策面", Detail: detail})
		return Decision{}, false
	}
	routeAns, has := res.Answer("route")
	if !has || routeAns.Choice == "" {
		metrics.ObserveDecision("low", elapsed.Seconds())
		*trace = append(*trace, TraceNode{Layer: "decision", Label: "决策面",
			Detail: "路由题未答，回落 LLM 面"})
		return Decision{}, false
	}
	conf, hasConf := routeAns.EffectiveConfidence()
	if !hasConf || conf < face.minConf {
		metrics.ObserveDecision("low", elapsed.Seconds())
		*trace = append(*trace, TraceNode{Layer: "decision", Label: "决策面",
			Detail: fmt.Sprintf("路由题置信度不足（%.2f < 门槛 %.2f），回落 LLM 面", conf, face.minConf)})
		return Decision{}, false
	}
	target, known := byPath[routeAns.Choice]
	if !known {
		metrics.ObserveDecision("low", elapsed.Seconds())
		*trace = append(*trace, TraceNode{Layer: "decision", Label: "决策面",
			Detail: "路由名「" + routeAns.Choice + "」不在候选集，回落 LLM 面"})
		return Decision{}, false
	}
	// 槽位：只在**该题置信度达标**时填（不猜）。词表槽位恒优先（治本）。
	decSlots := r.decisionSlots(res, face.minConf, kwSlots)
	if face.shadow {
		metrics.ObserveDecision("shadow", elapsed.Seconds())
		*trace = append(*trace, TraceNode{Layer: "decision",
			Label: "决策面 → " + routeAns.Choice, Hit: true, Target: target.slug,
			Detail: fmt.Sprintf("影子模式（只记不采）：决策 conf=%.2f → %s（%s）", conf, routeAns.Choice, target.slug)})
		return Decision{}, false
	}
	metrics.ObserveDecision("hit", elapsed.Seconds())
	// 仲裁：与 LLM 面同一套词表仲裁纪律（高优先级词表命中可翻案）。
	if d, arbitrated := r.closeLLMWin(lower, en, trace, "decision", routeAns.Choice, target.slug, target.priority,
		conf, "决策模型判定", false, decSlots, kwSlots); arbitrated {
		return d, true
	}
	return Decision{Priority: target.priority, Target: target.slug, WantPlan: decSlots.PlanTrue(),
		Slots:  decSlots,
		Reason: fmt.Sprintf("决策模型分类 conf=%.2f %s", conf, routeAns.Choice),
		Source: "decision", Trace: *trace}, true
}

// decisionSlots 决策面槽位 → 槽位集。
//
// 纪律：**不猜**——每题只在有效置信度 ≥ 门槛时填；不达标留空（与 LLM 面
// 「不确定时省略本槽」同语义）。词表槽位（kwSlots）恒优先，语义面不可推翻。
func (r *IntentRouter) decisionSlots(res *decision.Result, minConf float64, kwSlots Slots) Slots {
	out := kwSlots
	put := func(name string, slot Slot, ok bool) {
		if !ok {
			return
		}
		if _, filled := out[name]; filled {
			return // 词表槽位优先：已填的不覆盖
		}
		if out == nil {
			out = Slots{}
		}
		out[name] = slot
	}
	// 方案槽：noul（概率）→ 归一布尔。概率过中性线且置信度达标才算数。
	if a, ok := res.Answer("plan"); ok && a.Noul != nil {
		if conf, has := a.EffectiveConfidence(); has && conf >= minConf {
			v := "false"
			if *a.Noul >= 0.5 {
				v = "true"
			}
			put(SlotPlan, Slot{Value: v, Source: "decision"}, true)
		}
	}
	// 目标类型槽：枚举校验（越界=幻觉，丢弃）。
	if a, ok := res.Answer("target"); ok && a.Choice != "" {
		if s, ok2 := LLMTargetKindSlot(a.Choice); ok2 {
			put(SlotTarget, s, true)
		}
	}
	// 任务性质槽：枚举校验。
	if a, ok := res.Answer("task"); ok && a.Choice != "" {
		if s, ok2 := LLMTaskSlot(a.Choice); ok2 {
			put(SlotTask, s, true)
		}
	}
	// 标准维度槽：维度须在词表全集内。
	if a, ok := res.Answer(SlotStandard); ok && a.Choice != "" {
		if s, ok2 := llmStandardSlot(a.Choice, r.stdDims()); ok2 {
			put(SlotStandard, s, true)
		}
	}
	return out
}
