// 审计与运维域：行为日志、防篡改审计链、迁移版本、实例心跳。
package model

import (
	"time"
)

type AccessLog struct {
	ID uint64    `json:"id"`
	Ts time.Time `gorm:"index" json:"ts"`
	// IP X-Forwarded-For 首跳（可伪造）；RemoteIP 直连地址——两列并记，反代场景
	// RemoteIP 恒为代理地址，XFF 伪造时两列对不上可甄别。
	IP       string `gorm:"size:64;index" json:"ip,omitempty"`
	RemoteIP string `gorm:"size:64" json:"remote_ip,omitempty"`
	// Identity 请求身份（operator sub / anon:<client_id>）；Role 身份角色。
	Identity string `gorm:"size:80;index" json:"identity,omitempty"`
	Role     string `gorm:"size:16" json:"role,omitempty"`
	Method   string `gorm:"size:8" json:"method,omitempty"`
	Path     string `gorm:"size:255;index" json:"path,omitempty"`
	// SessionID 会话域请求从 path 提取的会话 ID（非会话域请求留空）。
	SessionID string `gorm:"size:64;index" json:"session_id,omitempty"`
	Status    int    `json:"status,omitempty"`
	LatencyMs int64  `json:"latency_ms,omitempty"`
	UserAgent string `gorm:"size:255" json:"user_agent,omitempty"`
}

func (AccessLog) TableName() string { return "bq_access_log" }

// AuditLog 管理操作审计（批次二百六十六，企业级 P0）：与 bq_access_log（HTTP 行为面）
// 和 bq_event（运行过程面，会被保留清扫）互补——本表只收「谁在何时对什么管理资源做了
// 什么」，防篡改哈希链（Hash=sha256(PrevHash+canonical(row))，创世 prev=64 个"0"），
// append-only 无任何 UPDATE 路径，缺省永保留，并支持外发 SIEM（webhook HMAC/syslog）。
// Detail 用 text 列而非 jsonb：哈希链要求读回字节与写入字节逐位一致（PG jsonb 会
// 规范化重排键序，链校验即假断链）。表 bq_audit_log。

type AuditLog struct {
	ID uint64 `json:"id"`
	// Ts 写入前归一 UTC+微秒截断（PG timestamptz 精度上限）——链哈希对时间字节敏感。
	Ts     time.Time `gorm:"index" json:"ts"`
	Actor  string    `gorm:"size:80;index" json:"actor,omitempty"` // 操作者身份（用户名/机器身份）
	Role   string    `gorm:"size:16" json:"role,omitempty"`
	Action string    `gorm:"size:64;index" json:"action"` // 动作词表：域.资源.动作（service.Audit* 常量单源）
	// ResourceType/ResourceID 被操作资源（setting 键/凭证名/审批 ID/团队 slug…）。
	ResourceType string `gorm:"size:32;index" json:"resource_type,omitempty"`
	ResourceID   string `gorm:"size:128" json:"resource_id,omitempty"`
	IP           string `gorm:"size:64" json:"ip,omitempty"`
	Detail       []byte `gorm:"type:text" json:"detail,omitempty"` // 已脱敏 JSON（logredact）
	PrevHash     string `gorm:"size:64" json:"prev_hash"`
	Hash         string `gorm:"size:64" json:"hash"`
}

func (AuditLog) TableName() string { return "bq_audit_log" }

// SchemaMigration 版本化迁移账本（批次二百六十九）：AutoMigrate 恒为基线 v0，
// 编号迁移（internal/repo/migrate.go 注册表）逐笔落账——checksum 防注册表漂移，
// Applied 幂等判据。表 bq_schema_migrations。

type SchemaMigration struct {
	Version   int       `gorm:"primaryKey" json:"version"`
	Name      string    `gorm:"size:128" json:"name"`
	Checksum  string    `gorm:"size:64" json:"checksum"` // sha256(version|name)
	AppliedAt time.Time `json:"applied_at"`
}

func (SchemaMigration) TableName() string { return "bq_schema_migrations" }

// ChainResume 诊断链断点续跑锚点（批次三十八，对标 ZCode dynamic-workflow 的 journal
// 重放）：链运行中每完成一个只读节点（agent/tool）即增量落一行进度——进程崩溃后行保留，
// 用户以「同链+同输入」显式重跑时按 path 复用已完成节点的报告，不重复烧 LLM。链跑完
// 或被人工闸门终止即删行；deny-by-default 的中断收敛语义不变（恢复循环仍判 failed，
// 本表只服务显式续跑）。

type InstanceHeartbeat struct {
	InstanceID string    `gorm:"primaryKey;size:64" json:"instance_id"`
	LastBeat   time.Time `json:"last_beat"`
}

func (InstanceHeartbeat) TableName() string { return "bq_instance_heartbeat" }

// Feedback 诊断质量反馈（批次四十七，对标 ZCode feedback 的「现场预填」形态）：
// 报告卡尾部一键提交（有帮助/有问题+备注），现场快照（会话/案例/报告首段）由服务端
// 从会话详情补齐——反馈与诊断结果天然可溯源。状态机 open→acked（管理面消费，v1 只
// 存不流转，管理查询走 DB/审计页扩展）。
