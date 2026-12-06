// RSI 改进任务单测（M5-C1）：状态机闭集/必填闸（草稿/验证运行/发布哈希/回滚原因）/
// CAS 冲突/权限守卫/列表排序。
package rsi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
)

func fixture(t *testing.T) (*Svc, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.RSITask{}, &model.RSITransition{}, &model.ChainTemplate{}); err != nil {
		t.Fatal(err)
	}
	return NewSvc(db), db
}

func admin() identity.Viewer  { return identity.Viewer{Identity: "admin", Role: "admin"} }
func normal() identity.Viewer { return identity.Viewer{Identity: "alice", Role: "user"} }

func mustCreate(t *testing.T, s *Svc) *model.RSITask {
	t.Helper()
	row, err := s.Create(context.Background(), admin(), CreateInput{
		Title: "提升 io-analysis 根因命中率", Problem: "三例磁盘故障归因偏差",
		TargetKind: model.RSITargetExpert, TargetRef: "specialists/io-analysis",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	return row
}

func TestCreateAndGuard(t *testing.T) {
	s, _ := fixture(t)
	ctx := context.Background()
	row := mustCreate(t, s)
	if row.State != model.RSIStateProposed {
		t.Fatalf("state=%s want proposed", row.State)
	}
	if _, err := s.Create(ctx, normal(), CreateInput{Title: "x", TargetKind: model.RSITargetSkill, TargetRef: "y"}); err == nil || !strings.Contains(err.Error(), "仅管理员") {
		t.Fatalf("非 admin 应 403: %v", err)
	}
	if _, err := s.Create(ctx, admin(), CreateInput{Title: "", TargetKind: model.RSITargetSkill, TargetRef: "y"}); err == nil {
		t.Fatal("空标题应 400")
	}
	if _, err := s.Create(ctx, admin(), CreateInput{Title: "x", TargetKind: "wat", TargetRef: "y"}); err == nil {
		t.Fatal("非法目标类型应 400")
	}
	if _, err := s.List(ctx, normal(), 10); err == nil || !strings.Contains(err.Error(), "仅管理员") {
		t.Fatalf("非 admin 列表应 403: %v", err)
	}
}

func TestLifecycleHappyPathAndRequiredGates(t *testing.T) {
	s, _ := fixture(t)
	ctx := context.Background()
	row := mustCreate(t, s)
	id := row.ID

	// proposed → drafting 合法；proposed → published 非法（跳级）
	if _, err := s.Advance(ctx, admin(), id, model.RSIStatePublished, AdvanceOptions{PublishedVersion: "v1", LiveHash: "h"}); err == nil || !strings.Contains(err.Error(), "非法") {
		t.Fatalf("跳级迁移应 409: %v", err)
	}
	if _, err := s.Advance(ctx, admin(), id, model.RSIStateDrafting, AdvanceOptions{}); err != nil {
		t.Fatalf("drafting: %v", err)
	}
	// → verifying 必须草稿
	if _, err := s.Advance(ctx, admin(), id, model.RSIStateVerifying, AdvanceOptions{}); err == nil || !strings.Contains(err.Error(), "修改稿") {
		t.Fatalf("缺草稿应 400: %v", err)
	}
	cur, err := s.Advance(ctx, admin(), id, model.RSIStateVerifying, AdvanceOptions{DraftRef: "expert@v2-draft"})
	if err != nil || cur.State != model.RSIStateVerifying || cur.DraftRef != "expert@v2-draft" {
		t.Fatalf("verifying: %+v err=%v", cur, err)
	}
	// → trial 必须有验证运行
	if _, err := s.Advance(ctx, admin(), id, model.RSIStateTrial, AdvanceOptions{}); err == nil || !strings.Contains(err.Error(), "回放验证") {
		t.Fatalf("缺验证运行应 400: %v", err)
	}
	cur, err = s.Advance(ctx, admin(), id, model.RSIStateTrial, AdvanceOptions{VerifyEvalRunID: "run-1", TrialScope: "team:ops"})
	if err != nil || cur.State != model.RSIStateTrial || cur.VerifyEvalRunID != "run-1" || cur.TrialScope != "team:ops" {
		t.Fatalf("trial: %+v err=%v", cur, err)
	}
	// → published 必须有版本+哈希
	if _, err := s.Advance(ctx, admin(), id, model.RSIStatePublished, AdvanceOptions{}); err == nil || !strings.Contains(err.Error(), "发布版本") {
		t.Fatalf("缺版本/哈希应 400: %v", err)
	}
	cur, err = s.Advance(ctx, admin(), id, model.RSIStatePublished, AdvanceOptions{PublishedVersion: "2026.12.1", LiveHash: "abc123"})
	if err != nil || cur.State != model.RSIStatePublished || cur.PublishedVersion != "2026.12.1" || cur.LiveHash != "abc123" {
		t.Fatalf("published: %+v err=%v", cur, err)
	}
	// 观察期：published → observing → published（观察通过收口）
	if _, err := s.Advance(ctx, admin(), id, model.RSIStateObserving, AdvanceOptions{}); err != nil {
		t.Fatalf("observing: %v", err)
	}
	if _, err := s.Advance(ctx, admin(), id, model.RSIStatePublished, AdvanceOptions{PublishedVersion: "2026.12.1", LiveHash: "abc123"}); err != nil {
		t.Fatalf("observing→published: %v", err)
	}
	// 回滚必须原因
	if _, err := s.Advance(ctx, admin(), id, model.RSIStateRolledBack, AdvanceOptions{}); err == nil || !strings.Contains(err.Error(), "原因") {
		t.Fatalf("缺回滚原因应 400: %v", err)
	}
	cur, err = s.Advance(ctx, admin(), id, model.RSIStateRolledBack, AdvanceOptions{RollbackReason: "观察期成功率下降 10%"})
	if err != nil || cur.State != model.RSIStateRolledBack || cur.RollbackReason == "" {
		t.Fatalf("rolled_back: %+v err=%v", cur, err)
	}
	// 终态不可再迁
	if _, err := s.Advance(ctx, admin(), id, model.RSIStateDrafting, AdvanceOptions{}); err == nil || !strings.Contains(err.Error(), "非法") {
		t.Fatalf("终态迁移应 409: %v", err)
	}
}

func TestCancelPathAndCAS(t *testing.T) {
	s, db := fixture(t)
	ctx := context.Background()
	row := mustCreate(t, s)
	if _, err := s.Advance(ctx, admin(), row.ID, model.RSIStateCancelled, AdvanceOptions{}); err != nil {
		t.Fatalf("proposed→cancelled: %v", err)
	}
	// 直接 repo CAS：from 不匹配 ⇒ false（并发被推进语义）
	if ok, err := repo.AdvanceRSITask(ctx, db, row.ID, model.RSIStateProposed, model.RSIStateDrafting, nil); err != nil || ok {
		t.Fatalf("过期 from CAS 应 false: ok=%v err=%v", ok, err)
	}
}

func TestListOrdering(t *testing.T) {
	s, _ := fixture(t)
	ctx := context.Background()
	first := mustCreate(t, s)
	_, err := s.Create(ctx, admin(), CreateInput{Title: "第二条", TargetKind: model.RSITargetChain, TargetRef: "workflow/custom/x"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Advance(ctx, admin(), first.ID, model.RSIStateDrafting, AdvanceOptions{}); err != nil {
		t.Fatal(err)
	}
	list, err := s.List(ctx, admin(), 10)
	if err != nil || len(list) != 2 {
		t.Fatalf("list: %v len=%d", err, len(list))
	}
	if list[0].ID != first.ID {
		t.Fatalf("刚推进的任务应在首位: %d vs %d", list[0].ID, first.ID)
	}
}

// TestAdvanceRecordsTransitions 每次推进同事务落一条留痕（#8）：时间正序、含 actor 与依据。
func TestAdvanceRecordsTransitions(t *testing.T) {
	s, _ := fixture(t)
	ctx := context.Background()
	row := mustCreate(t, s)
	if _, err := s.Advance(ctx, admin(), row.ID, model.RSIStateDrafting, AdvanceOptions{}); err != nil {
		t.Fatalf("drafting: %v", err)
	}
	if _, err := s.Advance(ctx, admin(), row.ID, model.RSIStateVerifying, AdvanceOptions{DraftRef: "draft/io-v2"}); err != nil {
		t.Fatalf("verifying: %v", err)
	}
	hist, err := s.Transitions(ctx, admin(), row.ID, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(hist) != 2 {
		t.Fatalf("应 2 条迁移: %+v", hist)
	}
	if hist[0].FromState != model.RSIStateProposed || hist[0].ToState != model.RSIStateDrafting || hist[0].Actor != "admin" {
		t.Fatalf("首条留痕不符: %+v", hist[0])
	}
	if hist[1].ToState != model.RSIStateVerifying || !strings.Contains(hist[1].Note, "draft/io-v2") {
		t.Fatalf("次条应带草稿依据: %+v", hist[1])
	}
	if _, err := s.Transitions(ctx, normal(), row.ID, 50); err == nil {
		t.Fatal("非 admin 不应读迁移历史")
	}
}

// TestVersionState 版本核对三态（#21）：链目标按当前 spec 哈希比对；非链/缺行 unknown。
func TestVersionState(t *testing.T) {
	s, db := fixture(t)
	ctx := context.Background()
	spec := []byte("version: 3\nslug: workflow/custom/risk\n")
	sum := sha256.Sum256(spec)
	hash := hex.EncodeToString(sum[:])
	if err := db.Create(&model.ChainTemplate{ID: "c1", Slug: "workflow/custom/risk", Name: "风控", Spec: spec, LiveHash: hash}).Error; err != nil {
		t.Fatal(err)
	}
	task := &model.RSITask{TargetKind: model.RSITargetChain, TargetRef: "workflow/custom/risk", LiveHash: hash}
	if got := s.VersionState(ctx, task); got != "match" {
		t.Fatalf("同哈希应 match: %s", got)
	}
	if err := db.Model(&model.ChainTemplate{}).Where("id = ?", "c1").Update("spec", []byte("version: 3\nslug: workflow/custom/risk\n# changed\n")).Error; err != nil {
		t.Fatal(err)
	}
	if got := s.VersionState(ctx, task); got != "drifted" {
		t.Fatalf("内容变更应 drifted: %s", got)
	}
	task.TargetKind = model.RSITargetExpert
	if got := s.VersionState(ctx, task); got != "unknown" {
		t.Fatalf("非链目标应 unknown: %s", got)
	}
	task.TargetKind = model.RSITargetChain
	task.TargetRef = "workflow/custom/missing"
	if got := s.VersionState(ctx, task); got != "unknown" {
		t.Fatalf("目标缺失应 unknown: %s", got)
	}
}
