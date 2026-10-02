// inventory 执行内核：section 选择与批处理执行（inventory 四工具共用），及
// get_system_inventory 的结果后处理（systemDerived）。
//
// 错误形态钉点：本工具簇不抛协议异常，全部以裸 dict `{"error": "..."}` 经
// result.Marshal 返回。错误串契约：invalid section / no commands matched /
// check_host / SSH 错误透传（远程拨号失败另补外层外壳，见 execBatch）。
package askops

import (
	"fmt"
	"slices"
	"strings"

	"git.enjoye.top/enjoydream/bianque/tools/platform"
	"git.enjoye.top/enjoydream/bianque/tools/result"
	"git.enjoye.top/enjoydream/bianque/tools/sshx"
)

// execTimeout 单命令预算（秒）。
const execTimeout = 30

// errPayload 裸错误 dict——注意不是 terminal 三信封（result.Err）。
type errPayload struct {
	Error string `json:"error"`
}

// marshalStr 便捷包装：result.Marshal（ensure_ascii=False 对齐，不转义 HTML）。
func marshalStr(v any) string { return result.Marshal(v) }

// errText 裸错误 dict 的 JSON 文本。
func errText(msg string) string { return marshalStr(errPayload{Error: msg}) }

// isLocalFn / dialFn 可注入钩子（默认 sshx 真实现），测试隔离本机判定与真实拨号。
var (
	isLocalFn = sshx.IsLocal
	dialFn    = sshx.Dial
)

// execBatch 生产执行器：is_local 判定 → 本地 BatchLocal / 远程 Dial+Batch（连接
// 每工具新建即关；Session/连接池归 terminalx）。
//
// 错误外壳钉点：连接失败的可观察串恒为 "SSH batch to %s failed: SSH connect
// to ... 超时/失败..."（外层包装在 Dial 分支补齐）；连接后的批量执行失败由
// sshx.Batch 自带单层外壳；定界符碰撞错误无外壳——三态与消费方约定一一对应。
func execBatch(host string, cmds []string) ([]string, error) {
	if isLocalFn(host) {
		return sshx.BatchLocal(host, cmds, execTimeout), nil
	}
	// 定界符每批随机：固定常量可被命令输出撞车（splitBatchOut 碰撞即整批报
	// "results unreliable"），随机化后碰撞概率归零（与 scriptx/sysprobe 同源）
	delim, derr := sshx.RandomDelimiter()
	if derr != nil {
		return nil, derr
	}
	conn, err := dialFn(host, execTimeout)
	if err != nil {
		return nil, fmt.Errorf("SSH batch to %s failed: %v", host, err)
	}
	defer func() { _ = conn.Close() }()
	return conn.Batch(host, cmds, execTimeout, delim)
}

// execBatchFn 执行器槽位（可注入，测试假执行）；默认指向生产 execBatch。
var execBatchFn = execBatch

// selectCmds section 选择：为空或 strip+lower 后为 "all" → 全量（剔除 optIn
// 冷门项）；具体合法 section → wanted 交集（保序，opt_in 项按需索取）。
// ok=false 表示 section 非法（含纯空白——空白不视同 all），调用方回 invalid
// section 错误。
func selectCmds(cmds []cmdEntry, sections map[string][]string, section string, optIn map[string]bool) (sel []cmdEntry, ok bool) {
	if section == "" || strings.ToLower(strings.TrimSpace(section)) == "all" {
		for _, e := range cmds {
			if !optIn[e.Key] {
				sel = append(sel, e)
			}
		}
		return sel, true
	}
	wanted, known := sections[strings.ToLower(strings.TrimSpace(section))]
	if !known {
		return nil, false
	}
	set := make(map[string]bool, len(wanted))
	for _, k := range wanted {
		set[k] = true
	}
	for _, e := range cmds {
		if set[e.Key] {
			sel = append(sel, e)
		}
	}
	return sel, true
}

// invalidSectionMsg 非法 section 错误串契约形态：
// `invalid section '<x>'; valid: ['a', 'b'] or 'all'`（单引号 repr + 排序列表，
// 消费方是 LLM 的错误文案面；Go 的 %q/%v 输出不等价，经 errQuote/errList 渲染）。
func invalidSectionMsg(section string, sections map[string][]string) string {
	keys := make([]string, 0, len(sections))
	for k := range sections {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return fmt.Sprintf("invalid section %s; valid: %s or 'all'", errQuote(section), errList(keys))
}

// errList 字符串切片的单引号列表形态：['a', 'b']（错误串契约，见 invalidSectionMsg）。
func errList(items []string) string {
	quoted := make([]string, len(items))
	for i, s := range items {
		quoted[i] = errQuote(s)
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}

// errQuote 错误串契约的单引号 repr 子集：默认单引号；含 ' 且不含 " 时改双引号；
// 两者皆有回单引号并转义 '。入参是短 token，控制字符/反斜杠转义不处理（协议外
// 输入按原样拒绝即可）。
func errQuote(s string) string {
	switch {
	case strings.Contains(s, "'") && !strings.Contains(s, `"`):
		return `"` + s + `"`
	case strings.Contains(s, "'") && strings.Contains(s, `"`):
		return "'" + strings.ReplaceAll(s, "'", `\'`) + "'"
	default:
		return "'" + s + "'"
	}
}

// runSelected 执行选择集：空选择 → {"error": "no commands matched"}；
// 执行失败 → {"error": err}（批超时路径内核带回的部分输出按键并入——已执行
// 命令的结果照常可用）；成功 → key→stdout 映射（以 sel/outs 较短者为准）。
func runSelected(host string, sel []cmdEntry) map[string]string {
	if len(sel) == 0 {
		return map[string]string{"error": "no commands matched"}
	}
	cmds := make([]string, len(sel))
	for i, e := range sel {
		cmds[i] = e.Cmd
	}
	outs, err := execBatchFn(host, cmds)
	if err != nil {
		out := map[string]string{"error": err.Error()}
		// 部分输出仅批超时路径存在（其余错误 outs 恒 nil），直接按序并入
		for i := 0; i < min(len(sel), len(outs)); i++ {
			out[sel[i].Key] = outs[i]
		}
		return out
	}
	out := make(map[string]string, len(sel))
	for i := 0; i < min(len(sel), len(outs)); i++ {
		out[sel[i].Key] = outs[i]
	}
	return out
}

// systemDerived get_system_inventory 后处理：
// system_type 恒随 os_version 键存在与否（与 section 无关）；platform 键仅在
// ParseOSRelease 非 nil 时加（嵌套结构化画像）。原始键值原样保留。
func systemDerived(inv map[string]string) map[string]any {
	payload := make(map[string]any, len(inv)+2)
	for k, v := range inv {
		payload[k] = v
	}
	if v, ok := inv["os_version"]; ok {
		payload["system_type"] = platform.DetectSystemType(v)
	}
	if v, ok := inv["os_release"]; ok {
		if p := platform.ParseOSRelease(v); p != nil {
			payload["platform"] = p
		}
	}
	return payload
}
