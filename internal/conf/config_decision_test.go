package conf

import (
	"strings"
	"testing"
	"time"
)

// TestDecisionMode 三态模式归一：未配/非法 ⇒ off（**非法值不静默放行**——
// 拼错的模式名等同「配了但不生效」，由 boot WARN 显性化）。
func TestDecisionMode(t *testing.T) {
	for _, tc := range []struct {
		mode string
		want string
	}{
		{"", DecisionModeOff},
		{"off", DecisionModeOff},
		{"shadow", DecisionModeShadow},
		{"active", DecisionModeActive},
		{"ACTIVE", DecisionModeActive},
		{"  active  ", DecisionModeActive},
		{"activ", DecisionModeOff},   // 拼错 ⇒ off
		{"actived", DecisionModeOff}, // 拼错 ⇒ off
		{"enabled", DecisionModeOff}, // 拼错 ⇒ off
	} {
		d := DecisionConfig{Mode: tc.mode}
		if got := d.DecisionMode(); got != tc.want {
			t.Errorf("mode %q ⇒ %q, want %q", tc.mode, got, tc.want)
		}
	}
	if (DecisionConfig{Mode: "off"}).DecisionOn() {
		t.Error("off 模式不应发起调用")
	}
	if !(DecisionConfig{Mode: "shadow"}).DecisionOn() {
		t.Error("shadow 模式应发起调用")
	}
	if !(DecisionConfig{Mode: "shadow"}).DecisionShadow() {
		t.Error("shadow 模式应标记为影子")
	}
	if (DecisionConfig{Mode: "active"}).DecisionShadow() {
		t.Error("active 模式不是影子模式")
	}
}

// TestDecisionAPIKeyEnv 密钥环境变量名缺省 BQ_DECISION_API_KEY（密钥不落配置文件）。
func TestDecisionAPIKeyEnv(t *testing.T) {
	if got := (DecisionConfig{}).DecisionAPIKeyEnv(); got != "BQ_DECISION_API_KEY" {
		t.Errorf("缺省 env 名 = %q, want BQ_DECISION_API_KEY", got)
	}
	if got := (DecisionConfig{APIKeyEnv: "MY_KEY"}).DecisionAPIKeyEnv(); got != "MY_KEY" {
		t.Errorf("显式 env 名 = %q, want MY_KEY", got)
	}
}

// TestDecisionEnvOverrides 环境变量覆盖决策段（密钥除外——密钥只经 env 名注入）。
func TestDecisionEnvOverrides(t *testing.T) {
	t.Setenv("BQ_DECISION_BASE_URL", "http://127.0.0.1:8000")
	t.Setenv("BQ_DECISION_MODEL", "multilingual")
	t.Setenv("BQ_DECISION_MODE", "shadow")
	t.Setenv("BQ_DECISION_TIMEOUT", "3s")
	t.Setenv("BQ_DECISION_MIN_CONFIDENCE", "0.75")
	c := &Config{}
	applyEnvOverrides(c)
	if c.Decision.BaseURL != "http://127.0.0.1:8000" {
		t.Errorf("base_url = %q", c.Decision.BaseURL)
	}
	if c.Decision.Model != "multilingual" {
		t.Errorf("model = %q", c.Decision.Model)
	}
	if c.Decision.DecisionMode() != DecisionModeShadow {
		t.Errorf("mode = %q", c.Decision.DecisionMode())
	}
	if time.Duration(c.Decision.Timeout) != 3*time.Second {
		t.Errorf("timeout = %v", time.Duration(c.Decision.Timeout))
	}
	if c.Decision.MinConfidence != 0.75 {
		t.Errorf("min_confidence = %v", c.Decision.MinConfidence)
	}
}

// TestDecisionEnvInvalidValuesIgnored env 值非法时**不覆盖**（保持 yaml 值）——
// 拼错的 env 值不该把配置改成另一个合法但错误的值。
func TestDecisionEnvInvalidValuesIgnored(t *testing.T) {
	t.Setenv("BQ_DECISION_MIN_CONFIDENCE", "1.5")
	t.Setenv("BQ_DECISION_TIMEOUT", "abc")
	c := &Config{}
	c.Decision.MinConfidence = 0.6
	c.Decision.Timeout = Duration(5 * time.Second)
	applyEnvOverrides(c)
	if c.Decision.MinConfidence != 0.6 {
		t.Errorf("非法 env 覆盖了 min_confidence: %v", c.Decision.MinConfidence)
	}
	if time.Duration(c.Decision.Timeout) != 5*time.Second {
		t.Errorf("非法 env 覆盖了 timeout: %v", time.Duration(c.Decision.Timeout))
	}
}

// TestDecisionValidate 启动期校验：模式非法 / 门槛越界 / 开了却没端点 ⇒ 拒启动。
func TestDecisionValidate(t *testing.T) {
	base := func() *Config {
		c := &Config{}
		c.Mode = "standalone"
		c.Approval.DefaultMode = "confirm"
		c.Storage.Mode = "sqlite"
		return c
	}
	c := base()
	c.Decision.Mode = "actived"
	if err := c.validate(); err == nil || !strings.Contains(err.Error(), "decision.mode") {
		t.Errorf("非法 mode 应拒启动，err=%v", err)
	}
	c = base()
	c.Decision.MinConfidence = 1.5
	if err := c.validate(); err == nil || !strings.Contains(err.Error(), "min_confidence") {
		t.Errorf("越界门槛应拒启动，err=%v", err)
	}
	c = base()
	c.Decision.Mode = DecisionModeActive
	if err := c.validate(); err == nil || !strings.Contains(err.Error(), "base_url") {
		t.Errorf("active 无端点应拒启动，err=%v", err)
	}
	c = base()
	c.Decision.Mode = DecisionModeShadow
	c.Decision.BaseURL = "http://127.0.0.1:8000"
	if err := c.validate(); err != nil {
		t.Errorf("合法配置不应拒启动: %v", err)
	}
}
