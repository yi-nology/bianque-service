package flow

// wf_bridge.go —— 只读巡检工作流迁移接线（M1）：runtime Workflow 引擎路由。
//
// # 路由判据
//
// 开关 = conf `chain.wf_engine`（经 contract.Deps.ChainWFEngine 传入）：
// 缺省/off = 既有图执行器；readonly = 只读子集经 wfengine 执行；其余值按
// off 处理并留日志。只读子集判定 = wfengine.ReadOnly（与编译期同一实现）。
//
// **路由在 RunPackChain 入口一次定死**：运行中不回落 legacy——回落等于把同一
// 条链在两套引擎里再跑一遍（同任务禁双写，PHASE2_PLAN §1A 红线）。
//
// # 语义等价（与 legacy 图执行器同一实现，不写第二套）
//
//   - **渲染**：wfengine 把指令模板原样交回本桥，由 `graphVars.renderIntoModel`
//     渲染——上游产出进模型前做**数据块围栏隔离**（防提示注入），与 legacy
//     graph 执行器同一实现（此前首版在 wfengine 内直填会丢掉围栏，安全面回归）；
//     工具参数走同一变量池的非围栏渲染（args 不进模型）。
//   - **条件**：Case 与边级 When 的求值 = legacy `evalGraphEdgeWhen` 同源
//     （graphVars.lookup 支持 sys.* 与任意节点命名空间 + JSON Pointer +
//     CompareGraphValue；无点路径走 evalChainWhen 四域）。
//   - **变量池回填**：agent 成功 → `vars.SetReport`；tool 非占位 →
//     `vars.SetTool(..., artifactID)`；condition 定案 → `vars.SetCase` +
//     chain_node condition 事件（画布高亮）——与 legacy graph_exec 各分支逐条对应。
//   - **节点执行体**：复用既有 runAgentNode / runToolNode（事件留痕、降级占位、
//     工件视野、指标一行不改）。
//
// # 并发
//
// st（NextSeq/Append/Last）非并发安全；graphVars 自带锁。M1 在调度侧用一把
// run 级互斥串行化节点执行（并行消解随 st 并发化在后续切片放开）。
//
// # 边界（M1 明说）
//
//   - 存储 = 进程内 memory（重启即失快照；只读链可安全重跑）。持久化形态待
//     配置面就绪后接（MySQL 无现成 kernel StoreCAS 适配器，另立切片）。
//   - 断点续跑走 runtime 快照（runID=会话+链+根输入摘要）；bq_chain_resume
//     锚点在本路径不写也不读（两套续跑不交叉）。

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"

	"github.com/oekit/pkg/encoding"
	"github.com/yi-nology/goagent-kernel/checkpoint"
	"github.com/yi-nology/goagent-runtime/storage"
	"github.com/yi-nology/goagent-runtime/workflow"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/adjudicate"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/engine/wfengine"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// wfOwnershipTTL 单次控制面入口的所有权租约（与 runtime facade 缺省同量纲：
// 5 分钟 = 数倍于只读链单入口预期时长）。
const wfOwnershipTTL = 5 * time.Minute

// routeWF 判定是否走 runtime Workflow 引擎（纯函数，便于单测）。
func routeWF(mode string, ch *agents.ChainDef) bool {
	if strings.TrimSpace(strings.ToLower(mode)) != "readonly" {
		return false
	}
	if ch == nil || !ch.IsGraph() {
		return false
	}
	ok, _ := wfengine.ReadOnly(*ch)
	return ok
}

// wfRunID 运行身份：会话 + 链 + 根输入摘要（同链同输入续跑；换输入=新运行）。
func wfRunID(sess *model.Session, ch *agents.ChainDef, rawInput string) string {
	return sess.SessionID + "|" + ch.Slug + "|" + encoding.Sha256Hex([]byte(rawInput))[:16]
}

// wfMemBinder 进程内（memory）执行入口装配。
//
// ⚠️ 不 import goagent-runtime/runtime 包：facade 顶层链 storage/sqlitestore
// （modernc sqlite 驱动注册），与 bianque 自身的 glebarez sqlite 在同一进程
// 会「sql.Register called twice」panic（批714 实录）。这里直装 workflow 子包，
// 装配面与 facade 的内存分支同构：内存快照存储 + 所有权闸（RunOwner 串行化）。
type wfMemBinder struct {
	store checkpoint.StoreCAS
	gate  workflow.RunGate
	ttl   time.Duration
}

// Bind 图 → 执行入口（Engine + RunOwner；RunOwner.Run 签名即 wfengine.App）。
func (b *wfMemBinder) Bind(g *workflow.Graph) (wfengine.App, error) {
	eng, err := workflow.New(workflow.Config{Store: b.store}, g)
	if err != nil {
		return nil, ekiterrors.Wrap(err, "wfengine: 装配执行器失败")
	}
	owner, err := workflow.NewRunOwner(eng, b.gate, workflow.RunOwnerOptions{TTL: b.ttl})
	if err != nil {
		return nil, ekiterrors.Wrap(err, "wfengine: 装配所有权闸失败")
	}
	return owner, nil
}

// wfBinderLazy binder 懒装配（Engine 生命周期内复用同一份存储/闸）。
//
// 存储形态 = conf `chain.wf_store`（经 Deps.ChainWFStore）：
//   - ""/memory（缺省）：进程内（重启失快照，只读链可安全重跑）；
//   - mysql：宿主主库持久快照（repo.WFStore 实现 kernel StoreCAS）——跨重启
//     续跑；所有权闸仍为进程内（多副本独占待 Board 面，M1 单副本假设）。
//
// DB 缺失 + mysql 形态 = 装配期响亮失败（不静默回落内存——那会把「以为已
// 持久化」变成最坏的静默降级）。
func (e *Engine) wfBinderLazy(d *contract.Deps) (wfengine.Binder, error) {
	e.wfOnce.Do(func() {
		gate, err := workflow.MemoryRunGate("bianque-flow")
		if err != nil {
			e.wfErr = ekiterrors.Wrap(err, "wfengine: 装配内存所有权闸失败")
			return
		}
		b := &wfMemBinder{gate: gate, ttl: wfOwnershipTTL}
		switch strings.TrimSpace(strings.ToLower(d.ChainWFStore)) {
		case "mysql":
			if d.DB == nil {
				e.wfErr = ekiterrors.New("wfengine: wf_store=mysql 但宿主未给 DB（静默回落内存会把「以为已持久化」变成最坏的静默降级）")
				return
			}
			// 复用批714 的 kernel StoreCAS GORM 实现（bq_engine_snapshot，
			// 条件更新 CAS/ErrStaleSeq/ErrNotFound 判据同一份，不另写第二套）。
			b.store = repo.NewEngineSnapshotStore(d.DB)
		default: // ""/memory
			b.store = storage.NewMem().Checkpoints()
		}
		e.wfBinderV = b
	})
	return e.wfBinderV, e.wfErr
}

// execChain 执行引擎路由：读一次开关与只读判定，选引擎后不再改主意。
func (e *Engine) execChain(ctx context.Context, sess *model.Session, topID *uint64,
	ch *agents.ChainDef, st *contract.ChainRunState, rawInput string) error {
	mode := ""
	if d := e.c.Deps(); d != nil {
		mode = d.ChainWFEngine
	}
	if routeWF(mode, ch) {
		return e.execChainViaWF(ctx, sess, topID, ch, st, rawInput)
	}
	if strings.TrimSpace(strings.ToLower(mode)) == "readonly" && ch != nil {
		if ok, why := wfengine.ReadOnly(*ch); !ok {
			e.c.LogWarn("wfengine: 链 %s 不在只读子集（%s），走既有图执行器", ch.Slug, why)
		}
	}
	return e.execGraph(ctx, sess, topID, ch, st)
}

// execChainViaWF 经 runtime Workflow 执行只读链。
func (e *Engine) execChainViaWF(ctx context.Context, sess *model.Session, topID *uint64,
	ch *agents.ChainDef, st *contract.ChainRunState, rawInput string) error {
	d := e.c.Deps()
	binder, err := e.wfBinderLazy(d)
	if err != nil {
		return err
	}
	runner, err := wfengine.NewRunner(binder, e.wfDeps(sess, topID, st, ch))
	if err != nil {
		return err
	}
	runID := wfRunID(sess, ch, rawInput)
	res, err := runner.Run(ctx, runID, *ch, st.Input)
	if err != nil {
		e.c.Logf("wfengine: 链 %s 执行失败（run=%s）: %v", ch.Slug, runID, err)
		return err
	}
	e.c.Logf("wfengine: 链 %s 完成（run=%s status=%s steps=%d）", ch.Slug, runID, res.Status, len(res.Steps))
	return nil
}

// wfDeps 一次运行的执行体绑定：变量池/渲染/求值全部复用 legacy 同一实现，
// wfengine 只做图调度（见包注释「语义等价」）。
//
// 并发面（迁移 M1 并行放开）：st 的写入口（NextSeq/Append）已在契约层加锁，
// artifacts 视野与条件判定域读面走 ChainView()/LastReport() 快照访问器；
// graphVars 自带锁 ⇒ 并行波次真正跑满，不再需要 run 级互斥。
func (e *Engine) wfDeps(sess *model.Session, topID *uint64, st *contract.ChainRunState, ch *agents.ChainDef) wfengine.Deps {
	vars := newGraphVars()
	// 系统变量与 legacy execGraphWith 同源（graph_exec.go:274-282）。
	vars.SetSys("input", st.Input)
	vars.SetSys("host", sess.Host)
	vars.SetSys("session_id", sess.SessionID)
	vars.SetSys("chain", ch.Slug)
	vars.SetSys("now", time.Now().Format(time.RFC3339))

	return wfengine.Deps{
		Agent: func(ctx context.Context, nodeID, slug, instruction string) (string, error) {
			step := agents.ChainStep{Type: agents.GraphNodeAgent, Agent: slug, Instruction: instruction}
			rep, err := e.runAgentNode(ctx, sess, topID, st, step, nodeID, st.ChainView(), "链步骤失败")
			if err != nil {
				return "", err
			}
			if rep != nil {
				vars.SetReport(nodeID, rep) // 变量池回填（与 legacy graph agent 分支同）
			}
			return marshalWFReport(rep)
		},
		Tool: func(ctx context.Context, nodeID, tool string, args map[string]any) (map[string]any, error) {
			step := agents.ChainStep{Type: agents.GraphNodeTool, Tool: tool, Args: args}
			rep, artifactID, err := e.runToolNode(ctx, sess, topID, st, step, nodeID)
			if err != nil {
				return nil, err
			}
			if rep != nil && !adjudicate.IsPlaceholder(*rep) {
				vars.SetTool(nodeID, rep.Conclusion, artifactID) // 与 legacy graph tool 分支同
			}
			return reportToMap(rep)
		},
		Cond: func(_ context.Context, when agents.ChainWhen, _ workflow.Input) (bool, error) {
			return evalWFWhenVars(vars, st, when), nil
		},
		Render: func(nodeID, tpl string, _ workflow.Input) string {
			// 进模型面：围栏隔离（防提示注入）——legacy 同一实现。
			out, _ := vars.renderIntoModel(tpl, nil)
			return out
		},
		RenderArgs: func(_ string, args map[string]any, _ workflow.Input) map[string]any {
			return renderWFArgs(vars, args)
		},
		OnCondition: func(ctx context.Context, nodeID, port string) {
			vars.SetCase(nodeID, port)
			// 画布按 node_id 高亮：与 legacy graph condition 分支同一事件。
			e.pubChainNode(sess, st, nodeID, "condition", "succeeded", map[string]any{"branch": port})
		},
	}
}

// renderWFArgs 工具参数渲染（非围栏；args 不进模型——与 legacy renderStep 的
// args 口径一致：renderInto 普通替换）。
func renderWFArgs(vars *graphVars, args map[string]any) map[string]any {
	if args == nil {
		return nil
	}
	out := make(map[string]any, len(args))
	for k, v := range args {
		out[k] = renderWFArgValue(vars, v)
	}
	return out
}

func renderWFArgValue(vars *graphVars, v any) any {
	switch t := v.(type) {
	case string:
		out, _ := vars.renderInto(t, nil)
		return out
	case map[string]any:
		m := make(map[string]any, len(t))
		for k, x := range t {
			m[k] = renderWFArgValue(vars, x)
		}
		return m
	case []any:
		s := make([]any, len(t))
		for i, x := range t {
			s[i] = renderWFArgValue(vars, x)
		}
		return s
	default:
		return v
	}
}

// evalWFWhenVars 条件求值 = legacy evalGraphEdgeWhen 同源：变量路径走
// graphVars.lookup（支持 sys.* 与任意节点命名空间），否则走 evalChainWhen
// 四域（report/confidence/has_exec_advice/keyword）。
func evalWFWhenVars(vars *graphVars, st *contract.ChainRunState, when agents.ChainWhen) bool {
	if strings.Contains(when.Field, ".") {
		got, ok := vars.lookup(strings.Split(when.Field, "."))
		if !ok {
			return false
		}
		if when.Pointer != "" {
			got, ok = agents.ResolveJSONPointer(got, when.Pointer)
			if !ok {
				return false
			}
		}
		return agents.CompareGraphValue(when.Op, got, when.Value)
	}
	return evalChainWhen(when, st.Input, st.LastReport())
}

// marshalWFReport 报告 → 节点输出文本（下游变量/条件按 JSON 下钻）。
func marshalWFReport(rep any) (string, error) {
	if rep == nil {
		return "{}", nil
	}
	b, err := json.Marshal(rep)
	if err != nil {
		return "", ekiterrors.Wrap(err, "wfengine: 报告序列化失败")
	}
	return string(b), nil
}

// reportToMap 报告 → 工具节点输出 map（runtime 侧按字段保真投影）。
func reportToMap(rep any) (map[string]any, error) {
	if rep == nil {
		return map[string]any{}, nil
	}
	b, err := json.Marshal(rep)
	if err != nil {
		return nil, ekiterrors.Wrap(err, "wfengine: 报告序列化失败")
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, ekiterrors.Wrap(err, "wfengine: 报告反序列化失败")
	}
	return m, nil
}
