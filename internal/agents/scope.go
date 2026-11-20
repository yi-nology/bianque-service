// 资产作用域（用户级可用面，批次六百二十六）：在全局启停之上再叠一层"本人禁用集"。
//
// 语义定案（spec docs/superpowers/specs/2026-11-20-per-user-asset-scope-design.md）：
//   - 只做减法：有效可用 = 全局启用 ∧ 未被管理员禁用 ∧ 未被本人禁用；
//   - 四维：包（派生到专家/技能/声明的 MCP）、专家、MCP server、技能；
//   - 仅真人交互会话生效：由服务层按 Session.Creator 解析后挂进轮次 ctx，
//     机器身份（automation/alerts/im/...）解析为空作用域，行为与从前一致。
//
// 本文件只承载**判定面类型与上下文携带**（叶子：不引 service/repo/conf）——
// 解析（读 DB、包展开、校验）在 internal/service/assetscope，执行判定在
// engine（调度器/意图/runner）。类型放 agents 是因为：它是"agent 资产"的可用性
// 事实，且 scheduler 与 runner 都要读它，而 runner 不能 import scheduler。
package agents

import (
	"context"
	"hash/fnv"
	"sort"
	"strconv"
	"strings"

	"github.com/oekit/pkg/contextx"
)

// AssetScope 单个用户的有效禁用集（已展开包级派生；nil=无作用域=全可用）。
//
// 四个 map 的值恒为 true（集合语义；false 不优雅，统一为"存在即禁用"）。
type AssetScope struct {
	// Packs 管理员/本人**直接**禁用的包（视图与事件用；判定已展开到下面三个集）。
	Packs map[string]bool
	// Experts 有效禁用专家（直接禁用 ∪ 禁用包内的专家）。
	Experts map[string]bool
	// Skills 有效禁用技能（直接禁用 ∪ 禁用包内的技能）。
	Skills map[string]bool
	// MCPs 有效禁用 MCP server（直接禁用 ∪ 禁用包声明的 server）。
	MCPs map[string]bool
}

// Empty 无任何禁用（nil 也视为空）。
func (s *AssetScope) Empty() bool {
	return s == nil || (len(s.Packs) == 0 && len(s.Experts) == 0 && len(s.Skills) == 0 && len(s.MCPs) == 0)
}

// ExpertDisabled 专家是否被本人作用域禁用（nil 安全）。
func (s *AssetScope) ExpertDisabled(slug string) bool {
	return s != nil && s.Experts[slug]
}

// SkillDisabled 技能是否被本人作用域禁用（nil 安全）。
func (s *AssetScope) SkillDisabled(name string) bool {
	return s != nil && s.Skills[name]
}

// MCPDisabled MCP server 是否被本人作用域禁用（nil 安全）。
//
// 集群变体（`<base>@<集群>`，批次三百四十）按**基名**判定：禁用 `k8sgpt` 必须
// 同时禁用 `k8sgpt@cluster-b`——否则"关掉这个 server"在绑定集群的会话里静默失效。
func (s *AssetScope) MCPDisabled(server string) bool {
	if s == nil || len(s.MCPs) == 0 {
		return false
	}
	if s.MCPs[server] {
		return true
	}
	if i := strings.Index(server, "@"); i > 0 {
		return s.MCPs[server[:i]]
	}
	return false
}

// Signature 作用域签名（意图 LLM 候选面缓存键）。
//
// 只有**专家集**影响路由候选面（技能/MCP 不进意图面），故签名只取有效专家集：
// 包禁用若未改变专家集（例如只关了纯技能包）不会让候选面无谓重建。
func (s *AssetScope) Signature() string {
	if s == nil || len(s.Experts) == 0 {
		return ""
	}
	keys := make([]string, 0, len(s.Experts))
	for k := range s.Experts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	h := fnv.New64a()
	for _, k := range keys {
		_, _ = h.Write([]byte(k))
		_, _ = h.Write([]byte{0})
	}
	return strconv.FormatUint(h.Sum64(), 16)
}

// assetScopeCtxKey 轮次 ctx 的作用域键（私有类型防碰撞）。
type assetScopeCtxKey struct{}

// WithAssetScope 把作用域挂进轮次 ctx（空作用域不挂——存量路径零开销）。
func WithAssetScope(ctx context.Context, s *AssetScope) context.Context {
	if s.Empty() {
		return ctx
	}
	return context.WithValue(ctx, assetScopeCtxKey{}, s)
}

// AssetScopeFrom 取轮次作用域（未挂/nil ctx ⇒ nil=全可用）。
//
// nil ctx 的兜底走 oekit/pkg/contextx.OrBackground（批次六百三十八收编）：
// 「nil ctx 视同 Background」是跨模块统一口径，本包不再自持一份 if ctx == nil。
func AssetScopeFrom(ctx context.Context) *AssetScope {
	s, _ := contextx.OrBackground(ctx).Value(assetScopeCtxKey{}).(*AssetScope)
	return s
}
