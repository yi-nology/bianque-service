package scheduler

// 批720 B 面：session 绑定面校验下沉引擎。原 session_svc.ValidateExpertSlug
// 直接读 sched.Deps().Reg/Plug/Chains——service 层穿透 engine 内脏（名册/插拔/
// 链视图的持有者是引擎，校验就该问引擎）；本文件把判定收进引擎，service 只做
// 服务面包装（nil 闸 + plain error → 4xx 翻译，文案逐字保留——契约测试按文案断言）。

import (
	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

// ValidateExpertSlug 专家 slug 可绑定性校验（引擎视图权威判定；plain error）。
//
// 判定序（与原 session 版逐字同构，文案一字不改）：
//  1. 空 slug 放行（无绑定语义）；
//  2. 链视图成员 ∪ custom 前缀 → 链档：视图成员即放行，custom 前缀但视图无行
//     =不存在/已停用；
//  3. 名册未装配 / slug 未知 / stub 占位 → 逐层拒绝；
//  4. 全局插拔（页面启停）关闭 → 已停用。
func (s *Scheduler) ValidateExpertSlug(slug string) error {
	if slug == "" {
		return nil
	}
	dp := s.Deps()
	if (dp.Chains != nil && dp.Chains[slug] != nil) || agents.ValidCustomChainSlug(slug) {
		// 绑定对象是诊断链（custom 前缀或链视图成员——含包声明链，2026-10-01 与
		// classifyFor 直派判定同语义化）；不在视图=不存在/停用。
		if dp.Chains == nil || dp.Chains[slug] == nil {
			return ekiterrors.Newf("chain slug %q 不存在或已停用", slug)
		}
		return nil
	}
	if dp.Reg == nil {
		return ekiterrors.New("专家名册未装配，不可绑定专家")
	}
	def, ok := dp.Reg.Get(slug)
	if !ok {
		return ekiterrors.Newf("expert_slug 未知: %q（未注册专家）", slug)
	}
	if def.Kind == agents.KindStub {
		return ekiterrors.Newf("expert_slug %q 是 stub 占位，不可绑定", slug)
	}
	if !dp.Plug.Enabled(slug) {
		return ekiterrors.Newf("expert_slug %q 已停用，请启用后再绑定", slug)
	}
	return nil
}

// HasChainSlug slug 是否链视图成员（ValidateExpertSlugFor 的团队闸前置：非链
// slug 不设团队闸；链档 DB 行与团队判定归 service，引擎只答「是不是链」）。
func (s *Scheduler) HasChainSlug(slug string) bool {
	dp := s.Deps()
	return dp.Chains != nil && dp.Chains[slug] != nil
}
