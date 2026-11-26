package runtimeface

import (
	"context"
	"time"

	einomodel "github.com/cloudwego/eino/components/model"

	"github.com/oekit/pkg/errors"

	"github.com/oagentkit/agent/roundguard"
	"github.com/yi-nology/goagent-kernel/contract"
	"github.com/yi-nology/goagent-kernel/invocation"
	"github.com/yi-nology/goagent-kernel/sideeffect"

	"github.com/yi-nology/goagent-runtime/agentloop"
	"github.com/yi-nology/goagent-runtime/pipeline"
	"github.com/yi-nology/goagent-runtime/storage"
)

// LoopSpec 一次 loop 路径运行的装配入参。
type LoopSpec struct {
	// Model eino 模型面（经 EinoModel 适配进 agentloop）。
	Model einomodel.BaseChatModel
	// System 系统提示（与 agentrun 路径的 Instruction 同一字符串——装配面单源，
	// 身份守卫/掩码在 Run 里已过，loop 不再二次处理）。
	System string
	// Tools 已转换的 pipeline 工具面（含装饰后的执行体）。
	Tools []pipeline.Tool
	// MaxRounds 模型调用轮次上限，必须 >0（0/负=装配错误，调用方先判再回落
	// ——零值在 roundguard 语义里是「不限」，环节会 runaway）。
	MaxRounds int
	// SessionID 恢复锚点。每次 RunLoop 新建内存 checkpoint ⇒ 同一 ID 不跨
	// 调用携带历史（协议重试的第二次调用=全新尝试，与 agentrun 每次 Run
	// 全新会话的语义一致）。同一 ID 同时也是账本作用域（Journal 非 nil 时）：
	// 同一环节的重试共用一个账本，跨环节互不可见（见 runner.invocationScope）。
	SessionID string
	// Emitter 事件发射面（面2，批669）：宿主把 agentloop 事件映射到自己的
	// 观测词表（bianque 侧=agentrun.Event 同形事件 + usage 归因）。nil =
	// 零事件面（agentloop 也不挂 OnDelta ⇒ 模型整段接收，无流式开销）。
	Emitter agentloop.Emitter
	// ModelOptions 每次模型调用的 per-call eino Option（批670 parity：思考档
	// extra_body 透传缝——agentrun 路径 cfg.ModelOptions 的等价面）。nil=零注入。
	ModelOptions []einomodel.Option
	// Journal 工具调用账本（批691，kernel invocation.Store 契约）。nil=不落账本，
	// 行为与旧版逐字一致。
	//
	// 装上它，循环获得「失败/崩溃后按账本续跑」的能力：执行外部工具**之前**
	// 把调用身份（callID + 工具名 + 参数摘要）落到持久账本；恢复时按账本续跑
	// （applied 回填结果不重做、executing/uncertain 交对账不盲重试、planned
	// 才执行），**不再问模型要那次调用**——模型重新生成会换 callID，幂等键跟
	// 着变，同一业务动作就可能被再施加一遍（账本补的就是这段）。
	//
	// 账本作用域 = SessionID（bianque 侧传「会话#环节」，见 runner 的
	// invocationScope）：同一环节的重试共用一个账本，跨环节互不可见。
	Journal invocation.Store
	// Effects 持久副作用闸（批694，kernel sideeffect.Store 契约）。nil=沿用
	// **内存** effect store（单次运行自足，旧行为逐字不变）。
	//
	// 装上它，工具管线获得「至多施加一次」的跨进程判据面：执行意图与资源栅栏
	// 落库（执行前登记、完成后释放），进程死在「施加成功、记账之前」时，下一次
	// 同一 Key 的 Acquire 会看到那条未裁决的意图 ⇒ 转未知态（先对账），**不再
	// 重新授予执行权**。与 Journal 配对才闭合崩溃窗口：账本保调用身份跨进程
	// 存活，闸保施加至多一次。
	//
	// 租约 TTL 仍为 1 分钟（与内存形态一致）：loop 内的工具调用是**串行**的，
	// 同一资源不会在本次调用返回前被他人抢走——长工具跑过 TTL 也不影响自己的
	// Complete（带外校验只看令牌/持有者，不看到期）。TTL 只在崩溃后续跑时起
	// 作用：意图过期 ⇒ 转未知态（先对账，不盲重试）。
	Effects sideeffect.Store
	// Reconcile 账目对账裁决缝（批703，runtime v0.7.0 的 agentloop 新缝）：恢复
	// 路径遇 uncertain 账目时由宿主裁决「确实已生效（回填不重做）」还是
	// 「未生效（放行重做）」。nil = 上游缺省（uncertain 标记收口，不猜）。
	//
	// bianque 落法（批695 Safe 语义下沉）：**只在本步骤工具集纯只读时装**
	// （判据单源 stepToolsetMutating）——只读工具重做不可能重复副作用；
	// 含变更类步骤不装（loop 的 Reconcile 缝没有 skip 出口，装了反而把
	// 「uncertain 收口」升级成「整轮失败」=倒退）。
	Reconcile func(ctx context.Context, sessionID string, e invocation.Entry) (invocation.State, []byte, error)
}

// LoopResult loop 路径一次收口的观测结果（OnAgentLoop 回调与测试断言的数据源）。
// Final 仅在 err==nil 且 Status=succeeded 时有效。
type LoopResult struct {
	Status    string
	Rounds    int
	ToolCalls int
	Final     string
}

// RunLoop 用 agentloop 执行一个无钩子 LLM 环节（面1b，批668；面2 事件面批669）。
//
// 装配：内存 checkpoint（单次运行自足，进程内零持久化——步骤级恢复锚点
// 仍归 bianque 自己的事件/环节机制，两族并存=批656 判据①消解的落法）、
// 事件面经 Emitter 透传（宿主侧映射到观测词表+usage 归因）、预算=MaxRounds、
// 账本面经 spec.Journal 透传（批691）。
//
// 账本与 checkpoint 补的不是同一段：checkpoint 保「本轮对话历史走到哪」，
// 账本保「这次工具调用是谁、跨进程还在」——所以 checkpoint 依旧是内存，
// 账本才是持久面（装账本不改快照节奏：nil 时行为与旧版逐字一致）。
//
// 面2 后余量（如实记）：模型瞬态错误的**内重试**归宿主侧（runner 的 run
// 闭包复刻 agentrun WithRetry 语义——变更类工具守卫+attempt_retry 留痕），
// 不在 loop 层做；审批闸接线归面3。
func RunLoop(ctx context.Context, spec LoopSpec, query string) (LoopResult, error) {
	var res LoopResult
	if spec.MaxRounds <= 0 {
		return res, errors.New("runtimeface: MaxRounds 必须 >0（零值=不限会 runaway）")
	}
	mem := storage.NewMem()
	effects := mem.Effects()
	if spec.Effects != nil {
		effects = spec.Effects
	}
	pipe, err := pipeline.New(effects, time.Minute, spec.Tools)
	if err != nil {
		return res, errors.Wrap(err, "runtimeface: 建工具管线失败")
	}
	loop, err := agentloop.New(agentloop.Config{
		Model:     NewEinoModelWith(spec.Model, spec.ModelOptions),
		Tools:     pipe,
		Store:     mem.Checkpoints(),
		Budget:    roundguard.Budget{MaxRounds: spec.MaxRounds},
		System:    spec.System,
		Emitter:   spec.Emitter,
		Journal:   spec.Journal,
		Reconcile: spec.Reconcile,
	})
	if err != nil {
		return res, errors.Wrap(err, "runtimeface: 装配 agentloop 失败")
	}
	out, err := loop.Run(ctx, spec.SessionID, query)
	if out != nil {
		res.Status, res.Rounds, res.ToolCalls, res.Final = out.Status, out.Rounds, out.ToolCalls, out.Final
	}
	if err != nil {
		return res, errors.Wrap(err, "runtimeface: agentloop 运行失败")
	}
	if out.Status != contract.StatusSucceeded {
		return res, errors.Newf("runtimeface: agentloop 未成功（status=%s rounds=%d uncertain=%v）",
			out.Status, out.Rounds, out.Uncertain)
	}
	return res, nil
}
