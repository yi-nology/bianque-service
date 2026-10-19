// 受审变更执行（批次九十四）：executeAndVerify 的执行器与 ask-ops 适配。
//
// 唯一执行通道：ask-ops run_approved_command（执行凭据逐字绑定命令原文——
// approve-what-you-execute 在工具侧强制；catastrophic 黑名单二道）。旧版
// bianque-tools 时代的 terminal-assistant shell_execute 回退已删（2026-10-07
// 兼容清扫）：受审执行不再有无凭据旁路，ask-ops 未装配即报错指引装包。
// 超时防护：ask-ops 通道以工具自身 timeout_seconds 预算为主（变更动作缺省
// 120s，远超只读探测），外层 WithTimeoutFor 取 max(execTimeout, 单步预算+30s)。
package scheduler

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

	"git.enjoye.top/enjoydream/bianque/internal/engine/runner"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/yi-nology/agent-harness/protocol"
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
	call, _ := json.Marshal(map[string]any{
		"host": a.host, "command": in.Command,
		"approval_id": a.approvalID, "token": tok,
		"timeout_seconds": a.timeoutSec,
	})
	raw, err := a.ask.InvokableRun(ctx, string(call))
	if err != nil {
		return "", err
	}
	return translateApprovedResult(protocol.UnwrapMCPText(raw)), nil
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
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

// executorShortName 审计门 op.Tool 用短名（run_approved_command|shell_execute）。
func executorShortName(name string) string {
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		return name[i+1:]
	}
	return name
}

// buildExecutor 受审执行器（批次九十四）：每步一张执行凭据（cmd_hash 绑定该步命令
// 原文），approve-what-you-execute 由工具侧强制。
func (v *verifier) buildExecutor(ctx context.Context, sess *model.Session, approvalID string, plan *protocol.Report) (tool.InvokableTool, string, error) {
	if plan == nil || plan.Recommendation == nil {
		return nil, "", fmt.Errorf("方案为空或无执行建议")
	}
	steps := plan.Recommendation.Steps.Std()
	askTool, terr := v.flow().toolsForServer(ctx, "ask-ops", []string{"run_approved_command"})
	if terr != nil {
		return nil, "", fmt.Errorf("ask-ops run_approved_command 未装配（受审执行唯一通道，无凭据旁路；检查 ask-ops 包装与 server 配置）: %w", terr)
	}
	at, iok := askTool.(tool.InvokableTool)
	if !iok {
		return nil, "", fmt.Errorf("ask-ops run_approved_command 不是可调用工具")
	}
	toks := make([]string, 0, len(steps))
	for _, st := range steps {
		tok, merr := v.d().Gate.MintExecToken(ctx, approvalID, sess.Host, []string{st})
		if merr != nil {
			return nil, "", fmt.Errorf("执行凭据签发失败: %w", merr)
		}
		toks = append(toks, tok)
	}
	sec := approvedTimeoutSeconds(v.execTimeout())
	base := &approvedExecTool{ask: at, approvalID: approvalID, host: sess.Host, tokens: toks, timeoutSec: sec}
	return runner.WithTimeoutFor(max(v.execTimeout(), time.Duration(sec+30)*time.Second), base),
		"ask-ops/run_approved_command", nil
}

// applyCuratedChange 编目处方渲染（批次九十四）：报告 change_ref+params →
// Registry 编目模板代入 → 最终 steps（planHash/审批卡/执行凭据全部以渲染后
// 命令计）。request_type 取编目声明（编目是权威——自由填写的类别与编目命令
// 面不符属治理错配）；编目风险档落 CuratedRisk（submitForApproval 的引擎
// 基线取 max(分档, 编目档)，LLM 评估仍只升不降）。
func (v *verifier) applyCuratedChange(plan *protocol.Report) error {
	if plan == nil || plan.Recommendation == nil || plan.Recommendation.ChangeRef == "" {
		return nil
	}
	ref := plan.Recommendation.ChangeRef
	def, ok := v.d().Reg.Change(ref)
	if !ok {
		return fmt.Errorf("处方引用的变更块 %q 未安装（检查包安装与版本；编目清单见包 changes/ 目录）", ref)
	}
	cmds, err := def.Render(plan.Recommendation.ChangeParams)
	if err != nil {
		return fmt.Errorf("变更块 %q 渲染失败: %w", ref, err)
	}
	plan.Recommendation.Steps = protocol.StringList(cmds)
	plan.Recommendation.CuratedRisk = def.Risk
	if def.RequestType != "" {
		plan.RequestType = def.RequestType
	}
	v.logf("编目处方渲染: change_ref=%s pack=%s commands=%d risk=%d", ref, def.Pack, len(cmds), def.Risk)
	return nil
}
