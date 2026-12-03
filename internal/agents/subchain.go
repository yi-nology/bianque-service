// 子链节点（M4-C）：链引用链的保存期校验。
//
// 与图内校验的分工：ValidateGraph 只看单图结构（节点字段/边/环/预算）；本文件处理
// **跨链**关系——四条阻断面全部在**保存期**拒绝（运行期另有守卫兜底）：
//  1. 自环：链直接引用自己；
//  2. 递归环：A→B→A（跨多个模板的链式引用环，运行期会无限嵌套）；
//  3. 深度超限：嵌套层数超过 GraphSubChainMaxDepth；
//  4. 未装配：引用的子链不在当前装配（只有启用/已发布的图模型链运行期可见——
//     引用一条跑不了的链必须在保存期显形，不能等运行时降级）。
//
// resolve 由服务层注入（包链 + 启用模板的已发布图），本包保持零 IO、可全量单测。
package agents

import (
	"fmt"
	"regexp"
	"strings"
)

// GraphSubChainMaxDepth 子链嵌套上限（含根图深度 0；超出即阻断）。
const GraphSubChainMaxDepth = 8

// chainRefSlugRe 子链引用 slug 形态：workflow/<seg>[/<seg>…]，段内小写字母数字与 ._-
// （包链如 workflow/kylin-insight；自定义链 workflow/custom/<name>）。
var chainRefSlugRe = regexp.MustCompile(`^workflow/[a-z0-9][a-z0-9._-]*(/[a-z0-9][a-z0-9._-]*)*$`)

// ValidChainRefSlug 子链引用 slug 是否合法。
func ValidChainRefSlug(slug string) bool { return chainRefSlugRe.MatchString(strings.TrimSpace(slug)) }

// ValidateChainRefs 跨链引用校验（保存期）。root 为待保存图；resolve 只应返回
// 运行期可见的**图模型**链（未启用/非图模型返回 false）。
func ValidateChainRefs(root *GraphDef, resolve func(slug string) (*GraphDef, bool), maxDepth int) []string {
	if root == nil {
		return nil
	}
	if maxDepth <= 0 {
		maxDepth = GraphSubChainMaxDepth
	}
	var probs []string
	var walk func(g *GraphDef, stack []string, depth int)
	walk = func(g *GraphDef, stack []string, depth int) {
		for _, n := range g.Nodes {
			if n.GraphNodeType() != GraphNodeChain {
				continue
			}
			slug := strings.TrimSpace(n.Chain)
			if slug == "" {
				continue // 必填性由节点字段校验报，不在跨链层重复
			}
			inStack := slug == g.Slug
			for _, s := range stack {
				if s == slug {
					inStack = true
					break
				}
			}
			if inStack {
				probs = append(probs, fmt.Sprintf("节点 %s: 子链递归环 %s",
					n.ID, strings.Join(append(append([]string{}, stack...), slug), " → ")))
				continue
			}
			if depth+1 > maxDepth {
				probs = append(probs, fmt.Sprintf("节点 %s: 子链嵌套深度超上限（%d 层）", n.ID, maxDepth))
				continue
			}
			child, ok := resolve(slug)
			if !ok || child == nil {
				probs = append(probs, fmt.Sprintf("节点 %s: 子链 %s 不在当前装配（仅启用/已发布的图模型链可被引用）", n.ID, slug))
				continue
			}
			walk(child, append(append([]string{}, stack...), slug), depth+1)
		}
	}
	stack := []string{}
	if root.Slug != "" {
		stack = append(stack, root.Slug)
	}
	walk(root, stack, 0)
	return probs
}
