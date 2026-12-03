// 产出物域：报告/附件等产物及其版本；诊断大脑基线分布。
package model

import (
	"time"
)

type Artifact struct {
	ID         uint64    `json:"id"`
	ArtifactID string    `gorm:"size:32;uniqueIndex" json:"artifact_id"`
	SessionID  string    `gorm:"size:64;index:idx_bq_artifact_session,priority:1" json:"session_id"`
	CaseID     string    `gorm:"size:64" json:"case_id,omitempty"`
	Kind       string    `gorm:"size:16;index:idx_bq_artifact_session,priority:2" json:"kind"` // script|report|data|file
	Title      string    `gorm:"size:128" json:"title"`
	LatestSeq  int       `json:"latest_seq"`
	CreatedBy  string    `gorm:"size:64;column:creator" json:"created_by,omitempty"` // 列名统一批733（迁移0006），同 Approval.CreatedBy 注释
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

func (Artifact) TableName() string { return "bq_artifact" }

// ArtifactVersion 产物版本（追加式；unique (artifact_id, seq)）。

type ArtifactVersion struct {
	ID         uint64    `json:"id"`
	ArtifactID string    `gorm:"size:32;uniqueIndex:uq_artifact_version,priority:1" json:"artifact_id"`
	Seq        int       `gorm:"uniqueIndex:uq_artifact_version,priority:2" json:"seq"`
	MimeType   string    `gorm:"size:128" json:"mime_type"`
	Size       int       `json:"size"`
	Content    string    `gorm:"type:text" json:"-"`
	Reason     string    `gorm:"size:32" json:"reason,omitempty"` // export|manual|tool
	Creator    string    `gorm:"size:64" json:"creator,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
}

func (ArtifactVersion) TableName() string { return "bq_artifact_version" }

// BrainBaseline 诊断大脑脑区分布基线（批次二百二十三，P2 参照系）：终态会话的
// 9 脑区事件分布按意图 target 分桶上云——localStorage 基线（每浏览器 ≤20 样本）
// 换浏览器/换人就归零，服务端桶让「跟同类会话比正常吗」跨浏览器/跨人可比。
// dist 与前端 utils/brain.ts REGION_DEFS 对齐（顺序敏感），JSON 数组落列；样本
// 只有分布计数无任何载荷内容（部署内共享，登录态读写）。

type Attachment struct {
	ID        uint64    `json:"id"`
	FileID    string    `gorm:"size:32;uniqueIndex" json:"file_id"`        // 公开 ID（32 hex 随机）
	SessionID string    `gorm:"size:64;index" json:"session_id,omitempty"` // 空=未绑定
	Creator   string    `gorm:"size:64" json:"creator,omitempty"`          // 上传者身份（归属校验依据）
	Filename  string    `gorm:"size:255" json:"filename"`                  // sanitize 后展示名
	MimeType  string    `gorm:"size:128" json:"mime_type,omitempty"`       // 客户端 mime（缺省按扩展名猜）
	Kind      string    `gorm:"size:8" json:"kind"`                        // text|image|binary
	Size      int64     `json:"size"`
	Path      string    `gorm:"size:255" json:"-"` // 磁盘相对路径（不外露）
	Consumed  bool      `json:"consumed"`          // 已注入 LLM 轮
	CreatedAt time.Time `json:"created_at"`
}

func (Attachment) TableName() string { return "bq_attachment" }

// WebhookSource 通用 webhook 事件源（批次八十四，spec COMPETENCE_UPLIFT_SPEC §3，
// 对标 CubePlex triggers 管道）：外部事件按源接入——URL /api/v1/hooks/<name>，鉴权
// Bearer token 或 HMAC 签名（二选一按 signature_required），过滤/模板渲染后建会话
// （机器身份 creator=webhook:<name>）。告警 webhook（alert_svc，幂等+风暴合并+链路由
// 领域语义）保持独立并存不迁移——本平面是泛化新面不是替代。

type BrainBaseline struct {
	ID        uint64    `json:"id"`
	Target    string    `gorm:"size:64;uniqueIndex:uq_brain_baseline,priority:1" json:"target"`     // 意图分桶键（intent_routed payload.target；'general' 兜底）
	SessionID string    `gorm:"size:64;uniqueIndex:uq_brain_baseline,priority:2" json:"session_id"` // upsert 幂等键
	Dist      string    `gorm:"type:text" json:"dist"`                                              // JSON 数组 [9]int64，与 REGION_DEFS 对齐
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"` // 桶内保留最近 20：超出按 updated_at 淘汰最旧
}

func (BrainBaseline) TableName() string { return "bq_brain_baseline" }
