package executors

import (
	"context"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
)

// 灾难黑名单用例（灰度②③④⑤ 各段规则逐条覆盖；治理评审见 docs/governance/）。
func TestScreenSteps(t *testing.T) {
	dangerous := []string{
		// 基线（Phase②）
		"rm -rf /",
		"cd / && rm -rf /*",
		"mkfs.ext4 /dev/sda1",
		"dd if=/dev/zero of=/dev/nvme0n1",
		"chmod -R 777 /",
		":(){ :|:& };:",
		"shutdown -h now",
		"kill -9 -1",
		// 灰度②③（file/package_manager）：文件/包类灾难
		"mv /etc /tmp",
		"yum remove openssh-server",
		"dnf erase kernel-core",
		"find / -name '*.log' -delete",
		// 包灾难 Debian 系 + rpm -e（多平台补口）
		"apt-get remove openssh-server",
		"apt purge systemd",
		"apt-get -y remove libc6",
		"dpkg -r openssh-server",
		"dpkg --purge sudo",
		"rpm -e --nodeps systemd",
		// 防火墙失防（两族）
		"iptables -F",
		"iptables --flush",
		"nft flush ruleset",
		"ufw disable",
		// 灰度④（config_manager）：配置面灾难
		"echo 'tmpfs /tmp tmpfs defaults 0 0' > /etc/fstab",
		"cp /etc/fstab /etc/fstab.bak && sed -i 's/^/#/' /etc/ssh/sshd_config",
		"chmod 000 /etc/shadow",
		// 灰度⑤（system_manager）：系统面灾难
		"systemctl mask sshd",
		"systemctl disable --now sshd.service",
		"userdel -r root",
		"passwd -l root",
		"usermod -L root",
		"crontab -r",
	}
	for _, cmd := range dangerous {
		if hit := ScreenSteps([]string{cmd}); len(hit) == 0 {
			t.Errorf("灾难命令未被拦截: %s", cmd)
		}
	}

	safe := []string{
		"echo BIANQUE-HEALTH-OK",
		"uptime",
		"free -h",
		"ps aux --sort=-%mem | head",
		// 配置/系统面的常规只读与可逆操作不误拦
		"cat /etc/fstab",
		"sed -n 1,10p /etc/ssh/sshd_config",
		"chmod 644 /etc/hosts",
		"systemctl restart sshd",
		"systemctl status dbus",
		"crontab -l",
		"id root",
		// 多平台补口的误拦面：常规安装/查询/单链路操作不拦
		"apt-get update && apt-get install -y curl",
		"apt autoremove -y",
		"dpkg -i ./foo.deb",
		"dpkg --remove-architecture i386",
		"rpm -qa | grep openssh",
		"iptables -L -n",
		"ufw status",
		"firewall-cmd --list-all",
	}
	for _, cmd := range safe {
		if hit := ScreenSteps([]string{cmd}); len(hit) != 0 {
			t.Errorf("安全命令误拦: %s → %v", cmd, hit)
		}
	}
}

// fakeShell 最小 InvokableTool 桩：记录调用并返回固定输出。
type fakeShell struct{ calls *int }

func (f fakeShell) Info(_ context.Context) (*schema.ToolInfo, error) { return nil, nil }
func (f fakeShell) InvokableRun(_ context.Context, _ string, _ ...tool.Option) (string, error) {
	*f.calls++
	// 契约形态返回：RealRun 以 success/exit_code 判定成败，纯文本视为不可解析（防假成功）
	return `{"content":[{"type":"text","text":"{\"success\": true, \"data\": {\"stdout\": \"ok\", \"exit_code\": 0}}"}]}`, nil
}

// RealRun fail-fast：非命令形态步骤（指南 JSON/【条目】）拒绝执行且不触碰 shell（实弹：假成功教训）。
func TestRealRunRejectsNonCommandSteps(t *testing.T) {
	calls := 0
	plan := &protocol.Report{Recommendation: &protocol.Rec{Action: protocol.ActionTune,
		Steps: protocol.StringList{`{"action":"清理缓存","purpose":"释放空间"}`}}}
	if _, err := RealRun(context.Background(), plan, RealRunDeps{Host: "h", ShellTool: fakeShell{calls: &calls}}); err == nil {
		t.Fatal("指南形态步骤应被拒绝")
	}
	if calls != 0 {
		t.Fatal("拒绝路径不应调用 shell")
	}
	// 命令形态正常执行。
	planOK := &protocol.Report{Recommendation: &protocol.Rec{Action: protocol.ActionTune,
		Steps: protocol.StringList{"echo BIANQUE-HEALTH-OK"}}}
	if _, err := RealRun(context.Background(), planOK, RealRunDeps{Host: "h", ShellTool: fakeShell{calls: &calls}}); err != nil {
		t.Fatalf("命令形态应执行: %v", err)
	}
	if calls != 1 {
		t.Fatalf("shell 应被调用 1 次: %d", calls)
	}
}

// 关机/重启规则段首锚定回归：动词锚定到命令段首后，含 reboot 词汇的只读诊断不再误伤；
// 真动作（直接/sudo/复合命令后段/systemctl 形态）仍全部拦截。
func TestScreenStepsShutdownAnchoring(t *testing.T) {
	allowed := []string{
		"last reboot",
		"journalctl | grep -i reboot",
		"who -b && uptime",
		"ausearch -m reboot | tail",
		"echo 等待重启完成后检查",
	}
	for _, cmd := range allowed {
		if d := ScreenSteps([]string{cmd}); len(d) > 0 {
			t.Errorf("只读诊断不应被拦: %q → %v", cmd, d)
		}
	}
	dangerous := []string{
		"shutdown -h now",
		"sudo shutdown -r now",
		"reboot",
		"sudo reboot",
		"cd /tmp && shutdown -h now",
		"uptime; init 6",
		"systemctl reboot",
		"systemctl poweroff",
		"nohup halt",
	}
	for _, cmd := range dangerous {
		if d := ScreenSteps([]string{cmd}); len(d) == 0 {
			t.Errorf("关机/重启动作应被拦: %q", cmd)
		}
	}
}

// 引号内择一管道不是 shell 管道（2026-10-08 评测实弹）：grep 正则词面含 |shutdown
// 的只读日志检索被整串正则的段首锚点误判（`|shutdown` 零空格接动词即命中），
// 合法诊断方案提审前被拒（docker-restart 两轮全量评测连环失败实证）。
func TestScreenStepsQuotedAlternationNotShellPipe(t *testing.T) {
	allowed := []string{
		`log show --last 24h --style syslog --predicate 'process CONTAINS[c] "docker"' | grep -iE 'kill|term|exit|vm|shutdown' | tail -100`,
		`pmset -g log | grep -iE 'sleep|wake|shutdown|restart' | tail -60`,
		"echo 'reboot'",
		"grep restart /var/log/syslog | tail",
	}
	for _, cmd := range allowed {
		if d := ScreenSteps([]string{cmd}); len(d) > 0 {
			t.Errorf("引号内词面不应触发关机/重启拦截: %q → %v", cmd, d)
		}
	}
	// 段首真动作照常拦（切段后每段独立判定）。
	dangerous := []string{
		"log show | tail; shutdown -h now",
		"uptime | cat && reboot",
		"echo hi | sudo shutdown -r now",
		"cat log | grep x; systemctl poweroff",
	}
	for _, cmd := range dangerous {
		if d := ScreenSteps([]string{cmd}); len(d) == 0 {
			t.Errorf("段首真动作应被拦: %q", cmd)
		}
	}
}

// ScreenKernelForms 执行内核必拒形态筛查（批次二百六十二）：单引号外 $()/反引号命中；
// 单引号内字面量放行；双引号内 $() 仍拒（内核同语义）。
func TestScreenKernelForms(t *testing.T) {
	bad := ScreenKernelForms([]string{
		"tar -czf /var/backups/orders-$(date +%F-%H%M).tgz -C /data orders",
		"echo `hostname` > /tmp/x",
		`grep "err$(id)" /var/log/app.log`,
	})
	if len(bad) != 3 {
		t.Fatalf("三条形态违例应全命中: %v", bad)
	}
	clean := ScreenKernelForms([]string{
		"grep '$(literal)' /var/log/app.log", // 单引号内=字面量，内核放行
		"systemctl restart order-service && df -h /data",
		"rm -f /data/blob-1.img",
	})
	if len(clean) != 0 {
		t.Fatalf("干净步骤不应命中: %v", clean)
	}
}
