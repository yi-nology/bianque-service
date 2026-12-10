package wfengine

import (
	"context"

	ekiterrors "github.com/oekit/pkg/errors"

	"github.com/yi-nology/goagent-runtime/workflow"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

// Binder 图 → 执行入口的装配面。
//
// 本包**不 import goagent-runtime/runtime 包**：facade 顶层链
// storage/sqlitestore（modernc sqlite 驱动注册），与宿主自身的 sqlite 驱动
// （如 glebarez）在同一进程会「sql.Register called twice」panic（宿主实录）。
// 宿主直装 workflow 子包即可满足本接口（storage.NewMem + workflow.New +
// workflow.NewRunOwner 的内存分支与 facade 同构）；*runtime.Workflow 也满足
// （经薄适配器包一层，测试示例见 runner_test）。
type Binder interface {
	Bind(graph *workflow.Graph) (App, error)
}

// App 一次 Bind 的执行入口：Runner 只消费 Run（只读巡检子集无人工闸）。
// runtime.WorkflowApp 与 workflow.RunOwner 均满足。
type App interface {
	Run(ctx context.Context, runID string, input workflow.Values) (*workflow.Result, error)
}

// Runner 只读工作流的执行入口：Binder（存储/所有权装配）+ 编译 + 执行。
//
// 所有权：Binder 装配的 RunOwner 默认开启（runtime#172）——同一 runID 的
// 并发入口拿不到所有权返回 workflow.ErrRunTaken（迁移接线时由调度层决定
// 重试/提示语义，本包不吞可判错误）。
type Runner struct {
	binder Binder
	deps   Deps
}

// NewRunner 装配执行入口（装配期校验，fail fast）。
func NewRunner(binder Binder, deps Deps) (*Runner, error) {
	if binder == nil {
		return nil, ekiterrors.New("wfengine: 缺执行面装配（nil Binder = 没有可用的存储/所有权）")
	}
	if deps.Agent == nil && deps.Tool == nil {
		return nil, ekiterrors.New("wfengine: Agent 与 Tool 执行体至少注入一个（零执行体 = 图必然失败）")
	}
	return &Runner{binder: binder, deps: deps}, nil
}

// Run 执行（或续跑）一条只读工作流。
//
// runID 是 runtime 运行身份，由调度层给出（建议与会话/链运行身份对齐，
// 便于快照与断点续跑定位）；input 是链根输入（{{input}} 渲染源）。
// 返回的 *workflow.Result 在错误路径也可能非 nil（挂起/失败读面）——
// 调用方应按 Result 读面呈现，错误只作判据。
func (r *Runner) Run(ctx context.Context, runID string, def agents.ChainDef, input string) (*workflow.Result, error) {
	if runID == "" {
		return nil, ekiterrors.New("wfengine: runID 不能为空（所有权与快照都按它定位）")
	}
	g, err := Compile(def, r.deps)
	if err != nil {
		return nil, err
	}
	app, err := r.binder.Bind(g)
	if err != nil {
		return nil, ekiterrors.Wrapf(err, "wfengine: 装配执行入口失败（工作流 %q）", def.Slug)
	}
	return app.Run(ctx, runID, workflow.Values{"input": workflow.String(input)})
}

// Classify 迁移名单入口：报告工作流是否可路由到本引擎（调度层路由判据）。
//
// 与 ReadOnly 同源（ReadOnly 是编译期复核，Classify 是路由期判定——两道
// 判定同一实现，避免名单与编译器漂移）。
func Classify(def agents.ChainDef) (bool, string) {
	return ReadOnly(def)
}
