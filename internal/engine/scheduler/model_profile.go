package scheduler

// 会话级选模悬空回落（批次二百五十二，spec 2026-10-09-dialog-zcode-alignment §3）：
// 会话存了 model_profile 但档案链已不在路由器快照（设置页删档/停用/摘密钥热换装）——
// 编排继续按平台角色路由跑（回落是设计行为，悬空不得炸会话），但必须显形：
// 静默换脑与 215「语义层静默关闭」同族教训（配置面变了而运行面无声=治理不可接受）。
// 轮级一条事件（HandleTask 入口判据），payload 带落回缺省链模型名便于对照。

import (
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"strings"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/oagentkit/rag"
	"github.com/yi-nology/agent-harness/eventbus"
)

// 裁决面子结构（god object 分解 · 第 14 簇：adjudicator 3 方法 / 三文件）。
//
// judge.go（结论合议：LLM 只裁决、引擎侧全是硬防线）+ model_profile.go（选模悬空
// 显形）+ semantic.go（语义面装配）合为一簇：三者是编排里的「判定与装配」环节——
// 判断该不该合议、模型档案是否悬空、语义层是否可用。都是「读装配 → 判 → 留痕」形状。
type adjudicateCore interface {
	d() *Deps
	flow() *flowEngine
	logf(format string, args ...any)
	Publisher() contract.Publisher
}

type adjudicator struct{ adjudicateCore }

func newAdjudicator(c adjudicateCore) *adjudicator { return &adjudicator{adjudicateCore: c} }

// adjudicate 惰性访问器：零值 Scheduler 也可用（sync.Once 零值即就绪）。
func (s *Scheduler) adjudicate() *adjudicator {
	s.ajOnce.Do(func() { s.aj = newAdjudicator(s) })
	return s.aj
}

// ── 宿主对外面：对外 API 与 flowCore 接口实现 ────────────────────────────

// ModelProfileKnown 模型档案是否在路由器快照内（对外只读查询）。
func (s *Scheduler) ModelProfileKnown(name string) bool {
	return s.adjudicate().modelProfileKnown(name)
}

// ApplySemanticFace 治理覆盖热应用缝（批次二百；settings 侧经稳定的 *Scheduler 实例
// 调用——reload 换 Deps 不换实例，d() 即当前路由器，换装后重放不会落到旧路由器）。
// nil embedder=卸载语义面（旁路）。
func (a *adjudicator) applySemanticFace(embedder rag.Embedder, minScore float64, queryInstr string) error {
	if r := a.d().Intent; r != nil {
		return r.SetSemanticFace(embedder, minScore, queryInstr)
	}
	return nil
}

// ApplySemanticFace 语义面装配（对外 API：意图语义层按需热装）。
func (s *Scheduler) ApplySemanticFace(embedder rag.Embedder, minScore float64, queryInstr string) error {
	return s.adjudicate().applySemanticFace(embedder, minScore, queryInstr)
}

// ModelProfileKnown 会话写面校验缝（批次二百五十二）：service.SessionSvc.WithModelProbe
// 经此装配——SetModel 校验与 HandleTask 运行期回落共用同一个 ModelProbe 单源，
// 不出现两套判据。probe 未接线（nil/测试直构）=放行不拦（校验从宽，悬空终由运行
// 期回落事件兜底）。
// checkModelProfileFallback 轮级悬空检查+留痕。probe 未接线（nil）=静默——测试直构
// 与未配选模的环境零行为漂移；档案在册=零成本快路径。
func (a *adjudicator) checkModelProfileFallback(sess *model.Session) {
	profile := strings.TrimSpace(sess.ModelProfile)
	if profile == "" || a.d().ModelProbe == nil {
		return
	}
	known, fallback := a.d().ModelProbe(profile)
	if known {
		return
	}
	a.logf("session=%s 选模档案 %q 悬空（档案删除/停用/密钥摘除/mock），本轮回落缺省链 %s",
		sess.SessionID, profile, fallback)
	a.Publisher().Pub(sess.SessionID, sess.CaseID, nil, eventbus.EventModelFallback, "warn", map[string]any{
		"profile": profile, "returned_model": fallback,
	})
}

func (a *adjudicator) modelProfileKnown(name string) bool {
	if a.d().ModelProbe == nil {
		return true
	}
	known, _ := a.d().ModelProbe(name)
	return known
}
