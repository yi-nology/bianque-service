package repo

// QuotaStore 跨副本并发配额的**存储侧账本**（批次五百八十八，收编 kernel
// `scheduling.QuotaStore` 契约，内核 issue #189）。
//
// # 它补的是哪一段
//
// 本仓 spawn 并发容量此前是**进程内**计数器（`runner/spawn_capacity.go`）：单副本
// 时成立，多副本时真实并发上限 = 副本数 × limit——配额看起来生效了，实际超卖 N 倍。
// `spawn_capacity.go` 的头注把这条明写成「跨副本是另一层问题，不在本批范围」；
// 本轮把那一层补上。
//
// # 契约（kernel 口径，逐条对齐）
//
//   - `Reserve` 整单预占：余额不足**整单拒绝**（`ErrQuotaExhausted`），不做部分占用；
//     未登记的资源上限按 0 处理（fail-closed：没有预算 = 拒绝，不是不限）。
//   - `Release` **凭令牌**归还：只认 Reserve 铸造的 token 查到的那条存储记录，
//     不认调用方带来的 resource/amount——伪造字段与迟到的重复释放都绕不过去
//     （与 taskboard/commitgate「凭令牌不凭内容」同一条纪律）。
//   - **租约到期**：持有进程崩溃后额度必须能回来，否则全局配额会永久漏账。
//     本实现走**惰性 sweep**（每次 Reserve 顺带回收一小批）+ 公开 `SweepExpired`
//     供调用方按自己节奏扫；不另起 GC 循环。
//   - **悬挂预占回收**（kernel issue #267）：到期不是可回收判据——`Reclaim` 还要求
//     关联任务租约经判定面确认失效（未关联任务时只按 TTL），且判定面调用在存储
//     事务之外（AGENTS「持锁不调回调」）。`SweepExpired` 逐行走 `Reclaim` 判据。
//
// # 为什么读写都套 busyRetry
//
// Release 是「事务内先读后写」（读租约行 → 删行 → 减账本）：SQLite 下他连接持写锁时
// 读→写升级立即 SQLITE_BUSY，busy_timeout 管不着这类冲突（AGENTS 纪律）。Reserve 的
// sweep 同样是先读后写。两处都套。

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/oekit/gormx"
	ekiterrors "github.com/oekit/pkg/errors"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/oekit/authx/uidgen"
	"github.com/yi-nology/goagent-kernel/scheduling"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// quotaSweepBatch 单次惰性回收的过期租约条数上限（够用即止，不把一次 Reserve 拖长）。
const quotaSweepBatch = 32

// QuotaStore 存储侧配额账本（并发安全；无本地缓存——多副本正确性优先）。
type QuotaStore struct {
	db     *gorm.DB
	ttl    time.Duration // 租约有效期（持有方崩溃后由 sweep 回收）
	now    func() time.Time
	oracle scheduling.TaskLeaseOracle // 可选：关联任务的租约存活判定面（Reclaim 判据）
}

// QuotaStoreOption 装配期选项。
type QuotaStoreOption func(*QuotaStore)

// WithQuotaLeaseTTL 租约有效期（<=0 走缺省 10 分钟）。
//
// 取值口径：spawn 子任务是一次完整 LLM 会话，长会话可达十几分钟——TTL 必须**长于**
// 最长的正常持有，否则正常在跑的槽位会被 sweep 回收、配额虚增。10 分钟是保守下限，
// 超过 10 分钟的会话会短暂多计一个槽位（偏保守：宁可少放，不可超卖）。
func WithQuotaLeaseTTL(d time.Duration) QuotaStoreOption {
	return func(s *QuotaStore) {
		if d > 0 {
			s.ttl = d
		}
	}
}

// WithQuotaClock 注入时钟（测试用；nil=time.Now）。
func WithQuotaClock(fn func() time.Time) QuotaStoreOption {
	return func(s *QuotaStore) {
		if fn != nil {
			s.now = fn
		}
	}
}

// WithQuotaLeaseOracle 注入任务租约存活判定面（kernel `TaskLeaseOracle`）。
//
// 只有 `ReserveLease` 带 TaskID 时才会被调用；未注入而租约带 TaskID 的预占
// `Reclaim` 一律 fail-closed（`ErrNoLeaseOracle`）——「判不动」≠「可以回收」。
//
// 本仓 spawn 槽位目前**不关联任务**（TaskID 留空，只按 TTL 回收）：spawn 期间
// 没有独立的跨副本任务租约可判，硬造一个只会把「进程崩了」误判成「任务活着」。
// 该接缝留给将来出现「任务级配额」时接（内核 issue #267 的完整形态）。
func WithQuotaLeaseOracle(o scheduling.TaskLeaseOracle) QuotaStoreOption {
	return func(s *QuotaStore) {
		if o != nil {
			s.oracle = o
		}
	}
}

// NewQuotaStore 构造。
func NewQuotaStore(db *gorm.DB, opts ...QuotaStoreOption) *QuotaStore {
	s := &QuotaStore{db: db, ttl: 10 * time.Minute, now: time.Now}
	for _, o := range opts {
		o(s)
	}
	return s
}

var _ scheduling.QuotaStore = (*QuotaStore)(nil)

// EnsureLimit 登记/更新某资源的上限（装配期调用；缺行即建，改上限即更新）。
//
// 上限**只由配置面写**（Reserve/Release 不动 limit）：运行期悄悄调大上限等于绕过
// 已经做出的占用决策。
func (s *QuotaStore) EnsureLimit(ctx context.Context, resource string, limit int64) error {
	if resource == "" {
		return fmt.Errorf("%w: 配额资源键不能为空", scheduling.ErrInvalidConfig)
	}
	if limit < 0 {
		return fmt.Errorf("%w: 配额上限不能为负（实得 %d）", scheduling.ErrInvalidConfig, limit)
	}
	return gormx.InTransactionContext(ctx, s.db, func(tx *gorm.DB) error {
		// 用 Find + RowsAffected 而不是 Take：Take 的「未找到」会走 gorm 的错误日志，
		// 而这里「没有行」是正常分支（首次登记），不是异常。
		var rows []model.QuotaLedger
		if err := tx.Where("resource = ?", resource).Limit(1).Find(&rows).Error; err != nil {
			return err
		}
		if len(rows) > 0 {
			return tx.Model(&model.QuotaLedger{}).Where("resource = ?", resource).
				UpdateColumn("cap", limit).Error
		}
		return tx.Create(&model.QuotaLedger{Resource: resource, Limit: limit}).Error
	})
}

// Reserve 预占 n 个额度并返回存储铸造的租约（整单成功或整单失败）。
//
// 等价 `ReserveLease` 的「无归属」形态（kernel 契约），TTL 取本店缺省：
// 既有调用点（spawn 容量）行为逐字不变。
func (s *QuotaStore) Reserve(ctx context.Context, resource string, n int64) (scheduling.QuotaLease, error) {
	return s.ReserveLease(ctx, scheduling.QuotaRequest{Resource: resource, Amount: n, TTL: s.ttl})
}

// ReserveLease 带归属与有效期的预占（kernel issue #267 的推荐入口）。
//
// TTL=0 ⇒ `Until` 零值 = 不限期（永不被 sweep 回收）；TTL<0 ⇒ ErrInvalidConfig。
func (s *QuotaStore) ReserveLease(ctx context.Context, req scheduling.QuotaRequest) (scheduling.QuotaLease, error) {
	if req.Resource == "" || req.Amount <= 0 {
		return scheduling.QuotaLease{}, fmt.Errorf(
			"%w: 预占需资源键非空且数量为正（resource=%q n=%d）", scheduling.ErrInvalidConfig, req.Resource, req.Amount)
	}
	if req.TTL < 0 {
		return scheduling.QuotaLease{}, fmt.Errorf(
			"%w: 租约有效期不能为负（实得 %s）", scheduling.ErrInvalidConfig, req.TTL)
	}
	token := uidgen.RandomHex(16)
	now := s.now()
	var until time.Time
	if req.TTL > 0 {
		until = now.Add(req.TTL)
	}
	// 惰性回收放在事务**之外**：SQLite 共享缓存下「事务内先读后写」会撞库级死锁
	// （database table is locked: deadlocked），而 sweep 只是顺手做的好事，
	// 独立事务失败不影响本次预占。
	_, _ = s.SweepExpired(ctx)
	err := busyRetry(ctx, s.db, func(tx *gorm.DB) error {
		// 条件更新即整单裁决：`used + n <= cap` 不成立就是零行（无部分占用）。
		res := tx.WithContext(ctx).Model(&model.QuotaLedger{}).
			Where("resource = ? AND used + ? <= cap", req.Resource, req.Amount).
			UpdateColumn("used", gorm.Expr("used + ?", req.Amount))
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return fmt.Errorf("%w: 资源 %s 余额不足（申请 %d）", scheduling.ErrQuotaExhausted, req.Resource, req.Amount)
		}
		return tx.WithContext(ctx).Create(&model.QuotaLease{
			Token: token, Resource: req.Resource, Amount: req.Amount,
			ExpiresAt: until, TaskID: req.TaskID, Owner: req.Owner,
		}).Error
	})
	if err != nil {
		return scheduling.QuotaLease{}, err
	}
	return scheduling.QuotaLease{
		Resource: req.Resource, Amount: req.Amount, Token: token,
		TaskID: req.TaskID, Owner: req.Owner, Until: until,
	}, nil
}

// Release 凭租约归还（全额）。
//
// 未知令牌 / 重复释放 ⇒ `ErrOverRelease`（账不平是 bug，不钳位吞掉）。
func (s *QuotaStore) Release(ctx context.Context, lease scheduling.QuotaLease) error {
	if lease.Token == "" {
		return fmt.Errorf("%w: 释放需令牌", scheduling.ErrOverRelease)
	}
	return busyRetry(ctx, s.db, func(tx *gorm.DB) error {
		// 删行即认领（DELETE ... RETURNING）：一条语句同时完成「读快照 + 独占」，
		// 事务里没有先读后写的升级窗口（SQLite 下那会撞库级死锁）。
		var row model.QuotaLease
		res := tx.WithContext(ctx).Clauses(clause.Returning{}).
			Where("token = ?", lease.Token).Delete(&row)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return fmt.Errorf("%w: 令牌 %s 不存在（重复释放或伪造）", scheduling.ErrOverRelease, lease.Token)
		}
		if row.Token == "" {
			return fmt.Errorf("%w: DELETE RETURNING 未回填删除行（方言不支持？）", scheduling.ErrOverRelease)
		}
		// 账本按**存储侧快照**减（row.Amount），不认调用方带来的 amount。
		// CASE 钳位：历史脏账（used 已被别处改小）不让它变负——负余额会被读成「有余额」。
		return tx.WithContext(ctx).Model(&model.QuotaLedger{}).
			Where("resource = ?", row.Resource).
			UpdateColumn("used", gorm.Expr("CASE WHEN used >= ? THEN used - ? ELSE 0 END", row.Amount, row.Amount)).
			Error
	})
}

// Usage 某资源的当前账目（诊断面；未登记返回 Limit=0）。
func (s *QuotaStore) Usage(ctx context.Context, resource string) (scheduling.QuotaUsage, error) {
	var rows []model.QuotaLedger
	if err := s.db.WithContext(ctx).Where("resource = ?", resource).Limit(1).Find(&rows).Error; err != nil {
		return scheduling.QuotaUsage{}, err
	}
	if len(rows) == 0 {
		return scheduling.QuotaUsage{Resource: resource}, nil
	}
	return scheduling.QuotaUsage{Resource: rows[0].Resource, Limit: rows[0].Limit, Used: rows[0].Used}, nil
}

// Reclaim 回收悬挂预占（kernel issue #267）：三条判据全过才回收。
//
//  1. **已到期**（`ExpiresAt` 零值 = 不限期，永不回收）——到期只说明「可能失联」；
//  2. **关联任务租约已失效**：`TaskID` 非空时必须经 `TaskLeaseOracle` 确认
//     （判定面调用在存储事务**外**，AGENTS「持锁不调回调」纪律）；未注入判定面
//     ⇒ fail-closed（`ErrNoLeaseOracle`），判定面报错 ⇒ 不回收并把错误上抛；
//  3. **判定期间无人归还/回收**：最终以 `DELETE ... RETURNING` 认领为准，
//     0 行 ⇒ `ErrOverRelease`。
//
// 成功回收后迟到的 Release 必被 `ErrOverRelease` 拒收且不改账（凭令牌纪律）。
func (s *QuotaStore) Reclaim(ctx context.Context, lease scheduling.QuotaLease) error {
	if lease.Token == "" {
		return fmt.Errorf("%w: 回收需租约令牌", scheduling.ErrInvalidConfig)
	}
	// ① 读存储快照（不做任何回调调用）。
	var rows []model.QuotaLease
	if err := s.db.WithContext(ctx).Where("token = ?", lease.Token).Limit(1).Find(&rows).Error; err != nil {
		return err
	}
	if len(rows) == 0 {
		return fmt.Errorf("%w: 令牌 %s 不存在（已归还或已回收）", scheduling.ErrOverRelease, lease.Token)
	}
	stored := rows[0]
	now := s.now()
	if stored.ExpiresAt.IsZero() || now.Before(stored.ExpiresAt) {
		return fmt.Errorf("%w: 令牌 %s 尚未到期", scheduling.ErrLeaseNotExpired, lease.Token)
	}
	// ② 任务租约判定（必须在存储读写之间之外，见头注）。
	if stored.TaskID != "" {
		if s.oracle == nil {
			return fmt.Errorf("%w: 预占关联任务 %s 但未注入判定面",
				scheduling.ErrNoLeaseOracle, stored.TaskID)
		}
		alive, err := s.oracle.TaskLeaseAlive(ctx, stored.TaskID)
		if err != nil {
			// 判不动 ≠ 可以回收：错误上抛，本轮不回收。
			return ekiterrors.Wrap(err, "任务租约存活判定失败（不回收）")
		}
		if alive {
			return fmt.Errorf("%w: 任务 %s 租约仍有效", scheduling.ErrLeaseStillHeld, stored.TaskID)
		}
	}
	// ③ 条件删除 + 减账：DELETE RETURNING 一次完成「读快照 + 独占认领」。
	return busyRetry(ctx, s.db, func(tx *gorm.DB) error {
		var row model.QuotaLease
		res := tx.WithContext(ctx).Clauses(clause.Returning{}).
			Where("token = ?", stored.Token).Delete(&row)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return fmt.Errorf("%w: 租约在判定期间已被归还或回收", scheduling.ErrOverRelease)
		}
		// 账本按存储侧快照减（不认调用方带来的 amount）；RETURNING 不可用时回落快照值。
		amount := stored.Amount
		if row.Token != "" {
			amount = row.Amount
		}
		return tx.WithContext(ctx).Model(&model.QuotaLedger{}).
			Where("resource = ?", stored.Resource).
			UpdateColumn("used", gorm.Expr("CASE WHEN used >= ? THEN used - ? ELSE 0 END", amount, amount)).
			Error
	})
}

// SweepExpired 扫描到期预占并逐条按 Reclaim 判据回收，返回实际回收条数。
//
// 三种跳过**不计数**（不是扫描失败）：租约仍有效（`ErrLeaseStillHeld`）、
// 未到期（`ErrLeaseNotExpired`）、已被归还/回收（`ErrOverRelease`）。
// 其它错误（判定面故障等）向上传播并返回已回收条数——调用方需要知道这轮没扫干净。
//
// 「不限期」租约（`ExpiresAt` 零值）显式排除：零值在 SQLite 文本比较里会小于 now，
// 不排除就会被误回收。
func (s *QuotaStore) SweepExpired(ctx context.Context) (int, error) {
	now := s.now()
	var expired []model.QuotaLease
	if err := s.db.WithContext(ctx).
		Where("expires_at <> ? AND expires_at < ?", time.Time{}, now).
		Limit(quotaSweepBatch).Find(&expired).Error; err != nil {
		return 0, err
	}
	reclaimed := 0
	for _, l := range expired {
		err := s.Reclaim(ctx, scheduling.QuotaLease{Token: l.Token})
		switch {
		case err == nil:
			reclaimed++
		case errors.Is(err, scheduling.ErrLeaseStillHeld),
			errors.Is(err, scheduling.ErrLeaseNotExpired),
			errors.Is(err, scheduling.ErrOverRelease):
			// 不满足回收条件或已被别的路径处理：不是扫描失败。
		default:
			return reclaimed, err
		}
	}
	return reclaimed, nil
}
