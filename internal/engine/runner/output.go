// A3/A4 工具面输出治理（spec 2026-09-14-aiops-uplift-design §3/§4）：
// budgetTool 输出预算（超限头尾截断+全文落盘 spills/，HolmesGPT output transformer 同思路）；
// redactTool 低敏感掩码（K8sGPT anonymize 同思路：IPv4/注册主机名 → «Tn»，报告面 Restore 回填）。
package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"git.enjoye.top/enjoydream/agentkit/logredact"
	"github.com/cloudwego/eino/components/tool"

	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"
)

// budgetTool 输出预算装饰器：超限保留头尾各 40%，中段省略并落盘全文。
// 落盘的是原始输出（本地 0600，排障价值优先）；进 LLM 的截断文带重查提示，
// 引导模型用过滤参数缩小范围而非重塞全文（上下文预算守卫）。
type budgetTool struct {
	budget   int
	spillDir string // <root>/<sessionID>（惰性创建）
	tool.InvokableTool
}

// WithOutputBudget 输出预算装饰（budget≤0 原样返回=关闭；装配在 timeout/audit 之外=最外层，
// 看到的是返回给 LLM 的最终输出）。
func WithOutputBudget(budget int, spillRoot string, req RunRequest, t tool.InvokableTool) tool.InvokableTool {
	if budget <= 0 {
		return t
	}
	return budgetTool{budget: budget, spillDir: filepath.Join(spillRoot, req.SessionID), InvokableTool: t}
}

func (t budgetTool) InvokableRun(ctx context.Context, args string, opts ...tool.Option) (string, error) {
	out, err := t.InvokableTool.InvokableRun(ctx, args, opts...)
	if err != nil || len(out) <= t.budget {
		return out, err
	}
	headLen := clampRuneBoundary(out, t.budget*2/5)
	tailLen := clampRuneBoundary(out, t.budget*2/5)
	omit := len(out) - headLen - tailLen
	note := fmt.Sprintf("\n…【输出超预算已截断：省略中段 %d 字节（全长 %d），建议改用工具的过滤/分页参数缩小范围重查】…\n", omit, len(out))
	if p, werr := t.spill(out); werr == nil {
		note = fmt.Sprintf("\n…【输出超预算已截断：省略中段 %d 字节（全长 %d）；全文已落盘: %s；建议改用工具的过滤/分页参数缩小范围重查】…\n", omit, len(out), p)
	}
	return out[:headLen] + note + out[len(out)-tailLen:], nil
}

func (t budgetTool) spill(content string) (string, error) {
	if t.spillDir == "" {
		return "", fmt.Errorf("spill dir 未配置")
	}
	if err := os.MkdirAll(t.spillDir, 0o700); err != nil {
		return "", err
	}
	p := filepath.Join(t.spillDir, fmt.Sprintf("%d-spill.txt", time.Now().UnixNano()))
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		return "", err
	}
	return p, nil
}

// clampRuneBoundary 回退到 UTF-8 字符边界（工具输出常含中文，避免切出非法字节）。
func clampRuneBoundary(s string, n int) int {
	if n >= len(s) {
		return len(s)
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return n
}

// redactTool 低敏感掩码装饰器：工具输出进 LLM 前掩码（«Tn»）；令牌回填在报告面 Restore。
type redactTool struct {
	masker *logredact.Masker
	tool.InvokableTool
}

// WithRedactMask 掩码装饰（masker=nil 原样返回=关闭）。
func WithRedactMask(m *logredact.Masker, t tool.InvokableTool) tool.InvokableTool {
	if m == nil {
		return t
	}
	return redactTool{masker: m, InvokableTool: t}
}

func (t redactTool) InvokableRun(ctx context.Context, args string, opts ...tool.Option) (string, error) {
	out, err := t.InvokableTool.InvokableRun(ctx, args, opts...)
	if err != nil {
		return out, err
	}
	return t.masker.Mask(out), nil
}

// restoredReport 报告面令牌回填：JSON 往返整体 Restore（令牌只出现在字符串值里，
// 结构键不受影响；masker=nil/零令牌时原样返回）。
func restoredReport(report *protocol.Report, m *logredact.Masker) *protocol.Report {
	if m == nil || m.Count() == 0 {
		return report
	}
	b, err := json.Marshal(report)
	if err != nil {
		return report
	}
	var out protocol.Report
	if err := json.Unmarshal([]byte(m.Restore(string(b))), &out); err != nil {
		return report
	}
	return &out
}

// sanitize 已截断文本的合法 UTF-8 校验（供测试）。
func sanitize(s string) bool { return utf8.ValidString(strings.TrimSpace(s)) }
