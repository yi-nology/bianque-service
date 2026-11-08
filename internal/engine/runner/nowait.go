// 路由角色阻塞等待闸（方案 §5.4：noWait guard）——**工具层拒绝，不写进提示词**。
//
// 为什么必须在工具层：本仓已多次证明提示词约束会被绕过（模型自由裁量 + 上游包
// prompt 单源在 hub，改一处不保证生效）。而这里要拦的不是「危险操作」而是
// **拿整轮对话换一个不会更快的结果**——判定只需要参数，不需要理解意图。
//
// 判据面是**参数形态**，不是工具名清单：
//
//   - 命令文本里的 sleep（键 >commandKeys）≥ sleepMax（缺省 1s）；
//   - 工具的 timeout 参数 > timeoutMax（缺省 30s）；
//   - 等待参数 wait / wait_seconds > 5s、wait_ms > 5000ms。
//
// 为什么按参数名而不是工具名：工具名清单会漂移（新增一个 shell 类 server 就漏），
// 而「怎么让一个调用阻塞」这件事是参数形态决定的。本仓现状：68 个注册工具里
// 带 command 参数的是 terminalx 族（shell_execute / ssh_execute /
// run_*_command(s)），带 timeout 参数的同样是 terminalx 族。
//
// 诚实记账（勿重复评估）：方案点名的「>5s 的 job 等待」在本仓**没有落点**——
// 全仓注册工具名盘点（mcp.NewTool）里没有 wait/poll/job 型工具，故该轴只按
// 参数名声明（wait/wait_seconds/wait_ms），今日无生产调用方。刻意**不**建一张
// 「等待类工具名」空表：空表就是死声明，而参数轴在同一个判定核里，将来真出现
// 等待类工具时它自动覆盖（前提是该工具把等待时长叫这几个名字之一）。
//
// 为什么拒绝是**文本观察**而不是 error：与 mcpkit 的 errorAsObservation 同一取舍
// （AGENTS.md 已定案：业务失败冒泡会让 LLM 失去自纠机会）。闸返回一句人话拒绝，
// 模型看得到、能当场改参数；返回 error 则会把它变成一次「工具坏了」。
package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/cloudwego/eino/components/tool"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

// 阻塞等待闸的缺省阈值（常量而非配置：这是「路由角色不该等」的属性，不是站点偏好）。
const (
	// defaultNoWaitSleepMax 命令文本里允许的最大 sleep：亚秒级节流（重试打散）放行，
	// ≥1s 的 sleep 在路由角色里就是纯阻塞。
	defaultNoWaitSleepMax = time.Second
	// defaultNoWaitTimeoutMax 工具 timeout 参数上限（方案要求 >30s 拒）。
	defaultNoWaitTimeoutMax = 30 * time.Second
	// defaultNoWaitWaitMax 等待类参数上限（方案要求 >5s 拒）。
	defaultNoWaitWaitMax = 5 * time.Second
)

// noWaitCommandKeys 命令文本参数名（值按 shell 命令解析 sleep）。
var noWaitCommandKeys = map[string]bool{
	"command": true, "cmd": true, "script": true, "shell": true,
}

// noWaitTimeoutKeys 超时参数名（秒）。
var noWaitTimeoutKeys = map[string]bool{"timeout": true, "timeout_seconds": true}

// noWaitWaitKeys 等待参数名（秒）。
var noWaitWaitKeys = map[string]bool{"wait": true, "wait_seconds": true}

// noWaitWaitMSKeys 等待参数名（毫秒）。
var noWaitWaitMSKeys = map[string]bool{"wait_ms": true}

// noWaitSleepRe 命令文本里的 sleep 时长（裸数字=秒；单单位 s/m/h/d）。
// 前置 \b 让 my_sleep / sleeping 不命中——判据只认真正的 sleep 命令。
var noWaitSleepRe = regexp.MustCompile(`(?:^|[^0-9A-Za-z_])sleep[[:space:]]+([0-9]+(?:[.][0-9]+)?)([smhd]?)`)

// noWaitLimits 闸的阈值集合（零值=取缺省；单测注入小阈值用）。
type noWaitLimits struct {
	sleepMax   time.Duration
	timeoutMax time.Duration
	waitMax    time.Duration
}

// withDefaults 零值回落缺省。
func (l noWaitLimits) withDefaults() noWaitLimits {
	if l.sleepMax <= 0 {
		l.sleepMax = defaultNoWaitSleepMax
	}
	if l.timeoutMax <= 0 {
		l.timeoutMax = defaultNoWaitTimeoutMax
	}
	if l.waitMax <= 0 {
		l.waitMax = defaultNoWaitWaitMax
	}
	return l
}

// noWaitHit 一次被判定的阻塞等待（Kind/Param/Value 进事件载荷与拒绝文案）。
type noWaitHit struct {
	Kind  string // sleep | timeout | wait
	Param string // 命中的参数名
	Value string // 人话值（如 "sleep 60"、"timeout=300s"）
}

// detectNoWait 阻塞等待判定（纯函数；无命中/参数不可解析 ⇒ 放行）。
//
// 参数不可解析时放行是刻意的：那个调用本来就会被工具自己报参数错误，
// 闸在这里再拒一次只会把「参数写错了」变成「被平台拦了」，掩盖真实原因。
func detectNoWait(argsJSON string, limits noWaitLimits) (noWaitHit, bool) {
	if strings.TrimSpace(argsJSON) == "" {
		return noWaitHit{}, false
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(argsJSON), &m); err != nil {
		return noWaitHit{}, false
	}
	l := limits.withDefaults()
	for k, v := range m {
		if noWaitCommandKeys[k] {
			s, ok := v.(string)
			if !ok {
				continue
			}
			if d, text, ok := longestSleep(s); ok && d >= l.sleepMax {
				return noWaitHit{Kind: "sleep", Param: k, Value: text}, true
			}
			continue
		}
		sec, ok := secondsOf(v)
		if !ok {
			continue
		}
		switch {
		case noWaitTimeoutKeys[k] && sec > l.timeoutMax.Seconds():
			return noWaitHit{Kind: "timeout", Param: k, Value: fmt.Sprintf("%s=%gs", k, sec)}, true
		case noWaitWaitKeys[k] && sec > l.waitMax.Seconds():
			return noWaitHit{Kind: "wait", Param: k, Value: fmt.Sprintf("%s=%gs", k, sec)}, true
		case noWaitWaitMSKeys[k] && sec > l.waitMax.Seconds()*1000:
			return noWaitHit{Kind: "wait", Param: k, Value: fmt.Sprintf("%s=%gms", k, sec)}, true
		}
	}
	return noWaitHit{}, false
}

// longestSleep 命令文本里最长的 sleep 时长（同时给出人话原文，如 "sleep 60"）。
func longestSleep(cmd string) (time.Duration, string, bool) {
	var best time.Duration
	var text string
	for _, mt := range noWaitSleepRe.FindAllStringSubmatch(cmd, -1) {
		if len(mt) < 3 {
			continue
		}
		num, err := strconv.ParseFloat(mt[1], 64)
		if err != nil || num <= 0 {
			continue
		}
		d := time.Duration(num * float64(time.Second))
		switch mt[2] {
		case "m":
			d = time.Duration(num * float64(time.Minute))
		case "h":
			d = time.Duration(num * float64(time.Hour))
		case "d":
			d = time.Duration(num * 24 * float64(time.Hour))
		}
		if d > best {
			// 人话值自己拼：mt[0] 含前导分隔符（正则用 [^0-9A-Za-z_] 而非 \b 收左界），
			// 直接截原文会把 ";sleep 60" 里的分号带进事件载荷。
			best, text = d, "sleep "+mt[1]+mt[2]
		}
	}
	return best, text, best > 0
}

// secondsOf 参数值折算成秒（JSON 数字/字符串数字；其它类型不算数值）。
func secondsOf(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(n), 64)
		return f, err == nil
	}
	return 0, false
}

// noWaitTool 阻塞等待闸装饰器：命中即回人话拒绝（不调用内层，不产生副作用）。
//
// 位置是**最外层**：拒绝必须发生在审计门与超时之前——被拒的调用既没有执行，
// 就不该留一条「已受审执行的变更类调用」，也不该占满一个超时名额。
type noWaitTool struct {
	name      string
	limits    noWaitLimits
	onBlocked func(toolName string, hit noWaitHit)
	tool.InvokableTool
}

func (t noWaitTool) InvokableRun(ctx context.Context, args string, opts ...tool.Option) (string, error) {
	if hit, ok := detectNoWait(args, t.limits); ok {
		if t.onBlocked != nil {
			t.onBlocked(t.name, hit)
		}
		return noWaitRefusalText(t.name, hit), nil
	}
	return t.InvokableTool.InvokableRun(ctx, args, opts...)
}

// noWaitRefusalText 拒绝文案（模型可见，必须给出可执行的替代动作）。
//
// 正文用原生字符串（反引号）：它的换行是真换行，读起来就是模型看到的样子；
// 写成拼接 + 转义时，一次误改就会把换行丢成一行，而拒绝文案是模型唯一的
// 纠错依据——可读性在这里是功能面，不是风格。
func noWaitRefusalText(toolName string, hit noWaitHit) string {
	return "【被拒：路由角色不阻塞等待（平台执行层，非提示词约定）】" +
		toolName + " 的 " + hit.Value + " 属于阻塞等待：" +
		`路由角色（主会话/编排器）一旦等下去，整轮对话就被卡住，而诊断报告与子任务结果会自动送到。

可用的替代做法：
1) 立即返回并说明「已提交，结果会自动送达」，不要把等待写进本轮；
2) 需要确认状态就单次查询（如 run_status 类工具），不要 sleep 后重试；
3) 确需等待的业务检查交给执行链步骤（专家角色不受本闸限制）。`
}

// WithNoWaitGuard 注入阻塞等待闸与留痕回调（方案 §5.4）。
//
// 阈值不外露成参数：它们是「路由角色不该等」的属性而不是站点偏好（见上方常量段）。
// emit 为 nil 时**只拒不留痕**——闸的职责是拒，留痕是观测面，两者互不依赖。
// 回调签名只给字符串（noWaitHit 不外露），组合根因此不必 import 判定核的类型。
func (r *Runner) WithNoWaitGuard(emit func(req RunRequest, toolName, kind, param, value string)) *Runner {
	r.noWaitLimits = noWaitLimits{}.withDefaults()
	r.noWaitEmitter = func(req RunRequest, toolName string, hit noWaitHit) {
		if emit != nil {
			emit(req, toolName, hit.Kind, hit.Param, hit.Value)
		}
	}
	return r
}

// withNoWaitLimits 阈值注入（单测用；生产走 WithNoWaitGuard 的缺省值）。
func (r *Runner) withNoWaitLimits(l noWaitLimits) *Runner {
	r.noWaitLimits = l.withDefaults()
	return r
}

// applyNoWait 给整表套闸（MCP 工具与内置工具同一处——工具面出口只有这一个）。
// 非路由角色原样返回：专家在变更/采集流程里 sleep 是正当的（等重启生效），
// 按 slug 收窄是本闸唯一的作用域判据，不叠加任何「猜意图」的启发式。
func (r *Runner) applyNoWait(req RunRequest, tools []tool.BaseTool) []tool.BaseTool {
	if !agents.IsRoutingSlug(req.AgentSlug) {
		return tools
	}
	limits := r.noWaitLimits.withDefaults()
	out := make([]tool.BaseTool, len(tools))
	for i, t := range tools {
		if it, ok := t.(tool.InvokableTool); ok {
			out[i] = noWaitTool{
				name: toolName(t), limits: limits,
				onBlocked: func(toolName string, hit noWaitHit) {
					if r.noWaitEmitter != nil {
						r.noWaitEmitter(req, toolName, hit)
					}
				},
				InvokableTool: it,
			}
			continue
		}
		out[i] = t
	}
	return out
}

// finishTools 工具面出口唯一收口：身份守卫（内建工具）→ 阻塞等待闸（最外层）。
// 三处 return 都走这里，避免「新增一层包装只改了两处」这类漏包（本仓实弹形态）。
func (r *Runner) finishTools(req RunRequest, tools []tool.BaseTool) []tool.BaseTool {
	return r.applyNoWait(req, r.applyGuard(req, tools))
}
