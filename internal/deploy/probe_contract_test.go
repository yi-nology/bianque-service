// probe_contract_test.go —— 探活响应解析的**契约测试**。
//
// # 为什么这个文件单独存在，且必须驱真实 handler
//
// healthSummary 此前按一个**手写的扁平形态**解析：
//
//	{"status":"degraded","checks":{"db":{"status":"down","message":"ping failed"}}}
//
// 而 /health 的真实响应是 **ekit 统一信封**（status 与 checks 都在 data 下、
// checks 是数组、单项详情在 error 字段）。手写形态与真实形态不符 → 解析器
// 在真实响应上**只捞得到顶层 message**，逐项失败项整个丢失：
// 探活报告只剩一句 "service degraded"，看不出**是哪一项坏了**——
// 而这恰恰是探活存在的理由。
//
// 失效形态是**静默**的：不报错、不空、报告照样出得来，只是关键信息被丢掉。
//
// # 纪律：夹具不许手写
//
// 手写夹具就是**给错误的判据面发通行证**——它按「我以为的形态」写，
// 于是解析器与夹具一起错，永远绿。故此处**直接驱动真实的 oekit/hertz
// health handler** 产出响应体：形态由**生产者**说了算，解析器跟着生产者走。
// 上游改形态 → 本用例变红 → 消费方被迫跟进，而不是静默退化。
package deploy

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/oekit/hertz/health"
)

// realHealthBody 用真实的 hertz health handler 产出一份响应体（信封形态）。
//
// 走的是生产同一份代码（oekit/hertz health.NewHealthHandler），故本用例
// 断言的是**真契约**，不是手写形态的自说自话。
func realHealthBody(t *testing.T, checkers ...*health.Checker) []byte {
	t.Helper()
	h := health.NewHealthHandler(health.WithCheckers(checkers...))
	c := &app.RequestContext{}
	h(context.Background(), c)
	return c.Response.Body()
}

// TestHealthSummaryReadsRealEnvelope 真实信封形态下，必须摘出
// **逐项失败项**（哪一项坏了 + 其状态）。
//
// 变异验证：把 healthSummary 改回只认扁平形态 → 本用例变红
// （摘不到 mcp-tools 这一项）。
func TestHealthSummaryReadsRealEnvelope(t *testing.T) {
	body := realHealthBody(t,
		health.NamedChecker("db", func(context.Context) error { return nil }),
		health.NamedChecker("mcp-tools", func(context.Context) error {
			return health.Degraded(errors.New("url server 超时"))
		}),
	)

	got := healthSummary(body)
	if !strings.Contains(got, "degraded") {
		t.Fatalf("应摘出 degraded 状态，实际: %q（body=%s）", got, body)
	}
	if !strings.Contains(got, "mcp-tools") {
		t.Fatalf("应摘出失败项名 mcp-tools，实际: %q（body=%s）", got, body)
	}
	// 全绿的项不必展开——展开反而淹没重点。
	if strings.Contains(got, "db:") {
		t.Fatalf("全绿项不应展开，实际: %q", got)
	}
}

// TestHealthSummaryReadsBareStatus 裸形态（/readyz、/healthz 是本仓自建
// 端点，返回 {"status":"ready"}）也必须认——探活清单里 /health 与 /readyz
// 同时在列，只认一种会让另一种的 status 静默丢失。
func TestHealthSummaryReadsBareStatus(t *testing.T) {
	got := healthSummary([]byte(`{"status":"ready"}`))
	if !strings.Contains(got, "ready") {
		t.Fatalf("应摘出裸形态 status=ready，实际: %q", got)
	}
}

// TestHealthSummaryHealthyEnvelope 全绿时的形态：status=ok，
// 不应把无信息的 "success" 顶层 message 混进摘要。
func TestHealthSummaryHealthyEnvelope(t *testing.T) {
	body := realHealthBody(t, health.NamedChecker("db", func(context.Context) error { return nil }))
	got := healthSummary(body)
	if !strings.Contains(got, "ok") {
		t.Fatalf("应摘出 status=ok，实际: %q（body=%s）", got, body)
	}
	if strings.Contains(got, "success") {
		t.Fatalf("健康态不该把无信息的顶层 message 写进摘要，实际: %q", got)
	}
}

// TestDegradedIsNotPassed 降级态**不得**被判成通过。
//
// # 生产者有三态，消费方曾只有两态
//
// oekit/hertz health handler 的三种结局（health.go 原文）：
//
//	任一 error → 失败（503）；仅 degraded → 200 且 data.status = degraded；
//	全 ok → 200。
//
// 「仅 degraded → 200」是**软依赖降级不摘流**的语义：服务可用、软依赖不可用。
// 于是只看 HTTP 码的消费方会把降级与通过混为一谈——
// 部署验收打印「验收通过：服务健康、已就绪」，而工具面其实降级 = **假绿**。
//
// 变异验证：把 probeOne 里的 res.Degraded 判定去掉（只留 HTTP 码）→ 本用例变红。
func TestDegradedIsNotPassed(t *testing.T) {
	body := realHealthBody(t,
		health.NamedChecker("db", func(context.Context) error { return nil }),
		health.NamedChecker("mcp-tools", func(context.Context) error {
			return health.Degraded(errors.New("url server 超时"))
		}),
	)

	// 前提：生产者确实回 200（否则本用例测的是别的东西）。
	if !strings.Contains(string(body), `"status":"degraded"`) {
		t.Fatalf("前提不成立：真实响应里没有 degraded，实际 body=%s", body)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
	defer srv.Close()

	rep := Probe(context.Background(), srv.Client(), []ProbeTarget{
		{Name: "健康深检", URL: srv.URL + "/health", Critical: true},
	})
	if len(rep.Results) != 1 {
		t.Fatalf("应 1 项结果，得 %d", len(rep.Results))
	}
	res := rep.Results[0]

	if !res.Degraded {
		t.Fatalf("降级态应被标出 Degraded，实际 OK=%v Detail=%q（body=%s）", res.OK, res.Detail, body)
	}
	if res.OK {
		t.Fatalf("降级态不得判为通过（否则部署验收报假绿），实际 OK=true（body=%s）", body)
	}
	if rep.OK {
		t.Fatalf("整体不得判为通过，实际 rep.OK=true（body=%s）", body)
	}
	if len(rep.Failed()) != 0 {
		t.Fatalf("降级不是「失败」，不应进 Failed()，实际 %d 项", len(rep.Failed()))
	}
	if len(rep.Degraded()) != 1 {
		t.Fatalf("应报出 1 个降级项，实际 %d 个", len(rep.Degraded()))
	}
	// 报告里不能出现 ✅——那会让「status=degraded」自相矛盾。
	if rendered := rep.Render(); strings.Contains(rendered, "✅") {
		t.Fatalf("降级项不得渲染为 ✅，实际: %q", rendered)
	}
}

// TestWaitHealthyReportsDegradedImmediately 验收面：降级必须**当场**判未通过，
// 且不得白等到超时（软依赖降级不会自己好）。
//
// 回归防护：若把降级混进「继续轮询」的分支，超时时间会被拖满，
// 运维在 3 分钟后才看到一条本该立刻出现的结论。
func TestWaitHealthyReportsDegradedImmediately(t *testing.T) {
	body := realHealthBody(t,
		health.NamedChecker("db", func(context.Context) error { return nil }),
		health.NamedChecker("mcp-tools", func(context.Context) error {
			return health.Degraded(errors.New("url server 超时"))
		}),
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/health":
			_, _ = w.Write(body)
		case "/readyz":
			// 本仓自建的就绪端点：裸形态，db 通即 ready。
			_, _ = w.Write([]byte(`{"status":"ready"}`))
		default:
			_, _ = w.Write([]byte("# HELP bianque_build_info\n"))
		}
	}))
	defer srv.Close()

	start := time.Now()
	// 超时给 30s：若实现退化成「轮询到超时」，本用例会拖满 30s 才返回。
	rep, err := WaitHealthy(context.Background(), srv.URL, 30*time.Second)
	elapsed := time.Since(start)

	if err == nil {
		t.Fatalf("降级不得判为验收通过，实际 err=nil（report=%+v）", rep)
	}
	if !strings.Contains(err.Error(), "降级") {
		t.Fatalf("错误文案须点名降级，实际: %v", err)
	}
	if rep == nil || len(rep.Degraded()) != 1 {
		t.Fatalf("应同时返回含 1 个降级项的报告，实际: %+v", rep)
	}
	if elapsed > 5*time.Second {
		t.Fatalf("降级应立即回报，实际耗时 %s（退化成轮询到超时了）", elapsed)
	}
}
