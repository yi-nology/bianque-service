// repo_user 身份面聚合数据访问：账户/邀请码/按天配额（spec 2026-09-21-identity-isolation-accesslog）。
package repo

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/oekit/gormx"
	"github.com/oekit/pkg/pagination"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// ── 账户 ──

// CountUsers 账户总数（admin 播种判定：0=空库需播种）。
func CountUsers(ctx context.Context, db *gorm.DB) (int64, error) {
	var n int64
	err := db.WithContext(ctx).Model(&model.User{}).Count(&n).Error
	return n, err
}

// GetUserByUsername 按登录名取账户；不存在返回 gorm.ErrRecordNotFound 原样。
func GetUserByUsername(ctx context.Context, db *gorm.DB, username string) (*model.User, error) {
	var row model.User
	err := db.WithContext(ctx).Where(&model.User{Username: username}).First(&row).Error
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// CreateUser 建账户（唯一索引兜底重名；调用方先查重给出友好错误）。
func CreateUser(ctx context.Context, db *gorm.DB, u *model.User) error {
	return db.WithContext(ctx).Create(u).Error
}

// TouchUserLogin 刷新最近登录时间（失败不阻塞登录主链路，由调用方忽略）。
func TouchUserLogin(ctx context.Context, db *gorm.DB, id uint64) {
	_ = db.WithContext(ctx).Model(&model.User{}).Where(&model.User{ID: id}).
		Update("last_login_at", time.Now()).Error
}

// UpdateUserPassword 改密（调用方已完成旧口令核验与 bcrypt 散列）。
func UpdateUserPassword(ctx context.Context, db *gorm.DB, id uint64, hash string) error {
	return db.WithContext(ctx).Model(&model.User{}).Where(&model.User{ID: id}).
		Update("pwd_hash", hash).Error
}

// ── 邀请码 ──

// SetUserDisabled 账号启停（批次四百三十八）：写 disabled_at（停用=置当前时刻，
// 启用=清空）。
//
// 语义：disabled_at 非空 = 账号停用。停用的账号**不能登录**（登录面已强制执行），
// 且其**存量 token 即刻作废**（角色对账收敛成 auth.RoleDisabled ⇒ 中间件 401）。
//
// ⚠️ 启用必须走 map 形态显式置 NULL：GORM 的 Update 传 nil 会跳过该列（不会清空）。
func SetUserDisabled(ctx context.Context, db *gorm.DB, id uint64, disabled bool) error {
	if disabled {
		now := time.Now()
		return db.WithContext(ctx).Model(&model.User{}).Where("id = ?", id).
			Update("disabled_at", &now).Error
	}
	return db.WithContext(ctx).Model(&model.User{}).Where("id = ?", id).
		Updates(map[string]any{"disabled_at": nil}).Error
}

// BumpTokenEpoch 递增令牌代次（批次四百四十三：全量吊销面）。
//
// 递增 ⇒ 该账号**所有**存量 JWT 一次性作废（鉴权时 claim 代次与 DB 行对账不匹配即
// 拒）——用于改密 / 停用 / 恢复启用等安全事件。
//
// ⚠️ 用 SQL 表达式自增（gorm.Expr）而非「读出来 +1 写回」——并发下两个事件各自
// 读到同一个旧值就会**丢一次递增**（其中一个事件的吊销面失效）。
func BumpTokenEpoch(ctx context.Context, db *gorm.DB, id uint64) error {
	return db.WithContext(ctx).Model(&model.User{}).Where("id = ?", id).
		Update("token_epoch", gorm.Expr("token_epoch + 1")).Error
}

// ClearMustChangePassword 解除「必须改密」标志（批次四百四十三：初始口令治理）。
//
// 改密成功即调用——改完就是新口令，初始口令治理的目的已达成。
func ClearMustChangePassword(ctx context.Context, db *gorm.DB, id uint64) error {
	return db.WithContext(ctx).Model(&model.User{}).Where("id = ?", id).
		Update("must_change_password", false).Error
}

// ── 账号目录分页（批次四百四十二：企业级规模面）──

// 用户目录分页档位（0=缺省时取此；上限防「一页拉全量」绕过分页）。
const (
	userPageSizeDefault = 50
	userPageSizeMax     = 200
)

// userPagePolicy 目录分页口径（缺省 50 / 上限 200，超限钳上限）——归一化与
// offset 溢出保护单源 = pkg/pagination.Policy。
var userPagePolicy = pagination.Policy{
	DefaultPageSize: userPageSizeDefault,
	MaxPageSize:     userPageSizeMax,
}

// ListUsersPage 账号目录分页查询（批次四百四十二）：返回**当页行 + 命中总数**
// （两者同一 WHERE ⇒ 两数一致；分页面必须给 total，否则前端算不出总页数）。
//
// 参数：includeDisabled=是否含停用账号；keyword=用户名模糊匹配（字面匹配，通配符
// 已转义）；page=页码（1 起，≤1 视作首页）；pageSize=每页条数（≤0 取缺省，
// 超上限钳到上限）。
func ListUsersPage(ctx context.Context, db *gorm.DB, includeDisabled bool, keyword string, page, pageSize int) ([]model.User, int64, error) {
	q := db.WithContext(ctx).Model(&model.User{})
	if !includeDisabled {
		q = q.Where("disabled_at IS NULL")
	}
	if kw := strings.TrimSpace(keyword); kw != "" {
		// 通配符转义单源 = gormx.LikeContains（%/_ 按**字面**匹配；否则搜 "%"
		// 命中全部账号，分页被绕掉）。
		q = q.Where(`username LIKE ? ESCAPE '\'`, gormx.LikeContains(kw))
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	page, pageSize = userPagePolicy.Normalize(page, pageSize)
	var out []model.User
	err := q.Order("username ASC").Limit(pageSize).Offset(userPagePolicy.Offset(page, pageSize)).Find(&out).Error
	if err != nil {
		return nil, 0, err
	}
	return out, total, nil
}

// CreateInvite 登记邀请码（code 由服务层生成）。
func CreateInvite(ctx context.Context, db *gorm.DB, code, createdBy string) error {
	return db.WithContext(ctx).Create(&model.InviteCode{Code: code, CreatedBy: createdBy, CreatedAt: time.Now()}).Error
}

// ListInvites 最近 limit 条邀请码（新→旧，管理面列表）。
func ListInvites(ctx context.Context, db *gorm.DB, limit int) ([]model.InviteCode, error) {
	var out []model.InviteCode
	err := db.WithContext(ctx).Order("created_at DESC").Limit(limit).Find(&out).Error
	return out, err
}

// RevokeInvite 作废未使用的邀请码；已使用/已作废/不存在返回 false（幂等语义）。
func RevokeInvite(ctx context.Context, db *gorm.DB, code string) (bool, error) {
	res := db.WithContext(ctx).Model(&model.InviteCode{}).
		Where("code = ? AND used_at IS NULL AND revoked_at IS NULL", code).
		Update("revoked_at", time.Now())
	return res.RowsAffected > 0, res.Error
}

// ConsumeInvite 消费邀请码（CAS）：仅未使用且未作废的码可被核销，并发注册仅一人胜出。
func ConsumeInvite(ctx context.Context, db *gorm.DB, code, username string) (bool, error) {
	res := db.WithContext(ctx).Model(&model.InviteCode{}).
		Where("code = ? AND used_at IS NULL AND revoked_at IS NULL", code).
		Updates(map[string]any{"used_by": username, "used_at": time.Now()})
	return res.RowsAffected > 0, res.Error
}

// ── 按天配额 ──

// ConsumeQuota 配额扣减（CAS）：`used < limit` 才自增；无行时先插行（并发首扣只成
// 一行）再重试一次；仍 0 行 = 触顶。limit<=0 视为不限（恒真，不落库）。
func ConsumeQuota(ctx context.Context, db *gorm.DB, identity, day string, limit int) (bool, error) {
	if limit <= 0 {
		return true, nil
	}
	ok, err := bumpQuota(ctx, db, identity, day, limit)
	if err != nil || ok {
		return ok, err
	}
	// 无行首扣：插入占位行（唯一索引冲突安全），再补一次自增。
	row := model.QuotaUsage{Identity: identity, Day: day}
	if err := db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error; err != nil {
		return false, err
	}
	return bumpQuota(ctx, db, identity, day, limit)
}

func bumpQuota(ctx context.Context, db *gorm.DB, identity, day string, limit int) (bool, error) {
	res := db.WithContext(ctx).Model(&model.QuotaUsage{}).
		Where("identity = ? AND day = ? AND used < ?", identity, day, limit).
		Update("used", gorm.Expr("used + 1"))
	return res.RowsAffected > 0, res.Error
}

// UsedToday 当日已用量（无行=0）。
func UsedToday(ctx context.Context, db *gorm.DB, identity, day string) (int, error) {
	var row model.QuotaUsage
	err := db.WithContext(ctx).Where(&model.QuotaUsage{Identity: identity, Day: day}).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return row.Used, nil
}

// HasActiveSessionShare 会话是否存在活跃（未撤销）分享——分享链接持有者的越权读取豁免依据。
func HasActiveSessionShare(ctx context.Context, db *gorm.DB, sessionID string) (bool, error) {
	var n int64
	err := db.WithContext(ctx).Model(&model.SessionShare{}).
		Where("session_id = ? AND revoked_at IS NULL", sessionID).Count(&n).Error
	return n > 0, err
}

// GetUserByOidcSub 按 OIDC sub 取账号（批次九十二；NULL=本地账号不命中）。
func GetUserByOidcSub(ctx context.Context, db *gorm.DB, sub string) (*model.User, error) {
	var row model.User
	err := db.WithContext(ctx).Where("oidc_sub = ?", sub).First(&row).Error
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// BindUserOidcSub 同名账号绑定 OIDC sub（批次九十二 auto_link 路径；唯一索引裁并发
// 双绑——撞索引返回 duplicate 错误由调用方收口）。
func BindUserOidcSub(ctx context.Context, db *gorm.DB, id uint64, sub string) error {
	return db.WithContext(ctx).Model(&model.User{}).Where(&model.User{ID: id}).
		Update("oidc_sub", sub).Error
}

// SetUserRole 全局角色变更（批次二百六十七；词表校验与守卫在 service.SetRole，
// 本层只落库）。返回受影响行数（0=用户不存在）。
func SetUserRole(ctx context.Context, db *gorm.DB, id uint64, role string) (int64, error) {
	res := db.WithContext(ctx).Model(&model.User{}).Where(&model.User{ID: id}).
		Update("role", role)
	return res.RowsAffected, res.Error
}

// CountAdmins 未停用 admin 数（SetRole 降级守卫：最后一个 admin 不可降——
// 平台失管比单点风险更大，恢复须走 DB/播种路径）。
func CountAdmins(ctx context.Context, db *gorm.DB) (int64, error) {
	var n int64
	err := db.WithContext(ctx).Model(&model.User{}).
		Where("role = ? AND disabled_at IS NULL", "admin").Count(&n).Error
	return n, err
}
