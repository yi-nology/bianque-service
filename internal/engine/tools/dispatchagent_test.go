package tools

// dispatch_agent 工具参数面单测（批次二百零九）：归属/caller 必在/执行缝透传——
// guard 三拒（未声明/自派/含孙辈原语）在 Runner.DispatchAgent+AgentDef 方法层覆盖。

import (
	"context"
	"encoding/json"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/mcpclient"
)

func TestNewDispatchAgentArgsAndMeta(t *testing.T) {
	var got struct {
		sessionID, caller, target, instruction string
	}
	tool, err := NewDispatchAgent(func(ctx context.Context, sessionID, caller, host, cluster, target, instruction string) (string, error) {
		got.sessionID, got.caller, got.target, got.instruction = sessionID, caller, target, instruction
		return "派工完成摘要", nil
	})
	if err != nil {
		t.Fatalf("构造失败: %v", err)
	}
	ctx := mcpclient.WithRequestMeta(context.Background(), map[string]any{
		mcpclient.MetaSessionID: "sess-1",
		mcpclient.MetaCaller:    "platform/generalist",
	})
	raw, err := tool.InvokableRun(ctx, `{"target":"specialists/memory-analysis","instruction":"查内存水位"}`)
	if err != nil {
		t.Fatalf("调用失败: %v", err)
	}
	if got.sessionID != "sess-1" || got.caller != "platform/generalist" || got.target != "specialists/memory-analysis" {
		t.Fatalf("透传不符: %+v", got)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(raw), &out); err == nil && out["ok"] == false {
		t.Fatalf("成功路径不应回 ok=false: %s", raw)
	}
}

func TestNewDispatchAgentGuardFails(t *testing.T) {
	tool, err := NewDispatchAgent(func(ctx context.Context, sessionID, caller, host, cluster, target, instruction string) (string, error) {
		return "", nil // 执行缝不应被触达
	})
	if err != nil {
		t.Fatalf("构造失败: %v", err)
	}
	// 缺 caller（ctx 无 meta）→ 拒
	raw, _ := tool.InvokableRun(context.Background(), `{"target":"specialists/memory-analysis","instruction":"x"}`)
	var out map[string]any
	_ = json.Unmarshal([]byte(raw), &out)
	if out["ok"] != false {
		t.Fatalf("缺 caller 应拒: %s", raw)
	}
	// 缺 session → 拒
	ctx2 := mcpclient.WithRequestMeta(context.Background(), map[string]any{mcpclient.MetaCaller: "platform/generalist"})
	raw2, _ := tool.InvokableRun(ctx2, `{"target":"specialists/memory-analysis","instruction":"x"}`)
	_ = json.Unmarshal([]byte(raw2), &out)
	if out["ok"] != false {
		t.Fatalf("缺 session 应拒: %s", raw2)
	}
}
