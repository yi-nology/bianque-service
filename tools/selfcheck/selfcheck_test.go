// selfcheck 测试（catalog 单源）：公共项 + 附加项（kb_api_key_set）+ 退出语义。
package selfcheck

import (
	"strings"
	"testing"
)

func TestChecksAskOpsPublicItems(t *testing.T) {
	checks := Checks("ask-ops")
	byName := map[string]Check{}
	for _, c := range checks {
		byName[c.Name] = c
	}
	c, ok := byName["tools_registered"]
	if !ok || !c.OK || !strings.Contains(c.Detail, "11 tools") {
		t.Fatalf("ask-ops tools_registered 应 11 工具 ok，got %+v", c)
	}
	if c, ok := byName["ssh_config_dir"]; !ok || !c.OK {
		t.Fatalf("ssh_config_dir 缺失或失败: %+v", c)
	}
	if _, ok := byName["kb_api_key_set"]; ok {
		t.Fatal("kb_api_key_set 不应出现在非 kb server")
	}
}

func TestChecksKnowledgeBaseHasAPIKeyHealthItem(t *testing.T) {
	found := false
	for _, c := range Checks("knowledge-base") {
		if c.Name == "kb_api_key_set" {
			found = true
			if !c.OK {
				t.Fatal("kb_api_key_set 是 health 语义，ok 恒 true")
			}
		}
	}
	if !found {
		t.Fatal("kb 缺 kb_api_key_set 检查项")
	}
}

func TestChecksUnknownServer(t *testing.T) {
	checks := Checks("nope")
	if len(checks) != 1 || checks[0].Name != "server_known" || checks[0].OK {
		t.Fatalf("未知 server 应单条 server_known 失败，got %+v", checks)
	}
}

func TestRunFailsWhenAnyCheckFails(t *testing.T) {
	if err := Run("nope"); err == nil || !strings.Contains(err.Error(), "server_known") {
		t.Fatalf("未知 server Run 应报 server_known 失败，got %v", err)
	}
}
