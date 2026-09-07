package executors

import "testing"

func TestScreenSteps(t *testing.T) {
	dangerous := []string{
		"rm -rf /",
		"cd / && rm -rf /*",
		"mkfs.ext4 /dev/sda1",
		"dd if=/dev/zero of=/dev/nvme0n1",
		"chmod -R 777 /",
		":(){ :|:& };:",
		"shutdown -h now",
		"kill -9 -1",
	}
	for _, cmd := range dangerous {
		if hit := ScreenSteps([]string{cmd}); len(hit) == 0 {
			t.Errorf("灾难命令未被拦截: %s", cmd)
		}
	}
	safe := []string{"echo BIANQUE-HEALTH-OK", "uptime", "free -h", "ps aux --sort=-%mem | head"}
	for _, cmd := range safe {
		if hit := ScreenSteps([]string{cmd}); len(hit) != 0 {
			t.Errorf("安全命令误拦: %s → %v", cmd, hit)
		}
	}
}
