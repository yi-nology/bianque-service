package agents

// spawn 笼子方法单测（批次二百零九）：声明制许可/孙辈原语持有判定。

import "testing"

func TestSpawnableByCaller(t *testing.T) {
	d := AgentDef{SpawnableBy: []string{"platform/generalist"}}
	if !d.SpawnableByCaller("platform/generalist") {
		t.Fatal("声明的调用方应许可")
	}
	if d.SpawnableByCaller("specialists/io-analysis") {
		t.Fatal("未声明调用方应拒（缺省拒，权限即拓扑）")
	}
	empty := AgentDef{}
	if empty.SpawnableByCaller("platform/generalist") {
		t.Fatal("空白名单应全拒")
	}
}

func TestHasSpawnTool(t *testing.T) {
	withSpawn := AgentDef{Tools: []ToolGrant{{Server: "platform", Allow: []string{"search_knowledge", "dispatch_explore"}}}}
	if !withSpawn.HasSpawnTool() {
		t.Fatal("持有 spawn 原语应判定真")
	}
	clean := AgentDef{Tools: []ToolGrant{{Server: "ask-ops", Allow: []string{}}}}
	if clean.HasSpawnTool() {
		t.Fatal("无 spawn 原语应判定假")
	}
	otherServer := AgentDef{Tools: []ToolGrant{{Server: "platform", Allow: []string{"search_knowledge"}}}}
	if otherServer.HasSpawnTool() {
		t.Fatal("platform 面无 spawn 原语应判定假")
	}
}
