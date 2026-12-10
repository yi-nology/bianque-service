// failed.go — 永远启动失败的占位通道（批次九十三）：凭证缺失/解密失败等装配期
// 已知不可用态，照常进 Resync 期望集——Start 即报原因，状态面「未运行+错误显形」
// 而非静默消失（IM 平面装包≠开洞哲学：可见的坏好过不可见的丢）。
package im

import (
	"context"
	"errors"

	ekiterrors "github.com/oekit/pkg/errors"
)

type failedChannel struct {
	id, kind, reason string
}

// NewFailedChannel 占位通道构造。
func NewFailedChannel(id, kind, reason string) Channel {
	return &failedChannel{id: id, kind: kind, reason: reason}
}

func (c *failedChannel) ID() string      { return c.id }
func (c *failedChannel) Kind() string    { return c.kind }
func (c *failedChannel) Connected() bool { return false }

func (c *failedChannel) Start(context.Context, func(InboundMessage)) error {
	return errors.New(c.reason)
}

func (c *failedChannel) Close() error { return nil }

func (c *failedChannel) Send(_, _, _ string) error {
	return ekiterrors.Newf("通道 %s 未运行: %s", c.id, c.reason)
}
