// 告警域：告警事件、路由与入站 webhook 源/事件。
package model

import (
	"time"
)

type Alert struct {
	ID          uint64 `gorm:"primaryKey" json:"id"`
	Source      string `gorm:"size:64;index" json:"source"` // alertmanager|nightingale|zabbix|…
	Fingerprint string `gorm:"size:256;uniqueIndex:uq_alert_fp" json:"fingerprint"`
	StartsAt    string `gorm:"size:40;uniqueIndex:uq_alert_fp" json:"starts_at"` // RFC3339（空=服务端补当前）
	Severity    string `gorm:"size:16" json:"severity"`                          // critical|warning|info
	Host        string `gorm:"size:64;index" json:"host"`                        // labels.host 槽位（风暴合并同档分桶锚）
	Title       string `gorm:"size:512" json:"title"`
	Labels      string `gorm:"type:text" json:"labels"`      // JSON（logredact 后落库）
	Annotations string `gorm:"type:text" json:"annotations"` // JSON（logredact 后落库）
	SessionID   string `gorm:"size:64;index" json:"session_id"`
	Status      string `gorm:"size:24;index" json:"status"`
	// CallbackURL 告警源回推地址（轻量回写 C1）：webhook 入站携带、会话终态回推处理结果
	// JSON（有损不阻塞；失败仅审计留痕）。
	CallbackURL string     `gorm:"size:512" json:"callback_url,omitempty"`
	NotifiedAt  *time.Time `json:"notified_at,omitempty"` // 出站回写已完成标记（回推成功落时刻）
	// CorrelationKey 关联组拓扑键（批次九十一告警关联降噪）：host 优先、回落
	// labels.cluster（字符集守卫同 host）。同键窗口内首条建会话、余者挂组注入既有会话；
	// 空=不参与关联（键不可提取或特性关）。
	CorrelationKey string    `gorm:"size:128;index" json:"correlation_key,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
}

func (Alert) TableName() string { return "bq_alert" }

// ChainTemplate 控制台自定义诊断链（spec 2026-09-18-chain-v2-workflow §5）：Spec 是
// agents.ChainDef 的 JSON 形态；Enabled 即运行真值（启动装配与 reload 以 DB 为准，
// 与专家 toggle 同纪律）。删除仅限停用态、有 automation 绑定拒绝（服务层裁决）。

type AlertRoute struct {
	ID       uint64 `json:"id"`
	Name     string `gorm:"size:128" json:"name,omitempty"`    // 人读名（管理面展示；可空）
	Severity string `gorm:"size:16" json:"severity,omitempty"` // critical|warning|…（空=任意）
	Source   string `gorm:"size:64" json:"source,omitempty"`   // 告警源标识（空=任意）
	Labels   string `gorm:"type:text" json:"labels,omitempty"` // JSON map 全键值命中
	Chain    string `gorm:"size:128" json:"chain,omitempty"`   // 诊断链 slug（空=不绑链，纯落团路由）
	// TeamID 团队作用域：命中路由的告警产出会话落该团队（入口挂团语义）。
	TeamID    string    `gorm:"size:32;index" json:"team_id,omitempty"`
	Enabled   bool      `json:"enabled"`
	Origin    string    `gorm:"size:16" json:"origin"` // conf|user（conf seed 留痕）
	CreatedBy string    `gorm:"size:64" json:"created_by,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (AlertRoute) TableName() string { return "bq_alert_route" }

// WebhookEvent 事件源触发留痕（管理面「最近触发」数据源；rejection 带原因可溯源）。

type WebhookSource struct {
	ID         uint64 `json:"id"`
	Name       string `gorm:"size:64;uniqueIndex" json:"name"`       // slug：^[a-z0-9][a-z0-9-]{1,63}$（URL 段）
	Secret     string `gorm:"size:128" json:"-"`                     // 接入密钥（仅创建/重置响应返回一次，列表不外露）
	Entry      string `gorm:"size:16" json:"entry"`                  // incident|patrol|query|chain（healthcheck 无意义禁用）
	ExpertSlug string `gorm:"size:128" json:"expert_slug,omitempty"` // 显式绑定专家/链（链视图成员；空=自动路由）
	Host       string `gorm:"size:255" json:"host,omitempty"`        // 诊断目标（空=按事件文本自动识别）
	Cluster    string `gorm:"size:64" json:"cluster,omitempty"`      // K8s 集群目标（与 host 互斥语义）
	Filters    string `gorm:"type:text" json:"filters,omitempty"`    // JSON 数组 [{path,op,value}]，全部命中才放行
	Template   string `gorm:"type:text" json:"template,omitempty"`   // 会话输入模板 {{path}} 占位；空=载荷原文
	// Sink 事件去向（批次九十一）：空=建会话（现状）；memory=事件→事实卡候选
	//（needs_review 待裁决，机器身份 createdBy=event；锚点 host/cluster 必配一，不建会话）。
	Sink              string `gorm:"size:16" json:"sink,omitempty"`
	SignatureRequired bool   `gorm:"default:false" json:"signature_required"` // true=必须 HMAC-SHA256 签名头（不收裸 token）
	RatePerMin        int    `json:"rate_per_min,omitempty"`                  // 每分钟触发上限（0=不限；内存令牌，cluster 按副本计）
	Enabled           bool   `gorm:"default:true" json:"enabled"`
	// TeamID 团队作用域（批次一百一十二，入口平面团队化收官）：空=全局仅 admin；
	// 非空=成员可管本队源，事件产出会话随源落团（成员只读可见）。
	TeamID    string    `gorm:"size:32;index" json:"team_id,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (WebhookSource) TableName() string { return "bq_webhook_source" }

// AlertRoute 告警→链/团队路由规则（批次一百一十二 DB 化：conf alert.chain_routes 降级
// 一次性幂等 seed 源，Origin=conf 留痕——复用 IM 通道 DB 化同套路）。按 id 升序首条
// 命中（seed 保序）；Severity/Source 空=任意档/任意源；Labels JSON map 全键值命中；
// Chain 空=纯挂团路由（不改动默认 severity 映射，仅落团）；命中路由的 TeamID 决定
// 告警产出会话的团队归属（未命中路由=全局机器会话）。表 bq_alert_route。

type WebhookEvent struct {
	ID        uint64    `json:"id"`
	Source    string    `gorm:"size:64;index:idx_bq_wh_evt_source,priority:1" json:"source"`
	Status    string    `gorm:"size:16;index:idx_bq_wh_evt_source,priority:2" json:"status"` // accepted|rejected
	Reason    string    `gorm:"size:64" json:"reason,omitempty"`                             // rejected 原因：bad_token|bad_signature|disabled|filtered|rate_limited|bad_payload|error
	SessionID string    `gorm:"size:64;index" json:"session_id,omitempty"`
	Payload   string    `gorm:"type:text" json:"payload,omitempty"` // 请求体快照（截 2000 字）
	CreatedAt time.Time `json:"created_at"`
}

func (WebhookEvent) TableName() string { return "bq_webhook_event" }

// Artifact 会话产物（批次八十六，spec COMPETENCE_UPLIFT_SPEC §5，对标 CubePlex
// artifacts 版本化交付物）：会话内可下载/可迭代的交付文件——报告导出、脚本、
// 数据件、显式登记的工具产物。同 (session, kind, title) 视为同一产物，重复登记
// 即追加版本（latest_seq 缓存当前版本号）；内容内联存储（文本类，上限 256KB），
// append-only 对齐 Event 纪律。
