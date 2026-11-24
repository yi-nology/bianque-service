package runtimeface

import (
	"context"
	"time"

	einomodel "github.com/cloudwego/eino/components/model"

	"github.com/oekit/pkg/errors"

	"github.com/yi-nology/goagent-kernel/contract"
	"github.com/yi-nology/goagent-kernel/roundguard"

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
	// 全新会话的语义一致）。
	SessionID string
	// Emitter 事件发射面（面2，批669）：宿主把 agentloop 事件映射到自己的
	// 观测词表（bianque 侧=agentrun.Event 同形事件 + usage 归因）。nil =
	// 零事件面（agentloop 也不挂 OnDelta ⇒ 模型整段接收，无流式开销）。
	Emitter agentloop.Emitter
	// ModelOptions 每次模型调用的 per-call eino Option（批670 parity：思考档
	// extra_body 透传缝——agentrun 路径 cfg.ModelOptions 的等价面）。nil=零注入。
	ModelOptions []einomodel.Option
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
// 事件面经 Emitter 透传（宿主侧映射到观测词表+usage 归因）、预算=MaxRounds。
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
	pipe, err := pipeline.New(mem.Effects(), time.Minute, spec.Tools)
	if err != nil {
		return res, errors.Wrap(err, "runtimeface: 建工具管线失败")
	}
	loop, err := agentloop.New(agentloop.Config{
		Model:   NewEinoModelWith(spec.Model, spec.ModelOptions),
		Tools:   pipe,
		Store:   mem.Checkpoints(),
		Budget:  roundguard.Budget{MaxRounds: spec.MaxRounds},
		System:  spec.System,
		Emitter: spec.Emitter,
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
