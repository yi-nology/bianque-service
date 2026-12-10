// 执行后恢复确认（批次九十五 G3 二阶段挂账消除，2026-10-03）：post-verify 在
// 快照对比之外追加两路确定性确认，结果并入验证报告证据；确认未通过 → 验证置信降
// low——既有 needsReviewOutcome（验证低置信 → 会话 needs_review 复核标记）自动接手，
// 「指标恢复确认失败 → needs_review 终态」语义零新增状态机。
//
// 路 A 告警解除确认：告警建会话（webhook 直建/关联组挂入）都落 alert_received 事件
// （载荷含 fingerprint）——post-verify 经 datasources am_alerts 查当前活动告警，
// fingerprint 仍在 firing = 未恢复。无告警来源（人工会话）跳过。
//
// 路 B 编目只读验证：处方引用变更块（change_ref）且块声明 verify_readonly →
// 参数代换后经 ask-ops run_readonly_commands 执行，任一非零退出码 = 未通过
// （变更块「声明性元数据」自此接入自动执行，PHASE4 挂账项）。
//
// 两路均为增益证据：工具不可用（datasources/ask-ops 未配置）或溯源缺失 → 跳过
// 该路，不阻塞验证主线（观测有损原则）。
package verify

import (
	"context"
	"encoding/json"
	"strings"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"github.com/oagentkit/textx/textutil"
	ekiterrors "github.com/oekit/pkg/errors"

	"github.com/cloudwego/eino/components/tool"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/yi-nology/goagent-kernel/eventbus"
	"github.com/yi-nology/goagent-kernel/protocol"
)

// 验证与复核面子结构（god object 分解 · 第 11 簇：verifier 9 方法 / 四文件）。
//
// postverify_recovery.go（执行后双路确定性确认）+ approved_exec.go（受审执行适配）+
// goal.go（目标复核续跑）+ chain_eval.go（续跑锚点判定）合为一簇：四者共同回答
// 「变更跑完之后，凭什么说它好了」——快照对比之外的确认、受审通道的执行器构造、
// 目标达成复核与续跑、链节点恢复评估。拆开会把「验证」这一件事摊成四个文件却互相调用。
//
// tryGoalContinuation 被 finalizeCore 反向消费，宿主保留一个接口实现壳。
type Core interface {
	contract.PublisherAware // Deps() + Logf/LogWarn + Publisher()
	// Clarifier 澄清面（督导续跑决策：目标未达成时谁来接手）。
	Clarifier() contract.Clarifier
	// Flow 编排引擎面（目标核验只读环节 + 受审执行工具面 + 链节点留痕）。
	Flow() contract.Flow
	// Queue 输入队列面（自动续跑预算闸）。
	Queue() contract.Queue
}

type Verifier struct{ Core }

func New(c Core) *Verifier { return &Verifier{Core: c} }

// 恢复确认两缝（生产=直连 ToolsForServer/Reg.Change；测试注入假工具与编目定义——
// Pool 与 Registry.changes 均为不可直构的具体实现）。
var (
	recoveryToolFor = func(c Core, ctx context.Context, server string, allow []string) (tool.InvokableTool, error) {
		bt, err := c.Flow().ToolsForServer(ctx, server, allow)
		if err != nil {
			return nil, err
		}
		if it, ok := bt.(tool.InvokableTool); ok {
			return it, nil
		}
		return nil, ekiterrors.Newf("server %q 工具非可调用形态", server)
	}
	recoveryChangeLookup = func(c Core, ref string) (*agents.ChangeDef, bool) {
		return c.Deps().Reg.Change(ref)
	}
)

// verifyRemediation 执行后恢复确认入口（executeAndVerify 的验证段后调用）。
func (v *Verifier) VerifyRemediation(ctx context.Context, sess *model.Session, plan *protocol.Report) contract.RecoveryOutcome {
	out := contract.RecoveryOutcome{}
	if v.alertStillFiring(ctx, sess, &out) {
		out.Degraded = true
	}
	if !v.runCuratedVerify(ctx, sess, plan, &out) {
		out.Degraded = true
	}
	return out
}

// alertStillFiring 路 A：true = 告警仍在 firing（未恢复）。溯源缺失/工具不可用 →
// 返回 false（跳过，不算恢复成功也不算失败）。
func (v *Verifier) alertStillFiring(ctx context.Context, sess *model.Session, out *contract.RecoveryOutcome) bool {
	if v.Deps().Pool == nil {
		return false
	}
	evs, err := repo.ListEventsByType(ctx, v.Deps().DB, sess.SessionID, eventbus.EventAlertReceived, 1)
	if err != nil || len(evs) == 0 {
		return false // 非告警来源（人工会话/巡检）——跳过
	}
	var payload struct {
		Fingerprint string `json:"fingerprint"`
	}
	if json.Unmarshal([]byte(evs[0].Payload), &payload) != nil || payload.Fingerprint == "" {
		return false
	}
	inv, terr := recoveryToolFor(v, ctx, "datasources", []string{"am_alerts"})
	if terr != nil {
		return false // Alertmanager 未配置——增益证据缺失，不阻塞
	}
	args, _ := json.Marshal(map[string]any{})
	raw, rerr := inv.InvokableRun(ctx, string(args))
	if rerr != nil {
		out.Notes = append(out.Notes, "告警解除确认查询失败（Alertmanager 不可达）")
		return false
	}
	body := raw // 池已开 TextResult（批次五百一十九），无需剥壳
	firing := strings.Contains(body, payload.Fingerprint)
	if firing {
		out.Evidence = append(out.Evidence, protocol.Evidence{
			Tool:           "am_alerts",
			Snippet:        textutil.TruncEllipsis("alert "+payload.Fingerprint+" 仍在 firing，指标未恢复", 200),
			Interpretation: "恢复确认未通过：告警未解除",
		})
	} else {
		out.Evidence = append(out.Evidence, protocol.Evidence{
			Tool:           "am_alerts",
			Snippet:        textutil.TruncEllipsis("alert "+payload.Fingerprint+" 不在当前活动告警列表", 200),
			Interpretation: "恢复确认通过：告警已解除",
		})
	}
	return firing
}

// runCuratedVerify 路 B：false = 编目 verify_readonly 有非零退出码（未通过）。
// 无编目引用/块未声明验证命令/工具不可用 → 返回 true（跳过）。
func (v *Verifier) runCuratedVerify(ctx context.Context, sess *model.Session, plan *protocol.Report, out *contract.RecoveryOutcome) bool {
	if v.Deps().Pool == nil || plan == nil || plan.Recommendation == nil || plan.Recommendation.ChangeRef == "" {
		return true
	}
	def, ok := recoveryChangeLookup(v, plan.Recommendation.ChangeRef)
	if !ok || def == nil {
		return true // 编目被卸载等——执行已完成，溯源缺失按跳过处理
	}
	if def.Kind == agents.ChangeKindMCPTool {
		return v.runCuratedMCPVerify(ctx, plan, def, out)
	}
	cmds, err := def.RenderVerify(plan.Recommendation.ChangeParams)
	if err != nil || len(cmds) == 0 {
		return true
	}
	inv, terr := recoveryToolFor(v, ctx, "ask-ops", []string{"run_readonly_commands"})
	if terr != nil {
		out.Notes = append(out.Notes, "编目只读验证跳过（ask-ops run_readonly_commands 不可用）")
		return true
	}
	list := make([]any, 0, len(cmds))
	for _, c := range cmds {
		list = append(list, c)
	}
	args, _ := json.Marshal(map[string]any{"host": sess.Host, "commands": list})
	raw, rerr := inv.InvokableRun(ctx, string(args))
	if rerr != nil {
		out.Notes = append(out.Notes, "编目只读验证执行失败（连接层）")
		return true
	}
	body := raw // 池已开 TextResult（批次五百一十九），无需剥壳
	// 形态：{"results":[{"exit_code":n,...}]}；错误形态 {"error":"..."} = 守卫拒绝（按未通过计）。
	if strings.Contains(body, `"error"`) && !strings.Contains(body, `"results"`) {
		out.Evidence = append(out.Evidence, protocol.Evidence{
			Tool:           "run_readonly_commands",
			Snippet:        textutil.TruncEllipsis(body, 200),
			Interpretation: "恢复确认未通过：编目只读验证被守卫拒绝",
		})
		return false
	}
	var res struct {
		Results []struct {
			Command  string `json:"command"`
			ExitCode *int   `json:"exit_code"`
			Output   string `json:"output"`
		} `json:"results"`
	}
	if json.Unmarshal([]byte(body), &res) != nil {
		out.Notes = append(out.Notes, "编目只读验证结果不可解析（按跳过计）")
		return true
	}
	passed := true
	for _, r := range res.Results {
		if r.ExitCode == nil || *r.ExitCode != 0 {
			passed = false
		}
	}
	if passed {
		out.Evidence = append(out.Evidence, protocol.Evidence{
			Tool:           "run_readonly_commands",
			Snippet:        textutil.TruncEllipsis(strings.Join(cmds, " ; "), 200),
			Interpretation: "恢复确认通过：编目变更后只读验证全部零退出",
		})
	} else {
		out.Evidence = append(out.Evidence, protocol.Evidence{
			Tool:           "run_readonly_commands",
			Snippet:        textutil.TruncEllipsis(body, 200),
			Interpretation: "恢复确认未通过：编目变更后只读验证存在非零退出",
		})
	}
	return passed
}

// rune 截断（超长加省略号）的口径单源是 `oagentkit/textx/textutil.TruncEllipsis`
// （批次三百八十九）：本仓原先自写一份私有副本（im/runner/markettool 各一份，
// 语义一致但 n<0 会 panic），同一语义的第四份副本 ⇒ 交给上游。

// runCuratedMCPVerify 路 B（mcp_tool）：执行变更块声明的只读验证工具调用。
// 与命令验证同口径：调用失败=未通过；工具不可用/无声明=跳过（增益证据不阻塞）。
func (v *Verifier) runCuratedMCPVerify(ctx context.Context, plan *protocol.Report, def *agents.ChangeDef,
	out *contract.RecoveryOutcome) bool {
	if plan == nil || plan.Recommendation == nil {
		return true
	}
	calls, err := def.RenderVerifyTools(plan.Recommendation.ChangeParams)
	if err != nil || len(calls) == 0 {
		return true
	}
	passed := true
	for _, call := range calls {
		inv, terr := recoveryToolFor(v, ctx, def.Server, []string{call.Tool})
		if terr != nil {
			out.Notes = append(out.Notes, "mcp_tool 只读验证跳过（"+def.Server+"/"+call.Tool+" 不可用）")
			continue
		}
		args, _ := json.Marshal(call.Args)
		raw, rerr := inv.InvokableRun(ctx, string(args))
		if rerr != nil {
			passed = false
			out.Notes = append(out.Notes, "mcp_tool 只读验证执行失败（连接层）")
			continue
		}
		out.Evidence = append(out.Evidence, protocol.Evidence{
			Tool:           call.Tool,
			Snippet:        textutil.TruncEllipsis(raw, 200),
			Interpretation: "变更后只读验证已执行",
		})
	}
	return passed
}
