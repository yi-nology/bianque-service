// channels.go — 入站通道协议族的**门面**：实现单源 = github.com/yi-nology/gopkg/imchan
// （gopkg#5 下沉自本包，批次五百七十二收编）。
//
// 划界（上游包文档同口径）：
//   - imchan 管**入站连接生命周期**（凭证、长连接/回调、协议编解码、重连退避、平台回投语义）；
//   - 本包（internal/im）只管**宿主平面**：去重 → 会话绑定 → 同键串行 + 连发合并 →
//     首轮建会话/续问注入 → 终态轮询 → 回投缓冲合并 → 审批挂起提醒。
//
// 门面只做类型与构造再导出（零逻辑）：本仓装配面（service/im 的 Build 闭包、run_im 的
// 回环通道、biz 回调 handler）继续用 im.NewXxxChannel / im.InboundMessage 等名字，将来
// 换实现只动本文件。
package im

import "github.com/yi-nology/gopkg/imchan"

// InboundMessage 统一入站模型（= imchan.InboundMessage；字段与本地历史形态逐字一致）。
type InboundMessage = imchan.InboundMessage

// InboundFile 通道侧附件（惰性下载闭包）。
type InboundFile = imchan.InboundFile

// 平台词表（配置/管理面按名路由，键名与历史同源）。
const (
	KindQQ         = imchan.KindQQ
	KindWecomAibot = imchan.KindWecomAibot
	KindLark       = imchan.KindLark
	KindDingTalk   = imchan.KindDingTalk
	KindWecom      = imchan.KindWecom
	ChatP2P        = imchan.ChatP2P
	ChatGroup      = imchan.ChatGroup
)

// Channel 通道能力面：入站生命周期（imchan.Channel）+ 回投（imchan.Sender）。
// 本包的平面逻辑同时需要两者，故合并成一个接口（上游按单一职责拆成两个）。
type Channel interface {
	imchan.Channel
	imchan.Sender
}

// WecomCallbackChannel 企微 HTTP 回调形态通道（上游 CallbackChannel 的别名）：
// 非阻塞 Start + 显式 HandleCallback/VerifyURL（biz 回调 handler 消费）。
type WecomCallbackChannel = imchan.CallbackChannel

// 构造与探活（装配面稳定名；实现/行为归上游）。
var (
	NewLarkChannel       = imchan.NewLarkChannel
	NewQQChannel         = imchan.NewQQChannel
	NewDingTalkChannel   = imchan.NewDingTalkChannel
	NewWecomChannel      = imchan.NewWecomChannel
	NewWecomAibotChannel = imchan.NewWecomAibotChannel

	LarkProbe       = imchan.LarkProbe
	QQProbe         = imchan.QQProbe
	DingTalkProbe   = imchan.DingTalkProbe
	WecomAibotProbe = imchan.WecomAibotProbe
)

// ErrChannelClosed 通道已被 Close（上游哨兵别名）。
var ErrChannelClosed = imchan.ErrClosed
