package terminalx

import (
	"os"
	"path/filepath"
	"testing"
)

// withRulesFile 写规则文件 + 设 env，返回清理函数（恢复默认规则集并清 env）。
func withRulesFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "safety-rules.yaml")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(safetyRulesEnv, path)
	t.Cleanup(resetSafetyRules)
	return path
}

func TestExternalSafetyRules(t *testing.T) {
	t.Run("default when env unset", func(t *testing.T) {
		resetSafetyRules()
		if !CheckBlacklist("rm -rf /") {
			t.Fatal("默认黑名单应命中 rm -rf /")
		}
	})

	t.Run("external file replaces rule set", func(t *testing.T) {
		withRulesFile(t, `blacklist: ['^foocal$']
high_risk: ['barmac']
actions:
  medium: [zap]
  high: [smash]
  low: [peek]
`)
		loadExternalSafetyRules()
		if !CheckBlacklist("foocal") {
			t.Fatal("外部黑名单应命中 foocal")
		}
		if CheckBlacklist("rm -rf /") {
			t.Fatal("整体替换语义：默认规则不应再生效")
		}
		if got := AssessRisk("t", "", "barmac now"); got != RiskHigh {
			t.Fatalf("外部 high_risk 应命中 high，got %v", got)
		}
		if got := AssessRisk("t", "zap", ""); got != RiskMedium {
			t.Fatalf("外部 medium action 应命中，got %v", got)
		}
		if got := AssessRisk("t", "stop", ""); got != RiskLow {
			t.Fatalf("缺省段落=空集合：外部未配 high actions，stop 应落 low，got %v", got)
		}
	})

	t.Run("invalid regex falls back to defaults", func(t *testing.T) {
		withRulesFile(t, "blacklist: ['([bad']\n")
		loadExternalSafetyRules()
		if !CheckBlacklist("rm -rf /") {
			t.Fatal("非法正则应回退内置默认")
		}
	})

	t.Run("empty blacklist refused", func(t *testing.T) {
		withRulesFile(t, "blacklist: []\nhigh_risk: ['x']\n")
		loadExternalSafetyRules()
		if !CheckBlacklist("rm -rf /") {
			t.Fatal("空 blacklist 应拒绝加载并回退默认")
		}
	})

	t.Run("missing actions sections mean empty sets", func(t *testing.T) {
		withRulesFile(t, "blacklist: ['deadly']\n")
		loadExternalSafetyRules()
		if got := AssessRisk("t", "stop", "nothing"); got != RiskLow {
			t.Fatalf("未配 actions 时全部落 low（默认 low 兜底），got %v", got)
		}
	})

	t.Run("unreadable file falls back", func(t *testing.T) {
		t.Setenv(safetyRulesEnv, filepath.Join(t.TempDir(), "nope.yaml"))
		loadExternalSafetyRules()
		if !CheckBlacklist("rm -rf /") {
			t.Fatal("文件不可读应回退内置默认")
		}
	})
}
