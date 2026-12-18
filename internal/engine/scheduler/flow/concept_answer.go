package flow

import (
	"context"
	"strings"

	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/engine/runner"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/yi-nology/goagent-kernel/protocol"
)

// conceptAnswerSystemPrompt 概念/知识类问题直答系统提示（服务定位=通用智能体平台，
// 不再是冷拒「请描述具体主机问题」的运维引导话术）。无工具、无报告 JSON：回答正文直接
// 作为 GuidanceReport.conclusion 渲染。
const conceptAnswerSystemPrompt = `你是「扁鹊 智能」的知识问答助手，请直接、准确回答用户的知识、概念或方法类问题。

## 回答要求
1. 先给直接结论，再给必要依据、要点或示例；表达简洁清晰，可使用 Markdown 列表或表格。
2. 基于可靠常识与通用原理作答；涉及具体版本、时效、精确数字或不确定细节时，明确说明不确定或给出判断条件，不得编造事实、来源、数据或引用。
3. 这是纯知识问答：不要执行主机采集/变更操作，也不要回复「请描述具体主机问题」之类的能力引导；如果用户的问题其实需要排查具体主机或集群，在回答完概念后简短提示可以补充具体对象与现象。
4. 直接输出回答正文：不要以 Markdown 标题（#）或以「结论：」「直接结论：」开头（渲染时会自动加「结论：」前缀），也不要输出 JSON 报告结构、置信度或内部摘要字段。`

// stripLeadingHeading 去掉直答正文开头的 Markdown 标题行与重复结论前缀（模型常输出
// 「## 直接结论」或「结论：…」，前者接在 GuidanceReport 的「**结论**：」同一行会把
// 标题语法破坏成行内文本，后者会显示成「结论：结论：…」）。只剥离开头连续的空行、
// 标题行与结论前缀，正文其余结构不动。
func stripLeadingHeading(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	for len(lines) > 0 {
		first := strings.TrimSpace(lines[0])
		if first == "" || strings.HasPrefix(first, "#") {
			lines = lines[1:]
			continue
		}
		break
	}
	out := strings.TrimSpace(strings.Join(lines, "\n"))
	prefixes := []string{"**结论**：", "**结论**:", "直接结论：", "结论：", "结论:", "答：", "答案："}
	for {
		changed := false
		for _, p := range prefixes {
			if strings.HasPrefix(out, p) {
				out = strings.TrimSpace(strings.TrimPrefix(out, p))
				changed = true
				break
			}
		}
		if !changed {
			break
		}
	}
	return out
}

// ConceptAnswer 概念/知识类问题直答（TargetSelf 未配置公开资料检索时的收口）。
// 走 Runner.AnswerDirect 单次无工具 LLM 调用：零派发、零审批、零工具副作用；
// 失败由调用方回退引导话术（不把会话打成 failed）。
func (e *Engine) ConceptAnswer(ctx context.Context, sess *model.Session, question string) (*protocol.Report, error) {
	r := e.c.Deps().Runner
	if r == nil {
		return nil, ekiterrors.Newf("直答 Runner 未装配")
	}
	ans, _, err := r.AnswerDirect(ctx, runner.DirectAnswerRequest{
		AgentSlug:         "platform/generalist",
		CaseID:            sess.CaseID,
		SessionID:         sess.SessionID,
		Thinking:          sess.Thinking,
		ModelProfile:      sess.ModelProfile,
		CustomInstruction: sess.CustomInstruction,
		SystemPrompt:      conceptAnswerSystemPrompt,
		Query:             question,
	})
	if err != nil {
		return nil, err
	}
	return GuidanceReport("检测对象：无（概念/知识类问题，不涉及主机）", stripLeadingHeading(ans), "P5 自答：知识问答直答"), nil
}
