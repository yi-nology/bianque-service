package model

import (
	"encoding/json"
	"time"
)

// FinalizeOutbox 终态事件 Outbox（kernel `reconcile.FinalizeStore` #272 的存储侧，批 596）。
//
// # 它堵的是哪条缝
//
// 终态收敛（bq_session.status CAS）与终态事件（bq_event 落库+广播）此前是**两步**：
// 第一步落库成功、第二步失败（DB 抖动/进程崩溃）⇒ 会话已终态、事件**永久缺失**
// ——会话不再出现在 running 列表里，下一轮扫描也不会再发（kernel 侧用
// TestSettlementEventSplitReproduced 把这条分裂钉成可跑事实）。
//
// 修法不是给 Pub 加重试（进程死了重试也无处可存），而是把**终态事件变成与终态
// 写入同一事务的 Outbox 行**：
//
//   - 写入：`repo.FinalizeSessionStatus` 在**同一事务**里做「条件迁移 + Outbox 行」，
//     状态迁移 0 行 ⇒ Outbox 也不得写第二行（他方已处理）；
//   - 投递：`publish.Publisher.FlushFinalizeOutbox` 逐行经 Pub 三出口（落库+广播+
//     Hub）送达，成功才标记已投递；失败行保留，恢复循环每轮开始幂等补做；
//   - 幂等键：EventID 稳定（`finalize:<session>:<to>`），重放不重复生效。
//
// # 隐私纪律（与 bq_event 同一条）
//
// Payload 落库前**已完成三层脱敏**（publish.RedactPayload：logredact 值模式 +
// 键名面 + pii 价值面）——Outbox 行是持久留存面（无 TTL），不能成为绕过
// bq_event 脱敏管道的第二条明文进库通道。
//
// # 投递语义
//
// 至少一次：投递成功→标记之间的崩溃窗口会重投一次；订阅方（SSE 前端）按
// session_finished 的天然幂等吸收重复（同一终态事件重放不改变业务事实）。
// 这是拿「极小窗口的重复」换「事件永久缺失」——前者可见可忽略，后者静默不可恢复。
type FinalizeOutbox struct {
	// EventID 稳定幂等键（`finalize:<sessionID>:<to>`；主键，重放同键）。
	EventID string `gorm:"primaryKey;size:160"`
	// SessionID 会话标识（投递时透传）。
	SessionID string `gorm:"index;size:64"`
	// CaseID 案例标识（透传；可为空）。
	CaseID string `gorm:"size:64"`
	// Type 事件类型（恒 eventbus 词表的 session_finished；落库面按 bq_event 词表）。
	Type string `gorm:"size:32"`
	// Level 事件级别（info/warn/error）。
	Level string `gorm:"size:16"`
	// Payload 事件载荷（**已脱敏**——见类型级隐私纪律）。
	Payload json.RawMessage
	// Delivered 已投递标记（恢复循环只扫未投递行；标记幂等）。
	Delivered bool `gorm:"index"`
	// CreatedAt 写入时刻（Outbox 按写入序投递）。
	CreatedAt time.Time
}

func (FinalizeOutbox) TableName() string { return "bq_finalize_outbox" }
