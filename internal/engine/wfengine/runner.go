package wfengine

import (
	"context"
	"fmt"

	"github.com/yi-nology/goagent-runtime/runtime"
	"github.com/yi-nology/goagent-runtime/workflow"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

// Runner 只读链的执行入口：runtime Workflow Facade（存储三形态 / 事件 /
// 执行所有权一次装对）+ 编译 + 执行。
//
// 所有权：facade 的 RunOwner 默认开启（#172/#182）——同一 runID 的并发
// 入口拿不到所有权返回 workflow.ErrRunTaken（迁移接线时由调度层决定
// 重试/提示语义，本包不吞可判错误）。
type Runner struct {
	facade *runtime.Workflow
	deps   Deps
}

// NewRunner 装配执行入口（装配期校验，fail fast）。
func NewRunner(facade *runtime.Workflow, deps Deps) (*Runner, error) {
	if facade == nil {
		return nil, fmt.Errorf("wfengine: 缺 workflow facade（nil = 没有可执行的存储/事件/所有权装配）")
	}
	if deps.Agent == nil && deps.Tool == nil {
		return nil, fmt.Errorf("wfengine: Agent 与 Tool 执行体至少注入一个（零执行体 = 图必然失败）")
	}
	return &Runner{facade: facade, deps: deps}, nil
}

// Run 执行（或续跑）一条只读链。
//
// runID 是 runtime 运行身份，由调度层给出（建议与会话/链运行 ID 对齐，
// 便于快照与断点续跑定位）；input 是链根输入（{{input}} 渲染源）。
// 返回的 *workflow.Result 在错误路径也可能非 nil（挂起/失败读面）——
// 调用方应按 Result 读面呈现，错误只作判据。
func (r *Runner) Run(ctx context.Context, runID string, def agents.ChainDef, input string) (*workflow.Result, error) {
	if runID == "" {
		return nil, fmt.Errorf("wfengine: runID 不能为空（所有权与快照都按它定位）")
	}
	g, err := Compile(def, r.deps)
	if err != nil {
		return nil, err
	}
	app, err := r.facade.Bind(g)
	if err != nil {
		return nil, fmt.Errorf("wfengine: 装配执行入口失败（链 %q）: %w", def.Slug, err)
	}
	return app.Run(ctx, runID, workflow.Values{"input": workflow.String(input)})
}

// Classify 迁移名单入口：报告链定义是否可路由到本引擎（调度层路由判据）。
//
// 与 ReadOnly 同源（ReadOnly 是编译期复核，Classify 是路由期判定——两道
// 判定同一实现，避免名单与编译器漂移）。
func Classify(def agents.ChainDef) (bool, string) {
	return ReadOnly(def)
}
