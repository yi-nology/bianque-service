package repo

// EffectStore 工具调用副作用闸的存储面（kernel `sideeffect.Store` 契约，批694）。
//
// # 它补的是哪一段
//
// loop 路径的工具管线一直用**内存** effect store（runtime storage.NewMem）：
// 单次运行内成立，但进程死在「施加成功、记账之前」时，存储侧不留任何痕迹——
// 下一个执行者读到「没做过、资源空闲」，重新授予执行权 ⇒ 同一动作再施加一遍。
// 账本（bq_invocation，批691）保住了**调用身份**跨进程存活；本存储补的是
// 那半边的**至多一次**：执行意图（intent_*）与资源栅栏（fence/holder）落库，
// 判据由内核 `sideeffect.Store` 给，本文件只按判据走。
//
// # 为什么宿主自实现，而不是用 runtime 的两份参考实现
//
// 与 InvocationStore 同一条纪律（见 invocation_store.go 头注）：本仓的库句柄是
// `*gorm.DB`、建表走 AutoMigrate 单源；runtime 的 PG 参考实现要求 `*pgxpool.Pool`
// （会劈出第二套连接池），SQLite 参考实现要求自带全套 gak_* 表。契约本身由内核
// 提供，并用 `sidetest` 契约套件把「宿主实现是否合规」变成可跑判据
// （见 effect_store_test.go）——自实现不是绕开契约，是换一种方言承载同一份契约。
//
// # 判定口径与 runtime 参考实现逐条对位
//
// Acquire 的判定顺序（契约里最要紧的一行）：**已完成 > 结果未知 > 对账占用 >
// 执行中 > 资源被占 > 授予**；三个写入口（授予/推进/裁决）都在同一事务里完成
// 「校验 + 写入」；锁序恒为**资源行 → 动作行**（PG 用 `FOR UPDATE`，SQLite 靠
// 写锁 + busyRetry 整事务重试）。任一项顺序改动的代价都是重复施加。
//
// # 时钟
//
// 到期判定默认读**存储时钟**（SQLite `strftime('%s','now')`、PG
// `clock_timestamp()`）——多副本时钟偏差是实数（本仓见过 10 分钟级），
// 用进程时钟会让「租约到期」在不同副本上得出不同结论。测试经 `UseClock`
// 注入假时钟（sidetest 的硬要求：过期判定必须读这个时钟）。

import (
	"context"
	"fmt"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/yi-nology/goagent-kernel/sideeffect"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// EffectStore 副作用闸存储（并发安全；无本地缓存——多副本正确性优先）。
type EffectStore struct {
	db    *gorm.DB
	isPG  bool
	clock func() time.Time // nil = 读存储时钟
}

// NewEffectStore 构造。表由 repo.Migrate 的 AutoMigrate 统一建
// （migrateAll 已登记 model.EffectAction/EffectResource）。
func NewEffectStore(db *gorm.DB) *EffectStore {
	var isPG bool
	if db != nil { // nil-db 由 if 拦；dialector 绑局部变量——提升选择器链不进判定式
		if dl := db.Dialector; dl != nil && dl.Name() == "postgres" {
			isPG = true
		}
	}
	return &EffectStore{db: db, isPG: isPG}
}

// UseClock 注入时钟（sidetest 契约要求：过期判定必须读注入的时钟）。
func (s *EffectStore) UseClock(now func() time.Time) { s.clock = now }

var (
	_ sideeffect.Store             = (*EffectStore)(nil)
	_ sideeffect.OwnedResolveStore = (*EffectStore)(nil)
)

// now 判定时刻：注入时钟优先，否则存储时钟（SQLite 秒级 / PG 微秒级）。
//
// 取时刻的调用点都在**拿到写锁之后**（与参考实现同口径）：等锁时长不得计入
// 租约寿命。
func (s *EffectStore) now(ctx context.Context, tx *gorm.DB) (time.Time, error) {
	if s.clock != nil {
		return s.clock().UTC(), nil
	}
	expr := "CAST(strftime('%s','now') AS INTEGER) * 1000"
	if s.isPG {
		expr = "CAST(EXTRACT(EPOCH FROM clock_timestamp()) * 1000 AS BIGINT)"
	}
	var ms int64
	if err := tx.WithContext(ctx).Raw("SELECT " + expr).Scan(&ms).Error; err != nil {
		return time.Time{}, ekiterrors.Wrap(err, "repo: 读存储时钟失败")
	}
	return time.UnixMilli(ms).UTC(), nil
}

// runTx 单事务执行（SQLite 写锁竞态经 busyRetry 整事务重试——重试会重新读取，
// 不会带着旧判定重放写入）。
func (s *EffectStore) runTx(ctx context.Context, fn func(tx *gorm.DB) error) error {
	return busyRetry(ctx, s.db, fn)
}

// ---- 行级读写（与 runtime 参考实现逐条对位）----

// ensureEffectAction 保证动作行存在：首次见到这个 Key 的调用顺手登记动作身份
// （身份不等授予——即便这次 Acquire 被拒，身份也以先到者为准）。
func (s *EffectStore) ensureEffectAction(ctx context.Context, tx *gorm.DB, act sideeffect.Action) error {
	resource := act.Resource
	safety := int64(act.RetrySafety)
	hash := sideeffect.HashPayload(act.Payload)
	row := model.EffectAction{
		Tenant:        act.Tenant,
		Key:           string(act.Key),
		IDResource:    &resource,
		IDSafety:      &safety,
		IDPayloadHash: &hash,
		IDPayload:     append([]byte(nil), act.Payload...),
	}
	if err := tx.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error; err != nil {
		return ekiterrors.Wrap(err, "repo: 登记动作行失败")
	}
	return nil
}

// ensureEffectResource 保证资源行存在（「没人占」就是空行）。
func (s *EffectStore) ensureEffectResource(ctx context.Context, tx *gorm.DB, tenant, resource string) error {
	row := model.EffectResource{Tenant: tenant, Resource: resource}
	if err := tx.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error; err != nil {
		return ekiterrors.Wrap(err, "repo: 登记资源行失败")
	}
	return nil
}

// ensureEffectIdentity 动作身份校验：未登记 → 补登记（老数据行兼容）；已登记 →
// 与本次 act 比对，不一致即 ErrActionConflict（同 Key 不同内容不是重试）。
func (s *EffectStore) ensureEffectIdentity(ctx context.Context, tx *gorm.DB, a *model.EffectAction, act sideeffect.Action) error {
	if a.IDResource == nil || a.IDSafety == nil || a.IDPayloadHash == nil {
		resource := act.Resource
		safety := int64(act.RetrySafety)
		hash := sideeffect.HashPayload(act.Payload)
		if err := tx.WithContext(ctx).Model(&model.EffectAction{}).
			Where("tenant = ? AND key = ? AND id_resource IS NULL", act.Tenant, string(act.Key)).
			Updates(map[string]any{
				"id_resource":     resource,
				"id_safety":       safety,
				"id_payload_hash": hash,
				"id_payload":      act.Payload,
			}).Error; err != nil {
			return ekiterrors.Wrap(err, "repo: 登记动作身份失败")
		}
		a.IDResource, a.IDSafety, a.IDPayloadHash = &resource, &safety, &hash
		a.IDPayload = append([]byte(nil), act.Payload...)
		return nil
	}
	if *a.IDResource != act.Resource || *a.IDSafety != int64(act.RetrySafety) ||
		*a.IDPayloadHash != sideeffect.HashPayload(act.Payload) {
		return fmt.Errorf("%w: 同 Key 的动作身份与首次登记不一致（这不是重试，是另一个动作）: key=%s 登记=%s/%d 本次=%s/%d",
			sideeffect.ErrActionConflict, string(act.Key), *a.IDResource, *a.IDSafety, act.Resource, act.RetrySafety)
	}
	return nil
}

// lockEffectAction 锁住并读取 Key 级状态行（调用前必须 ensureEffectAction）。
// 读后立刻校验半写意图行与动作身份——所有入口共用这一处，身份判定天然先于
// 任何状态判定。
func (s *EffectStore) lockEffectAction(ctx context.Context, tx *gorm.DB, act sideeffect.Action) (*model.EffectAction, error) {
	q := tx.WithContext(ctx)
	if s.isPG {
		q = q.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	var a model.EffectAction
	res := q.Where("tenant = ? AND key = ?", act.Tenant, string(act.Key)).Limit(1).Find(&a)
	if res.Error != nil {
		return nil, ekiterrors.Wrap(res.Error, "repo: 读动作行失败")
	}
	if res.RowsAffected == 0 {
		// ensure 之后必存在：走到这里说明存储被外部改动（或事务语义被换掉）。
		return nil, ekiterrors.Newf("repo: 动作行缺失（ensure 后不可达）: key=%s", string(act.Key))
	}
	if n := effectIntentFilled(&a); n != 0 && n != 4 {
		return nil, fmt.Errorf("%w: 执行意图四列未同存同缺（半写行，filled=%d）",
			sideeffect.ErrActionConflict, n)
	}
	if err := s.ensureEffectIdentity(ctx, tx, &a, act); err != nil {
		return nil, err
	}
	return &a, nil
}

// lockEffectResource 锁住并读取资源级状态行（调用前必须 ensureEffectResource）。
func (s *EffectStore) lockEffectResource(ctx context.Context, tx *gorm.DB, tenant, resource string) (*model.EffectResource, error) {
	q := tx.WithContext(ctx)
	if s.isPG {
		q = q.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	var r model.EffectResource
	res := q.Where("tenant = ? AND resource = ?", tenant, resource).Limit(1).Find(&r)
	if res.Error != nil {
		return nil, ekiterrors.Wrap(res.Error, "repo: 读资源行失败")
	}
	if res.RowsAffected == 0 {
		return nil, ekiterrors.Newf("repo: 资源行缺失（ensure 后不可达）: resource=%s", resource)
	}
	return &r, nil
}

// writeEffectAction 写回 Key 级状态（调用方持写锁）。
func (s *EffectStore) writeEffectAction(ctx context.Context, tx *gorm.DB, a *model.EffectAction) error {
	var result any
	if a.HasResult {
		result = a.Result
		// HasResult 而空（nil 或 []）→ 显式存 []（不落 NULL；SA4023：原 result != nil
		// 恒真死条件——切片入 any 后接口永非 nil，判空只能看 len）。
		if len(a.Result) == 0 {
			result = []byte{}
		}
	}
	if err := tx.WithContext(ctx).Model(&model.EffectAction{}).
		Where("tenant = ? AND key = ?", a.Tenant, a.Key).
		Updates(map[string]any{
			"done":            a.Done,
			"has_result":      a.HasResult,
			"result":          result,
			"uncertain":       a.Uncertain,
			"reason":          a.Reason,
			"intent_resource": a.IntentResource,
			"intent_fence":    a.IntentFence,
			"intent_holder":   a.IntentHolder,
			"intent_expires":  a.IntentExpires,
			"recon_holder":    a.ReconHolder,
			"recon_expires":   a.ReconExpires,
		}).Error; err != nil {
		return ekiterrors.Wrap(err, "repo: 写动作行失败")
	}
	return nil
}

// writeEffectResource 写回资源级状态（调用方持写锁）。
func (s *EffectStore) writeEffectResource(ctx context.Context, tx *gorm.DB, r *model.EffectResource) error {
	if err := tx.WithContext(ctx).Model(&model.EffectResource{}).
		Where("tenant = ? AND resource = ?", r.Tenant, r.Resource).
		Updates(map[string]any{
			"fence":  r.Fence,
			"holder": r.Holder,
			"until":  r.Until,
		}).Error; err != nil {
		return ekiterrors.Wrap(err, "repo: 写资源行失败")
	}
	return nil
}

// ---- 行投影助手 ----

func effectIntentFilled(a *model.EffectAction) int {
	n := 0
	if a.IntentResource != nil {
		n++
	}
	if a.IntentFence != nil {
		n++
	}
	if a.IntentHolder != nil {
		n++
	}
	if a.IntentExpires != nil {
		n++
	}
	return n
}

func effectHasIntent(a *model.EffectAction) bool { return effectIntentFilled(a) == 4 }

func effectHasRecon(a *model.EffectAction) bool { return a.ReconExpires != nil }

func effectClearIntent(a *model.EffectAction) {
	a.IntentResource, a.IntentFence, a.IntentHolder, a.IntentExpires = nil, nil, nil, nil
}

func effectClearRecon(a *model.EffectAction) { a.ReconHolder, a.ReconExpires = nil, nil }

func effectIntentExpiresAt(a *model.EffectAction) time.Time {
	return time.UnixMilli(*a.IntentExpires).UTC()
}

func effectReconExpiresAt(a *model.EffectAction) time.Time {
	return time.UnixMilli(*a.ReconExpires).UTC()
}

func effectResultValue(a *model.EffectAction) sideeffect.Result {
	var res sideeffect.Result
	if a.HasResult {
		res.Payload = append([]byte(nil), a.Result...)
	}
	return res
}

// effectHeld 资源是否被占着且租约未过期（空 holder = 空闲）。
//
// ⚠ 到期时刻缺失 = **不限期**（不是「已过期」）：当成过期会让两个执行者
// 同时认领同一资源。
func effectHeld(r *model.EffectResource, now time.Time) bool {
	return r.Holder != nil && r.Until != nil && time.UnixMilli(*r.Until).UTC().After(now)
}

// ---- 凭据三项联查 ----

// effectLeaseResourceErr 第一项：租约的资源必须与动作的资源一致。
func effectLeaseResourceErr(act sideeffect.Action, lease sideeffect.Lease) error {
	if lease.Resource != act.Resource {
		return fmt.Errorf("%w: 租约与动作的资源不一致（act=%s lease=%s）",
			sideeffect.ErrResourceMismatch, act.Resource, lease.Resource)
	}
	return nil
}

// effectHoldOwnerErr 资源闸是否仍由这份凭据持有。
//
// 顺序：资源一致 → 令牌仍是最新代（否则 ErrFenceStale）→ 持有者身份匹配
// （否则 ErrNotHolder）。只比令牌会让「偷到令牌的组件」冒充持有者。
func effectHoldOwnerErr(act sideeffect.Action, lease sideeffect.Lease, r *model.EffectResource) error {
	if err := effectLeaseResourceErr(act, lease); err != nil {
		return err
	}
	if lease.Fence == 0 || r.Holder == nil || r.Fence != int64(lease.Fence) {
		return fmt.Errorf("%w: 本次持有已失效（令牌不是最新代或资源已释放）: key=%s",
			sideeffect.ErrFenceStale, string(act.Key))
	}
	if *r.Holder != lease.Holder {
		return fmt.Errorf("%w: 持有者身份不匹配（令牌不是本次授予铸造的那份）: key=%s",
			sideeffect.ErrNotHolder, string(act.Key))
	}
	return nil
}

// effectIntentOwnerErr 本次尝试是否仍归这份凭据所有。
func effectIntentOwnerErr(act sideeffect.Action, lease sideeffect.Lease, a *model.EffectAction) error {
	if err := effectLeaseResourceErr(act, lease); err != nil {
		return err
	}
	if !effectHasIntent(a) {
		return fmt.Errorf("%w: 本次尝试已无未裁决的执行意图: key=%s",
			sideeffect.ErrFenceStale, string(act.Key))
	}
	if *a.IntentFence != int64(lease.Fence) {
		return fmt.Errorf("%w: 本次尝试已不属于该令牌: key=%s",
			sideeffect.ErrFenceStale, string(act.Key))
	}
	if a.IntentHolder == nil || *a.IntentHolder != lease.Holder {
		return fmt.Errorf("%w: 持有者身份不匹配（意图不是本次授予铸造的那份）: key=%s",
			sideeffect.ErrNotHolder, string(act.Key))
	}
	return nil
}

// effectLockPair 一次事务的成对读取：资源行在前、动作行在后（锁序恒定）。
func (s *EffectStore) effectLockPair(ctx context.Context, tx *gorm.DB, act sideeffect.Action) (*model.EffectResource, *model.EffectAction, error) {
	if err := s.ensureEffectResource(ctx, tx, act.Tenant, act.Resource); err != nil {
		return nil, nil, err
	}
	if err := s.ensureEffectAction(ctx, tx, act); err != nil {
		return nil, nil, err
	}
	r, err := s.lockEffectResource(ctx, tx, act.Tenant, act.Resource)
	if err != nil {
		return nil, nil, err
	}
	a, err := s.lockEffectAction(ctx, tx, act)
	if err != nil {
		return nil, nil, err
	}
	return r, a, nil
}

// ---- sideeffect.Store 实现 ----

// Acquire 一次原子判定（判定顺序：已完成 > 结果未知 > 对账占用 > 执行中 >
// 资源被占 > 授予）。
func (s *EffectStore) Acquire(ctx context.Context, act sideeffect.Action, ttl time.Duration) (sideeffect.Outcome, sideeffect.Lease, sideeffect.Result, error) {
	var (
		outcome sideeffect.Outcome
		lease   sideeffect.Lease
		result  sideeffect.Result
	)
	err := s.runTx(ctx, func(tx *gorm.DB) error {
		r, a, err := s.effectLockPair(ctx, tx, act)
		if err != nil {
			return err
		}
		now, err := s.now(ctx, tx)
		if err != nil {
			return err
		}
		outcome, lease, result, err = s.effectAcquireBody(ctx, tx, act, ttl, now, r, a)
		return err
	})
	if err != nil {
		return sideeffect.OutcomeContended, sideeffect.Lease{}, sideeffect.Result{}, err
	}
	return outcome, lease, result, nil
}

// effectAcquireBody 授予判定主体（事务内、两行已锁）。
func (s *EffectStore) effectAcquireBody(
	ctx context.Context,
	tx *gorm.DB,
	act sideeffect.Action,
	ttl time.Duration,
	now time.Time,
	r *model.EffectResource,
	a *model.EffectAction,
) (sideeffect.Outcome, sideeffect.Lease, sideeffect.Result, error) {
	// 1. 已完成 → 重放既有结果（不再需要令牌）。
	if a.Done {
		return sideeffect.OutcomeReplayed, sideeffect.Lease{}, effectResultValue(a), nil
	}
	// 2. 结果未知 → 硬阻塞（先对账，不是等一等）。
	if a.Uncertain {
		return sideeffect.OutcomeUncertain, sideeffect.Lease{}, sideeffect.Result{}, nil
	}
	// 2b. 对账占用未过期 ⇒ 对账中（仍属未知态一族）；过期占用在此清掉（可重入）。
	if effectHasRecon(a) {
		if now.Before(effectReconExpiresAt(a)) {
			return sideeffect.OutcomeUncertain, sideeffect.Lease{}, sideeffect.Result{}, nil
		}
		effectClearRecon(a)
		if err := s.writeEffectAction(ctx, tx, a); err != nil {
			return sideeffect.OutcomeContended, sideeffect.Lease{}, sideeffect.Result{}, err
		}
	}
	// 3. 执行中：这次尝试还没裁决 ⇒ 不得重新授予执行权。
	if effectHasIntent(a) {
		if now.Before(effectIntentExpiresAt(a)) {
			return sideeffect.OutcomeContended, sideeffect.Lease{}, sideeffect.Result{}, nil
		}
		// 意图与资源持有是同一次尝试的两个投影，同刻到期：作废意图时，若资源闸
		// 仍是这次尝试的那份，一并作废（没人接管时令牌没变）。
		irResource := ""
		if a.IntentResource != nil {
			irResource = *a.IntentResource
		}
		var irHolder string
		if a.IntentHolder != nil {
			irHolder = *a.IntentHolder
		}
		var irFence int64
		if a.IntentFence != nil {
			irFence = *a.IntentFence
		}
		effectClearIntent(a)
		if irResource == act.Resource && r.Holder != nil && *r.Holder == irHolder && r.Fence == irFence {
			r.Holder = nil
			if err := s.writeEffectResource(ctx, tx, r); err != nil {
				return sideeffect.OutcomeContended, sideeffect.Lease{}, sideeffect.Result{}, err
			}
		}
		if act.RetrySafety != sideeffect.RetrySafetySafe {
			a.Uncertain = true
			a.Reason = "上一次尝试的租约已过期，结果未知"
			// 标记时刻 = 转入未知态的那一刻（adjudicate 静置窗判据）。
			ms := now.UnixMilli()
			a.UncertainAt = &ms
			if err := s.writeEffectAction(ctx, tx, a); err != nil {
				return sideeffect.OutcomeContended, sideeffect.Lease{}, sideeffect.Result{}, err
			}
			return sideeffect.OutcomeUncertain, sideeffect.Lease{}, sideeffect.Result{}, nil
		}
	}
	// 4. 资源被他人持有且租约未过期 → 可重试的拒绝。
	if effectHeld(r, now) {
		return sideeffect.OutcomeContended, sideeffect.Lease{}, sideeffect.Result{}, nil
	}
	// 5. 授予：令牌单调递增 + 铸造持有者身份 + 登记执行意图，同一事务。
	r.Fence++
	holder := sideeffect.MintHolder()
	until := now.Add(ttl).UnixMilli()
	r.Holder = &holder
	r.Until = &until
	if err := s.writeEffectResource(ctx, tx, r); err != nil {
		return sideeffect.OutcomeContended, sideeffect.Lease{}, sideeffect.Result{}, err
	}
	fence := r.Fence
	a.IntentResource = &act.Resource
	a.IntentFence = &fence
	a.IntentHolder = &holder
	a.IntentExpires = &until
	if err := s.writeEffectAction(ctx, tx, a); err != nil {
		return sideeffect.OutcomeContended, sideeffect.Lease{}, sideeffect.Result{}, err
	}
	return sideeffect.OutcomeApplied,
		sideeffect.Lease{Resource: act.Resource, Fence: sideeffect.Fence(r.Fence), Holder: holder, TTL: ttl},
		sideeffect.Result{}, nil
}

// Complete 标记该 Key 的动作已完成并记录结果（先到者为准；幂等）。
func (s *EffectStore) Complete(ctx context.Context, act sideeffect.Action, lease sideeffect.Lease, res sideeffect.Result) (sideeffect.Result, error) {
	var out sideeffect.Result
	err := s.runTx(ctx, func(tx *gorm.DB) error {
		r, a, err := s.effectLockPair(ctx, tx, act)
		if err != nil {
			return err
		}
		if a.Done {
			// 幂等：先到者的结果不被后到者覆盖（此检查先于凭据校验——已完成
			// 的事实不因出示者过期而不可见）。
			out = effectResultValue(a)
			return nil
		}
		if err := effectHoldOwnerErr(act, lease, r); err != nil {
			return err
		}
		if err := effectIntentOwnerErr(act, lease, a); err != nil {
			return err
		}
		payload := append([]byte(nil), res.Payload...)
		a.Done = true
		a.Result = payload
		a.HasResult = true
		effectClearIntent(a)
		if err := s.writeEffectAction(ctx, tx, a); err != nil {
			return err
		}
		// 动作已完成 ⇒ 资源闸释放（否则后来者会被「资源正忙」挡住）。
		r.Holder = nil
		if err := s.writeEffectResource(ctx, tx, r); err != nil {
			return err
		}
		out = res
		return nil
	})
	if err != nil {
		return sideeffect.Result{}, err
	}
	return out, nil
}

// Release 释放资源持有，**不动**该 Key 的执行意图（意图未裁决前不得再执行；
// 两条出口 Abandon/Release 不可互相替代）。
func (s *EffectStore) Release(ctx context.Context, act sideeffect.Action, lease sideeffect.Lease) error {
	return s.runTx(ctx, func(tx *gorm.DB) error {
		r, _, err := s.effectLockPair(ctx, tx, act)
		if err != nil {
			return err
		}
		if err := effectHoldOwnerErr(act, lease, r); err != nil {
			return err
		}
		r.Holder = nil
		return s.writeEffectResource(ctx, tx, r)
	})
}

// Abandon 显式放弃本次尝试：撤销执行意图，并释放（仍是自己的）资源持有。
func (s *EffectStore) Abandon(ctx context.Context, act sideeffect.Action, lease sideeffect.Lease, _ string) error {
	return s.runTx(ctx, func(tx *gorm.DB) error {
		r, a, err := s.effectLockPair(ctx, tx, act)
		if err != nil {
			return err
		}
		if err := effectIntentOwnerErr(act, lease, a); err != nil {
			return err
		}
		effectClearIntent(a)
		if err := s.writeEffectAction(ctx, tx, a); err != nil {
			return err
		}
		// 资源闸只在仍是自己的时才放——易主了就不碰（那是新持有者的闸）。
		if effectHoldOwnerErr(act, lease, r) == nil {
			r.Holder = nil
			if err := s.writeEffectResource(ctx, tx, r); err != nil {
				return err
			}
		}
		return nil
	})
}

// Renew 续期并确认持有资格：闸已易主、尝试已失效**或租约已过期**则拒绝续期
// （假续期是重复施加的入口）。过期即资格终止：旧持有者不得复活它。
func (s *EffectStore) Renew(ctx context.Context, act sideeffect.Action, lease sideeffect.Lease, ttl time.Duration) (sideeffect.Lease, error) {
	var out sideeffect.Lease
	err := s.runTx(ctx, func(tx *gorm.DB) error {
		r, a, err := s.effectLockPair(ctx, tx, act)
		if err != nil {
			return err
		}
		if err := effectHoldOwnerErr(act, lease, r); err != nil {
			return err
		}
		if err := effectIntentOwnerErr(act, lease, a); err != nil {
			return err
		}
		now, err := s.now(ctx, tx)
		if err != nil {
			return err
		}
		if r.Until == nil || !time.UnixMilli(*r.Until).UTC().After(now) {
			return fmt.Errorf("%w: 租约已过期且无人接管——到期即资格终止（要继续做请重新 Acquire）: key=%s",
				sideeffect.ErrFenceStale, string(act.Key))
		}
		until := now.Add(ttl).UnixMilli()
		r.Until = &until
		if err := s.writeEffectResource(ctx, tx, r); err != nil {
			return err
		}
		a.IntentExpires = &until
		if err := s.writeEffectAction(ctx, tx, a); err != nil {
			return err
		}
		out = sideeffect.Lease{Resource: lease.Resource, Fence: lease.Fence, Holder: lease.Holder, TTL: ttl}
		return nil
	})
	if err != nil {
		return sideeffect.Lease{}, err
	}
	return out, nil
}

// MarkUncertain 把该 Key 标记为「结果未知」（按键，与资源租约无关）。
//
// 标记与撤销意图在**同一事务**里：任何一步失败都发生在状态被改之前，整体回滚
// ⇒ 意图原样留在存储里，后续 Acquire 被意图挡住。标记成功后意图一并撤销，但
// 闸不自动释放（调用方还要显式 Release 只放资源）。
func (s *EffectStore) MarkUncertain(ctx context.Context, act sideeffect.Action, lease sideeffect.Lease, reason string) error {
	return s.runTx(ctx, func(tx *gorm.DB) error {
		r, a, err := s.effectLockPair(ctx, tx, act)
		if err != nil {
			return err
		}
		if err := effectHoldOwnerErr(act, lease, r); err != nil {
			return err
		}
		if err := effectIntentOwnerErr(act, lease, a); err != nil {
			return err
		}
		now, err := s.now(ctx, tx)
		if err != nil {
			return err
		}
		a.Uncertain = true
		ms := now.UnixMilli()
		a.UncertainAt = &ms
		a.Reason = reason
		effectClearIntent(a)
		return s.writeEffectAction(ctx, tx, a)
	})
}

// ResolveUncertain 裁决「结果未知」的 Key（先到者为准；不校验对账凭据）。
func (s *EffectStore) ResolveUncertain(ctx context.Context, act sideeffect.Action, res sideeffect.Resolution) (sideeffect.Outcome, sideeffect.Result, error) {
	var (
		outcome sideeffect.Outcome
		result  sideeffect.Result
	)
	err := s.runTx(ctx, func(tx *gorm.DB) error {
		var err error
		outcome, result, err = s.effectResolveBody(ctx, tx, act, res, "")
		return err
	})
	if err != nil {
		return sideeffect.OutcomeContended, sideeffect.Result{}, err
	}
	return outcome, result, nil
}

// ResolveUncertainOwned 带对账占用凭据的裁决：holder 不是当前有效认领的持有者
// → ErrReconcileLost，不改任何状态。
func (s *EffectStore) ResolveUncertainOwned(ctx context.Context, act sideeffect.Action, res sideeffect.Resolution, holder string) (sideeffect.Outcome, sideeffect.Result, error) {
	if holder == "" {
		return sideeffect.OutcomeContended, sideeffect.Result{}, fmt.Errorf(
			"%w: 空凭据不是任何一次对账认领: key=%s", sideeffect.ErrReconcileLost, string(act.Key))
	}
	var (
		outcome sideeffect.Outcome
		result  sideeffect.Result
	)
	err := s.runTx(ctx, func(tx *gorm.DB) error {
		var err error
		outcome, result, err = s.effectResolveBody(ctx, tx, act, res, holder)
		return err
	})
	if err != nil {
		return sideeffect.OutcomeContended, sideeffect.Result{}, err
	}
	return outcome, result, nil
}

// effectResolveBody 裁决主体（事务内、行已锁）。
func (s *EffectStore) effectResolveBody(
	ctx context.Context,
	tx *gorm.DB,
	act sideeffect.Action,
	res sideeffect.Resolution,
	requiredHolder string,
) (sideeffect.Outcome, sideeffect.Result, error) {
	if err := s.ensureEffectAction(ctx, tx, act); err != nil {
		return sideeffect.OutcomeContended, sideeffect.Result{}, err
	}
	a, err := s.lockEffectAction(ctx, tx, act)
	if err != nil {
		return sideeffect.OutcomeContended, sideeffect.Result{}, err
	}
	if a.Done {
		// 读既有事实不问资格：已完成的重放无害，先于凭据校验。
		return sideeffect.OutcomeReplayed, effectResultValue(a), nil
	}
	if requiredHolder != "" {
		now, err := s.now(ctx, tx)
		if err != nil {
			return sideeffect.OutcomeContended, sideeffect.Result{}, err
		}
		if !effectHasRecon(a) || a.ReconHolder == nil ||
			!now.Before(effectReconExpiresAt(a)) || *a.ReconHolder != requiredHolder {
			return sideeffect.OutcomeContended, sideeffect.Result{}, fmt.Errorf(
				"%w: 出示的对账认领不是当前有效的一份（已过期或已被接管）: key=%s",
				sideeffect.ErrReconcileLost, string(act.Key))
		}
	}
	if !a.Uncertain {
		return sideeffect.OutcomeContended, sideeffect.Result{}, sideeffect.ErrNotUncertain
	}
	// 裁决即结论：执行意图与对账占用一并撤销。
	effectClearIntent(a)
	effectClearRecon(a)
	if res.Applied {
		payload := append([]byte(nil), res.Result.Payload...)
		a.Done = true
		a.Uncertain = false
		a.UncertainAt = nil
		a.Result = payload
		a.HasResult = true
		if err := s.writeEffectAction(ctx, tx, a); err != nil {
			return sideeffect.OutcomeContended, sideeffect.Result{}, err
		}
		return sideeffect.OutcomeReplayed, res.Result, nil
	}
	if act.RetrySafety == sideeffect.RetrySafetyUnsafe && !res.ForceRetryable {
		// 「不可重试」的动作，一句来自对账的「未生效」不足以重新开门：未知标记
		// 原样保留（Key 仍被硬阻塞），放行必须显式签字。
		if err := s.writeEffectAction(ctx, tx, a); err != nil {
			return sideeffect.OutcomeContended, sideeffect.Result{}, err
		}
		return sideeffect.OutcomeUncertain, sideeffect.Result{}, sideeffect.ErrUnsafeNotRetryable
	}
	a.Uncertain = false
	a.UncertainAt = nil
	if err := s.writeEffectAction(ctx, tx, a); err != nil {
		return sideeffect.OutcomeContended, sideeffect.Result{}, err
	}
	return sideeffect.OutcomeApplied, sideeffect.Result{}, nil
}

// BeginReconcile 认领对账权：同一 Key 同一时刻至多一个对账者；占用过期可重新
// 认领（对账者死亡不永久占住这个 Key）。
func (s *EffectStore) BeginReconcile(ctx context.Context, act sideeffect.Action, ttl time.Duration) (sideeffect.Reconcile, error) {
	if ttl <= 0 {
		return sideeffect.Reconcile{}, fmt.Errorf(
			"%w: 对账认领时长必须为正（零/负 TTL 造出出生即过期的认领）: key=%s",
			sideeffect.ErrInvalidTTL, string(act.Key))
	}
	var out sideeffect.Reconcile
	err := s.runTx(ctx, func(tx *gorm.DB) error {
		if err := s.ensureEffectAction(ctx, tx, act); err != nil {
			return err
		}
		a, err := s.lockEffectAction(ctx, tx, act)
		if err != nil {
			return err
		}
		now, err := s.now(ctx, tx)
		if err != nil {
			return err
		}
		if a.Done || !a.Uncertain {
			return sideeffect.ErrNotUncertain
		}
		if effectHasRecon(a) && now.Before(effectReconExpiresAt(a)) {
			return sideeffect.ErrReconcileTaken
		}
		holder := sideeffect.MintHolder()
		expires := now.Add(ttl)
		expiresMS := expires.UnixMilli()
		a.ReconHolder = &holder
		a.ReconExpires = &expiresMS
		if err := s.writeEffectAction(ctx, tx, a); err != nil {
			return err
		}
		out = sideeffect.Reconcile{Holder: holder, ExpiresAt: expires}
		return nil
	})
	if err != nil {
		return sideeffect.Reconcile{}, err
	}
	return out, nil
}

// UncertainEffect 一条未知态副作用（`adjudicate.Source` 的宿主枚举面元素，批695）。
//
// 中性结构：repo 不依赖 goagent-runtime（架构政策），由上层 effectgate 适配成
// adjudicate.Item。Payload 是**动作身份的一部分**——对账裁决要用同一个 payload
// 重建 Action 才能过身份校验（见 model.EffectAction.IDPayload 的注释）。
type UncertainEffect struct {
	Tenant      string
	Key         string
	Resource    string
	Payload     []byte
	RetrySafety int64
	Reason      string
	MarkedAt    time.Time
}

// ListUncertainEffects 枚举静置窗外的未知态 Key（olderThan 之前标记的，最多 limit 条，
// 按标记时刻升序——先未知的先裁决）。
//
// 只列 identity 完整的行（Resource 缺失的行是存储侧损坏：重建不出合法 Action，
// 交给人工，不在这里猜）。
func (s *EffectStore) ListUncertainEffects(ctx context.Context, olderThan time.Time, limit int) ([]UncertainEffect, error) {
	limit = clampLimitDefault(limit, 50)
	var rows []model.EffectAction
	if err := s.db.WithContext(ctx).
		Where("uncertain = ? AND uncertain_at IS NOT NULL AND uncertain_at < ?",
			true, olderThan.UnixMilli()).
		Order("uncertain_at ASC").
		Limit(limit).
		Find(&rows).Error; err != nil {
		return nil, ekiterrors.Wrap(err, "repo: 枚举未知态动作失败")
	}
	out := make([]UncertainEffect, 0, len(rows))
	for i := range rows {
		r := &rows[i]
		if r.IDResource == nil || *r.IDResource == "" || r.IDSafety == nil || r.UncertainAt == nil {
			continue
		}
		out = append(out, UncertainEffect{
			Tenant:      r.Tenant,
			Key:         r.Key,
			Resource:    *r.IDResource,
			Payload:     append([]byte(nil), r.IDPayload...),
			RetrySafety: *r.IDSafety,
			Reason:      r.Reason,
			MarkedAt:    time.UnixMilli(*r.UncertainAt).UTC(),
		})
	}
	return out, nil
}
