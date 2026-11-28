package runtimeface

import (
	"context"
	"sync"
	"time"

	einomodel "github.com/cloudwego/eino/components/model"

	"github.com/oekit/pkg/errors"

	"github.com/oagentkit/agent/roundguard"
	"github.com/yi-nology/goagent-kernel/checkpoint"
	"github.com/yi-nology/goagent-kernel/eventbus"
	"github.com/yi-nology/goagent-kernel/invocation"
	"github.com/yi-nology/goagent-kernel/sideeffect"

	"github.com/yi-nology/goagent-runtime/agentloop"
	"github.com/yi-nology/goagent-runtime/observe"
	"github.com/yi-nology/goagent-runtime/pipeline"
	"github.com/yi-nology/goagent-runtime/storage"
)

// EngineConfig 引擎装配入参。
type EngineConfig struct {
	// Snapshots 会话快照存储（kernel checkpoint.StoreCAS 契约；nil=内存形态
	// ——测试/直构，零持久化）。生产注入 GORM 店（repo.EngineSnapshotStore，
	// 主库 bq_engine_snapshot 表）。
	Snapshots checkpoint.StoreCAS
	// Events 引擎事件持久化面（kernel eventbus.Store 契约；nil=只广播不持久
	// ——内存形态缺省，Snapshots 非 nil 时也允许）。生产注入 GORM 店
	//（bq_engine_event 表）。
	Events eventbus.Store
	// Effects 宿主持久副作用闸（kernel sideeffect.Store 契约）。Snapshots 非
	// nil 时**必填**（fail-closed：持久快照配内存闸=恢复对账拿不到事实，装配
	// 直接报错）；Snapshots 为 nil 时可选——nil 用内存 base 自带面（旧行为）。
	// 生产注入 GORM 闸：裁决续跑（adjudicate）读的是宿主闸表。
	Effects sideeffect.Store
	// Journal 工具调用账本（kernel invocation.Store；nil=不落账本，恢复面退化
	// ——崩溃后按账本续跑的能力随之消失）。
	Journal invocation.Store
	// TTL 工具副作用租约有效期；零值 = bianque loop 接线既有口径（1 分钟）。
	TTL time.Duration
}

// SessionSpec 会话装配入参（runner 每次 Run 组装）。
type SessionSpec struct {
	// ID 会话锚点（恢复用）：同一 ID 的多次 Run 共享历史；进程重启后同 ID
	// 再 Session 即从上次快照恢复。
	ID string
	// System 系统提示（只影响首跑：历史整体落快照，续跑不重写）。
	System string
	// ModelKey 模型链标识：装配闸要求非空（报错/观测元数据需要它），但
	// **不再作 Loop 缓存键**——Loop 按环节（sessionID）装配，口径随环节 spec
	// 定型（见 loopFor），不存在跨环节焊死。
	ModelKey string
	// Tools 本环节工具面（随环节 spec 定型，环节间可不同）。
	Tools []pipeline.Tool
	// Budget 回合/工具额度。MaxRounds 必须 >0（零值=装配错误——零预算在
	// roundguard 语义里是「不限」，环节会 runaway）。
	Budget roundguard.Budget
	// Model eino 模型面（经 EinoModel 适配进 agentloop，模型链级单点）。
	Model einomodel.BaseChatModel
	// ModelOptions 每次/每链模型调用的 per-call eino Option（思考档
	// extra_body 透传缝，与 loop 路径同语义）。nil=零注入。
	ModelOptions []einomodel.Option
	// Reconcile 账目对账裁决缝（agentloop.Config.Reconcile 透传）：恢复遇
	// uncertain 账目时由宿主裁决。nil = 上游缺省（uncertain 标记收口，不猜）。
	Reconcile func(ctx context.Context, sessionID string, e invocation.Entry) (invocation.State, []byte, error)
}

// Engine 持久会话引擎（批714「深度使用 goagent-kernel/goagent-runtime」）。
//
// 把 loop 路径的会话从「每次运行全新内存 checkpoint」升级为持久会话一等
// 对象形态：快照/事件落宿主库（宿主实现 kernel checkpoint.StoreCAS 与
// eventbus.Store 契约的 GORM 店），账本/副作用闸沿用宿主持久面，同一
// SessionID 的重试=同锚点续跑（历史带重，账本与闸保证已施加的调用不重做）。
//
// # 装配改道（驱动边纯化，本批定稿）
//
// 刻意**不经上游 runtime 装配包**（goagent-runtime 的 runtime 包）：
// 其顶层 import storage/sqlitestore ⇒ modernc.org/sqlite 驱动边，与本仓
// glebarez fork 在 init 双注册 database/sql driver "sqlite"——任何同时链接
// 两者的二进制启动即 panic。本引擎直装 agentloop（机制面全量等价：
// agentloop.Config 本就支持 Store/Emitter/Bus/Journal/Reconcile/Budget/
// System/ApprovalGate；eventbus.New/NewDurablePublisher 在 kernel 包、
// observe.Attach 在 observe 包，均不经过 runtime 装配包）；上游「runtime
// 包驱动边纯化」另立议题。
//
// 装配拓扑：
//
//	Engine（宿主组合根，进程一份）
//	  ├─ provider 快照/事件面：宿主注入（持久）或 storage.NewMem（内存形态）
//	  │    └─ Effects 换面：宿主注入 sideeffect.Store（内存形态可选注入）
//	  ├─ loops/detaches：sessionID → agentloop.Loop 与其观测转发 detach
//	  │    （每环节一个 Loop——System/Tools 按环节组装必不同，按环节装配
//	  │      口径才不焊死；Loop 装配零连接类资源，成本可忽略；Model 适配器
//	  │      对象（EinoModel）仍是链级复用，无浪费）
//	  └─ binds：sessionID → 宿主事件出口（链级 Observer 单点分派，避免
//	       每会话一次 observe.Attach 的 goroutine/detach 积累）
//
// 事件形态说明（如实记）：快照/事件同库时本可用 Joint 单事务提交，但 Joint
// 模式下事件改为「累计到快照提交点统一广播」——流式 delta 会被攒到回合边界，
// SSE 观感塌掉。本引擎走 DurablePublisher 两步路径：逐事件持久+即时广播，
// 流式不降级；「事件与快照的原子性」由宿主 bq_event 账本面兜（既有语义）。
type Engine struct {
	mu       sync.Mutex
	provider storage.Provider
	store    checkpoint.StoreCAS
	loops    map[string]*agentloop.Loop // sessionID → Loop（每环节一个，口径随环节 spec）
	detaches map[string]func()          // sessionID → 观测转发 detach（与 loop 同生命周期）
	binds    map[string]observe.Sink    // sessionID → 宿主事件出口
	sessions map[string]string          // sessionID → ModelKey（观测元数据/报错信息）
	journal  invocation.Store
	ttl      time.Duration
	closed   bool
}

// NewEngine 装配引擎。装配失败上抛（fail-closed），不静默降级：
//
//   - Snapshots 非 nil 而 Effects 为 nil ⇒ 报错——持久快照配内存副作用闸，
//     恢复对账拿不到事实（闸表在内存里，进程一死就没了）；
//   - Snapshots nil ⇒ 内存形态（storage.NewMem，零持久化）；此时 Effects
//     可选注入（换闸不换快照面）。
//
// 两个 Provider 形态都**刻意不实现** storage.JointCommitter（理由见 Engine
// 注释：Joint 攒事件到快照提交点，流式塌批）。
func NewEngine(_ context.Context, cfg EngineConfig) (*Engine, error) {
	if cfg.Snapshots != nil && cfg.Effects == nil {
		return nil, errors.New("runtimeface: 持久快照必须配持久副作用闸（Snapshots 非 nil 时 Effects 必填，fail-closed）")
	}
	var provider storage.Provider
	if cfg.Snapshots != nil {
		provider = injectedProvider{snap: cfg.Snapshots, events: cfg.Events, effects: cfg.Effects}
	} else {
		base := storage.NewMem()
		if cfg.Effects != nil {
			provider = effectsProvider{base: base, effects: cfg.Effects}
		} else {
			provider = base
		}
	}
	e := &Engine{
		provider: provider,
		store:    provider.Checkpoints(),
		loops:    map[string]*agentloop.Loop{},
		detaches: map[string]func(){},
		binds:    map[string]observe.Sink{},
		sessions: map[string]string{},
		journal:  cfg.Journal,
		ttl:      cfg.TTL,
	}
	return e, nil
}

// injectedProvider 宿主注入形态：三面直返（快照/事件/副作用闸全是宿主实现）。
type injectedProvider struct {
	snap    checkpoint.StoreCAS
	events  eventbus.Store
	effects sideeffect.Store
}

func (p injectedProvider) Checkpoints() checkpoint.StoreCAS { return p.snap }
func (p injectedProvider) Effects() sideeffect.Store        { return p.effects }
func (p injectedProvider) Events() eventbus.Store           { return p.events }

// effectsProvider 内存 base 换闸形态：快照面走内存，副作用闸换宿主持久面
// （内存形态 + 持久闸的混合装配；Events 恒 nil=只广播）。
type effectsProvider struct {
	base    storage.Provider
	effects sideeffect.Store
}

func (p effectsProvider) Checkpoints() checkpoint.StoreCAS { return p.base.Checkpoints() }
func (p effectsProvider) Effects() sideeffect.Store        { return p.effects }
func (p effectsProvider) Events() eventbus.Store           { return p.base.Events() }

// 编译期断言：两个 Provider 形态满足存储面。
var (
	_ storage.Provider = injectedProvider{}
	_ storage.Provider = effectsProvider{}
)

// durableEmitter 把 eventbus.DurablePublisher 包成 agentloop.Emitter（形态
// 与上游 runtime 包同款：逐事件持久拿权威游标，再广播；落库失败不广播）。
type durableEmitter struct{ p *eventbus.DurablePublisher }

func (e durableEmitter) Publish(ctx context.Context, sessionID, caseID string, stepID *uint64, typ, level string, payload map[string]any) error {
	_, err := e.p.Publish(ctx, eventbus.Event{
		SessionID: sessionID, CaseID: caseID, StepID: stepID,
		Type: typ, Level: level, Payload: payload, OccurredAt: time.Now(),
	})
	return err
}

// Bind 登记会话事件出口（覆盖旧出口；nil = 该会话不再收事件）。
func (e *Engine) Bind(sessionID string, sink observe.Sink) {
	e.mu.Lock()
	e.binds[sessionID] = sink
	e.mu.Unlock()
}

// Unbind 环节收尾三连（幂等，键不存在零动作）：摘 binds 事件出口、detach
// 本环节的观测转发、删 loops/sessions 登记行。Loop 按环节装配（见 loopFor），
// 环节结束即释放；runner 的 defer eng.Unbind(loopSession) 就是环节收尾的
// 唯一调用点。detach 锁外调（其 join 语义要等转发 goroutine 退出，而 sink
// 回调会抢 e.mu——持锁调用会死锁）。
func (e *Engine) Unbind(sessionID string) {
	e.mu.Lock()
	delete(e.binds, sessionID)
	detach, hasDetach := e.detaches[sessionID]
	delete(e.detaches, sessionID)
	delete(e.loops, sessionID)
	delete(e.sessions, sessionID)
	e.mu.Unlock()
	if hasDetach && detach != nil {
		detach()
	}
}

// dispatchSink 链级 Observer 单点分派：按 ev.SessionID 查 binds 表转发
// （锁内查锁外调——sink 是宿主回调，不得持锁调用）。
func (e *Engine) dispatchSink() observe.Sink {
	return func(ev eventbus.Event) {
		e.mu.Lock()
		sink, ok := e.binds[ev.SessionID]
		e.mu.Unlock()
		if ok && sink != nil {
			sink(ev)
		}
	}
}

// ttlOr 副作用租约 TTL：宿主未给（零值）时取 bianque loop 接线的既有口径
// 1 分钟（批694，与 RunLoop 的 pipeline.New 同值）。刻意不引 runtime 包的
// TTL 常量——那会把 sqlite 驱动边带回来（本引擎不经 runtime 包装配的判据）。
func (e *Engine) ttlOr() time.Duration {
	if e.ttl > 0 {
		return e.ttl
	}
	return time.Minute
}

// Session 打开（或续跑）一个持久会话，返回轻量句柄（Run 入口）。同一 ID 的
// 多次调用共享历史；进程重启后同 ID 再 Session 即从上次快照恢复（前提：
// 宿主注入持久快照面）。
//
// 三个装配闸（fail-closed，调用方先判再回落）：空 ID / 零预算 / 空 ModelKey
// 都拒绝——匿名会话无处可寻、零预算会 runaway、空 key 无法归类模型链。
// 打开是轻操作：句柄零资源（Loop/存储/观测全在 Engine 侧），执行期才装配
// 模型链（loopFor）。
func (e *Engine) Session(_ context.Context, spec SessionSpec) (*sessionHandle, error) {
	if spec.ID == "" {
		return nil, errors.New("runtimeface: 会话必须给 ID（空 ID = 匿名会话，恢复无锚点且历史互相碰撞）")
	}
	if spec.Budget.MaxRounds <= 0 {
		return nil, errors.Newf("runtimeface: MaxRounds 必须 >0（零值=不限会 runaway），got %d", spec.Budget.MaxRounds)
	}
	if spec.ModelKey == "" {
		return nil, errors.Newf("runtimeface: 会话必须给 ModelKey（模型链锚点），session=%s", spec.ID)
	}
	return &sessionHandle{eng: e, spec: spec}, nil
}

// sessionHandle 会话轻量句柄（runner 与判据用例的 Run 入口门面）。生命周期
// 与状态全归 Engine——句柄自身零资源、零状态。
type sessionHandle struct {
	eng  *Engine
	spec SessionSpec
}

// Run 执行（或续跑）本会话的一个回合链。同一锚点共享历史、同 ID 恢复；
// 成功路径把 sessionID → ModelKey 登记进引擎（Approve 的复位锚）。
func (h *sessionHandle) Run(ctx context.Context, user string) (*agentloop.Result, error) {
	return h.eng.runSession(ctx, h.spec, user)
}

// runSession 环节 Loop 装配 + agentloop 直跑（不经 runtime 包——改道判据；
// 机制面与 runtime.Session.Run 等价：同锚点续跑、预算/账本/闸/事件面全量装配）。
func (e *Engine) runSession(ctx context.Context, spec SessionSpec, user string) (*agentloop.Result, error) {
	loop, err := e.loopFor(ctx, spec.ID, spec)
	if err != nil {
		return nil, err
	}
	res, err := loop.Run(ctx, spec.ID, user)
	if err != nil {
		return nil, errors.Wrap(err, "runtimeface: 会话运行失败", "session", spec.ID, "model_key", spec.ModelKey)
	}
	// 成功路径登记观测元数据：sessionID → ModelKey（报错信息/观测用；
	// Approve 的查表锚是 loops[sessionID]，不依赖本表）。
	e.mu.Lock()
	e.sessions[spec.ID] = spec.ModelKey
	e.mu.Unlock()
	return res, nil
}

// loopFor 按环节取（或装配）Loop。**键是 sessionID 不是 ModelKey**——bianque
// 的 system 按环节组装（todo 提醒/工具缺失声明/会话设定都拼在 system 里），
// 环节间必然不同；按 ModelKey 缓存会把首个环节的 System/Budget/Tools/
// Reconcile 焊死给后续环节（核盘缺陷）。Loop 装配零连接类资源，每环节一个
// 成本可忽略；Model 适配器对象（EinoModel）仍是链级复用，无浪费。同环节的
// 重试/内重试命中同一 Loop（spec 恒同）。并发装配竞态：双检缓存，后来者
// 收编先到者（同一存储面/同一 Observer，行为等价），多余实例的观测转发
// 当场 detach。
func (e *Engine) loopFor(_ context.Context, sessionID string, spec SessionSpec) (*agentloop.Loop, error) {
	e.mu.Lock()
	loop, ok := e.loops[sessionID]
	e.mu.Unlock()
	if ok {
		return loop, nil
	}
	// 事件面：有持久化面走 DurablePublisher 两步路径（逐事件持久+即时广播，
	// 流式不塌批）；无（内存形态缺省）=裸总线只广播。
	bus := eventbus.New()
	var emitter agentloop.Emitter
	if evs := e.provider.Events(); evs != nil {
		emitter = durableEmitter{p: eventbus.NewDurablePublisher(bus, evs)}
	}
	// 环节级 Observer 单点分派：一个环节一个转发，Bind 出口按 sessionID 过滤。
	detach := observe.Attach(context.Background(), bus, e.dispatchSink())
	pipe, err := pipeline.New(e.provider.Effects(), e.ttlOr(), spec.Tools)
	if err != nil {
		detach()
		return nil, errors.Wrapf(err, "runtimeface: 工具管线装配失败 session=%s model_key=%s", sessionID, spec.ModelKey)
	}
	loop, err = agentloop.New(agentloop.Config{
		Model:     NewEinoModelWith(spec.Model, spec.ModelOptions),
		Tools:     pipe,
		Store:     e.store,
		Emitter:   emitter,
		Bus:       bus,
		Budget:    spec.Budget,
		System:    spec.System,
		Journal:   e.journal,
		Reconcile: spec.Reconcile,
	})
	if err != nil {
		detach()
		return nil, errors.Wrapf(err, "runtimeface: agentloop 装配失败 session=%s model_key=%s", sessionID, spec.ModelKey)
	}
	e.mu.Lock()
	if existing, exists := e.loops[sessionID]; exists {
		e.mu.Unlock()
		detach() // 双检收编：先到者已在册（共享同一存储面），后来者多余，当场收尾
		return existing, nil
	}
	e.loops[sessionID] = loop
	e.detaches[sessionID] = detach
	e.mu.Unlock()
	return loop, nil
}

// Approve 落审批决策并续跑挂起中的会话（中断 → 恢复的统一接缝）。
//
// loops[sessionID] 直查：未登记（环节已收尾——Unbind 摘行——或引擎重启）⇒
// 报错不猜，环节已收尾或引擎重启后需走宿主恢复面（同 ID 再 Session 复位
// 登记后再 Approve）。
func (e *Engine) Approve(ctx context.Context, sessionID, callID string, approved bool) (*agentloop.Result, error) {
	e.mu.Lock()
	loop, hasLoop := e.loops[sessionID]
	modelKey := e.sessions[sessionID] // 缺键取零值——仅作报错元数据
	e.mu.Unlock()
	if !hasLoop || loop == nil {
		return nil, errors.Newf("runtimeface: 环节未登记无法审批（环节已收尾或引擎重启后需走宿主恢复面复位锚点后重试） session=%s model_key=%s call=%s",
			sessionID, modelKey, callID)
	}
	res, err := loop.Approve(ctx, sessionID, callID, approved)
	if err != nil {
		return nil, errors.Wrap(err, "runtimeface: 审批续跑失败", "session", sessionID, "call", callID)
	}
	return res, nil
}

// Status 读会话当前状态（投影自已落库快照，不解释语义）。会话从未执行
// （无快照）返回 Exists=false 的零值——常态不是异常。
func (e *Engine) Status(ctx context.Context, sessionID string) (statusView, error) {
	snap, err := e.store.Load(ctx, sessionID)
	if errors.Is(err, checkpoint.ErrNotFound) {
		return statusView{}, nil
	}
	if err != nil {
		return statusView{}, errors.Wrap(err, "runtimeface: 读会话快照失败", "session", sessionID)
	}
	return statusView{Exists: true, Status: snap.Status, Seq: snap.Seq}, nil
}

// statusView 会话状态读数（投影自已落库的 checkpoint 快照；形状与上游
// runtime.SessionStatus 同名同义，改道后落本包）。状态的真相在 kernel 判据
// 面（快照 Status 词表 + 终态分类），本结构只搬运不解释、只读不写——不另造
// 第二套状态机。
type statusView struct {
	// Exists 是否已有快照（false = 本会话从未执行过，不是错误）。
	Exists bool
	// Status contract 状态词表（running / waiting_approval / succeeded /
	// failed / timed_out …）；Exists=false 时为空串。
	Status string
	// Seq 最后一次提交的快照序号（执行推进的证据；Exists=false 时为 0）。
	Seq uint64
}

// Events 引擎事件持久化面（宿主回放/对账读；内存形态恒 nil=只广播）。
func (e *Engine) Events() eventbus.Store { return e.provider.Events() }

// Close 收尾：逐环节摘除观测转发（detach 内含 unsubscribe+join；与在途 Run
// 的竞态由 agentloop 自身语义兜——Loop 无 Close，存储面归宿主注入不重复
// 释放）。幂等——重复 Close（含与在途 Session 竞态）不重复释放，返回 nil。
func (e *Engine) Close() error {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return nil
	}
	e.closed = true
	detaches := make([]func(), 0, len(e.detaches))
	for _, d := range e.detaches {
		detaches = append(detaches, d)
	}
	e.loops = map[string]*agentloop.Loop{}
	e.detaches = map[string]func(){}
	e.binds = map[string]observe.Sink{}
	e.sessions = map[string]string{}
	e.mu.Unlock()
	for _, d := range detaches {
		d()
	}
	return nil
}
