// 记忆域：记忆原子与其分页游标。
package model

import (
	"time"
)

type MemoryAtom struct {
	ID uint64 `json:"id"`
	// SubjectKind 锚点类型：host|cluster|global（global 用空 Subject 参与一切召回）。
	SubjectKind string `gorm:"size:16;index:idx_bq_memory_subject,priority:1" json:"subject_kind"`
	// Subject 锚点值（host 名/IP 或集群名；global 为空串）。
	Subject    string `gorm:"size:128;index:idx_bq_memory_subject,priority:2" json:"subject,omitempty"`
	Assertion  string `gorm:"size:500" json:"assertion"`       // 规范化事实（一句话）
	Quote      string `gorm:"size:300" json:"quote,omitempty"` // 原文引用（≤200 字，溯源）
	Kind       string `gorm:"size:16;index" json:"kind"`       // fact|decision|preference
	Importance string `gorm:"size:8" json:"importance"`        // high|medium|low
	// Signature 创建期去重签名（sha256 hex，48 位截断），唯一索引。
	Signature    string  `gorm:"size:64;uniqueIndex:uq_bq_memory_signature" json:"-"`
	Status       string  `gorm:"size:16;index" json:"status"` // active|needs_review|superseded|deprecated
	SupersededBy *uint64 `json:"superseded_by,omitempty"`
	// SourceCaseID/SourceSessionID 溯源（人工新建时留空/填 manual）。
	SourceCaseID    string `gorm:"size:64" json:"source_case_id,omitempty"`
	SourceSessionID string `gorm:"size:64" json:"source_session_id,omitempty"`
	CreatedBy       string `gorm:"size:32" json:"created_by"` // distill|user|event（批次九十一 webhook sink=memory）
	// Embedding 断言向量（批次一百九十五 R1 语义检索）：JSON []float32（rag.embedding
	// 配置齐时建卡随写随存）；空=无向量（包含匹配兜底——增益件纪律，缺 embedder 不降级）。
	Embedding string `gorm:"type:text" json:"-"`
	// TeamID 团队维度（批次一百一十五）：空=global（全员可召回）；非空=bq_team.slug
	//（团队经验事实，成员召回 global+本队 两层；管理面成员可见本队行）。
	TeamID string `gorm:"size:32;index" json:"team_id,omitempty"`
	// Redacted 落库前是否已过脱敏面（批次三百五十三补列）。
	//
	// 补这一列是因为内核契约的 types.Provenance.Redacted 要求这个事实**可查**：
	// 存量行（批次三百五十三之前的写入）没有经过脱敏，记 false（=「未确认脱敏」）；
	// 新写入路径记 true。
	//
	// 缺这一列就只能恒填 false 或恒填 true——前者让内核以为记忆是明文（错），
	// 后者让内核以为存量行也脱敏过（更错，且是更难发现的那种错）。
	Redacted  bool      `json:"redacted"`
	Hits      int       `json:"hits"` // 召回命中计数（观测用）
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (MemoryAtom) TableName() string { return "bq_memory_atom" }

// MemoryEntity 记忆实体（批次三百五十三，bq_memory_entity）：锚点
// (subject_kind, subject) 的**归一身份**——对标 agent-memory 内核的 types.Entity。
//
// # 它是投影，不是真源
//
// 真源是事实卡本身（MemoryAtom）。实体存在的意义是给「同一个对象的多种叫法」
// 一个共同的锚，让内核的归一、去重、页面重生成有落点。投影丢了可以从事实卡
// 全量重建（memstore.RebuildEntities）——所以它是可再生的，不值得为它上锁。
//
// # ID 为什么是派生的
//
// 实体标识由 (entity_type, canonical_name) 确定性派生（memstore.EntityID），
// 不是数据库自增。理由：记忆要能跨宿主搬家（内核的 .hmpkg 迁移包），自增 ID
// 到了别的宿主就对不上任何东西；派生的标识处处相等、可重算、幂等 upsert
// 无竞态窗口。代价是「改名即换实体」——那由别名表收敛（名字变、实体不变）。
type MemoryEntity struct {
	// ID 实体标识：ent_<16 位 hex>。
	ID string `gorm:"primaryKey;size:32" json:"id"`
	// EntityType 实体类型（宿主词表：host|cluster）。内核当不透明字符串处理——
	// 记忆内核不认识任何宿主领域概念，类型值由宿主投影时给定。
	EntityType string `gorm:"size:16;uniqueIndex:uq_bq_memory_entity_name,priority:1" json:"entity_type"`
	// CanonicalName 规范名（锚点值，小写归一）。
	CanonicalName string `gorm:"size:128;uniqueIndex:uq_bq_memory_entity_name,priority:2" json:"canonical_name"`
	// AtomCount 归属该实体的**活跃**事实卡数。
	//
	// 维护方式是**重算**而不是增量（memstore.BumpEntityAtomCount）：增量的漂移
	// 不可自愈——漏一次加一次就永远差一，且没有任何症状；重算永远正确。
	AtomCount int `json:"atom_count"`
	// LastPromotedAt 最近一次有事实卡落到该实体的时刻。
	LastPromotedAt time.Time `json:"last_promoted_at"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

func (MemoryEntity) TableName() string { return "bq_memory_entity" }

// MemoryAlias 实体别名（批次三百五十三，bq_memory_alias）：同一对象的多种叫法
// 收敛到一张卡上。
//
// # 当前无写入源，这是**如实**的空表而非半成品
//
// 归一需要模型判定（内核的 pipeline/entity 走 LLM 比对别名），宿主尚未接入
// 该面。此表先立契约位：内核的 EntityStore.SaveAlias/ListAliases 需要它，
// 且归一面一落地就不必再做一次迁移——那时这张表是空的，不需要回填。
type MemoryAlias struct {
	// Alias 别名字面（归一后的小写形式）。
	Alias string `gorm:"primaryKey;size:128" json:"alias"`
	// EntityID 指向的实体标识。
	EntityID string `gorm:"primaryKey;size:32;index" json:"entity_id"`
	// EntityType 实体类型（便于跨类型消歧）。
	EntityType string `gorm:"size:16" json:"entity_type"`
	// CreatedBy 谁建立的这个别名（rule|model|user——模型猜的与人工确认的不是一回事）。
	CreatedBy string    `gorm:"size:16" json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
}

func (MemoryAlias) TableName() string { return "bq_memory_alias" }

// MemorySubjectPage 患者画像页（批次八十一，对标 Octop EntityPage）：锚点级
// markdown 摘要，LLM 从 active 事实卡生成（mock 确定性占位）。UserNotes 独列
// 存储、生成路径永不触碰——比 Octop「重生成须保留用户区」更硬的隔离；事实卡
// 变更置 Dirty（管理面按需重生成，旧画像保留至新画像成功落库）。
//
// # TeamID：画像按队分页（批次三百八十九）
//
// TeamID 进**复合主键** ⇒ 同一个锚点每个队各有一页 ✓。
//
// 为什么必须有它：画像是**事实的摘要** ✓，而事实已按队隔离 ✓
// ⇒ 摘要若不分视角，就把别队的事实揉进一张**人人能看**的页里 ✓
// ⇒ 那是**内容泄漏** ✓，不是「少了个字段」✓。
//
// 空 = 全局页 ✓（只汇总全局事实 ✓，与内核「全局页只汇总全局事实」同款 ✓）；
// 非空 = 本队页 ✓（只汇总本队事实 ✓）。
type MemorySubjectPage struct {
	SubjectKind string    `gorm:"primaryKey;size:16" json:"subject_kind"`
	Subject     string    `gorm:"primaryKey;size:128" json:"subject"`
	TeamID      string    `gorm:"primaryKey;size:64" json:"team_id"` // 空=全局页；非空=本队页
	Content     string    `gorm:"type:text" json:"content"`          // LLM/占位生成的画像 markdown
	UserNotes   string    `gorm:"type:text" json:"user_notes"`       // 人工备注（生成永不覆写）
	Mock        bool      `json:"mock"`                              // true=mock 占位画像（供链路验收）
	Dirty       bool      `gorm:"index" json:"dirty"`                // 事实卡已变、画像待更新
	GeneratedAt time.Time `json:"generated_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func (MemorySubjectPage) TableName() string { return "bq_memory_subject_page" }

// ImBinding IM 入站会话绑定（批次八十二，bq_im_binding）：同一 IM 会话锚点
// （channel:subject:chat_type）钉住同一扁鹊会话——跨消息续问、跨重启续绑
// （Octop session_key 同款；机器身份 creator=im:<channel>）。批次八十五群聊平面：
// 群绑定键改 `<channel>:group:<chat_id>`（shared）/`<channel>:group:<chat_id>:
// <sender>`（member，按成员各一会话），chat_id/sender_id/routing_mode 三列透出
// 群态（routing_mode 空=p2p 存量语义）。
