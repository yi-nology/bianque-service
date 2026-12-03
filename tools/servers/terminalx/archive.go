// 目标主机文件改动归档 · 写侧接线（批次四百五十五，阶段六）。
//
// ⭐ 格式与读写都在 `tools/workspacearchive`（单方拥有，避免写读两侧各定义一份
// JSON 结构 ⇒ 字段一改读侧静默列不出条目）。本文件只做**接线**：
// 写操作前捕获改前内容 → 交给该包落盘。
//
// ⭐ 旧内容**不进 tool result**（LLM 上下文零污染）——落盘只给控制台算 diff 用。
package terminalx

import (
	"fmt"

	"git.enjoye.top/enjoydream/bianque/tools/workspacearchive"
)

// metaSessionID 请求 meta 里的会话 id 键（与 internal/mcpclient.MetaSessionID 同值；
// 引擎在 tools_plane.go 注入，terminalx 侧按 com.bianque/ 前缀读取）。
const metaSessionID = "com.bianque/session_id"

// CaptureBeforeWrite 在**写操作之前**捕获改前内容并落盘。
//
// ⭐ 一次往返就同时拿到「内容」与「是否过大」：`head -c (max+1)` ——
// 读到的字节数 > max ⇒ 文件比上限大（只留标记）；≤ max ⇒ 拿到的就是全文。
// （不直接 `cat` 是因为大文件会把整份内容灌进内存。）
//
// ⭐ 竞态说明：读旧与写新是**两次远端执行**，中间存在窗口；同一会话内的写操作
// 由 Agent 串行发起，窗口内被他人改写的概率极低。若将来出现并发写同一路径，
// 需改为「同一条远端命令内先备份再写」（代价：备份落在远端机上，扁鹊侧读不到）。
func CaptureBeforeWrite(host, path, qpath, sessionID string) {
	if !workspacearchive.Enabled() || sessionID == "" {
		return // 归档未启用（root 未注入）或无会话归属 ⇒ 不归档
	}
	res, err := Dispatch(host, fmt.Sprintf("head -c %d %s", workspacearchive.MaxBytes+1, qpath), 20, "")
	if err != nil {
		// 读不到（文件不存在 / 是目录 / 不可读）⇒ 无旧内容，不归档。
		return
	}
	out := []byte(res.Stdout)
	if len(out) > workspacearchive.MaxBytes {
		workspacearchive.Write(workspacearchive.Root(), sessionID, host, path, nil, true)
		return
	}
	workspacearchive.Write(workspacearchive.Root(), sessionID, host, path, out, false)
}
