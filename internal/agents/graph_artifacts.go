// 产物声明 / 依赖门（M4-D）：键形态校验 + 图内「依赖门可满足」静态判定。
//
// 语义（与宿主链产物声明表 bq_chain_artifact_decl 对应）：
//   - produces：节点**成功后**登记的产物键（同会话一键一行，幂等覆盖）；
//   - needs：节点**启动前**必须存在的键（来源=同会话声明 ∪ bq_artifact.Title）。
//     缺失 ⇒ 节点不启动（按错误策略处置），事件带 missing 清单。
//
// 静态判定只做一件可机械判的事：若某 need 的**图内产者存在**，则产者必须在该节点
// 的祖先闭包里——否则依赖门永不满足（边序保证不了，等运行时才失败是配置事故）。
// need 在图中无产者 ⇒ 视为外部产物（会话既有 artifact），不阻断保存。
package agents

import (
	"fmt"
	"regexp"
	"strings"
)

// ArtifactKeyRe 产物键形态：字母数字起头，允许 . _ / -，1~64 字符。
var ArtifactKeyRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,63}$`)

// validateArtifactKeys 单节点的产物键形态/去重（文案与前端镜像）。
func validateArtifactKeys(n GraphNode, at string) []string {
	var probs []string
	check := func(kind string, keys []string) {
		seen := map[string]bool{}
		for _, k := range keys {
			k = strings.TrimSpace(k)
			if k == "" {
				probs = append(probs, fmt.Sprintf("%s: %s 含空键", at, kind))
				continue
			}
			if !ArtifactKeyRe.MatchString(k) {
				probs = append(probs, fmt.Sprintf("%s: %s 键 %q 非法（字母数字起头，允许 . _ / -，≤64）", at, kind, k))
			}
			if seen[k] {
				probs = append(probs, fmt.Sprintf("%s: %s 键 %q 重复", at, kind, k))
			}
			seen[k] = true
		}
	}
	check("produces", n.Produces)
	check("needs", n.Needs)
	return probs
}

// validateArtifactGraph 图级产物依赖门静态判定（见文件头）。byID 已由调用方建好。
func validateArtifactGraph(g *GraphDef, byID map[string]GraphNode) []string {
	var probs []string
	// 反向邻接（任意端口都构成先后关系）。
	preds := map[string][]string{}
	for _, e := range g.Edges {
		if _, ok := byID[e.From]; !ok {
			continue
		}
		if _, ok := byID[e.To]; !ok {
			continue
		}
		preds[e.To] = append(preds[e.To], e.From)
	}
	ancestors := func(id string) map[string]bool {
		out := map[string]bool{}
		stack := append([]string(nil), preds[id]...)
		for len(stack) > 0 {
			cur := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if out[cur] || cur == id {
				continue
			}
			out[cur] = true
			stack = append(stack, preds[cur]...)
		}
		return out
	}
	// 键 → 图内产者节点集。
	producers := map[string]map[string]bool{}
	for _, n := range byID {
		for _, k := range n.Produces {
			k = strings.TrimSpace(k)
			if k == "" {
				continue
			}
			if producers[k] == nil {
				producers[k] = map[string]bool{}
			}
			producers[k][n.ID] = true
		}
	}
	for i, n := range g.Nodes {
		at := fmt.Sprintf("nodes[%d](%s)", i, n.ID)
		if len(n.Needs) == 0 {
			continue
		}
		anc := ancestors(n.ID)
		for _, k := range n.Needs {
			k = strings.TrimSpace(k)
			if k == "" {
				continue
			}
			ps := producers[k]
			if len(ps) == 0 {
				continue // 外部产物（会话既有 artifact），运行时判定
			}
			ok := false
			for pid := range ps {
				if pid != n.ID && anc[pid] {
					ok = true
					break
				}
			}
			if !ok {
				probs = append(probs, fmt.Sprintf("%s: 依赖产物 %q 的图内产者不在上游（依赖门永不满足）", at, k))
			}
		}
	}
	return probs
}
