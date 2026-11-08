// Package effects 统一副作用队列（方案 §4.2）：**先落库再执行**。
//
// 三条不变量（其余细节都服从它们）：
//
//  1. **先落库再执行**。入队是一次同步的库写入，执行是后台 worker 的事。此前 IM
//     推送/工单回写/告警转发各自 async.GoSafe 一把梭——进程崩在 POST 之前，那张卡
//     就永远不存在，而调用方早就以为「已经通知过了」。
//  2. **暂时不能做 != 做失败了**。handler 返回 Later(d) => 只推后到期时刻，attempts
//     不动、不写 last_error。背压若记成失败，队列会在系统最忙的时候开始丢单——这
//     正是最不该丢单的时刻。
//  3. **同一 (kind,key) 恒一行**。重入 = 替换 payload 并立即到期，**不改行 id**，
//     于是「保序的 kind」真的保序（见 specTable 的 Concurrency=1）。
//
// 归属声明：**队列行本身就是送达标记**。接入新消费方时不要再另建一列
// delivered_at——两份标记迟早不一致，而不一致的那天，重发与漏发会同时出现。
package effects

import "time"

// 副作用类别。值域同时是 bq_effect.kind 的取值集（internal/model/effect.go 注释互指）。
const (
	KindNotice    = "notice"    // 通知（保序）
	KindRelay     = "relay"     // 转发（保序）
	KindDelivery  = "delivery"  // 输入投递
	KindWriteback = "writeback" // 外部回写（Jira 评论等）
	KindPush      = "push"      // IM / 告警推送
)

// DefaultMaxAttempts 方案的重试表只钉了 writeback（×3），其余四类的上限是本轮定的：
// 2s→60s 退避下 6 次约 2+4+8+16+32+60 ≈ 122s，覆盖一次网络抖动或网关重启窗口；
// 再多只会把死信拖成噪声。改这个数要同步诊断面的 max_attempts 口径（同一份表驱动）。
const DefaultMaxAttempts = 6

// Spec 单个 kind 的并发与退避规格。
type Spec struct {
	Kind string
	// Concurrency worker 数。**1 = 保序**（同一 kind 内至多一个 worker，队列顺序
	// 即执行顺序）；>1 只给「乱序无害」的类别（投递/回写/推送）。
	Concurrency int
	// Base/Max 退避区间：第 n 次失败退避 Base<<(n-1)，封顶 Max。
	Base time.Duration
	Max  time.Duration
	// MaxAttempts 失败多少次后转死信（留在表里可见，永不再到期）。
	MaxAttempts int
}

// specTable 规格单源（方案 §4.2 的表格逐行对应，不得在别处再抄一份）。
var specTable = []Spec{
	{Kind: KindNotice, Concurrency: 1, Base: 2 * time.Second, Max: 60 * time.Second, MaxAttempts: DefaultMaxAttempts},
	{Kind: KindRelay, Concurrency: 1, Base: 2 * time.Second, Max: 60 * time.Second, MaxAttempts: DefaultMaxAttempts},
	{Kind: KindDelivery, Concurrency: 4, Base: 2 * time.Second, Max: 60 * time.Second, MaxAttempts: DefaultMaxAttempts},
	{Kind: KindWriteback, Concurrency: 4, Base: 5 * time.Second, Max: 300 * time.Second, MaxAttempts: 3},
	{Kind: KindPush, Concurrency: 4, Base: 2 * time.Second, Max: 60 * time.Second, MaxAttempts: DefaultMaxAttempts},
}

// SpecOf 查规格；未登记 kind 返回 false（调用方必须据此报错，不得静默放行——
// 未登记 kind 若被允许入队，worker 永远不会来认领它，行会静默堆到天荒地老）。
func SpecOf(kind string) (Spec, bool) {
	for _, s := range specTable {
		if s.Kind == kind {
			return s, true
		}
	}
	return Spec{}, false
}

// Kinds 全部已登记 kind（按 specTable 顺序，稳定）；返回副本，调用方可随意改。
func Kinds() []string {
	out := make([]string, 0, len(specTable))
	for _, s := range specTable {
		out = append(out, s.Kind)
	}
	return out
}

// Specs 全部规格（诊断面用；返回副本）。
func Specs() []Spec {
	out := make([]Spec, len(specTable))
	copy(out, specTable)
	return out
}

// Backoff 第 attempts 次失败后的退避时长（attempts>=1）。attempts 极大时直接封顶，
// 不让左移循环白跑一百万次。
func Backoff(spec Spec, attempts int) time.Duration {
	if attempts < 1 {
		attempts = 1
	}
	if attempts > 32 {
		return spec.Max
	}
	d := spec.Base
	for i := 1; i < attempts; i++ {
		if d >= spec.Max {
			return spec.Max
		}
		d *= 2
	}
	if d > spec.Max {
		return spec.Max
	}
	return d
}
