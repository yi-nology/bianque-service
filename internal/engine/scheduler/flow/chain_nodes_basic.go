// 链基础节点族（自 chain_nodes.go 拆出）：condition 确定性分支与 tool 只读直调节点。
package flow

import (
	"context"
	"encoding/json"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/runner"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	rpt "git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/report"
	"git.enjoye.top/enjoydream/bianque/internal/metrics"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	ekiterrors "github.com/oekit/pkg/errors"
	"github.com/yi-nology/goagent-kernel/protocol"
)

// settleChainNode 链节点终态收口（批次三百四十七）。agent/tool/condition/execute/notify
// 五类节点各自内联同一套收尾——「写错误 → 迁移终态 → 环节事件 → 画布节点事件 → 节点
// 指标」，逐字复制在链执行面铺了 8 处；此处收成单一入口，差异全部参数化：
//
//   - from：迁移起始态。执行路径 stepRunning；建行即终态的 skip/notify 路径 stepCreated。
//   - to：环节行终态（按 CaseStep 状态机收敛）。
//   - nodeStatus：画布节点状态，空串=同 to。仅 rejected 一类要覆盖——环节行按状态机
//     收敛成 failed，但画布必须显式区分 rejected 供前端渲染被驳回态。
//   - pubLabel：pubStepFinished 的归属标签，空串=链 slug（tool 节点用自身 tool 引用）。
//   - reason：非空才写 SetStepError（成功路径留空）。
//   - observe：节点指标 label，空串=本路径历史上报（提审失败路径即无指标，留空保持原样）。
//
// 迁移失败只告警不阻断：终态收口已在链执行面的收尾位置，中断上报流会掩盖真正的执行结果。
func (e *Engine) settleChainNode(ctx context.Context, sess *model.Session, st *contract.ChainRunState,
	stepID uint64, path, nodeType, from, to, pubLabel, reason, observe, nodeStatus string) {
	if pubLabel == "" {
		pubLabel = st.ChainSlug
	}
	if nodeStatus == "" {
		nodeStatus = to
	}
	if reason != "" {
		_, _ = repo.SetStepError(ctx, e.c.Deps().DB, stepID, reason)
	}
	if _, err := repo.TransitionStep(ctx, e.c.Deps().DB, stepID, from, to); err != nil {
		e.c.Logf("链节点 %s 终态迁移失败(%s→%s): %v", path, from, to, err)
	}
	e.c.Publisher().StepFinished(sess.SessionID, sess.CaseID, stepID, pubLabel, to)
	e.pubChainNode(sess, st, path, nodeType, nodeStatus, nil)
	if observe != "" {
		metrics.ObserveChainNode(nodeType, observe)
	}
}

// skipChainNode 单个未执行节点的 skip 留痕行。
func (e *Engine) skipChainNode(ctx context.Context, sess *model.Session, topID *uint64,
	st *contract.ChainRunState, node agents.ChainStep, path string) {
	label := chainNodeLabel(node)
	nodeType := chainStepTypeOf(node)
	step := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID, ParentStepID: topID,
		Seq: st.NextSeq(), AgentSlug: label, StepType: nodeType, Depth: 2, Status: stepCreated}
	if err := repo.CreateStep(ctx, e.c.Deps().DB, step); err != nil {
		e.c.Logf("链 skip 留痕建行失败: %v", err)
		return
	}
	e.settleChainNode(ctx, sess, st, step.ID, path, nodeType,
		stepCreated, stepSkipped, label, "", "skipped", "")
}

// runToolNode MCP 只读工具直调（不经 LLM）：结果原文截断后作报告进链 artifacts。
// 工具引用形如 server.tool（server 名即 conf mcp.servers 键）；任何失败降级占位不阻塞。
// ⭐ 第三个返回值 = 产物登记号（artifact id，空串=未落库）。
//
// 批次四百二十一：此前 `output.artifact_id` 在变量池里**恒为空串**（调用方写死
// `SetTool(..., "")`）⇒ 控制台变量选择器给的这个键取不到值。aid 在本函数内部生成
// （persistToolArtifact），不回传就出不来 ⇒ 这里显式回传。
func (e *Engine) runToolNode(ctx context.Context, sess *model.Session, topID *uint64,
	st *contract.ChainRunState, node agents.ChainStep, path string) (*protocol.Report, string, error) {
	seq := st.NextSeq()
	step, createErr, startErr := e.startChainStep(ctx, sess, topID, seq, node.Tool, "readonly")
	if createErr != nil {
		dr := rpt.DegradedReport(node.Tool, ekiterrors.Newf("工具节点建行失败: %v", createErr))
		return &dr, "", createErr
	}
	stepID := step.ID
	if startErr != nil {
		e.c.Logf("工具节点启动迁移失败: %v", startErr)
	}
	e.pubChainNode(sess, st, path, "tool", "running", nil)
	// fail 收敛失败路径并回传原始错误（图模型节点级重试要按 error 链判瞬态）。
	fail := func(reason string, cause error) (*protocol.Report, string, error) {
		// 环节行收敛 failed，画布同词；指标按 degraded 上报（降级占位不阻塞他支）。
		e.settleChainNode(ctx, sess, st, stepID, path, "tool",
			stepRunning, stepFailed, node.Tool, reason, "degraded", "")
		dr := rpt.DegradedReport(node.Tool, ekiterrors.Newf("%s", reason))
		if cause == nil {
			cause = ekiterrors.Newf("%s", reason)
		}
		return &dr, "", cause
	}
	server, name, ok := agents.SplitChainToolRef(node.Tool)
	if !ok {
		return fail("工具引用非法（须 server.tool 形式）: "+node.Tool, nil)
	}
	if e.c.Deps().Runner == nil {
		return fail("Runner 未装配（测试直构场景）", nil)
	}
	args := map[string]any{}
	for k, v := range node.Args {
		args[k] = chainRenderValue(v, st, sess.Host)
	}
	raw, _ := json.Marshal(args)
	// 批次五十三（docs/PLUGIN_CONTAINER_SPEC.md §2.3）：链 tool 节点改走 InvokeTool
	// 单点出口——继承禁用检查（此前缺失：页面禁用的 server 链上仍可调）、统一超时与
	// 操作审计门（readonly 白名单 auto_proceed，留痕口径与编排面一致）。
	out, err := e.c.Deps().Runner.InvokeTool(ctx, runner.RunRequest{
		AgentSlug: st.ChainSlug, CaseID: sess.CaseID, SessionID: sess.SessionID,
		Host: sess.Host, Cluster: sess.Cluster, PolicyMode: sess.PolicyMode,
		// Cluster 随带（批次三百四十）：链 tool 节点的集群变体解析与 LLM 面同语义。
	}, server, name, string(raw))
	if err != nil {
		return fail("工具执行失败: "+err.Error(), err)
	}
	text := out // 池已开 TextResult（批次五百一十九），无需剥壳
	// 原文落产物（证据层）：报告体是渲染层（截断给人看），原文完整留底——
	// 此前全文只以 400/600 截断形态进报告且截断点切在 JSON 中间，事后无法
	// 审计与二次分析（bq_artifact 0 行）。落库失败不节点失败（采集已成功），
	// 只记 warn 并在证据解释里注明。
	aid, artTruncated, artErr := e.persistToolArtifact(ctx, sess, seq, node.Tool, text)
	if artErr != nil {
		e.c.Logf("链工具节点采集原文落库失败: tool=%s err=%v", node.Tool, artErr)
	}
	artifactNote := artifactNoteOf(aid, artTruncated, artErr)
	// 报告体先落库再收口：两处写库都在事件发布之前完成，事件流与原实现逐字一致。
	rawRep, _ := json.Marshal(map[string]any{
		"tool": node.Tool, "snippet": firstLineN(text, 400),
		"artifact_id": aid, "artifact_note": artifactNote,
	})
	_ = repo.SetStepReport(ctx, e.c.Deps().DB, stepID, rawRep)
	e.settleChainNode(ctx, sess, st, stepID, path, "tool",
		stepRunning, stepSucceeded, node.Tool, "", "succeeded", "")
	return &protocol.Report{
		AgentName: node.Tool, Domain: "工具采集",
		Symptom:    SymptomLine(sess.Host, st.Input),
		Conclusion: firstLineN(text, 600),
		Evidence: []protocol.Evidence{{Tool: node.Tool, Snippet: firstLineN(text, 400),
			Interpretation: "链内工具节点采集原文（未经 LLM 提炼）" + artifactNote}},
		Confidence: protocol.ConfidenceHigh,
		Summary:    "工具节点采集：" + node.Tool,
		Scope:      "in",
	}, aid, nil
}
