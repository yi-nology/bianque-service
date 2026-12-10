package effects

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	ekierrors "github.com/oekit/pkg/errors"
	"github.com/oekit/pkg/timex"
)

// Effect 交给 handler 的一条待执行效果（payload 原样，不预先反序列化——handler
// 才知道自己的载荷形状）。
type Effect struct {
	ID       uint64
	Kind     string
	Key      string
	Payload  string
	Attempts int
}

// Handler 执行一条效果：
//
//	nil          => 完成（队列删行）
//	Later(d)     => 延后（不计失败）
//	其它 error   => 失败（attempts+1，按退避重来；超过 MaxAttempts 转死信）
type Handler func(ctx context.Context, e Effect) error

// Alert 告警内容（连续失败达阈值、单条转死信、连续认领失败时各发一次）。
type Alert struct {
	Kind string
	// Key 出问题的那条效果键（如 session:<id>:final）。没有它就只知道「push 坏了」，
	// 不知道坏的是哪一张卡——复盘时这是第一个要问的问题。
	//
	// **空串是一个有意义的值**：认领失败（claim_failed）是队列级故障，此时连「有哪
	// 些行到期」都读不出来，没有单条 key 可归因。消费方不该把空 key 当缺陷。
	Key    string
	Reason string // consecutive_failures | dead_letter | claim_failed | state_write_failed
	// Failures 连续失败次数：handler 连续失败时为该 streak，认领失败时为连续认领
	// 失败次数，死信时为该条效果最终的 attempts。
	Failures  int
	Parked    int // 本进程内累计转死信条数
	LastError string
}

// 告警原因码（诊断面/日志共用同一份词表）。
const (
	AlertConsecutiveFailures = "consecutive_failures"
	AlertDeadLetter          = "dead_letter"
	// AlertClaimFailed 认领失败：库读不出到期行，这一类 worker 「连试都试不了」。
	//
	// 它和上面两个不是同一族：handler 失败有单条 key、有 attempts、有退避曲线；
	// 认领失败什么都没有——重试全靠下一个 tick，归因只能到 kind，可等的是「库回不
	// 回来」。此前这条路径只写一行 WARN：库挂掉的整段时间里队列静默停摆，而
	// effect_alert 事件面一无所知（诊断面上的 consecutive_failures 也会因为压根
	// 没执行而一直为 0——**故障越严重，指标越正常**）。
	AlertClaimFailed = "claim_failed"
	// AlertStateWriteFailed 记账写失败：效果本身做完了，但「结果没写进库」
	// （删行 / 记失败 / 延后 / 转死信 四个落库点任一失败）。
	//
	// 它既不是「效果失败」（handler 可能成功）也不是「认领失败」（库读得出来）：
	// 库只写不进去时，队列的账本与真实状态开始分叉——成功的效果下轮会重跑
	// （至少一次），失败的效果 attempts 不增长、永远到不了上限，转死信也可能
	// 根本没转成。**账本坏了比单条效果坏了更该被看见**，因为它会让所有判断失真。
	AlertStateWriteFailed = "state_write_failed"
)

// 缺省参数（Options 未填时生效）。刻意不做成 conf：这些是队列自身的运行学常量，
// 不是部署旋钮——把它们开放成配置只会让「同一个 bug 在别人机器上不复现」。
const (
	DefaultLease      = 30 * time.Second
	DefaultPoll       = time.Second
	DefaultAlertAfter = 3
	workerBurstLimit  = 16
)

// Options 装配参数。
type Options struct {
	DB *gorm.DB
	// Lease 认领租约：认领时把 not_before 推到 now+Lease，超时未完成则会被重新认领
	// （进程崩溃不丢单）。必须显著大于单条 handler 的最坏耗时，否则会双发。
	Lease time.Duration
	// Poll worker 轮询间隔。
	Poll time.Duration
	// AlertAfter 连续失败多少次才告警（单次抖动不告警）。
	AlertAfter int
	// Clock 时间源 + worker 轮询 ticker（批732）：nil = timex.SystemClock。ticker 走
	// clock 而非 time.NewTicker ⇒ worker 循环可被 clocktest.FakeClock 确定性驱动
	// （原版 5ms 真 ticker + 5ms 轮询的估时窗形态）。
	Clock   timex.Clock
	OnAlert func(Alert)
	Logf    func(format string, args ...any)
}

// KindHealth 单个 kind 的进程内健康面（诊断面读取；与库内统计互补——
// 库里有「积压多少」，这里有「刚刚连续失败了几次」）。
type KindHealth struct {
	Kind                string
	Registered          bool
	Concurrency         int
	MaxAttempts         int
	ConsecutiveFailures int
	Alerting            bool
	// ClaimFailures 连续认领失败次数（认领成功即清零）。
	//
	// 刻意与 ConsecutiveFailures **分开计数**：两者是不同主体的失败，混在一个 streak
	// 里，「一次认领成功」会把「刚连续失败三次的推送」一起洗白——恢复判定就成了假的。
	// 反过来，认领成功只证明「库答得上话」，不证明「handler 不再失败」，所以它也不
	// 该去清 handler 的 streak。
	ClaimFailures  int
	ClaimAlerting  bool
	LastClaimError string
	// StateWriteFailures 自上一次成功落库以来连续失败了几次（任何一次成功即清零）。
	//
	// 与上面两组都不同：它数的是「队列自己写不进库」，而前三组数的是「效果没做成」。
	// 不设粘性 Alerting 位——「还坏着吗」这个问题在这里由**计数是否还在涨**回答，
	// 而不是由一个没人会去清的布尔回答（空闲队列上那个布尔会成为永久的假状态）。
	StateWriteFailures int
	LastStateError     string
	Delivered          int
	Deferred           int
	Parked             int
	LastError          string
	LastSuccessAt      time.Time
}

// Queue 统一副作用队列。
type Queue struct {
	db         *gorm.DB
	lease      time.Duration
	poll       time.Duration
	alertAfter int
	clock      timex.Clock
	onAlert    func(Alert)
	logf       func(string, ...any)

	mu       sync.Mutex
	handlers map[string]Handler
	health   map[string]*KindHealth
	started  bool
	cancel   context.CancelFunc
	wg       sync.WaitGroup
}

// New 构造队列（不启动；Start/Run 才起 worker）。
func New(opt Options) *Queue {
	q := &Queue{
		db:         opt.DB,
		lease:      opt.Lease,
		poll:       opt.Poll,
		alertAfter: opt.AlertAfter,
		clock:      opt.Clock,
		onAlert:    opt.OnAlert,
		logf:       opt.Logf,
		handlers:   map[string]Handler{},
		health:     map[string]*KindHealth{},
	}
	if q.lease <= 0 {
		q.lease = DefaultLease
	}
	if q.poll <= 0 {
		q.poll = DefaultPoll
	}
	if q.alertAfter <= 0 {
		q.alertAfter = DefaultAlertAfter
	}
	if q.clock == nil {
		q.clock = timex.SystemClock{}
	}
	if q.logf == nil {
		q.logf = func(string, ...any) {}
	}
	return q
}

// Register 注册某类的执行器。必须在启动前完成：启动后改执行器等于「静默换掉正在
// 跑的实现」，那种事应该走重启，不该由一次 Register 悄悄发生。
func (q *Queue) Register(kind string, h Handler) error {
	spec, ok := SpecOf(kind)
	if !ok {
		return fmt.Errorf("%w: %q", ErrUnknownKind, kind)
	}
	if h == nil {
		return fmt.Errorf("%w: %q（handler 为 nil）", ErrNoHandler, kind)
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.started {
		return ekierrors.Newf("effects: 队列已启动，不能再注册执行器: %q", kind)
	}
	if _, dup := q.handlers[kind]; dup {
		return ekierrors.Newf("effects: 该类副作用已有执行器: %q", kind)
	}
	if spec.Concurrency < 1 {
		return ekierrors.Newf("effects: 规格并发非法: kind=%q concurrency=%d", kind, spec.Concurrency)
	}
	q.handlers[kind] = h
	return nil
}

// Registered 已注册的 kind（诊断面与启动对账用）。
func (q *Queue) Registered() []string {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := make([]string, 0, len(q.handlers))
	for _, spec := range specTable {
		if _, ok := q.handlers[spec.Kind]; ok {
			out = append(out, spec.Kind)
		}
	}
	return out
}

// Run 起全部已注册 kind 的 worker 并阻塞到 ctx 结束（装配面用 app.GoBackground 包它）。
func (q *Queue) Run(ctx context.Context) {
	if q == nil {
		return
	}
	if err := q.Start(ctx); err != nil {
		q.logf("[WARN] 副作用队列未启动: err=%v", err)
		return
	}
	<-ctx.Done()
	q.Stop()
}

// Start 起 worker（幂等报错：二次启动是装配缺陷，不是正常路径）。
func (q *Queue) Start(ctx context.Context) error {
	if q == nil {
		return errors.New("effects: 队列未装配")
	}
	q.mu.Lock()
	if q.started {
		q.mu.Unlock()
		return errors.New("effects: 队列已启动")
	}
	runCtx, cancel := context.WithCancel(ctx)
	q.cancel = cancel
	q.started = true
	specs := make([]Spec, 0, len(specTable))
	for _, spec := range specTable {
		if _, ok := q.handlers[spec.Kind]; ok {
			specs = append(specs, spec)
		}
	}
	q.mu.Unlock()

	for _, spec := range specs {
		for i := 0; i < spec.Concurrency; i++ {
			q.wg.Add(1)
			go q.worker(runCtx, spec)
		}
	}
	return nil
}

// Stop 停 worker 并等它们退出（未启动时 no-op，可重复调用）。
func (q *Queue) Stop() {
	if q == nil { // nil 队列 = 未装配：停机路径不该因为「没开这个面」而 panic
		return
	}
	q.mu.Lock()
	cancel := q.cancel
	q.cancel = nil
	q.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	q.wg.Wait()
}

// Enqueue 入队（幂等）：同 (kind,key) 重入 = 替换 payload 并立即到期，行 id 与
// 队列顺序不变、attempts 不清零。
//
// 未登记 kind / 未注册执行器一律报错——上层据此回落（例如通知器回落到直接推送），
// 而不是把一条永远不会被执行的行写进库。
func (q *Queue) Enqueue(ctx context.Context, kind, key string, payload any) error {
	if q == nil {
		return errors.New("effects: 队列未装配")
	}
	if _, ok := SpecOf(kind); !ok {
		return fmt.Errorf("%w: %q", ErrUnknownKind, kind)
	}
	if key == "" {
		return errors.New("effects: key 不能为空（幂等键缺失会让重入变成重复入队）")
	}
	q.mu.Lock()
	_, hasHandler := q.handlers[kind]
	q.mu.Unlock()
	if !hasHandler {
		return fmt.Errorf("%w: %q", ErrNoHandler, kind)
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return ekierrors.Wrap(err, "effects: 载荷序列化失败")
	}
	return repo.EnqueueEffect(ctx, q.db, kind, key, string(body))
}

// worker 单个 kind 的一个 worker：轮询 + 一次 tick 内连续抽干（burst，有上限，
// 免得长任务让这个 worker 永远不回头检查 ctx）。
func (q *Queue) worker(ctx context.Context, spec Spec) {
	defer q.wg.Done()
	t := q.clock.NewTicker(q.poll)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		for i := 0; i < workerBurstLimit; i++ {
			if ctx.Err() != nil {
				return
			}
			n, err := q.RunOnce(ctx, spec.Kind, 1)
			if err != nil {
				// 日志与计数都在 RunOnce 里（见 claimFailed）：认领失败不是 worker 独有
				// 的形态——任何调用方认领失败都该记账，把治理留在 worker 里等于让单测
				// 走的那条路没有治理。
				break
			}
			if n == 0 {
				break
			}
		}
	}
}

// RunOnce 执行一轮（认领至多 limit 条并逐条执行）；返回处理条数。
//
// 这是唯一执行入口——worker 与单测走同一条路（判据若只测辅助函数，把生产分支改坏
// 也照样绿）。
func (q *Queue) RunOnce(ctx context.Context, kind string, limit int) (int, error) {
	if q == nil {
		return 0, errors.New("effects: 队列未装配")
	}
	spec, ok := SpecOf(kind)
	if !ok {
		return 0, fmt.Errorf("%w: %q", ErrUnknownKind, kind)
	}
	q.mu.Lock()
	h, hasHandler := q.handlers[kind]
	q.mu.Unlock()
	if !hasHandler {
		return 0, fmt.Errorf("%w: %q", ErrNoHandler, kind)
	}
	rows, err := repo.ClaimDueEffects(ctx, q.db, kind, limit, q.lease)
	if err != nil {
		// 停机/取消不是「认领失败」：否则每次滚动重启都会在事件面上留一条
		// claim_failed，把真正的库故障埋进部署噪声里。
		if ctx.Err() == nil {
			q.claimFailed(spec, err)
		}
		return 0, err
	}
	// 认领成功 = 库答得上话，连续认领失败到此结束。**认领到 0 条也算成功**：0 条证明
	// 队列空闲，不证明库坏了——用「认领到行」当恢复信号，会让空闲队列永远停在
	// claim_alerting 上。
	q.claimSucceeded(kind)
	for i := range rows {
		q.execute(ctx, spec, h, rows[i])
	}
	return len(rows), nil
}

// execute 执行一条并落库结果（完成 / 延后 / 失败 / 死信四分）。
func (q *Queue) execute(ctx context.Context, spec Spec, h Handler, row model.Effect) {
	e := Effect{ID: row.ID, Kind: row.Kind, Key: row.Key, Payload: row.Payload, Attempts: row.Attempts}
	err := safeCall(ctx, h, e)
	if err == nil {
		ferr := repo.FinishEffect(ctx, q.db, row.ID)
		if ferr != nil {
			// 行没删掉 => 租约到期后会被重跑。如实记账：这是「至少一次」而非「恰一次」。
			q.logf("[WARN] 副作用已完成但删行失败（下轮会重跑）: kind=%s key=%s err=%v", spec.Kind, row.Key, ferr)
		}
		q.stateWrite(spec.Kind, row.Key, ferr)
		// delivered 照记：送达这件事**真的发生了**，失败的只是「把这件事记下来」。
		// 两者混在一起就会得出「没送到」的假结论，而收件人明明已经收到了。
		q.recordDelivered(spec.Kind)
		return
	}
	if d, ok := IsLater(err); ok {
		// 延后：只推后到期时刻。**不写 last_error、不动 attempts**（方案判据 3）。
		derr := repo.DeferEffect(ctx, q.db, row.ID, q.clock.Now().Add(d))
		if derr != nil {
			q.logf("[WARN] 副作用延后落库失败（租约到期后会重试）: kind=%s key=%s err=%v", spec.Kind, row.Key, derr)
		}
		q.stateWrite(spec.Kind, row.Key, derr)
		q.recordDeferred(spec.Kind)
		return
	}
	q.governFailure(ctx, spec, row, err)
}

// governFailure 失败治理：未超上限 => attempts+1 + 退避重来；超上限 => 死信（留行）。
func (q *Queue) governFailure(ctx context.Context, spec Spec, row model.Effect, err error) {
	msg := err.Error()
	attempts := row.Attempts + 1
	if attempts >= spec.MaxAttempts {
		perr := repo.ParkEffect(ctx, q.db, row.ID, msg)
		if perr != nil {
			// 没落库就**不许宣称死信**。parked 计数与 dead_letter 事件都是「已永久放弃」
			// 的陈述，而这一行在下一个租约到期后照样会被重试——谎报会让排障停在错误
			// 结论上（运维照着事件把这条件当已放弃处理，而它其实还在跑）。
			// 代价是「这次没记成」：下一轮会再试转死信，成功那一次才发事件。
			q.logf("[WARN] 副作用转死信失败（下轮会再试）: kind=%s key=%s err=%v", spec.Kind, row.Key, perr)
			q.stateWrite(spec.Kind, row.Key, perr)
			return
		}
		q.stateWrite(spec.Kind, row.Key, nil)
		parked := q.recordParked(spec.Kind, msg)
		q.alert(Alert{Kind: spec.Kind, Key: row.Key, Reason: AlertDeadLetter, Failures: attempts, Parked: parked, LastError: msg})
		return
	}
	next := q.clock.Now().Add(Backoff(spec, attempts))
	ferr := repo.FailEffect(ctx, q.db, row.ID, next, msg)
	if ferr != nil {
		q.logf("[WARN] 副作用失败落库失败: kind=%s key=%s err=%v", spec.Kind, row.Key, ferr)
	}
	q.stateWrite(spec.Kind, row.Key, ferr)
	streak := q.recordFailure(spec.Kind, msg)
	if streak >= q.alertAfter && streak == q.alertAfter {
		q.alert(Alert{Kind: spec.Kind, Key: row.Key, Reason: AlertConsecutiveFailures, Failures: streak, LastError: msg})
	}
}

// claimFailed 认领失败治理：库读不出到期行时，这一类的 worker 不是「失败了」，而是
// **压根没开始**——没有单条 key 可归因、没有 attempts 可累加、也没有退避曲线，重试
// 全靠下一个 tick。于是它只能用「连续认领失败」这一个信号收敛：达阈值发一次
// claim_failed 事件，之后 ClaimAlerting 持续为真（诊断面每轮都看得见），直到某次
// 认领成功才清零。
//
// 去重沿用与 handler 失败同一口径（streak==alertAfter 恰好触发一次）：持续故障不
// 刷屏，恢复后再坏会重新触发。区别是**持续可见性落在 ClaimAlerting 上**，而不是靠
// 反复发事件。
func (q *Queue) claimFailed(spec Spec, err error) {
	msg := err.Error()
	q.mu.Lock()
	st := q.state(spec.Kind)
	st.ClaimFailures++
	st.LastClaimError = msg
	if st.ClaimFailures >= q.alertAfter {
		st.ClaimAlerting = true
	}
	streak := st.ClaimFailures
	q.mu.Unlock()
	q.logf("[WARN] 副作用队列认领失败: kind=%s 连续=%d err=%v", spec.Kind, streak, err)
	if streak >= q.alertAfter && streak == q.alertAfter {
		// Key 留空：认领失败读不出「有哪些行」，没有单条可归因（见 Alert.Key 注释）。
		q.alert(Alert{Kind: spec.Kind, Reason: AlertClaimFailed, Failures: streak, LastError: msg})
	}
}

// claimSucceeded 认领成功：清零连续认领失败。
//
// 刻意**不清** LastClaimError：与 handler 侧的 LastError 同口径——恢复后保留「上一次
// 是什么原因」，排障时比空白有用；可见性由 ClaimFailures/ClaimAlerting 承担，别让
// 历史原因冒充当前状态（诊断面必须把这三列一起读）。
func (q *Queue) claimSucceeded(kind string) {
	q.mu.Lock()
	st := q.state(kind)
	st.ClaimFailures = 0
	st.ClaimAlerting = false
	q.mu.Unlock()
}

// stateWrite 一次记账写的结局：成功清零，失败计数（连续达阈值告警一次）。
//
// **日志刻意留在调用点**：只有那里知道这次失败的具体后果（「下轮会重跑」还是
// 「租约到期后会重试」还是「下轮会再试转死信」），泛化到一处就丢了这些差别。
//
// 不设粘性 Alerting 位（与 claimFailed 不同）：这里没有「一直坏着」的可靠判据——
// 队列空闲时压根没有写操作可失败，一个布尔会在恢复后永远亮着，成为假状态。
// 「还坏着吗」由计数是否还在涨回答，这条口径写在 KindHealth.StateWriteFailures。
func (q *Queue) stateWrite(kind, key string, err error) {
	q.mu.Lock()
	st := q.state(kind)
	if err == nil {
		st.StateWriteFailures = 0
		q.mu.Unlock()
		return
	}
	st.StateWriteFailures++
	st.LastStateError = err.Error()
	streak := st.StateWriteFailures
	q.mu.Unlock()
	if streak >= q.alertAfter && streak == q.alertAfter {
		q.alert(Alert{Kind: kind, Key: key, Reason: AlertStateWriteFailed, Failures: streak, LastError: err.Error()})
	}
}

// safeCall 执行 handler 并收编 panic：一条 handler 的 panic 不许打死整个队列。
//
// panic → error 走 oekit/pkg/errors.Recovered（批次五百七十收编；pkg#381 的 org 单源）：
// **%w 保留身份**——handler 若 `panic(err)` 抛出可判类型的错误（如 LaterError），
// 下面 IsLater 的判定照旧成立；旧写法 `%v` 把 panic 值拍成纯文本，身份当场丢失。
// 文本面因此多一段 "panic: <类型>: "（仅 panic 路径，落日志/告警，不进用户报告）。
func safeCall(ctx context.Context, h Handler, e Effect) (err error) {
	defer func() {
		if perr := ekierrors.Recovered(recover()); perr != nil {
			err = ekierrors.Wrap(perr, "effects: handler panic")
		}
	}()
	return h(ctx, e)
}

func (q *Queue) alert(a Alert) {
	if q.onAlert == nil {
		return
	}
	q.onAlert(a)
}

func (q *Queue) state(kind string) *KindHealth {
	st, ok := q.health[kind]
	if !ok {
		st = &KindHealth{Kind: kind}
		if spec, found := SpecOf(kind); found {
			st.Concurrency = spec.Concurrency
			st.MaxAttempts = spec.MaxAttempts
		}
		q.health[kind] = st
	}
	return st
}

func (q *Queue) recordDelivered(kind string) {
	q.mu.Lock()
	st := q.state(kind)
	st.Delivered++
	st.ConsecutiveFailures = 0
	st.Alerting = false
	st.LastSuccessAt = q.clock.Now()
	q.mu.Unlock()
}

func (q *Queue) recordDeferred(kind string) {
	q.mu.Lock()
	q.state(kind).Deferred++
	// 刻意**不清零**连续失败：延后只证明「现在不能做」，不证明「已经恢复」。
	q.mu.Unlock()
}

func (q *Queue) recordFailure(kind, msg string) int {
	q.mu.Lock()
	st := q.state(kind)
	st.ConsecutiveFailures++
	st.LastError = msg
	if st.ConsecutiveFailures >= q.alertAfter {
		st.Alerting = true
	}
	streak := st.ConsecutiveFailures
	q.mu.Unlock()
	return streak
}

func (q *Queue) recordParked(kind, msg string) int {
	q.mu.Lock()
	st := q.state(kind)
	st.Parked++
	st.LastError = msg
	parked := st.Parked
	q.mu.Unlock()
	return parked
}

// Health 健康快照（按 specTable 顺序；未注册的 kind 也返回一行，Registered=false
// ——「这一类没接执行器」本身就是排障要看的一条）。
func (q *Queue) Health() []KindHealth {
	if q == nil {
		return nil
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	out := make([]KindHealth, 0, len(specTable))
	for _, spec := range specTable {
		row := KindHealth{Kind: spec.Kind, Concurrency: spec.Concurrency, MaxAttempts: spec.MaxAttempts}
		_, row.Registered = q.handlers[spec.Kind]
		if st, ok := q.health[spec.Kind]; ok {
			row.ConsecutiveFailures = st.ConsecutiveFailures
			row.Alerting = st.Alerting
			row.ClaimFailures = st.ClaimFailures
			row.ClaimAlerting = st.ClaimAlerting
			row.LastClaimError = st.LastClaimError
			row.StateWriteFailures = st.StateWriteFailures
			row.LastStateError = st.LastStateError
			row.Delivered = st.Delivered
			row.Deferred = st.Deferred
			row.Parked = st.Parked
			row.LastError = st.LastError
			row.LastSuccessAt = st.LastSuccessAt
		}
		out = append(out, row)
	}
	return out
}
