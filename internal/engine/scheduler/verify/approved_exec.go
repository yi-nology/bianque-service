// 受审变更执行（批次九十四）：executeAndVerify 的执行器与 ask-ops 适配。
//
// 唯一执行通道：ask-ops run_approved_command（执行凭据逐字绑定命令原文——
// approve-what-you-execute 在工具侧强制；catastrophic 黑名单二道）。旧版
// bianque-tools 时代的 terminal-assistant shell_execute 回退已删（2026-10-07
// 兼容清扫）：受审执行不再有无凭据旁路，ask-ops 未装配即报错指引装包。
// 超时防护：ask-ops 通道以工具自身 timeout_seconds 预算为主（变更动作缺省
// 120s，远超只读探测），外层 WithTimeoutFor 取 max(execTimeout, 单步预算+30s)。
package verify

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"

	"gorm.io/gorm"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
	"github.com/oekit/pkg/stringx"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"

	"git.enjoye.top/enjoydream/bianque/internal/engine/runner"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/yi-nology/goagent-kernel/protocol"
)

// approvedTimeoutSeconds ask-ops 变更通道的单命令预算（工具侧钳制 5-600 同源；
// 平台侧传工具入参）。缺省 120s：装包/重载服务远超只读探测预算；上限 600s
// 对齐工具侧 clamp 上界。
func approvedTimeoutSeconds(execTimeout time.Duration) int {
	sec := int(execTimeout / time.Second)
	if sec <= 0 {
		return 120
	}
	return min(max(sec, 5), 600)
}

// approvedExecTool ask-ops run_approved_command 适配器：RealRun 的 shell_execute
// 契约（入参 {"host","command"}、出参 shellResult 形态 JSON）适配到受审变更通道。
// 每步消费一张签发时预铸的执行凭据（与计划步骤一一对应；cmd_hash 不匹配即被
// 工具侧拒——乱序/改写自检）。
type approvedExecTool struct {
	ask        tool.InvokableTool // ask-ops run_approved_command
	approvalID string
	host       string
	tokens     []string
	timeoutSec int
	next       int
	// gate mint 凭据一次性核销闸（M1d 派发站；nil=旧形态不核销——测试桩兼容）。
	gate contract.ApprovalGate
}

// approvedResult askops runApprovedPayload 形态（工具侧裸 dict；错误形态 {"error":...}）。
type approvedResult struct {
	Command    string `json:"command"`
	ApprovalID string `json:"approval_id"`
	Output     string `json:"output"`
	ExitCode   *int   `json:"exit_code"`
	Truncated  bool   `json:"truncated"`
	TimedOut   bool   `json:"timed_out"`
}

// synthShellOK/Err 合成 RealRun 可解析的 shellResult 形态（success 键谓词命中）。
func synthShellOK(stdout string, exitCode int) string {
	b, _ := json.Marshal(map[string]any{
		"success": exitCode == 0,
		"data":    map[string]any{"stdout": stdout, "stderr": "", "exit_code": exitCode},
	})
	return string(b)
}

func synthShellErr(code, msg string) string {
	b, _ := json.Marshal(map[string]any{
		"success": false,
		"error":   map[string]any{"code": code, "message": msg, "suggestion": ""},
	})
	return string(b)
}

// InvokableRun 单步执行：取下一张凭据 → 调 run_approved_command → 结果译回
// shellResult 契约（拒绝/超时/非零退出码均译失败形态，RealRun fail-fast 语义不变）。
func (a *approvedExecTool) InvokableRun(ctx context.Context, args string, _ ...tool.Option) (string, error) {
	var in struct {
		Host    string `json:"host"`
		Command string `json:"command"`
	}
	if err := json.Unmarshal([]byte(args), &in); err != nil {
		return synthShellErr("INVALID_PARAMS", "受审执行参数解析失败: "+err.Error()), nil
	}
	if a.next >= len(a.tokens) {
		return synthShellErr("INVALID_TOKEN", "执行凭据已耗尽（执行步骤数超出签发集，拒绝执行）"), nil
	}
	tok := a.tokens[a.next]
	a.next++
	if tok == "" {
		// 部分放行（批736）：未放行步骤确定性跳过——成功形态携带 skipped 标记，
		// 执行器循环继续（RealRun evidence 如实标注；不经 LLM 判断、不落目标机）。
		return synthShellOK("[skipped] 该步骤未被本次审批放行（部分放行模式），未执行", 0), nil
	}
	// mint 凭据一次性核销（M1d 派发站闸）：表层持久（bq_exec_nonce），跨重启/
	// 跨副本有效——工具侧进程内 nonce 为第二层。false = 重放或凭据不可信，
	// 确定性拒绝派发（不触达目标机）。
	if a.gate != nil {
		ok, rerr := a.gate.RedeemExecNonce(ctx, a.host, a.approvalID, in.Command, tok)
		if rerr != nil {
			return "", rerr
		}
		if !ok {
			return synthShellErr("INVALID_TOKEN", "执行凭据已被核销（重放拒绝），未执行"), nil
		}
	}
	call, _ := json.Marshal(map[string]any{
		"host": a.host, "command": in.Command,
		"approval_id": a.approvalID, "token": tok,
		"timeout_seconds": a.timeoutSec,
	})
	raw, err := a.ask.InvokableRun(ctx, string(call))
	if err != nil {
		return "", err
	}
	return translateApprovedResult(raw), nil
}

// Info eino BaseTool 契约：委托底层 ask-ops 工具的元信息（名字/描述透传，审计与
// 展示面不感知适配层）。
func (a *approvedExecTool) Info(ctx context.Context) (*schema.ToolInfo, error) {
	return a.ask.Info(ctx)
}

// translateApprovedResult askops 结果 → shellResult 契约。
//
// 错误码来源：ask-ops 受审路径回 `{"error": "<msg>", "error_code": "<CODE>"}`
// （tools/result.BareErrorCode 生产侧落码）。此前这里对 error **文本**做子串判定——
// 判 "catastrophic" 与 "timed out" 两个魔数——文案一改就静默误归类，且误归类直接写进
// 审计事件（凭据拒绝/黑名单/超时的处置面完全不同）。现在按码读；码缺失（旧版
// ask-ops 包）回落 INVALID_TOKEN（与存量默认一致，是"本次未执行成功"的保守侧）。
func translateApprovedResult(inner string) string {
	var probe map[string]any
	if json.Unmarshal([]byte(inner), &probe) != nil {
		return synthShellErr("NOT_SUPPORTED", "执行器返回无法解析: "+firstLineOf(inner))
	}
	if errMsg, hasErr := probe["error"]; hasErr {
		msg, _ := errMsg.(string)
		if msg == "" {
			msg = "执行器返回错误"
		}
		// 拒绝文案已带审批流指路；凭据类错误统一 INVALID_TOKEN 语义供审计门归类。
		code, _ := probe["error_code"].(string)
		if code == "" {
			code = "INVALID_TOKEN"
		}
		return synthShellErr(code, msg)
	}
	var p approvedResult
	if err := json.Unmarshal([]byte(inner), &p); err != nil {
		return synthShellErr("NOT_SUPPORTED", "执行器结果形态不符: "+firstLineOf(inner))
	}
	if p.TimedOut {
		return synthShellErr("EXECUTION_TIMEOUT", "变更命令超时（已收部分输出见 execution 事件）")
	}
	exit := 0
	if p.ExitCode != nil {
		exit = *p.ExitCode
	}
	return synthShellOK(p.Output, exit)
}

func firstLineOf(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	// TruncBytes：按字节截断（修复旧实现可能切断多字节字符产出乱码的问题）。
	t, _ := stringx.TruncBytes(s, 200)
	return t
}

// approvedStepsFromRow 读审批行的部分放行步骤集（批736）：返回 nil=行缺失/
// 空串/解析失败=全量放行（与 plan.approvedStepFilter 同口径 fail-open）。
func approvedStepsFromRow(ctx context.Context, db *gorm.DB, approvalID string) map[int]bool {
	if db == nil {
		return nil
	}
	var row struct{ ApprovedSteps string }
	if err := db.WithContext(ctx).Table("bq_approval").
		Select("approved_steps").Where("approval_id = ?", approvalID).
		Scan(&row).Error; err != nil || row.ApprovedSteps == "" {
		return nil
	}
	var seqs []int
	if err := json.Unmarshal([]byte(row.ApprovedSteps), &seqs); err != nil || len(seqs) == 0 {
		return nil
	}
	allow := make(map[int]bool, len(seqs))
	for _, n := range seqs {
		allow[n] = true
	}
	return allow
}

// buildExecutor 受审执行器（批次九十四）：每步一张执行凭据（cmd_hash 绑定该步命令
// 原文），approve-what-you-execute 由工具侧强制。
func (v *Verifier) BuildExecutor(ctx context.Context, sess *model.Session, approvalID string, plan *protocol.Report) (tool.InvokableTool, string, error) {
	if plan == nil || plan.Recommendation == nil {
		return nil, "", ekiterrors.New("方案为空或无执行建议")
	}
	steps := plan.Recommendation.Steps.Std()
	// mcp_tool 变更块：平台代调包声明写工具（不再走 ask-ops 命令通道）。
	if ref := plan.Recommendation.ChangeRef; ref != "" {
		if def, ok := v.Deps().Reg.Change(ref); ok && def.Kind == agents.ChangeKindMCPTool {
			return v.buildMCPExecutor(ctx, sess, approvalID, plan, def)
		}
	}
	askTool, terr := v.Flow().ToolsForServer(ctx, "ask-ops", []string{"run_approved_command"})
	if terr != nil {
		return nil, "", ekiterrors.Wrap(terr, "ask-ops run_approved_command 未装配（受审执行唯一通道，无凭据旁路；检查 ask-ops 包装与 server 配置）")
	}
	at, iok := askTool.(tool.InvokableTool)
	if !iok {
		return nil, "", ekiterrors.New("ask-ops run_approved_command 不是可调用工具")
	}
	toks := make([]string, 0, len(steps))
	// 部分放行（批736）：审批行声明了步骤子集 ⇒ 只为放行步签发凭据，未放行位
	// 留空 ⇒ InvokableRun 对空凭据位返回确定性 SKIPPED 成功形态（执行器循环
	// 跳过继续，不经 LLM 判断）。空集=全量放行，行为与既往逐字一致。
	allow := approvedStepsFromRow(ctx, v.Deps().DB, approvalID)
	for i, st := range steps {
		if len(allow) > 0 && !allow[i+1] {
			toks = append(toks, "") // 未放行位：SKIPPED 占位（见 InvokableRun）
			continue
		}
		tok, merr := v.Deps().Gate.MintExecToken(ctx, approvalID, sess.Host, []string{st})
		if merr != nil {
			return nil, "", ekiterrors.Wrap(merr, "执行凭据签发失败")
		}
		toks = append(toks, tok)
	}
	sec := approvedTimeoutSeconds(contract.ExecTimeout(v.Deps()))
	base := &approvedExecTool{ask: at, approvalID: approvalID, host: sess.Host, tokens: toks, timeoutSec: sec, gate: v.Deps().Gate}
	return runner.WithTimeoutFor(max(contract.ExecTimeout(v.Deps()), time.Duration(sec+30)*time.Second), base),
		"ask-ops/run_approved_command", nil
}

// buildMCPExecutor mcp_tool 变更块执行器：平台代调包声明写工具。
//
// 安全语义与命令通道对齐：审批后的步骤原文（`mcp:<server>/<tool> <json>`）在
// InvokableRun 里逐字比对（approve-what-you-execute），不接受执行期改写；工具名/
// 固定参数由变更块渲染产生，LLM 无法替换。执行凭据不发给 MCP server（它只认
// Bearer/业务鉴权），审批决策本身是平台侧的门。
func (v *Verifier) buildMCPExecutor(ctx context.Context, _ *model.Session, approvalID string,
	plan *protocol.Report, def *agents.ChangeDef) (tool.InvokableTool, string, error) {
	steps := plan.Recommendation.Steps.Std()
	if len(steps) != 1 {
		return nil, "", ekiterrors.Newf("mcp_tool 变更块只允许单步动作（实际 %d 步）", len(steps))
	}
	step := strings.TrimSpace(steps[0])
	server, toolName, _, err := parseMCPAction(step)
	if err != nil {
		return nil, "", ekiterrors.Wrap(err, "mcp_tool 动作非法")
	}
	if server != def.Server || toolName != def.Tool {
		return nil, "", ekiterrors.Newf("mcp_tool 动作 %s/%s 与变更块声明 %s/%s 不一致", server, toolName, def.Server, def.Tool)
	}
	bt, terr := v.Flow().ToolsForServer(ctx, def.Server, []string{def.Tool})
	if terr != nil {
		return nil, "", ekiterrors.Wrapf(terr, "MCP 写工具 %s/%s 未装配（检查 server 激活与包工具面）", def.Server, def.Tool)
	}
	it, ok := bt.(tool.InvokableTool)
	if !ok {
		return nil, "", ekiterrors.Newf("MCP 写工具 %s/%s 不是可调用工具", def.Server, def.Tool)
	}
	v.Logf("受审 MCP 工具执行: approval=%s change=%s tool=%s/%s", approvalID, def.Slug, def.Server, def.Tool)
	timeout := contract.ExecTimeout(v.Deps())
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	return runner.WithTimeoutFor(timeout, &approvedMCPTool{
		inner: it, approvalID: approvalID, server: def.Server, tool: def.Tool, step: step,
	}), "mcp:" + def.Server + "/" + def.Tool, nil
}

// approvedMCPTool 把 RealRun 的 {"host","command"} 调用适配成 MCP 工具调用。
type approvedMCPTool struct {
	inner      tool.InvokableTool
	approvalID string
	server     string
	tool       string
	step       string
}

func (a *approvedMCPTool) Info(ctx context.Context) (*schema.ToolInfo, error) {
	return a.inner.Info(ctx)
}

func (a *approvedMCPTool) InvokableRun(ctx context.Context, args string, _ ...tool.Option) (string, error) {
	var in struct {
		Command string `json:"command"`
	}
	if err := json.Unmarshal([]byte(args), &in); err != nil {
		return synthShellErr("INVALID_PARAMS", "受审 MCP 执行参数解析失败: "+err.Error()), nil
	}
	if strings.TrimSpace(in.Command) != a.step {
		return synthShellErr("PLAN_MISMATCH", "执行动作与审批方案不一致（approve-what-you-execute）"), nil
	}
	server, toolName, payload, err := parseMCPAction(a.step)
	if err != nil || server != a.server || toolName != a.tool {
		return synthShellErr("INVALID_ACTION", "审批动作与 MCP 工具声明不一致"), nil
	}
	raw, rerr := a.inner.InvokableRun(ctx, payload)
	if rerr != nil {
		return synthShellErr("MCP_TOOL_ERROR", rerr.Error()), nil
	}
	return synthShellOK(raw, 0), nil
}

// parseMCPAction 解析 `mcp:<server>/<tool> <json>`。
func parseMCPAction(step string) (server, toolName, payload string, err error) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(step), "mcp:")
	if !ok {
		return "", "", "", ekiterrors.New("动作不是 mcp: 前缀")
	}
	target, payload, ok := strings.Cut(rest, " ")
	if !ok || strings.TrimSpace(payload) == "" {
		return "", "", "", ekiterrors.New("动作缺参数 JSON")
	}
	server, toolName, ok = strings.Cut(target, "/")
	if !ok || strings.TrimSpace(server) == "" || strings.TrimSpace(toolName) == "" {
		return "", "", "", ekiterrors.New("动作缺 server/tool")
	}
	var probe map[string]any
	if json.Unmarshal([]byte(payload), &probe) != nil {
		return "", "", "", ekiterrors.New("动作参数不是 JSON 对象")
	}
	return server, toolName, payload, nil
}

// applyCuratedChange 编目处方渲染（批次九十四）：报告 change_ref+params →
// Registry 编目模板代入 → 最终 steps（planHash/审批卡/执行凭据全部以渲染后
// 命令计）。request_type 取编目声明（编目是权威——自由填写的类别与编目命令
// 面不符属治理错配）；编目风险档落 CuratedRisk（submitForApproval 的引擎
// 基线取 max(分档, 编目档)，LLM 评估仍只升不降）。
func (v *Verifier) ApplyCuratedChange(plan *protocol.Report) error {
	if plan == nil || plan.Recommendation == nil || plan.Recommendation.ChangeRef == "" {
		return nil
	}
	ref := plan.Recommendation.ChangeRef
	def, ok := v.Deps().Reg.Change(ref)
	if !ok {
		return ekiterrors.Newf("处方引用的变更块 %q 未安装（检查包安装与版本；编目清单见包 changes/ 目录）", ref)
	}
	cmds, err := def.Render(plan.Recommendation.ChangeParams)
	if err != nil {
		return ekiterrors.Wrapf(err, "变更块 %q 渲染失败", ref)
	}
	plan.Recommendation.Steps = protocol.StringList(cmds)
	plan.Recommendation.CuratedRisk = def.Risk
	if def.RequestType != "" {
		plan.RequestType = def.RequestType
	}
	v.Logf("编目处方渲染: change_ref=%s pack=%s commands=%d risk=%d", ref, def.Pack, len(cmds), def.Risk)
	return nil
}
