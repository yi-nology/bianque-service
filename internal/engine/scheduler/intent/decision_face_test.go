package intent_test

// 决策快路径（System One 协议决策模型）行为面测试。
//
// 判据面（四条，每条对应一种失效形态）：
//   ① 达门槛即采纳，且**LLM 分类调用真的没发生**（省一次调用是这个面的收益来源）；
//   ② 置信度不足 ⇒ 回落 LLM 面（决策模型不得阻断主链）；
//   ③ 端点故障 ⇒ 回落 LLM 面（fail-open）；
//   ④ 影子模式 ⇒ 行为零变更，但决策树留痕（先量后切的标准姿势）。

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/oagentkit/llm/decision"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/intent"
)

// fakeDecisionServer 假 System One 端点（协议同 Jev/Laya）。
func fakeDecisionServer(t *testing.T, status int, answers string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/systemone" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if status != http.StatusOK {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"error":"boom"}`))
			return
		}
		_, _ = w.Write([]byte(`{"model":"laya-english","answers":` + answers +
			`,"usage":{"input_tokens":80,"output_tokens":0}}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// decisionRouter 装一个带 LLM 桩 + 决策面的路由器。
func decisionRouter(t *testing.T, mode string, minConf float64, srv *httptest.Server) (*intent.IntentRouter, *routeStubModel) {
	t.Helper()
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	if err != nil {
		t.Fatal(err)
	}
	stub := &routeStubModel{reply: `{"route":"io-analysis","confidence":0.88,"reason":"LLM 桩判定","slots":{"plan":"false"}}`}
	r, err := intent.NewIntentRouter(stub, out.Reg.Routing())
	if err != nil {
		t.Fatal(err)
	}
	if srv != nil {
		client, err := decision.New(decision.Config{BaseURL: srv.URL, Timeout: 2 * 1e9})
		if err != nil {
			t.Fatal(err)
		}
		if err := r.SetDecisionFace(intent.DecisionFaceSpec{
			Client:        client,
			Mode:          mode,
			MinConfidence: minConf,
		}); err != nil {
			t.Fatal(err)
		}
	}
	return r, stub
}

// TestDecisionFaceActiveWins ① 达门槛即采纳决策结果，且 LLM 分类调用没发生。
func TestDecisionFaceActiveWins(t *testing.T) {
	srv := fakeDecisionServer(t, http.StatusOK,
		`{"route":{"type":"choice","choice":"fault-diagnosis","confidence":0.91,"probabilities":{"fault-diagnosis":0.95}},`+
			`"plan":{"type":"noul","noul":0.88}}`)
	r, stub := decisionRouter(t, "active", 0.6, srv)
	dec := r.Classify(context.Background(), "服务有点不对劲")
	if dec.Source != "decision" {
		t.Fatalf("达门槛应由决策模型胜出: %+v", dec)
	}
	if dec.Target != "workflow/fault-diagnosis" {
		t.Errorf("目标 = %q, want workflow/fault-diagnosis", dec.Target)
	}
	if !dec.WantPlan {
		t.Errorf("决策模型的 plan 槽（noul 0.88）应投影到 WantPlan: %+v", dec)
	}
	if s := dec.Slots[contract.SlotPlan]; s.Source != "decision" || s.Value != "true" {
		t.Errorf("plan 槽来源应为 decision: %+v", s)
	}
	if len(stub.got) != 0 {
		t.Errorf("决策模型胜出时不应再调 LLM 分类（省一次调用的收益没兑现）: %d 次", len(stub.got))
	}
	// 决策树留痕：层名必须区分决策面与 LLM 面（复盘要能归因）。
	found := false
	for _, n := range dec.Trace {
		if n.Layer == "decision" && n.Hit {
			found = true
		}
	}
	if !found {
		t.Errorf("决策树应留痕 decision 层: %+v", dec.Trace)
	}
}

// TestDecisionFaceLowConfidenceFallsBack ② 置信度不足 ⇒ 回落 LLM 面。
func TestDecisionFaceLowConfidenceFallsBack(t *testing.T) {
	srv := fakeDecisionServer(t, http.StatusOK,
		`{"route":{"type":"choice","choice":"fault-diagnosis","confidence":0.31}}`)
	r, stub := decisionRouter(t, "active", 0.6, srv)
	dec := r.Classify(context.Background(), "服务有点不对劲")
	if dec.Source != "llm" {
		t.Fatalf("低置信应回落 LLM 面: %+v", dec)
	}
	if len(stub.got) == 0 {
		t.Error("回落路径必须真的调了 LLM 分类")
	}
}

// TestDecisionFaceEndpointErrorFallsBack ③ 端点故障 ⇒ 回落 LLM 面（fail-open）。
func TestDecisionFaceEndpointErrorFallsBack(t *testing.T) {
	srv := fakeDecisionServer(t, http.StatusInternalServerError, "")
	r, stub := decisionRouter(t, "active", 0.6, srv)
	dec := r.Classify(context.Background(), "服务有点不对劲")
	if dec.Source != "llm" {
		t.Fatalf("端点故障应回落 LLM 面: %+v", dec)
	}
	if len(stub.got) == 0 {
		t.Error("回落路径必须真的调了 LLM 分类")
	}
	// 决策树应留痕失败原因（可复盘：端点挂了还是模型没答）。
	found := false
	for _, n := range dec.Trace {
		if n.Layer == "decision" && strings.Contains(n.Detail, "失败") {
			found = true
		}
	}
	if !found {
		t.Errorf("决策树应留痕决策面失败: %+v", dec.Trace)
	}
}

// TestDecisionFaceShadowDoesNotAdopt ④ 影子模式：行为零变更（LLM 胜出），
// 但决策树留痕（先量一致率与延迟，再切 active）。
func TestDecisionFaceShadowDoesNotAdopt(t *testing.T) {
	srv := fakeDecisionServer(t, http.StatusOK,
		`{"route":{"type":"choice","choice":"fault-diagnosis","confidence":0.95}}`)
	r, stub := decisionRouter(t, "shadow", 0.6, srv)
	dec := r.Classify(context.Background(), "服务有点不对劲")
	if dec.Source != "llm" {
		t.Fatalf("影子模式不得改变行为（应仍由 LLM 胜出）: %+v", dec)
	}
	if len(stub.got) == 0 {
		t.Error("影子模式仍走 LLM 面")
	}
	found := false
	for _, n := range dec.Trace {
		if n.Layer == "decision" && strings.Contains(n.Detail, "影子") {
			found = true
		}
	}
	if !found {
		t.Errorf("影子模式应在决策树留痕: %+v", dec.Trace)
	}
}

// TestDecisionFaceBadMode 非法模式 ⇒ 装配拒绝（不静默当成 off）。
func TestDecisionFaceBadMode(t *testing.T) {
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	if err != nil {
		t.Fatal(err)
	}
	r, err := intent.NewIntentRouter(nil, out.Reg.Routing())
	if err != nil {
		t.Fatal(err)
	}
	srv := fakeDecisionServer(t, http.StatusOK, `{}`)
	client, err := decision.New(decision.Config{BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.SetDecisionFace(intent.DecisionFaceSpec{Client: client, Mode: "actived", MinConfidence: 0.6}); err == nil {
		t.Error("非法 mode 应拒绝装配")
	}
	if err := r.SetDecisionFace(intent.DecisionFaceSpec{Mode: "active", MinConfidence: 0.6}); err == nil {
		t.Error("active 但无客户端应拒绝装配（配了不生效是静默假生效）")
	}
	if err := r.SetDecisionFace(intent.DecisionFaceSpec{Client: client, Mode: "active", MinConfidence: 1.5}); err == nil {
		t.Error("越界门槛应拒绝装配")
	}
}

// TestDecisionFaceDefaultThreshold min_confidence **未配置**（0）⇒ 用缺省门槛，
// 不能当成非法值拒掉。
//
// 为什么钉这条：conf 的 min_confidence 是 0 值字段（未配置即 0）。装配侧若把 0
// 判非法 → 装配失败 → **「配了 base_url + mode 却完全不生效」**，只留一行 WARN。
// 这正是本仓反复治理的「静默假生效」形态。
//
// 判据用概率分布构造出**恰好 0.505** 的本地口径置信度（3 选 1，p_top=0.67 ⇒
// (3×0.67−1)/2=0.505）：> 缺省 0.5（采纳）、< 0.6（若缺省被写成 0.6 则不采纳）——
// 两条口径都能被这条用例区分。
func TestDecisionFaceDefaultThreshold(t *testing.T) {
	srv := fakeDecisionServer(t, http.StatusOK,
		`{"route":{"type":"choice","choice":"fault-diagnosis","probabilities":{"fault-diagnosis":0.67,"other":0.2,"third":0.13}}}`)
	r, _ := decisionRouter(t, "active", 0, srv) // 0 = 未配置
	dec := r.Classify(context.Background(), "服务有点不对劲")
	if dec.Source != "decision" {
		t.Fatalf("未配门槛时应走缺省 0.5（本地口径 0.505 达线）并接管: %+v", dec)
	}
}

// TestDecisionFaceRejectsOutOfRange 越界门槛仍须拒（负值/大于 1 是拼错，不是「未配置」）。
func TestDecisionFaceRejectsOutOfRange(t *testing.T) {
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	if err != nil {
		t.Fatal(err)
	}
	r, err := intent.NewIntentRouter(nil, out.Reg.Routing())
	if err != nil {
		t.Fatal(err)
	}
	srv := fakeDecisionServer(t, http.StatusOK, `{}`)
	client, err := decision.New(decision.Config{BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.SetDecisionFace(intent.DecisionFaceSpec{Client: client, Mode: "active", MinConfidence: -0.1}); err == nil {
		t.Error("负门槛应拒绝装配")
	}
	if err := r.SetDecisionFace(intent.DecisionFaceSpec{Client: client, Mode: "active", MinConfidence: 1.5}); err == nil {
		t.Error("大于 1 的门槛应拒绝装配")
	}
	if err := r.SetDecisionFace(intent.DecisionFaceSpec{Client: client, Mode: "active", MinConfidence: 0}); err != nil {
		t.Errorf("0（未配置）应被接受并用缺省: %v", err)
	}
}
