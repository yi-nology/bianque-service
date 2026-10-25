// 身份与配额域：用户 / 团队 / 成员 / 邀请码 / 配额用量 / 系统设置。
package model

import (
	"time"
)

type User struct {
	ID uint64 `json:"id"`
	// Username 登录名兼会话归属键（Session.Creator 直接存用户名；唯一索引防重号）。
	Username string `gorm:"size:64;uniqueIndex" json:"username"`
	PwdHash  string `gorm:"size:128" json:"-"` // bcrypt（不外发）
	// Role admin（全可见+管理面）| user（仅自己会话）。旧 JWT 无 role claim 按 admin 降级。
	Role string `gorm:"size:16" json:"role,omitempty"`
	// OidcSub OIDC 身份绑定（批次九十二）：IdP 的 sub claim；NULL=本地口令账号
	//（uniqueIndex 下多账号空值须 NULL 而非空串——'' 会撞唯一索引）。
	OidcSub     *string    `gorm:"size:128;uniqueIndex" json:"-"`
	DisabledAt  *time.Time `json:"disabled_at,omitempty"`
	LastLoginAt *time.Time `json:"last_login_at,omitempty"`
	// TokenEpoch 令牌代次（批次四百四十三：企业级「全量吊销」面）。
	//
	// 签发时把当前代次写进 JWT claim；鉴权时与 DB 行对账 ⇒ **不匹配即作废**。
	// 用途：改密 / 停用 / 恢复启用等**安全事件**发生时递增代次 ⇒ 该账号**所有**存量
	// token 一次性作废（不必等 TTL 到期）——企业标准做法（对标「改密后其它设备需重新
	// 登录」）。⚠️ 存量 token 无 epoch claim ⇒ 读作 0 ⇒ 首次升级不误杀（DB 代次为 0
	// 时相等 ⇒ 有效）；而用户一旦改过密（代次>0）⇒ 改密前的 token（claim 0）全部作废
	// ⇒ 正是期望语义。
	TokenEpoch int64 `json:"token_epoch,omitempty"`
	// MustChangePassword 是否**必须**先改口令（批次四百四十三：企业级初始口令治理）。
	//
	// 此前只有「前端提示」（登录响应的 default_password 标记）⇒ **API 侧不强制**
	// ⇒ 播种的众所周知默认口令（admin/admin）可以一直用下去 ⇒ 真实的企业级缺口
	// （「首次登录必须改密」是基线要求）。
	// 置位时机=播种了**众所周知默认口令**时；改密后自动清除。
	MustChangePassword bool      `json:"must_change_password,omitempty"`
	CreatedAt          time.Time `json:"created_at"`
}

func (User) TableName() string { return "bq_user" }

// Team 团队（批次九十四，G2b；对齐 CubePlex org/workspace 最小面）：admin 建、成员制。
// 资源（会话/凭证）team 侧引用键=slug（改名不改 slug）；team 非空资源仅成员+admin 可见，
// 空=既有全局语义（向后兼容，匿名/存量形态零漂移）。表 bq_team。

type Team struct {
	ID        uint64 `json:"id"`
	Slug      string `gorm:"size:32;uniqueIndex" json:"slug"` // ^[a-z0-9][a-z0-9-]{1,31}$
	Name      string `gorm:"size:64" json:"name"`
	CreatedBy string `gorm:"size:64" json:"created_by,omitempty"`
	// Instruction 团队人设（批次二百四十三）：团队级默认设定，注入该队会话每个 LLM
	// 环节（会话级 custom_instruction 优先覆盖；同一通道无独立段）。AutoMigrate 幂等补列。
	Instruction string    `gorm:"type:text" json:"instruction,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
}

func (Team) TableName() string { return "bq_team" }

// TeamMember 成员关系（username 引用 bq_user；删用户不级联——成员清理走管理面）。
// 表 bq_team_member。

type TeamMember struct {
	ID       uint64 `json:"id"`
	TeamSlug string `gorm:"size:32;uniqueIndex:uq_team_member,priority:1" json:"team_slug"`
	Username string `gorm:"size:64;uniqueIndex:uq_team_member,priority:2" json:"username"`
	// Role 团队角色（批次一百一十四 owner/member + 批次二百四十五 admin 档）：
	// owner=团队长（唯一可改角色/转让/删队）| admin=团队管理员（可管成员）| member=普通
	// 成员。建团即插 owner 行；存量团队 CreatedBy 兜底（IsOwner 双判）。
	Role string `gorm:"size:8;default:member" json:"role,omitempty"`
	// Source 成员来源（批次二百四十五 OIDC 双向回收安全阀）：manual=管理面手加（缺省，
	// 存量行同值永不回收）| oidc=登录同步（prune 开启时按本次 groups 全集差集回收）。
	Source    string    `gorm:"size:16;default:manual" json:"source,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

func (TeamMember) TableName() string { return "bq_team_member" }

// 团队角色与成员来源词表（批次一百一十四/二百四十五）。
const (
	TeamRoleOwner  = "owner"  // 团队长：唯一可改角色/转让/删队
	TeamRoleAdmin  = "admin"  // 团队管理员：可管成员（批次二百四十五角色细化）
	TeamRoleMember = "member" // 普通成员

	TeamMemberSourceManual = "manual" // 管理面手加（缺省；存量行同值）
	TeamMemberSourceOidc   = "oidc"   // OIDC 登录同步（prune 差集回收对象）
)

// InviteCode 注册邀请码（受控开放注册的闸门）：admin 生成、一次性消费、可作废。
// 表 bq_invite_code。

type InviteCode struct {
	Code      string     `gorm:"primaryKey;size:32" json:"code"`
	CreatedBy string     `gorm:"size:64" json:"created_by,omitempty"`
	UsedBy    string     `gorm:"size:64" json:"used_by,omitempty"`
	UsedAt    *time.Time `json:"used_at,omitempty"`
	RevokedAt *time.Time `json:"revoked_at,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
}

func (InviteCode) TableName() string { return "bq_invite_code" }

// QuotaUsage 按身份按天的用量计数（匿名提问限额/注册 IP 限频共用，spec 决策 5/7）。
// 扣减走单条条件 UPDATE（used<limit 才自增），0 行=触顶——锚点 CAS 同款并发套路。
// 删会话不返还：计数独立于会话行，堵「删会话重置额度」。表 bq_quota_usage。

type QuotaUsage struct {
	// Identity 配额键：`anon:<client_id>` / `ip:<ip>` / `reg-ip:<ip>` / 用户名。
	Identity string `gorm:"size:80;uniqueIndex:uq_quota_identity_day,priority:1" json:"identity"`
	Day      string `gorm:"size:8;uniqueIndex:uq_quota_identity_day,priority:2" json:"day"` // 本地时区 YYYYMMDD
	Used     int    `json:"used"`
}

func (QuotaUsage) TableName() string { return "bq_quota_usage" }

// AccessLog HTTP 访问行为日志（spec §3）：IP/行为/记录三要素统一落库，admin 查询面。
// 不记请求体（凭证面脱敏红线）；探活/静态资源不记。表 bq_access_log。

type Setting struct {
	Key       string    `gorm:"primaryKey;size:64" json:"key"`
	Value     string    `gorm:"type:text" json:"value,omitempty"`
	UpdatedAt time.Time `json:"updated_at,omitempty"`
}

func (Setting) TableName() string { return "bq_setting" }

// SessionInput 排队输入（真队列化，spec 2026-09-21-conversation-uplift P1-1）：取代
// pending_input 单列 `\n` 拼接的伪队列——逐条准入/逐条状态，事件流与队列管理面可溯源。
// 表 bq_session_input。消费模型：认领时取全部 admitted 拼接为一轮输入（保多专家编排的
// 成本模型），逐条标 consumed 回填轮次。
