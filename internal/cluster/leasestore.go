// Package cluster Phase③ 集群底座（PHASE3_PLAN WP-C1）：
// 选主租约存储（PG 实现）+ 会话认领（worker 拉起语义——leader 轮询待处理会话）。
package cluster

import (
	"context"
	"database/sql"
	"time"

	agentkitworker "git.enjoye.top/enjoydream/agentkit/worker"
)

// PGLeaseStore worker.LeaseStore 的 PG 实现：bq_lease 表 + 原子 upsert。
// 多副本对同一 key 竞争时由数据库行级约束保证唯一 winner。
// 走 database/sql（pgx stdlib）直执行——绕开 gorm 预编译缓存的参数计数问题。
type PGLeaseStore struct {
	db *sql.DB
}

func NewPGLeaseStore(db *sql.DB) *PGLeaseStore { return &PGLeaseStore{db: db} }

// TryAcquire 原子获取或续约：空闲/已过期/本人持有 → true。
func (s *PGLeaseStore) TryAcquire(ctx context.Context, key, holder string, ttl time.Duration) (bool, error) {
	exp := time.Now().Add(ttl)
	res, err := s.db.ExecContext(ctx, `
INSERT INTO bq_lease (key, holder, expires_at) VALUES ($1, $2, $3)
ON CONFLICT (key) DO UPDATE SET holder = EXCLUDED.holder, expires_at = EXCLUDED.expires_at
WHERE bq_lease.expires_at < now() OR bq_lease.holder = EXCLUDED.holder`,
		key, holder, exp)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// Release 仅持有者本人可释放（优雅停机让位，加速故障转移）。
func (s *PGLeaseStore) Release(ctx context.Context, key, holder string) error {
	_, err := s.db.ExecContext(ctx,
		`DELETE FROM bq_lease WHERE key = $1 AND holder = $2`, key, holder)
	return err
}

// Migrate 建租约表。
func (s *PGLeaseStore) Migrate(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS bq_lease (
  key        VARCHAR(64) PRIMARY KEY,
  holder     VARCHAR(128) NOT NULL,
  expires_at TIMESTAMPTZ  NOT NULL
)`)
	return err
}

// 编译期断言：满足 agentkit worker 选主接口。
var _ agentkitworker.LeaseStore = (*PGLeaseStore)(nil)
