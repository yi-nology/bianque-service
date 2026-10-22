package conf

import (
	"os"
	"strings"
	"testing"
)

// TestDecisionEnvAutoInject 决策端点**自动注入**给工具面子进程：
// 声明了 BQ_DECISION_BASE_URL 白名单（纯名）的 server（如 decisionx）在进程 env
// 没有该变量时，自动拿到平台配置的 decision.base_url —— 同一个端点不必在
// conf 段与子进程 env 各配一次（两处不一致 ⇒ 工具面问的端点与路由用的不是同一个，
// 属最难查的漂移）。
func TestDecisionEnvAutoInject(t *testing.T) {
	t.Setenv("BQ_DECISION_BASE_URL", "") // 进程 env 未设
	t.Setenv("BQ_DECISION_MODEL", "")
	c := &Config{}
	c.Decision.BaseURL = "http://127.0.0.1:8000"
	c.Decision.Model = "multilingual"
	c.MCP.Servers = map[string]MCPServer{
		"decisionx": {Command: []string{"bianque-tools", "decisionx"}, Env: []string{"BQ_DECISION_BASE_URL", "BQ_DECISION_MODEL"}},
		"other":     {Command: []string{"x"}, Env: []string{"SOMETHING"}},
	}
	expandMCPRefs(c)
	env := c.MCP.Servers["decisionx"].Env
	got := ""
	gotModel := ""
	for _, e := range env {
		if strings.HasPrefix(e, "BQ_DECISION_BASE_URL=") {
			got = strings.TrimPrefix(e, "BQ_DECISION_BASE_URL=")
		}
		if strings.HasPrefix(e, "BQ_DECISION_MODEL=") {
			gotModel = strings.TrimPrefix(e, "BQ_DECISION_MODEL=")
		}
	}
	if got != "http://127.0.0.1:8000" {
		t.Errorf("决策端点未自动注入: env=%v", env)
	}
	if gotModel != "multilingual" {
		t.Errorf("决策模型名未自动注入: env=%v", env)
	}
	// 未声明该白名单的 server 不受影响（不越权注入）。
	for _, e := range c.MCP.Servers["other"].Env {
		if strings.HasPrefix(e, "BQ_DECISION_BASE_URL") {
			t.Errorf("未声明白名单的 server 不应被注入: %v", e)
		}
	}
}

// TestDecisionEnvNotOverrideExplicit 进程 env 里已显式设过 ⇒ 以运维显式值为准，
// 不被 conf 覆盖（运维的显式设置优先于平台配置）。
func TestDecisionEnvNotOverrideExplicit(t *testing.T) {
	t.Setenv("BQ_DECISION_BASE_URL", "http://explicit:9999")
	c := &Config{}
	c.Decision.BaseURL = "http://127.0.0.1:8000"
	c.MCP.Servers = map[string]MCPServer{
		"decisionx": {Command: []string{"bianque-tools", "decisionx"}, Env: []string{"BQ_DECISION_BASE_URL"}},
	}
	expandMCPRefs(c)
	env := c.MCP.Servers["decisionx"].Env
	if len(env) != 1 || env[0] != "BQ_DECISION_BASE_URL" {
		t.Errorf("进程 env 已有显式值时不应改写条目（保持纯名透传）: %v", env)
	}
}

// TestDecisionEnvNoEndpoint 未配 decision.base_url ⇒ 不注入（工具面如实报未配置，
// 不注入空串——空串会被子进程当成"配了但地址为空"）。
func TestDecisionEnvNoEndpoint(t *testing.T) {
	t.Setenv("BQ_DECISION_BASE_URL", "")
	c := &Config{}
	c.MCP.Servers = map[string]MCPServer{
		"decisionx": {Command: []string{"bianque-tools", "decisionx"}, Env: []string{"BQ_DECISION_BASE_URL"}},
	}
	expandMCPRefs(c)
	for _, e := range c.MCP.Servers["decisionx"].Env {
		if strings.HasPrefix(e, "BQ_DECISION_BASE_URL=") {
			t.Errorf("未配端点时不应注入: %v", e)
		}
	}
	_ = os.Getenv("BQ_DECISION_BASE_URL")
}
