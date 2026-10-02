package scheduler

// 增量节流器（真流式观测面，agentkit 默认开流后）：节流窗口/总量帽/seq 单调/
// 权威收口语义自 agentkit v0.11.1 起单源在 agentkit/pacer（Stream）——本文件只持
// (kind,iteration) 键控、惰性建流与收口扫序（轮升序 × reasoning→text，确定性落
// 事件序）。同轮权威快照（reasoning/text 整段事件）到达即 absorb 缓冲（权威为
// 回放/终稿口径）；环节收口 flushAll 冲刷残尾——调用轮（tool_calls 轮）没有权威
// 正文快照，残尾只能靠冲刷落地。
// 单 goroutine 契约：agentrun OnEvent 在 drain 循环内同步回调（不阻塞不并发，包级
// 契约），与 pairer/obs 同一约束面，故不加锁。

import (
	"strconv"
	"time"

	"git.enjoye.top/enjoydream/agentkit/pacer"
)

const (
	deltaFlushInterval = 400 * time.Millisecond
	deltaFlushBytes    = 200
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

type deltaEntry struct {
	kind      string
	iteration int
	stream    *pacer.Stream
}

type deltaPacer struct {
	entries map[string]*deltaEntry
	now     func() time.Time
}

func newDeltaPacer() *deltaPacer {
	return &deltaPacer{entries: map[string]*deltaEntry{}, now: time.Now}
}

func deltaKey(kind string, iteration int) string {
	return kind + ":" + strconv.Itoa(iteration)
}

// entry 取键对应流（惰性建：测试在构造后注入时钟，建流须待首次使用）。
func (p *deltaPacer) entry(kind string, iteration int) *deltaEntry {
	key := deltaKey(kind, iteration)
	e := p.entries[key]
	if e == nil {
		e = &deltaEntry{kind: kind, iteration: iteration,
			stream: pacer.NewStream(deltaFlushInterval, deltaFlushBytes, deltaCapBytes, pacer.WithClock(p.now))}
		p.entries[key] = e
	}
	return e
}

// offer 接收一个增量分片：按节流窗口（距上次发布 ≥400ms 或缓冲 ≥200 字节）判定
// 是否发布；done（权威已到）后的迟到分片丢弃。
func (p *deltaPacer) offer(kind string, iteration int, chunk string) (deltaPub, bool) {
	d, ok := p.entry(kind, iteration).stream.Offer(chunk)
	return deltaPub{Kind: kind, Iteration: iteration, Seq: d.Seq, Text: d.Text}, ok
}

// flush 立即发布该轮缓冲残尾（帽内）；空缓冲/已收口不动序号。
func (p *deltaPacer) flush(kind string, iteration int) (deltaPub, bool) {
	e, ok := p.entries[deltaKey(kind, iteration)]
	if !ok {
		return deltaPub{}, false
	}
	d, ok := e.stream.Flush()
	return deltaPub{Kind: kind, Iteration: iteration, Seq: d.Seq, Text: d.Text}, ok
}

// absorb 权威快照到达：该轮增量缓冲作废并收口（前端以权威整段替换增量累积）。
func (p *deltaPacer) absorb(kind string, iteration int) {
	if e, ok := p.entries[deltaKey(kind, iteration)]; ok {
		e.stream.Absorb()
	}
}

// flushAll 环节收口：按轮序冲刷所有残尾（调用轮正文无权威快照，只在此落地）。
func (p *deltaPacer) flushAll() []deltaPub {
	max := 0
	for _, e := range p.entries {
		if !e.stream.Sealed() && e.iteration > max {
			max = e.iteration
		}
	}
	var out []deltaPub
	for it := 1; it <= max; it++ {
		for _, kind := range []string{"reasoning", "text"} {
			if pub, ok := p.flush(kind, it); ok {
				out = append(out, pub)
			}
		}
	}
	return out
}
