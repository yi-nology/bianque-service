package executors

import "testing"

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
	}
	for _, cmd := range safe {
		if hit := ScreenSteps([]string{cmd}); len(hit) != 0 {
			t.Errorf("安全命令误拦: %s → %v", cmd, hit)
		}
	}
}
