package repo

// InvocationStore 工具调用账本的存储侧实现（kernel `invocation.Store` 契约，批691）。
//
// # 为什么宿主自实现，而不是直接用 runtime 的两份参考实现
//
// runtime（origin/main）已带 PG/SQLite 两份参考实现，但它们的落点与本仓的
// 存储纪律冲突：
//
//  1. **双方言单一来源**：本仓 `repo.Open` 的建表纪律是「不手写两份 DDL，
//     双方言同一来源」（见 open.go 的 Migrate 注释）。参考实现各带一份方言
//     DDL，接入即分叉。
//  2. **库句柄形态**：PG 侧参考实现要求 `*pgxpool.Pool`，本仓的句柄是
//     `*gorm.DB`（gorm 的 pgx 驱动只暴露 `*sql.DB`）——为一个账本再开第二套
//     连接池，等于把连接预算劈成两半（open.go 头注的「副本数 × max_open ≤
//     PG max_connections 80%」账就不平了）。
//
// 契约本身由内核提供，并用 `invocationtest` 契约套件把「宿主实现是否合规」
// 变成可跑判据（见 invocation_store_test.go）——自实现不是绕开契约，是换一种
// 方言承载同一份契约。
//
// # 硬要求（kernel invocation.Store 头注逐条落地）
//
//   - **Plan 原子**：`INSERT ... ON CONFLICT DO NOTHING` 一条语句完成首次登记；
//     冲突即回读比对身份（同身份幂等，异身份 ErrIdentityConflict）。
//   - **Advance 原子**：一条带条件的 UPDATE（`WHERE state IN (前驱集)`）承担
//     「比较与写入」；前驱集由内核 `invocation.Predecessors` 给出（不反推转移表
//     ——反推就是第二份真相）。
//   - **序号存储侧铸造**：Seq 是自增列（SQLite AUTOINCREMENT / PG IDENTITY）。
//   - **失败形态变红**：身份冲突/非法转移/未知状态一律显式报错，不静默放行。
//
// # 为什么 Plan/Advance 都套 busyRetry
//
// 两者都是「事务内先读后写」（Plan 冲突回读；Advance 条件更新后回读）——SQLite
// 下他连接持写锁时读→写升级立即 SQLITE_BUSY，busy_timeout 管不着这类冲突
// （与 repo_effect / quota_store 同一纪律）。

import (
	"context"
	"errors"
	"fmt"

	ekiterrors "github.com/oekit/pkg/errors"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/yi-nology/goagent-kernel/invocation"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// InvocationStore 工具调用账本（并发安全；无本地缓存——多副本正确性优先）。
type InvocationStore struct {
	db *gorm.DB
}

// NewInvocationStore 构造。表由 repo.Migrate 的 AutoMigrate 统一建（migrateAll
// 已登记 model.Invocation）；本构造函数不建表（与 quota_store 同款纪律：建表
// 面只在 Migrate 一处）。
func NewInvocationStore(db *gorm.DB) *InvocationStore {
	return &InvocationStore{db: db}
}

var _ invocation.Store = (*InvocationStore)(nil)

// Plan 落一条待执行调用（身份一经落账不可变）。
func (s *InvocationStore) Plan(ctx context.Context, e invocation.Entry) error {
	if e.SessionID == "" || e.CallID == "" {
		return errors.New("repo: 账目身份不完整（会话与调用 ID 不得为空）")
	}
	if !invocation.Known(e.State) {
		return ekiterrors.Newf("repo: 账目状态不在内核词表内: %q", e.State)
	}
	return busyRetry(ctx, s.db, func(tx *gorm.DB) error {
		row := model.Invocation{
			SessionID:     e.SessionID,
			BaseSessionID: model.InvocationBaseSession(e.SessionID),
			CallID:        e.CallID,
			Tool:          e.Tool,
			ArgsDigest:    e.ArgsDigest,
			Args:          e.Args,
			State:         string(e.State),
			Result:        e.Result,
			Reason:        e.Reason,
		}
		// 一条语句完成「首次登记」：冲突不做事，交给下面的回读判身份。
		res := tx.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&row)
		if res.Error != nil {
			return ekiterrors.Wrap(res.Error, "repo: 账目落库失败")
		}
		if res.RowsAffected > 0 {
			return nil
		}
		cur, err := getInvocation(ctx, tx, e.SessionID, e.CallID)
		if err != nil {
			return err
		}
		if cur.Tool != e.Tool || cur.ArgsDigest != e.ArgsDigest {
			return fmt.Errorf("%w: 同一调用的身份与首次登记不一致（那是另一个动作）: session=%s call=%s",
				invocation.ErrIdentityConflict, e.SessionID, e.CallID)
		}
		return nil // 幂等：同身份重放不报错
	})
}

// Get 取一条账目；不存在 ⇒ invocation.ErrNotFound。
func (s *InvocationStore) Get(ctx context.Context, sessionID, callID string) (invocation.Entry, error) {
	return getInvocation(ctx, s.db, sessionID, callID)
}

// List 列出会话的全部账目（按 Seq 升序）。
func (s *InvocationStore) List(ctx context.Context, sessionID string) ([]invocation.Entry, error) {
	var rows []model.Invocation
	if err := s.db.WithContext(ctx).
		Where("session_id = ?", sessionID).
		Order("seq ASC").
		Find(&rows).Error; err != nil {
		return nil, ekiterrors.Wrap(err, "repo: 列账目失败")
	}
	out := make([]invocation.Entry, 0, len(rows))
	for i := range rows {
		out = append(out, entryOf(&rows[i]))
	}
	return out, nil
}

// Advance 把账目推进到目标状态（存储侧原子校验「当前状态允许该转移」）。
func (s *InvocationStore) Advance(ctx context.Context, sessionID, callID string, to invocation.State, u invocation.Update) (invocation.Entry, error) {
	if !invocation.Known(to) {
		return invocation.Entry{}, fmt.Errorf("%w: 目标状态不在内核词表内: %q",
			invocation.ErrIllegalTransition, to)
	}
	preds := invocation.Predecessors(to)
	var out invocation.Entry
	err := busyRetry(ctx, s.db, func(tx *gorm.DB) error {
		// ⚠ 前驱集为空（没有任何状态能转到目标态，且目标态本身在词表内）
		// ⇒ **不得**执行这条 UPDATE：条件会退化成「只按键匹配」，把非法
		// 转移放行（参考实现同一守卫）。
		if len(preds) > 0 {
			froms := make([]string, 0, len(preds))
			for _, p := range preds {
				froms = append(froms, string(p))
			}
			res := tx.WithContext(ctx).Model(&model.Invocation{}).
				Where("session_id = ? AND call_id = ? AND state IN ?", sessionID, callID, froms).
				Updates(map[string]any{
					"state":  string(to),
					"result": u.Result,
					"reason": u.Reason,
				})
			if res.Error != nil {
				return ekiterrors.Wrap(res.Error, "repo: 账目推进失败")
			}
			if res.RowsAffected > 0 {
				cur, err := getInvocation(ctx, tx, sessionID, callID)
				if err != nil {
					return err
				}
				out = cur
				return nil
			}
		}
		// 没有行被更新：两种可能——已是目标态（幂等）或非法转移。回读判。
		cur, err := getInvocation(ctx, tx, sessionID, callID)
		if err != nil {
			return err
		}
		if cur.State == to {
			out = cur // 幂等：推进到当前状态
			return nil
		}
		return fmt.Errorf("%w: 当前状态 %q 不允许转移到 %q: session=%s call=%s",
			invocation.ErrIllegalTransition, cur.State, to, sessionID, callID)
	})
	if err != nil {
		return invocation.Entry{}, err
	}
	return out, nil
}

// getInvocation 读一条账目（tx 可为 db 或事务句柄）。
//
// 用 Find+Limit(1) 而不是 First：First 把「不存在」打成 ErrRecordNotFound 的
// GORM 日志行（每次恢复面探测未完成账目都会刷一条），而「不存在」是账本的
// **正常形态**（内核判据 ErrNotFound），不是异常。
func getInvocation(ctx context.Context, q *gorm.DB, sessionID, callID string) (invocation.Entry, error) {
	var row model.Invocation
	res := q.WithContext(ctx).
		Where("session_id = ? AND call_id = ?", sessionID, callID).
		Limit(1).
		Find(&row)
	if res.Error != nil {
		return invocation.Entry{}, ekiterrors.Wrap(res.Error, "repo: 读账目失败")
	}
	if res.RowsAffected == 0 {
		return invocation.Entry{}, fmt.Errorf("%w: session=%s call=%s",
			invocation.ErrNotFound, sessionID, callID)
	}
	return entryOf(&row), nil
}

// entryOf 行 → 内核账目（状态字符串原样透传：读不懂的状态由内核判红，存储侧
// 不替它猜）。
func entryOf(row *model.Invocation) invocation.Entry {
	return invocation.Entry{
		SessionID:  row.SessionID,
		CallID:     row.CallID,
		Tool:       row.Tool,
		ArgsDigest: row.ArgsDigest,
		Args:       row.Args,
		State:      invocation.State(row.State),
		Result:     row.Result,
		Reason:     row.Reason,
		Seq:        row.Seq,
	}
}
