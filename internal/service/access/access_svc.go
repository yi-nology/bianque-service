// 个人访问密钥服务（0.14.0，对齐 LoopForge「访问密钥」）：
// 登录用户自助创建/查看/撤销，明文只在创建响应出现一次。
//
// 鉴权语义：`Authorization: Bearer bqpat_…` 仅代表持有人本人，权限按**当前 DB 角色**
// 解析（降权即时生效）；改密/停用使 token_epoch 失配 ⇒ 存量密钥随之作废。
// 访问密钥不能管理访问密钥：token 管理端点只接受登录态 JWT（handler 层判定）。
package access

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"
	"gorm.io/gorm"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
)

const (
	// TokenPrefix 明文可识别前缀（鉴权中间件据此快速分流；非 JWT）。
	TokenPrefix = bianqueauth.AccessTokenPrefix
	// MaxNameLen 备注上限（字符数）。
	MaxNameLen = 64
	// MaxExpiresInDays 最长有效期。
	MaxExpiresInDays = 365
	// DefaultExpiresInDays 缺省有效期（handler 未给时使用）。
	DefaultExpiresInDays = 30
)

// Svc 访问密钥服务。
type Svc struct {
	db   *gorm.DB
	user *identity.UserSvc
}

// NewSvc 构造（user 用于解析当前角色与令牌代次；nil=只读管理不可用）。
func NewSvc(db *gorm.DB, user *identity.UserSvc) *Svc {
	return &Svc{db: db, user: user}
}

// Create 生成并落库一枚密钥（返回明文；调用方只可展示一次）。
func (s *Svc) Create(ctx context.Context, v identity.Viewer, name string, expiresInDays int) (*model.AccessToken, string, error) {
	username := strings.TrimSpace(v.Identity)
	if username == "" || v.Role == "anonymous" {
		return nil, "", ekiterrors.NewBizErrorWithStatus(401, 401, "请先登录")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, "", ekiterrors.NewBadRequestError("密钥名称不能为空")
	}
	if len([]rune(name)) > MaxNameLen {
		return nil, "", ekiterrors.NewBadRequestError("密钥名称过长（≤64 字符）")
	}
	if expiresInDays == 0 {
		expiresInDays = DefaultExpiresInDays
	}
	if expiresInDays < 1 || expiresInDays > MaxExpiresInDays {
		return nil, "", ekiterrors.NewBadRequestError("有效期需在 1–365 天之间")
	}
	if s.user == nil {
		return nil, "", ekiterrors.NewBizErrorWithStatus(503, 503, "账号面未装配")
	}
	epoch, err := s.user.TokenEpoch(username)
	if err != nil {
		return nil, "", ekiterrors.NewBizErrorWithStatus(400, 400, "账号状态读取失败，请稍后重试")
	}

	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return nil, "", ekiterrors.NewBizErrorWithStatus(500, 500, "密钥生成失败")
	}
	plain := TokenPrefix + base64.RawURLEncoding.EncodeToString(raw)
	sum := sha256.Sum256([]byte(plain))
	now := time.Now()
	row := &model.AccessToken{
		Name:       name,
		Prefix:     plain[:len(TokenPrefix)+6],
		TokenHash:  hex.EncodeToString(sum[:]),
		Username:   username,
		TokenEpoch: epoch,
		ExpiresAt:  now.Add(time.Duration(expiresInDays) * 24 * time.Hour),
	}
	if err := repo.CreateAccessToken(ctx, s.db, row); err != nil {
		return nil, "", ekiterrors.NewBizErrorWithStatus(500, 500, "密钥保存失败")
	}
	return row, plain, nil
}

// List 列出自己的密钥（新→旧；撤销行保留，前端置灰）。
func (s *Svc) List(ctx context.Context, v identity.Viewer, limit int) ([]model.AccessToken, error) {
	username := strings.TrimSpace(v.Identity)
	if username == "" || v.Role == "anonymous" {
		return nil, ekiterrors.NewBizErrorWithStatus(401, 401, "请先登录")
	}
	return repo.ListAccessTokens(ctx, s.db, username, limit)
}

// Revoke 撤销自己的密钥（幂等：已撤销行按成功返回）。
func (s *Svc) Revoke(ctx context.Context, v identity.Viewer, id uint64) error {
	username := strings.TrimSpace(v.Identity)
	if username == "" || v.Role == "anonymous" {
		return ekiterrors.NewBizErrorWithStatus(401, 401, "请先登录")
	}
	row, err := repo.GetAccessToken(ctx, s.db, id, username)
	if err != nil {
		if errors.Is(err, repo.ErrAccessTokenNotFound) {
			return ekiterrors.NewBizErrorWithStatus(404, 404, "访问密钥不存在")
		}
		return err
	}
	if row.RevokedAt != nil {
		return nil
	}
	ok, err := repo.RevokeAccessToken(ctx, s.db, id, username, time.Now())
	if err != nil {
		return err
	}
	if !ok {
		return ekiterrors.NewBizErrorWithStatus(404, 404, "访问密钥不存在")
	}
	return nil
}

// Resolve 鉴权解析：明文 → 持有人 + 当前角色。
//
// 返回 ok=false 覆盖：格式不符/不存在/已撤销/已过期/持有人不存在/停用/代次失配。
// DB 故障按失败处理（fail-closed：外部凭据面不接受「查不到就当有效」）。
func (s *Svc) Resolve(ctx context.Context, plain string) (username, role string, ok bool) {
	if s == nil || s.user == nil || !strings.HasPrefix(plain, TokenPrefix) {
		return "", "", false
	}
	// 鉴权热路径不无限等库：2s 与 ResolveRole 的账号对账同口径（超时=无效，fail-closed）。
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	sum := sha256.Sum256([]byte(plain))
	row, err := repo.GetAccessTokenByHash(ctx, s.db, hex.EncodeToString(sum[:]))
	if err != nil {
		return "", "", false
	}
	now := time.Now()
	if row.RevokedAt != nil || !row.ExpiresAt.After(now) {
		return "", "", false
	}
	role = s.user.ResolveRole(row.Username, "")
	if role == "" || role == "anonymous" || role == "disabled" {
		return "", "", false
	}
	if s.user.IsTokenRevoked(row.Username, role, row.TokenEpoch) {
		return "", "", false
	}
	// 节流回写最近使用时间；失败不影响鉴权结果。
	_ = repo.TouchAccessTokenLastUsed(ctx, s.db, row.ID, now)
	return row.Username, role, true
}
