// 受审变更执行（批次九十四）：executeAndVerify 的执行器分流与 ask-ops 适配。
//
// 分流策略：ask-ops run_approved_command 优先（执行凭据逐字绑定命令原文——
// approve-what-you-execute 在工具侧强制；catastrophic 黑名单二道），工具不可用
// （旧版 bianque-tools / server 未配置）回退 terminal-assistant shell_execute
// 既有路径（降级留痕事件）。RealRun 的逐步执行骨架对两条通道透明。
package scheduler

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"
	"git.enjoye.top/enjoydream/bianque/internal/engine/runner"
	"git.enjoye.top/enjoydream/bianque/internal/model"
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
		code := "INVALID_TOKEN"
		if strings.Contains(msg, "catastrophic") {
			code = "BLACKLISTED"
		} else if strings.Contains(msg, "timed out") {
			code = "EXECUTION_TIMEOUT"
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

// buildExecutor 执行器分流（批次九十四）：ask-ops run_approved_command 优先——
// 每步一张执行凭据（cmd_hash 绑定该步命令原文），approve-what-you-execute 在
// 工具侧强制；ask-ops 未装配该工具（旧版 bianque-tools / server 未配置）回退
// terminal-assistant shell_execute 既有路径。超时防护：ask-ops 通道以工具自身
// timeout_seconds 预算为主（变更动作缺省 120s，远超只读探测），外层
// WithTimeoutFor 取 max(execTimeout, 单步预算+30s)；shell 通道维持 execTimeout。
func (s *Scheduler) buildExecutor(ctx context.Context, sess *model.Session, approvalID string, plan *protocol.Report) (tool.InvokableTool, string, error) {
	if plan == nil || plan.Recommendation == nil {
		return nil, "", fmt.Errorf("方案为空或无执行建议")
	}
	steps := plan.Recommendation.Steps.Std()
	if askTool, terr := s.toolsForServer(ctx, "ask-ops", []string{"run_approved_command"}); terr == nil {
		if at, iok := askTool.(tool.InvokableTool); iok {
			toks := make([]string, 0, len(steps))
			for _, st := range steps {
				tok, merr := s.d().Gate.MintExecToken(ctx, approvalID, sess.Host, []string{st})
				if merr != nil {
					return nil, "", fmt.Errorf("执行凭据签发失败: %w", merr)
				}
				toks = append(toks, tok)
			}
			sec := approvedTimeoutSeconds(s.execTimeout())
			base := &approvedExecTool{ask: at, approvalID: approvalID, host: sess.Host, tokens: toks, timeoutSec: sec}
			return runner.WithTimeoutFor(max(s.execTimeout(), time.Duration(sec+30)*time.Second), base),
				"ask-ops/run_approved_command", nil
		}
	}
	// 回退：terminal-assistant shell_execute（既有路径；凭据不绑定命令原文，
	// approve-what-you-execute 由 RealRun 逐步透传+工具侧安全门承担）。
	shellTool, terr := s.toolsForServer(ctx, "terminal-assistant", []string{"shell_execute"})
	if terr != nil {
		return nil, "", terr
	}
	st, iok := shellTool.(tool.InvokableTool)
	if !iok {
		return nil, "", fmt.Errorf("shell_execute 不是可调用工具")
	}
	return runner.WithTimeoutFor(s.execTimeout(), st), "terminal-assistant/shell_execute", nil
}

// applyCuratedChange 编目处方渲染（批次九十四）：报告 change_ref+params →
// Registry 编目模板代入 → 最终 steps（planHash/审批卡/执行凭据全部以渲染后
// 命令计）。request_type 取编目声明（编目是权威——自由填写的类别与编目命令
// 面不符属治理错配）；编目风险档落 CuratedRisk（submitForApproval 的引擎
// 基线取 max(分档, 编目档)，LLM 评估仍只升不降）。
func (s *Scheduler) applyCuratedChange(plan *protocol.Report) error {
	if plan == nil || plan.Recommendation == nil || plan.Recommendation.ChangeRef == "" {
		return nil
	}
	ref := plan.Recommendation.ChangeRef
	def, ok := s.d().Reg.Change(ref)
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
	s.logf("编目处方渲染: change_ref=%s pack=%s commands=%d risk=%d", ref, def.Pack, len(cmds), def.Risk)
	return nil
}
