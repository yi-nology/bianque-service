// UserSvc 身份面服务（spec 2026-09-21-identity-isolation-accesslog）：简易登录/受控
// 注册/匿名收编/按天配额/邀请码管理。账户持久化 bq_user，配额 bq_quota_usage（CAS 扣减）。
package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v4"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	mw "git.enjoye.top/enjoydream/ekit/middleware"
	ekiterrors "git.enjoye.top/enjoydream/ekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// Viewer 请求查看者（身份隔离与配额的唯一依据）：identity 是会话归属键
// （登录=用户名；匿名=`anon:<client_id>`，缺 client_id 回落 `anon:ip:<ip>`）。
// 零值 Viewer = 机器路径（automation/alerts 创建会话），不参与配额与档位钳制。
type Viewer struct {
	Identity string
	Role     string
	IP       string
}

func (v Viewer) Anonymous() bool { return v.Role == bianqueauth.RoleAnonymous }
func (v Viewer) Admin() bool     { return v.Role == bianqueauth.RoleAdmin }
func (v Viewer) LoggedIn() bool {
	return v.Role == bianqueauth.RoleAdmin || v.Role == bianqueauth.RoleUser
}

// AnonIdentity 匿名身份合成：clientID 空（非浏览器客户端）回落按 IP 锚定——隔离与
// 配额依然成立（同一出口 IP 共享一份额度，XFF 可轮换的对抗面留给登录闸门）。
func AnonIdentity(clientID, ip string) string {
	if clientID != "" {
		return "anon:" + clientID
	}
	return "anon:ip:" + ip
}

// LoginResult 登录/注册响应（DefaultPassword=true 提示前端引导 admin 改密）。
type LoginResult struct {
	Token           string `json:"token"`
	Username        string `json:"username"`
	Role            string `json:"role"`
	DefaultPassword bool   `json:"default_password"`
}

// UserSvc 账户与配额面。全部可选项经 Set 注入（直构单测免装配）。
type UserSvc struct {
	db  *gorm.DB
	ttl time.Duration
	// seedAdminUser/seedAdminPassword 首启播种（用户表空时建 admin）；双空=admin/admin。
	seedAdminUser     string
	seedAdminPassword string
	anonDaily         int // 匿名单身份每日提问限额（0=关）
	anonIPDaily       int // 匿名按 IP 每日提问限额（0=关）
	userDaily         int // 登录用户每日提问限额（0=不限）
	regIPDaily        int // 注册端点按 IP 每日尝试上限（0=不限）
	// defaultAdminPassword 标记：播种用的是配置值还是缺省 admin/admin（登录响应提示改密）。
	seedIsDefault bool
}

// NewUserSvc 构造（ttl=签发 token 有效期；配额与播种经 Set* 注入）。
func NewUserSvc(db *gorm.DB, ttl time.Duration) *UserSvc {
	return &UserSvc{db: db, ttl: ttl, anonDaily: 0, anonIPDaily: 0, userDaily: 0, regIPDaily: 0}
}

// SetSeed 注入 admin 播种口令（空串=缺省 admin/admin，登录响应带 default_password 提示）。
func (s *UserSvc) SetSeed(user, password string) *UserSvc {
	s.seedAdminUser, s.seedAdminPassword = user, password
	s.seedIsDefault = user == "" && password == ""
	if s.seedAdminUser == "" {
		s.seedAdminUser = "admin"
	}
	if s.seedAdminPassword == "" {
		s.seedAdminPassword = "admin"
	}
	return s
}

// SetQuotas 注入每日限额（conf auth.anon_quota/user_quota 语义，0=对应层关闭）。
func (s *UserSvc) SetQuotas(anonDaily, anonIPDaily, userDaily, regIPDaily int) *UserSvc {
	s.anonDaily, s.anonIPDaily, s.userDaily, s.regIPDaily = anonDaily, anonIPDaily, userDaily, regIPDaily
	return s
}

// SeedAdmin 首启播种：用户表为空才建（幂等；并发首启唯一索引兜底，撞上即视为已播种）。
func (s *UserSvc) SeedAdmin(ctx context.Context) error {
	n, err := repo.CountUsers(ctx, s.db)
	if err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(s.seedAdminPassword), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	err = repo.CreateUser(ctx, s.db, &model.User{
		Username:  s.seedAdminUser,
		PwdHash:   string(hash),
		Role:      bianqueauth.RoleAdmin,
		CreatedAt: time.Now(),
	})
	if err != nil && isDuplicateErr(err) {
		return nil // 并发首启：对端副本已播种
	}
	return err
}

// Login 用户名密码登录：核验（禁用/口令）→ 签发带角色 JWT → 收编匿名会话 → 刷登录时间。
func (s *UserSvc) Login(ctx context.Context, username, password, clientID string) (*LoginResult, error) {
	u, err := repo.GetUserByUsername(ctx, s.db, username)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ekiterrors.NewUnauthorizedError("用户名或密码错误")
	}
	if err != nil {
		return nil, err
	}
	if u.DisabledAt != nil {
		return nil, ekiterrors.NewForbiddenError("账户已停用")
	}
	if bcrypt.CompareHashAndPassword([]byte(u.PwdHash), []byte(password)) != nil {
		return nil, ekiterrors.NewUnauthorizedError("用户名或密码错误")
	}
	tok, err := s.mint(u.Username, u.Role)
	if err != nil {
		return nil, err
	}
	repo.TouchUserLogin(ctx, s.db, u.ID)
	s.claimAnonSessions(ctx, username, clientID)
	return &LoginResult{Token: tok, Username: u.Username, Role: u.Role, DefaultPassword: s.isDefaultPassword(u)}, nil
}

// isDefaultPassword 该账户是否仍在用播种缺省口令（提示改密；仅 admin 播种账户可能命中）。
func (s *UserSvc) isDefaultPassword(u *model.User) bool {
	return s.seedIsDefault && u.Role == bianqueauth.RoleAdmin &&
		u.Username == s.seedAdminUser && bcrypt.CompareHashAndPassword([]byte(u.PwdHash), []byte(s.seedAdminPassword)) == nil
}

// Register 受控注册：邀请码 CAS 核销（并发注册仅一人胜）→ 建号 → 签发 → 收编。
// 注册端点自身按 IP 限频（reg-ip:<ip> 键，防脚本批量注册）。
func (s *UserSvc) Register(ctx context.Context, username, password, invite, clientID, ip string) (*LoginResult, error) {
	if err := validateNewUser(username, password); err != nil {
		return nil, err
	}
	if invite == "" {
		return nil, ekiterrors.NewBadRequestError("邀请码必填（注册受邀请码约束）")
	}
	day := quotaDay()
	if ok, err := repo.ConsumeQuota(ctx, s.db, "reg-ip:"+ip, day, s.regIPDaily); err != nil {
		return nil, err
	} else if !ok {
		return nil, quotaErrf("该 IP 今日注册尝试已达上限（%d 次），请明日再试", s.regIPDaily)
	}
	if _, err := repo.GetUserByUsername(ctx, s.db, username); err == nil {
		return nil, ekiterrors.NewConflictError(fmt.Sprintf("用户名 %s 已存在", username))
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return nil, err
	}
	u := &model.User{Username: username, PwdHash: string(hash), Role: bianqueauth.RoleUser, CreatedAt: time.Now()}
	if err := repo.CreateUser(ctx, s.db, u); err != nil {
		if isDuplicateErr(err) {
			return nil, ekiterrors.NewConflictError(fmt.Sprintf("用户名 %s 已存在", username))
		}
		return nil, err
	}
	ok, err := repo.ConsumeInvite(ctx, s.db, invite, username)
	if err != nil {
		return nil, err
	}
	if !ok {
		// 码无效/已用/已作废：回滚刚建的号（邀请码是注册的前置闸门，不留无码账户）。
		_ = s.db.WithContext(ctx).Where(&model.User{Username: username}).Delete(&model.User{}).Error
		return nil, ekiterrors.NewBadRequestError("邀请码无效、已使用或已作废")
	}
	tok, err := s.mint(u.Username, u.Role)
	if err != nil {
		return nil, err
	}
	s.claimAnonSessions(ctx, username, clientID)
	return &LoginResult{Token: tok, Username: u.Username, Role: u.Role}, nil
}

// ChangePassword 登录用户改密（旧口令核验；admin 改自己的也走此入口）。
func (s *UserSvc) ChangePassword(ctx context.Context, username, oldPass, newPass string) error {
	u, err := repo.GetUserByUsername(ctx, s.db, username)
	if err != nil {
		return ekiterrors.NewUnauthorizedError("请先登录")
	}
	if bcrypt.CompareHashAndPassword([]byte(u.PwdHash), []byte(oldPass)) != nil {
		return ekiterrors.NewUnauthorizedError("旧密码错误")
	}
	if len(newPass) < 6 {
		return ekiterrors.NewBadRequestError("新密码至少 6 位")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(newPass), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	return repo.UpdateUserPassword(ctx, s.db, u.ID, string(hash))
}

// Me 当前 viewer 概要（前端刷新恢复态；匿名附剩余额度）。
type MeInfo struct {
	Identity  string `json:"identity"`
	Role      string `json:"role"`
	Anonymous bool   `json:"anonymous"`
	Remaining int64  `json:"remaining"` // 匿名：今日剩余提问数（取身份层与 IP 层较小值）；非匿名恒 -1（不限）
}

func (s *UserSvc) Me(ctx context.Context, v Viewer) (*MeInfo, error) {
	info := &MeInfo{Identity: v.Identity, Role: v.Role, Anonymous: v.Anonymous(), Remaining: -1}
	if !v.Anonymous() {
		return info, nil
	}
	day := quotaDay()
	rem := int64(1 << 62)
	if s.anonDaily > 0 {
		used, err := repo.UsedToday(ctx, s.db, v.Identity, day)
		if err != nil {
			return nil, err
		}
		if r := int64(s.anonDaily - used); r < rem {
			rem = r
		}
	}
	if s.anonIPDaily > 0 && v.IP != "" {
		used, err := repo.UsedToday(ctx, s.db, "ip:"+v.IP, day)
		if err != nil {
			return nil, err
		}
		if r := int64(s.anonIPDaily - used); r < rem {
			rem = r
		}
	}
	if rem > 0 {
		info.Remaining = rem
	} else {
		info.Remaining = 0
	}
	return info, nil
}

// CheckQuestionQuota 提问扣额（Create/InjectInput 入口调用）：匿名扣身份层+IP 层双键；
// 登录用户在 userDaily>0 时按用户名扣。非匿名且不限档恒通过。
func (s *UserSvc) CheckQuestionQuota(ctx context.Context, v Viewer) error {
	if v.Admin() {
		return nil
	}
	day := quotaDay()
	if v.Anonymous() {
		if ok, err := repo.ConsumeQuota(ctx, s.db, v.Identity, day, s.anonDaily); err != nil {
			return err
		} else if !ok {
			return quotaErrf("今日匿名提问额度已用完（%d 问/天），登录后不限量", s.anonDaily)
		}
		if v.IP != "" {
			if ok, err := repo.ConsumeQuota(ctx, s.db, "ip:"+v.IP, day, s.anonIPDaily); err != nil {
				return err
			} else if !ok {
				return quotaErrf("当前网络今日提问额度已用完（%d 问/天），登录后不限量", s.anonIPDaily)
			}
		}
		return nil
	}
	if s.userDaily <= 0 {
		return nil
	}
	ok, err := repo.ConsumeQuota(ctx, s.db, v.Identity, day, s.userDaily)
	if err != nil {
		return err
	}
	if !ok {
		return quotaErrf("今日提问额度已用完（%d 问/天），请明日再试", s.userDaily)
	}
	return nil
}

// ── 邀请码管理（admin 面）──

// CreateInvite 生成邀请码（admin-only 由 handler 层守卫）。
func (s *UserSvc) CreateInvite(ctx context.Context, createdBy string) (*model.InviteCode, error) {
	code := randChars(16)
	if err := repo.CreateInvite(ctx, s.db, code, createdBy); err != nil {
		return nil, err
	}
	return &model.InviteCode{Code: code, CreatedBy: createdBy, CreatedAt: time.Now()}, nil
}

// ListInvites 最近 limit 条邀请码。
func (s *UserSvc) ListInvites(ctx context.Context, limit int) ([]model.InviteCode, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	return repo.ListInvites(ctx, s.db, limit)
}

// RevokeInvite 作废邀请码（幂等）。
func (s *UserSvc) RevokeInvite(ctx context.Context, code string) error {
	_, err := repo.RevokeInvite(ctx, s.db, code)
	return err
}

// ── 内部件 ──

// mint 签发带角色 JWT（走 ekit 全局态，auth.New 已无条件初始化）。
func (s *UserSvc) mint(username, role string) (string, error) {
	return mw.JWTGenerateToken(jwt.MapClaims{"sub": username, "role": role})
}

// claimAnonSessions 匿名会话收编：登录/注册成功时把该浏览器匿名期创建的会话归属
// 迁到用户名下（UPDATE creator 'anon:<cid>' → username）。幂等；cid 空=无从收编。
func (s *UserSvc) claimAnonSessions(ctx context.Context, username, clientID string) {
	if clientID == "" {
		return
	}
	s.db.WithContext(ctx).Model(&model.Session{}).
		Where("creator = ?", AnonIdentity(clientID, "")).
		Update("creator", username)
}

// validateNewUser 注册入参校验：用户名 3-32 字符（字母数字._-）、密码 ≥6 位。
func validateNewUser(username, password string) error {
	username = strings.TrimSpace(username)
	if len(username) < 3 || len(username) > 32 {
		return ekiterrors.NewBadRequestError("用户名须 3-32 个字符")
	}
	for _, r := range username {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-'
		if !ok {
			return ekiterrors.NewBadRequestError("用户名仅允许字母/数字/._-")
		}
	}
	if len(password) < 6 {
		return ekiterrors.NewBadRequestError("密码至少 6 位")
	}
	return nil
}

// quotaDay 配额计数的自然日键（本地时区 YYYYMMDD；跨零点自然重置）。
func quotaDay() string { return time.Now().Format("20060102") }

// quotaErrf 429 业务错误（ekit 信封；NewBizErrorWithStatus(biz, http, msg)）。
func quotaErrf(format string, args ...any) error {
	return ekiterrors.NewBizErrorWithStatus(429, 429, fmt.Sprintf(format, args...))
}

// isDuplicateErr 唯一索引冲突判定（SQLite/PG 方言差异吸收：查错误串关键词，双方言
// 的唯一冲突文案各含 unique/duplicate 且无公共结构化字段可用）。
func isDuplicateErr(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "unique") || strings.Contains(msg, "duplicate")
}
