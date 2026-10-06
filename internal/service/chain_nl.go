// 自然语言创建工作流（批次一百七十九）：text → LLM 产 ChainDef YAML → ValidateSpec
// 全量校验（不落库）。治理边界：NL 只产草稿——ok 走 DAG 编辑器预填，人工审阅修改后才
// 经 Create 落库（校验清单/审计/包链冲突全在）；issues 原样回显给人工。
// 专家名册缝（SetNlRoster）：LLM 不知道平台有哪些专家，无名册必编 slug 且校验必炸。
package service

import (
	"context"
	"fmt"
	"strings"

	einoschema "github.com/cloudwego/eino/schema"
	"gopkg.in/yaml.v3"

	"git.enjoye.top/enjoydream/bianque/internal/llm"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

const chainNlModelSlug = "platform/chain-nl"

// ChainNlDraft NL 编排草稿（wire 视图见 idl ChainNlDraftView）。
type ChainNlDraft struct {
	OK       bool
	SpecYAML string
	Issues   []string
	Message  string
}

// chainNlPrompt 编排生成提示词：ChainDef 语法 + 名册约束 + 只输出 YAML。
const chainNlPrompt = `你是运维平台的工作流（诊断链）编排助手。根据用户的编排描述生成 ChainDef YAML，只输出 YAML 文本，不要解释、不要 markdown 代码块。

格式规则：
- slug：必须 workflow/custom/<小写字母数字中划线名>
- name：人读名（≤20 字）
- steps：按用户描述的顺序编排，每步一个节点：
  - 专家节点（首选）：agent: <专家slug>，配 instruction: 给该专家的一句话执行指令（用 {{input}} 引用用户的原始输入）
  - 通知节点：type: notify + message: 通知内容
  - 人工闸门：type: approval + title: 闸门名
  - 工具节点：type: tool + tool: <工具名> + args: 参数对象
  - 条件分支：type: condition + when: {field: <confidence|has_exec_advice|keyword>, op: <eq|ne|in|contains>, value: <字符串或数组>} + then: [命中分支步骤] + else: [未命中步骤]——when 是结构体不是字符串；field 只能取 confidence（置信度）/has_exec_advice（是否带执行建议）/keyword（关键词）
- 用户描述里没有明确的「如果…就…」分支语义时，不要用 condition，直接线性顺序编排
- 专家 slug 只能从下方名册里选，禁止编造；把最贴近用户描述的检查/分析任务交给对应专家
- 每步 instruction 要具体可执行，不要空话

最小示例（两步线性编排）：
slug: workflow/custom/example
name: 示例编排
steps:
  - agent: specialists/memory-analysis
    instruction: 请分析 {{input}} 相关的内存状况并给出结论

可用专家名册（slug — 名称）：
%s`

// chainNlRepairUser 自修轮用户消息（批次一百八十二）：真模型偶发坏稿（编 slug/when 写串
// 等批次一百七十九实弹两坑族）且非确定——首稿未过校验时把原稿+失败清单喂回修正一次；
// 修正稿仍走同一套 ValidateSpec 全量校验，治理不弱化。
const chainNlRepairUser = `你刚才生成的 ChainDef YAML 草稿未通过平台校验。请修正全部问题后输出完整修正版 YAML——只输出 YAML 文本，不要解释、不要 markdown 代码块；保持用户的编排意图不变；专家 slug 只能从名册里选。

用户原话：%s

未过校验的草稿：
%s

校验失败清单（逐条修正）：
%s`

// SetNlLLM 注入 LLM 路由（组合根；nil=NL 端点报未装配）。
func (s *ChainSvc) SetNlLLM(r *llm.ModelRouter) { s.nlLLM = r }

// SetNlRoster 注入启用专家名册缝（run.go 同 reg 源装配；nil=NL 端点报未装配）。
func (s *ChainSvc) SetNlRoster(f func() []string) { s.nlRoster = f }

// NlDraft 自然语言生成工作流草稿：LLM 产 YAML → 服务端 ValidateSpec 全量校验，不落库。
func (s *ChainSvc) NlDraft(ctx context.Context, text string) (ChainNlDraft, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return ChainNlDraft{}, fmt.Errorf("请输入一段话描述要编排的工作流")
	}
	if n := len([]rune(text)); n > 1000 {
		return ChainNlDraft{}, fmt.Errorf("描述过长（%d 字），请压到 1000 字以内", n)
	}
	if s.nlLLM == nil || s.nlRoster == nil {
		return ChainNlDraft{}, fmt.Errorf("自然语言创建未装配（LLM/名册缺失），请联系管理员")
	}
	roster := s.nlRoster()
	if len(roster) == 0 {
		return ChainNlDraft{}, fmt.Errorf("专家名册为空，无法生成编排")
	}
	mdl := s.nlLLM.For(chainNlModelSlug)
	sys := fmt.Sprintf(chainNlPrompt, strings.Join(roster, "\n"))
	resp, err := mdl.Generate(ctx, []*einoschema.Message{
		{Role: einoschema.System, Content: sys},
		{Role: einoschema.User, Content: text},
	})
	if err != nil {
		return ChainNlDraft{}, fmt.Errorf("生成失败（LLM 调用）: %w", err)
	}
	specYAML := stripYAMLFence(resp.Content)
	slug, issues := s.nlValidate(specYAML)
	if len(issues) > 0 {
		// 自修一轮（批次一百八十二）：坏稿非确定复现（215 实弹用户 5 连败在案，原话术
		// 重放 7/7 成功）——失败清单喂回修正一次；修复轮 LLM 调用失败则保留首稿清单回显。
		if repaired, rerr := mdl.Generate(ctx, []*einoschema.Message{
			{Role: einoschema.System, Content: sys},
			{Role: einoschema.User, Content: fmt.Sprintf(chainNlRepairUser, text, specYAML, strings.Join(issues, "\n"))},
		}); rerr == nil {
			yaml2 := stripYAMLFence(repaired.Content)
			slug2, issues2 := s.nlValidate(yaml2)
			if len(issues2) == 0 {
				specYAML, slug, issues = yaml2, slug2, nil
			} else {
				issues = issues2 // 以修复轮清单为准（最接近终态，用户照它改话术最准）
			}
		}
	}
	if len(issues) > 0 {
		return ChainNlDraft{Issues: issues, Message: "生成的草稿未过校验（已自动重试一次仍未过），可按问题清单修改描述后重试"}, nil
	}
	// 同名查重前置（批次一百七十九深测补）：slug 撞已有模板时用户画布填完保存才 409——
	// 草稿层显形，改个说法或直接编辑已有工作流。
	var n int64
	if err := s.db.WithContext(ctx).Model(&model.ChainTemplate{}).
		Where("slug = ?", slug).Count(&n).Error; err == nil && n > 0 {
		return ChainNlDraft{Issues: []string{
			"同名工作流已存在（slug: " + slug + "）——描述里换个名字重试，或直接在列表里编辑已有工作流",
		}, Message: "生成的草稿与已有工作流重名"}, nil
	}
	return ChainNlDraft{OK: true, SpecYAML: specYAML}, nil
}

// nlValidate 草稿校验（首轮/自修轮共用）：解 YAML 头拿 slug（ParseChainSpec 的
// expectSlug 一致性语义要求参数非空）→ ValidateSpec 全量清单（slug 规则/专家注册/
// 步骤语法/包链冲突——与手工创建同规）。
func (s *ChainSvc) nlValidate(specYAML string) (slug string, issues []string) {
	var head struct {
		Slug string `yaml:"slug"`
	}
	if err := yaml.Unmarshal([]byte(specYAML), &head); err != nil {
		return "", []string{"YAML 解析失败: " + err.Error()}
	}
	_, issues = s.ValidateSpec(head.Slug, []byte(specYAML))
	if head.Slug == "" {
		issues = append([]string{"缺少 slug（必须 workflow/custom/<名字>）"}, issues...)
	}
	return head.Slug, issues
}

// stripYAMLFence 剥 markdown 围栏（```yaml ... ```）。
func stripYAMLFence(s string) string {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "```") {
		return s
	}
	if i := strings.Index(s, "\n"); i >= 0 {
		s = s[i+1:]
	}
	if j := strings.LastIndex(s, "```"); j >= 0 {
		s = s[:j]
	}
	return strings.TrimSpace(s)
}
