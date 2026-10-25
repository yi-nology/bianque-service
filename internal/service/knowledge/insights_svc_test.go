package knowledge

// 检索观测判据（批次四百四十九 A1）。
//
// 钉的是**口径**，不是实现细节——每条都对应一个「做错了会静默失真」的坑：
//
//  1. args/result 是 JSON 字符串（不是裸文本）——判错形态 ⇒ 全部统计为零；
//  2. 配对键必须含 step（call_id 是环节内短 ID，跨 step 重复）——判错 ⇒
//     零命中榜把别的环节的失败算到自己头上；
//  3. 零命中判据=结果文本空串（不是「结果里没有【】」）——判错 ⇒ 把「命中了但
//     格式变了」说成零命中；
//  4. 未配对 ≠ 零命中（工具异常/超时不等于库里没有）——判错 ⇒ 语料缺口清单
//     被工具故障污染，治理动作跑偏；
//  5. 出处行解析要容忍两种包裹形态（有/无 heading）与截断半行。

import (
	"encoding/json"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// ev 造一条工具事件。
func ev(typ, session string, step *uint64, tool, callID, args, result string, at time.Time) model.Event {
	p := map[string]any{"tool": tool}
	if callID != "" {
		p["call_id"] = callID
	}
	if args != "" {
		p["args"] = args
	}
	if result != "" {
		p["result"] = result
	}
	b, _ := json.Marshal(p)
	return model.Event{SessionID: session, StepID: step, Type: typ, Payload: b, CreatedAt: at}
}

// ptrU64 取指针。
func ptrU64(v uint64) *uint64 { return &v }

// TestParseSearchQueryJSONArgs args 是 JSON 字符串形态（eino 序列化）——
// 判错形态（当裸 query 读）会让零命中榜永远为空。
func TestParseSearchQueryJSONArgs(t *testing.T) {
	q, ok := parseSearchQuery(`{"query":"OOM 排查"}`)
	if !ok || q != "OOM 排查" {
		t.Fatalf("应解析出 query: q=%q ok=%v", q, ok)
	}
	// 非 JSON（形态漂移/截断）⇒ 读不出，但不得报错成「命中」。
	if _, ok := parseSearchQuery("OOM 排查"); ok {
		t.Fatal("裸文本形态应解析失败（宁缺勿错）")
	}
	// JSON 合法但无 query 键 ⇒ 失败。
	if _, ok := parseSearchQuery(`{"other":"x"}`); ok {
		t.Fatal("无 query 键应解析失败")
	}
	// 空 query ⇒ 失败。
	if _, ok := parseSearchQuery(`{"query":"  "}`); ok {
		t.Fatal("空白 query 应解析失败")
	}
}

// TestParseSearchResultsJSONResult result 是 JSON 字符串（{"results":"..."}）。
func TestParseSearchResultsJSONResult(t *testing.T) {
	got := parseSearchResults(`{"results":"【a.md】内容"}`)
	if got != "【a.md】内容" {
		t.Fatalf("应取 results 字段: %q", got)
	}
	// 零命中：results 空串 ⇒ 空文本。
	if got := parseSearchResults(`{"results":""}`); got != "" {
		t.Fatalf("零命中应为空文本: %q", got)
	}
	// 空载荷 ⇒ 空文本。
	if got := parseSearchResults(""); got != "" {
		t.Fatalf("空载荷应为空文本: %q", got)
	}
	// 非 JSON 形态 ⇒ 原样返回（不虚增引用：没有【】行就解析不出出处）。
	if got := parseSearchResults("plain text"); got != "plain text" {
		t.Fatalf("非 JSON 应原样返回: %q", got)
	}
}

// TestParseDocRefsTwoForms 出处行两种包裹形态：有 heading（【file > heading】）
// 与无 heading（【file】）。
func TestParseDocRefsTwoForms(t *testing.T) {
	refs := parseDocRefs("【cases/a.md > 概述】正文一\n\n【cases/b.md】正文二\n\n【handbook/c.md > 章节】正文三")
	want := []string{"cases/a.md", "cases/b.md", "handbook/c.md"}
	if len(refs) != len(want) {
		t.Fatalf("出处数应=%d: %v", len(want), refs)
	}
	for i := range want {
		if refs[i] != want[i] {
			t.Fatalf("第 %d 个出处应=%q 实=%q", i, want[i], refs[i])
		}
	}
	// 截断半行（无「】」）⇒ 不产出（宁缺勿错）。
	if refs := parseDocRefs("【cases/a.md > 概述】正文\n【cases/trunc.md"); len(refs) != 1 {
		t.Fatalf("截断半行不应计入: %v", refs)
	}
	// 同一文档在一次结果里出现两次 ⇒ 只计一次（热度按「被引用次数」计文档，
	// 一次结果里的重复出处是同一篇）。
	if refs := parseDocRefs("【a.md】x\n【a.md】y"); len(refs) != 1 {
		t.Fatalf("同结果内重复出处应去重: %v", refs)
	}
}

// TestAggregateZeroHitAndHeat 主干：零命中榜 + 文档热度榜 + 趋势。
func TestAggregateZeroHitAndHeat(t *testing.T) {
	base := time.Date(2026, 10, 20, 9, 0, 0, 0, time.UTC)
	step1 := ptrU64(1)
	step2 := ptrU64(2)

	evs := []model.Event{
		// s1 环节1：命中（引用两篇文档）。
		ev("tool_call", "s1", step1, "search_knowledge", "t1", `{"query":"磁盘告警"}`, "", base),
		ev("tool_result", "s1", step1, "search_knowledge", "t1", "",
			`{"results":"【cases/a.md > 概述】内容\n\n【cases/b.md】内容"}`, base.Add(time.Second)),
		// s1 环节1：零命中。
		ev("tool_call", "s1", step1, "search_knowledge", "t2", `{"query":"交换机配置"}`, "", base.Add(2*time.Second)),
		ev("tool_result", "s1", step1, "search_knowledge", "t2", "", `{"results":""}`, base.Add(3*time.Second)),
		// s2 环节2：跨环节同 call_id（t1）——配对域含 step，不能与 s1 环节1 的 t1 混淆。
		ev("tool_call", "s2", step2, "search_knowledge", "t1", `{"query":"别的环节"}`, "", base.Add(4*time.Second)),
		ev("tool_result", "s2", step2, "search_knowledge", "t1", "", `{"results":""}`, base.Add(5*time.Second)),
		// 非检索工具 ⇒ 不计入。
		ev("tool_call", "s1", step1, "web_search", "t9", `{"query":"x"}`, "", base),
	}

	out := aggregateSearchEvents(evs, 7)

	if out.TotalCalls != 3 {
		t.Fatalf("检索调用数应=3（web_search 不计）: %d", out.TotalCalls)
	}
	if out.ZeroHitCalls != 2 {
		t.Fatalf("零命中数应=2: %d", out.ZeroHitCalls)
	}
	if out.Unpaired != 0 {
		t.Fatalf("未配对应=0: %d", out.Unpaired)
	}
	// 热度榜：两篇文档各 1 次。
	if len(out.DocHeat) != 2 {
		t.Fatalf("热度榜应=2 条: %+v", out.DocHeat)
	}
	// 零命中榜：两个 query。
	if len(out.ZeroHitQueries) != 2 {
		t.Fatalf("零命中榜应=2 条: %+v", out.ZeroHitQueries)
	}
	// 跨环节零命中必须归到「别的环节」这个 query，而不是「磁盘告警」。
	found := false
	for _, z := range out.ZeroHitQueries {
		if z.Query == "别的环节" {
			found = true
		}
		if z.Query == "磁盘告警" {
			t.Fatal("磁盘告警是命中项，不该进零命中榜")
		}
	}
	if !found {
		t.Fatalf("跨环节零命中应归到本环节的 query: %+v", out.ZeroHitQueries)
	}
	// 趋势：同周一点。
	if len(out.Trend) != 1 {
		t.Fatalf("趋势应=1 点（同周）: %+v", out.Trend)
	}
	if out.Trend[0].Calls != 3 || out.Trend[0].ZeroHits != 2 {
		t.Fatalf("趋势计数不对: %+v", out.Trend[0])
	}
}

// TestAggregateStepScopedPairing 判据核心：**配对键必须含 step**。
// 同一 session 下两个环节都用 call_id=t1，若配对只按 (session, call_id)，
// 环节2 的结果会配到环节1 的声明上 ⇒ 零命中归错 query。
//
// 这是「坏实现会红」的用例：把 PairKey 改成 session|call_id（去掉 step）⇒ 红。
//
// 场景取**真实并行形态**：扇出子诊断/并行巡检是子协程并发跑（flow/steps.go
// 的 runFanoutChild），两个环节的 t1 声明会交错落库——所以交错顺序才是常态，
// 不是边界。
func TestAggregateStepScopedPairing(t *testing.T) {
	base := time.Date(2026, 10, 20, 9, 0, 0, 0, time.UTC)
	evs := []model.Event{
		ev("tool_call", "s1", ptrU64(1), "search_knowledge", "t1", `{"query":"环节1的query"}`, "", base),
		ev("tool_result", "s1", ptrU64(1), "search_knowledge", "t1", "", `{"results":"【a.md】x"}`, base),
		ev("tool_call", "s1", ptrU64(2), "search_knowledge", "t1", `{"query":"环节2的query"}`, "", base),
		ev("tool_result", "s1", ptrU64(2), "search_knowledge", "t1", "", `{"results":""}`, base),
	}
	out := aggregateSearchEvents(evs, 7)
	if out.ZeroHitCalls != 1 {
		t.Fatalf("零命中应=1: %d", out.ZeroHitCalls)
	}
	if len(out.ZeroHitQueries) != 1 || out.ZeroHitQueries[0].Query != "环节2的query" {
		t.Fatalf("零命中应归到环节2的 query: %+v", out.ZeroHitQueries)
	}
	// 环节1 的引用必须还在热度榜里。
	if len(out.DocHeat) != 1 || out.DocHeat[0].Doc != "a.md" {
		t.Fatalf("环节1 的引用应在热度榜: %+v", out.DocHeat)
	}
}

// TestAggregateInterleavedSteps 真并行交错：两个环节的声明**先都到达**，结果
// **后都到达**（子协程并发的典型落库顺序）。
//
// 为什么上一条用例抓不住「去掉 step」的坏实现：那里声明与结果紧邻成对，
// 即便配对键不含 step 也碰巧配对正确（先声明先结果，顺序恰好一致）。
// ⇒ 判据必须打在「配对键真正被读取的那个量」上——这里就是**交错**。
//
// 这是「坏实现会红」的用例：PairKey 去掉 step ⇒ 红（结果会配到别的环节的声明）。
func TestAggregateInterleavedSteps(t *testing.T) {
	base := time.Date(2026, 10, 20, 9, 0, 0, 0, time.UTC)
	evs := []model.Event{
		// 环节1 声明 t1（命中）
		ev("tool_call", "s1", ptrU64(1), "search_knowledge", "t1", `{"query":"环节1"}`, "", base),
		// 环节2 声明 t1（零命中）——与环节1 同 call_id，不同 step
		ev("tool_call", "s1", ptrU64(2), "search_knowledge", "t1", `{"query":"环节2"}`, "", base),
		// 两个结果后到：环节1 的结果先于环节2 的结果落库
		ev("tool_result", "s1", ptrU64(1), "search_knowledge", "t1", "", `{"results":"【a.md】x"}`, base.Add(time.Second)),
		ev("tool_result", "s1", ptrU64(2), "search_knowledge", "t1", "", `{"results":""}`, base.Add(2*time.Second)),
	}
	out := aggregateSearchEvents(evs, 7)
	if out.ZeroHitCalls != 1 {
		t.Fatalf("零命中应=1: %d", out.ZeroHitCalls)
	}
	if len(out.ZeroHitQueries) != 1 || out.ZeroHitQueries[0].Query != "环节2" {
		t.Fatalf("零命中应归到环节2: %+v", out.ZeroHitQueries)
	}
	if len(out.DocHeat) != 1 || out.DocHeat[0].Doc != "a.md" {
		t.Fatalf("环节1 的引用应在热度榜: %+v", out.DocHeat)
	}
	if out.Unpaired != 0 {
		t.Fatalf("交错场景不该有未配对: %d", out.Unpaired)
	}
}

// TestAggregateReversedResultOrder 判据的**决定性**场景：并行环节的
// **声明顺序与结果顺序相反**。
//
// 为什么这是真实形态：两个环节是子协程并发跑的（flow/steps.go 的
// runFanoutChild），谁先抢到调度谁先落库——「环节2 的声明先落、环节2 的结果
// 后落」与「环节1 的声明先落、环节1 的结果先落」是**两个独立事件序列**，
// 交错后完全可能是「声明2 → 声明1 → 结果1 → 结果2」这种顺序。
//
// 去掉 step 的坏实现（配对键=session|call_id）下：两个声明同键排队，
// 结果按 FIFO 取队首 ⇒ 「结果1」配到「声明2」（环节2 的 query）⇒
// 命中结果被记成环节2 的零命中 ⇒ **零命中归错 query**。
// 正确实现（配对键含 step）下：结果1 精确配到 step1 的声明 ⇒ 零命中归环节2。
//
// 这是「坏实现会红」的用例。
func TestAggregateReversedResultOrder(t *testing.T) {
	base := time.Date(2026, 10, 20, 9, 0, 0, 0, time.UTC)
	evs := []model.Event{
		// 环节2 先落声明（并发抢调度的结果）
		ev("tool_call", "s1", ptrU64(2), "search_knowledge", "t1", `{"query":"环节2"}`, "", base),
		// 环节1 后落声明
		ev("tool_call", "s1", ptrU64(1), "search_knowledge", "t1", `{"query":"环节1"}`, "", base),
		// 环节1 的结果先落（命中）
		ev("tool_result", "s1", ptrU64(1), "search_knowledge", "t1", "", `{"results":"【a.md】x"}`, base.Add(time.Second)),
		// 环节2 的结果后落（零命中）
		ev("tool_result", "s1", ptrU64(2), "search_knowledge", "t1", "", `{"results":""}`, base.Add(2*time.Second)),
	}
	out := aggregateSearchEvents(evs, 7)
	if out.ZeroHitCalls != 1 {
		t.Fatalf("零命中应=1: %d", out.ZeroHitCalls)
	}
	if len(out.ZeroHitQueries) != 1 || out.ZeroHitQueries[0].Query != "环节2" {
		t.Fatalf("零命中应归到环节2（不是环节1）: %+v", out.ZeroHitQueries)
	}
	if len(out.DocHeat) != 1 || out.DocHeat[0].Doc != "a.md" {
		t.Fatalf("命中结果应进热度榜: %+v", out.DocHeat)
	}
	if out.Unpaired != 0 {
		t.Fatalf("不该有未配对: %d", out.Unpaired)
	}
}

// TestAggregateUnpairedNotZeroHit 未配对（声明无结果）≠ 零命中。
func TestAggregateUnpairedNotZeroHit(t *testing.T) {
	base := time.Date(2026, 10, 20, 9, 0, 0, 0, time.UTC)
	evs := []model.Event{
		ev("tool_call", "s1", ptrU64(1), "search_knowledge", "t1", `{"query":"超时了"}`, "", base),
		// 无 tool_result ⇒ 工具异常/超时。
	}
	out := aggregateSearchEvents(evs, 7)
	if out.ZeroHitCalls != 0 {
		t.Fatalf("未配对不应算零命中: %d", out.ZeroHitCalls)
	}
	if out.Unpaired != 1 {
		t.Fatalf("未配对应=1: %d", out.Unpaired)
	}
	if len(out.ZeroHitQueries) != 0 {
		t.Fatalf("未配对不应进零命中榜: %+v", out.ZeroHitQueries)
	}
}

// TestAggregateZeroHitRequiresEmptyResult 零命中判据是**结果文本空串**，
// 不是「结果里没有【】出处行」——命中但格式异常不算零命中。
func TestAggregateZeroHitRequiresEmptyResult(t *testing.T) {
	base := time.Date(2026, 10, 20, 9, 0, 0, 0, time.UTC)
	evs := []model.Event{
		ev("tool_call", "s1", ptrU64(1), "search_knowledge", "t1", `{"query":"有内容"}`, "", base),
		ev("tool_result", "s1", ptrU64(1), "search_knowledge", "t1", "", `{"results":"普通文本无出处行"}`, base),
	}
	out := aggregateSearchEvents(evs, 7)
	if out.ZeroHitCalls != 0 {
		t.Fatalf("有结果文本不应算零命中: %d", out.ZeroHitCalls)
	}
	if out.TotalCalls != 1 {
		t.Fatalf("调用数应=1: %d", out.TotalCalls)
	}
}

// TestAggregateIgnoresOtherTools 只认 search_knowledge。
func TestAggregateIgnoresOtherTools(t *testing.T) {
	base := time.Date(2026, 10, 20, 9, 0, 0, 0, time.UTC)
	evs := []model.Event{
		ev("tool_call", "s1", ptrU64(1), "web_search", "t1", `{"query":"外部资料"}`, "", base),
		ev("tool_result", "s1", ptrU64(1), "web_search", "t1", "", `{"results":""}`, base),
	}
	out := aggregateSearchEvents(evs, 7)
	if out.TotalCalls != 0 || out.ZeroHitCalls != 0 {
		t.Fatalf("非检索工具不应计入: %+v", out)
	}
}

// TestWeekKeyMondayStart 周键以周一为首日。
func TestWeekKeyMondayStart(t *testing.T) {
	// 2026-10-19 是周一。
	monday := time.Date(2026, 10, 19, 15, 0, 0, 0, time.UTC)
	if got := weekKey(monday); got != "2026-10-19" {
		t.Fatalf("周一应为本周起点: %s", got)
	}
	// 同周的周日应归到同一周起点（周一为首日）。
	sunday := time.Date(2026, 10, 25, 15, 0, 0, 0, time.UTC)
	if got := weekKey(sunday); got != "2026-10-19" {
		t.Fatalf("周日应归入周一为首的那一周: %s", got)
	}
	// 下周一应是新周起点。
	next := time.Date(2026, 10, 26, 15, 0, 0, 0, time.UTC)
	if got := weekKey(next); got != "2026-10-26" {
		t.Fatalf("下周一应是新周起点: %s", got)
	}
}
