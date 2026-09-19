// inventory 执行内核：ask-ops tools.py 的 _select/_run_selected（:70-97）与
// get_system_inventory 结果后处理（:228-235）的 Go 等价物，inventory 四工具共用。
//
// 错误形态钉点：本工具簇不抛协议异常，全部以裸 dict `{"error": "..."}` 经
// result.Marshal 返回（FastMCP 对 Python 异常才置 isError；本簇 Python 无异常
// 路径）。错误串逐字节：invalid section / no commands matched / check_host /
// SSH 错误透传（远程拨号失败另补 Python 外层外壳，见 execBatch）。
package askops

import (
	"fmt"
	"slices"
	"strings"

	"git.enjoye.top/enjoydream/bianque/tools/platform"
	"git.enjoye.top/enjoydream/bianque/tools/result"
	"git.enjoye.top/enjoydream/bianque/tools/sshx"
)

// execTimeout 单命令预算（秒）：Python 各 handler ssh_exec_batch(host, cmds, 30)。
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
// 每工具新建即关，Python 每次新建 SSHClient 同构；Session/连接池归后续 terminalx）。
//
// 错误外壳钉点：Python ssh_exec_batch 的连接 raise 在 try 块内（common.py:344-346），
// 被 except（:352-354）二次包装——可观察串为 "SSH batch to %s failed: SSH connect
// to ... 超时/失败..."。连接后的批量执行失败 sshx.Batch 已带同款单层外壳（Python
// 该 raise 在 except 分支内，不再被同层捕获）、定界符碰撞 raise 在 try/finally 外
// 无外壳——三态一一对应，此处只补 Dial 分支缺的外层包装。
func execBatch(host string, cmds []string) ([]string, error) {
	if isLocalFn(host) {
		return sshx.BatchLocal(host, cmds, execTimeout), nil
	}
	conn, err := dialFn(host, execTimeout)
	if err != nil {
		return nil, fmt.Errorf("SSH batch to %s failed: %v", host, err)
	}
	defer func() { _ = conn.Close() }()
	return conn.Batch(host, cmds, execTimeout, sshx.BatchDelim)
}

// execBatchFn 执行器槽位（可注入，测试假执行）；默认指向生产 execBatch。
var execBatchFn = execBatch

// selectCmds Python _select 等价：section 为空或 strip+lower 后为 "all" → 全量
// （剔除 optIn 冷门项）；具体合法 section → wanted 交集（保序，opt_in 项按需
// 索取）。ok=false 表示 section 非法（含纯空白——Python truthy 字符串不因
// strip 变空而走全量），调用方回 invalid section 错误。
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

// invalidSectionMsg 非法 section 错误串（Python f-string 逐字节）：
// `invalid section {section!r}; valid: {sorted(sections)} or 'all'`。
// Python 的 !r 与 list repr 都是单引号形态，Go 的 %q/%v 不等价——经
// pyQuote/pyList 手工渲染。
func invalidSectionMsg(section string, sections map[string][]string) string {
	keys := make([]string, 0, len(sections))
	for k := range sections {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return fmt.Sprintf("invalid section %s; valid: %s or 'all'", pyQuote(section), pyList(keys))
}

// pyList 把字符串切片渲染成 Python list repr 形态：['a', 'b']（f-string 对
// list 输出 `, ` 分隔的单引号列表）。
func pyList(items []string) string {
	quoted := make([]string, len(items))
	for i, s := range items {
		quoted[i] = pyQuote(s)
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}

// pyQuote Python repr 的字符串子集：默认单引号；含 ' 且不含 " 时改双引号；
// 两者皆有回单引号并转义 '。section 为短 token，控制字符/反斜杠转义不在钉点
// 范围（Python repr 会转义，本侧不处理——非法 section 注入控制字符属协议外输入）。
func pyQuote(s string) string {
	switch {
	case strings.Contains(s, "'") && !strings.Contains(s, `"`):
		return `"` + s + `"`
	case strings.Contains(s, "'") && strings.Contains(s, `"`):
		return "'" + strings.ReplaceAll(s, "'", `\'`) + "'"
	default:
		return "'" + s + "'"
	}
}

// runSelected Python _run_selected 等价：空选择 → {"error": "no commands matched"}
// （防 zip(*[]) 崩溃的守卫同构）；执行失败 → {"error": err}；成功 → key→stdout
// 有序映射（zip 截断语义：以 sel/outs 较短者为准）。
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
		return map[string]string{"error": err.Error()}
	}
	out := make(map[string]string, len(sel))
	for i := 0; i < min(len(sel), len(outs)); i++ {
		out[sel[i].Key] = outs[i]
	}
	return out
}

// systemDerived get_system_inventory 后处理（Python tools.py:228-235 逐条）：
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
