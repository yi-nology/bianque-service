package askops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"git.enjoye.top/enjoydream/bianque/tools/legacypath"
	"git.enjoye.top/enjoydream/bianque/tools/platform"
	"git.enjoye.top/enjoydream/bianque/tools/serverkit"
	"git.enjoye.top/enjoydream/bianque/tools/sshx"
)

// ---- 测试基建：假 executor 注入（生产实现见 inventory.go execBatchFn）----

// withExec 把 execBatchFn 换成假执行器：返回预置 outs/err，并记录收到的命令串。
func withExec(t *testing.T, outs []string, err error) *[]string {
	t.Helper()
	got := &[]string{}
	prev := execBatchFn
	execBatchFn = func(_ string, cmds []string) ([]string, error) {
		*got = append([]string(nil), cmds...)
		return outs, err
	}
	t.Cleanup(func() { execBatchFn = prev })
	return got
}

// callTool 直调 handler，返回 content[0].text（JSON 串）。
func callTool(t *testing.T, h server.ToolHandlerFunc, args map[string]any) (string, bool) {
	t.Helper()
	res, err := h(context.Background(), mcp.CallToolRequest{
		Params: mcp.CallToolParams{Arguments: args},
	})
	if err != nil {
		t.Fatalf("handler 返回协议层 error: %v", err)
	}
	if len(res.Content) != 1 {
		t.Fatalf("content 条数 = %d, want 1", len(res.Content))
	}
	tc, ok := res.Content[0].(mcp.TextContent)
	if !ok {
		t.Fatalf("content[0] 类型 %T, want mcp.TextContent", res.Content[0])
	}
	return tc.Text, res.IsError
}

// ---- selectCmds：Python _select 等价（tools.py:70-81）----

func keys(sel []cmdEntry) []string {
	if len(sel) == 0 {
		return nil
	}
	out := make([]string, len(sel))
	for i, e := range sel {
		out[i] = e.Key
	}
	return out
}

func TestSelectCmds(t *testing.T) {
	hwAll := []string{"cpu", "memory", "disk", "lvm", "network_adapters", "net_dev", "virtualization"}
	cases := []struct {
		name    string
		cmds    []cmdEntry
		secs    map[string][]string
		optIn   map[string]bool
		section string
		want    []string
		wantOK  bool
	}{
		{"空 section → 全量剔除 opt_in", hardwareCmds, hardwareSections, hardwareOptIn, "", hwAll, true},
		{"all 忽略大小写与空白", hardwareCmds, hardwareSections, hardwareOptIn, "  ALL ", hwAll, true},
		{"usb → 仅 opt_in 项", hardwareCmds, hardwareSections, hardwareOptIn, "usb", []string{"usb_devices"}, true},
		{"disk → 双键保序", hardwareCmds, hardwareSections, hardwareOptIn, "disk", []string{"disk", "lvm"}, true},
		{"纯空白是非法 section（Python truthy）", hardwareCmds, hardwareSections, hardwareOptIn, "   ", nil, false},
		{"非法 section", hardwareCmds, hardwareSections, hardwareOptIn, "bogus", nil, false},
		{"system 默认全量剔除 2 个 opt_in", systemCmds, systemSections, systemOptIn, "", []string{
			"os_version", "os_release", "kernel", "cmdline", "boot_mode", "enabled_services",
			"package_count", "key_packages", "environment", "sshd_config", "crontab",
			"activation", "glibc_version", "nkvers", "yum_repos", "grub_config",
			"root_disk", "root_sudo"}, true},
		{"system kernel → opt_in 项按需索取", systemCmds, systemSections, systemOptIn, "kernel",
			[]string{"kernel_modules", "kernel_parameters"}, true},
		{"system os → 含无命令的 platform 占位键不进结果（保命令表序）", systemCmds, systemSections, systemOptIn, "os",
			[]string{"os_version", "os_release", "kernel", "cmdline", "boot_mode", "glibc_version", "nkvers"}, true},
		{"security 无 opt_in 全量 7 键", securityCmds, securitySections, nil, "", []string{
			"security_switch", "selinux", "apparmor", "audit", "auth", "disk_encryption",
			"third_party_security"}, true},
		{"network 固定单键", networkCmds, nil, nil, "", []string{"firewall"}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sel, ok := selectCmds(tc.cmds, tc.secs, tc.section, tc.optIn)
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tc.wantOK)
			}
			if got := keys(sel); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("keys = %v, want %v", got, tc.want)
			}
		})
	}
}

// ---- section 表 / opt_in 表 golden（tools.py:100-133, 158, 162-168 逐字；
// Go 侧适配新增项 net_dev/net_samples 除外，见 goSideCommands 登记）----

func TestSectionTables(t *testing.T) {
	wantHW := map[string][]string{
		"cpu": {"cpu"}, "memory": {"memory"}, "disk": {"disk", "lvm"},
		"network": {"network_adapters", "net_dev"}, "usb": {"usb_devices"}, "virt": {"virtualization"},
	}
	wantSys := map[string][]string{
		"os":         {"os_version", "os_release", "platform", "kernel", "cmdline", "boot_mode", "nkvers", "glibc_version"},
		"services":   {"enabled_services", "crontab"},
		"packages":   {"package_count", "key_packages", "yum_repos"},
		"kernel":     {"kernel_modules", "kernel_parameters"},
		"config":     {"environment", "sshd_config", "grub_config"},
		"disk":       {"root_disk", "root_sudo"},
		"activation": {"activation"},
	}
	wantSec := map[string][]string{
		"mode":       {"security_switch", "selinux", "apparmor"},
		"audit":      {"audit"},
		"auth":       {"auth"},
		"crypto":     {"disk_encryption"},
		"thirdparty": {"third_party_security"},
	}
	if !reflect.DeepEqual(hardwareSections, wantHW) {
		t.Errorf("hardwareSections = %v, want %v", hardwareSections, wantHW)
	}
	if !reflect.DeepEqual(systemSections, wantSys) {
		t.Errorf("systemSections = %v, want %v", systemSections, wantSys)
	}
	if !reflect.DeepEqual(securitySections, wantSec) {
		t.Errorf("securitySections = %v, want %v", securitySections, wantSec)
	}
	if !reflect.DeepEqual(hardwareOptIn, map[string]bool{"usb_devices": true}) {
		t.Errorf("hardwareOptIn = %v", hardwareOptIn)
	}
	if !reflect.DeepEqual(systemOptIn, map[string]bool{"kernel_modules": true, "kernel_parameters": true}) {
		t.Errorf("systemOptIn = %v", systemOptIn)
	}
	if len(hardwareCmds) != 8 || len(systemCmds) != 20 || len(networkCmds) != 1 || len(securityCmds) != 7 ||
		len(perfCmds) != 6 || len(portCmds) != 2 {
		t.Fatalf("命令表条数 hw=%d sys=%d net=%d sec=%d perf=%d port=%d, want 8/20/1/7/6/2",
			len(hardwareCmds), len(systemCmds), len(networkCmds), len(securityCmds),
			len(perfCmds), len(portCmds))
	}
}

// TestCommandTablesVerbatimFromPython 命令串逐字 tripwire：每条 Go 命令必须能在
// ask-ops/tools.py 源码中找到原文（key_packages 的 \n 在 Python 源里是两字符转义）。
func TestCommandTablesVerbatimFromPython(t *testing.T) {
	src := legacypath.PySource(t, "ask-ops", "tools.py")
	text := string(src)
	for _, table := range [][]cmdEntry{hardwareCmds, systemCmds, networkCmds, securityCmds, perfCmds, portCmds} {
		for _, e := range table {
			py := strings.ReplaceAll(e.Cmd, "\n", "\\n")
			// Go 侧适配条目（goSideCommands 登记制：Alpine/BusyBox 兼容 + 计数器补采，
			// Python 基线无原文）——反向钉死：必须登记且必须与 Python 原文不同。
			if goSideCommands[e.Key] {
				if strings.Contains(text, py) {
					t.Errorf("key %q 登记为 Go 侧适配但与 Python 原文逐字相同（登记失真）:\n  %s", e.Key, e.Cmd)
				}
				continue
			}
			if !strings.Contains(text, py) {
				t.Errorf("key %q 的命令未在 tools.py 逐字命中:\n  %s", e.Key, e.Cmd)
			}
		}
	}
	// 豁免名单反查：登记的 key 必须真实存在（防登记失真成摆设）。
	existing := map[string]bool{}
	for _, table := range [][]cmdEntry{hardwareCmds, systemCmds, networkCmds, securityCmds, perfCmds, portCmds} {
		for _, e := range table {
			existing[e.Key] = true
		}
	}
	for k := range goSideCommands {
		if !existing[k] {
			t.Errorf("goSideCommands 登记了不存在的 key: %q", k)
		}
	}
}

// goSideTools Go 侧新增工具（Python 基线无对应，描述豁免逐字 tripwire）：登记制防漂移。
var goSideTools = map[string]bool{"get_dir_usage": true, "run_readonly_command": true}

// ---- Python 风格渲染：repr 列表 / repr 字符串 ----

func TestPyList(t *testing.T) {
	cases := []struct {
		in   []string
		want string
	}{
		{[]string{"cpu", "disk"}, "['cpu', 'disk']"},
		{nil, "[]"},
		{[]string{"a"}, "['a']"},
	}
	for _, tc := range cases {
		if got := pyList(tc.in); got != tc.want {
			t.Errorf("pyList(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestPyQuote(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"bogus", "'bogus'"},
		{"", "''"},
		{`it's`, `"it's"`},
	}
	for _, tc := range cases {
		if got := pyQuote(tc.in); got != tc.want {
			t.Errorf("pyQuote(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// TestInvalidSectionMsg 错误串逐字节（Python tools.py:213/227/262）。
func TestInvalidSectionMsg(t *testing.T) {
	cases := []struct {
		name    string
		secs    map[string][]string
		section string
		want    string
	}{
		{"hardware", hardwareSections, "bogus",
			`invalid section 'bogus'; valid: ['cpu', 'disk', 'memory', 'network', 'usb', 'virt'] or 'all'`},
		{"system", systemSections, "bogus",
			`invalid section 'bogus'; valid: ['activation', 'config', 'disk', 'kernel', 'os', 'packages', 'services'] or 'all'`},
		{"security 带撇号走双引号 repr", securitySections, `it's`,
			`invalid section "it's"; valid: ['audit', 'auth', 'crypto', 'mode', 'thirdparty'] or 'all'`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := invalidSectionMsg(tc.section, tc.secs); got != tc.want {
				t.Fatalf("got:\n  %s\nwant:\n  %s", got, tc.want)
			}
		})
	}
}

// ---- runSelected：空选择 / 结果映射 / SSH 错误（tools.py:84-97）----

func TestRunSelected(t *testing.T) {
	t.Run("空选择 → no commands matched 且不触达 executor", func(t *testing.T) {
		got := withExec(t, nil, nil)
		out := runSelected("h", nil)
		if len(*got) != 0 {
			t.Fatalf("executor 被调用: %v", *got)
		}
		want := `{"error":"no commands matched"}`
		if s := marshalStr(out); s != want {
			t.Fatalf("got %s, want %s", s, want)
		}
	})

	t.Run("键值映射按选择结果组装", func(t *testing.T) {
		got := withExec(t, []string{"cpu-out", "mem-out"}, nil)
		sel, ok := selectCmds(hardwareCmds, hardwareSections, "cpu", hardwareOptIn)
		sel = append(sel, hardwareCmds[1]) // memory
		if !ok {
			t.Fatal("select cpu 应合法")
		}
		out := runSelected("h", sel)
		wantCmds := []string{hardwareCmds[0].Cmd, hardwareCmds[1].Cmd}
		if !reflect.DeepEqual(*got, wantCmds) {
			t.Fatalf("executor 收到 %v, want %v", *got, wantCmds)
		}
		if out["cpu"] != "cpu-out" || out["memory"] != "mem-out" {
			t.Fatalf("映射错误: %v", out)
		}
	})

	t.Run("执行错误 → error 键透传", func(t *testing.T) {
		withExec(t, nil, errors.New("SSH batch to h failed: boom"))
		out := runSelected("h", []cmdEntry{{"firewall", "cmd"}})
		if out["error"] != "SSH batch to h failed: boom" {
			t.Fatalf("got %v", out)
		}
	})
}

// ---- 远程分支：Dial 失败补 Python 外层外壳（common.py:344-346 → :352-354）----

func TestExecBatchDialErrorWrapped(t *testing.T) {
	prevLocal, prevDial := isLocalFn, dialFn
	isLocalFn = func(string) bool { return false }
	dialFn = func(host string, timeout int) (*sshx.Conn, error) {
		return nil, fmt.Errorf("SSH connect to %s 超时/失败（>%ds）: boom",
			host, min(timeout+5, 30))
	}
	t.Cleanup(func() { isLocalFn, dialFn = prevLocal, prevDial })

	const want = "SSH batch to remote-host failed: " +
		"SSH connect to remote-host 超时/失败（>30s）: boom"
	if _, err := execBatch("remote-host", []string{"cmd"}); err == nil || err.Error() != want {
		t.Fatalf("execBatch err = %v, want %s", err, want)
	}
	// 经 runSelected 进 errPayload 的最终可观察形态（Python 端代理可见串同构）
	out := runSelected("remote-host", []cmdEntry{{"firewall", "cmd"}})
	if s := marshalStr(out); s != `{"error":"`+want+`"}` {
		t.Fatalf("payload = %s", s)
	}
}

// ---- get_system_inventory 派生键（tools.py:228-235）----

func TestSystemDerived(t *testing.T) {
	t.Run("os_version → system_type；os_release 可解析 → platform", func(t *testing.T) {
		inv := map[string]string{
			"os_version": "Kylin Linux Advanced Server V10",
			"os_release": "ID=kylin\n",
		}
		got := systemDerived(inv)
		if got["system_type"] != "server" {
			t.Fatalf("system_type = %v, want server", got["system_type"])
		}
		p, ok := got["platform"].(*platform.Profile)
		if !ok || p == nil || p.DistroID != "kylin" || p.Family != "rpm" {
			t.Fatalf("platform = %#v", got["platform"])
		}
	})
	t.Run("os_release 空 → 无 platform 键", func(t *testing.T) {
		got := systemDerived(map[string]string{"os_release": ""})
		if _, exists := got["platform"]; exists {
			t.Fatalf("platform 不应存在: %v", got["platform"])
		}
		if _, exists := got["system_type"]; exists {
			t.Fatal("无 os_version 不应有 system_type")
		}
	})
	t.Run("desktop 判型 + 原始键保留", func(t *testing.T) {
		got := systemDerived(map[string]string{"os_version": "Ubuntu 22.04 Desktop"})
		if got["system_type"] != "desktop" || got["os_version"] != "Ubuntu 22.04 Desktop" {
			t.Fatalf("got %v", got)
		}
	})
	t.Run("Marshal 形态 golden", func(t *testing.T) {
		got := systemDerived(map[string]string{
			"os_version": "Kylin Linux Advanced Server V10",
			"os_release": "ID=kylin\n",
		})
		want := `{"os_release":"ID=kylin\n","os_version":"Kylin Linux Advanced Server V10",` +
			`"platform":{"distro_id":"kylin","id_like":"","pretty_name":"","version":"","variant":"","family":"rpm"},` +
			`"system_type":"server"}`
		if s := marshalStr(got); s != want {
			t.Fatalf("got:\n  %s\nwant:\n  %s", s, want)
		}
	})
}

// ---- handler 端到端（假 executor + 真校验链）----

func TestHandlers(t *testing.T) {
	t.Run("hardware 默认全量", func(t *testing.T) {
		withExec(t, []string{"c", "m", "d", "l", "n", "nd", "v"}, nil)
		text, isErr := callTool(t, hardwareSpec.handler(), map[string]any{"host": "localhost"})
		if isErr {
			t.Fatal("isError 应为 false")
		}
		var out map[string]any
		if err := json.Unmarshal([]byte(text), &out); err != nil {
			t.Fatalf("text 非 JSON: %s", text)
		}
		want := map[string]any{"cpu": "c", "memory": "m", "disk": "d", "lvm": "l",
			"network_adapters": "n", "net_dev": "nd", "virtualization": "v"}
		if !reflect.DeepEqual(out, want) {
			t.Fatalf("got %v, want %v", out, want)
		}
	})

	t.Run("hardware 非法 section 逐字节错误串", func(t *testing.T) {
		withExec(t, nil, nil)
		text, isErr := callTool(t, hardwareSpec.handler(),
			map[string]any{"host": "localhost", "section": "bogus"})
		if isErr {
			t.Fatal("业务错误不走 isError（Python 全 dict 返回）")
		}
		want := `{"error":"invalid section 'bogus'; valid: ['cpu', 'disk', 'memory', 'network', 'usb', 'virt'] or 'all'"}`
		if text != want {
			t.Fatalf("got:\n  %s\nwant:\n  %s", text, want)
		}
	})

	t.Run("check_host 失败透传且不触达 executor", func(t *testing.T) {
		got := withExec(t, nil, nil)
		text, _ := callTool(t, hardwareSpec.handler(), map[string]any{"host": "0.0.0.0"})
		want := `{"error":"host 0.0.0.0 为保留/广播/链路本地地址"}`
		if text != want {
			t.Fatalf("got %s, want %s", text, want)
		}
		if len(*got) != 0 {
			t.Fatalf("executor 不应被调用: %v", *got)
		}
	})

	t.Run("system 派生键进 payload", func(t *testing.T) {
		withExec(t, []string{"Kylin Linux Advanced Server V10", "ID=kylin\n"}, nil)
		text, _ := callTool(t, systemSpec.handler(), map[string]any{"host": "localhost"})
		want := `{"os_release":"ID=kylin\n","os_version":"Kylin Linux Advanced Server V10",` +
			`"platform":{"distro_id":"kylin","id_like":"","pretty_name":"","version":"","variant":"","family":"rpm"},` +
			`"system_type":"server"}`
		if text != want {
			t.Fatalf("got:\n  %s\nwant:\n  %s", text, want)
		}
	})

	t.Run("network 固定单命令", func(t *testing.T) {
		got := withExec(t, []string{"fw"}, nil)
		text, _ := callTool(t, networkSpec.handler(), map[string]any{"host": "localhost"})
		if text != `{"firewall":"fw"}` {
			t.Fatalf("got %s", text)
		}
		if !reflect.DeepEqual(*got, []string{networkCmds[0].Cmd}) {
			t.Fatalf("executor 收到 %v", *got)
		}
	})

	t.Run("security section=crypto 只取 disk_encryption", func(t *testing.T) {
		got := withExec(t, []string{"enc"}, nil)
		text, _ := callTool(t, securitySpec.handler(),
			map[string]any{"host": "localhost", "section": "crypto"})
		if text != `{"disk_encryption":"enc"}` {
			t.Fatalf("got %s", text)
		}
		if !reflect.DeepEqual(*got, []string{securityCmds[5].Cmd}) {
			t.Fatalf("executor 收到 %v", *got)
		}
	})

	t.Run("缺 host → schema 校验错误（isError）", func(t *testing.T) {
		withExec(t, nil, nil)
		_, isErr := callTool(t, hardwareSpec.handler(), map[string]any{})
		if !isErr {
			t.Fatal("缺 host 应 isError=true")
		}
	})
}

// ---- Register：注册快照九工具齐，描述逐字对齐 tools.py；manifest 消费同一注册面 ----

func TestRegister(t *testing.T) {
	const name = "ask-ops@register-test"
	_ = serverkit.Build(name, "0.1.0", Register)
	metas := serverkit.Tools(name)
	wantNames := []string{
		"get_hardware_inventory", "get_system_inventory",
		"get_network_inventory", "get_security_inventory",
		"get_performance_snapshot", "get_logs", "get_processes",
		"probe_host", "get_listening_ports", "get_dir_usage",
		"run_readonly_command",
	}
	if len(metas) != len(wantNames) {
		t.Fatalf("注册 %d 个工具, want %d", len(metas), len(wantNames))
	}
	// 描述逐字 tripwire：各 desc 必须 = tools.py 对应 docstring 首行原文（子串命中）。
	src := legacypath.PySource(t, "ask-ops", "tools.py")
	text := string(src)
	for i, m := range metas {
		if m.Name != wantNames[i] {
			t.Errorf("metas[%d].Name = %q, want %q", i, m.Name, wantNames[i])
		}
		if strings.TrimSpace(m.Desc) == "" {
			t.Errorf("%s 描述为空", wantNames[i])
			continue
		}
		// Go 侧新增工具（Python 基线无对应）：描述无原文可钉，登记制豁免。
		if goSideTools[wantNames[i]] {
			continue
		}
		if !strings.Contains(text, m.Desc) {
			t.Errorf("%s 描述未在 tools.py 逐字命中:\n  %s", wantNames[i], m.Desc)
		}
	}
	// manifest 单源互检已上移 manifest 包测试（catalog 组合根：server 测试不反向引用 manifest）。
}
