//go:build decision_live

// 意图快路径的真机验收：把**真实**决策端点接进意图路由器。
//
// 为什么必须真机（单测证明不了的两件事）：
//  1. **候选集命中率**——决策模型必须从「路由候选集」里选出**恰好匹配**的标签；
//     选不中（标签拼写/别名/自造）就落回 LLM 面 ⇒ 表现为「配了决策模型但路由
//     一点没变」——**静默假生效**，单测用假端点永远看不到。
//  2. **槽位答案的口径**——真模型的 plan/target/task 答案要真能过枚举校验。
//
// 跑法：
//
//	BQ_DECISION_LIVE=1 BQ_DECISION_BASE_URL=http://127.0.0.1:8000 \
//	  go test -tags decision_live -v ./internal/engine/scheduler/intent/
package intent_test

import (
	"context"
	"os"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/decision"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/intent"
)

// liveDecisionRouter 装一个「决策面真接 + LLM 桩」的路由器。
func liveDecisionRouter(t *testing.T, minConf float64) *intent.IntentRouter {
	t.Helper()
	if os.Getenv("BQ_DECISION_LIVE") != "1" {
		t.Skip("未设 BQ_DECISION_LIVE=1")
	}
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	if err != nil {
		t.Fatal(err)
	}
	// LLM 桩：若决策模型命中则**不应**被调用；一旦被调用说明快路径没接管。
	stub := &routeStubModel{reply: `{"route":"io-analysis","confidence":0.88,"reason":"LLM 桩（不该被调用）"}`}
	r, err := intent.NewIntentRouter(stub, out.Reg.Routing())
	if err != nil {
		t.Fatal(err)
	}
	client, err := decision.New(decision.Config{
		BaseURL: os.Getenv("BQ_DECISION_BASE_URL"),
		APIKey:  os.Getenv("BQ_DECISION_API_KEY"),
		Model:   os.Getenv("BQ_DECISION_MODEL"),
		Timeout: 120 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.SetDecisionFace(intent.DecisionFaceSpec{
		Client:        client,
		Mode:          "active",
		MinConfidence: minConf,
	}); err != nil {
		t.Fatal(err)
	}
	return r
}

// TestLiveDecisionFastPath 真实输入集上的快路径表现（命中率 + 接管率）。
func TestLiveDecisionFastPath(t *testing.T) {
	r := liveDecisionRouter(t, 0.5)
	cases := []string{
		"生产环境那台机器内存一直在涨，帮我看下是不是内存泄漏",
		"k8s 集群里那批 pod 一直 CrashLoopBackOff",
		"数据库连接数打满了，帮我查一下",
		"线上接口 5xx 报警了，赶紧排查",
		"我想了解一下什么是 LVM",
		"帮我做一次全量健康巡检",
	}
	hit, adopted := 0, 0
	for _, in := range cases {
		start := time.Now()
		dec := r.Classify(context.Background(), in)
		cost := time.Since(start)
		// 决策树里的 decision 层节点告诉我们模型判成了什么、置信多少。
		detail := ""
		for _, n := range dec.Trace {
			if n.Layer == "decision" {
				detail = n.Detail
			}
		}
		t.Logf("输入=%q → source=%s target=%s 耗时=%v 决策层留痕=%q", in, dec.Source, dec.Target, cost, detail)
		if dec.Source == "decision" {
			adopted++
			hit++
		}
	}
	t.Logf("真机快路径：接管 %d/%d 条（source=decision 即决策模型直接选路）", adopted, len(cases))
	if adopted == 0 {
		t.Errorf("决策模型一条都没接管——查候选集/门槛/端点（fail-open 会静默回落 LLM 面）")
	}
}
