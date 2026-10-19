// Supervisor-lite（专家调度设计 2026-09-24 阶段二）：开放型会话（目标驻留）每轮收尾
// 的续跑决策交 LLM 调度员四选一——continue（续当前专家）/ reassign（改派，给 slug 与
// 理由）/ escalate（升级人工复核）/ finish（建议结束）。约束三条：
//  1. 只在 conf scheduler.supervisor_enabled 总门开启时进入，缺省关（存量零变化）；
//  2. 确定性链（故障链/巡检/包链/健康检查）不经过此路径——编排仍是代码；
//  3. 一切失败（无模型/超时/解析失败/非法 action/目标专家不可派）fail-open=continue，
//     按存量规则续跑。决策与理由进事件留痕（goal_continuation payload 扩展）。
package scheduler

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	einomodel "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/oagentkit/textx/textutil"
)

// supervisorDecision 调度员决策（四选一）。Reason 人话随续跑事件下发。
type supervisorDecision struct {
	Action string // continue | reassign | escalate | finish
	Target string // reassign 时的目标专家 slug
	Reason string
}

const supervisorTimeout = 45 * time.Second

const supervisorSystemPrompt = `你是运维专家编排系统的调度员。系统刚完成一轮针对既定目标的诊断/处置，
由你决定下一步。只输出一个 JSON 对象，字段：
{"action":"continue|reassign|escalate|finish","target":"<reassign 时的专家 slug，其他动作为空>","reason":"<一句话理由>"}
判定准则：
- continue：目标尚未达成、当前路线仍在推进（缺省选择）；
- reassign：多轮无进展且明显需要另一位专家接手（target 必填）；
- escalate：结论存疑或涉高危变更，需要人工复核介入；
- finish：目标已实质达成或已无推进价值。
不要输出 JSON 以外的任何内容。`

// supervisorDecide 调度员决策入口：ledger = 目标 + 轮次 + 近轮结论（截断）。
func (cl *clarifier) supervisorDecide(ctx context.Context, sess *model.Session,
	tgt *model.SessionTarget, finalReport string) supervisorDecision {
	m := cl.d().SupervisorModel
	if m == nil {
		return supervisorDecision{Action: "continue", Reason: "未装配调度员模型"}
	}
	var b strings.Builder
	b.WriteString("【目标】")
	b.WriteString(textutil.TruncEllipsis(tgt.Objective, 400))
	b.WriteString("\n【轮次】第 ")
	b.WriteString(strconv.Itoa(tgt.Iteration + 1))
	b.WriteString(" 轮（自动续跑预算内）\n【近轮结论】\n")
	b.WriteString(textutil.TruncEllipsis(strings.TrimSpace(finalReport), 3600))
	lctx, cancel := context.WithTimeout(ctx, supervisorTimeout)
	defer cancel()
	resp, err := m.Generate(lctx, []*schema.Message{
		{Role: schema.System, Content: supervisorSystemPrompt},
		{Role: schema.User, Content: b.String()},
	}, einomodel.WithTemperature(0.2))
	if err != nil || resp == nil {
		return supervisorDecision{Action: "continue", Reason: "调度员调用失败，fail-open"}
	}
	return parseSupervisorDecision(resp.Content, cl)
}

// parseSupervisorDecision 解析调度员 JSON：非法 action/缺字段/目标不可派一律 fail-open=continue。
func parseSupervisorDecision(content string, cl clarifyCore) supervisorDecision {
	raw := strings.TrimSpace(content)
	raw = strings.TrimPrefix(raw, "```json")
	raw = strings.TrimPrefix(raw, "```")
	raw = strings.TrimSuffix(raw, "```")
	i, j := strings.Index(raw, "{"), strings.LastIndex(raw, "}")
	if i < 0 || j <= i {
		return supervisorDecision{Action: "continue", Reason: "调度员输出非 JSON，fail-open"}
	}
	type dec struct {
		Action string `json:"action"`
		Target string `json:"target"`
		Reason string `json:"reason"`
	}
	var d dec
	if err := json.Unmarshal([]byte(raw[i:j+1]), &d); err != nil {
		return supervisorDecision{Action: "continue", Reason: "调度员 JSON 解析失败，fail-open"}
	}
	d.Reason = strings.TrimSpace(d.Reason)
	switch strings.ToLower(strings.TrimSpace(d.Action)) {
	case "reassign":
		// 目标三重校验：在路由表 + 已注册 LLM 专家 + 未停用（Plugboard 不验存在性，
		// 幽灵 slug 会静默改派失败——单测实弹抓回）。
		target := strings.TrimSpace(d.Target)
		valid := false
		if target != "" && cl.d().Reg != nil {
			if e, found := cl.d().Reg.Routing().BySlug(target); found && e != nil {
				if def, ok2 := cl.d().Reg.Get(target); ok2 && def.Kind == agents.KindLLM && cl.d().Plug.Enabled(target) {
					valid = true
				}
			}
		}
		if !valid {
			return supervisorDecision{Action: "continue", Reason: "调度员改派目标不可派，fail-open"}
		}
		return supervisorDecision{Action: "reassign", Target: target, Reason: orDefault(d.Reason, "多轮无进展，调度员改派")}
	case "escalate":
		return supervisorDecision{Action: "escalate", Reason: orDefault(d.Reason, "调度员建议升级人工复核")}
	case "finish":
		return supervisorDecision{Action: "finish", Reason: orDefault(d.Reason, "调度员建议结束")}
	default:
		return supervisorDecision{Action: "continue", Reason: "调度员：继续当前路线"}
	}
}

func orDefault(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return strings.TrimSpace(v)
}
