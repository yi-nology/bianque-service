// 不可逆判定（批693）：bashguard 真 shell AST 补强正则面。
//
// 这组用例钉的是「同一破坏面换个写法」，不是 Python 对拍（对拍在
// safety_test.go 的 TestAssessRisk，逐字不动）。两类断言：
//
//   - 正则漏判的不可逆写法 ⇒ 升 high（确认令牌可放行，不硬拒）；
//   - 既有低风险路径 ⇒ 保持 low（不误伤：bashguard 判的是「不可逆」，
//     不是「非只读」——`rm file` 可逆、`service restart` 可逆）。
package terminalx

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// TestSafetyGateIrreversibleNeedsConfirmation 端到端闸门：正则漏判的不可逆命令
// 现在走 confirmation_required（risk=high），而不是静默 low 放行。
//
// 分层口径：黑名单（灾难原型）仍硬拒；不可逆但可确认的命令签发令牌——
// `find /data -delete` 在受审变更面里是合法操作，拦死会把安全门变成功能故障。
func TestSafetyGateIrreversibleNeedsConfirmation(t *testing.T) {
	withStore(t, time.Date(2026, 11, 25, 8, 0, 0, 0, time.UTC))
	blocked := SafetyGate("shell_execute", "", "find /data -delete", "localhost", "", "清理临时文件")
	if blocked == "" {
		t.Fatal("find -delete 应要求确认，实际被 low 放行")
	}
	var env struct {
		Success bool `json:"success"`
		Data    struct {
			Status string `json:"status"`
			Token  string `json:"token"`
			Risk   string `json:"risk"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(blocked), &env); err != nil {
		t.Fatalf("confirmation_required 信封非法: %v\n%s", err, blocked)
	}
	if env.Success || env.Data.Status != "confirmation_required" || env.Data.Token == "" {
		t.Fatalf("应为 confirmation_required 且带令牌: %s", blocked)
	}
	if env.Data.Risk != string(RiskHigh) {
		t.Fatalf("risk = %q，want high（不可逆档）", env.Data.Risk)
	}
}

func TestAssessRiskIrreversible(t *testing.T) {
	high := []struct {
		name    string
		command string
	}{
		{"find -delete", "find /data -delete"},
		{"递归改权限", "chmod -R 000 /etc"},
		{"递归改属主", "chown -R nobody /data"},
		{"systemctl disable", "systemctl disable nginx"},
		{"killall -9", "killall -9 nginx"},
		{"wipefs 抹设备签", "wipefs -a /dev/sdb"},
		{"bash -c 包装器内不可逆", "bash -c 'wipefs -a /dev/sdb'"},
		{"docker exec 内层不可逆", "docker exec web find /app -delete"},
		{"kubectl delete", "kubectl delete pod web-0"},
		{"ssh 远端不可逆", "ssh web-1 'rm -rf /data'"},
		{"su -c 载荷不可逆", "su -c 'find / -delete'"},
	}
	for _, c := range high {
		t.Run(c.name, func(t *testing.T) {
			if got := AssessRisk("shell_execute", "", c.command); got != RiskHigh {
				t.Fatalf("AssessRisk(%q) = %q，want high（不可逆面漏判）", c.command, got)
			}
		})
	}

	low := []struct {
		name    string
		command string
	}{
		{"空命令", ""},
		{"只读列目录", "ls -la /tmp"},
		{"service restart 可逆", "service nginx restart"},
		{"systemctl status", "systemctl status nginx"},
		{"systemctl restart 可逆", "systemctl restart nginx"},
		{"非递归 rm 可逆", "rm /tmp/one-file"},
		{"kill123 不是 kill", "kill123"},
		{"df", "df -h"},
		{"cat", "cat /etc/hostname"},
	}
	for _, c := range low {
		t.Run(c.name, func(t *testing.T) {
			if got := AssessRisk("shell_execute", "", c.command); got != RiskLow {
				t.Fatalf("AssessRisk(%q) = %q，want low（判不可逆不得越界到可逆命令）", c.command, got)
			}
		})
	}
}

// TestAssessRiskUnevaluatedLongCommand 超长命令未进 AST ⇒ 保守 high。
//
// bashguard 的契约：未评估 ≠ 已判安全（10KB 上限外的命令不进解析器）。
// 若按 low 放行，超长前缀就能把 `rm -rf …` 藏出判定面——这是稳定可复现的
// 旁路，必须按保守侧处置（要确认，不是直接执行）。
func TestAssessRiskUnevaluatedLongCommand(t *testing.T) {
	long := strings.Repeat("true;", 2200) + "ls" // > 10KB 上限
	if len(long) <= 10*1024 {
		t.Fatalf("夹具不够长: %d", len(long))
	}
	if got := AssessRisk("shell_execute", "", long); got != RiskHigh {
		t.Fatalf("超长未评估命令应保守 high，got %q", got)
	}
}
