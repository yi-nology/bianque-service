// 技能上下文预算治理（批次五十三，对齐 ZCode 两级渐进披露的确定性降级）：
// on_demand 清单注入带字符预算——超限先降级为纯名单，仍超再截断并注明；
// use_skill 全文带字节上限——超限截断并声明（防 377 技能级包把系统提示/工具输出撑爆）。
// 降级是确定性行为而非异常：预算耗尽的形态可测试、可预期（ZCode skills.ts 同哲学）。
package runner

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/cloudwego/eino/components/tool"

	"git.enjoye.top/enjoydream/agentkit/skill"
)

// 缺省预算（conf skills.list_budget / skills.content_cap 可覆盖；≤0 = 回落缺省）。
const (
	DefaultSkillListBudget = 20_000  // 清单注入预算（字节，ZCode DEFAULT_SKILL_METADATA_BUDGET 同量级）
	DefaultSkillContentCap = 100_000 // use_skill 全文上限（字节，ZCode 100KB 同量级）
)

// renderSkillList on_demand 清单渲染 + 确定性降级：
// 全额形态=skill.ListPrompt（名称+描述）；超预算降级=纯名单（name only，用 use_skill
// 按名加载）；仍超=截断+末尾注明。budget≤0=不限（存量行为）。
func renderSkillList(metas []skill.Meta, budget int) string {
	full := skill.ListPrompt(metas)
	if budget <= 0 || len(full) <= budget {
		return full
	}
	names := make([]string, 0, len(metas))
	for _, m := range metas {
		names = append(names, m.Name)
	}
	degraded := "可用技能（清单超预算，已降级为纯名单；按名用 use_skill 加载，描述见技能库）：\n" +
		strings.Join(names, ", ")
	if len(degraded) > budget {
		kept := strings.Join(names, ", ")
		truncated := kept[:budget]
		// 按字节截断可能切断多字节字符——回退到最后一个完整分隔符，截不齐就整段丢弃。
		if i := strings.LastIndex(truncated, ", "); i > 0 {
			truncated = truncated[:i]
		}
		degraded = "可用技能（清单过长已截断）：\n" + truncated + " …（其余技能名见技能库）"
	}
	return degraded
}

// skillContentCapTool use_skill 全文上限包装：解析工具 JSON 出参，content 超限截断并在
// 尾部声明（LLM 可感知的诚实形态，不静默吞内容）。非 JSON/无 content 字段原样透传。
type skillContentCapTool struct {
	cap int
	tool.InvokableTool
}

func (t skillContentCapTool) InvokableRun(ctx context.Context, args string, opts ...tool.Option) (string, error) {
	out, err := t.InvokableTool.InvokableRun(ctx, args, opts...)
	if err != nil || len(out) <= t.cap {
		return out, err
	}
	var payload map[string]any
	if json.Unmarshal([]byte(out), &payload) != nil {
		return out, err
	}
	content, _ := payload["content"].(string)
	if content == "" || len(content) <= t.cap {
		return out, err
	}
	payload["content"] = content[:t.cap] +
		"\n\n[系统提示] 技能全文超过上限已截断；以上为前缀内容，请基于已有信息继续，必要时申请平台侧拆分技能。"
	b, err2 := json.Marshal(payload)
	if err2 != nil {
		return out, err
	}
	return string(b), nil
}

// WithSkillBudget 注入清单预算与全文上限（conf skills.list_budget / skills.content_cap；
// ≤0=回落缺省值；负数显式关闭对应面）。
func (r *Runner) WithSkillBudget(listBudget, contentCap int) *Runner {
	r.skillListBudget = listBudget
	r.skillContentCap = contentCap
	return r
}

// skillListBudgetOrDefault 清单预算生效值（未配置=缺省；负=不限）。
func (r *Runner) skillListBudgetOrDefault() int {
	switch {
	case r.skillListBudget > 0:
		return r.skillListBudget
	case r.skillListBudget < 0:
		return 0 // 0 = 不限
	default:
		return DefaultSkillListBudget
	}
}

// skillContentCapOrDefault 全文上限生效值（未配置=缺省；负=不限）。
func (r *Runner) skillContentCapOrDefault() int {
	switch {
	case r.skillContentCap > 0:
		return r.skillContentCap
	case r.skillContentCap < 0:
		return 0 // 0 = 不限
	default:
		return DefaultSkillContentCap
	}
}
