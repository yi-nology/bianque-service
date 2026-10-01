package scheduler

// 增量节流器（真流式观测面，agentkit v0.10.32 默认开流后）：LLM token 级分片若逐条
// 落 bq_event 会洪泛事件表与 SSE（每秒数次×千字级报告），按「≥400ms 或 ≥200 字符」
// 合并发布，同轮 (kind,iteration) 内 seq 单调；同轮权威快照（reasoning/text 整段事件）
// 到达即 absorb 缓冲（权威为回放/终稿口径）；环节收口 flushAll 冲刷残尾——调用轮
// （tool_calls 轮）没有权威正文快照，残尾只能靠冲刷落地。
// 单 goroutine 契约：agentrun OnEvent 在 drain 循环内同步回调（不阻塞不并发，包级
// 契约），与 pairer/obs 同一约束面，故不加锁。

import (
	"fmt"
	"time"
)

const (
	deltaFlushInterval = 400 * time.Millisecond
	deltaFlushChars    = 200
	deltaCapBytes      = 64 << 10 // 单轮单类增量发布总量帽（深度思考可极长），超帽静默停发
)

// deltaPub 一次待发布增量：seq 在 (kind,iteration) 内单调自 1 递增，text 为合并分片
// （非累积快照——前端按序追加，避免长文本 O(n²) 重发）。
type deltaPub struct {
	Kind      string
	Iteration int
	Seq       int
	Text      string
}

type deltaBuf struct {
	text      string
	seq       int
	flushedAt time.Time
	published int
	done      bool
}

type deltaPacer struct {
	bufs map[string]*deltaBuf
	now  func() time.Time
}

func newDeltaPacer() *deltaPacer {
	return &deltaPacer{bufs: map[string]*deltaBuf{}, now: time.Now}
}

func deltaKey(kind string, iteration int) string { return fmt.Sprintf("%s:%d", kind, iteration) }

// offer 接收一个增量分片：按节流窗口（距上次发布 ≥400ms 或缓冲 ≥200 字符）判定
// 是否发布；done（权威已到）后的迟到分片丢弃。
func (p *deltaPacer) offer(kind string, iteration int, chunk string) (deltaPub, bool) {
	key := deltaKey(kind, iteration)
	b := p.bufs[key]
	if b == nil {
		b = &deltaBuf{}
		p.bufs[key] = b
	}
	if b.done {
		return deltaPub{}, false
	}
	b.text += chunk
	now := p.now()
	if b.flushedAt.IsZero() {
		b.flushedAt = now
	}
	if now.Sub(b.flushedAt) < deltaFlushInterval && len(b.text) < deltaFlushChars {
		return deltaPub{}, false
	}
	return p.flush(kind, iteration)
}

// flush 立即发布该轮缓冲残尾（帽内）；空缓冲/已收口不动序号。
func (p *deltaPacer) flush(kind string, iteration int) (deltaPub, bool) {
	b := p.bufs[deltaKey(kind, iteration)]
	if b == nil || b.done || b.text == "" || b.published >= deltaCapBytes {
		return deltaPub{}, false
	}
	pub := deltaPub{Kind: kind, Iteration: iteration, Seq: b.seq + 1, Text: b.text}
	b.seq, b.text, b.flushedAt = pub.Seq, "", p.now()
	b.published += len(pub.Text)
	return pub, true
}

// absorb 权威快照到达：该轮增量缓冲作废并收口（前端以权威整段替换增量累积）。
func (p *deltaPacer) absorb(kind string, iteration int) {
	if b := p.bufs[deltaKey(kind, iteration)]; b != nil {
		b.done = true
		b.text = ""
	}
}

// flushAll 环节收口：按轮序冲刷所有残尾（调用轮正文无权威快照，只在此落地）。
func (p *deltaPacer) flushAll() []deltaPub {
	var out []deltaPub
	for it := 1; it <= p.maxIteration(); it++ {
		for _, kind := range []string{"reasoning", "text"} {
			if pub, ok := p.flush(kind, it); ok {
				out = append(out, pub)
			}
		}
	}
	return out
}

func (p *deltaPacer) maxIteration() int {
	max := 0
	for k, b := range p.bufs {
		if b.done {
			continue
		}
		var it int
		if _, err := fmt.Sscanf(k, "reasoning:%d", &it); err != nil {
			if _, err := fmt.Sscanf(k, "text:%d", &it); err != nil {
				continue
			}
		}
		if it > max {
			max = it
		}
	}
	return max
}
