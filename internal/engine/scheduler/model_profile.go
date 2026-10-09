package scheduler

// 会话级选模悬空回落（批次二百五十二，spec 2026-10-09-dialog-zcode-alignment §3）：
// 会话存了 model_profile 但档案链已不在路由器快照（设置页删档/停用/摘密钥热换装）——
// 编排继续按平台角色路由跑（回落是设计行为，悬空不得炸会话），但必须显形：
// 静默换脑与 215「语义层静默关闭」同族教训（配置面变了而运行面无声=治理不可接受）。
// 轮级一条事件（HandleTask 入口判据），payload 带落回缺省链模型名便于对照。

import (
	"strings"

	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// checkModelProfileFallback 轮级悬空检查+留痕。probe 未接线（nil）=静默——测试直构
// 与未配选模的环境零行为漂移；档案在册=零成本快路径。
func (s *Scheduler) checkModelProfileFallback(sess *model.Session) {
	profile := strings.TrimSpace(sess.ModelProfile)
	if profile == "" || s.d().ModelProbe == nil {
		return
	}
	known, fallback := s.d().ModelProbe(profile)
	if known {
		return
	}
	s.logf("session=%s 选模档案 %q 悬空（档案删除/停用/密钥摘除/mock），本轮回落缺省链 %s",
		sess.SessionID, profile, fallback)
	s.pub(sess.SessionID, sess.CaseID, nil, eventbus.EventModelFallback, "warn", map[string]any{
		"profile": profile, "returned_model": fallback,
	})
}

// ModelProfileKnown 会话写面校验缝（批次二百五十二）：service.SessionSvc.WithModelProbe
// 经此装配——SetModel 校验与 HandleTask 运行期回落共用同一个 ModelProbe 单源，
// 不出现两套判据。probe 未接线（nil/测试直构）=放行不拦（校验从宽，悬空终由运行
// 期回落事件兜底）。
func (s *Scheduler) ModelProfileKnown(name string) bool {
	if s.d().ModelProbe == nil {
		return true
	}
	known, _ := s.d().ModelProbe(name)
	return known
}
