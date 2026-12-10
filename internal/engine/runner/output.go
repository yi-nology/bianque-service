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
	"time"

	ekiterrors "github.com/oekit/pkg/errors"

	"github.com/cloudwego/eino/components/tool"
	"github.com/oagentkit/guardx/logredact"
	"github.com/oagentkit/textx/textutil"

	"github.com/oagentkit/textx/spill"
	"github.com/yi-nology/goagent-kernel/protocol"
)

// budgetTool 输出预算装饰器：超限保留头尾各 40%，中段省略并落盘全文。
// 落盘的是原始输出（本地 0600，排障价值优先）；进 LLM 的截断文带重查提示，
// 引导模型用过滤参数缩小范围而非重塞全文（上下文预算守卫）。
// retrievable=该 agent 被授予 read_spill（批次二百八十五，对标 dsh spill 检索闭环）：
// 截断提示带 spill 定位符+取回指引；未授予时保持存量提示（不引导调用不存在的工具）。
// 提示文案契约单源在 internal/spill.TruncHint（批三百零一迁出：前端 spillHintOf 与
// tool_result 事件结构化字段同判据解析，文案变更须同步）。
type budgetTool struct {
	budget      int
	spillDir    string        // <root>/<sessionID>（惰性创建）
	retrievable bool          // read_spill 已授予：截断提示引导分页取回
	ttl         time.Duration // 存档按龄清理（0=不按龄）
	tool.InvokableTool
}

// WithOutputBudget 输出预算装饰（budget≤0 原样返回=关闭；装配在 timeout/audit 之外=最外层，
// 看到的是返回给 LLM 的最终输出）。retrievable=调用方 agent 是否被授予 read_spill。
func WithOutputBudget(budget int, spillRoot string, ttl time.Duration, req RunRequest, retrievable bool, t tool.InvokableTool) tool.InvokableTool {
	if budget <= 0 {
		return t
	}
	return budgetTool{budget: budget, spillDir: filepath.Join(spillRoot, req.SessionID), retrievable: retrievable, ttl: ttl, InvokableTool: t}
}

func (t budgetTool) InvokableRun(ctx context.Context, args string, opts ...tool.Option) (string, error) {
	out, err := t.InvokableTool.InvokableRun(ctx, args, opts...)
	if err != nil || len(out) <= t.budget {
		return out, err
	}
	headLen := textutil.ClampRuneBoundary(out, t.budget*2/5)
	tailLen := textutil.ClampRuneBoundary(out, t.budget*2/5)
	omit := len(out) - headLen - tailLen
	note := spill.TruncHint(spill.TruncNote{Omit: omit, Total: len(out)})
	if p, name, werr := t.spill(out); werr == nil {
		note = spill.TruncHint(spill.TruncNote{
			Omit: omit, Total: len(out), Retrievable: t.retrievable, Name: name, Path: p,
		})
	}
	return out[:headLen] + note + out[len(out)-tailLen:], nil
}

// spillKeepNewest 单会话存档数护栏：超出按最旧删除——长会话反复超预算不无界增长
// （dsh spill「retention-period cleanup」同意的本地简版：按数护栏+可选按龄，无后台任务）。
const spillKeepNewest = 32

func (t budgetTool) spill(content string) (path, name string, err error) {
	if t.spillDir == "" {
		return "", "", ekiterrors.New("spill dir 未配置")
	}
	if err := os.MkdirAll(t.spillDir, 0o700); err != nil {
		return "", "", err
	}
	name = fmt.Sprintf("%d-spill.txt", time.Now().UnixNano())
	p := filepath.Join(t.spillDir, name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		return "", "", err
	}
	spill.Prune(t.spillDir, spillKeepNewest, t.ttl) // 写侧清理：按数+按龄（0=不按龄），best-effort
	return p, name, nil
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
