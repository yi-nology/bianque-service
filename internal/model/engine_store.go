package model

import "time"

// EngineSnapshot 会话快照（kernel checkpoint.StoreCAS 的 GORM 落点，批714）。
//
// loop 路径会话的恢复点：kernel 判据（Seq 单调/CAS 拒陈旧/终态词表）在内核，
// 本表只落形状。快照与事件同库（宿主主库），备份/清理与业务数据同一条生命周期。
type EngineSnapshot struct {
	// RunID 会话锚点（bianque=「会话#环节」，与账本作用域同值）。
	RunID string `gorm:"column:run_id;primaryKey" json:"run_id"`
	// Seq 单调序号（kernel 判据面铸造，本表只存）。CAS 判定面在存储实现。
	Seq    uint64 `gorm:"column:seq" json:"seq"`
	Status string `gorm:"column:status" json:"status"`
	// Done / Fields 开放键宿主状态（kernel Snapshot 开放键面），JSON 文本落库。
	Done      string    `gorm:"column:done" json:"done"`
	Fields    string    `gorm:"column:fields" json:"fields"`
	UpdatedAt time.Time `gorm:"column:updated_at" json:"updated_at"`
}

func (EngineSnapshot) TableName() string { return "bq_engine_snapshot" }

// EngineEvent 引擎事件（kernel eventbus.Store 的 GORM 落点，批714）。
//
// 逐事件持久（DurablePublisher 两步路径）：流式不降级；回放/对账/trace 八问
// 读模型的数据源。游标 = 全局自增 ID（INSERT ... RETURNING id 语义）。
type EngineEvent struct {
	ID         uint64    `gorm:"primaryKey;autoIncrement" json:"id"`
	SessionID  string    `gorm:"column:session_id;index" json:"session_id"`
	CaseID     string    `gorm:"column:case_id" json:"case_id"`
	StepID     *uint64   `gorm:"column:step_id" json:"step_id"`
	Type       string    `gorm:"column:type" json:"type"`
	Level      string    `gorm:"column:level" json:"level"`
	Payload    string    `gorm:"column:payload" json:"payload"`
	OccurredAt time.Time `gorm:"column:occurred_at" json:"occurred_at"`
}

func (EngineEvent) TableName() string { return "bq_engine_event" }
