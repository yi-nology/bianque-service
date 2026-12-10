// Package effectgate 未知态副作用的周期裁决（goagent-runtime `adjudicate` 的宿主
// 适配，批695）。
//
// # 它补的是哪一段
//
// 持久副作用闸（批694）把「结果未知」变成**硬阻塞**：同一 Key 在被裁决之前不得
// 再执行。但闸只负责挡住，不负责给结论——「远端到底生效没有」只有宿主查得到。
// 没有这一层，一次崩溃留下的未知 Key 会被永久阻塞（fail-closed 的代价是永不
// 恢复）。本包把 runtime 的 `adjudicate` 机制接上：周期枚举静置窗外的未知态 Key
// → 注入的裁决器给结论 → kernel `sideeffect.Runner.Reconcile` 落库。
//
// # 为什么裁决器只认「重试安全」的动作
//
// 裁决器的结论必须来自**下游事实**，而 bianque 的工具面没有统一的「查远端做没做」
// 通道（每条工具的下游各不相同）。能机械裁决的只有一类：`RetrySafetySafe` 的动作
// （只读/幂等工具）——它们本来就可以重试（下游按幂等键去重），所以「未知 ⇒ 按未
// 生效放行重试」是**安全**的结论。变更类（Unknown/Unsafe）一律返回「不认识」：
// 不认识就不猜，留给人工或将来按工具域实现的专用裁决器。
//
// # 周期调度
//
// 本包不起 goroutine：`ReconcileOnce` 是单轮，ticker 由宿主 bootstrap 管理
// （runtime 的同一纪律）。多副本并发安全：kernel 的 ResolveUncertain 是「先到者
// 为准」，后到者拿到 ErrNotUncertain 按 skipped 计（不是故障）。
package effectgate

import (
	ekiterrors "github.com/oekit/pkg/errors"
	"time"

	"context"

	"github.com/yi-nology/goagent-kernel/sideeffect"
	"github.com/yi-nology/goagent-runtime/adjudicate"

	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// DefaultGrace 未知态静置窗：给施加方留出「失败 → 标未知 → 释放」的窗口，
// 避免对账与在途动作抢判（与 runtime 缺省同值，显式写出固定口径）。
const DefaultGrace = 5 * time.Minute

// DefaultInterval 宿主 ticker 缺省周期（单轮本身很轻：一次索引扫描 + 至多 batch 条）。
const DefaultInterval = time.Minute

// Source 把 repo 的未知态枚举面适配成 adjudicate.Source。
type Source struct {
	Store *repo.EffectStore
}

// ListUncertain 枚举静置窗外的未知态 Key。
func (s *Source) ListUncertain(ctx context.Context, olderThan time.Time, limit int) ([]adjudicate.Item, error) {
	if s == nil || s.Store == nil {
		return nil, ekiterrors.New("effectgate: 未装配 EffectStore")
	}
	rows, err := s.Store.ListUncertainEffects(ctx, olderThan, limit)
	if err != nil {
		return nil, err
	}
	out := make([]adjudicate.Item, 0, len(rows))
	for _, r := range rows {
		out = append(out, adjudicate.Item{
			Action: sideeffect.Action{
				Key:         sideeffect.Key(r.Key),
				Resource:    r.Resource,
				Payload:     r.Payload,
				RetrySafety: sideeffect.RetrySafety(r.RetrySafety),
				Tenant:      r.Tenant,
			},
			Reason:   r.Reason,
			MarkedAt: r.MarkedAt,
		})
	}
	return out, nil
}

// SafeActionResolver 只裁决声明了重试安全的动作（见包注释）。
//
// 返回 (Resolution, true, nil) ⇒ 落裁决「未生效」：清除未知标记，该 Key 重新可执行
// （对 Safe 动作不需要 ForceRetryable——它本来就不阻塞重试）。
// 返回 (_, false, nil) ⇒ 不认识：跳过留痕，绝不猜。
type SafeActionResolver struct{}

// Resolve 实现 adjudicate.Resolver。
func (SafeActionResolver) Resolve(_ context.Context, item adjudicate.Item) (sideeffect.Resolution, bool, error) {
	if item.Action.RetrySafety != sideeffect.RetrySafetySafe {
		return sideeffect.Resolution{}, false, nil
	}
	return sideeffect.Resolution{
		Applied: false,
		Reason:  "只读/幂等动作：未知结果按未生效放行重试（下游按幂等键去重，不会重复施加）",
	}, true, nil
}

// Gate 装配好的未知态裁决面。
type Gate struct {
	loop *adjudicate.Loop
}

// New 装配裁决面。observer 可为 nil（纯库、零日志）；opts 透传 adjudicate 选项
// （测试可传 WithGrace(0) 关静置窗）。
func New(store *repo.EffectStore, observer adjudicate.Observer, opts ...adjudicate.LoopOption) (*Gate, error) {
	if store == nil {
		return nil, ekiterrors.New("effectgate: 缺 EffectStore")
	}
	base := []adjudicate.LoopOption{
		adjudicate.WithObserver(observer),
		adjudicate.WithGrace(DefaultGrace),
	}
	base = append(base, opts...)
	// 裁决落库用的 Runner TTL：Reconcile 路径不抢 Lease，TTL 不参与判定；给一个正
	// 值满足 NewRunner 的校验（零值会被判非法）。
	loop, err := adjudicate.NewLoop(
		&Source{Store: store},
		adjudicate.NewRouter(SafeActionResolver{}),
		sideeffect.NewRunner(store, time.Minute),
		base...,
	)
	if err != nil {
		return nil, err
	}
	return &Gate{loop: loop}, nil
}

// ReconcileOnce 执行一轮裁决（无副作用：不打印、不起协程）。
func (g *Gate) ReconcileOnce(ctx context.Context) (adjudicate.Stats, error) {
	if g == nil || g.loop == nil {
		return adjudicate.Stats{}, ekiterrors.New("effectgate: 未装配")
	}
	return g.loop.ReconcileOnce(ctx)
}
