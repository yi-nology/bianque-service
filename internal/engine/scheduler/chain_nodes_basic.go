// 链基础节点族（自 chain_nodes.go 拆出）：condition 确定性分支与 tool 只读直调节点。
package scheduler

import (
	"context"
	"encoding/json"
	"fmt"
	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"
	"git.enjoye.top/enjoydream/bianque/internal/engine/runner"
	"git.enjoye.top/enjoydream/bianque/internal/metrics"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// runConditionNode 确定性分支：判定+选路+未选分支 skip 留痕。无报告产出，不进聚合。
func (s *Scheduler) runConditionNode(ctx context.Context, sess *model.Session, topID *uint64, st *chainRunState, node agents.ChainStep, path string) {
	take := evalChainWhen(*node.When, st.input, st.last)
	branch := "else"
	chosen := node.Else
	skipped := node.Then
	if take {
		chosen, skipped, branch = node.Then, node.Else, "then"
	}
	// 未命中分支整枝 skip 留痕（扁平遍历，每个节点一行——审计可数「没走哪条路」）
	skippedPrefix := path + "/then/"
	if branch == "then" {
		skippedPrefix = path + "/else/"
	}
	s.markBranchSkipped(ctx, sess, topID, st, skipped, skippedPrefix)
	metrics.ObserveChainNode("condition", "succeeded")
	s.pub(sess.SessionID, sess.CaseID, nil, eventbus.EventChainCondition, "info", map[string]any{
		"chain": st.chainSlug, "path": path, "field": node.When.Field, "op": node.When.Op, "value": node.When.Value,
		"branch": branch, "confidence": confidenceString(st.last),
	})
	s.pubChainNode(sess, st, path, "condition", "succeeded", map[string]any{"branch": branch})
	if len(chosen) > 0 {
		_ = s.execChainSteps(ctx, sess, topID, chosen, st, path+"/"+branch+"/") // 递归：分支节点与主干同一父环节
	}
}

// markBranchSkipped 未命中分支的节点逐个落 skipped 环节行（created→skipped 合法迁移）。
// prefix 为分支容器前缀（与画布节点 id 同构），skip 留痕与执行留痕同一套路径。
func (s *Scheduler) markBranchSkipped(ctx context.Context, sess *model.Session, topID *uint64,
	st *chainRunState, branch []agents.ChainStep, prefix string) {
	walkChainPaths(prefix, branch, func(node agents.ChainStep, path string) {
		s.skipChainNode(ctx, sess, topID, st, node, path)
	})
}

// walkChainPaths 带路径先序遍历（skip 留痕需要与画布同构的节点路径）。
func walkChainPaths(prefix string, steps []agents.ChainStep, fn func(agents.ChainStep, string)) {
	for i, n := range steps {
		p := prefix + fmt.Sprintf("%d", i)
		fn(n, p)
		switch agents.ChainStepType(n) {
		case "condition":
			walkChainPaths(p+"/then/", n.Then, fn)
			walkChainPaths(p+"/else/", n.Else, fn)
		case "parallel":
			for bi, br := range n.Branches {
				walkChainPaths(fmt.Sprintf("%s/branch/%d/", p, bi), br.Steps, fn)
			}
		}
	}
}

// skipChainNode 单个未执行节点的 skip 留痕行。
func (s *Scheduler) skipChainNode(ctx context.Context, sess *model.Session, topID *uint64,
	st *chainRunState, node agents.ChainStep, path string) {
	label := chainNodeLabel(node)
	step := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID, ParentStepID: topID,
		Seq: st.nextSeq(), AgentSlug: label, StepType: chainNodeTypeOf(node), Depth: 2, Status: stepCreated}
	if err := repo.CreateStep(ctx, s.d().DB, step); err != nil {
		s.logf("链 skip 留痕建行失败: %v", err)
		return
	}
	if _, err := repo.TransitionStep(ctx, s.d().DB, step.ID, stepCreated, stepSkipped); err != nil {
		s.logf("链 skip 迁移失败: %v", err)
	}
	s.pubStepFinished(sess.SessionID, sess.CaseID, step.ID, label, stepSkipped)
	s.pubChainNode(sess, st, path, chainStepTypeOf(node), "skipped", nil)
	metrics.ObserveChainNode(chainStepTypeOf(node), "skipped")
}

// runToolNode MCP 只读工具直调（不经 LLM）：结果原文截断后作报告进链 artifacts。
// 工具引用形如 server.tool（server 名即 conf mcp.servers 键）；任何失败降级占位不阻塞。
func (s *Scheduler) runToolNode(ctx context.Context, sess *model.Session, topID *uint64,
	st *chainRunState, node agents.ChainStep, path string) *protocol.Report {
	step, createErr, startErr := s.startChainStep(ctx, sess, topID, st.nextSeq(), node.Tool, "readonly")
	if createErr != nil {
		dr := degradedReport(node.Tool, fmt.Errorf("工具节点建行失败: %v", createErr))
		return &dr
	}
	stepID := step.ID
	if startErr != nil {
		s.logf("工具节点启动迁移失败: %v", startErr)
	}
	s.pubChainNode(sess, st, path, "tool", "running", nil)
	fail := func(reason string) *protocol.Report {
		_, _ = repo.SetStepError(ctx, s.d().DB, stepID, reason)
		_, _ = repo.TransitionStep(ctx, s.d().DB, stepID, stepRunning, stepFailed)
		s.pubStepFinished(sess.SessionID, sess.CaseID, stepID, node.Tool, stepFailed)
		s.pubChainNode(sess, st, path, "tool", "failed", nil)
		metrics.ObserveChainNode("tool", "degraded")
		dr := degradedReport(node.Tool, fmt.Errorf("%s", reason))
		return &dr
	}
	server, name, ok := splitChainToolRef(node.Tool)
	if !ok {
		return fail("工具引用非法（须 server.tool 形式）: " + node.Tool)
	}
	if s.d().Runner == nil {
		return fail("Runner 未装配（测试直构场景）")
	}
	args := map[string]any{}
	for k, v := range node.Args {
		args[k] = chainRenderValue(v, st, sess.Host)
	}
	raw, _ := json.Marshal(args)
	// 批次五十三（docs/PLUGIN_CONTAINER_SPEC.md §2.3）：链 tool 节点改走 InvokeTool
	// 单点出口——继承禁用检查（此前缺失：页面禁用的 server 链上仍可调）、统一超时与
	// 操作审计门（readonly 白名单 auto_proceed，留痕口径与编排面一致）。
	out, err := s.d().Runner.InvokeTool(ctx, runner.RunRequest{
		AgentSlug: st.chainSlug, CaseID: sess.CaseID, SessionID: sess.SessionID,
		Host: sess.Host, Cluster: sess.Cluster, PolicyMode: sess.PolicyMode,
		// Cluster 随带（批次三百四十）：链 tool 节点的集群变体解析与 LLM 面同语义。
	}, server, name, string(raw))
	if err != nil {
		return fail("工具执行失败: " + err.Error())
	}
	text := protocol.UnwrapMCPText(out)
	_, _ = repo.TransitionStep(ctx, s.d().DB, stepID, stepRunning, stepSucceeded)
	rawRep, _ := json.Marshal(map[string]any{"tool": node.Tool, "snippet": firstLineN(text, 400)})
	_ = repo.SetStepReport(ctx, s.d().DB, stepID, rawRep)
	s.pubStepFinished(sess.SessionID, sess.CaseID, stepID, node.Tool, stepSucceeded)
	s.pubChainNode(sess, st, path, "tool", "succeeded", nil)
	metrics.ObserveChainNode("tool", "succeeded")
	return &protocol.Report{
		AgentName: node.Tool, Domain: "工具采集",
		Symptom:    symptomLine(sess.Host, st.input),
		Conclusion: firstLineN(text, 600),
		Evidence: []protocol.Evidence{{Tool: node.Tool, Snippet: firstLineN(text, 400),
			Interpretation: "链内工具节点采集原文（未经 LLM 提炼）"}},
		Confidence: protocol.ConfidenceHigh,
		Summary:    "工具节点采集：" + node.Tool,
		Scope:      "in",
	}
}
