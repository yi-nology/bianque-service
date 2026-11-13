package main

// 决策面装配层测试（组合根面）：conf decision 段 → 决策模型客户端 → 意图快路径。
//
// 为什么这层要单独钉：装配层是**「配了却不生效」最容易发生的地方**——conf 段存在、
// 模式开了、但客户端没建起来或没接进路由器 ⇒ 平台照常跑，路由一点没变，指标上只
// 看到 decision_total 恒零。装配层的门禁面就是「**状态与行为都要对**」：
// 状态=装配态 gauge 四态互斥；行为=真的由决策模型接管路由。

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/oekit/logx"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/conf"
	intentpkg "git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/intent"
)

// fakeSystemOne 假 System One 端点（协议同 Jev/Laya）。
func fakeSystemOne(t *testing.T, answers string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/systemone" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"laya-english","answers":` + answers +
			`,"usage":{"input_tokens":80,"output_tokens":0}}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// decisionTestRouter 造一个**无 LLM**的意图路由器（决策面不依赖 LLM，见
// decision_face.go 的解耦说明）。
func decisionTestRouter(t *testing.T) *intentpkg.IntentRouter {
	t.Helper()
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	if err != nil {
		t.Fatal(err)
	}
	r, err := intentpkg.NewIntentRouter(nil, out.Reg.Routing())
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// TestSetDecisionFaceActive 装配层闭环：conf → 客户端 → 快路径 → 真接管路由。
func TestSetDecisionFaceActive(t *testing.T) {
	srv := fakeSystemOne(t,
		`{"route":{"type":"choice","choice":"fault-diagnosis","confidence":0.9,"probabilities":{"fault-diagnosis":0.95}},`+
			`"plan":{"type":"noul","noul":0.9}}`)
	cfg := &conf.Config{}
	cfg.Decision.Mode = conf.DecisionModeActive
	cfg.Decision.BaseURL = srv.URL
	cfg.Decision.MinConfidence = 0.5
	log := logx.NewSlogLogger("bianque-test")
	r := decisionTestRouter(t)
	setDecisionFace(r, cfg, log)
	dec := r.Classify(context.Background(), "服务有点不对劲")
	if dec.Source != "decision" {
		t.Fatalf("装配后应由决策模型接管路由（无 LLM 也该生效）: %+v", dec)
	}
	if dec.Target != "workflow/fault-diagnosis" {
		t.Errorf("目标 = %q, want workflow/fault-diagnosis", dec.Target)
	}
	if !dec.WantPlan {
		t.Errorf("决策模型的 plan 槽应投影到 WantPlan: %+v", dec)
	}
}

// TestSetDecisionFaceOff 模式关 ⇒ 不装配（行为面零变化：走确定性词表层）。
func TestSetDecisionFaceOff(t *testing.T) {
	cfg := &conf.Config{}
	cfg.Decision.Mode = conf.DecisionModeOff
	log := logx.NewSlogLogger("bianque-test")
	r := decisionTestRouter(t)
	setDecisionFace(r, cfg, log)
	dec := r.Classify(context.Background(), "服务有点不对劲")
	if dec.Source == "decision" {
		t.Fatalf("off 模式不应有决策来源: %+v", dec)
	}
}

// TestSetDecisionFaceMissingEndpoint 开了却没端点 ⇒ 如实落 unconfigured，
// **不静默假装生效**（装配层不 panic、不阻断启动）。
func TestSetDecisionFaceMissingEndpoint(t *testing.T) {
	cfg := &conf.Config{}
	cfg.Decision.Mode = conf.DecisionModeActive
	cfg.Decision.MinConfidence = 0.5
	log := logx.NewSlogLogger("bianque-test")
	r := decisionTestRouter(t)
	setDecisionFace(r, cfg, log)
	dec := r.Classify(context.Background(), "服务有点不对劲")
	if dec.Source == "decision" {
		t.Fatalf("没端点时不应有决策来源: %+v", dec)
	}
}

// TestDecisionFaceEndpointDown 端点故障 ⇒ 回落确定性路径（fail-open）。
func TestDecisionFaceEndpointDown(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	cfg := &conf.Config{}
	cfg.Decision.Mode = conf.DecisionModeActive
	cfg.Decision.BaseURL = srv.URL
	cfg.Decision.MinConfidence = 0.5
	log := logx.NewSlogLogger("bianque-test")
	r := decisionTestRouter(t)
	setDecisionFace(r, cfg, log)
	dec := r.Classify(context.Background(), "服务有点不对劲")
	if dec.Source == "decision" {
		t.Fatalf("端点故障不应有决策来源: %+v", dec)
	}
	found := false
	for _, n := range dec.Trace {
		if n.Layer == "decision" && strings.Contains(n.Detail, "失败") {
			found = true
		}
	}
	if !found {
		t.Errorf("决策树应留痕端点失败（可复盘）: %+v", dec.Trace)
	}
}
