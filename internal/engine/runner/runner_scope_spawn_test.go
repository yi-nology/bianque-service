package runner

import (
	"testing"
)

// 批739d：spawn 子代理独立引擎锚点——并行勘探互不踩 kernel 序号闸（43 实弹
// sess-1201-jsqt7xau「编排进度快照序号回退」根修）。
func TestInvocationScopeSpawnSuffix(t *testing.T) {
	base := RunRequest{SessionID: "sess-x", StepID: 7}
	withSpawn := RunRequest{SessionID: "sess-x", StepID: 7, SpawnScope: "sp-1-1"}
	a := invocationScope(base)
	b := invocationScope(withSpawn)
	if a != "sess-x#step:7" {
		t.Fatalf("主环锚点漂移: %q", a)
	}
	if b != "sess-x#step:7#spawn:sp-1-1" {
		t.Fatalf("spawn 锚点格式漂移: %q", b)
	}
	// 同父同锚点不同 spawn 必不同——并行子代理独立 Loop/闸/行。
	c := invocationScope(RunRequest{SessionID: "sess-x", StepID: 7, SpawnScope: "sp-1-2"})
	if b == c {
		t.Fatal("不同 SpawnScope 应派生不同锚点")
	}
	// 空 SpawnScope=存量行为不变。
	if invocationScope(RunRequest{SessionID: "sess-x"}) != "sess-x" {
		t.Fatal("空 SpawnScope 应保持会话级锚点不变")
	}
}
