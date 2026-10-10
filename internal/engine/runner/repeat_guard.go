// 同参重复调用 advisory 提醒（批次二百八十八，对标 deepseek-harness
// guard/repeat-tool-reminder）：模型以完全相同参数重复调用同一工具而不推进时，
// 在配置档位（3/5/8 次）把提醒追加到该次结果文本尾部——建议而非强制：从不阻断、
// 从不延迟任何合法重复调用（轮询等待类场景模型可无视提醒继续）。
//
// 口径对齐 dsh：①「相同参数」按 JSON 规范化判定（属性序无关，数组序敏感）；
// ②计数按模型驱动的运行单元隔离——dsh 按 agent 隔离、新用户消息清零，扁鹊的
// 对应粒度=环节运行（每次 Run 新建状态，环节即一次模型驱动执行）；③排除清单
// 工具（todo 族全量替换语义天然重复）。
//
// 通道取舍：dsh 以独立后续消息投递提醒；扁鹊的 ReAct 循环在 agentkit 内部，
// 结果文本追加是模型必然可见的唯一轻量通道——装饰在链最外层（掩码/预算/身份
// 校验之后），提醒文本不进身份校验、不影响 spill 存档（存档是内层原文）。
package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/cloudwego/eino/components/tool"
)

// repeatThresholds 提醒档位（dsh base bundle 缺省同款）：同参第 3/5/8 次各触发一次，
// 档位之间与之后的重复不再提醒（提醒本身也占上下文，密集复读=新的污染）。
var repeatThresholds = []int{3, 5, 8}

// repeatGuardExclude 排除工具（dsh exclude 同意）：todo 族清单工具是全量替换语义，
// 同参重复是合法形态（重放同一清单），提醒只制造噪声。
var repeatGuardExclude = map[string]bool{"todo_plan": true, "todo_read": true}

// repeatState 单次 Run（环节运行）共享的重复计数状态。并发安全：agentrun 可并行
// 发起工具调用（concurrent 档），计数须加锁。
type repeatState struct {
	mu     sync.Mutex
	counts map[string]int
}

func newRepeatState() *repeatState { return &repeatState{counts: map[string]int{}} }

// hit 记一次调用并返回该键的累计次数。
func (s *repeatState) hit(key string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.counts[key]++
	return s.counts[key]
}

// repeatKey 规范化键：工具名 + JSON 参数规范化形态（重序列化令 map 键排序=属性序
// 无关；数组序保留——参数数组次序有语义）。解析失败按原文拼接（宁可多计不可漏计：
// 非 JSON 参数形态下「字面相同」就是「语义相同」的最好近似）。
func repeatKey(name, args string) string {
	var v any
	if json.Unmarshal([]byte(args), &v) == nil {
		if b, err := json.Marshal(v); err == nil {
			return name + "|" + string(b)
		}
	}
	return name + "|" + args
}

// repeatGuardTool advisory 装饰器：透传调用与错误，只在档位命中时追加提醒文本。
type repeatGuardTool struct {
	name  string
	state *repeatState
	tool.InvokableTool
}

// WithRepeatGuard 重复调用提醒装饰（排除清单工具原样返回）。
func WithRepeatGuard(state *repeatState, name string, t tool.InvokableTool) tool.InvokableTool {
	if state == nil || repeatGuardExclude[name] {
		return t
	}
	return repeatGuardTool{name: name, state: state, InvokableTool: t}
}

func (t repeatGuardTool) InvokableRun(ctx context.Context, args string, opts ...tool.Option) (string, error) {
	out, err := t.InvokableTool.InvokableRun(ctx, args, opts...)
	n := t.state.hit(repeatKey(t.name, args))
	for _, th := range repeatThresholds {
		if n == th {
			out += fmt.Sprintf(repeatReminderText, n, t.name)
			break
		}
	}
	return out, err
}

// repeatReminderText 提醒文案（成功与失败结果同文——同参重复失败恰是最典型的循环，
// 失败面更需要提醒；「有意重复可忽略」的豁免句保留轮询类合法场景的自主权）。
const repeatReminderText = "\n\n【重复调用提醒】这是第 %d 次以完全相同的参数调用 %s，结果大概率与上次一致。请先复查上一次的返回，再选择：①更换参数或方法（缩小过滤范围/分页/换工具/换角度）；②基于已有证据收敛，结束探查给出结论。若本次重复是有意设计（如轮询等待状态变化），可忽略此提醒继续。\n"
