package agents

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	ptrx "github.com/oekit/pkg/ptrx"
	slicex "github.com/oekit/pkg/slicex"
	ekitstringx "github.com/oekit/pkg/stringx"

	akskill "github.com/oagentkit/skillkit/skill"
	skill "github.com/oagentkit/skillkit/skill"
)

// 诊断链 v2 校验（spec 2026-09-18-chain-v2-workflow §3）：节点五类、分支深度一层、
// 扁平节点预算、slug 规则。加载期（包链）/保存期（控制台模板）共用同一套规则——
// 两源一条法律，漂移无处藏身。
const ChainNodeMax = 12

var customChainSlugRe = regexp.MustCompile(`^workflow/custom/[a-z0-9-]+$`)

// ValidCustomChainSlug 控制台自定义链的 slug 规则（workflow/ 命名空间的 custom 二段）。
func ValidCustomChainSlug(slug string) bool { return customChainSlugRe.MatchString(slug) }

// ChainStepType 归一节点类型（type 缺省 agent，v1 兼容的关键）。
func ChainStepType(s ChainStep) string {
	if s.Type == "" {
		return "agent"
	}
	return s.Type
}

// FlattenChainSteps 扁平节点总数（condition 分支与 parallel 分支内均计入）。
func FlattenChainSteps(steps []ChainStep) int {
	n := 0
	for _, s := range steps {
		n++
		switch ChainStepType(s) {
		case "condition":
			n += FlattenChainSteps(s.Then) + FlattenChainSteps(s.Else)
		case "parallel":
			for _, br := range s.Branches {
				n += FlattenChainSteps(br.Steps)
			}
		}
	}
	return n
}

// ValidateChainSteps v2 全量校验，返回问题清单（空=合法）。清单式失败给控制台逐条回显。
// 分支嵌套自二期三批解禁（spec §15.2）：condition 分支内可再放 condition，深度不显式限
// ——扁平预算是自然上界；并行分支内仍仅 agent/tool（治理与判定节点必须串行，§15.1）。
func ValidateChainSteps(slug string, steps []ChainStep) []string {
	var probs []string
	var walk func(ss []ChainStep, path string)
	walk = func(ss []ChainStep, path string) {
		for i, s := range ss {
			at := fmt.Sprintf("%ssteps[%d]", path, i)
			if ChainStepType(s) != "agent" && s.Skill != nil {
				probs = append(probs, at+": skill 仅 agent 节点支持（钉扎技能须有执行者）")
			}
			switch ChainStepType(s) {
			case "agent":
				if s.Agent == "" {
					probs = append(probs, at+": agent 节点缺 agent")
				} else if strings.HasPrefix(s.Agent, "workflow/") || s.Agent == "ops-scheduler" {
					probs = append(probs, at+": 链步骤只能是叶子专家（禁 engine/workflow/ 前缀，治理闭环由平台衔接）")
				}
				// 钉技能时 instruction 可留空（技能即指令）；未钉则必填（文案与前端镜像逐字对齐）。
				if s.Instruction == "" && s.Skill == nil {
					probs = append(probs, at+": agent 节点缺 instruction")
				}
				if s.Skill != nil && s.Skill.Name == "" {
					probs = append(probs, at+": agent 节点 skill 缺 name")
				}
			case "tool":
				if s.Tool == "" {
					probs = append(probs, at+": tool 节点缺 tool（MCP 工具真名）")
				}
			case "condition":
				if s.When == nil {
					probs = append(probs, at+": condition 缺 when")
				} else if p := ValidateChainWhen(*s.When); p != "" {
					probs = append(probs, at+": "+p)
				}
				if len(s.Then) == 0 {
					probs = append(probs, at+": condition 缺 then（至少一条命中路径）")
				}
				walk(s.Then, at+".")
				walk(s.Else, at+".")
			case "approval":
				if s.Prompt == "" {
					probs = append(probs, at+": approval 缺 prompt（闸门问语）")
				}
			case "notify":
				if s.Message == "" {
					probs = append(probs, at+": notify 缺 message")
				}
			case "execute":
				// 预置处置（spec §14）：理由与命令必填；总闸在 conf（chain.allow_execute 缺省
				// 关），黑名单/主机/可执行形态在执行期逐条过——这里只把门 DSL 完整性。
				if strings.TrimSpace(s.Reason) == "" {
					probs = append(probs, at+": execute 缺 reason（处置理由，审批卡/审计人读）")
				}
				if len(s.Steps) == 0 {
					probs = append(probs, at+": execute 缺 steps（预置命令至少一条）")
				}
				for j, cmd := range s.Steps {
					if strings.TrimSpace(cmd) == "" {
						probs = append(probs, fmt.Sprintf("%s: steps[%d] 为空命令", at, j))
					}
				}
			case "parallel":
				// 并行子图（spec §15.1）：≥2 分支；分支内线性 agent/tool——condition/治理
				// 节点进并行会造成并发审批与并发判定，治理不可接受，一律拒绝。
				if len(s.Branches) < 2 {
					probs = append(probs, at+": parallel 至少两个分支")
				}
				for bi, br := range s.Branches {
					for si, bs := range br.Steps {
						t := ChainStepType(bs)
						if t != "agent" && t != "tool" {
							probs = append(probs, fmt.Sprintf("%s.branches[%d].steps[%d]: 并行分支内仅允许 agent/tool（%q 须串行）", at, bi, si, t))
						}
					}
				}
			default:
				probs = append(probs, fmt.Sprintf("%s: 非法节点类型 %q（agent|tool|condition|approval|notify|execute|parallel）", at, s.Type))
			}
		}
	}
	walk(steps, "")
	if n := FlattenChainSteps(steps); n > ChainNodeMax {
		probs = append(probs, fmt.Sprintf("扁平节点总数 %d 超上限 %d", n, ChainNodeMax))
	}
	return probs
}

// ValidateChainWhen 条件判定域合法性（v2 树模型与 v3 图模型共用一条法律）。
func ValidateChainWhen(w ChainWhen) string {
	switch w.Field {
	case "confidence":
		switch w.Op {
		case "eq", "ne", "in":
		default:
			return "confidence 只支持 eq/ne/in"
		}
	case "has_exec_advice":
		if w.Op != "eq" {
			return "has_exec_advice 只支持 eq（value true/false）"
		}
	case "keyword":
		if w.Op != "contains" {
			return "keyword 只支持 contains（value 字符串列表）"
		}
	default:
		return fmt.Sprintf("非法 when.field %q（confidence|has_exec_advice|keyword）", w.Field)
	}
	return ""
}

// skillRefProblem 技能引用的满足判定（存在 + 版本区间）——**判定面单源**。
//
// 链钉扎（ChainSkillProblem）与包级依赖（PackSkillDepProblem）共用它——
// 两者的判据本就同款（技能在不在、版本区间满不满足），只是措辞的语境不同。
// notFoundMsg 由调用方给（"钉扎技能 X 不存在" vs "技能 X 不存在"）。
func skillRefProblem(lib *akskill.Library, ref skill.Decl, notFoundMsg string) string {
	if lib == nil || ref.Name == "" {
		return ""
	}
	if !lib.Has(ref.Name) {
		return notFoundMsg
	}
	if ref.Version != "" {
		v := lib.Describe(ref.Name).Version
		if ok, err := akskill.VersionInRange(v, ref.Version); err != nil || !ok {
			return fmt.Sprintf("技能 %s 版本 %s 不满足声明区间 %q", ref.Name, v, ref.Version)
		}
	}
	return ""
}

// PackSkillDepProblem 包级技能依赖的满足判定（批次四百四十二：装包前置校验）。
//
// 返回问题描述（空 = 满足）。与 ChainSkillProblem 共用同一套判定（skillRefProblem），
// 只是措辞是「依赖」语境——**判据单源，措辞分层**。
func PackSkillDepProblem(lib *akskill.Library, ref skill.Decl) string {
	return skillRefProblem(lib, ref, fmt.Sprintf("技能 %s 不存在（未安装或已下线）", ref.Name))
}

// ChainSkillProblem 链钉技能单条裁定（spec 2026-09-30-chain-skill-pin §2.2）：技能库
// 存在性/版本区间=error 级（阻断文案）；attached 为步骤专家的有效技能名集（nil=跳过
// 挂摘检查）。未挂=⚠ 前缀建议级（调用方按 ⚠ 前缀约定过滤阻断——与 tool 节点存在性
// 警告同法）。包链装载与自定义链保存两调用点共用本裁定，两源一条法律。
func ChainSkillProblem(lib *akskill.Library, attached []string, ref skill.Decl) string {
	p := skillRefProblem(lib, ref, fmt.Sprintf("钉扎技能 %s 不存在（包未加载或已下线）", ref.Name))
	if p == "" && attached != nil && !slicex.Contains(attached, ref.Name) {
		return "⚠ 钉扎技能 " + ref.Name + " 未挂在该专家技能集（本步仍会注入执行，建议挂摘对齐）"
	}
	return p
}

// WalkChainSteps 先序遍历全部节点（含 condition 分支与 parallel 分支内）；校验/注册检查
// 与引擎统计共用同一走法。
func WalkChainSteps(steps []ChainStep, fn func(ChainStep)) {
	for _, s := range steps {
		fn(s)
		switch ChainStepType(s) {
		case "condition":
			WalkChainSteps(s.Then, fn)
			WalkChainSteps(s.Else, fn)
		case "parallel":
			for _, br := range s.Branches {
				WalkChainSteps(br.Steps, fn)
			}
		}
	}
}

// ChainTopDef 由链 def 合成链顶 AgentDef（spec §4）：kind=engine 不经 LLM，派发边=
// 全部步骤叶子专家 + verdict-judge（照 autoGrantVerdictJudge 先例）。仅喂 Guard——
// 不进路由表、不进专家名册页（路由表/名册读原始 Registry，不受克隆体影响）。
func ChainTopDef(def *ChainDef) *AgentDef {
	edges := map[string]bool{}
	top := &AgentDef{
		Slug:      def.Slug,
		Name:      ekitstringx.TakeOne(def.Name, def.Slug),
		Layer:     "flow",
		Kind:      KindEngine,
		Pluggable: ptrx.Of(true),
		baseDir:   def.Dir,
	}
	WalkChainNodes(def, func(v ChainNodeView) {
		if v.Type == "agent" && v.Agent != "" {
			edges[v.Agent] = true
		}
	})
	edges[JudgeWorkflowSlug] = true
	for slug := range edges {
		top.DispatchAllow = append(top.DispatchAllow, slug)
	}
	slices.Sort(top.DispatchAllow)
	return top
}

// CustomChainRouteEntry 自定义链的路由条目（spec §13.1 路由词表并入）：与 packs.go
// 「链→条目」同源字段（pack=custom，启用期与全局词表做同层冲突/跨层警告纪律）。
func CustomChainRouteEntry(ch *ChainDef) *RouteEntry {
	return &RouteEntry{
		Slug:          ch.Slug,
		RoutePriority: ch.RoutePriority,
		RouteGroup:    ch.RouteGroup,
		RouteKeywords: ch.RouteKeywords,
		Symptoms:      ch.Symptoms,
		RouteDesc:     ch.RouteDesc,
		pack:          "custom",
	}
}

// MergeChainDefs 引擎视图 Chains 合并（包链 + 控制台自定义链）：同名冲突**包链优先**
// （平台链是规范面，custom 拒绝同名由服务层保存期把门，这里再兜一道）。返回新 map，
// 不改两个入参——调用方（快照装配）持有其一。
func MergeChainDefs(pack, custom map[string]*ChainDef) map[string]*ChainDef {
	if len(custom) == 0 {
		return pack
	}
	out := make(map[string]*ChainDef, len(pack)+len(custom))
	maps.Copy(out, pack)
	for slug, def := range custom {
		if _, taken := out[slug]; !taken {
			out[slug] = def
		}
	}
	return out
}

// SplitChainToolRef "server.tool" → (server, tool)；取**首个点**分段——
// conf mcp.servers 键与工具真名的现有命名下，工具真名不含点。
//
// 为什么在 agents 包（链编目域）：链的 tool 节点用 "server.tool" 引用工具，
// **控制台侧（编辑器「试调」按钮，service/chain）与执行侧（engine 的链执行器）
// 都要解析它**——此前两份实现分处服务层与引擎层，改格式要改两处，
// 漏一处即「编辑器能试调、执行器却找不到工具」。
func SplitChainToolRef(ref string) (server, name string, ok bool) {
	i := strings.Index(ref, ".")
	if i <= 0 || i == len(ref)-1 {
		return "", "", false
	}
	return ref[:i], ref[i+1:], true
}
