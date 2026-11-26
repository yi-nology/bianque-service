// run_effects.go 统一副作用队列装配（方案 §4.2，批次五百二十八；告警进事件面见批次五百三十）。
package main

import (
	"context"

	"github.com/oagentkit/goagent-kernel/eventbus"
	"github.com/oekit/logx"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/effects"
	"git.enjoye.top/enjoydream/bianque/internal/engine/events"
	"git.enjoye.top/enjoydream/bianque/internal/service"
)

// setupEffects 装配副作用队列并把执行器挂上（注册失败即返回 nil：队列不启用，
// 通知器回落 fire-and-forget——**底座挂掉不许连坐业务**）。
//
// 本轮只为会话终态报告卡接入（key=session:<id>:final）。审批卡 / 告警回写 / 工单回写
// 各有自己的兜底 sweep（approval-notify-sweep / alert-callback-sweep 等），一次性全搬
// 会同时改动三条安全路径的语义，属独立批次。后续接入形态只有一句 Register（kind 的
// 并发/退避已在 effects/spec.go 里定好）。
func setupEffects(db *gorm.DB, bus *eventbus.Bus, notify *service.Notifier, log logx.Logger) *effects.Queue {
	q := effects.New(effects.Options{
		DB:         db,
		Lease:      effects.DefaultLease,
		Poll:       effects.DefaultPoll,
		AlertAfter: effects.DefaultAlertAfter,
		Logf:       log.Warnf,
		OnAlert:    newEffectAlerter(db, bus, log),
	})
	if err := q.Register(effects.KindPush, notify.PushHandler()); err != nil {
		log.Errorf("副作用队列 push 执行器注册失败（队列不启用；通知卡退化为同步直推——无重试/无死信，但送达仍可判）: %v", err)
		return nil
	}
	notify.SetEffectQueue(q)
	// 启动一行账：并发/退避/告警阈值都是常量、不开放成 conf——但必须可见，
	// 否则「这张卡为什么 2 秒后才发」永远查不到。
	log.Infof("副作用队列已装配: 已注册执行器=%v 规格总数=%d lease=%s poll=%s 告警阈值=连续 %d 次失败",
		q.Registered(), len(effects.Kinds()), effects.DefaultLease, effects.DefaultPoll, effects.DefaultAlertAfter)
	return q
}

// newEffectAlerter 告警出口：**日志 + 事件面**。返回闭包好让装配点保持一行。
//
// 批次五百二十八刻意只写日志（事件面无对应常量），那是个自认的缺口：死信只进日志
// 等于没人看得见——「这张卡再也不会发出去」只有人碰巧翻日志才会发现。改成系统级
// 事件（无会话归属）后，落 bq_event 并广播，活动流与事件检索都查得到。
func newEffectAlerter(db *gorm.DB, bus *eventbus.Bus, log logx.Logger) func(effects.Alert) {
	return func(a effects.Alert) {
		// 认领失败没有单条 key（队列级故障）：打空串会看起来像格式化 bug，而「key 空
		// 是有意义的值」这件事只有本仓的人知道。
		key := a.Key
		if key == "" {
			key = "-"
		}
		log.Errorf("副作用队列告警: kind=%s key=%s reason=%s failures=%d parked=%d lastErr=%s",
			a.Kind, key, a.Reason, a.Failures, a.Parked, a.LastError)
		ev := effectAlertEvent(a)
		service.EmitSystemEvent(context.Background(), db, bus, ev.Type, ev.Level, ev.Payload)
	}
}

// effectAlertEvent 告警 → 事件形态（纯函数，判据落在映射本身）。
//
// 档位在这里定而不是在 events 包里按 reason 推：events 属 engine 层，不得依赖
// effects 模块（依赖方向红线）。于是原因词表单源留在 effects、视觉档位留在组合根。
func effectAlertEvent(a effects.Alert) events.Event {
	lvl := events.LevelWarn
	switch a.Reason {
	case effects.AlertDeadLetter:
		// 死信=这条效果被彻底放弃（报告卡永远发不出去），不能和「抖了三次自己好了」
		// 混在同一个视觉档位。
		lvl = events.LevelError
	case effects.AlertStateWriteFailed:
		// 记账写失败=效果做完了但结果没写进库：成功的效果下轮会重跑（至少一次），
		// 失败的效果 attempts 不增长、永远到不了上限。**账本坏了比单条效果坏了更该
		// 被看见**——它会让所有后续判断失真，所以与死信/认领失败同档。
		lvl = events.LevelError
	case effects.AlertClaimFailed:
		// 认领失败=这一类的 worker 连试都试不了（库读不出来）：没有 attempts、没有
		// 退避、也没有单条 key 归因。它丢的不是一张卡而是整类卡，与死信同档——而它
		// 比死信更该被看见，因为死信至少是「试过了」。
		lvl = events.LevelError
	}
	return events.EffectAlert(a.Kind, a.Key, a.Reason, lvl, a.Failures, a.Parked, a.LastError)
}
