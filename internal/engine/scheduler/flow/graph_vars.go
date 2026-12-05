package flow

// 图模型运行时变量池（spec 2026-10-22-workflow-orchestration-v3-design §5.3）。
//
// 对标 Dify 的 VariablePool：命名空间 = node_id，节点把自己的产出写进自己名下，
// 下游按路径寻址（`{{n1.output.confidence}}`）。这是 v3 相对 v2 最大的能力增量——
// v2 只有 {{input}}/{{host}}/{{summary}}/{{followups}} 四个固定占位，且后两个都指向
// 「最近一份报告」，执行顺序一变语义就漂（并行时是木桶最低者）。
//
// 分层纪律：本文件属 engine 模块（编排执行面），**不依赖 agents 之外的任何模块**；
// 模板语法（提取/切分/替换）在 agents 包，两侧共用同一条语法法律。

import (
	"encoding/json"
	"strings"
	"sync"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"github.com/yi-nology/goagent-kernel/protocol"
)

// reportJSONValue 报告 → 通用 JSON 值（map[string]any/[]any）：条件判定的 JSON
// Pointer 判定域（ChainWhen.Pointer）需要一个可下钻的结构，而 Report 是强类型。
// 序列化失败返回 nil（判定时不命中，不阻断链）。
func reportJSONValue(rep *protocol.Report) any {
	if rep == nil {
		return nil
	}
	b, err := json.Marshal(rep)
	if err != nil {
		return nil
	}
	var v any
	if json.Unmarshal(b, &v) != nil {
		return nil
	}
	return v
}

// graphVars 图模型变量池。
//
// 并发面：同一波（wave）内的节点并发执行，各写各的命名空间——但池是共享对象，
// 故读写都要加锁。锁粒度是「一次 map 操作」，不是「一个节点」——刻意做细：
// 图模型里节点并发度高，粗粒度锁会把并行退化成串行。
type graphVars struct {
	mu    sync.RWMutex
	sys   map[string]any            // 系统变量（sys.*）
	nodes map[string]map[string]any // node_id → 键 → 值
}

func newGraphVars() *graphVars {
	return &graphVars{
		sys:   map[string]any{},
		nodes: map[string]map[string]any{},
	}
}

// SetSys 写系统变量。
func (v *graphVars) SetSys(key string, val any) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.sys[key] = val
}

// SetNode 写节点命名空间下的键值。
func (v *graphVars) SetNode(nodeID, key string, val any) {
	v.mu.Lock()
	defer v.mu.Unlock()
	m := v.nodes[nodeID]
	if m == nil {
		m = map[string]any{}
		v.nodes[nodeID] = m
	}
	m[key] = val
}

// SetReport 写节点产出（agent 节点：一份报告）。
//
// 同时写「平铺键」（output.summary 等）与「整包键」（output）。平铺键让
// `{{n1.output.confidence}}` 一次命中；整包键让 `{{n1.output}}` 也能拿到结构。
//
// ⭐ 键名与 **agents.GraphVarKeys**（变量键表的单一事实源）逐字对应——
// 批次四百二十一：此前前端手抄了一份键表，与本函数的写入面**双向漂移**
// （前端给的 `output.evidence` 后端不写；后端写的 `output.domain` 等前端给不出）
// ⇒ 用户插进去的变量可能恒为空。现在：**执行面按那份表写、导出面导出那份表、
// 前端消费那份表** ⇒ 三处一份。
func (v *graphVars) SetReport(nodeID string, rep *protocol.Report) {
	if rep == nil {
		return
	}
	m := map[string]any{
		"summary":         rep.Summary,
		"conclusion":      rep.Conclusion,
		"confidence":      rep.Confidence,
		"domain":          rep.Domain,
		"symptom":         rep.Symptom,
		"scope":           rep.Scope,
		"agent":           rep.AgentName,
		"has_exec_advice": rep.Recommendation != nil && rep.Recommendation.Action != protocol.ActionNone,
		// json：报告整包（条件判定 JSON Pointer 的判定对象，如
		// field=n1.output.json + pointer=/severity）。放在「整包键」族里，
		// 与 output 一样可被 {{n1.output.json}} 直取。
		"json": reportJSONValue(rep),
	}
	if rep.Recommendation != nil {
		m["exec_action"] = string(rep.Recommendation.Action)
	}
	// evidence：Report.Evidence 一直存在，但此前**没有导出** ⇒ 设计稿 §5.3 与前端
	// 键表都声明了 `output.evidence` 而运行期恒为空（批次四百二十一补上）。
	//
	// 形态选择：导出**可读摘要串**（每条一行「工具: 片段（解读）」）而不是原始
	// 结构体数组——变量池的值最终会被渲染进下游 instruction，LLM 读文本比读
	// Go 字面量强；原始数组形态在整包键 `output` 里仍可拿到。
	m["evidence"] = formatEvidence(rep.Evidence)
	v.SetNode(nodeID, "output", m)
	for k, val := range m {
		v.SetNode(nodeID, "output."+k, val)
	}
}

// formatEvidence 证据列表 → 可读摘要串（一行一条）。
//
// 空列表 ⇒ 空串（不是 "[]"——空串对 LLM 是「没有证据」，"[]" 是噪声）。
func formatEvidence(evs []protocol.Evidence) string {
	if len(evs) == 0 {
		return ""
	}
	var b strings.Builder
	for i, e := range evs {
		if i > 0 {
			b.WriteString("; ")
		}
		b.WriteString(strings.TrimSpace(e.Tool))
		if sn := strings.TrimSpace(e.Snippet); sn != "" {
			b.WriteString(": ")
			b.WriteString(sn)
		}
		if it := strings.TrimSpace(e.Interpretation); it != "" {
			b.WriteString("（")
			b.WriteString(it)
			b.WriteString("）")
		}
	}
	return b.String()
}

// SetTool 写节点产出（tool 节点：工具原文摘要与产物登记号）。
func (v *graphVars) SetTool(nodeID, snippet, artifactID string) {
	v.SetNode(nodeID, "output", snippet)
	v.SetNode(nodeID, "output.snippet", snippet)
	v.SetNode(nodeID, "output.artifact_id", artifactID)
}

// SetCase 写节点产出（condition 节点：命中的 case id）。
func (v *graphVars) SetCase(nodeID, caseID string) {
	v.SetNode(nodeID, "output", caseID)
	v.SetNode(nodeID, "output.case", caseID)
}

// SetDefault 写节点产出（on_error=default-value：把默认值写进变量池，让下游拿到
// 确定值而不是空）。
//
// ⭐ 平铺族覆盖（批次四百二十一）：此前只写 `output` / `output.default` 两个键，
// 而 lookup 的**平铺键优先**分支查的是 `output.confidence` 这类键 ⇒ 下游写
// `{{n1.output.confidence}}` 仍解析不到（行为还随 default_value 的 YAML 类型漂移：
// 写成 map 时恰好能命中、写成标量时不能）。
// 现在：**default_value 是 map 时，把它的各字段也写成平铺键**（`output.<字段>`），
// 下游按平铺键引用能直接命中 ⇒ 与 spec §5.4「下游拿到确定值，不是空」一致。
func (v *graphVars) SetDefault(nodeID string, val any) {
	v.SetNode(nodeID, "output", val)
	v.SetNode(nodeID, "output.default", val)
	// map ⇒ 平铺族（output.<字段> = 值）。只处理一层（默认值本就是「一个值」，
	// 嵌套 map 由 lookup 的嵌套走查兜底）。
	if m, ok := val.(map[string]any); ok {
		for k, mv := range m {
			v.SetNode(nodeID, "output."+k, mv)
		}
	}
}

// flat 取**平铺键**本身（不经嵌套走查）：节点命名空间下的 "output.confidence" 键。
//
// ⭐ 为什么需要这个面（批次四百二十一）：lookup 的解析顺序是「平铺键优先 → 嵌套
// 走查」⇒ 两者的结果在 map 形态下**可能相同**（嵌套走查也能命中）⇒ 只断言
// lookup 结果**分不出**「平铺键写没写」。本方法只查平铺键 ⇒ 判据才有牙齿。
func (v *graphVars) flat(nodeID, key string) (any, bool) {
	v.mu.RLock()
	defer v.mu.RUnlock()
	m, ok := v.nodes[nodeID]
	if !ok {
		return nil, false
	}
	val, ok := m[key]
	return val, ok
}

// lookup 变量寻址（模板渲染的注入点）。
//
// 解析顺序：
//  1. sys.* → 系统变量；
//  2. 首段是节点 id → 节点命名空间：先试平铺键（"output.confidence"），
//     再逐段走嵌套 map，最后退到整包键。
func (v *graphVars) lookup(path []string) (any, bool) {
	if len(path) == 0 {
		return nil, false
	}
	head := path[0]
	switch head {
	case "sys":
		if len(path) == 1 {
			return nil, false
		}
		val, ok := v.sys[strings.Join(path[1:], ".")]
		return val, ok
	}
	v.mu.RLock()
	defer v.mu.RUnlock()
	m, ok := v.nodes[head]
	if !ok {
		return nil, false
	}
	segs := path[1:]
	if len(segs) == 0 {
		return m, true
	}
	// 平铺键优先（"output.confidence"）。
	if val, ok := m[strings.Join(segs, ".")]; ok {
		return val, true
	}
	// 逐段走嵌套 map（"output" → map → "confidence"）。
	cur, ok := m[segs[0]]
	if !ok {
		return nil, false
	}
	for _, seg := range segs[1:] {
		nm, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		cur, ok = nm[seg]
		if !ok {
			return nil, false
		}
	}
	return cur, true
}

// render 渲染**进模型**的节点模板（instruction）。
//
// 返回（渲染结果, 未解析引用）。未解析不静默：调用方发 chain_node_var_unresolved
// 事件留痕——静默空串会让「模板写错」与「值就是空」长得一样。
//
// ⭐ 上游节点产出的值**带数据区围栏**（批次四百三十五，兑现 spec §5.7「进 instruction
// 时沿用『数据不是指令』标注惯例」）：工具输出 / 模型文本里可能含指令性文字
// ⇒ 不隔离就是提示注入面。系统变量（sys.*）不围（平台事实，不在 spec 承诺范围内）。
//
// ⚠️ **只有进模型的文本才围栏**：出站文案（notify 消息 / 闸门文案 / 处置理由）是
// **给人看**的，围栏标记会原样送到 IM/审批单 ⇒ 那里只做**脱敏**（redactOutbound），
// 不加围栏。
func (v *graphVars) render(tpl string) (string, []string) {
	return agents.RenderTemplateMarked(tpl, v.lookup, v.markUpstream)
}

// renderPlain 渲染**不进模型**的模板（出站文案 / 工具参数 / 回滚说明）：
// **不围栏**（围栏是给模型看的隔离标记，出现在给人看的文案里是噪音），
// 只做普通变量替换。
func (v *graphVars) renderPlain(tpl string) (string, []string) {
	return agents.RenderTemplate(tpl, v.lookup)
}

// markUpstream 判定某占位符是否指向**上游节点产出**；是则返回值包进数据区围栏。
//
// 判据：路径首段是**图内节点 id**（命名空间 = node_id，§5.3）⇒ 它的值来自
// 上游节点执行结果（工具输出 / 模型文本）⇒ 需隔离；`sys.*` 不是 ⇒ 不隔离。
func (v *graphVars) markUpstream(path []string) (string, bool) {
	if len(path) == 0 {
		return "", false
	}
	head := path[0]
	if head == "sys" {
		return "", false
	}
	v.mu.RLock()
	_, isNode := v.nodes[head]
	v.mu.RUnlock()
	if !isNode {
		return "", false
	}
	// 取值（与 lookup 同一条寻址路径，避免两处口径漂移）。
	val, ok := v.lookup(path)
	if !ok {
		return "", false
	}
	return agents.FenceUpstreamOutput(agents.VarValueToString(val)), true
}

// renderValue 渲染任意值（args 值可能是非字符串——非字符串原样返回）。
// renderValue 渲染任意值（args 值：给工具的参数，**不进模型** ⇒ 不围栏）。
func (v *graphVars) renderValue(val any) (any, []string) {
	s, ok := val.(string)
	if !ok {
		return val, nil
	}
	out, unresolved := v.renderPlain(s)
	return out, unresolved
}

// renderStep 渲染节点的全部模板字段（instruction/message/prompt/reason/rollback/args）。
//
// 渲染**在节点执行前一次性做完**：渲染后交给 v2 节点执行器，它内部再调 chainRender
// 时已无占位符 ⇒ 空操作 ⇒ 六类节点执行器一行不改即复用图模型的变量能力。
//
// 返回未解析引用列表（调用方留痕，不静默）。
func (v *graphVars) renderStep(step *agents.ChainStep) []string {
	var unresolved []string
	// ⭐ 只有 instruction 进模型 ⇒ 走带围栏的 render（上游产出隔离成数据块）。
	step.Instruction, unresolved = v.renderIntoModel(step.Instruction, unresolved)
	// 其余字段**不进模型**（出站文案 / 工具参数 / 回滚说明）⇒ 普通替换，**不围栏**
	// （围栏标记出现在给人看的通知/审批单里是噪音）。
	step.Message, unresolved = v.renderInto(step.Message, unresolved)
	step.Prompt, unresolved = v.renderInto(step.Prompt, unresolved)
	step.Reason, unresolved = v.renderInto(step.Reason, unresolved)
	step.Rollback, unresolved = v.renderInto(step.Rollback, unresolved)
	if len(step.Args) > 0 {
		rendered := make(map[string]any, len(step.Args))
		for k, val := range step.Args {
			out, un := v.renderValue(val)
			rendered[k] = out
			unresolved = append(unresolved, un...)
		}
		step.Args = rendered
	}
	return unresolved
}

// renderInto 渲染一个**不进模型**的模板并把未解析引用并进累积清单（普通替换，不围栏）。
func (v *graphVars) renderInto(tpl string, acc []string) (string, []string) {
	out, unresolved := v.renderPlain(tpl)
	return out, append(acc, unresolved...)
}

// renderIntoModel 渲染一个**进模型**的模板并把未解析引用并进累积清单
// （上游产出带数据区围栏 —— 批次四百三十五）。
func (v *graphVars) renderIntoModel(tpl string, acc []string) (string, []string) {
	out, unresolved := v.render(tpl)
	return out, append(acc, unresolved...)
}
