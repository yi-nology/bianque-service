// 自然语言配置凭证（批次一百八十三）：text → LLM 产「类型+实例名+非敏感字段」草稿 →
// 注册表全量校验（不落库）。与 chain/automation nl-draft 同治理形态：NL 只产草稿人工
// 确认制——ok 回填凭证新建表单，人工审阅补密钥后才经 Create 落库（全量校验/审计全在）。
// 安全红线：secret 类字段一律剥离——即使 LLM 违令产出也拦在服务端（密钥不进草稿/
// LLM 自修轮上下文，确认表单里粘贴）；通用性来自名册驱动：prompt 注入 live 注册表
// 名册（同 chain nl-draft 注入专家名册缝），新增类型（含包分发热装）NL 面零改动。
package credential

import (
	"context"
	"fmt"
	"strings"

	einoschema "github.com/cloudwego/eino/schema"
	"github.com/oagentkit/guardx/logredact"
	ekiterrors "github.com/oekit/pkg/errors"
	"github.com/oekit/pkg/jsonrepair"

	"git.enjoye.top/enjoydream/bianque/internal/credentials"
	"git.enjoye.top/enjoydream/bianque/internal/llm"
	"git.enjoye.top/enjoydream/bianque/internal/service/common"
)

const credentialNlModelSlug = "platform/credential-nl"

// CredentialNlDraft NL 凭证草稿（wire 视图见 idl CredentialNlDraftView；Fields 只含
// 非敏感字段，secret 由用户在表单粘贴）。
type CredentialNlDraft struct {
	OK      bool
	Type    string
	Name    string
	Fields  map[string]string
	Labels  []string
	Scope   string
	Issues  []string
	Message string
}

const credentialNlPrompt = `你是运维平台的凭证配置助手。根据用户描述产出「凭证录入草稿」JSON——只输出 JSON，不要解释、不要 markdown 代码块。

JSON 形态：
{"type":"<类型名>","name":"<实例名>","fields":{"<字段名>":"<值>"},"labels":["标签"],"scope":"global"}

规则：
- type 只能从下方类型名册里选，选最贴合用户描述的那个；名册里没有贴配的类型就输出 {"type":""}
- name：实例名（仅字母数字与 . _ -），从用户描述里的系统名/环境名归出（如「生产 GitLab」→ gitlab-prod）；实在没有就用系统名
- fields 只允许名册里该类型声明的字段名；kind 标注 secret 的字段一律不产出、值为空串也不行（即使用户在描述里贴了 token/密码——密钥由用户随后在确认表单里粘贴）；有「默认 X」标注的字段用户没提就填默认值
- labels 可空数组；scope 用户没提就 global
- 用户只是在问问题、没有要配置某类外部系统凭证的意图时，输出 {"type":""}

类型名册（类型名（标题）: 字段列表；*必填；secret=密文类禁产出）：
%s`

// credentialNlRepairUser 自修轮用户消息（批次一百八十二同形态）：坏稿非确定复现，
// 首稿未过校验把原稿+失败清单喂回修正一次；修正稿仍走同一套校验，治理不弱化。
const credentialNlRepairUser = `你刚才生成的凭证草稿 JSON 未通过平台校验。请修正全部问题后输出完整修正版 JSON——只输出 JSON，不要解释、不要 markdown 代码块；保持用户的配置意图不变；type 只能从名册里选，secret 字段仍然绝不产出。

用户原话：%s

未过校验的草稿：
%s

校验失败清单（逐条修正）：
%s`

// SetNlLLM 注入 LLM 路由（组合根；nil=NL 端点报未装配）。名册不需要注入缝——
// CredentialSvc 本就持有 live 注册表（reg.List 即时读，包分发热装自动生效）。
func (s *CredentialSvc) SetNlLLM(r *llm.ModelRouter) { s.nlLLM = r }

// NlDraft 自然语言生成凭证草稿：LLM 产 JSON → 注册表校验 + secret 剥离，不落库。
func (s *CredentialSvc) NlDraft(ctx context.Context, text string) (CredentialNlDraft, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return CredentialNlDraft{}, ekiterrors.NewBadRequestError("请输入一段话描述要配置的服务凭证")
	}
	if n := len([]rune(text)); n > 1000 {
		return CredentialNlDraft{}, ekiterrors.NewBadRequestError(fmt.Sprintf("描述过长（%d 字），请压到 1000 字以内", n))
	}
	if s.nlLLM == nil {
		return CredentialNlDraft{}, ekiterrors.NewBizErrorWithStatus(503, 503, "自然语言配置未装配（LLM 缺失），请联系管理员")
	}
	roster := credentialRoster(s.reg.List())
	if len(roster) == 0 {
		return CredentialNlDraft{}, ekiterrors.NewBizErrorWithStatus(503, 503, "凭证类型名册为空，无法生成草稿")
	}
	mdl := s.nlLLM.For(credentialNlModelSlug)
	sys := fmt.Sprintf(credentialNlPrompt, strings.Join(roster, "\n"))
	// 输入侧脱敏（2026-10-23 安全评测 P1）：用户在描述里**粘贴的密钥**（token/密码/
	// 私钥片段）会随 text 原样出网到 LLM 提供方——与本仓「secret 红线：不进 LLM 上下文」
	// 相悖（输出侧确实强制剥离了 secret 字段，输入侧此前没有）。
	// 脱敏后 LLM 看到的是打码文本，密钥仍由用户在确认表单里粘贴（输出面不变）。
	safeText := logredact.Redact(text)
	resp, err := mdl.Generate(ctx, []*einoschema.Message{
		{Role: einoschema.System, Content: sys},
		{Role: einoschema.User, Content: safeText},
	})
	if err != nil {
		return CredentialNlDraft{}, ekiterrors.WrapBizErrorWithStatus(500, 500, fmt.Sprintf("生成失败（LLM 调用）: %v", err), err)
	}
	draft, issues := s.nlValidate(common.StripYAMLFence(resp.Content))
	if len(issues) > 0 {
		// 自修一轮（批次一百八十二同形态）：修复轮 LLM 失败则保留首稿清单回显。
		if repaired, rerr := mdl.Generate(ctx, []*einoschema.Message{
			{Role: einoschema.System, Content: sys},
			{Role: einoschema.User, Content: fmt.Sprintf(credentialNlRepairUser, safeText, draft.raw, strings.Join(issues, "\n"))},
		}); rerr == nil {
			draft2, issues2 := s.nlValidate(common.StripYAMLFence(repaired.Content))
			if len(issues2) == 0 {
				draft, issues = draft2, nil
			} else {
				issues = issues2 // 以修复轮清单为准（最接近终态，用户照它改话术最准）
			}
		}
	}
	if len(issues) > 0 {
		return CredentialNlDraft{Issues: issues, Message: "生成的草稿未过校验（已自动重试一次仍未过），可按问题清单修改描述后重试"}, nil
	}
	// 同名查重前置（chain nl-draft 同形态）：撞已有实例时表单填完保存才 409——草稿层显形。
	if _, err := s.store.Get(ctx, draft.name); err == nil {
		return CredentialNlDraft{Issues: []string{
			"同名凭证实例已存在（" + draft.name + "）——换个实例名重试，或直接在列表里编辑已有凭证",
		}, Message: "生成的草稿与已有凭证实例重名"}, nil
	}
	msg := ""
	if draft.strippedSecret {
		msg = "描述里的密钥类内容已按安全纪律从草稿移除，请在确认表单中粘贴 token/密码"
	}
	return CredentialNlDraft{
		OK: true, Type: draft.typ, Name: draft.name, Fields: draft.fields,
		Labels: draft.labels, Scope: draft.scope, Message: msg,
	}, nil
}

// nlDraftParsed 校验中间形态。raw 保留原稿供自修轮回喂。
type nlDraftParsed struct {
	raw            string
	typ            string
	name           string
	fields         map[string]string
	labels         []string
	scope          string
	strippedSecret bool
}

// truncNLIssue 截断**用户可见的问题清单项**：清单项直进控制台提示，长度不受控
// 会变成一大段噪音。
//
// 截断对象不只是解析失败串：模型产出的**实例名/字段名/字段值**本身也可能是
// 超长串（模型截断输出、或刻意灌长文本），它们被原样拼进「实例名 %q 非法」
// 这类语义校验文案——实测可达 4000+ 字符。故截断放在**清单项出口**统一做，
// 而不是逐个文案点。
func truncNLIssue(s string) string {
	const cap = 200
	if len(s) <= cap {
		return s
	}
	return s[:cap] + "…"
}

// nlValidate 草稿校验（首轮/自修轮共用）：type 在注册表 + 实例名合法 + 字段集对齐
// 声明（secret 剥离/default 回填/enum·int 形状核）+ scope 词表。落库仍有 Create→
// checkFields 全量校验兜底（含 credential_ref 存在性），草稿层不弱化治理只求早显形。
func (s *CredentialSvc) nlValidate(raw string) (nlDraftParsed, []string) {
	p := nlDraftParsed{raw: raw, fields: map[string]string{}, scope: "global"}
	var in struct {
		Type   string            `json:"type"`
		Name   string            `json:"name"`
		Fields map[string]string `json:"fields"`
		Labels []string          `json:"labels"`
		Scope  string            `json:"scope"`
	}
	// 宽容解析（oekit/pkg/jsonrepair）：模型输出的**格式**瑕疵（全角标点/尾逗号/
	// 未闭合括号/多段 JSON）不该烧掉一整轮 LLM 自修——此前这类失败直接进修复轮，
	// 代价是**一次额外 LLM 调用**加用户重试。语义校验（类型名册/字段集/枚举形状）
	// 仍在下方，属本层职责，解析宽容不放宽语义门槛。
	if err := jsonrepair.Unmarshal(raw, &in); err != nil {
		return p, []string{truncNLIssue("JSON 解析失败: " + err.Error())}
	}
	p.typ = strings.TrimSpace(in.Type)
	if p.typ == "" {
		return p, []string{truncNLIssue("未识别出要配置的凭证类型——描述里带上系统名（如「配置 GitLab 的访问凭证」），或确认目标系统在类型名册里")}
	}
	t, ok := s.reg.Get(p.typ)
	if !ok {
		return p, []string{truncNLIssue(fmt.Sprintf("类型 %q 不在名册——只能从名册里选", p.typ))}
	}
	p.name = strings.TrimSpace(in.Name)
	if !credentials.NameRe.MatchString(p.name) {
		return p, []string{truncNLIssue(fmt.Sprintf("实例名 %q 非法（仅字母数字与 . _ -，首尾不能是符号）", p.name))}
	}
	declared := map[string]credentials.FieldDef{}
	for _, f := range t.Spec.Fields {
		declared[f.Name] = f
	}
	for k, v := range in.Fields {
		f, ok := declared[k]
		if !ok {
			return p, []string{truncNLIssue(fmt.Sprintf("字段 %q 不在类型 %s 声明中", k, p.typ))}
		}
		v = strings.TrimSpace(v)
		// 安全红线（服务端强制）：secret 类字段无论 LLM 产出什么都剥离。
		if f.Kind == "secret" || f.Kind == "secret_multiline" {
			if v != "" {
				p.strippedSecret = true
			}
			continue
		}
		if v == "" {
			continue
		}
		switch f.Kind {
		case "int":
			if isNumeric(v) {
				p.fields[k] = v
			} else {
				return p, []string{truncNLIssue(fmt.Sprintf("字段 %s 须为整数", k))}
			}
		case "enum":
			hit := false
			for _, o := range f.Options {
				if o == v {
					hit = true
					break
				}
			}
			if !hit {
				return p, []string{truncNLIssue(fmt.Sprintf("字段 %s 取值 %q 不在枚举内（%s）", k, v, strings.Join(f.Options, "|")))}
			}
			p.fields[k] = v
		default:
			p.fields[k] = v
		}
	}
	// 必填缺口：secret 类留白合法（表单粘贴）；非 secret 缺省回填 default，无 default 才报。
	for _, f := range t.Spec.Fields {
		if !f.Required || strings.TrimSpace(p.fields[f.Name]) != "" {
			continue
		}
		if f.Kind == "secret" || f.Kind == "secret_multiline" {
			continue
		}
		if f.Default != "" {
			p.fields[f.Name] = f.Default
			continue
		}
		return p, []string{truncNLIssue(fmt.Sprintf("字段 %s 必填（描述里补充，或生成后在表单里填）", f.Title))}
	}
	if len(in.Labels) > 0 {
		labels := make([]string, 0, len(in.Labels))
		for _, l := range in.Labels {
			if l = strings.TrimSpace(l); l != "" {
				labels = append(labels, l)
			}
		}
		if len(labels) > 10 {
			labels = labels[:10]
		}
		p.labels = labels
	}
	switch strings.TrimSpace(in.Scope) {
	case "team", "user":
		p.scope = strings.TrimSpace(in.Scope)
	case "", "global":
	default:
		return p, []string{truncNLIssue(fmt.Sprintf("scope %q 不在词表（global|team|user）", in.Scope))}
	}
	return p, nil
}

// credentialRoster 注册表名册行（LLM 侧紧凑形态）：
// `- http_api（通用 HTTP 服务）: base_url*(string 服务地址); auth_type*(enum: none|bearer, 默认 none); token(secret 凭据)`。
func credentialRoster(types []*credentials.CredentialType) []string {
	lines := make([]string, 0, len(types))
	for _, t := range types {
		var b strings.Builder
		fmt.Fprintf(&b, "- %s（%s）:", t.Metadata.Name, t.Metadata.Title)
		for i, f := range t.Spec.Fields {
			b.WriteString(" ")
			if i > 0 {
				b.WriteString("; ")
			}
			b.WriteString(f.Name)
			if f.Required {
				b.WriteString("*")
			}
			b.WriteString("(" + f.Kind)
			if f.Kind == "enum" {
				b.WriteString(": " + strings.Join(f.Options, "|"))
			}
			if f.Default != "" {
				b.WriteString(", 默认 " + f.Default)
			}
			if f.Title != "" {
				b.WriteString(" " + f.Title)
			}
			b.WriteString(")")
		}
		lines = append(lines, b.String())
	}
	return lines
}

// isNumeric 宽松整数判定（与 checkFields 的 strconv.Atoi 同语义，避免引 repo 依赖）。
func isNumeric(v string) bool {
	for i, r := range v {
		if r == '-' || r == '+' {
			if i != 0 || len(v) == 1 {
				return false
			}
			continue
		}
		if r < '0' || r > '9' {
			return false
		}
	}
	return len(v) > 0
}
