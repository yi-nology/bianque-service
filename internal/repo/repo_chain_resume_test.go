package repo

// 链断点续跑锚点（ChainResume）的行为判定（覆盖率补齐批次）：
//
// 钉的是**降级口径与序列化契约**：
//  1. GetChainResume 无行 ⇒ (nil, nil)（调用方按「无锚点」降级，不是 404）；
//  2. SaveChainResume 一会话一行（Save 整行覆写）；DeleteChainResume 删锚点；
//  3. ChainResumeNodes 解析畸形 JSON ⇒ **nil（空列表）**，不因单会话脏数据阻断装配；
//     nil 行 / 空串 ⇒ nil；
//  4. SetChainResumeNodes 序列化 path/ref/report 三字段（旧→新顺序保留）。

import (
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// 判据 1：存取删——无行降级 (nil, nil)。
func TestChainResumeLifecycle(t *testing.T) {
	db, ctx := repoFixture(t)
	got, err := GetChainResume(ctx, db, "s1")
	if err != nil || got != nil {
		t.Fatalf("无锚点应返 (nil, nil): %+v %v", got, err)
	}
	row := &model.ChainResume{SessionID: "s1", ChainSlug: "chain-a", InputSHA: "sha-1"}
	SetChainResumeNodes(row, []ChainResumeNode{{Path: "2", Ref: "k8sgpt", Report: `{"ok":1}`}})
	if err := SaveChainResume(ctx, db, row); err != nil {
		t.Fatal(err)
	}
	got, err = GetChainResume(ctx, db, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.ChainSlug != "chain-a" || got.InputSHA != "sha-1" {
		t.Fatalf("锚点应如实返回: %+v", got)
	}
	nodes := ChainResumeNodes(got)
	if len(nodes) != 1 || nodes[0].Path != "2" || nodes[0].Ref != "k8sgpt" {
		t.Fatalf("节点进度应可还原: %+v", nodes)
	}
	if err := DeleteChainResume(ctx, db, "s1"); err != nil {
		t.Fatal(err)
	}
	got, err = GetChainResume(ctx, db, "s1")
	if err != nil || got != nil {
		t.Fatalf("删除后应无锚点: %+v %v", got, err)
	}
}

// 判据 2：畸形/空数据一律降级为空列表（不阻断装配）。
func TestChainResumeNodesDegradesOnMalformed(t *testing.T) {
	if got := ChainResumeNodes(nil); got != nil {
		t.Fatalf("nil 行应降级: %+v", got)
	}
	if got := ChainResumeNodes(&model.ChainResume{Nodes: ""}); got != nil {
		t.Fatalf("空串应降级: %+v", got)
	}
	if got := ChainResumeNodes(&model.ChainResume{Nodes: "{不是 JSON"}); got != nil {
		t.Fatalf("畸形 JSON 应降级为空列表: %+v", got)
	}
}

// 判据 3：序列化保留顺序与三字段。
func TestSetChainResumeNodesSerializesInOrder(t *testing.T) {
	row := &model.ChainResume{SessionID: "s1"}
	SetChainResumeNodes(row, []ChainResumeNode{
		{Path: "2", Ref: "a", Report: "r1"},
		{Path: "2/then/0", Ref: "b", Report: "r2"},
	})
	nodes := ChainResumeNodes(row)
	if len(nodes) != 2 {
		t.Fatalf("应序列化两条: %+v", nodes)
	}
	if nodes[0].Path != "2" || nodes[1].Path != "2/then/0" {
		t.Fatalf("应保留旧→新顺序: %+v", nodes)
	}
	if nodes[1].Ref != "b" || nodes[1].Report != "r2" {
		t.Fatalf("三字段应如实序列化: %+v", nodes[1])
	}
}
