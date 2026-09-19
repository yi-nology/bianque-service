package terminalx

import (
	"testing"
	"time"
)

// ---------- 黑名单（Python check_blacklist 用例逐条对拍，期望值由
// `python3 -c "from safety import check_blacklist; ..."` 实跑取证） ----------

func TestCheckBlacklist(t *testing.T) {
	cases := []struct {
		cmd  string
		want bool
	}{
		// 6 个正则各出正例
		{"rm -rf /", true},                     // rm\s+-rf\s+/\s*$
		{"rm -rf  /", true},                    // \s+ 吃多空格
		{"rm -rf / ", true},                    // 尾随空格由 \s* 吃掉
		{"rm -rf /\n", true},                   // 尾随换行：\s* 吃 \n 后 $ 在真串尾命中（Python/Go 行为一致，已实证）
		{"sudo rm -rf /", true},                // re.search 非锚定，前缀无关
		{"rm -rf /*", true},                    // rm\s+-rf\s+/\*
		{"echo x; rm -rf /*", true},            // 串中间命中
		{"mkfs", true},                         // mkfs
		{"mkfs.ext4 /dev/sda1", true},          // 子串命中
		{"dd if=/dev/zero of=/dev/sda", true},  // dd if=/dev/zero of=/dev/
		{"dd if=/dev/zero of=/dev/sdb1", true}, // of=/dev/ 前缀即可
		{":(){ :|:& };:", true},                // fork bomb 原文
		{"bash -c ':(){ :|:& };:'", true},      // fork bomb 内嵌
		{"> /dev/sda", true},                   // >\s*/dev/sd[a-z]
		{">/dev/sdb", true},                    // 无空格 + 末盘符
		// 非 ASCII 归一化：Python3 re 的 \s/\d 为 Unicode 类而 RE2 的 Perl 类
		// 仅 ASCII——归一化后必须同样命中，闭掉黑名单 fail-open（期望值由
		// Python 实跑取证）
		{"rm\u00a0-rf /", true},                    // NBSP 当空白：Python True
		{"rm\u3000-rf /*", true},                   // 全角空格当空白：Python True
		{"dd\u2009if=/dev/zero of=/dev/sda", true}, // 细空格（Zs）当空白
		{"rm\x1c-rf\x1c/", true},                   // C0 分隔符（FS/GS/RS/US）：Python \s 命中（'\x1c'.isspace()=True，实跑取证）而 RE2 \s 不认——归一化折叠后必须同样命中，闭 fail-open
		// 反例（含边界）
		{"rm -rf /tmp", false},      // 根目录之外不黑名单（HIGH 而非 BLACKLISTED）
		{"rm\u00a0-rf /tmp", false}, // NBSP 归一化后仍是 /tmp，不黑名单
		{"rm file.txt", false},      //
		{"RM -RF /", false},         // 全部大小写敏感
		{"mkfoo", false},            // mkfs 非前缀模糊
		{"dd if=/dev/zero of=/tmp/x.img", false},
		{":(){ :|:& };", false}, // fork bomb 缺尾冒号
		{">/dev/sd", false},     // [a-z] 需一个盘符
		{">/dev/sd1", false},    // 数字不算盘符
		{"", false},             // 空串恒否
	}
	for _, c := range cases {
		if got := CheckBlacklist(c.cmd); got != c.want {
			t.Errorf("CheckBlacklist(%q) = %v, want %v", c.cmd, got, c.want)
		}
	}
}

// ---------- 风险评级矩阵（Python assess_risk 顺序：命令 HIGH_RISK 优先于 action） ----------

func TestAssessRisk(t *testing.T) {
	cases := []struct {
		name    string
		tool    string
		action  string
		command string
		want    Risk
	}{
		// 命令命中 HIGH_RISK → high（压过 action）
		{"命令优先-low action 也 high", "shell_execute", "status", "rm -rf x", RiskHigh},
		{"kill -9 PID", "shell_execute", "", "kill -9 1234", RiskHigh},
		{"kill PID 无负号", "shell_execute", "", "kill 1234", RiskHigh},
		{"kill123 无空白不命中", "shell_execute", "", "kill123", RiskLow},
		// 非 ASCII 数字：Python \d 匹配 Unicode Nd 类（Python 实跑 high），
		// RE2 仅 ASCII——归一化折成 0-9 后必须同样评 high，闭降级方向
		{"kill -١٢٣ ١٢٣ 非ASCII数字", "shell_execute", "", "kill -\u0661\u0662\u0663 ١٢٣", RiskHigh},
		{"service x stop", "service_manager", "start", "service nginx stop", RiskHigh},
		{"systemctl stop", "service_manager", "start", "systemctl stop nginx", RiskHigh},
		{"service restart 不命中", "service_manager", "", "service nginx restart", RiskLow},
		{"rm -rf 多空格仍命中", "shell_execute", "", "rm -rf  x", RiskHigh},
		// action 分级
		{"action stop", "service_manager", "stop", "", RiskHigh},
		{"action delete", "file_manager", "delete", "", RiskHigh},
		{"action disable", "config_manager", "disable", "", RiskHigh},
		{"action install", "package_manager", "install", "", RiskMedium},
		{"action remove", "package_manager", "remove", "", RiskMedium},
		{"action chmod", "file_manager", "chmod", "", RiskMedium},
		{"action set", "config_manager", "set", "", RiskMedium},
		{"action status", "service_manager", "status", "", RiskLow},
		{"action create", "file_manager", "create", "", RiskLow},
		{"action backup", "system_manager", "backup", "", RiskLow},
		{"restore 不在任何集合→low", "system_manager", "restore", "", RiskLow},
		{"start 不在任何集合→low", "service_manager", "start", "", RiskLow},
		{"空 action 默认 low", "shell_execute", "", "", RiskLow},
	}
	for _, c := range cases {
		if got := AssessRisk(c.tool, c.action, c.command); got != c.want {
			t.Errorf("%s: AssessRisk(%q, %q, %q) = %q, want %q", c.name, c.tool, c.action, c.command, got, c.want)
		}
	}
}

// ---------- C0 分隔符归一化（finding M2）：ASCII 快路径闭合 \x1c-\x1f fail-open 一引 ----------

func TestNormalizeForMatchC0Separators(t *testing.T) {
	// 归一化本身：0x1c-0x1f 折叠为空格，其余 ASCII 逐字节不变
	if got := normalizeForMatch("rm\x1c-rf\x1c/"); got != "rm -rf /" {
		t.Errorf("normalizeForMatch C0 分隔符 = %q, want %q", got, "rm -rf /")
	}
	if got := normalizeForMatch("echo ok"); got != "echo ok" {
		t.Errorf("常规 ASCII 应逐字节原样, got %q", got)
	}
	// 黑名单命中（Python re \s 对 '\x1c' 命中，实跑 True）
	if !CheckBlacklist("rm\x1c-rf\x1c/") {
		t.Error(`CheckBlacklist("rm\x1c-rf\x1c/") = false, want true（Python 同输入 True）`)
	}
	// 常规 ASCII 命令回归：黑名单与 HIGH_RISK 路径行为不变
	if CheckBlacklist("rm -rf /tmp") {
		t.Error("rm -rf /tmp 不应命中黑名单")
	}
	if got := AssessRisk("shell_execute", "", "rm -rf /tmp"); got != RiskHigh {
		t.Errorf("rm -rf /tmp 应评 high, got %q", got)
	}
	if got := AssessRisk("shell_execute", "", "echo ok"); got != RiskLow {
		t.Errorf("echo ok 应评 low, got %q", got)
	}
}

// ---------- 令牌生命周期 ----------

// withStore 取进程内单例，经 SetNow 注入以 base 为起点的假时钟并清空令牌表
// （测试间隔离），结束时恢复时钟与令牌表。返回单例与可推进的时钟指针。
func withStore(t *testing.T, base time.Time) (*TokenStore, *time.Time) {
	t.Helper()
	s := NewTokenStore()
	origNow := s.now
	origTokens := s.tokens
	clock := base
	s.SetNow(func() time.Time { return clock })
	s.mu.Lock()
	s.tokens = make(map[string]tokenPayload)
	s.mu.Unlock()
	t.Cleanup(func() {
		s.SetNow(origNow)
		s.mu.Lock()
		s.tokens = origTokens
		s.mu.Unlock()
	})
	return s, &clock
}

func isHex32(s string) bool {
	if len(s) != 32 {
		return false
	}
	for _, ch := range s {
		if (ch < '0' || ch > '9') && (ch < 'a' || ch > 'f') {
			return false
		}
	}
	return true
}

func TestTokenCreateValidate(t *testing.T) {
	base := time.Unix(1700000000, 0)
	s, _ := withStore(t, base)

	tok := s.Create("shell_execute", "stop", "web01", "重启服务")
	if !isHex32(tok) {
		t.Fatalf("Create 返回 %q，期望 32 位小写 hex（secrets.token_hex(16) 等价）", tok)
	}
	if got := s.Validate(tok, "shell_execute", "stop", "web01"); !got {
		t.Fatalf("匹配 tool/action/host 的 Validate = false, want true")
	}
	// pop 一次性：同 token 第二次验证必须失败
	if got := s.Validate(tok, "shell_execute", "stop", "web01"); got {
		t.Fatalf("令牌一次性：复用已消费 token 的 Validate = true, want false")
	}
}

func TestTokenEmptyActionBinding(t *testing.T) {
	base := time.Unix(1700000000, 0)
	s, _ := withStore(t, base)

	// action 空串 = Python None：None 绑定既匹配 None 也拒绝其他 action
	tok := s.Create("shell_execute", "", "web01", "执行命令")
	if got := s.Validate(tok, "shell_execute", "", "web01"); !got {
		t.Errorf("空 action 精确匹配 Validate = false, want true")
	}
	tok2 := s.Create("shell_execute", "", "web01", "执行命令")
	if got := s.Validate(tok2, "shell_execute", "stop", "web01"); got {
		t.Errorf("空 action 绑定遇到非空 action 应不匹配（got true）")
	}
}

func TestTokenMismatchConsumes(t *testing.T) {
	base := time.Unix(1700000000, 0)
	s, _ := withStore(t, base)

	tok := s.Create("shell_execute", "stop", "web01", "重启服务")
	// 三重绑定各自不匹配 → false
	if got := s.Validate(tok, "file_manager", "stop", "web01"); got {
		t.Errorf("tool 不匹配应 false")
	}
	// Python pop 在前：验证失败也消费令牌——修正绑定后再验仍为 false
	if got := s.Validate(tok, "shell_execute", "stop", "web01"); got {
		t.Errorf("失败的 Validate 也 pop 令牌，二次验证应 false（got true）")
	}

	tok2 := s.Create("shell_execute", "stop", "web01", "重启服务")
	if got := s.Validate(tok2, "shell_execute", "delete", "web01"); got {
		t.Errorf("action 不匹配应 false")
	}
	tok3 := s.Create("shell_execute", "stop", "web01", "重启服务")
	if got := s.Validate(tok3, "shell_execute", "stop", "db01"); got {
		t.Errorf("host 不匹配应 false")
	}
	// 未知 token
	if got := s.Validate("deadbeef", "shell_execute", "stop", "web01"); got {
		t.Errorf("不存在的 token 应 false")
	}
}

func TestTokenTTL(t *testing.T) {
	base := time.Unix(1700000000, 0)
	s, clock := withStore(t, base)

	// 边界：恰好 300s 未过期（Python now-created > TTL 为严格大于）
	tok := s.Create("shell_execute", "stop", "web01", "重启服务")
	*clock = base.Add(300 * time.Second)
	if got := s.Validate(tok, "shell_execute", "stop", "web01"); !got {
		t.Errorf("TTL 恰好 300s 应仍有效（严格大于语义）")
	}

	// 超时 1s 即拒（时钟先拨回 base 再创建，令牌 created_at = base）
	*clock = base
	tok2 := s.Create("shell_execute", "stop", "web01", "重启服务")
	*clock = base.Add(301 * time.Second)
	if got := s.Validate(tok2, "shell_execute", "stop", "web01"); got {
		t.Errorf("301s 应过期拒绝")
	}
}

func TestTokenPurgeOnCreate(t *testing.T) {
	base := time.Unix(1700000000, 0)
	s, clock := withStore(t, base)

	tokA := s.Create("shell_execute", "stop", "web01", "旧令牌")
	*clock = base.Add(600 * time.Second)
	s.Create("shell_execute", "stop", "web01", "新令牌触发惰性清扫")
	// A 已过期且被清扫：即便绑定全对也必须 false
	if got := s.Validate(tokA, "shell_execute", "stop", "web01"); got {
		t.Errorf("过期令牌应拒绝（Create 时惰性清扫）")
	}
	if n := len(s.tokens); n != 1 {
		t.Errorf("清扫后令牌表应只剩 1 个新令牌，实际 %d", n)
	}
}

func TestTokenStoreSingleton(t *testing.T) {
	if ts1, ts2 := NewTokenStore(), NewTokenStore(); ts1 != ts2 {
		t.Errorf("NewTokenStore 应返回进程内单例（Python 模块级 _token_store 等价）")
	}
}
