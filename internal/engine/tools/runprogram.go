// run_program 程序化工具编排（批三百零五，PTC P1 试点，设计档
// docs/PTC_RUNTIME_DESIGN_20261011.md）：模型写一段 JS 程序，进程内 goja VM 执行，
// 程序内经 host.<工具名> 绑定调用本环节已授予工具（能力面=当次运行工具表快照，程序
// 不放大授予面），把归并后的小结果带回上下文——N 轮 ReAct 往返塌缩成 1 轮，原始数据
// 不过模型面。
//
// 与 dispatch_explore 的边界：explore=并行**子任务**（各自带模型推理）；run_program=
// 单环节内**确定性数据加工**（零额外 LLM 调用）——纯推理活不要写程序。
// 授予面=agent.yaml allow 显式声明（内置工具唯一来源纪律）。变更类语义（批三百零七
// P2 定案）：绑定面=工具表快照不过滤变更类——逐笔经同一装饰链过审批闸（confirm 档
// 逐笔提审）；审批等待超过墙钟预算=程序终止+CallLog 已执行步骤留痕（runCtx 断阻塞
// 调用，ptc.Run 头注）——要变更执行时直接调用工具走正常审批流比写进程序更稳。
//
// # 绑定名披露（批次五百八十一）
//
// ptc 把绑定挂在 host.<toolname.Normalize(工具名)> 上（kernel ptc/binding.go），
// 而工具名本身常含 `.`/`-`（MCP 限定名 `ask-ops.run_readonly_commands`）——
// 二者**不相等**。此前描述只写「host.<工具名>」，模型只能自己猜映射，猜错的表现是
// 「工具明明在目录里，程序里却调到不存在的函数」。现描述显式给出规整规则，规则
// 单源=kernel toolname.Normalize（本文件只做文案，不复制实现；漂移由
// runprogram_test.go 的契约用例钉住）。
//
// 失败是结果字段不是异常（ptc 契约）：error/error_kind 进 JSON 回包，不中断轮次
// （同 read_spill 纪律）；返回值超限由装饰链 budgetTool 输出预算+spill 自动治理（不
// 另造面）。ptc_run 明细事件经 ctx 缝 OnRun 回调（诊断大脑/审计账目面）。
package tools

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"

	"github.com/oagentkit/guardx/sandbox"
	"github.com/yi-nology/goagent-kernel/ptc"
)

// runProgramMinLevel run_program 的执行档位下限。
//
// 如实取 LevelProcess：本仓唯一的执行后端是**进程内 goja 解释器**
// （agent-harness 的 ptc.Provider.Level() 亦为 LevelProcess，登记在
// agent-harness 的 architecture-policy.yaml sandbox_providers 段）。
//
// 档位下限写错的方向都是灾难：写成比实际**弱**的值 = 声明说谎
// （声明了强度却跑在更弱的执行面上）；写成比实际**强**的值 = 拒绝执行
// （功能直接不可用）。故此处按后端实际能力如实取值；要更强就把更强的
// 后端注册进登记簿、把这里抬上去——那时登记簿的 Resolve 会自动选它。
const runProgramMinLevel = sandbox.LevelProcess

// RunProgramArgs 入参（schema 自动推导）。
type RunProgramArgs struct {
	Program string `json:"program" jsonschema:"required,description=JavaScript 程序体（async 函数体，顶层 await/return 可用；保守子集：无 fetch/require/fs/setTimeout）。经 host.<标识符>(参数) 调用本环节已授予工具——标识符=工具名规整成 JS 标识符的结果：字母/数字/_/$ 保留，其余字符（- . @ 等）一律变 _ 且开头的非法字符直接略去，数字开头补 _（例 ask-ops.run_readonly_commands → host.ask_ops_run_readonly_commands；全非法字符的名字不可调用）。参数为 JSON 文本或对象（自动序列化），返回为工具输出原文字符串（要结构化请 JSON.parse）；return 值须 JSON 可序列化。适用：多点/多次同类采集后归并计算（对比/汇总/过滤/求极值）；单纯分析推理不要写程序"`
}

// NewRunProgram 构造 run_program 工具。预算=三闸（deadline/绑定调用次数/绑定输出
// 累计字节，ptc.Options ≤0 走缺省）。构造永不失败（装配缺口在调用期如实回包）。
func NewRunProgram(opts ptc.Options) (tool.InvokableTool, error) {
	return utils.InferTool("run_program",
		"程序化工具调用：写一段 JavaScript 程序在沙箱里执行，程序内可调用本环节已授予的全部工具（host.<标识符>，标识符=工具名里的 - . @ 等变 _、开头的非法字符略去、数字开头补 _，例 ask-ops.foo → host.ask_ops_foo），把多次采集归并成一个小结果返回——适合「多主机/多面板取同类指标对比汇总」这类固定重复采集；N 次工具往返塌缩成 1 轮。预算硬限：墙钟超时即中断、绑定调用次数与输出总量有上限（超限=中断留痕，不是惩罚）。程序出错如实回报错误（不影响会话）。返回值保持小（归并后结论/表格），大输出会被输出预算截断。",
		func(ctx context.Context, args RunProgramArgs) (string, error) {
			env := ptc.EnvOf(ctx)
			program := strings.TrimSpace(args.Program)
			if program == "" {
				b, _ := toolFailJSON("缺少 program（JavaScript 程序体）")
				return b, nil
			}
			// 绑定面=当次运行工具表（runner 装配点快照）；run_program 自身排除（防递归
			// 烧预算）；未快照（直调/测试）=空表如实回包不假跑。
			var bindings []ptc.Binding
			for _, e := range env.Table {
				if e.Name == "" || e.Name == "run_program" || e.Run == nil {
					continue
				}
				e := e
				bindings = append(bindings, ptc.Binding{
					Name: e.Name,
					Call: func(ctx context.Context, argsJSON string) (string, error) {
						return e.Run(ctx, argsJSON)
					},
				})
			}
			if len(bindings) == 0 {
				b, _ := toolFailJSON("无可用绑定（本环节工具表未快照或为空），无法执行程序")
				return b, nil
			}
			// 执行走 sandbox 登记簿，不直调 ptc.Run。
			//
			// 为什么：直调 ptc.Run 会**同时**跳过三层强制——档位下限
			// （Registry.Resolve 选不到满足要求的后端就拒绝）、预算可兑现性
			// （兜不住内存的后端不被选中）、以及将来接上的审批门（gatecheck
			// Managed）。声明还在、强制没了，而**门禁全绿**。
			//
			// 这条纪律由 agent-harness/archcheck 的执行路径门禁机械保证
			// （harness-sandbox-execution-path）：本仓裸调用 ptc.Run 会被它报出来。
			reg := sandbox.NewRegistry()
			if rerr := reg.Register(ptcProvider(ctx, bindings, opts)); rerr != nil {
				b, _ := toolFailJSON("执行后端登记失败: %s", rerr.Error())
				return b, nil
			}
			execOutcome, xerr := sandbox.Execute(ctx, reg, runProgramMinLevel, sandbox.Request{
				Program: program,
				Budget: sandbox.Budget{
					WallClock: opts.Timeout,
					MaxCalls:  opts.MaxCalls,
					MaxBytes:  opts.MaxBytes,
				},
			})
			if xerr != nil {
				// 只有「登记簿选不出满足要求的后端」会走到这里——**拒绝执行**，
				// 绝不退回一个弱后端继续跑（降级 = 声明与实际不一致）。
				b, _ := toolFailJSON("执行后端不可用: %s", xerr.Error())
				return b, nil
			}
			res, ok := execOutcome.Detail.(ptc.Result)
			if !ok {
				b, _ := toolFailJSON("执行后端未回传结果")
				return b, nil
			}
			if env.OnRun != nil {
				env.OnRun(res) // ptc_run 明细事件（调用清单/预算余量/中断原因）
			}
			out := map[string]any{
				"ok": res.OK, "calls": res.Calls, "bytes": res.Bytes,
			}
			if res.OK {
				var v any
				_ = json.Unmarshal([]byte(res.Value), &v)
				out["value"] = v
			} else {
				out["error"] = res.Error
				out["error_kind"] = res.ErrorKind
				out["call_log"] = trimCallLog(res.CallLog, 20) // 账目面：程序「洗」大输出也留痕
			}
			b, _ := json.Marshal(out)
			return string(b), nil
		})
}

// trimCallLog 调用清单留痕上限（尾部保留最近 N 次——失败现场的最后几跳最要紧）。
func trimCallLog(log []ptc.CallRecord, keep int) []ptc.CallRecord {
	if len(log) <= keep {
		return log
	}
	return log[len(log)-keep:]
}
