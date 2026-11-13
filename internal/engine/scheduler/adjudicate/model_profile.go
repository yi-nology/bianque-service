package adjudicate

// 会话级选模悬空回落（批次二百五十二，spec 2026-10-09-dialog-zcode-alignment §3）：
// 会话存了 model_profile 但档案链已不在路由器快照（设置页删档/停用/摘密钥热换装）——
// 编排继续按平台角色路由跑（回落是设计行为，悬空不得炸会话），但必须显形：
// 静默换脑与 215「语义层静默关闭」同族教训（配置面变了而运行面无声=治理不可接受）。
// 轮级一条事件（HandleTask 入口判据），payload 带落回缺省链模型名便于对照。

import (
	"strings"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"

	"github.com/oagentkit/rag"
	"github.com/yi-nology/agent-harness/eventbus"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// 裁决面子结构（god object 分解 · 第 14 簇：adjudicator 3 方法 / 三文件）。
//
// judge.go（结论合议：LLM 只裁决、引擎侧全是硬防线）+ model_profile.go（选模悬空
// 显形）+ semantic.go（语义面装配）合为一簇：三者是编排里的「判定与装配」环节——
// 判断该不该合议、模型档案是否悬空、语义层是否可用。都是「读装配 → 判 → 留痕」形状。
// Core 裁决面向宿主的最小索取面（装配 + 日志 + 事件出口 + 编排引擎）。
//
// 编排引擎只经 contract.Flow 窄接口取——**不引具体类型**，否则本包与编排簇
// 互为类型引用会成 import 环（cluster 级强连通分量的破环点）。
type Core interface {
	contract.PublisherAware
	// Flow 编排引擎面（合议裁决要跑一个 agent 环节拿报告）。
	Flow() contract.Flow
}

type Adjudicator struct{ Core }

func New(c Core) *Adjudicator { return &Adjudicator{Core: c} }

// ── 宿主对外面：对外 API 与 flowCore 接口实现 ────────────────────────────

// ApplySemanticFace 治理覆盖热应用缝（批次二百；settings 侧经稳定的 *Scheduler 实例
// 调用——reload 换 Deps 不换实例，d() 即当前路由器，换装后重放不会落到旧路由器）。
// nil embedder=卸载语义面（旁路）。
func (a *Adjudicator) ApplySemanticFace(embedder rag.Embedder, minScore float64, queryInstr string) error {
	if r := a.Deps().Intent; r != nil {
		return r.SetSemanticFace(embedder, minScore, queryInstr)
	}
	return nil
}

// ModelProfileKnown 会话写面校验缝（批次二百五十二）：service.SessionSvc.WithModelProbe
// 经此装配——SetModel 校验与 HandleTask 运行期回落共用同一个 ModelProbe 单源，
// 不出现两套判据。probe 未接线（nil/测试直构）=放行不拦（校验从宽，悬空终由运行
// 期回落事件兜底）。
// CheckModelProfileFallback 轮级悬空检查+留痕。probe 未接线（nil）=静默——测试直构
// 与未配选模的环境零行为漂移；档案在册=零成本快路径。
func (a *Adjudicator) CheckModelProfileFallback(sess *model.Session) {
	profile := strings.TrimSpace(sess.ModelProfile)
	if profile == "" || a.Deps().ModelProbe == nil {
		return
	}
	known, fallback := a.Deps().ModelProbe(profile)
	if known {
		return
	}
	a.Logf("session=%s 选模档案 %q 悬空（档案删除/停用/密钥摘除/mock），本轮回落缺省链 %s",
		sess.SessionID, profile, fallback)
	a.Publisher().Pub(sess.SessionID, sess.CaseID, nil, eventbus.EventModelFallback, "warn", map[string]any{
		"profile": profile, "returned_model": fallback,
	})
}

func (a *Adjudicator) ModelProfileKnown(name string) bool {
	if a.Deps().ModelProbe == nil {
		return true
	}
	known, _ := a.Deps().ModelProbe(name)
	return known
}
