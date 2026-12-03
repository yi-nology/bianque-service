package model

import "time"

// QuotaLedger 跨副本并发配额账本（kernel `scheduling.QuotaStore` 的存储侧，批 588）。
//
// # 与 bq_quota_usage 的区别（同名不同物，别合并）
//
//   - `bq_quota_usage`（model.QuotaUsage）= **按天计数的业务配额**（匿名提问/团队用量），
//     一次一问、按窗口清零，消费方是 auth/identity。
//   - `bq_quota_ledger`（本表）= **并发占用的账本**（当前有几个子任务在跑），
//     占/还是成对的、释放即减，消费方是调度面。
//
// 两者都是「配额」，但一个是**计数窗口**、一个是**并发账本**：合并会让「清零」语义
// 与「归还」语义撞在一起（账本被日切清零 = 有人正在跑却被判没占用）。
type QuotaLedger struct {
	// Resource 资源账本键（宿主词表：本期只有 spawn 并发槽位）。
	Resource string `gorm:"primaryKey;size:64"`
	// Limit 上限（未登记 = 0 = 拒绝，fail-closed）。
	//
	// ⚠️ 物理列名是 **cap** 而不是 limit：`limit` 是 SQLite 保留字，写进裸 SQL
	// （条件更新 `used + ? <= limit`）直接语法错误（本批首版即踩）。
	Limit int64 `gorm:"column:cap"`
	// Used 已占用（预占即加、归还即减；过期租约由惰性 sweep 回收）。
	Used int64
}

func (QuotaLedger) TableName() string { return "bq_quota_ledger" }

// QuotaLease 一次预占的存储记录（`Release` 的唯一凭据）。
//
// **凭令牌不凭内容**（与 taskboard/commitgate 同一条纪律）：释放只认 token 查到
// 的这条记录，不认调用方带来的 resource/amount——伪造字段与迟到的重复释放都绕不过去。
type QuotaLease struct {
	// Token 存储铸造的预占令牌（主键）。
	Token string `gorm:"primaryKey;size:32"`
	// Resource 预占时的资源键快照（便于排查；不参与释放判定）。
	Resource string `gorm:"index;size:64"`
	// Amount 预占数量快照（同上）。
	Amount int64
	// ExpiresAt 租约到期时刻：持有进程崩溃后由惰性 sweep 回收（不加就会永久漏账）。
	//
	// 零值 = **不限期**（kernel `QuotaLease.Until` 同义）：到期只说明「可能失联」，
	// 不是可回收判据；不限期租约**永不**被 sweep 回收（`ReserveLease` 的 TTL=0 形态）。
	ExpiresAt time.Time `gorm:"index"`
	// TaskID 关联任务标识（kernel `QuotaLease.TaskID`；空 = 未关联，只能按 TTL 回收）。
	//
	// 非空时 `Reclaim` 必须先经 `TaskLeaseOracle` 确认该任务租约已失效才回收：
	// 关联任务仍活着时配额不得被抢走（旧任务可能还在真跑）。
	TaskID string `gorm:"index;size:128"`
	// Owner 预占者标识（观测/排查用；回收判据不凭它认人）。
	Owner string `gorm:"size:128"`
}

func (QuotaLease) TableName() string { return "bq_quota_lease" }
