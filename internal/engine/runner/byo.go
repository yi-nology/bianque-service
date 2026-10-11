package runner

// 用户自带 LLM 端点（批次二百五十七，spec 2026-10-09-dialog-zcode-alignment §6
// 「端点/凭证归属」挂账清偿）：会话 model_profile 值带 "cred:" 前缀=引用 llm_api
// 类型凭证实例（自带 OpenAI 兼容端点），执行期经组合根注入的解析缝取
// base_url/api_key/model 现场装链（llm.BYOCache 按「凭证名@更新位点@字段摘要」
// 去重——轮换密钥键变重装，TTL 惰性回收删除条目）。
// 依赖方向纪律：resolver 闭包在组合根 run.go（engine 不 import credentials——
// 同 http_query 打法）；judge 治理链不受用户选模劫持；解析/装配失败=保持平台
// 缺省链行为（Resolve 对未装档案本就回落，悬空不炸轮次——252 同哲学）+warn 留痕缝。

import (
	"context"
	"strings"

	einomodel "github.com/cloudwego/eino/components/model"

	"git.enjoye.top/enjoydream/bianque/internal/llm"
)

// BYOSpec 解析缝返回：Key=缓存键（含凭证生效内容摘要，「内容变键必变」由调用侧
// 保证），Spec=端点/密钥/模型全量档位。
type BYOSpec struct {
	Key  string
	Spec llm.RoleSpec
}

// BYOResolver 凭证解析缝（组合根注入）：credName=凭证实例名，sessionID=归属会话
// （user/team 作用域使用闸在缝内判——CredentialUsageAllowed 单源同 http_query）。
// 凭证缺失/停用/类型不符/无权/字段不可用/出站守卫拒绝一律返回 error（调用侧
// 保持平台缺省链并留痕）。
type BYOResolver func(ctx context.Context, credName, sessionID string) (BYOSpec, error)

type byoState struct {
	resolve BYOResolver
	cache   *llm.BYOCache
	warn    func(format string, args ...any) // 装配失败留痕缝（组合根注日志；nil=静默）
}

// WithBYO 注入自带端点面（组合根装配）；resolver=nil=整面关闭（cred: 档案由
// Resolve 悬空回落缺省链），cache=nil 同样视为未启用。
func (r *Runner) WithBYO(resolver BYOResolver, cache *llm.BYOCache, warn func(format string, args ...any)) *Runner {
	if resolver == nil || cache == nil {
		return r
	}
	r.byo = &byoState{resolve: resolver, cache: cache, warn: warn}
	return r
}

// resolveModelChain 会话级选链（P2-4 思考档+批次二百五十二档案+批次二百五十七自带
// 端点）：cred: 前缀=执行期经解析缝装链（judge 治理链除外——合议不随选模漂移；
// 解析/装配失败=留痕后走缺省路径，悬空不炸轮次同 252 哲学）；其余=路由器
// Resolve（档案链优先 / off=快档 / on=深度档 / auto=前缀路由）。返回 (model, name,
// window) 驱动调用与归因同链；window=该链上下文窗口元数据（批三百零二，压力计按
// 实际路由取窗；0=未设回落 conf 平台值）。
func (r *Runner) resolveModelChain(ctx context.Context, slug, thinking, profile, sessionID string) (einomodel.BaseChatModel, string, int) {
	if strings.HasPrefix(profile, llm.CredProfilePrefix) && r.byo != nil && slug != llm.JudgeSlug {
		credName := strings.TrimPrefix(profile, llm.CredProfilePrefix)
		spec, rerr := r.byo.resolve(ctx, credName, sessionID)
		if rerr == nil {
			if m, name, cerr := r.byo.cache.Chain(ctx, spec.Key, spec.Spec); cerr == nil {
				return m, name, spec.Spec.ContextTokens
			} else if r.byo.warn != nil {
				r.byo.warn("自带端点凭证 %q 链装配失败（会话 %s）: %v——本轮保持平台缺省链", credName, sessionID, cerr)
			}
		} else if r.byo.warn != nil {
			r.byo.warn("自带端点凭证 %q 解析失败（会话 %s）: %v——本轮保持平台缺省链", credName, sessionID, rerr)
		}
	}
	m, name := r.models.Resolve(slug, thinking, profile)
	return m, name, r.models.WindowFor(slug, thinking, profile)
}
