package chain

// 包启停 ↔ 链模板引用的一致性面（批次四百六十八）。
//
// # 缺口（2026-10-30 实弹，215 生产）
//
// 包级停用 = 加载期**整包跳过**（专家/技能/链/声明 server 一并消失）。
// 而链模板可以引用包里的专家 ⇒ 停用包 ⇒ 那些链的节点引用的专家**不再注册**
// ⇒ 运行期派发被 Guard 拒（reason=not_allowed）⇒ 链「跑不出专家」。
//
// 实弹形态：`chain-starter` 包被停用 ⇒ 其专家 `imports/starter-analyst` 不注册
// ⇒ `workflow/custom/host-patrol` 的节点引用它 ⇒ 该链瘫；且当时（修复前）
// 故障域放大成**全体**自定义链一起瘫。
//
// 此前**零告警**：包停用与链引用之间没有一致性校验 ⇒ 直到运行期才爆出来。
//
// # 本文件提供两个面
//
//   - `PackDisableImpact`：**停用前**判定（插件面用）——停用会被哪些链打断；
//   - `StaleChainImpacts`：**存量体检**（只读查询面用）——当前哪些已启用的链
//     引用了**未注册**的专家（包被停用/专家下线 ⇒ 链已瘫但没人知道）。
//
// # 为什么用注册表的 PackOf 反查「本包提供哪些专家」
//
// 注册表**就是装载结果的事实**（包目录/pack.yaml 可能有出入：文件在但没装载、
// 装载了但被跳过）。且 PackOf 只对**已注册**的专家有效 ⇒ 判定必须在停用**之前**
// 做（停用后该包专家已不在注册表 ⇒ 查不到 ⇒ 存量体检正好用它反查）。

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// StaleChainImpact 一条「引用了未注册专家」的已启用链（存量体检的输出项）。
type StaleChainImpact struct {
	// Slug 链模板 slug。
	Slug string `json:"slug"`
	// Name 链模板人读名。
	Name string `json:"name"`
	// MissingExperts 该链引用但**未注册**的专家（停用包/已下线专家）。
	MissingExperts []string `json:"missing_experts"`
}

// PackDisableImpact 停用某包会打断哪些已启用的链（停用前的判定）。
//
// 返回每个受影响链的可读描述行（形如
// `workflow/custom/host-patrol（引用 imports/starter-analyst）`）。
// 空 = 无影响，可安全停用。
//
// ⚠️ 必须在**停用之前**调用（PackOf 只认已注册的专家）。
func (s *ChainSvc) PackDisableImpact(ctx context.Context, packName string) []string {
	if s.packOf == nil {
		return nil // 判定面未装配（直构单测 / 未装配判据面的部署）：不检查
	}
	rows, err := repo.ListEnabledChainTemplates(ctx, s.db)
	if err != nil {
		return nil
	}
	var out []string
	for _, row := range rows {
		def, err := ParseChainSpec(row.Slug, row.Spec)
		if err != nil {
			continue // 坏链不参与判定（它自己已经跑不了，不叠加噪声）
		}
		hit := s.expertsOfPack(def, packName)
		if len(hit) == 0 {
			continue
		}
		sort.Strings(hit)
		out = append(out, fmt.Sprintf("%s（引用 %s）", row.Slug, strings.Join(hit, "、")))
	}
	sort.Strings(out)
	return out
}

// StaleChainImpacts 存量体检：当前**已启用**但引用了**未注册专家**的链。
//
// 这是「停用包 ⇒ 链瘫」的事后可见面：包停了、链还 enabled、运行期会瘫，
// 但**没有任何告警**（此前完全静默）。体检把它显性化出来 ⇒ 管理员能看见
// 该先处理哪几条链。
//
// 判据与运行期一致：专家**未注册**（包未加载/已停用/已下线）⇒ 该链的节点
// 派发必被 Guard 拒（reason=not_allowed）。
func (s *ChainSvc) StaleChainImpacts(ctx context.Context) ([]StaleChainImpact, error) {
	rows, err := repo.ListEnabledChainTemplates(ctx, s.db)
	if err != nil {
		return nil, err
	}
	out := make([]StaleChainImpact, 0)
	for _, row := range rows {
		def, err := ParseChainSpec(row.Slug, row.Spec)
		if err != nil {
			continue // 坏链跳过（解析失败本身是另一类问题）
		}
		missing := s.missingExperts(def)
		if len(missing) == 0 {
			continue
		}
		sort.Strings(missing)
		out = append(out, StaleChainImpact{
			Slug: row.Slug, Name: row.Name, MissingExperts: missing,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Slug < out[j].Slug })
	return out, nil
}

// expertsOfPack 链引用到的、**属于指定包**的专家（去重）。
func (s *ChainSvc) expertsOfPack(def *agents.ChainDef, packName string) []string {
	if def == nil || s.packOf == nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	agents.WalkChainNodes(def, func(v agents.ChainNodeView) {
		if v.Type != "agent" || v.Agent == "" || seen[v.Agent] {
			return
		}
		if s.packOf(v.Agent) != packName {
			return
		}
		seen[v.Agent] = true
		out = append(out, v.Agent)
	})
	return out
}

// missingExperts 链引用但**未注册**的专家（去重）。
//
// ⚠️ 判据与运行期 Guard 一致：未注册 ⇒ 派发被拒（reason=not_allowed）。
func (s *ChainSvc) missingExperts(def *agents.ChainDef) []string {
	if def == nil || s.registered == nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	agents.WalkChainNodes(def, func(v agents.ChainNodeView) {
		if v.Type != "agent" || v.Agent == "" || seen[v.Agent] {
			return
		}
		if s.registered(v.Agent) {
			return
		}
		seen[v.Agent] = true
		out = append(out, v.Agent)
	})
	return out
}
