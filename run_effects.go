// run_effects.go 统一副作用队列装配（方案 §4.2，批次五百二十八）。
package main

import (
	"github.com/oekit/logx"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/effects"
	"git.enjoye.top/enjoydream/bianque/internal/service"
)

// setupEffects 装配副作用队列并把执行器挂上（注册失败即返回 nil：队列不启用，
// 通知器回落 fire-and-forget——**底座挂掉不许连坐业务**）。
//
// 本轮刻意只接一个消费方（会话终态报告卡）：队列的价值在「底座先立起来」。审批卡 /
// 告警回写 / 工单回写各有自己的兜底 sweep（approval-notify-sweep / alert-callback-sweep
// 等），一次性全搬会同时改动三条安全路径的语义，属独立批次。后续接入形态只有一句
// Register（kind 的并发/退避已在 effects/spec.go 里定好）。
func setupEffects(db *gorm.DB, notify *service.Notifier, log logx.Logger) *effects.Queue {
	q := effects.New(effects.Options{
		DB:         db,
		Lease:      effects.DefaultLease,
		Poll:       effects.DefaultPoll,
		AlertAfter: effects.DefaultAlertAfter,
		Logf:       log.Warnf,
		OnAlert: func(a effects.Alert) {
			// 告警出口 = 日志 + 诊断包 effects 段。**没有**进事件流：事件面词表里
			// 没有对应常量，新增 eventbus 常量要上游配合、自有 Kind 要过 event-gen
			// 与 brain 面——属独立批次。这里如实记账，不假装已进事件流。
			log.Errorf("副作用队列告警: kind=%s reason=%s failures=%d parked=%d lastErr=%s",
				a.Kind, a.Reason, a.Failures, a.Parked, a.LastError)
		},
	})
	if err := q.Register(effects.KindPush, notify.PushHandler()); err != nil {
		log.Errorf("副作用队列 push 执行器注册失败（队列不启用，终态卡回落直接推送）: %v", err)
		return nil
	}
	notify.SetEffectQueue(q)
	// 启动一行账：并发/退避/告警阈值都是常量、不开放成 conf——但必须可见，
	// 否则「这张卡为什么 2 秒后才发」永远查不到。
	log.Infof("副作用队列已装配: 已注册执行器=%v 规格总数=%d lease=%s poll=%s 告警阈值=连续 %d 次失败",
		q.Registered(), len(effects.Kinds()), effects.DefaultLease, effects.DefaultPoll, effects.DefaultAlertAfter)
	return q
}
