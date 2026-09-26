// 报告增量流（SSE 真打字机）：报告 LLM 调用是非流式（agentrun EnableStreaming:false，
// 生成期拿不到增量），定稿后的 Render 产物按 markdown 行边界分片、节奏化发布
// report_delta——前端边收边渲染，揭示节奏由真实网络到达驱动（回放突发由前端
// useTypewriter 续打平滑）。分片不跨行：markdown 表格/列表行保持完整，中途渲染不碎。
package scheduler

import (
	"context"
	"os"
	"strconv"
	"strings"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
)

const (
	// reportChunkTarget 片长目标（rune 口径，中文约 2-3 行）；reportChunkHard 单行
	// 硬切上限——超长行（base64/长 URL）不设上限会把节奏拖成整行卡顿。
	reportChunkTarget = 160
	reportChunkHard   = 400
	// reportDeltaIntervalMS 缺省节拍：约 25-40 片 ≈ 1-1.6s 的阅读节奏。
	reportDeltaIntervalMS = 40
)

// deltaInterval 节拍可经 BQ_REPORT_DELTA_INTERVAL_MS 调（0=直发，e2e 套件用）。
func reportDeltaInterval() time.Duration {
	v := os.Getenv("BQ_REPORT_DELTA_INTERVAL_MS")
	if v == "" {
		return time.Duration(reportDeltaIntervalMS) * time.Millisecond
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return time.Duration(reportDeltaIntervalMS) * time.Millisecond
	}
	return time.Duration(n) * time.Millisecond
}

// splitReportChunks 把 markdown 切成增量片：按行边界凑片到 target，超长单行在
// hard 处硬切。SplitAfter 保留行尾换行，join(所有片) 严格等于原文（前端按 seq
// 归并即得全文，无需分隔符约定）。
func splitReportChunks(md string, target, hard int) []string {
	if strings.TrimSpace(md) == "" {
		return nil
	}
	var chunks []string
	var buf []rune
	flush := func() {
		if len(buf) > 0 {
			chunks = append(chunks, string(buf))
			buf = buf[:0]
		}
	}
	for _, line := range strings.SplitAfter(md, "\n") {
		runes := []rune(line)
		for len(runes) > hard {
			flush()
			chunks = append(chunks, string(runes[:hard]))
			runes = runes[hard:]
		}
		if len(buf)+len(runes) > target {
			flush()
		}
		buf = append(buf, runes...)
	}
	flush()
	return chunks
}

// streamReportDeltas 分片发布定稿报告。ctx 用编排 ctx：停机/接管/取消时立即停发
// （余量由终态 REST 报告兜底），绝不阻塞收尾簿记——终态写走独立的 detached ctx。
func (s *Scheduler) streamReportDeltas(ctx context.Context, sessionID, caseID, markdown string) {
	chunks := splitReportChunks(markdown, reportChunkTarget, reportChunkHard)
	if len(chunks) == 0 {
		return
	}
	interval := reportDeltaInterval()
	for i, chunk := range chunks {
		if interval > 0 && i > 0 {
			select {
			case <-time.After(interval):
			case <-ctx.Done():
				return
			}
		}
		s.pub(sessionID, caseID, nil, eventbus.EventReportDelta, "info",
			map[string]any{"seq": i + 1, "total": len(chunks), "text": chunk})
	}
}
