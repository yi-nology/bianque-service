// Package selfcheck 提供启动快速自检子命令（selfcheck <server>）：无副作用探针，
// stdout 输出一行 JSON 报告 `{"server":...,"tools":N,"checks":[{"name","ok","detail"}]}`。
//
// 检查项 = 公共项（工具注册数、BQ_SSH_CONFIG_DIR 可读性）+ catalog.Spec.SelfChecks
// （各 server 附加项，如 kb 的 kb_api_key_set——health 语义，ok 恒 true）。
//
// 退出语义（由 main 落地）：任一 check ok=false → 返回 error（main exit 1），
// 否则 nil（exit 0）；未知 server 返回 error（main 侧参数校验先行 → exit 2）。
//
// stdout 纯净铁律：stdout 只承载报告 JSON；工具计数经 manifest.Tools 取单源。
package selfcheck

import (
	"encoding/json"
	"fmt"
	"io"
	"os"

	"git.enjoye.top/enjoydream/bianque/tools/catalog"
	"git.enjoye.top/enjoydream/bianque/tools/manifest"
	"git.enjoye.top/enjoydream/bianque/tools/serverkit"
)

// Check 单项自检结果。
type Check struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

// Report 自检报告顶层结构。
type Report struct {
	Server string  `json:"server"`
	Tools  int     `json:"tools"`
	Checks []Check `json:"checks"`
}

// Checks 组装 server 的全部自检项（公共项 + catalog 附加项；表驱动测试直接断言本函数）。
func Checks(server string) []Check {
	spec, ok := catalog.Get(server)
	if !ok {
		return []Check{{Name: "server_known", OK: false,
			Detail: fmt.Sprintf("unknown server %q", server)}}
	}
	out := []Check{checkTools(manifest.Tools(server)), checkSSHConfigDir()}
	for _, c := range spec.SelfChecks {
		ok, detail := c.Run()
		out = append(out, Check{Name: c.Name, OK: ok, Detail: detail})
	}
	return out
}

// checkTools 工具注册数：清单非空 → ok；空表 → ok=false（server 未实现/未接线）。
func checkTools(tools []serverkit.ToolMeta) Check {
	if len(tools) == 0 {
		return Check{Name: "tools_registered", OK: false, Detail: "tools not registered yet"}
	}
	return Check{Name: "tools_registered", OK: true,
		Detail: fmt.Sprintf("%d tools registered", len(tools))}
}

// checkSSHConfigDir BQ_SSH_CONFIG_DIR：未设置 → skip；设置了则目录必须可读。
func checkSSHConfigDir() Check {
	dir := os.Getenv("BQ_SSH_CONFIG_DIR")
	if dir == "" {
		return Check{Name: "ssh_config_dir", OK: true, Detail: "not set (skip)"}
	}
	if _, err := os.ReadDir(dir); err != nil {
		return Check{Name: "ssh_config_dir", OK: false,
			Detail: fmt.Sprintf("BQ_SSH_CONFIG_DIR %q unreadable: %v", dir, err)}
	}
	return Check{Name: "ssh_config_dir", OK: true,
		Detail: fmt.Sprintf("BQ_SSH_CONFIG_DIR %q readable", dir)}
}

// report 组装报告：tools = 工具清单单源长度。
func report(server string) Report {
	return Report{Server: server, Tools: len(manifest.Tools(server)), Checks: Checks(server)}
}

// Run 把 server 的自检报告 JSON 写到 stdout；任一 check 失败 → 返回 error
// （main 侧转 stderr + exit 1）。
func Run(server string) error { return runTo(os.Stdout, server) }

// runTo 把报告 JSON 写到注入 writer；任一 check 失败 → 返回 error（main exit 1）。
func runTo(w io.Writer, server string) error {
	rep := report(server)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(&rep); err != nil {
		return fmt.Errorf("selfcheck %s: encode report: %w", server, err)
	}
	for _, c := range rep.Checks {
		if !c.OK {
			return fmt.Errorf("selfcheck %s: check %q failed: %s", server, c.Name, c.Detail)
		}
	}
	return nil
}
