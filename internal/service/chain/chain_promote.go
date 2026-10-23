// 会话→工作流沉淀通道（批次二百零三，spec docs/superpowers/specs/2026-10-07-promotion-channel-generalexec-design.md §2）：
// 诊断会话的环节序列（bq_event step_started）确定性抽取成 ChainDef 草稿——LLM 零参与，
// 结构性决策全部代码映射（fanout→parallel、use_skill→技能钉扎）；复用 nl-draft 草稿
// 确认制（chain_nl.go 同款）：ValidateSpec 全量校验不落库，DAG 编辑器预填，人工修剪确认
// 才 Create。产品定位=草稿生成器不是自动固化器（spec §5）。范围窄口径（用户拍板）：
// succeeded 且非模板来源的 incident 会话——模板/包链会话已有模板本体；机器身份会话
// 不显形（同 automation_suggest 口径）；合议 judge=workflow/ 前缀禁入链节点不落。
package chain

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/yi-nology/agent-harness/eventbus"
)

// 事件读取上限：step_started 是抽取主源（fault 链单例环节量级远低于此）；tool_call
// 只为 use_skill 钉扎归属，量级=工具调用数。取「最近 N 条」与多轮历史构建同语义。
const (
	promoteStepEventLimit  = 400
	promoteToolCallEvLimit = 800
	promoteSlugMaxPart     = 40
	promoteNameMaxRunes    = 40
)

// ChainPromoteDraft 沉淀草稿（wire 视图见 idl ChainPromoteDraftView）。
type ChainPromoteDraft struct {
	OK          bool
	SpecYAML    string
	Name        string
	Description string
	Issues      []string
	Message     string
}

// PromoteDraft 会话沉淀草稿：资格判定 → 事件抽取 → YAML 组装 → ValidateSpec（不落库）。
// handler 只做绑定（同 NlChainDraft 形态）。
func (s *ChainSvc) PromoteDraft(ctx context.Context, sessionID string) (ChainPromoteDraft, error) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return ChainPromoteDraft{}, fmt.Errorf("缺少 session_id")
	}
	sess, err := repo.GetSession(ctx, s.db, sessionID)
	if err != nil {
		return ChainPromoteDraft{}, err
	}
	if issues := promoteEligibility(sess); len(issues) > 0 {
		return ChainPromoteDraft{Issues: issues, Message: "该会话暂不可沉淀为工作流"}, nil
	}
	// 模板来源判定（实弹修正：workflow/ 前缀≠模板来源——fault-diagnosis 是平台内置
	// 编排恰是主草稿源）：target 能解析到存储模板/包声明链才拒，内置编排放行。
	target := promoteRoutedTarget(ctx, s.db, sessionID)
	if strings.HasPrefix(target, "workflow/") && s.chainSourceExists(ctx, target) {
		return ChainPromoteDraft{Issues: []string{
			"该会话由工作流（" + target + "）承接，已有模板本体——请直接编辑该工作流"},
			Message: "该会话暂不可沉淀为工作流"}, nil
	}
	events, err := promoteStepEvents(ctx, s.db, sessionID)
	if err != nil {
		return ChainPromoteDraft{}, err
	}
	steps := extractDraftNodes(events)
	if len(steps) == 0 {
		return ChainPromoteDraft{Issues: []string{"未从会话中抽取到可编排的专家环节（环节事件缺失或均为编排壳）"},
			Message: "抽取结果为空"}, nil
	}
	slug, name, desc := promoteIdent(sess, sessionID)
	specYAML := renderPromoteYAML(slug, name, steps)
	if _, issues := s.ValidateSpec(slug, []byte(specYAML)); len(issues) > 0 {
		return ChainPromoteDraft{Issues: issues,
			Message: "抽取的草稿未过平台校验（会话环节含当前平台不可编排形态）"}, nil
	}
	// 同名查重（nl-draft 同款前置）：slug 由会话 ID 派生——撞上即「此前已沉淀过」。
	var n int64
	if err := s.db.WithContext(ctx).Model(&model.ChainTemplate{}).
		Where("slug = ?", slug).Count(&n).Error; err == nil && n > 0 {
		return ChainPromoteDraft{Issues: []string{
			"同名工作流已存在（slug: " + slug + "）——该会话此前已沉淀过，请直接编辑已有工作流"},
			Name: name, Description: desc, Message: "该会话已有沉淀产物"}, nil
	}
	return ChainPromoteDraft{OK: true, SpecYAML: specYAML, Name: name, Description: desc,
		Message: "已按会话环节生成草稿；审批/治理环节由平台运行时自动衔接不落节点，请在画布修剪后保存"}, nil
}

// promoteEligibility 可沉淀判定（窄口径，用户拍板四点之二）。返回问题清单（空=可沉淀）。
func promoteEligibility(sess *model.Session) []string {
	var issues []string
	if sess.Status != model.SessionSucceeded {
		issues = append(issues, "仅成功收口（succeeded）的会话可沉淀")
	}
	if sess.Entry != "incident" {
		issues = append(issues, "仅人工发起的诊断会话（incident）可沉淀——巡检/模板链会话已有模板本体")
	}
	if model.IsMachineCreator(sess.Creator) {
		issues = append(issues, "机器身份会话（告警/自动化/评测）不可沉淀")
	}
	return issues
}

// chainSourceExists 模板来源判定：slug 解析到存储模板（DB）或包声明链=已有模板本体，
// 沉淀无增益；workflow/fault-diagnosis 等内置编排不在两集合，放行（沉淀主草稿源）。
func (s *ChainSvc) chainSourceExists(ctx context.Context, slug string) bool {
	if slug == "" {
		return false
	}
	if s.db != nil {
		var n int64
		if err := s.db.WithContext(ctx).Model(&model.ChainTemplate{}).
			Where("slug = ?", slug).Count(&n).Error; err == nil && n > 0 {
			return true
		}
	}
	return s.packChainTemplate(slug) != nil
}

// promoteRoutedTarget 首条 intent_routed 的 target（模板来源判定：workflow/ 前缀=链承接）。
func promoteRoutedTarget(ctx context.Context, db *gorm.DB, sessionID string) string {
	evs, err := repo.ListEventsByType(ctx, db, sessionID, eventbus.EventIntentRouted, 1)
	if err != nil || len(evs) == 0 {
		return ""
	}
	return promotePayload(evs[0].Payload).Target
}

// promoteStepEvents 抽取源事件（step_started 主源 + tool_call 技能钉扎源），按 ID 升序归并。
func promoteStepEvents(ctx context.Context, db *gorm.DB, sessionID string) ([]promoteEv, error) {
	stepEvs, err := repo.ListEventsByType(ctx, db, sessionID, eventbus.EventStepStarted, promoteStepEventLimit)
	if err != nil {
		return nil, err
	}
	toolEvs, err := repo.ListEventsByType(ctx, db, sessionID, eventbus.EventToolCall, promoteToolCallEvLimit)
	if err != nil {
		return nil, err
	}
	out := make([]promoteEv, 0, len(stepEvs)+len(toolEvs))
	for _, e := range stepEvs {
		out = append(out, promoteEvOf(e))
	}
	for _, e := range toolEvs {
		out = append(out, promoteEvOf(e))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// promoteEv 事件窄视图（载荷键与引擎发布点同源：route.go:106/steps_llm.go:164/flows.go:48）。
type promoteEv struct {
	ID    uint64
	Type  string
	Step  uint64
	Agent string
	Label string
	Tool  string
	Args  string
}

func promoteEvOf(e model.Event) promoteEv {
	p := promotePayload(e.Payload)
	ev := promoteEv{ID: e.ID, Type: e.Type, Agent: p.Agent, Label: p.Label, Tool: p.Tool, Args: p.Args}
	if e.StepID != nil {
		ev.Step = *e.StepID
	}
	return ev
}

type promotePayloadShape struct {
	Agent  string `json:"agent"`
	Label  string `json:"label"`
	Target string `json:"target"`
	Tool   string `json:"tool"`
	Args   string `json:"args"`
}

func promotePayload(raw json.RawMessage) promotePayloadShape {
	var p promotePayloadShape
	_ = json.Unmarshal(raw, &p)
	return p
}

// promoteLeaf 抽取中间态：一个叶子专家环节（step_started 载荷 + use_skill 钉扎归属）。
type promoteLeaf struct {
	stepID uint64
	agent  string
	label  string
	skill  string
}

// extractDraftNodes 事件流→链节点（纯函数，可单测）：
//   - 编排壳（workflow/ 与 engine/ 前缀——链节点禁引，chain_v2.go 同规）只作分组边界不落节点；
//   - 同一壳下的连续叶子环节 ≥2 折叠为一个 parallel 节点（每叶一分支，fault/patrol 扇出形态），
//     其余叶子按序落 agent 节点；
//   - use_skill 工具调用（args 含 "name":"<技能名>"）钉到同 step 的叶子环节（Skill 钉扎，
//     技能即指令语义下 instruction 保留兜底话术，人工可在画布清空）。
func extractDraftNodes(evs []promoteEv) []agents.ChainStep {
	var leaves []promoteLeaf
	var bounds []int             // 壳边界：每组叶子的起始下标（首组隐含 0）
	openLeaf := map[uint64]int{} // stepID → leaves 下标（use_skill 归属；step_finished 即关）

	for _, ev := range evs {
		switch ev.Type {
		case eventbus.EventStepStarted:
			if ev.Agent == "" {
				continue
			}
			if isPromoteShell(ev.Agent) {
				bounds = append(bounds, len(leaves))
				continue
			}
			openLeaf[ev.Step] = len(leaves)
			leaves = append(leaves, promoteLeaf{stepID: ev.Step, agent: ev.Agent, label: ev.Label})
		case eventbus.EventToolCall:
			if ev.Tool != "use_skill" {
				continue
			}
			if idx, ok := openLeaf[ev.Step]; ok && leaves[idx].skill == "" {
				leaves[idx].skill = promoteSkillName(ev.Args)
			}
		case eventbus.EventStepFinished:
			delete(openLeaf, ev.Step)
		}
	}

	cuts := append([]int{0}, bounds...)
	cuts = append(cuts, len(leaves))
	var nodes []agents.ChainStep
	for i := 0; i+1 < len(cuts); i++ {
		group := leaves[cuts[i]:cuts[i+1]]
		switch len(group) {
		case 0:
			continue
		case 1:
			nodes = append(nodes, promoteLeafToStep(group[0]))
		default:
			branches := make([]agents.ChainBranch, 0, len(group))
			for _, l := range group {
				branches = append(branches, agents.ChainBranch{
					Name:  promoteLeafTitle(l),
					Steps: []agents.ChainStep{promoteLeafToStep(l)},
				})
			}
			nodes = append(nodes, agents.ChainStep{Type: "parallel", Branches: branches})
		}
	}
	return nodes
}

// isPromoteShell 编排壳判定：workflow/（fault-diagnosis/system-patrol/verdict-judge 等
// 流层入口）与 engine/（HealExecute 等代码直驱环节）——均为链节点禁引前缀，不落节点。
func isPromoteShell(agent string) bool {
	return strings.HasPrefix(agent, "workflow/") || strings.HasPrefix(agent, "engine/")
}

func promoteLeafToStep(l promoteLeaf) agents.ChainStep {
	step := agents.ChainStep{
		Agent:       l.agent,
		Instruction: "对 {{input}} 执行「" + promoteLeafTitle(l) + "」相关的检查与分析，凭证据给出结论",
	}
	if l.skill != "" {
		step.Skill = &agents.SkillRef{Name: l.skill}
	}
	return step
}

func promoteLeafTitle(l promoteLeaf) string {
	if t := strings.TrimSpace(l.label); t != "" {
		return t
	}
	if i := strings.LastIndex(l.agent, "/"); i >= 0 {
		return l.agent[i+1:]
	}
	return l.agent
}

// promoteSkillName 从 use_skill 截断参数摘要里抠技能名（args 是 TruncEllipsis 后的 JSON
// 字符串——技能名位于头部不会被截断，宽松正则够用）。
var promoteSkillNameRe = regexp.MustCompile(`"name"\s*:\s*"([^"]+)"`)

func promoteSkillName(args string) string {
	if m := promoteSkillNameRe.FindStringSubmatch(args); len(m) > 1 {
		return m[1]
	}
	return ""
}

// promoteIdent slug/名称/描述派生：slug=workflow/custom/promote-<会话 ID 净化>
// （同会话重沉淀自然撞名=查重显形）；名称取会话标题；描述带来源会话与目标。
func promoteIdent(sess *model.Session, sessionID string) (slug, name, desc string) {
	slug = "workflow/custom/promote-" + promoteSlugPart(sessionID)
	name = strings.TrimSpace(sess.Title)
	if name == "" {
		name = "沉淀工作流"
	}
	if n := len([]rune(name)); n > promoteNameMaxRunes {
		name = string([]rune(name)[:promoteNameMaxRunes])
	}
	desc = "沉淀自诊断会话 " + sessionID
	if h := strings.TrimSpace(sess.Host); h != "" {
		desc += "（目标 " + h + "）"
	}
	return slug, name, desc
}

var promoteSlugPartRe = regexp.MustCompile(`[^a-z0-9-]+`)

func promoteSlugPart(s string) string {
	out := promoteSlugPartRe.ReplaceAllString(strings.ToLower(s), "-")
	out = strings.Trim(out, "-")
	if len(out) > promoteSlugMaxPart {
		out = out[:promoteSlugMaxPart]
	}
	return out
}

// renderPromoteYAML 草稿 YAML（v3 图模型，spec 2026-10-22 §5.1）。
//
// 做法：抽出的会话环节本来就是一棵 **v2 树** ⇒ 直接复用**已验证的迁移规则**
// （agents.MigrateChainToGraph）转成图再输出——**不另写一份映射**（两份映射必然漂；
// 迁移规则漂的后果是「沉淀出来的草稿跑起来不是那回事」）。
//
// 输出用 yaml.Marshal（零值字段已带 omitempty ⇒ 不打空键），字符串经 yaml 标量
// 编码安全引号。
func renderPromoteYAML(slug, name string, steps []agents.ChainStep) string {
	g, probs := agents.MigrateChainToGraph(&agents.ChainDef{Slug: slug, Name: name, Steps: steps})
	if len(probs) > 0 {
		// 迁不动（多入口等）⇒ 退回 v2 树输出并让上层带着问题清单（草稿是给人改的，
		// 半份图比一份旧树更难懂）。调用方会再跑一次 ValidateSpec 把问题显形。
		var b strings.Builder
		b.WriteString("slug: " + promoteYScalar(slug) + "\n")
		b.WriteString("name: " + promoteYScalar(name) + "\n")
		b.WriteString("steps:\n")
		promoteWriteSteps(&b, steps, "  ")
		return b.String()
	}
	raw, err := yaml.Marshal(g)
	if err != nil {
		return ""
	}
	return string(raw)
}

func promoteWriteSteps(b *strings.Builder, steps []agents.ChainStep, ind string) {
	for _, st := range steps {
		pad := ind + "  "
		if st.Type == "parallel" {
			b.WriteString(ind + "- type: parallel\n")
			b.WriteString(pad + "branches:\n")
			for _, br := range st.Branches {
				b.WriteString(pad + "  - name: " + promoteYScalar(br.Name) + "\n")
				b.WriteString(pad + "    steps:\n")
				promoteWriteSteps(b, br.Steps, pad+"      ")
			}
			continue
		}
		b.WriteString(ind + "- agent: " + promoteYScalar(st.Agent) + "\n")
		if st.Instruction != "" {
			b.WriteString(pad + "instruction: " + promoteYScalar(st.Instruction) + "\n")
		}
		if st.Skill != nil && st.Skill.Name != "" {
			b.WriteString(pad + "skill: " + promoteYScalar(st.Skill.Name) + "\n")
		}
	}
}

// promoteYScalar 字符串的 YAML 标量安全形态（{{input}} 起花括号/中文冒号等交 yaml 定夺）。
func promoteYScalar(s string) string {
	b, err := yaml.Marshal(s)
	if err != nil {
		return `""`
	}
	return strings.TrimSuffix(string(b), "\n")
}
