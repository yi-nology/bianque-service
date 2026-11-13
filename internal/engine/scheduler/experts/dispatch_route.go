package experts

import (
	"context"
	"strings"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/intent"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

func (dp *Dispatcher) ToolingDispatch(slug string) bool {
	if slug == "" || dp.c.Deps().Reg == nil {
		return false
	}
	e, ok := dp.c.Deps().Reg.Routing().BySlug(slug)
	return ok && e.RouteGroup == contract.RouteGroupTooling
}

// isChainAnchor 锚点是否为诊断链：以引擎链视图成员（含包声明链）为准，custom 前缀
// 兜底「已停用/未装载」链的判定（收口为引导话术而非裸路由）。classifyFor 直派分支、
// intent.ClassifyPinnedLayer 出域判定、updatePinned 锚点保持三处必须同语义（intent.go 注释
// 在案：曾只改一处被另一层抓回）。2026-10-01 215 实弹：包链（workflow/k8s-cluster-audit）
// 曾因只认 custom 前缀不进直派分支——链页「运行」按钮触发的会话被关键词劫去 patrol
// 且锚点被覆写、会话永久脱链。
func (dp *Dispatcher) IsChainAnchor(slug string) bool {
	return (dp.c.Deps().Chains != nil && dp.c.Deps().Chains[slug] != nil) || agents.ValidCustomChainSlug(slug)
}

// isChainInView 链视图成员判定本体。
func (dp *Dispatcher) IsChainInView(slug string) bool {
	return dp.c.Deps().Chains != nil && dp.c.Deps().Chains[slug] != nil
}

// classifyFor 会话感知分类：绑定专家的会话走粘性路径（硬规则→P0→粘性判定→出域全量链，
// spec 2026-09-13-expert-pinned-session §2），其余（含锚点为空白格）走全量决策链。
// clarify 挂起的确定性衔接在 HandleTask 中先于本方法处理——其直派优先于粘性。
func (dp *Dispatcher) ClassifyFor(ctx context.Context, sess *model.Session, input string, history string) contract.Decision {
	// 修复意图接力（批次一百五十）：诊断会话（粘性/集群/链锚点）续轮命中修复词族且
	// 上轮已出诊断结论时，改派 heal-plan 修复方案面（approval_subject，方案仍走审批闸）
	// ——粘性诊断专家 readonly 不出执行面，修复诉求此前只能拿到「建议文本」（215 实弹：
	// 106 会话「帮我修复一些」得到第二份诊断报告）。首轮不触发（诊断诉求的「修复」词
	// 不抢）；上轮无结论不触发（无据可修）。
	// 链出域口径成文（批次一百六十一追加四）：修复词=链出域第三形态（概念题/显式路由
	// 词之外的显式动作）——heal-plan route_keywords 为空表（修复词不入路由词表），链
	// 会话修复诉求若按既有出域口径只会滞留链重跑、再诊断一遍；接力改派优先于链重跑，
	// 锚点不覆写（updatePinned 链锚早退），trace 留痕与另两种逃逸同台可审。
	if history != "" && strings.TrimSpace(sess.FinalReport) != "" && intent.HasRepairCue(strings.ToLower(input)) {
		return contract.Decision{Target: "workflow/heal-plan", WantPlan: true,
			Reason: "修复意图接力：上轮诊断已出结论，改派修复方案面（方案仍走审批）", Source: "repair_handoff",
			Trace: []contract.TraceNode{{Layer: "dispatch", Label: "修复意图接力 → workflow/heal-plan",
				Hit: true, Winner: true, Target: "workflow/heal-plan",
				Detail: "上轮结论在案，修复词接力改派；链锚点会话=出域第三形态，锚点不覆写"}},
		}
	}
	if pinned := strings.TrimSpace(sess.PinnedExpert); pinned != "" {
		// 诊断链直派（spec 2026-09-18-chain-v2-workflow §4/§8；2026-10-01 扩到包链）：
		// 链不在路由表（可派发不可路由），ClassifyPinned 必然降级全量链——这里直接构造
		// pinned 决策。链被停用（不在 Chains 视图）→ 引导话术收口，不报错不裸派。
		if dp.IsChainAnchor(pinned) {
			if dp.c.Deps().Chains != nil && dp.c.Deps().Chains[pinned] != nil {
				// 出域改派（2026-09-28 拍板方案 B）：概念题与显式路由词逃逸链直派——落
				// 全量决策链（概念题守卫自答/专家路由命中），不再重跑整链烧 LLM；其余
				// 追问保持链语义（重跑整链）。锚点不覆写：逃逸轮不改变会话绑定，下一轮
				// 链相关追问仍回链（ClassifyPinned 对非名册 slug 必然降级全量链）。
				lower := strings.ToLower(strings.TrimSpace(input))
				// 路由词逃逸仅追问轮（history!=""）：首轮是运行按钮/告警链路由的显式分发，
				// 输入是链自己的载荷而非追问——「快速体检」含巡检专家 P1 词「体检」时若照
				// 逃逸，显式链运行被整单劫去别的对象（2026-10-01 215 实弹：快查链首轮被
				// 劫去全域巡检，2.14M tok 烧错对象，entry=chain+pinned=专家的僵尸态打穿
				// 链拓扑寻址，e2e P7 包链直派回归段即此形态）。概念题逃逸不分轮次：自答
				// 无派发副作用，两轮次都省整链 LLM。
				routeWord := history != "" && dp.c.Deps().Intent != nil && dp.c.Deps().Intent.HasExplicitRouteWord(lower)
				if !intent.ChainPinnedEscape(lower, routeWord) {
					return contract.Decision{Target: pinned, Reason: "会话绑定诊断链直派（零选路调用）", Source: "pinned"}
				}
			} else {
				return contract.Decision{Action: "chain_disabled", Reason: "绑定诊断链不存在或已停用", Source: "pinned"}
			}
		}
		// K8s 集群目标会话（2026-09-21）：所有采集/日志/状态诉求都应落在集群面
		//（k8sgpt 工具覆盖 logs/events/resources/analyze）——出域改派会让诉求空转到
		// 本地日志域，粘住不放。
		if sess.Cluster != "" {
			return contract.Decision{Target: pinned, Reason: "K8s 集群目标会话粘性直派", Source: "pinned"}
		}
		// 机器绑定会话首轮忠于绑定（A5 enrich 实弹修正）：alerts/automation 按规则指定
		// 执行者的会话，首轮直接粘性直派，不经出域关键词判定——告警文本天然含「告警/
		// CPU/内存」等 P1 强词，出域判定会把 enrich 会话整体打到诊断链（实证：探针
		// ClassifyPinned 对【外部告警】前缀必出域）。用户粘性会话不受影响，次轮起
		// 出域特性照常（话题漂移仍可换专家）。Source=pinned 与粘性直派同一台账形态
		//（A37 断言 intent_routed.source）。
		if history == "" && model.IsMachineCreator(sess.Creator) {
			return contract.Decision{Target: pinned, Reason: "机器绑定会话首轮粘性直派（enrich/enforce）", Source: "pinned"}
		}
		return dp.c.Deps().Intent.ClassifyPinned(ctx, input, pinned, history)
	}
	return dp.c.Deps().Intent.Classify(ctx, input, history)
}

// updatePinned 粘性锚点回写裁决：真专家 slug（非 self/websearch）→ 绑定；其余清空；
// clarify 反问轮不动（反问本身不改话题归属，下一轮消解落点经本方法自然回绑——含
// 消解目标被停用转引导话术时落 self 清空锚点，语义正确）；与现值相同不写库。
// 失败仅告警——锚点是优化不丢功能，下轮大不了重路由。
func (dp *Dispatcher) UpdatePinned(ctx context.Context, db *gorm.DB, sess *model.Session, dec contract.Decision) {
	// K8s 集群目标会话：锚点恒为绑定专家（k8s-health），路由结果不覆写——否则「捞 pod
	// 日志」类诉求出域后锚点漂到本地日志域，后续轮次全部在服务本机空转（2026-09-21
	// k8s 106 用户实测）。
	if sess.Cluster != "" {
		return
	}
	// 链会话锚点恒保持（2026-09-28 方案 B 收口；2026-10-01 扩到包链）：绑定对象是
	// 诊断链时，出域逃逸轮（概念题自答/路由词派专家）不覆写绑定——链是会话的持久
	// 身份，逃逸只是单轮绕行，下一轮链相关追问仍回链（此前概念题自答 Target=self
	// 清锚，会话永久脱离链）。
	if dp.IsChainAnchor(strings.TrimSpace(sess.PinnedExpert)) {
		return
	}
	if dec.Action == "clarify" {
		return
	}
	target := ""
	if dec.Target != contract.TargetSelf && dec.Target != contract.TargetWebSearch {
		target = dec.Target
	}
	if target == strings.TrimSpace(sess.PinnedExpert) {
		return
	}
	if err := repo.SetSessionPinned(ctx, db, sess.SessionID, target); err != nil {
		dp.c.Logf("session=%s 粘性锚点回写失败: %v", sess.SessionID, err)
	}
}
