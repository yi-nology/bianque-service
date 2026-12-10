// spawn 容量闸（批次五百五十，对标 dsh 的 maxActiveSubagents=8 + 准入不排队）。
//
// 为什么要有这道闸（缺口定位，读码实证）：扁鹊的 spawn 面此前**只有单次调用的扇出上限**
// （dispatch_explore 一次最多 3 路，见 exploreMaxAspects），**没有任何跨调用的并发容量上限**：
//
//	· dispatch_explore 每次调用起 3 个 goroutine 并行跑（dispatch_explore.go 的 wg.Add/goroutine）；
//	· dispatch_agent 单派 1 路；
//	· 两个入口都**没有任何全局计数**——全仓 grep 不到 semaphore / limit / 容量闸。
//
// ⇒ 多会话并发时，总子任务数 = Σ(每会话 3 路) ⇒ **无界**。
// 而每个子任务是**完整的 LLM 会话**（r.Run 全链：模型调用 + 工具面 + 事件面）——
// 无界并发直接放大成无界的模型并发与配额消耗，且失败形态是「整体变慢/超时」而非
// 「明确拒绝」：用户看到的是任务卡住，不知道是容量已满。
//
// dsh 的做法（packages/subagent/subagent/README.md:49,53,57）：maxDepth=1 /
// maxActive=8 / **准入不排队**——满即拒，立即回「容量已满」，不排队等待。
// 本仓的深度面已有（dispatch_explore/dispatch_agent 都是深度 1 层，无孙辈原语，
// 见 dispatch_agent.go 的 HasSpawnTool 拒绝），**缺的是并发容量面**。
//
// 形态纪律（承批次五百四十七/五百四十九）：
//   - 判定面（纯函数，只吃入参、只吐结论）在本文件；
//   - 执行面（真闸门）在同文件，与判定面共用同一入口；
//   - 生产代码与门禁测试走**同一入口**，不复制判定逻辑。
//
// 两条设计取舍（写明理由）：
//
//	① **进程内计数而非跨副本计数**：本仓 spawn 子任务跑在**同一个 Runner 实例**内
//	   （dispatch_explore/dispatch_agent 都经 r.runSpawned → r.Run），而 Runner 是
//	   组合根装配的**单例**（run.go:73 / 1444 每次 buildRunner 造一个但全局复用）⇒
//	   进程内计数器即可覆盖单副本的真实并发面。
//	   **跨副本那一层已补（批次五百八十八）**：装配了 kernel `scheduling.QuotaStore`
//	   账本时（conf generalist.spawn_quota_global），`acquire` 在本地闸之后再做一次
//	   全局预占——多副本合计不超过上限（此前是 N × limit）。未装配 = 纯进程内语义，
//	   零行为变化。账本故障走 **fail-open**（本地闸仍生效）+ 指标/日志留痕：拒绝一切
//	   spawn 会把一次 DB 抖动放大成「所有专家派工全挂」。
//	② **默认开启且有缺省上限**：缺省值取 dsh 同款 8。缺省开启的理由=「无界并发」是
//	   缺陷面而非特性；缺省值可由配置覆盖（0=不限，兼容旧行为）。
package runner

import (
	"context"
	"fmt"
	ekiterrors "github.com/oekit/pkg/errors"
	"sync/atomic"
	"time"

	"github.com/yi-nology/goagent-kernel/scheduling"

	"git.enjoye.top/enjoydream/bianque/internal/metrics"
)

// spawnCapacityDefault 缺省全局并发上限（与 dsh maxActive=8 同款）。
const spawnCapacityDefault = 8

// spawnCapacityState 容量闸的活状态（注入 Runner；nil=不限，兼容旧装配）。
//
// 计数口径：active=**当前在跑的子任务数**（进场 +1 / 出场 -1），用原子增减，
// 避免并发下 lost update。peak=历史峰值（只增不减，供诊断面看「是否曾触顶」）。
type spawnCapacityState struct {
	limit  int32 // 上限；<=0 = 不限
	active atomic.Int32
	peak   atomic.Int32
	// rejected 因容量满被拒的次数（可观测面：拒绝是「明确告知」而非静默丢弃）。
	rejected atomic.Int64
	// quota 跨副本配额账本（批次五百八十八，kernel scheduling.QuotaStore）。
	// nil = 未装配 ⇒ 纯进程内语义（单副本，旧行为）。
	quota scheduling.QuotaStore
	// quotaResource 账本资源键（宿主词表）。
	quotaResource string
	// quotaFails 配额账本交互失败次数（存储故障时 fail-open，但必须留痕——
	// 静默降级等于「以为全局配额在管、其实只剩本地闸」）。
	quotaFails atomic.Int64
}

// OnSpawnQuotaError spawn 配额账本交互失败观测钩子（main 装配到日志+metrics；nil=静默）。
//
// 触发面两类：Reserve 存储故障（fail-open：本次放行，本地闸仍生效）、Release 归还失败
// （租约泄漏，靠 TTL sweep 回收）。两者都**必须可见**——配额面静默失效的形态是
// 「跨副本上限悄悄退回 N×limit」，从面板上完全看不出来。
var OnSpawnQuotaError func(err error)

// EffectiveSpawnLimit 配置口径归一（与 spawnCapacityState 的构造口径单源）：
// 0 = 缺省 8；负 = 不限（归 0）；>0 = 硬上限。
func EffectiveSpawnLimit(v int) int {
	switch {
	case v < 0:
		return 0
	case v == 0:
		return spawnCapacityDefault
	default:
		return v
	}
}

// decide 背压裁决（kernel scheduling.Policy，批次五百八十五）。
//
// 本闸是**单轴**（只有在途，没有等待队列）⇒ MaxQueue 留 0（不设限）；
// limit<=0（不限档）⇒ MaxInFlight<=0 恒放行（与 Policy 零值语义一致）。
// 抽成方法是为了让「拒绝原因」可单测：调用方拿到的必须是 in_flight_full
// 这一档（与 input_queue 的 queue_full 同族、处置不同）。
func (s *spawnCapacityState) decide(inFlight int) scheduling.Decision {
	return scheduling.Policy{MaxInFlight: int(s.limit)}.Decide(0, inFlight)
}

// acquire 申请一个名额，返回**必须调用一次**的 release（defer 用）。
//
// ⭐ **准入不排队**（dsh 同款）：容量满时**立即返回 false**，不阻塞等待——
//
//	排队会把「容量已满」变成「任务卡住」，用户无从分辨；立即拒绝则报错文本自带
//	成因（「等一下再试」是可行动的，沉默的等待不是）。
//	ctx 只用于让调用方在**已取消**时立刻放弃（避免给已死掉的父任务占名额）；
//	满员判定**不看** ctx（等容量不是本闸的语义）。
//
// 两段式（批次五百八十八）：①本地闸（进程内 CAS，保证单副本内不超卖）；
// ②跨副本配额（装配了 QuotaStore 时 Reserve 一个全局额度；nil=未装配，跳过）。
// 顺序固定：先本地后全局——本地拒掉的请求不需要碰 DB（DB 只在真正要放行时才写）。
func (s *spawnCapacityState) acquire(ctx context.Context) (func(), bool) {
	if s == nil {
		return func() {}, true
	}
	if ctx != nil {
		select {
		case <-ctx.Done():
			return nil, false
		default:
		}
	}
	limit := s.limit
	if limit <= 0 {
		// 不限档：仍计数（诊断面要看得见峰值），但不拦。
		s.incActive()
		return s.reserveGlobal(ctx)
	}
	// CAS 循环：读-判-写三步要原子，否则并发下会超卖（两个调用都读到 active=7）。
	for {
		cur := s.active.Load()
		// 判定面 = kernel scheduling 的背压裁决（批次五百八十五）：本闸是**单轴**
		// （只有在途，没有等待队列）⇒ MaxQueue 留 0（不设限），MaxInFlight=limit。
		// 用 kernel 的 Decision 而不是裸比较，是为了让「拒绝原因」是**机器可判词表**
		// （in_flight_full，与 input_queue 的 queue_full 同一族）——指标按 reason 分档，
		// 处置动作不同：容量问题重试无用，拥塞问题退避有用。
		if d := s.decide(int(cur)); !d.Admit {
			s.rejected.Add(1)
			metrics.ObserveAdmissionRejected("spawn", string(d.Reason))
			return nil, false
		}
		if s.active.CompareAndSwap(cur, cur+1) {
			s.notePeak(cur + 1)
			return s.reserveGlobal(ctx)
		}
	}
}

// reserveGlobal 本地名额已占后的跨副本预占（批次五百八十八）。
//
// 未装配账本 ⇒ 原样返回本地 release（零行为变化）。
//
// 失败分两类，处置**刻意不同**：
//   - 额度不足（ErrQuotaExhausted）：跨副本真满了 ⇒ 回滚本地名额并拒绝，原因仍是
//     in_flight_full（容量问题，重试无用）——与本地满员的语义一致。
//   - 存储故障：**fail-open**（本次放行，本地闸仍生效）+ 留痕。口径理由：账本不可用时
//     拒绝一切 spawn 会把一次 DB 抖动放大成「所有专家派工全挂」；本地闸仍保证单副本
//     不超卖，退化的只是「跨副本合计」这一层。留痕（hook + 计数）保证它不被当成正常。
func (s *spawnCapacityState) reserveGlobal(_ context.Context) (func(), bool) {
	if s.quota == nil {
		return s.release, true
	}
	// 账本用独立 ctx：预占不该被父任务取消打断（取消会导致「占了又退」的抖动），
	// 且失败要能记账；超时兜底防 DB 挂死拖住派工。
	rctx, cancel := context.WithTimeout(context.Background(), spawnQuotaTimeout)
	defer cancel()
	lease, err := s.quota.Reserve(rctx, s.quotaResource, 1)
	if err != nil {
		if ekiterrors.Is(err, scheduling.ErrQuotaExhausted) {
			s.decActive()
			s.rejected.Add(1)
			metrics.ObserveAdmissionRejected("spawn", string(scheduling.ReasonInFlightFull))
			return nil, false
		}
		s.quotaFails.Add(1)
		metrics.ObserveSpawnQuotaError("reserve")
		if OnSpawnQuotaError != nil {
			OnSpawnQuotaError(err)
		}
		return s.release, true // fail-open：本地闸仍生效
	}
	return func() {
		s.decActive()
		cctx, ccancel := context.WithTimeout(context.Background(), spawnQuotaTimeout)
		defer ccancel()
		if rerr := s.quota.Release(cctx, lease); rerr != nil {
			s.quotaFails.Add(1)
			metrics.ObserveSpawnQuotaError("release")
			if OnSpawnQuotaError != nil {
				OnSpawnQuotaError(rerr)
			}
		}
	}, true
}

// spawnQuotaTimeout 配额账本单次交互超时（预占/归还都要快，DB 挂死不能拖住派工）。
const spawnQuotaTimeout = 3 * time.Second

// release 归还名额（defer 调用；不限档也要减，否则计数漂移）。
func (s *spawnCapacityState) release() {
	if s == nil {
		return
	}
	s.decActive()
}

// incActive active +1（不限档用；CAS 保证并发下不丢更新）。
func (s *spawnCapacityState) incActive() {
	for {
		cur := s.active.Load()
		if s.active.CompareAndSwap(cur, cur+1) {
			s.notePeak(cur + 1)
			return
		}
	}
}

// decActive active -1（并夹在 >=0，防止计数漂成负数）。
func (s *spawnCapacityState) decActive() {
	for {
		cur := s.active.Load()
		if cur <= 0 {
			// 已到 0：不再往下减（重复 release 不应把计数打成负数）。
			s.active.CompareAndSwap(cur, 0)
			return
		}
		if s.active.CompareAndSwap(cur, cur-1) {
			return
		}
	}
}

// notePeak 记录历史峰值（只增不减）。
func (s *spawnCapacityState) notePeak(v int32) {
	for {
		cur := s.peak.Load()
		if v <= cur {
			return
		}
		if s.peak.CompareAndSwap(cur, v) {
			return
		}
	}
}

// SpawnCapacityStats 容量面快照（诊断/可观测用）。
type SpawnCapacityStats struct {
	Limit      int   // 上限（<=0=不限）
	Active     int32 // 当前在跑
	Peak       int32 // 历史峰值
	Rejected   int64 // 因满员被拒次数
	QuotaFails int64 // 跨副本账本交互失败次数（fail-open 留痕；非零=全局配额面在退化）
}

// Stats 取容量面快照。
func (s *spawnCapacityState) Stats() SpawnCapacityStats {
	if s == nil {
		return SpawnCapacityStats{}
	}
	return SpawnCapacityStats{
		Limit:      int(s.limit),
		Active:     s.active.Load(),
		Peak:       s.peak.Load(),
		Rejected:   s.rejected.Load(),
		QuotaFails: s.quotaFails.Load(),
	}
}

// WithSpawnCapacity 注入全局 spawn 并发容量上限（批次五百五十）。
//
// limit<=0 = 不限（兼容旧行为与测试装配）；limit>0 = 硬上限，满即拒（准入不排队）。
// 缺省：未调用本方法时 Runner 用 spawnCapacityDefault（8）——
// ⚠️ 缺省开启是**有意的**：无界并发是缺陷面；需要不限的装配显式调 WithSpawnCapacity(0)。
func (r *Runner) WithSpawnCapacity(limit int) *Runner {
	if limit < 0 {
		limit = 0
	}
	r.spawnCapacity = &spawnCapacityState{limit: int32(limit)}
	return r
}

// WithSpawnQuota 注入跨副本配额账本（批次五百八十八，kernel scheduling.QuotaStore）。
//
// resource 由装配面给定（本期 "spawn"）；limit 口径与本地闸一致
// （EffectiveSpawnLimit 归一后的正整数；<=0 表示不限 ⇒ 不启用账本）。
// 必须在 WithSpawnCapacity 之后调用（它构造状态对象）。
func (r *Runner) WithSpawnQuota(store scheduling.QuotaStore, resource string, limit int) *Runner {
	if store == nil || limit <= 0 {
		return r
	}
	st := r.spawnCapacityState()
	st.quota = store
	st.quotaResource = resource
	return r
}

// SpawnQuotaEnabled 跨副本配额账本是否已装配（诊断面/装配自检用）。
//
// 存在的理由：`spawn_quota_global: true` 但装配期 EnsureLimit 失败会**退回进程内闸**
// （见 run.go 的 withSpawnQuota）——那种情况下配置看起来开着、实际没开。用一个可断言
// 的读面把「配了」与「生效了」分开，装配测试才能钉住它。
func (r *Runner) SpawnQuotaEnabled() bool {
	return r.spawnCapacityState().quota != nil
}

// spawnCapacityState 实体的缺省装配（NewRunner 走这里；未显式注入时给 8）。
func (r *Runner) spawnCapacityState() *spawnCapacityState {
	// 懒初始化必须一次到位（批691 存量红清除）：dispatch_explore 每轮并行起多个
	// goroutine，裸「判 nil → 赋值」在首轮并发下是数据竞争（-race 实弹，clean HEAD
	// 可复现）；Once 之后写读有 happens-before，装配期的 With* 写入仍早于任何派发。
	r.spawnCapacityOnce.Do(func() {
		if r.spawnCapacity == nil {
			r.spawnCapacity = &spawnCapacityState{limit: spawnCapacityDefault}
		}
	})
	return r.spawnCapacity
}

// SpawnCapacityStats 返回容量面快照（诊断用）。
//
// ⚠️ 走 spawnCapacityState()（而非直接读 r.spawnCapacity）：未显式注入时
//
//	缺省上限是 8（spawnCapacityDefault），直接读 nil 会得到「上限 0=不限」的
//	**假读数**——诊断面会显示「无限并发」而实际是 8（实弹：判据抓出）。
func (r *Runner) SpawnCapacityStats() SpawnCapacityStats {
	return r.spawnCapacityState().Stats()
}

// spawnCapacityDeniedError 容量满的拒绝错误文本（**必须自带成因与处置**——
// 「明确拒绝」的价值全在文本里：只说「失败」等于把判断甩给用户）。
func spawnCapacityDeniedError(limit int, mode string) error {
	return fmt.Errorf("spawn 容量已满（全局上限 %d 路并发子任务，当前档位=%s）——本次派工被拒，"+
		"未占用任何名额；处置：稍后重试，或减少同批并发请求", limit, mode)
}
