// 节点检查器端点线缆契约（LoopForge 对标第二波）：清单不带全文 / 详情带全文 /
// 无产物 404 / 未知会话 404。服务层行为由 session_nodes_test 钉，本用例只钉接线
// 与 JSON 形状（report 键在清单里必须不出现）。
package bianque

import (
	"context"
	"net/http"
	"testing"

	"github.com/cloudwego/hertz/pkg/common/ut"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

func TestSessionNodeEndpointsWire(t *testing.T) {
	svc, db, h := queryFixture(t)
	if err := db.AutoMigrate(&model.ChainNodeResult{}); err != nil {
		t.Fatalf("migrate chain_node_result: %v", err)
	}
	sess := createSess(t, svc, "节点检查器线缆契约")
	for _, r := range []*model.ChainNodeResult{
		{SessionID: sess.SessionID, NodeID: "n2", ChainSlug: "wf/x", Ref: "expert:b", Status: "succeeded", Report: `{"conclusion":"b"}`},
		{SessionID: sess.SessionID, NodeID: "n1", ChainSlug: "wf/x", Ref: "expert:a", Status: "succeeded", Report: `{"conclusion":"a","evidence":[{"tool":"df","snippet":"/ 92%"}]}`},
	} {
		if err := repo.SaveChainNodeResult(context.Background(), db, r); err != nil {
			t.Fatalf("seed node result: %v", err)
		}
	}
	h.GET("/api/v1/sessions/:session_id/nodes", ListSessionNodes)
	h.GET("/api/v1/sessions/:session_id/nodes/:node_id", GetSessionNode)
	get := func(path string) *ut.ResponseRecorder {
		return ut.PerformRequest(h.Engine, http.MethodGet, path, nil)
	}

	// 清单：node_id 升序，report 键不出现（大报告不进列表）。
	w := get("/api/v1/sessions/" + sess.SessionID + "/nodes")
	if w.Code != http.StatusOK {
		t.Fatalf("清单应 200，实得 %d: %s", w.Code, w.Body.String())
	}
	env := decodeEnvelope(t, w.Body.Bytes())
	data, ok := env["data"].(map[string]any)
	if !ok {
		t.Fatalf("data 应为对象: %#v", env["data"])
	}
	nodes, ok := data["nodes"].([]any)
	if !ok || len(nodes) != 2 {
		t.Fatalf("nodes 应为 2 条: %#v", data["nodes"])
	}
	first, _ := nodes[0].(map[string]any)
	if first["node_id"] != "n1" {
		t.Fatalf("nodes 应按 node_id 升序，首条=%v", first["node_id"])
	}
	if _, has := first["report"]; has {
		t.Fatalf("清单不应带 report 全文: %#v", first)
	}

	// 详情：report 原文返回。
	w = get("/api/v1/sessions/" + sess.SessionID + "/nodes/n1")
	if w.Code != http.StatusOK {
		t.Fatalf("详情应 200，实得 %d: %s", w.Code, w.Body.String())
	}
	env = decodeEnvelope(t, w.Body.Bytes())
	detail, _ := env["data"].(map[string]any)
	rep, _ := detail["report"].(string)
	if rep != `{"conclusion":"a","evidence":[{"tool":"df","snippet":"/ 92%"}]}` {
		t.Fatalf("report 原文失真: %q", rep)
	}

	// 无产物节点：404（不是空壳 200）。
	if w = get("/api/v1/sessions/" + sess.SessionID + "/nodes/nope"); w.Code != http.StatusNotFound {
		t.Fatalf("无产物应 404，实得 %d: %s", w.Code, w.Body.String())
	}
	// 未知会话：404。
	if w = get("/api/v1/sessions/missing/nodes"); w.Code != http.StatusNotFound {
		t.Fatalf("未知会话应 404，实得 %d: %s", w.Code, w.Body.String())
	}
}
