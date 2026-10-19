package askops

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/tools/result"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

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

// ---- selectCmds：Python _select 等价----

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
		{"纯空白是非法 section", hardwareCmds, hardwareSections, hardwareOptIn, "   ", nil, false},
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

// ---- section 表 / opt_in 表 golden----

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

// ---- Python 风格渲染：repr 列表 / repr 字符串 ----

func TestErrList(t *testing.T) {
	cases := []struct {
		in   []string
		want string
	}{
		{[]string{"cpu", "disk"}, "['cpu', 'disk']"},
		{nil, "[]"},
		{[]string{"a"}, "['a']"},
	}
	for _, tc := range cases {
		if got := errList(tc.in); got != tc.want {
			t.Errorf("pyList(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestErrQuote(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"bogus", "'bogus'"},
		{"", "''"},
		{`it's`, `"it's"`},
	}
	for _, tc := range cases {
		if got := errQuote(tc.in); got != tc.want {
			t.Errorf("pyQuote(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// TestInvalidSectionMsg 错误串逐字节。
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

// ---- runSelected：空选择 / 结果映射 / SSH 错误----

func TestRunSelected(t *testing.T) {
	t.Run("空选择 → no commands matched 且不触达 executor", func(t *testing.T) {
		got := withExec(t, nil, nil)
		out := runSelected("h", nil)
		if len(*got) != 0 {
			t.Fatalf("executor 被调用: %v", *got)
		}
		want := `{"error":"no commands matched"}`
		if s := result.Marshal(out); s != want {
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

// ---- 远程分支：Dial 失败补 Python 外层外壳----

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
	if _, err := execInventoryBatch("remote-host", []string{"cmd"}); err == nil || err.Error() != want {
		t.Fatalf("execBatch err = %v, want %s", err, want)
	}
	// 经 runSelected 进 errPayload 的最终可观察形态
	out := runSelected("remote-host", []cmdEntry{{"firewall", "cmd"}})
	if s := result.Marshal(out); s != `{"error":"`+want+`"}` {
		t.Fatalf("payload = %s", s)
	}
}

// ---- get_system_inventory 派生键----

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
		if s := result.Marshal(got); s != want {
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
			t.Fatal("业务错误不走 isError")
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

// goldenTableFingerprints 命令表黄金指纹（表序序列化 JSON 的 SHA-256）。
// Go 实现为唯一真相源；指纹防手滑漂移——有意改命令表时同步更新此处。
var goldenTableFingerprints = map[string]string{
	"hardware": "b2aecafcb69ce6ddd796ec4e8c25c46e35df5452922234a565db0ea1b73dd8b3",
	"system":   "39d278a15479aa8724134b05d58924bc8b5c2c263979d2d818cba3c228c3d6f0",
	"network":  "cc3e1d8d051b26b4b4006e3dae24af38fee6131dea231e497e512474d6a5205e",
	"security": "5267c481a6a2b6d495412386c4cc464f0ceb0f7d1b040b16634bbd3e674e29e5",
	"perf":     "83b74b4ddce031f10b8fad7e25b906cd10338a779cf0bcf47b25236667a77778",
	"port":     "e3776fdb65a2d2a2e359e0bccef0551108a3401332fec0e50e845c9eec663bfe",
}

// TestCommandTablesGolden 命令表黄金指纹：表是采集行为的契约面（顺序即批处理
// 顺序），任何条目/顺序变更都会翻指纹——有意变更请同步更新登记值。
func TestCommandTablesGolden(t *testing.T) {
	for _, tb := range []struct {
		name string
		cmds []cmdEntry
	}{
		{"hardware", hardwareCmds}, {"system", systemCmds}, {"network", networkCmds},
		{"security", securityCmds}, {"perf", perfCmds}, {"port", portCmds},
	} {
		b, err := json.Marshal(tb.cmds)
		if err != nil {
			t.Fatalf("marshal %s: %v", tb.name, err)
		}
		sum := sha256.Sum256(b)
		if got := hex.EncodeToString(sum[:]); got != goldenTableFingerprints[tb.name] {
			t.Errorf("命令表 %s 指纹漂移: %s\n有意变更请更新 goldenTableFingerprints", tb.name, got)
		}
	}
}

// ---- Register：注册快照 + 描述黄金指纹；manifest 消费同一注册面 ----

// goldenDescFingerprints 工具描述指纹（SHA-256）——描述是 LLM 触发面，防手滑漂移。
var goldenDescFingerprints = map[string]string{
	"get_hardware_inventory":   "ce75b643d76f5a95bbb4c3de82ee02ea7f764e57320e87c1cfa3322f1c861181",
	"get_system_inventory":     "6f205f9e47b83d442294694c7dda6437b5218784e1a590e1c7f48898e7e99ab1",
	"get_network_inventory":    "dc23c88ec9402d6e00f94c36d291f5ade271243072816ad9299223c82008da9a",
	"get_security_inventory":   "827f962d115bf2887612a2aa157b2a6bafd51ef9f4976286e55280052b04916d",
	"get_performance_snapshot": "2dd8ea81c24f005c9e6e3574576e2cb421028f455c402f656bcd649b7446a124",
	"get_logs":                 "c4f41c05facc226f14d3bded7abcdd23534fd8123fcce3cfc7115e590552da88",
	"get_processes":            "5dfa5882db2e3f0bdac5190b0745a7bab7f476dcef1c3358a305ded837968371",
	"probe_host":               "b68ada014d7e5e7d3138730217ae0592482df2c6c11a88e55f94e6365c2787d0",
	"get_listening_ports":      "a01b29ede90c14c1c3fb7def6138cef25aa5753e07059c4fb0932eac397937c4",
	// 2026-10-02 深度优化轮：两 readonly 工具描述同步（stderr 合并/超时部分
	// 输出/流式跟随守卫清单）；二轮安全批再同步（SQL 写形态/ip 动作/写形态族
	// 守卫清单）+ get_dir_usage 25s 预算对齐。
	"run_readonly_command":  "38261eae821742190a029aecbc254d29066daac116242648ea370b95ed39a909",
	"run_readonly_commands": "28609dc349408488cc5c6603194098144c949b184ecf8e198ce3284f6595b1d6",
	// 2026-10-20：get_dir_usage 描述加 mounts_high_usage 维度说明（du -x 盲区：
	// 独立挂载不进排行——不说明就成了「采集漏报」的假象）。
	"get_dir_usage": "43c3d9c69fde93ce63f65a774070618e70aaceb96d768cb7465fdb7f2eff4c6e",
	// 2026-10-02 批次九十四：受审变更执行对（执行凭据门/灾难正则/指路文案）。
	"run_approved_command":  "849225266e8cfd4f900d89643e45b4bbf56d106aaab6c243e974ccf42a29e989",
	"run_approved_commands": "1996886c8e94213063797359b29cf773cafd855a760ff58ea533a1dd264f35e1",
	// 2026-10-20 批次：凭证「测试」按钮换真认证探活（此前复用 probe_host 的
	// TCP 探活——坏私钥照样报 ok，假绿比没有测试更坏）。
	"probe_credential": "e4b40d9496d85de3773d7f3bf8504dfb3dfc172e556368423f75d7690297ea17",
}

func TestRegister(t *testing.T) {
	const name = "ask-ops@register-test"
	_ = serverkit.Build(name, "0.1.0", Register)
	metas := serverkit.Tools(name)
	if len(metas) != len(goldenDescFingerprints) {
		t.Fatalf("注册 %d 个工具, want %d", len(metas), len(goldenDescFingerprints))
	}
	for _, m := range metas {
		want, ok := goldenDescFingerprints[m.Name]
		if !ok {
			t.Errorf("工具 %q 未登记指纹", m.Name)
			continue
		}
		if strings.TrimSpace(m.Desc) == "" {
			t.Errorf("%s 描述为空", m.Name)
			continue
		}
		sum := sha256.Sum256([]byte(m.Desc))
		if got := hex.EncodeToString(sum[:]); got != want {
			t.Errorf("%s 描述指纹漂移: %s\n有意变更请更新 goldenDescFingerprints", m.Name, got)
		}
	}
	// manifest 单源互检已上移 manifest 包测试（catalog 组合根：server 测试不反向引用 manifest）。
}
