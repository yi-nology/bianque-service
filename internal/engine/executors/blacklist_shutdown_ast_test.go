package executors

// 关机/重启判定的 **AST 面**（批次五百九十，收编 tools/bashguard）。
//
// 自造的「拆段 + 段首锚定前缀正则」有一条断不掉的漏判族：包装器一叠就看不见
// 内核。本组用例把每个已知漏判形态钉住（每条注明旧实现为何漏），另一组钉住
// 参数检视器不被误判（`last reboot` 这类是重启事件后的标准诊断命令）。

import "testing"

// TestScreenStepsShutdownWrappedForms 包装器/派发器形态必拦。
func TestScreenStepsShutdownWrappedForms(t *testing.T) {
	cases := []struct{ cmd, why string }{
		{"sudo -u root shutdown -h now", "sudo 带值旗——旧正则只认裸 `sudo `"},
		{"sudo -n /sbin/shutdown -h now", "sudo 布尔旗 + 绝对路径——旧正则两项都不认"},
		{"setsid reboot", "setsid 前缀未登记"},
		{"env -i reboot", "env 后是布尔旗而不是 KEY=VAL"},
		{`bash -c 'shutdown -h now'`, "shell 派发器的 -c 载荷"},
		{`sh -lc "reboot"`, "含 c 的选项簇"},
		{`su -c "reboot"`, "su -c 载荷"},
		{"eval reboot", "eval 操作数"},
		{"FOO=1 reboot", "前导环境赋值"},
		{"systemctl --no-wall poweroff", "systemctl 带旗——旧正则要求动词紧跟"},
		{"docker exec web shutdown -h now", "容器内层（内层真执行）"},
		{`ssh host 'shutdown -h now'`, "远端内层"},
		{"kexec -e", "换内核（与重启同族，不可逆）"},
		{"cd /tmp && setsid reboot", "复合段 + 包装"},
		{"uptime; sudo -u root init 0", "复合段 + 带值旗 + init 0"},
	}
	for _, c := range cases {
		if d := ScreenSteps([]string{c.cmd}); len(d) == 0 {
			t.Errorf("应拦但放行: %q（%s）", c.cmd, c.why)
		}
	}
}

// TestScreenStepsShutdownNoFalsePositives 参数检视器：token 是**参数**不是要执行的命令。
//
// 上游对未登记命令做「内核兜底」扫描（把参数当可能的派发器内核）——这些命令
// 若不登记就会把 `reboot` 参数误判成动作。登记面见 blacklist.go 的
// shutdownInspectors（新增误报时按「token 是参数」判据追加）。
func TestScreenStepsShutdownNoFalsePositives(t *testing.T) {
	allowed := []string{
		"last reboot", // 重启事件后的标准诊断：何时重启过
		"last -x | head",
		"lastlog",
		"man reboot",
		"apropos reboot",
		"whatis shutdown",
		"rpm -qf /sbin/reboot",
		"dpkg -S /sbin/reboot",
		"strings /sbin/reboot",
		"file /sbin/reboot",
		"which reboot",
		"type reboot",
		"ausearch -m reboot | tail",
		"who -b && uptime",
		"systemctl status reboot.target",
		"systemctl cat reboot.target",
		"journalctl -u reboot.target --no-pager",
		"cat /etc/systemd/system/reboot.target",
		"rm -rf /tmp/scratch", // 不属于本闸策略面（硬拒只管关机族）
		"init 3",              // 切多用户档不是关机
		"echo shutdown",
		`grep -iE 'sleep|shutdown' /var/log/syslog`,
	}
	for _, cmd := range allowed {
		if d := ScreenSteps([]string{cmd}); len(d) > 0 {
			t.Errorf("诊断/无关命令被误拦: %q → %v", cmd, d)
		}
	}
}

// TestScreenStepsCommandVKnownOverReport 已知多报（上游 Wrapper 语义，本仓接受）。
//
// `command` 在上游是 Wrapper（command reboot 真会执行），剥壳先于「参数是数据」
// ⇒ `command -v reboot`（只打印路径）也被判内核。取舍：接受这一条多报，换
// `command reboot` 不漏判；等价诊断形态 `which reboot` / `type reboot` 放行。
func TestScreenStepsCommandVKnownOverReport(t *testing.T) {
	if d := ScreenSteps([]string{"command -v reboot"}); len(d) == 0 {
		t.Fatal("已知多报形态变化：command -v 现在放行了——复核上游 Wrapper 语义是否变")
	}
	if d := ScreenSteps([]string{"command reboot"}); len(d) == 0 {
		t.Fatal("command reboot 会真执行，必须拦")
	}
	for _, ok := range []string{"which reboot", "type reboot"} {
		if d := ScreenSteps([]string{ok}); len(d) > 0 {
			t.Errorf("等价诊断形态不应被拦: %q → %v", ok, d)
		}
	}
}

// TestScreenShutdownUnparsableFallsBackToText 解析失败 ⇒ 文本兜底（「判不动」≠「判净」）。
func TestScreenShutdownUnparsableFallsBackToText(t *testing.T) {
	// 未闭合引号：AST 解析失败（Unevaluated），文本面仍须拦住段首动作。
	if !screenShutdown("shutdown -h now && '") {
		t.Fatal("解析失败时必须回落文本兜底并拦住关机动作")
	}
	// 兜底不是「一律拒」：残缺但非关机动作仍放行（拒错方向同样是缺陷）。
	if screenShutdown("echo 'unterminated") {
		t.Fatal("文本兜底不得把非关机动作判成关机")
	}
}
