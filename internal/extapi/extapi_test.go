package extapi

// 外部接入面单测（批次四百四十九）：鉴权三态 + 挂件静态件 + 工作流清单 +
// 启动运行（治理口径落库可查）+ 二次提问（同会话语义）+ 事件流（游标）+ CORS。
//
// 夹具口径：内存 SQLite + 真 service 层（chain/session）+ 引擎侧链视图塞一条
// workflow/custom/t（**没有它 ValidateExpertSlug 会拒**——链会话的粘性列是链 slug，
// 必须落在引擎链视图里才算「存在或已停用」的另一侧）。

import (
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/events"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/service"
	"github.com/yi-nology/goagent-kernel/eventbus"
)

// chainSlug 测试链 slug（custom 形态：agents.ValidCustomChainSlug 认这个前缀）。
const chainSlug = "workflow/custom/t"

func newFixture(t *testing.T) (*Server, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1) // 内存库必须单连接（多连接=多份库）
	if err := db.AutoMigrate(&model.Session{}, &model.SessionInput{}, &model.SessionTarget{},
		&model.Event{}, &model.CaseStep{}, &model.ChainTemplate{}, &model.MemoryAtom{},
		&model.MemorySubjectPage{}); err != nil {
		t.Fatal(err)
	}
	bus := eventbus.New()
	sched := scheduler.New(scheduler.Deps{DB: db, Bus: bus,
		Chains: map[string]*agents.ChainDef{
			chainSlug: {Slug: chainSlug, Name: "测试链"},
		}})
	sessions := service.NewSessionSvc(db, sched, nil)
	chains := service.NewChainSvc(db, bus, sessions)
	if err := db.Create(&model.ChainTemplate{
		ID: "tpl0000000000000000000000000001", Slug: chainSlug, Name: "测试链",
		Spec: []byte("{}"), Enabled: true, CreatedBy: "admin",
	}).Error; err != nil {
		t.Fatal(err)
	}
	return New(sessions, chains, eventbus.NewHub(), db, Config{Token: "tok-1"}), db
}

// do 发起一次带/不带 token 的请求。
func do(t *testing.T, s *Server, method, path, token string, body string) *httptest.ResponseRecorder {
	t.Helper()
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, rdr)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

// TestAuthThreeStates 鉴权三态：无 token/错 token=401；对 token=200。
// 静态件（挂件脚本/演示页）免鉴权——宿主页面必须先取到脚本才谈填 token。
func TestAuthThreeStates(t *testing.T) {
	s, _ := newFixture(t)
	if rec := do(t, s, http.MethodGet, "/v1/workflows", "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("无 token 应 401，得 %d", rec.Code)
	}
	if rec := do(t, s, http.MethodGet, "/v1/workflows", "bad", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("错 token 应 401，得 %d", rec.Code)
	}
	if rec := do(t, s, http.MethodGet, "/v1/workflows", "tok-1", ""); rec.Code != http.StatusOK {
		t.Fatalf("对 token 应 200，得 %d（%s）", rec.Code, rec.Body.String())
	}
	if rec := do(t, s, http.MethodGet, "/widget.js", "", ""); rec.Code != http.StatusOK {
		t.Fatalf("挂件脚本应免鉴权，得 %d", rec.Code)
	}
	if rec := do(t, s, http.MethodGet, "/", "", ""); rec.Code != http.StatusOK {
		t.Fatalf("演示页应免鉴权，得 %d", rec.Code)
	}
}

// TestAssetsHavePublicRoutes ⭐ **结构性守卫**：assets 目录里的**每一个**静态件都必须
// 有免鉴权路由（路由注册了没进白名单 ⇒ 401 ⇒ 挂件静默半残）。
//
// 为什么要有这道：挂件的样式表是 `<link>` 加载的（**不带 Authorization 头**）⇒
// 漏登记 `/widget.css` 的表现是「挂件在外部页上无样式地裸奔」——不报错、不 500、
// 只是个看起来很破的气泡。此前真的漏过（`/widget.css` 只注册了路由、没进白名单），
// 而当时用例只钉了 `/widget.js` 与 `/` ⇒ 漏过去了。
//
// ⇒ 判据打在**「assets 目录的内容」**上（而不是手写白名单）：新增静态件忘了登记
// ⇒ 这里红；删了白名单条目但文件还在 ⇒ 也红。
func TestAssetsHavePublicRoutes(t *testing.T) {
	s, _ := newFixture(t)
	entries, err := fs.ReadDir(assetsFS(), "assets")
	if err != nil {
		t.Fatalf("读 assets 目录失败: %v", err)
	}
	if len(entries) == 0 {
		t.Fatal("assets 目录为空（挂件静态件全丢）")
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		route := assetsRouteOf(e.Name())
		if route == "" {
			t.Errorf("静态件 %s 没有可用路由（assetsRouteOf 返回空）", e.Name())
			continue
		}
		if !publicPath(route) {
			t.Errorf("静态件 %s 的路由 %s 未登记免鉴权 ⇒ 外部页加载它会 401", e.Name(), route)
			continue
		}
		rec := do(t, s, http.MethodGet, route, "", "")
		if rec.Code != http.StatusOK {
			t.Errorf("静态件 %s 的路由 %s 无 token 应 200（免鉴权），得 %d（路由没注册？）",
				e.Name(), route, rec.Code)
		}
	}
}

// TestPublicAssetPathsDerived 免鉴权清单必须与 assets 目录**同源**（派生而非手写）。
//
// 钉住「单一来源」这个结构：清单是派生的 ⇒ 新增静态件自动进白名单；
// 反向验证（改坏会红）：把派生结果改成空清单 ⇒ publicPath 全 false ⇒
// 上面的守卫立刻红（这说明守卫有牙，不是摆设）。
func TestPublicAssetPathsDerived(t *testing.T) {
	got := publicAssetPaths()
	if len(got) == 0 {
		t.Fatal("免鉴权清单为空（派生断了）")
	}
	seen := map[string]bool{}
	for _, p := range got {
		if seen[p] {
			t.Errorf("免鉴权清单有重复项 %s", p)
		}
		seen[p] = true
	}
	// 必备三件（演示页 / 脚本 / 样式）——少一件即挂件半残。
	for _, want := range []string{"/", "/widget.js", "/widget.css"} {
		if !seen[want] {
			t.Errorf("免鉴权清单缺 %s（派生漏了）", want)
		}
	}
	// 数据面绝不能出现在免鉴权面。
	for _, p := range []string{"/v1/workflows", "/v1/meta", "/v1/runs"} {
		if publicPath(p) {
			t.Errorf("数据面 %s 不该免鉴权", p)
		}
	}
}

// TestWidgetAssetsEmbedded 挂件静态件必须真在二进制里（go:embed 漏文件=线上白屏，
// 而编译期不会报错 ⇒ 用例钉住）。
func TestWidgetAssetsEmbedded(t *testing.T) {
	fs := assetsFS()
	for _, name := range []string{"assets/widget.js", "assets/widget.css", "assets/demo.html"} {
		b, err := fs.Open(name)
		if err != nil {
			t.Fatalf("挂件静态件缺失 %s: %v", name, err)
		}
		_ = b.Close()
	}
	js, _ := fs.Open("assets/widget.js")
	defer js.Close()
	raw, _ := io.ReadAll(js)
	for _, mark := range []string{"bq-bubble", "bq-panel", "/v1/workflows", "/questions", "isComposing"} {
		if !strings.Contains(string(raw), mark) {
			t.Fatalf("挂件脚本缺关键标记 %q", mark)
		}
	}
}

// TestWorkflowsList 工作流清单：自建链可见（slug/名称/启用/source）。
func TestWorkflowsList(t *testing.T) {
	s, _ := newFixture(t)
	rec := do(t, s, http.MethodGet, "/v1/workflows", "tok-1", "")
	var out WorkflowList
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Workflows) != 1 {
		t.Fatalf("工作流应恰有一条，得 %d（%+v）", len(out.Workflows), out.Workflows)
	}
	w := out.Workflows[0]
	if w.Slug != chainSlug || !w.Enabled || w.Source != "custom" {
		t.Fatalf("工作流视图不对: %+v", w)
	}
}

// TestCreateRun 启动运行：202 + 会话落库 + **治理口径**（entry=chain / 粘性列=链 slug
// / creator=extapi:server / policy=plan）——治理口径错了，外部接入面就绕开了平台
// 的审批与审计面。
func TestCreateRun(t *testing.T) {
	s, db := newFixture(t)
	rec := do(t, s, http.MethodPost, "/v1/runs", "tok-1",
		`{"workflow":"`+chainSlug+`","input":"看下内存","host":"10.0.0.9"}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("启动应 202，得 %d（%s）", rec.Code, rec.Body.String())
	}
	var view RunView
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.RunID == "" || view.Workflow != chainSlug {
		t.Fatalf("运行视图不对: %+v", view)
	}
	var sess model.Session
	if err := db.Where("session_id = ?", view.RunID).First(&sess).Error; err != nil {
		t.Fatal(err)
	}
	if sess.Entry != "chain" {
		t.Fatalf("entry 应为 chain，得 %q", sess.Entry)
	}
	if sess.PinnedExpert != chainSlug {
		t.Fatalf("粘性列应钉链 slug，得 %q", sess.PinnedExpert)
	}
	if sess.Creator != "extapi:server" {
		t.Fatalf("creator 应为机器身份 extapi:server，得 %q", sess.Creator)
	}
	if sess.PolicyMode != "plan" {
		t.Fatalf("外部接入面应钉 policy=plan（无审批面），得 %q", sess.PolicyMode)
	}
	if sess.Host != "10.0.0.9" {
		t.Fatalf("目标机应落库，得 %q", sess.Host)
	}
}

// TestCreateRunRejectsBadInput 参数闸：空 input / host 与 cluster 同传。
func TestCreateRunRejectsBadInput(t *testing.T) {
	s, _ := newFixture(t)
	if rec := do(t, s, http.MethodPost, "/v1/runs", "tok-1", `{"workflow":"`+chainSlug+`","input":"  "}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("空 input 应 400，得 %d", rec.Code)
	}
	if rec := do(t, s, http.MethodPost, "/v1/runs", "tok-1",
		`{"workflow":"`+chainSlug+`","input":"x","host":"h","cluster":"c"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("host+cluster 同传应 400，得 %d", rec.Code)
	}
	if rec := do(t, s, http.MethodPost, "/v1/runs", "tok-1",
		`{"workflow":"workflow/custom/ghost","input":"x"}`); rec.Code != http.StatusNotFound {
		t.Fatalf("不存在的工作流应 404，得 %d（%s）", rec.Code, rec.Body.String())
	}
}

// TestQuestionSameSession 二次提问的**语义**钉死：走的是同会话续跑
// （InjectInput），不是新建会话——会话 ID 不变、输入进队列、状态被重开。
func TestQuestionSameSession(t *testing.T) {
	s, db := newFixture(t)
	rec := do(t, s, http.MethodPost, "/v1/runs", "tok-1", `{"workflow":"`+chainSlug+`","input":"看下内存"}`)
	var view RunView
	_ = json.Unmarshal(rec.Body.Bytes(), &view)

	// 先把会话收敛成终态（模拟引擎跑完）——终态才能续跑。
	if err := db.Model(&model.Session{}).Where("session_id = ?", view.RunID).
		Updates(map[string]any{"status": model.SessionSucceeded, "final_report": "首轮结论"}).Error; err != nil {
		t.Fatal(err)
	}

	rec = do(t, s, http.MethodPost, "/v1/runs/"+view.RunID+"/questions", "tok-1",
		`{"question":"哪个进程最吃内存？","wait":false}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("提问应 202，得 %d（%s）", rec.Code, rec.Body.String())
	}
	// 会话仍是**同一个**（没有另起 run）。
	var sess model.Session
	if err := db.Where("session_id = ?", view.RunID).First(&sess).Error; err != nil {
		t.Fatal(err)
	}
	if sess.Status != model.SessionCreated {
		t.Fatalf("终态续跑应把会话重开为 created，得 %q", sess.Status)
	}
	var cnt int64
	if err := db.Model(&model.Session{}).Where("session_id = ?", view.RunID).Count(&cnt).Error; err != nil {
		t.Fatal(err)
	}
	if cnt != 1 {
		t.Fatalf("二次提问不得新建会话（应恒 1 条），得 %d", cnt)
	}
	// 追问文本进输入队列（会话输入单源）。
	var inputs []model.SessionInput
	if err := db.Where("session_id = ?", view.RunID).Find(&inputs).Error; err != nil {
		t.Fatal(err)
	}
	found := false
	for _, in := range inputs {
		if strings.Contains(in.Content, "哪个进程最吃内存") {
			found = true
		}
	}
	if !found {
		t.Fatalf("追问文本应进会话输入队列，得 %+v", inputs)
	}
}

// TestQuestionWaitAnswers 同步提问：等本轮终态后拿到答复（本轮新报告 ≠ 上一轮旧报告）。
func TestQuestionWaitAnswers(t *testing.T) {
	s, db := newFixture(t)
	rec := do(t, s, http.MethodPost, "/v1/runs", "tok-1", `{"workflow":"`+chainSlug+`","input":"看下内存"}`)
	var view RunView
	_ = json.Unmarshal(rec.Body.Bytes(), &view)
	if err := db.Model(&model.Session{}).Where("session_id = ?", view.RunID).
		Updates(map[string]any{"status": model.SessionSucceeded, "final_report": "首轮结论"}).Error; err != nil {
		t.Fatal(err)
	}

	// 模拟引擎在本轮产出新终报（后台 goroutine，与等待循环并发）。
	go func() {
		time.Sleep(250 * time.Millisecond)
		db.Model(&model.Session{}).Where("session_id = ?", view.RunID).
			Updates(map[string]any{"status": model.SessionSucceeded, "final_report": "本轮结论：kworker 占 18%",
				"updated_at": time.Now()})
	}()

	rec = do(t, s, http.MethodPost, "/v1/runs/"+view.RunID+"/questions", "tok-1",
		`{"question":"哪个进程最吃内存？","wait":true,"timeout_seconds":5}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("同步提问应 200，得 %d（%s）", rec.Code, rec.Body.String())
	}
	var ans AnswerView
	if err := json.Unmarshal(rec.Body.Bytes(), &ans); err != nil {
		t.Fatal(err)
	}
	if ans.Status != model.SessionSucceeded {
		t.Fatalf("本轮终态应回传 succeeded，得 %q", ans.Status)
	}
	if ans.Report != "本轮结论：kworker 占 18%" {
		t.Fatalf("本轮报告应回传新产出，得 %q", ans.Report)
	}
	if ans.Answer == "" {
		t.Fatalf("答复不应为空（无流式文本时应回落本轮报告）")
	}
}

// TestEventsStreamCursor 事件流：回放 + 游标（after）——追问时不得重放上一轮正文。
func TestEventsStreamCursor(t *testing.T) {
	s, db := newFixture(t)
	rec := do(t, s, http.MethodPost, "/v1/runs", "tok-1", `{"workflow":"`+chainSlug+`","input":"x"}`)
	var view RunView
	_ = json.Unmarshal(rec.Body.Bytes(), &view)

	if err := db.Create(&model.Event{SessionID: view.RunID, CaseID: view.CaseID, Type: eventbus.EventTextDelta,
		Level: "info", Payload: []byte(`{"text":"首段"}`)}).Error; err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet,
		"/v1/runs/"+view.RunID+"/events?after=0", nil)
	req.Header.Set("Authorization", "Bearer tok-1")
	rec2 := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec2, req)
	body := rec2.Body.String()
	if !strings.Contains(body, "text_delta") || !strings.Contains(body, "首段") {
		t.Fatalf("事件流应回放已落库事件，得 %q", body)
	}
	if !strings.Contains(body, "id: ") {
		t.Fatalf("事件帧应带游标 id（追问靠它续订），得 %q", body)
	}
}

// TestEventsStreamReplayPaging 回放翻页取尽：单页 500 条不能截断长链
// （2026-11-25 实弹：>500 条事件时 turn_ended 落在第二页之后，挂件永远「运行中」）。
func TestEventsStreamReplayPaging(t *testing.T) {
	s, db := newFixture(t)
	rec := do(t, s, http.MethodPost, "/v1/runs", "tok-1", `{"workflow":"`+chainSlug+`","input":"x"}`)
	var view RunView
	_ = json.Unmarshal(rec.Body.Bytes(), &view)

	const n = 620 // 跨两页（500+120）
	rows := make([]model.Event, 0, n)
	for i := 0; i < n; i++ {
		rows = append(rows, model.Event{
			SessionID: view.RunID, CaseID: view.CaseID, Type: eventbus.EventTextDelta, Level: "info",
			Payload: []byte(`{"text":"e` + itoa(i) + `"}`),
		})
	}
	if err := db.CreateInBatches(rows, 200).Error; err != nil {
		t.Fatal(err)
	}
	// 终态事件放最后（第二页）：回放不全就看不到它。
	if err := db.Create(&model.Event{SessionID: view.RunID, CaseID: view.CaseID, Type: eventbus.EventTurnEnded,
		Level: "info", Payload: []byte(`{"status":"succeeded"}`)}).Error; err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet,
		"/v1/runs/"+view.RunID+"/events?after=0", nil)
	req.Header.Set("Authorization", "Bearer tok-1")
	rec2 := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec2, req)
	body := rec2.Body.String()
	if !strings.Contains(body, `"e619"`) {
		t.Fatalf("回放应取尽第二页（末条 e619），实际截断于 %d 字节", len(body))
	}
	if !strings.Contains(body, "turn_ended") {
		t.Fatalf("回放应含终态 turn_ended（挂件靠它收尾），得 %q", body[len(body)-200:])
	}
}

// TestEventsStreamBodyReport body=report：只放行最终报告增量，跳过各环节中间输出
// （多环节链的 text_delta 是原始报告 JSON 片段，拼进挂件气泡=噪声）。
// 批700 判据：报告四帧齐全、零 text_delta/tool_call 混入、缺省仍放行 text_delta。
func TestEventsStreamBodyReport(t *testing.T) {
	s, db := newFixture(t)
	rec := do(t, s, http.MethodPost, "/v1/runs", "tok-1", `{"workflow":"`+chainSlug+`","input":"x"}`)
	var view RunView
	_ = json.Unmarshal(rec.Body.Bytes(), &view)

	for _, ev := range []struct {
		typ     string
		payload string
	}{
		{eventbus.EventTurnStarted, `{}`},
		{eventbus.EventTextDelta, `{"text":"中间段"}`},
		{eventbus.EventTextDelta, `{"text":"中间段2"}`},
		{eventbus.EventToolCall, `{"tool":"secret-tool"}`},
		{eventbus.EventReportDelta, `{"text":"终稿段"}`},
		{eventbus.EventStepFinished, `{"agent":"a","status":"succeeded"}`},
		{eventbus.EventTurnEnded, `{"status":"succeeded"}`},
	} {
		if err := db.Create(&model.Event{SessionID: view.RunID, CaseID: view.CaseID, Type: ev.typ,
			Level: "info", Payload: []byte(ev.payload)}).Error; err != nil {
			t.Fatal(err)
		}
	}

	// stream 拉一次事件流（query 原样拼在 events 端点后），返回 SSE 全文。
	stream := func(t *testing.T, query string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet,
			"/v1/runs/"+view.RunID+"/events?"+query, nil)
		req.Header.Set("Authorization", "Bearer tok-1")
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		return rec.Body.String()
	}

	// body=report：报告四帧齐全，过程帧（text_delta/tool_call）零混入。
	body := stream(t, "body=report&after=0")
	for _, typ := range []string{
		eventbus.EventTurnStarted, eventbus.EventReportDelta,
		eventbus.EventStepFinished, eventbus.EventTurnEnded,
	} {
		if n := strings.Count(body, "event: "+typ+"\n"); n != 1 {
			t.Fatalf("body=report 应恰好一帧 %s，得 %d 帧：%q", typ, n, body)
		}
	}
	if strings.Contains(body, "中间段") {
		t.Fatalf("body=report 不应回放中间 text_delta，得 %q", body)
	}
	if strings.Contains(body, "tool_call") {
		t.Fatalf("body=report 不应回放 tool_call（工具原始输出不外放），得 %q", body)
	}
	if n := strings.Count(body, "event: "+eventbus.EventTextDelta+"\n"); n != 0 {
		t.Fatalf("body=report 不应外放 text_delta 帧（类型级断言），得 %d 帧：%q", n, body)
	}
	if !strings.Contains(body, "终稿段") {
		t.Fatalf("body=report 应回放 report_delta，得 %q", body)
	}

	// 缺省（无 body 参数）：text_delta 照常放行（既有挂件形态零回归）。
	body = stream(t, "after=0")
	if !strings.Contains(body, "中间段") {
		t.Fatalf("缺省形态应放行 text_delta（中间段），得 %q", body)
	}
}

// TestToFrameMatchesExtAPIGate 闸放行集==switch 覆盖集对齐表：AllowExtAPIFrame
// 放行的类型 toFrame 必须出帧，拦下的必须返回 nil（reportOnly 两形态都验）。
// 漂移方向（批C2 评审钉死）：主 API 无 switch、按白名单泛化透传 ⇒ 单源加帧而
// toFrame 的 switch 未跟时，表现为 extapi **静默丢帧**（fail-closed，switch
// fall-through return nil）而主 API 照常出帧——不是空字段帧外放。
func TestToFrameMatchesExtAPIGate(t *testing.T) {
	types := []string{
		// 闸放行面：报告四帧 + 缺省形态的 text_delta。
		eventbus.EventTurnStarted, eventbus.EventReportDelta,
		eventbus.EventStepFinished, eventbus.EventTurnEnded,
		eventbus.EventTextDelta,
		// 闸拦下面（抽样：过程帧 + 旁路留痕帧）。
		eventbus.EventToolCall, eventbus.EventToolResult,
		eventbus.EventReasoningDelta, eventbus.EventStepStarted,
		eventbus.EventLLMUsage, eventbus.EventReportValidated,
	}
	for _, typ := range types {
		for _, reportOnly := range []bool{true, false} {
			gate := events.AllowExtAPIFrame(typ, reportOnly)
			frame := toFrame(eventbus.Event{Type: typ}, reportOnly)
			if gate != (frame != nil) {
				t.Fatalf("闸/switch 漂移：%s reportOnly=%v AllowExtAPIFrame=%v 但 toFrame 出帧=%v",
					typ, reportOnly, gate, frame != nil)
			}
		}
	}
}

// itoa 测试用十进制（避免额外 import strconv 与业务 import 争名）。
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

// TestCORSAllowedOrigins CORS：缺省不放行（跨源=浏览器拦）；显式登记才发头；预检 204。
func TestCORSAllowedOrigins(t *testing.T) {
	s, _ := newFixture(t)
	rec := do(t, s, http.MethodGet, "/v1/workflows", "tok-1", "")
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("缺省不应放行跨源，得 %q", got)
	}

	s2, _ := newFixture(t)
	s2.origins = []string{"http://host.example"}
	req := httptest.NewRequest(http.MethodGet, "/v1/workflows", nil)
	req.Header.Set("Authorization", "Bearer tok-1")
	req.Header.Set("Origin", "http://host.example")
	rec = httptest.NewRecorder()
	s2.Handler().ServeHTTP(rec, req)
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "http://host.example" {
		t.Fatalf("登记来源应放行，得 %q", got)
	}

	// 未登记来源不放行。
	req = httptest.NewRequest(http.MethodGet, "/v1/workflows", nil)
	req.Header.Set("Authorization", "Bearer tok-1")
	req.Header.Set("Origin", "http://evil.example")
	rec = httptest.NewRecorder()
	s2.Handler().ServeHTTP(rec, req)
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("未登记来源不应放行，得 %q", got)
	}

	// 预检：不带 Authorization 头 ⇒ 不能被鉴权拦（否则跨源嵌入必挂）。
	req = httptest.NewRequest(http.MethodOptions, "/v1/workflows", nil)
	req.Header.Set("Origin", "http://host.example")
	rec = httptest.NewRecorder()
	s2.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("预检应 204，得 %d", rec.Code)
	}
}

// TestCreateRunPathAlias REST 形态别名：路径段里的 slug 必须 %2F 编码（Go 路由
// 通配符只吃一段；未编码会被当成多段 ⇒ 404）。
func TestCreateRunPathAlias(t *testing.T) {
	s, _ := newFixture(t)
	rec := do(t, s, http.MethodPost, "/v1/workflows/workflow%2Fcustom%2Ft/runs", "tok-1", `{"input":"x"}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("%%2F 编码的路径形态应 202，得 %d（%s）", rec.Code, rec.Body.String())
	}
	// 未编码 = 多段路径 ⇒ 不匹配（这是路由事实，不是本包的判定）：
	// 判据只钉「没有创建成功」，不钉具体状态码（Go mux 给 404 还是 405 随注册面变）。
	rec = do(t, s, http.MethodPost, "/v1/workflows/workflow/custom/t/runs", "tok-1", `{"input":"x"}`)
	if rec.Code == http.StatusAccepted {
		t.Fatalf("未编码的多段路径不应创建成功（主推请求体形态），得 %d", rec.Code)
	}
}

// TestMachineIdentityQuotaExempt 机器身份不进配额（外部程序是平台机器身份，
// 不冒充真人）：零 Viewer 的 Role 为空 ⇒ 配额闸不扣。
func TestMachineIdentityQuotaExempt(t *testing.T) {
	if !model.IsMachineCreator(machineCreator()) {
		t.Fatalf("extapi creator 应是机器身份: %q", machineCreator())
	}
	if got := model.SessionPriorityFor(machineCreator()); got != model.SessionPriorityHuman {
		t.Fatalf("外部接入面按人工交互档抢派（同步客户端等回复），得 %d", got)
	}
}

// TestDemoInlineScriptParseable ⭐ 演示页的**内联脚本**必须真的能被浏览器解析。
//
// 为什么要有这道：HTML 的 script 块按「第一个字面量 </script>」结束 ⇒ 脚本里写
// `"</script>"`（哪怕在字符串里）会把 JS **截断**，浏览器随后报
// `Uncaught SyntaxError` ⇒ **页面看着完全正常（HTML 是静态的），但所有交互都死了**
// （按钮点了没反应、字段不填、工作流清单永远空白）。
// ⇒ 这个失效形态极隐蔽：没有任何 HTTP 错误、没有 5xx，只有「点了没反应」。
//
// 判据：内联脚本体内**不得出现字面量 `</script`**（正确写法是 `<\/script>`，
// JS 语义相同但 HTML 解析器看不见）。
func TestDemoInlineScriptParseable(t *testing.T) {
	b, err := assets.ReadFile("assets/demo.html")
	if err != nil {
		t.Fatalf("读演示页失败: %v", err)
	}
	html := string(b)
	const openTag = "<script>"
	const closeTag = "</script>"
	start := strings.Index(html, openTag)
	if start < 0 {
		t.Fatal("演示页没有内联脚本块")
	}
	start += len(openTag)
	end := strings.Index(html[start:], closeTag)
	if end < 0 {
		t.Fatal("演示页的内联脚本没有闭合")
	}
	inline := html[start : start+end]
	if strings.Contains(inline, closeTag) {
		t.Fatal("内联脚本体内出现字面量 </script> ⇒ 浏览器会提前闭合脚本块（整页 JS 语法错误、交互全死）")
	}
	// 反向自查：闭合标签必须真的只有一个（多一个说明 HTML 层面就已错位）。
	if n := strings.Count(html, closeTag); n != 1 {
		t.Fatalf("演示页的 </script> 数量 = %d（应为 1；多出来的说明脚本块被字面量提前闭合了）", n)
	}
	// 片段模板必须给出**闭合**的 script 标签（否则接入方复制过去是残标签）。
	// Go 的反引号原始字符串里 `\` 是字面量一个反斜杠 ⇒ 这里写 `<\/script>`。
	if !strings.Contains(inline, `<\/script>`) {
		t.Error("片段模板未使用转义写法 <\\/script>（JS 里等价，HTML 解析器安全）")
	}
}
