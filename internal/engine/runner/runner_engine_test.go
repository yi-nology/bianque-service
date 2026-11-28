package runner

import (
	"context"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/engine/runtimeface"
	"git.enjoye.top/enjoydream/bianque/internal/llm"
)

// TestRunAgentLoopEnginePath（批714）：注入 Engine ⇒ loop 路径升级为持久会话
// 形态——OnAgentLoop 显形走了 loop（used=true）；快照落 engine 库（Status 可
// 读出 succeeded）；同环节第二次 Run 在同一锚点续跑（快照序号只增不减）。
func TestRunAgentLoopEnginePath(t *testing.T) {
	ctx := context.Background()
	eng, err := runtimeface.NewEngine(ctx, runtimeface.EngineConfig{})
	if err != nil {
		t.Fatalf("引擎装配失败: %v", err)
	}
	defer func() { _ = eng.Close() }()
	mock := &loopMock{inner: llm.NewMockChatModel()}
	r := loopRunner(t, mock).WithEngine(eng)

	req := baseReq("platform/ask-ops")
	var used bool
	req.OnAgentLoop = func(_ string, _, _ int, u bool) { used = u }
	if _, err := r.Run(ctx, req); err != nil {
		t.Fatalf("Run 失败: %v", err)
	}
	if !used {
		t.Fatalf("注入引擎后应走 loop（used=true）")
	}

	// 快照落库：Status 可读出 succeeded（持久形态的结构证据）。
	st, err := eng.Status(ctx, invocationScope(req))
	if err != nil {
		t.Fatalf("Status 失败: %v", err)
	}
	if !st.Exists || st.Status != "succeeded" || st.Seq == 0 {
		t.Fatalf("快照应存活且 succeeded, got %+v", st)
	}

	// 同锚点续跑：同环节再次 Run（模拟协议重试/续跑形态）——快照序号只增。
	if _, err := r.Run(ctx, req); err != nil {
		t.Fatalf("续跑 Run 失败: %v", err)
	}
	st2, err := eng.Status(ctx, invocationScope(req))
	if err != nil {
		t.Fatalf("续跑 Status 失败: %v", err)
	}
	if !st2.Exists || st2.Seq < st.Seq {
		t.Fatalf("续跑后快照序号应不回退, got %+v (首跑 %+v)", st2, st)
	}
}
