// loopback.go — 回环通道（批次八十二）：无外部 IM 依赖的平面自证通道——经管理
// API 注入 InboundMessage（模拟 IM 用户发言），回投文本进进程内 outbox 供断言/
// 演示。e2e A84 与本地演示用；im.loopback（BQ_IM_LOOPBACK=1）开门。
package im

import (
	"context"
	"sync"
	"time"
)

// OutboundItem 回环出站回执（时间序）。
type OutboundItem struct {
	Subject  string    `json:"subject"`
	ChatType string    `json:"chat_type"`
	Text     string    `json:"text"`
	At       time.Time `json:"at"`
}

// LoopbackChannel 回环通道。
type LoopbackChannel struct {
	id string

	mu       sync.Mutex
	outbox   []OutboundItem
	injectCh chan InboundMessage
	stop     chan struct{}
}

// NewLoopback 构造（id 建议 "loopback"）。
func NewLoopback(id string) *LoopbackChannel {
	return &LoopbackChannel{id: id, injectCh: make(chan InboundMessage, 128), stop: make(chan struct{})}
}

func (l *LoopbackChannel) ID() string   { return l.id }
func (l *LoopbackChannel) Kind() string { return "loopback" }

// Start 消费注入队列（handler 同步调用——注入方可等处理完成再返回，e2e 友好）。
func (l *LoopbackChannel) Start(ctx context.Context, handler func(InboundMessage)) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-l.stop:
			return nil
		case msg := <-l.injectCh:
			handler(msg)
		}
	}
}

// Send 回投进 outbox（上限 200 条，滚动）。
func (l *LoopbackChannel) Send(subject, chatType, text string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.outbox = append(l.outbox, OutboundItem{Subject: subject, ChatType: chatType, Text: text, At: time.Now()})
	if len(l.outbox) > 200 {
		l.outbox = l.outbox[len(l.outbox)-200:]
	}
	return nil
}

func (l *LoopbackChannel) Connected() bool { return true }

// Close 终止通道（沿用本地既有 stop 语义：Start 返回 nil；重复调用安全）。
func (l *LoopbackChannel) Close() error {
	select {
	case <-l.stop:
	default:
		close(l.stop)
	}
	return nil
}

// Inject 注入一条入站消息（非阻塞入队；处理异步进行）。
func (l *LoopbackChannel) Inject(msg InboundMessage) {
	select {
	case l.injectCh <- msg:
	case <-l.stop:
	default: // 队满丢弃（回环是演示面，不反压）
	}
}

// Outbox 快照（subject 空=全部）。
func (l *LoopbackChannel) Outbox(subject string) []OutboundItem {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []OutboundItem
	for _, it := range l.outbox {
		if subject == "" || it.Subject == subject {
			out = append(out, it)
		}
	}
	return out
}
