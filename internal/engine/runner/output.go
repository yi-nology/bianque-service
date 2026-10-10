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
	"sort"
	"time"

	"git.enjoye.top/enjoydream/agentkit/logredact"
	"git.enjoye.top/enjoydream/agentkit/textutil"
	"github.com/cloudwego/eino/components/tool"

	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"
)

// budgetTool 输出预算装饰器：超限保留头尾各 40%，中段省略并落盘全文。
// 落盘的是原始输出（本地 0600，排障价值优先）；进 LLM 的截断文带重查提示，
// 引导模型用过滤参数缩小范围而非重塞全文（上下文预算守卫）。
// retrievable=该 agent 被授予 read_spill（批次二百八十五，对标 dsh spill 检索闭环）：
// 截断提示带 spill 定位符+取回指引；未授予时保持存量提示（不引导调用不存在的工具）。
type budgetTool struct {
	budget      int
	spillDir    string // <root>/<sessionID>（惰性创建）
	retrievable bool   // read_spill 已授予：截断提示引导分页取回
	tool.InvokableTool
}

// WithOutputBudget 输出预算装饰（budget≤0 原样返回=关闭；装配在 timeout/audit 之外=最外层，
// 看到的是返回给 LLM 的最终输出）。retrievable=调用方 agent 是否被授予 read_spill。
func WithOutputBudget(budget int, spillRoot string, req RunRequest, retrievable bool, t tool.InvokableTool) tool.InvokableTool {
	if budget <= 0 {
		return t
	}
	return budgetTool{budget: budget, spillDir: filepath.Join(spillRoot, req.SessionID), retrievable: retrievable, InvokableTool: t}
}

func (t budgetTool) InvokableRun(ctx context.Context, args string, opts ...tool.Option) (string, error) {
	out, err := t.InvokableTool.InvokableRun(ctx, args, opts...)
	if err != nil || len(out) <= t.budget {
		return out, err
	}
	headLen := textutil.ClampRuneBoundary(out, t.budget*2/5)
	tailLen := textutil.ClampRuneBoundary(out, t.budget*2/5)
	omit := len(out) - headLen - tailLen
	note := fmt.Sprintf("\n…【输出超预算已截断：省略中段 %d 字节（全长 %d），建议改用工具的过滤/分页参数缩小范围重查】…\n", omit, len(out))
	if p, name, werr := t.spill(out); werr == nil {
		if t.retrievable {
			note = fmt.Sprintf("\n…【输出超预算已截断：省略中段 %d 字节（全长 %d）；全文已存档 spill:%s——需要中段原文时用 read_spill 工具分页取回（name=%q，offset/limit 续页）；优先仍建议用采集工具的过滤/分页参数缩小范围重查】…\n", omit, len(out), name, name)
		} else {
			note = fmt.Sprintf("\n…【输出超预算已截断：省略中段 %d 字节（全长 %d）；全文已落盘: %s；建议改用工具的过滤/分页参数缩小范围重查】…\n", omit, len(out), p)
		}
	}
	return out[:headLen] + note + out[len(out)-tailLen:], nil
}

// spillKeepNewest 单会话存档数护栏：超出按最旧删除——长会话反复超预算不无界增长
//（dsh spill「retention-period cleanup」同意的本地简版：按数不按龄，无后台任务）。
const spillKeepNewest = 32

func (t budgetTool) spill(content string) (path, name string, err error) {
	if t.spillDir == "" {
		return "", "", fmt.Errorf("spill dir 未配置")
	}
	if err := os.MkdirAll(t.spillDir, 0o700); err != nil {
		return "", "", err
	}
	name = fmt.Sprintf("%d-spill.txt", time.Now().UnixNano())
	p := filepath.Join(t.spillDir, name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		return "", "", err
	}
	pruneSpills(t.spillDir)
	return p, name, nil
}

// pruneSpills 存档数护栏执行体（best-effort：清理失败不影响本次存档）。
func pruneSpills(dir string) {
	ents, err := os.ReadDir(dir)
	if err != nil || len(ents) <= spillKeepNewest {
		return
	}
	type mf struct {
		name string
		mod  time.Time
	}
	files := make([]mf, 0, len(ents))
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		info, ierr := e.Info()
		if ierr != nil {
			continue
		}
		files = append(files, mf{e.Name(), info.ModTime()})
	}
	if len(files) <= spillKeepNewest {
		return
	}
	sort.Slice(files, func(i, j int) bool { return files[i].mod.Before(files[j].mod) })
	for _, f := range files[:len(files)-spillKeepNewest] {
		_ = os.Remove(filepath.Join(dir, f.name))
	}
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
