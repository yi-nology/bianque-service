package repo

// OIDC 登录流转态的 DB 载体（批次五百八十二，实现 gopkg/oidc 的 StateStore 契约，
// 上游 seam 见 gopkg#29 / gopkg v0.3.0）。
//
// # 为什么在 repo 而不是 auth
//
// `internal/auth` 是**零内部依赖**模块（policy auth.requires 只列 ext:）——DB 访问
// 归 repo，接口（goidc.StateStore）归上游，装配归 run.go。三层各就各位。
//
// # 语义要点（上游契约）
//
//   - **Take 必须原子单次消费**：同一 state 无论并发还是重复调用，只能有一次拿到
//     ok=true。实现用 `DELETE ... RETURNING`（PG 与 SQLite 3.35+ 都支持）——删行
//     本身即认领，两个并发 Take 里只有一个能删到行。
//   - **存储故障与「state 不存在」必须可区分**：前者返回 error（上游包成
//     ErrStateStore，宿主据此判基础设施故障而非登录失败），后者返回 (零值,false,nil)。
//   - ExpiresAt 过期视同不存在（不返回过期 Flow：过期态拿去做 code 交换没有意义）。

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	goidc "github.com/yi-nology/gopkg/oidc"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// OidcFlowStore OIDC 流转态存储（并发安全；无本地缓存——多副本正确性优先）。
type OidcFlowStore struct {
	db *gorm.DB
}

// NewOidcFlowStore 构造（db 由装配面注入）。
func NewOidcFlowStore(db *gorm.DB) *OidcFlowStore { return &OidcFlowStore{db: db} }

var _ goidc.StateStore = (*OidcFlowStore)(nil)

// Save 落一条流转态，并按 ttl 定过期时刻。
//
// 顺带做一次**惰性清理**（删过期行）：OIDC 登录是低频操作，摊在这里比单起 GC 循环
// 便宜；清理失败不影响本次保存（只留垃圾行，Take/过期判定本就不认它们）。
//
// 写路径套 busyRetry（AGENTS 纪律）：SQLite 下清理与插入是两条写语句，他连接持写锁
// 时首条即 SQLITE_BUSY。
func (s *OidcFlowStore) Save(ctx context.Context, state string, f goidc.Flow, ttl time.Duration) error {
	now := time.Now()
	created := f.CreatedAt
	if created.IsZero() {
		created = now
	}
	row := model.OidcFlow{
		State:     state,
		Nonce:     f.Nonce,
		Verifier:  f.Verifier,
		Anchor:    f.Anchor,
		CreatedAt: created,
		ExpiresAt: now.Add(ttl),
	}
	return busyRetry(ctx, s.db, func(tx *gorm.DB) error {
		// 惰性清理：过期行留在表里只增不减会拖慢 Take 的索引扫描（表本来很小，
		// 但登录风暴下过期行会堆积）。
		if err := tx.WithContext(ctx).Where("expires_at < ?", now).Delete(&model.OidcFlow{}).Error; err != nil {
			return err
		}
		return tx.WithContext(ctx).Create(&row).Error
	})
}

// Take 原子取走并删除一条流转态（单次消费）。
//
// 返回 (Flow{}, false, nil) = state 不存在/已过期/已被消费；返回 error = 存储故障
// （上游据此包 ErrStateStore）。两者**不可混同**：把 DB 故障报成 ErrFlowInvalid 会让
// 运维去查 IdP 配置，而真正坏的是数据库。
func (s *OidcFlowStore) Take(ctx context.Context, state string) (goidc.Flow, bool, error) {
	var row model.OidcFlow
	res := s.db.WithContext(ctx).
		Clauses(clause.Returning{}).
		Where("state = ? AND expires_at > ?", state, time.Now()).
		Delete(&row)
	if res.Error != nil {
		return goidc.Flow{}, false, res.Error
	}
	if res.RowsAffected == 0 {
		return goidc.Flow{}, false, nil
	}
	if row.State == "" {
		// RETURNING 未回填（方言不支持）——绝不能把空 Flow 当命中返回：那会让
		// nonce/verifier 全空的「命中」流到 code 交换，症状是「登录莫名 PKCE 失败」。
		return goidc.Flow{}, false, errors.New("oidc flow: DELETE RETURNING 未回填删除行（方言不支持？）")
	}
	return goidc.Flow{
		Nonce:     row.Nonce,
		Verifier:  row.Verifier,
		Anchor:    row.Anchor,
		CreatedAt: row.CreatedAt,
	}, true, nil
}
