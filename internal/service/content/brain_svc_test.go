// BrainSvc 语义（批次二百二十三）：入参校验（空键/dist 长度/负值）、桶读取脏行跳过、
// 对比逐会话空 counts 行与请求等长。
package content

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/llm"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func timeNow() time.Time { return time.Now() }

func newBrainSvcTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	if err := db.AutoMigrate(&model.BrainBaseline{}, &model.Event{}, &model.Session{}); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	return db
}

func TestBrainSvcSaveBaselineValidation(t *testing.T) {
	svc := NewBrainSvc(newBrainSvcTestDB(t))
	ctx := context.Background()
	if _, err := svc.SaveBaseline(ctx, "", "s1", []int64{1}); err == nil {
		t.Fatal("空 target 应拒")
	}
	if _, err := svc.SaveBaseline(ctx, "k", "", []int64{1}); err == nil {
		t.Fatal("空 session_id 应拒")
	}
	if _, err := svc.SaveBaseline(ctx, "k", "s1", nil); err == nil {
		t.Fatal("空 dist 应拒")
	}
	if _, err := svc.SaveBaseline(ctx, "k", "s1", make([]int64, distMaxLen+1)); err == nil {
		t.Fatal("超长 dist 应拒")
	}
	if _, err := svc.SaveBaseline(ctx, "k", "s1", []int64{-1}); err == nil {
		t.Fatal("负计数应拒")
	}
	n, err := svc.SaveBaseline(ctx, " k ", " s1 ", []int64{1, 2}) // 空白修剪
	if err != nil || n != 1 {
		t.Fatalf("合法保存应成功: n=%d err=%v", n, err)
	}
	// 同会话再存=upsert，桶数不变
	n, err = svc.SaveBaseline(ctx, "k", "s1", []int64{3})
	if err != nil || n != 1 {
		t.Fatalf("同会话重存应幂等: n=%d err=%v", n, err)
	}
}

func TestBrainSvcGetBaselinesSkipsDirtyRow(t *testing.T) {
	db := newBrainSvcTestDB(t)
	svc := NewBrainSvc(db)
	ctx := context.Background()
	if _, err := svc.SaveBaseline(ctx, "k", "s1", []int64{1, 2}); err != nil {
		t.Fatalf("保存失败: %v", err)
	}
	// 直插脏行（dist 非法 JSON）
	if err := db.Create(&model.BrainBaseline{Target: "k", SessionID: "dirty", Dist: "{oops"}).Error; err != nil {
		t.Fatalf("造脏行失败: %v", err)
	}
	samples, err := svc.GetBaselines(ctx, "k")
	if err != nil {
		t.Fatalf("读取失败: %v", err)
	}
	if len(samples) != 1 || samples[0].SessionID != "s1" {
		t.Fatalf("脏行应跳过: %+v", samples)
	}
}

func TestBrainSvcCompareSessionsEqualLength(t *testing.T) {
	db := newBrainSvcTestDB(t)
	svc := NewBrainSvc(db)
	ctx := context.Background()
	evs := []model.Event{
		{SessionID: "s1", Type: "tool_call", CreatedAt: timeNow()},
		{SessionID: "s1", Type: "tool_call", CreatedAt: timeNow()},
	}
	if err := db.Create(&evs).Error; err != nil {
		t.Fatalf("造数失败: %v", err)
	}
	// s2 无事件、s3 越权场景由 handler 过滤——这里 ids 全给，s2 应空 counts 占位
	out, err := svc.CompareSessions(ctx, []string{"s1", "s2"})
	if err != nil {
		t.Fatalf("对比失败: %v", err)
	}
	if len(out) != 2 {
		t.Fatalf("回包应与请求等长: %d", len(out))
	}
	if out[0].Counts["tool_call"] != 2 {
		t.Fatalf("s1 计数应=2: %+v", out[0].Counts)
	}
	if out[1].SessionID != "s2" || len(out[1].Counts) != 0 {
		t.Fatalf("零事件会话应空 counts 占位: %+v", out[1])
	}
}

func TestBrainChainHops(t *testing.T) {
	evs := []model.Event{
		{Type: "intent_routed", Level: "info", CreatedAt: time.Now()},
		{Type: "tool_result", Level: "error", Payload: json.RawMessage(`{"tool":"get_logs"}`), CreatedAt: time.Now()},
		{Type: "step_finished", Level: "info", Payload: json.RawMessage(`{"status":"failed","agent":"ask-ops"}`), CreatedAt: time.Now()},
		{Type: "tool_result", Level: "info", Payload: json.RawMessage(`{}`), CreatedAt: time.Now()}, // 正常帧不进链
		{Type: "session_finished", Level: "info", Payload: json.RawMessage(`{"status":"succeeded"}`), CreatedAt: time.Now()},
	}
	hops := brainChainHops(evs)
	if len(hops) != 2 {
		t.Fatalf("应两节（工具报错+环节失败；正常帧/正常收尾不进链）: %+v", hops)
	}
	if hops[0].Region != "小脑" || hops[0].Label != "工具报错" || hops[0].Detail != "get_logs" {
		t.Fatalf("首节话术/归属错: %+v", hops[0])
	}
	if hops[1].Region != "语言区" || hops[1].Label != "环节收口失败" || hops[1].Detail != "ask-ops" {
		t.Fatalf("次节话术/归属错: %+v", hops[1])
	}
	// 失败收尾进链+错误细节截断
	evs2 := []model.Event{
		{Type: "session_finished", Level: "info", Payload: json.RawMessage(`{"error":"预算已耗尽"}`), CreatedAt: time.Now()},
	}
	h2 := brainChainHops(evs2)
	if len(h2) != 1 || h2[0].Label != "会话终止" || h2[0].Detail != "预算已耗尽" {
		t.Fatalf("失败收尾应进链: %+v", h2)
	}
	// 无异常=空链（从正常 tool_result 帧起）
	if got := brainChainHops(evs[3:]); len(got) != 0 {
		t.Fatalf("正常流应空链: %+v", got)
	}
}

// TestBrainChainHopsLastRound 末轮限制（对齐前端 chainWindowStart，二百二十七同口径）：
// 第一轮的工具报错不与末轮的失败收尾串成因果假线——AI 叙述与脑图红线必须同一条链。
func TestBrainChainHopsLastRound(t *testing.T) {
	multi := []model.Event{
		{Type: "user_input", Level: "info", Payload: json.RawMessage(`{"text":"第一轮"}`), CreatedAt: time.Now()},
		{Type: "tool_result", Level: "error", Payload: json.RawMessage(`{"tool":"get_logs"}`), CreatedAt: time.Now()},
		{Type: "session_finished", Level: "info", Payload: json.RawMessage(`{"status":"succeeded"}`), CreatedAt: time.Now()},
		{Type: "user_input", Level: "info", Payload: json.RawMessage(`{"text":"第二轮"}`), CreatedAt: time.Now()},
		{Type: "session_finished", Level: "info", Payload: json.RawMessage(`{"error":"预算耗尽"}`), CreatedAt: time.Now()},
	}
	hops := brainChainHops(multi)
	if len(hops) != 1 || hops[0].Label != "会话终止" {
		t.Fatalf("末轮链应只剩终止一节，不串第一轮小脑: %+v", hops)
	}
	// 无锚点（单轮/无 user_input）=全窗可见，与前端 chainWindowStart 回落 0 同语义
	single := []model.Event{
		{Type: "tool_result", Level: "error", Payload: json.RawMessage(`{"tool":"x"}`), CreatedAt: time.Now()},
		{Type: "session_finished", Level: "info", Payload: json.RawMessage(`{"error":"y"}`), CreatedAt: time.Now()},
	}
	if got := brainChainHops(single); len(got) != 2 {
		t.Fatalf("无锚点应回落全窗两节: %+v", got)
	}
}

func TestBrainSvcNarrativeGuards(t *testing.T) {
	svc := NewBrainSvc(newBrainSvcTestDB(t))
	ctx := context.Background()
	// LLM 未装配=明示错误
	if _, err := svc.Narrative(ctx, "s1"); err == nil {
		t.Fatal("未装配应报错")
	}
	// 无链会话=空串不报错（装配后）
	// nlLLM 注入路径走 automation_nl 同款 router，这里只验守卫与空链短路
}

// TestBrainRegionMapParity 映射表锁（二百二十七）：Go 侧 brainRegionOf/brainHopLabel
// 与前端 REGION_DEFS/CHAIN_LABELS 是两处人肉同步的镜像——本测锁关键锚点与总量，
// 防意外删key/整簇丢失（新增事件类型的两处同改仍靠纪律，前端盲区徽标是 TS 侧运行时检测）。
func TestBrainRegionMapParity(t *testing.T) {
	critical := map[string]string{
		"tool_result": "cerebellum", "tool_call": "cerebellum", "execution_error": "cerebellum",
		"intent_routed": "thalamus", "dispatch_denied": "amygdala",
		"step_started": "prefrontal", "session_finished": "prefrontal", "chain_parallel": "prefrontal",
		"approval_requested": "basal", "approval_expired": "basal",
		"verdict_judged": "orbitofrontal", "report_violation": "orbitofrontal",
		"memory_recalled": "hippocampus", "reasoning": "language", "llm_usage": "language",
		"step_finished": "language", "goal_set": "prospective",
		"nowait_blocked": "cerebellum", // 方案 §5.4：工具层拒绝也属工具面（小脑）
	}
	for typ, want := range critical {
		if got := brainRegionOf[typ]; got != want {
			t.Fatalf("brainRegionOf[%s]=%s want %s（与前端 REGION_DEFS 漂移）", typ, got, want)
		}
	}
	if len(brainRegionOf) < 45 {
		t.Fatalf("映射表被意外削减: len=%d", len(brainRegionOf))
	}
	for _, typ := range []string{"session_finished", "step_finished", "report_violation", "chain_execute_blocked"} {
		if brainHopLabel[typ] == "" {
			t.Fatalf("brainHopLabel 缺 %s（病灶话术词表漂移）", typ)
		}
	}
	if len(brainChainWarnTypes) != 5 {
		t.Fatalf("warn 链节集合应为 5 类: %d", len(brainChainWarnTypes))
	}
}

// TestBrainProcessDigest 过程摘要提取（空链会话的 LLM 输入）：输入行/逐环节行/终态行、
// 环节按首次出现序、无 step 事件不成行、环节封顶 16。
func TestBrainProcessDigest(t *testing.T) {
	id7, id9 := uint64(7), uint64(9)
	evs := []model.Event{
		{Type: "session_created", Level: "info", CreatedAt: timeNow()},
		{Type: "user_input", Level: "info", Payload: json.RawMessage(`{"text":"机器负载高"}`), CreatedAt: timeNow()},
		{Type: "step_started", Level: "info", StepID: &id7, Payload: json.RawMessage(`{"agent":"ask-ops"}`), CreatedAt: timeNow()},
		{Type: "tool_call", Level: "info", StepID: &id7, Payload: json.RawMessage(`{"tool":"get_logs"}`), CreatedAt: timeNow()},
		{Type: "tool_call", Level: "info", StepID: &id7, Payload: json.RawMessage(`{"tool":"top"}`), CreatedAt: timeNow()},
		{Type: "reasoning", Level: "info", StepID: &id7, Payload: json.RawMessage(`{"text":"分析中"}`), CreatedAt: timeNow()},
		{Type: "step_finished", Level: "info", StepID: &id7, Payload: json.RawMessage(`{"status":"succeeded","agent":"ask-ops"}`), CreatedAt: timeNow()},
		{Type: "step_started", Level: "info", StepID: &id9, Payload: json.RawMessage(`{"agent":"workflow/heal"}`), CreatedAt: timeNow()},
		{Type: "step_finished", Level: "info", StepID: &id9, Payload: json.RawMessage(`{"status":"failed","agent":"workflow/heal"}`), CreatedAt: timeNow()},
		{Type: "session_finished", Level: "info", Payload: json.RawMessage(`{"status":"succeeded"}`), CreatedAt: timeNow()},
	}
	lines := brainProcessDigest(evs)
	if len(lines) != 4 {
		t.Fatalf("应四行（输入+两环节+收尾）: %+v", lines)
	}
	if lines[0] != "输入：机器负载高" {
		t.Fatalf("首行应=输入: %q", lines[0])
	}
	if lines[1] != "环节1 ask-ops 工具×2 思考×1 succeeded" {
		t.Fatalf("环节1 摘要错: %q", lines[1])
	}
	if lines[2] != "环节2 workflow/heal failed" {
		t.Fatalf("环节2 摘要错: %q", lines[2])
	}
	if lines[3] != "收尾：succeeded" {
		t.Fatalf("尾行应=收尾: %q", lines[3])
	}
	// 失败收尾取 error 细节；无输入/无环节会话仍有终态行
	fail := brainProcessDigest([]model.Event{
		{Type: "session_finished", Level: "info", Payload: json.RawMessage(`{"error":"预算已耗尽"}`), CreatedAt: timeNow()},
	})
	if len(fail) != 1 || fail[0] != "收尾：失败：预算已耗尽" {
		t.Fatalf("失败收尾行错: %+v", fail)
	}
	// 多轮输入：逐轮出行（只取首输入会丢「后来又问了什么」）；>3 轮折叠共 N 注记
	multi := brainProcessDigest([]model.Event{
		{Type: "user_input", Level: "info", Payload: json.RawMessage(`{"text":"第一轮"}`), CreatedAt: timeNow()},
		{Type: "user_input", Level: "info", Payload: json.RawMessage(`{"text":"第二轮"}`), CreatedAt: timeNow()},
		{Type: "session_finished", Level: "info", Payload: json.RawMessage(`{"status":"succeeded"}`), CreatedAt: timeNow()},
	})
	wantMulti := []string{"输入1：第一轮", "输入2：第二轮", "收尾：succeeded"}
	if len(multi) != len(wantMulti) {
		t.Fatalf("多轮摘要行数错: %+v", multi)
	}
	for i, w := range wantMulti {
		if multi[i] != w {
			t.Fatalf("多轮摘要第%d行=%q want %q", i+1, multi[i], w)
		}
	}
	five := make([]model.Event, 0, 6)
	for i := 1; i <= 5; i++ {
		five = append(five, model.Event{Type: "user_input", Level: "info", Payload: json.RawMessage(fmt.Sprintf(`{"text":"轮%d"}`, i)), CreatedAt: timeNow()})
	}
	folded := brainProcessDigest(five)
	if len(folded) != 4 || folded[3] != "（共 5 轮输入，后续略）" {
		t.Fatalf("五轮折叠错: %+v", folded)
	}
	// 环节封顶 16：多余环节折叠为省略行
	many := make([]model.Event, 0, 20)
	for i := 1; i <= 20; i++ {
		sid := uint64(100 + i)
		many = append(many, model.Event{Type: "step_started", StepID: &sid, Payload: json.RawMessage(`{"agent":"a"}`), CreatedAt: timeNow()})
	}
	capped := brainProcessDigest(many)
	if len(capped) != 17 || !strings.Contains(capped[16], "其余 4 环节省略") {
		t.Fatalf("环节封顶错: len=%d tail=%q", len(capped), capped[len(capped)-1])
	}
}

// TestBrainNarrativeProcessPath 过程解读全路径（mock 路由）：终态空链会话走过程摘要出
// 叙述并入缓存；运行中空链=空串不出半程摘要；空事件终态=空串。缓存为进程级，session_id
// 各测唯一切断串扰。
func TestBrainNarrativeProcessPath(t *testing.T) {
	db := newBrainSvcTestDB(t)
	svc := NewBrainSvc(db)
	mock := llm.NewMockChatModel()
	mock.Reply = func(string) string { return "过程叙述正文" }
	svc.SetLLM(llm.NewStaticRouter(mock))
	ctx := context.Background()

	// 终态空链 → 过程解读 + 缓存
	if err := db.Create(&model.Session{SessionID: "sess-proc-ok", Status: "succeeded"}).Error; err != nil {
		t.Fatalf("造会话失败: %v", err)
	}
	sid := uint64(7)
	if err := db.Create(&model.Event{
		SessionID: "sess-proc-ok", Type: "step_started", StepID: &sid,
		Payload: json.RawMessage(`{"agent":"ask-ops"}`), CreatedAt: timeNow(),
	}).Error; err != nil {
		t.Fatalf("造事件失败: %v", err)
	}
	out, err := svc.Narrative(ctx, "sess-proc-ok")
	if err != nil || out != "过程叙述正文" {
		t.Fatalf("终态空链应出过程叙述: out=%q err=%v", out, err)
	}
	if !svc.NarrativeIsCached("sess-proc-ok") {
		t.Fatal("终态叙述应入缓存")
	}
	// 缓存命中不再打 LLM（换 Reply 后仍返回首答）
	mock.Reply = func(string) string { return "不该再出现" }
	if out, _ := svc.Narrative(ctx, "sess-proc-ok"); out != "过程叙述正文" {
		t.Fatalf("缓存命中应返回首答: %q", out)
	}

	// 运行中空链 → 空串（半程摘要不出）
	if err := db.Create(&model.Session{SessionID: "sess-proc-run", Status: "running"}).Error; err != nil {
		t.Fatalf("造会话失败: %v", err)
	}
	if err := db.Create(&model.Event{SessionID: "sess-proc-run", Type: "step_started", CreatedAt: timeNow()}).Error; err != nil {
		t.Fatalf("造事件失败: %v", err)
	}
	if out, err := svc.Narrative(ctx, "sess-proc-run"); err != nil || out != "" {
		t.Fatalf("运行中空链应空串: out=%q err=%v", out, err)
	}
	if svc.NarrativeIsCached("sess-proc-run") {
		t.Fatal("空串不该入缓存")
	}

	// 终态但零事件（digest 空）→ 空串
	if err := db.Create(&model.Session{SessionID: "sess-proc-empty", Status: "succeeded"}).Error; err != nil {
		t.Fatalf("造会话失败: %v", err)
	}
	if out, err := svc.Narrative(ctx, "sess-proc-empty"); err != nil || out != "" {
		t.Fatalf("空事件终态应空串: out=%q err=%v", out, err)
	}
}
