package repo

// repo_more_test.go —— 三个目录型/登记型数据族的覆盖清欠（第二轮）：
// Project（0.23 项目空间）/ Runner（M3-A 执行机登记）/ ChainRevision（M4-A 链修订）。
// 每族一条生命周期链路 + 关键负路径（404 语义/条件更新零行）。

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func moreFixture(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.Project{}, &model.Session{}, &model.Runner{},
		&model.ChainRevision{}, &model.ChainTemplate{}, &model.RSITask{}, &model.RSITransition{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

// TestProjectLifecycle 项目空间数据族：创建/更新/列表过滤（creator 与 team 两路）/
// 会话解绑/删除。
func TestProjectLifecycle(t *testing.T) {
	db := moreFixture(t)
	ctx := context.Background()

	p := &model.Project{ID: "pj-1", Name: "运维中台", Creator: "alice"}
	if err := CreateProject(ctx, db, p); err != nil {
		t.Fatalf("create: %v", err)
	}
	// 会话挂靠后解绑计数。
	sess := &model.Session{SessionID: "s1", CaseID: "c1", Status: "running", Creator: "alice", ProjectID: "pj-1"}
	if err := db.Create(sess).Error; err != nil {
		t.Fatalf("seed session: %v", err)
	}
	n, err := UnassignProjectSessions(ctx, db, "pj-1")
	if err != nil || n != 1 {
		t.Fatalf("unassign: n=%d err=%v", n, err)
	}
	var cleared model.Session
	if err := db.First(&cleared, "session_id = ?", "s1").Error; err != nil || cleared.ProjectID != "" {
		t.Fatalf("会话应解绑: %+v %v", cleared.ProjectID, err)
	}
	if err := UpdateProject(ctx, db, "pj-1", "新名", "描述", "#f00"); err != nil {
		t.Fatalf("update: %v", err)
	}
	got, err := GetProject(ctx, db, "pj-1")
	if err != nil || got == nil || got.Name != "新名" {
		t.Fatalf("get: %+v %v", got, err)
	}
	if missing, err := GetProject(ctx, db, "pj-x"); err != nil || missing != nil {
		t.Fatalf("缺行应 (nil,nil): %+v %v", missing, err)
	}
	// 列表过滤三路：creator 命中 / team 命中 / 非 all 且无 creator = 空集。
	if err := db.Create(&model.Project{ID: "pj-2", Name: "团队项目", Creator: "bob", TeamID: "t1"}).Error; err != nil {
		t.Fatalf("create2: %v", err)
	}
	mine, err := ListProjects(ctx, db, "alice", nil, false)
	if err != nil || len(mine) != 1 {
		t.Fatalf("creator 过滤: %d %v", len(mine), err)
	}
	team, err := ListProjects(ctx, db, "carol", []string{"t1"}, false)
	if err != nil || len(team) != 1 || team[0].ID != "pj-2" {
		t.Fatalf("team 过滤: %+v %v", team, err)
	}
	anon, err := ListProjects(ctx, db, "", nil, false)
	if err != nil || len(anon) != 0 {
		t.Fatalf("空 creator 应空集: %d %v", len(anon), err)
	}
	all, err := ListProjects(ctx, db, "", nil, true)
	if err != nil || len(all) != 2 {
		t.Fatalf("all 视角: %d %v", len(all), err)
	}
	if err := DeleteProject(ctx, db, "pj-1"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if gone, _ := GetProject(ctx, db, "pj-1"); gone != nil {
		t.Fatal("删除后应不可见")
	}
}

// TestRunnerLifecycle 执行机登记族：创建/主键与令牌哈希解析/列表/条件更新零行/
// 心跳零行/候选过滤（enabled+auto_assign）/删除。
func TestRunnerLifecycle(t *testing.T) {
	db := moreFixture(t)
	ctx := context.Background()

	m := &model.Runner{ID: 1, Name: "node-a", Kind: model.RunnerKindPlatform, TokenHash: "tok-1", AutoAssign: true, Enabled: true}
	if err := CreateRunner(ctx, db, m); err != nil {
		t.Fatalf("create: %v", err)
	}
	got, err := GetRunner(ctx, db, 1)
	if err != nil || got.Name != "node-a" {
		t.Fatalf("get: %+v %v", got, err)
	}
	if _, err := GetRunner(ctx, db, 99); !errors.Is(err, ErrRunnerNotFound) {
		t.Fatalf("缺行应 ErrRunnerNotFound: %v", err)
	}
	byTok, err := GetRunnerByTokenHash(ctx, db, "tok-1")
	if err != nil || byTok.ID != 1 {
		t.Fatalf("by token: %+v %v", byTok, err)
	}
	if _, err := GetRunnerByTokenHash(ctx, db, "nope"); !errors.Is(err, ErrRunnerNotFound) {
		t.Fatalf("未知令牌应 ErrRunnerNotFound: %v", err)
	}
	list, err := ListRunners(ctx, db)
	if err != nil || len(list) != 1 {
		t.Fatalf("list: %d %v", len(list), err)
	}
	// 候选过滤：disabled/auto_assign=false 的不进候选集。
	if err := db.Create(&model.Runner{ID: 2, Name: "node-b", Kind: model.RunnerKindPlatform,
		TokenHash: "tok-2", AutoAssign: false, Enabled: true}).Error; err != nil {
		t.Fatalf("create2: %v", err)
	}
	// ⚠️ Enabled 带 default:true：Create 传 false（零值）会被 default 吞成 true
	//（GORM 布尔缺省坑）——关停走显式 Update。
	if err := db.Create(&model.Runner{ID: 3, Name: "node-c", Kind: model.RunnerKindPlatform,
		TokenHash: "tok-3", AutoAssign: true, Enabled: true}).Error; err != nil {
		t.Fatalf("create3: %v", err)
	}
	if err := db.Model(&model.Runner{}).Where("id = ?", 3).Update("enabled", false).Error; err != nil {
		t.Fatalf("disable node-c: %v", err)
	}
	cands, err := RunnerCandidates(ctx, db)
	if err != nil || len(cands) != 1 || cands[0].ID != 1 {
		t.Fatalf("候选应只含 enabled+auto_assign: %d %v", len(cands), err)
	}
	// 心跳：命中与零行两路。
	if err := HeartbeatRunner(ctx, db, 1, 2, time.Now()); err != nil {
		t.Fatalf("heartbeat: %v", err)
	}
	if err := HeartbeatRunner(ctx, db, 99, 0, time.Now()); !errors.Is(err, ErrRunnerNotFound) {
		t.Fatalf("心跳缺行应 ErrRunnerNotFound: %v", err)
	}
	// 条件更新：命中与零行两路。
	if err := UpdateRunnerFields(ctx, db, 1, map[string]any{"concurrency_limit": 4}); err != nil {
		t.Fatalf("update: %v", err)
	}
	if err := UpdateRunnerFields(ctx, db, 99, map[string]any{"concurrency_limit": 4}); !errors.Is(err, ErrRunnerNotFound) {
		t.Fatalf("更新缺行应 ErrRunnerNotFound: %v", err)
	}
	if err := DeleteRunner(ctx, db, 3); err != nil {
		t.Fatalf("delete: %v", err)
	}
	list, _ = ListRunners(ctx, db)
	if len(list) != 2 {
		t.Fatalf("删除后应剩 2 台: %d", len(list))
	}
}

// TestChainRevisionLifecycle 链修订族：创建/清单倒序/Latest/Get/SetState 零行/
// 发布指针/发布归档。
func TestChainRevisionLifecycle(t *testing.T) {
	db := moreFixture(t)
	ctx := context.Background()

	for rev := 1; rev <= 3; rev++ {
		r := &model.ChainRevision{ChainID: "c1", Rev: rev, Spec: []byte("spec"), Hash: "h", State: model.ChainRevDraft}
		if err := CreateChainRevision(ctx, db, r); err != nil {
			t.Fatalf("create rev%d: %v", rev, err)
		}
	}
	list, err := ListChainRevisions(ctx, db, "c1")
	if err != nil || len(list) != 3 || list[0].Rev != 3 {
		t.Fatalf("清单应 rev 倒序: %+v %v", list, err)
	}
	latest, err := LatestChainRevision(ctx, db, "c1")
	if err != nil || latest.Rev != 3 {
		t.Fatalf("latest: %+v %v", latest, err)
	}
	if _, err := LatestChainRevision(ctx, db, "nope"); !errors.Is(err, ErrChainRevisionNotFound) {
		t.Fatalf("缺链应 ErrChainRevisionNotFound: %v", err)
	}
	got, err := GetChainRevision(ctx, db, "c1", 2)
	if err != nil || got.Rev != 2 {
		t.Fatalf("get rev2: %+v %v", got, err)
	}
	if err := SetChainRevisionState(ctx, db, list[0].ID, model.ChainRevPublished); err != nil {
		t.Fatalf("set state: %v", err)
	}
	if err := SetChainRevisionState(ctx, db, 999, model.ChainRevPublished); !errors.Is(err, ErrChainRevisionNotFound) {
		t.Fatalf("set state 缺行应 ErrChainRevisionNotFound: %v", err)
	}
	// 发布指针落 template 行（published_rev/live_hash/spec 三写）。
	tpl := &model.ChainTemplate{ID: "c1", Slug: "workflow/custom/t", Name: "t"}
	if err := db.Create(tpl).Error; err != nil {
		t.Fatalf("seed template: %v", err)
	}
	if err := UpdateChainPublishPoint(ctx, db, "c1", 3, []byte("live-spec"), "live-h"); err != nil {
		t.Fatalf("publish point: %v", err)
	}
	var tplRow model.ChainTemplate
	if err := db.First(&tplRow, "id = ?", "c1").Error; err != nil || tplRow.PublishedRev != 3 || tplRow.LiveHash != "live-h" {
		t.Fatalf("发布指针应落 template: %+v %v", tplRow, err)
	}
	pub, err := GetPublishedChainRevision(ctx, db, "c1")
	if err != nil || pub.Rev != 3 {
		t.Fatalf("published 读面: %+v %v", pub, err)
	}
	if err := ArchivePublishedChainRevisions(ctx, db, "c1"); err != nil {
		t.Fatalf("archive: %v", err)
	}
	archived, _ := GetChainRevision(ctx, db, "c1", 3)
	if archived.State != model.ChainRevArchived {
		t.Fatalf("旧发布应归档: %s", archived.State)
	}
}

// TestRSITaskLifecycle RSI 任务数据族：CRUD + CAS 迁移（含留痕同事务）+ 竞态
// 输家 false + 词表外迁移拒绝在 model 层（此处只测 CAS 判据）。
func TestRSITaskLifecycle(t *testing.T) {
	db := moreFixture(t)
	ctx := context.Background()

	m := &model.RSITask{Title: "改进 terminalx 采集", TargetKind: model.RSITargetExpert,
		TargetRef: "specialists/io-analysis", State: model.RSIStateProposed, CreatedBy: "alice"}
	if err := CreateRSITask(ctx, db, m); err != nil {
		t.Fatalf("create: %v", err)
	}
	got, err := GetRSITask(ctx, db, m.ID)
	if err != nil || got.State != model.RSIStateProposed {
		t.Fatalf("get: %+v %v", got, err)
	}
	if _, err := GetRSITask(ctx, db, 999); !errors.Is(err, ErrRSITaskNotFound) {
		t.Fatalf("缺行应 ErrRSITaskNotFound: %v", err)
	}
	if err := db.Create(&model.RSITask{Title: "早一笔", TargetKind: model.RSITargetChain,
		TargetRef: "workflow/custom/t", State: model.RSIStateCancelled, CreatedBy: "alice"}).Error; err != nil {
		t.Fatalf("create second: %v", err)
	}
	list, err := ListRSITasks(ctx, db, 0)
	if err != nil || len(list) != 2 {
		t.Fatalf("list: %d %v", len(list), err)
	}
	if _, err := ListRSITasks(ctx, db, -5); err != nil {
		t.Fatalf("limit 钳位不应报错: %v", err)
	}
	// 条件字段更新：命中与零行。
	if err := UpdateRSITaskFields(ctx, db, m.ID, map[string]any{"title": "改进 v2"}); err != nil {
		t.Fatalf("update: %v", err)
	}
	if err := UpdateRSITaskFields(ctx, db, 999, map[string]any{"title": "x"}); !errors.Is(err, ErrRSITaskNotFound) {
		t.Fatalf("更新缺行应 ErrRSITaskNotFound: %v", err)
	}
	// CAS 迁移：赢家推进 + 留痕同事务；输家（from 不匹配）false 且不写历史。
	ok, err := AdvanceRSITaskWithHistory(ctx, db, m.ID, model.RSIStateProposed, model.RSIStateDrafting,
		map[string]any{"draft_ref": "asset-ver:1"}, &model.RSITransition{Actor: "alice"})
	if err != nil || !ok {
		t.Fatalf("CAS 赢家: %v %v", ok, err)
	}
	trs, err := ListRSITransitions(ctx, db, m.ID, 10)
	if err != nil || len(trs) != 1 || trs[0].FromState != model.RSIStateProposed || trs[0].TaskID != m.ID {
		t.Fatalf("迁移留痕应同事务落一行: %+v %v", trs, err)
	}
	ok2, err := AdvanceRSITaskWithHistory(ctx, db, m.ID, model.RSIStateProposed, model.RSIStateDrafting,
		nil, &model.RSITransition{Actor: "bob"})
	if err != nil || ok2 {
		t.Fatalf("陈旧 from 应 false: %v %v", ok2, err)
	}
	trs2, _ := ListRSITransitions(ctx, db, m.ID, 10)
	if len(trs2) != 1 {
		t.Fatalf("输家不得写历史: %d", len(trs2))
	}
	// AdvanceRSITask（无留痕形态）：命中 + fields 不得覆盖 state。
	ok3, err := AdvanceRSITask(ctx, db, m.ID, model.RSIStateDrafting, model.RSIStateCancelled,
		map[string]any{"state": "hijack"})
	if err != nil || !ok3 {
		t.Fatalf("CAS 取消: %v %v", ok3, err)
	}
	final, _ := GetRSITask(ctx, db, m.ID)
	if final.State != model.RSIStateCancelled {
		t.Fatalf("终态应为 cancelled: %s", final.State)
	}
}

// TestSessionSmallFaces 会话面小函数三件：按状态列表 / trace 回写 / 创建者时间窗认领。
func TestSessionSmallFaces(t *testing.T) {
	db := moreFixture(t)
	ctx := context.Background()
	now := time.Now()
	seeds := []model.Session{
		{SessionID: "s-a", CaseID: "c1", Status: "running", Creator: "automation:job-1", CreatedAt: now},
		{SessionID: "s-b", CaseID: "c1", Status: "running", Creator: "automation:job-2", CreatedAt: now},
		{SessionID: "s-c", CaseID: "c1", Status: "succeeded", Creator: "automation:job-1", CreatedAt: now},
	}
	for i := range seeds {
		if err := db.Create(&seeds[i]).Error; err != nil {
			t.Fatalf("seed %s: %v", seeds[i].SessionID, err)
		}
	}
	running, err := ListSessionsByStatus(ctx, db, "running", 10)
	if err != nil || len(running) != 2 {
		t.Fatalf("按状态列表: %d %v", len(running), err)
	}
	if err := SetSessionTraceID(ctx, db, "s-a", "trace-1"); err != nil {
		t.Fatalf("set trace: %v", err)
	}
	var marked model.Session
	if err := db.First(&marked, "session_id = ?", "s-a").Error; err != nil || marked.TraceID != "trace-1" {
		t.Fatalf("trace 回写: %+v %v", marked.TraceID, err)
	}
	// 时间窗认领：since 之后该创建者的最新一条；窗口之前 = nil。
	got, err := LatestSessionByCreatorSince(ctx, db, "automation:job-1", now.Add(-time.Second))
	if err != nil || got == nil || got.SessionID != "s-c" {
		t.Fatalf("时间窗认领: %+v %v", got, err)
	}
	none, err := LatestSessionByCreatorSince(ctx, db, "automation:job-1", now.Add(time.Minute))
	if err != nil || none != nil {
		t.Fatalf("窗口前应 nil: %+v %v", none, err)
	}
}
