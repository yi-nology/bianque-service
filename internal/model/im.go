// IM 通道域：通道定义与用户绑定。
package model

import (
	"time"
)

type ImBinding struct {
	ID          uint64    `json:"id"`
	BindKey     string    `gorm:"size:192;uniqueIndex:uq_im_binding" json:"bind_key"` // 见结构注释（p2p 沿用旧形态）
	SessionID   string    `gorm:"size:64" json:"session_id"`
	Creator     string    `gorm:"size:64" json:"creator"`
	ChatID      string    `gorm:"size:64;index" json:"chat_id,omitempty"` // 群锚点（p2p 空=即 subject 本身）
	SenderID    string    `gorm:"size:64" json:"sender_id,omitempty"`     // member 档成员锚点
	RoutingMode string    `gorm:"size:8" json:"routing_mode,omitempty"`   // ""=p2p | shared | member
	UpdatedAt   time.Time `json:"updated_at"`
}

func (ImBinding) TableName() string { return "bq_im_binding" }

// ImChannel IM 入站通道配置行（批次九十三 DB 化单源，表 bq_im_channel）：真实通道
// （lark）在此声明、控制台 IM 页增删改启停、写后 Resync 动态生效。Slug=通道实例
// id，进会话绑定键（<slug>:<subject>:p2p），**建后不可改**（改名=孤儿绑定）。
// CredentialRef 名字直引凭证平面 type=lark 实例（密钥密封，不落本表）。
// yaml im.channels 降级为一次性幂等 seed 源（Source=conf 留痕）；loopback 通道
// 仍走 conf/env 装配不入库（调试件）。

type ImChannel struct {
	ID            uint   `gorm:"primaryKey" json:"id"`
	Slug          string `gorm:"size:64;uniqueIndex" json:"slug"`
	Kind          string `gorm:"size:32" json:"kind"` // v1=lark
	Enabled       bool   `json:"enabled"`
	Expert        string `gorm:"size:128" json:"expert"`         // 空=自动路由
	Entry         string `gorm:"size:64" json:"entry"`           // 缺省 incident
	Host          string `gorm:"size:128" json:"host"`           // 缺省 localhost
	GroupRouting  string `gorm:"size:16" json:"group_routing"`   // shared(缺省)|member
	CredentialRef string `gorm:"size:128" json:"credential_ref"` // 凭证实例名（type=lark）
	// TeamID 团队作用域（批次一百零四，入口平面团队化）：空=全局（现状语义，仅
	// admin 可管理）；非空=bq_team.slug——成员可管理本队通道，产出会话随入口落团
	//（成员只读可见，写仍限 admin）。演化批次九十四「机创会话不挂团队」：入口行
	// 挂了团队即随产出落团——入口是团队分配的，产出归属团队成立。
	TeamID    string    `gorm:"size:32;index" json:"team_id,omitempty"`
	Source    string    `gorm:"size:16" json:"source"` // conf|user
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (ImChannel) TableName() string { return "bq_im_channel" }

// Attachment 会话附件（批次八十三，对标 CubePlex 聊天附件面，表 bq_attachment）：
// 先传后绑——上传即落盘落库（session_id 空=未绑定，24h 启动清扫），创建/注入请求
// 带 file_ids 完成绑定；文本类内容在 HandleTask 按轮消费注入 LLM（consumed 标记），
// 路由词表只见原始输入不受附件污染（与跨轮历史同纪律）。落盘路径相对 storage 根。
