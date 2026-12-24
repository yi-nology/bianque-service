// 需求自动派发触发（LoopForge「LOOP 触发」对齐）单测：配置校验/作用域权限/列表可见性、
// 候选筛选（状态/已跑过/模板兜底/上限）、团队作用域、手动扫描与到点 CAS 认领、
// 部分失败/全失败状态与持久化。
package requirement

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/oekit/gormx/tenant"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
)

// triggerChainSeam 装配计数式派发缝：每次调用生成独立 session 并回链（记录 [slug, input]）。
func triggerChainSeam(t *testing.T, svc *RequirementSvc, db *gorm.DB, calls *[][2]string, visibleErrSlug, failInput string) {
	t.Helper()
	n := 0
	svc.SetChainDispatch(
		func(ctx context.Context, slug, input, host, by string) (string, error) {
			*calls = append(*calls, [2]string{slug, input})
			if failInput != "" && input == failInput {
				return "", fmt.Errorf("派发失败（测试注入）: %s", input)
			}
			n++
			sid := fmt.Sprintf("sess-t-%d", n)
			sess := &model.Session{SessionID: sid, CaseID: "c-" + sid, Status: "created", Creator: by}
			if err := db.WithContext(ctx).Create(sess).Error; err != nil {
				return "", err
			}
			return sid, nil
		},
		func(ctx context.Context, slug string, v identity.Viewer) error {
			if visibleErrSlug != "" && slug == visibleErrSlug {
				return fmt.Errorf("工作流模板不存在或不可见: %s", slug)
			}
			return nil
		},
	)
}

func seedReq(t *testing.T, db *gorm.DB, title, status, team, chain, creator string, updated time.Time) *model.Requirement {
	t.Helper()
	row := &model.Requirement{
		Title: title, Priority: model.ReqPriorityMedium, Status: status,
		SourceType: model.ReqSourceManual, TeamID: team, ChainSlug: chain,
		Creator: creator, CreatedAt: updated, UpdatedAt: updated,
	}
	if err := db.Create(row).Error; err != nil {
		t.Fatalf("seed requirement: %v", err)
	}
	return row
}

func triggerReqRow(t *testing.T, db *gorm.DB, id uint) *model.Requirement {
	t.Helper()
	row, err := repo.GetRequirement(tenant.WithoutScope(context.Background()), db, uint64(id))
	if err != nil {
		t.Fatalf("get requirement #%d: %v", id, err)
	}
	return row
}

func TestTriggerUpsertValidationAndScope(t *testing.T) {
	svc, db, ctx := svcFixture(t)
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.Local)
	svc.now = func() time.Time { return now }
	admin := viewer("boss", true)
	alice := viewer("alice", false)
	bob := viewer("bob", false)
	if err := db.Create(&model.Team{Slug: "team-a", Name: "A", CreatedBy: "alice"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.TeamMember{TeamSlug: "team-a", Username: "alice", Role: "owner"}).Error; err != nil {
		t.Fatal(err)
	}
	var calls [][2]string
	triggerChainSeam(t, svc, db, &calls, "wf/denied", "")

	// 全局：仅 admin；状态归一（去重/固定序）、max_dispatch 缺省 10、next_run_at 计算。
	row, err := svc.UpsertTrigger(ctx, RequirementTriggerInput{
		CronExpr: "0 9 * * *", Statuses: []string{"in_progress", "open", "open"}, Enabled: true,
	}, admin)
	if err != nil {
		t.Fatalf("admin upsert global: %v", err)
	}
	if row.TeamID != "" || row.Statuses != "open,in_progress" || row.MaxDispatch != triggerDefaultMaxDispatch {
		t.Fatalf("归一不符: %+v", row)
	}
	if row.NextRunAt == nil || !row.NextRunAt.Equal(time.Date(2026, 12, 19, 9, 0, 0, 0, time.Local)) {
		t.Fatalf("next_run_at 应为次日 09:00: %v", row.NextRunAt)
	}
	if row.UpdatedBy != "boss" {
		t.Fatalf("updated_by 应为保存人: %q", row.UpdatedBy)
	}

	if _, err := svc.UpsertTrigger(ctx, RequirementTriggerInput{TeamID: "", CronExpr: "0 9 * * *"}, alice); err == nil {
		t.Fatal("非 admin 不得管理全局配置")
	}
	if _, err := svc.UpsertTrigger(ctx, RequirementTriggerInput{TeamID: "team-a", CronExpr: "bad cron"}, admin); err == nil {
		t.Fatal("非法 cron 应拒绝")
	}
	if _, err := svc.UpsertTrigger(ctx, RequirementTriggerInput{TeamID: "team-a", CronExpr: "0 0 0 0 0 *"}, admin); err == nil {
		t.Fatal("6 字段 cron 应拒绝")
	}
	if _, err := svc.UpsertTrigger(ctx, RequirementTriggerInput{TeamID: "team-a", CronExpr: "* * * * *", Statuses: []string{"done"}}, admin); err == nil {
		t.Fatal("非法状态应拒绝")
	}
	if _, err := svc.UpsertTrigger(ctx, RequirementTriggerInput{TeamID: "team-a", CronExpr: "* * * * *", MaxDispatch: 11}, admin); err == nil {
		t.Fatal("max_dispatch 超界应拒绝")
	}
	if _, err := svc.UpsertTrigger(ctx, RequirementTriggerInput{TeamID: "team-a", CronExpr: "* * * * *", ChainSlug: "wf/denied"}, alice); err == nil {
		t.Fatal("不可见模板应拒绝")
	}
	if _, err := svc.UpsertTrigger(ctx, RequirementTriggerInput{TeamID: "no-such", CronExpr: "* * * * *"}, admin); err == nil {
		t.Fatal("不存在的团队应拒绝")
	}
	if _, err := svc.UpsertTrigger(ctx, RequirementTriggerInput{TeamID: "team-a", CronExpr: "* * * * *"}, bob); err == nil {
		t.Fatal("非本队成员不得管理团队配置")
	}

	// 成员可管理本队配置；再次 upsert 复用同一行（团队唯一）并更新字段。
	teamRow, err := svc.UpsertTrigger(ctx, RequirementTriggerInput{
		TeamID: "team-a", Enabled: true, CronExpr: "*/5 * * * *", Statuses: []string{"open"},
		ChainSlug: "wf/a", MaxDispatch: 3,
	}, alice)
	if err != nil {
		t.Fatalf("成员 upsert 本队配置: %v", err)
	}
	if teamRow.ID == 0 || teamRow.TeamID != "team-a" || teamRow.MaxDispatch != 3 || teamRow.UpdatedBy != "alice" {
		t.Fatalf("团队配置不符: %+v", teamRow)
	}
	updated, err := svc.UpsertTrigger(ctx, RequirementTriggerInput{
		TeamID: "team-a", Enabled: false, CronExpr: "*/10 * * * *", Statuses: []string{"in_progress"}, MaxDispatch: 5,
	}, alice)
	if err != nil {
		t.Fatalf("成员更新本队配置: %v", err)
	}
	if updated.ID != teamRow.ID || updated.Enabled || updated.CronExpr != "*/10 * * * *" || updated.MaxDispatch != 5 {
		t.Fatalf("更新应复用同一行: %+v", updated)
	}
	var count int64
	if err := db.Model(&model.RequirementTrigger{}).Count(&count).Error; err != nil || count != 2 {
		t.Fatalf("团队配置应唯一（共 2 行）: count=%d err=%v", count, err)
	}

	// 列表可见性：admin 全见；alice 见全局+本队；bob 仅见全局。
	all, err := svc.ListTriggers(ctx, admin)
	if err != nil || len(all) != 2 {
		t.Fatalf("admin 应见 2 条: %d %v", len(all), err)
	}
	mine, err := svc.ListTriggers(ctx, alice)
	if err != nil || len(mine) != 2 {
		t.Fatalf("alice 应见全局+本队 2 条: %d %v", len(mine), err)
	}
	other, err := svc.ListTriggers(ctx, bob)
	if err != nil || len(other) != 1 || other[0].TeamID != "" {
		t.Fatalf("bob 应仅见全局 1 条: %+v %v", other, err)
	}

	// 删除：bob 不可删全局/团队；alice 可删本队；admin 可删全局。
	if err := svc.DeleteTrigger(ctx, row.ID, alice); err == nil {
		t.Fatal("非 admin 不得删全局配置")
	}
	if err := svc.DeleteTrigger(ctx, teamRow.ID, bob); err == nil {
		t.Fatal("非本队成员不得删团队配置")
	}
	if err := svc.DeleteTrigger(ctx, teamRow.ID, alice); err != nil {
		t.Fatalf("本队成员删除团队配置: %v", err)
	}
	if err := svc.DeleteTrigger(ctx, row.ID, admin); err != nil {
		t.Fatalf("admin 删除全局配置: %v", err)
	}
	if err := svc.DeleteTrigger(ctx, 999999, admin); err == nil {
		t.Fatal("删除不存在配置应 404")
	}
}

func TestTriggerRunDispatchesEligibleOnceAndCaps(t *testing.T) {
	svc, db, ctx := svcFixture(t)
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.Local)
	svc.now = func() time.Time { return now }
	admin := viewer("boss", true)
	var calls [][2]string
	triggerChainSeam(t, svc, db, &calls, "", "")

	// 候选：r1 绑定 wf/a；r2 未绑定（走默认 wf/default）；r3 已有关联会话（跑过）；
	// r4 非选中状态（cancelled）；r5 未绑定且更新更晚（受 maxDispatch=2 限额）。
	r1 := seedReq(t, db, "r1 绑定模板", model.ReqStatusOpen, "", "wf/a", "alice", now.Add(-4*time.Hour))
	r2 := seedReq(t, db, "r2 默认模板", model.ReqStatusOpen, "", "", "alice", now.Add(-3*time.Hour))
	r3 := seedReq(t, db, "r3 已跑过", model.ReqStatusOpen, "", "wf/a", "alice", now.Add(-2*time.Hour))
	seedReq(t, db, "r4 已取消", model.ReqStatusCancelled, "", "wf/a", "alice", now.Add(-1*time.Hour))
	r5 := seedReq(t, db, "r5 限额之外", model.ReqStatusOpen, "", "", "alice", now.Add(-30*time.Minute))
	linkedSess := &model.Session{SessionID: "sess-existing", CaseID: "c-exist", Status: "succeeded", Creator: "alice", RequirementID: fmt.Sprintf("%d", r3.ID)}
	if err := db.Create(linkedSess).Error; err != nil {
		t.Fatal(err)
	}

	trig, err := svc.UpsertTrigger(ctx, RequirementTriggerInput{
		Enabled: true, CronExpr: "*/5 * * * *", Statuses: []string{"open"},
		ChainSlug: "wf/default", MaxDispatch: 2,
	}, admin)
	if err != nil {
		t.Fatalf("upsert: %v", err)
	}
	nextBefore := trig.NextRunAt
	res, err := svc.RunTriggerNow(ctx, trig.ID, admin)
	if err != nil {
		t.Fatalf("run now: %v", err)
	}
	if res.Scanned != 4 || res.Dispatched != 2 || res.Skipped != 2 || res.Status != "success" || res.Error != "" {
		t.Fatalf("首轮扫描结果不符（scanned 应为 r1/r2/r3/r5=4，派发 r1/r2=2）: %+v", res)
	}
	if len(res.Items) != 2 || res.Items[0].RequirementID != uint64(r1.ID) || res.Items[0].ChainSlug != "wf/a" ||
		res.Items[1].RequirementID != uint64(r2.ID) || res.Items[1].ChainSlug != "wf/default" {
		t.Fatalf("派发顺序/生效模板不符（最久未更新优先+需求绑定优先+默认模板兜底）: %+v", res.Items)
	}
	if len(calls) != 2 || calls[0] != [2]string{"wf/a", "r1 绑定模板"} || calls[1] != [2]string{"wf/default", "r2 默认模板"} {
		t.Fatalf("派发调用不符: %+v", calls)
	}
	// 需求推进：open → in_progress 且回链会话；r5 仍未绑定未派发；已跑过的 r3 未被重复派发。
	for _, want := range []struct {
		id   uint
		sess string
	}{{r1.ID, "sess-t-1"}, {r2.ID, "sess-t-2"}} {
		row := triggerReqRow(t, db, want.id)
		if row.Status != model.ReqStatusInProgress {
			t.Fatalf("需求 #%d 应推进 in_progress: %s", want.id, row.Status)
		}
		ids, _ := repo.LinkedSessionIDs(tenant.WithoutScope(context.Background()), db, fmt.Sprintf("%d", want.id))
		if len(ids) != 1 || ids[0] != want.sess {
			t.Fatalf("需求 #%d 关联会话不符: %v", want.id, ids)
		}
	}
	r5After := triggerReqRow(t, db, r5.ID)
	if r5After.ChainSlug != "" || r5After.Status != model.ReqStatusOpen {
		t.Fatalf("限额之外需求不应被派发: %+v", r5After)
	}
	r3After := triggerReqRow(t, db, r3.ID)
	if r3After.Status != model.ReqStatusOpen {
		t.Fatalf("已跑过需求不应被派发: %+v", r3After)
	}
	// 持久化：last_* 写回，next_run_at 手动扫描不动。
	fresh, _ := repo.GetRequirementTrigger(ctx, db, trig.ID)
	if fresh.LastStatus != "success" || fresh.LastScanned != 4 || fresh.LastDispatched != 2 || fresh.LastRunAt == nil {
		t.Fatalf("last_* 持久化不符: %+v", fresh)
	}
	if fresh.NextRunAt == nil || !fresh.NextRunAt.Equal(*nextBefore) {
		t.Fatalf("手动扫描不应移动 next_run_at: before=%v after=%v", nextBefore, fresh.NextRunAt)
	}
	// 再扫一轮：已派发的变 in_progress 不再命中，r3 已跑过仍跳过，r5 上轮被限额挤下、
	// 本轮应被派发（证明已派发不重复 + 限额外需求后续能补上）。
	res2, err := svc.RunTriggerNow(ctx, trig.ID, admin)
	if err != nil {
		t.Fatal(err)
	}
	if res2.Dispatched != 1 || len(res2.Items) != 1 || res2.Items[0].RequirementID != uint64(r5.ID) || len(calls) != 3 {
		t.Fatalf("二轮应只派发上轮限额外的 r5: %+v calls=%d", res2, len(calls))
	}
	if calls[2] != [2]string{"wf/default", "r5 限额之外"} {
		t.Fatalf("二轮派发应为 r5 走默认模板: %+v", calls)
	}
}

func TestTriggerDefaultChainUsedWhenRequirementUnbound(t *testing.T) {
	svc, db, ctx := svcFixture(t)
	svc.now = func() time.Time { return time.Date(2026, 12, 18, 10, 0, 0, 0, time.Local) }
	admin := viewer("boss", true)
	var calls [][2]string
	triggerChainSeam(t, svc, db, &calls, "", "")
	r := seedReq(t, db, "未绑定需求", model.ReqStatusOpen, "", "", "alice", time.Now())
	trig, err := svc.UpsertTrigger(ctx, RequirementTriggerInput{
		Enabled: true, CronExpr: "*/5 * * * *", Statuses: []string{"open"}, ChainSlug: "wf/fallback",
	}, admin)
	if err != nil {
		t.Fatal(err)
	}
	res, err := svc.RunTriggerNow(ctx, trig.ID, admin)
	if err != nil {
		t.Fatal(err)
	}
	if res.Dispatched != 1 || calls[0] != [2]string{"wf/fallback", "未绑定需求"} {
		t.Fatalf("无绑定需求应使用默认模板: %+v calls=%+v", res, calls)
	}
	fresh := triggerReqRow(t, db, r.ID)
	if fresh.ChainSlug != "wf/fallback" || fresh.Status != model.ReqStatusInProgress {
		t.Fatalf("派发后应回写绑定并推进: %+v", fresh)
	}
}

func TestTriggerTeamScope(t *testing.T) {
	svc, db, ctx := svcFixture(t)
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.Local)
	svc.now = func() time.Time { return now }
	admin := viewer("boss", true)
	alice := viewer("alice", false)
	var calls [][2]string
	triggerChainSeam(t, svc, db, &calls, "", "")
	if err := db.Create(&model.Team{Slug: "team-a", Name: "A", CreatedBy: "alice"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.TeamMember{TeamSlug: "team-a", Username: "alice", Role: "owner"}).Error; err != nil {
		t.Fatal(err)
	}
	ra := seedReq(t, db, "team-a 需求", model.ReqStatusOpen, "team-a", "wf/a", "alice", now.Add(-2*time.Hour))
	rb := seedReq(t, db, "team-b 需求", model.ReqStatusOpen, "team-b", "wf/a", "alice", now.Add(-3*time.Hour))
	rg := seedReq(t, db, "全局需求", model.ReqStatusOpen, "", "wf/a", "alice", now.Add(-4*time.Hour))

	trig, err := svc.UpsertTrigger(ctx, RequirementTriggerInput{
		TeamID: "team-a", Enabled: true, CronExpr: "*/5 * * * *", Statuses: []string{"open"},
	}, alice)
	if err != nil {
		t.Fatalf("成员 upsert 本队配置: %v", err)
	}
	res, err := svc.RunTriggerNow(ctx, trig.ID, alice)
	if err != nil {
		t.Fatalf("成员手动扫描: %v", err)
	}
	if res.Scanned != 1 || res.Dispatched != 1 || len(calls) != 1 || calls[0][1] != "team-a 需求" {
		t.Fatalf("团队配置应只扫描本队需求: %+v calls=%+v", res, calls)
	}
	for _, want := range []struct {
		id     uint
		status string
	}{{ra.ID, model.ReqStatusInProgress}, {rb.ID, model.ReqStatusOpen}, {rg.ID, model.ReqStatusOpen}} {
		row := triggerReqRow(t, db, want.id)
		if row.Status != want.status {
			t.Fatalf("需求 #%d 状态应 %s，实际 %s", want.id, want.status, row.Status)
		}
	}
	_ = admin
}

func TestRunTriggersDueClaimsAndAdvancesAnchor(t *testing.T) {
	svc, db, ctx := svcFixture(t)
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.Local)
	svc.now = func() time.Time { return now }
	admin := viewer("boss", true)
	var calls [][2]string
	triggerChainSeam(t, svc, db, &calls, "", "")
	seedReq(t, db, "到期候选需求", model.ReqStatusOpen, "", "wf/a", "alice", now.Add(-time.Hour))

	trig, err := svc.UpsertTrigger(ctx, RequirementTriggerInput{
		Enabled: true, CronExpr: "*/5 * * * *", Statuses: []string{"open"}, MaxDispatch: 1,
	}, admin)
	if err != nil {
		t.Fatal(err)
	}
	if trig.NextRunAt == nil || !trig.NextRunAt.After(now) {
		t.Fatalf("next_run_at 应在未来: %v", trig.NextRunAt)
	}
	// 未到期：不扫描、不派发。
	if err := svc.RunTriggersDue(ctx); err != nil {
		t.Fatalf("RunTriggersDue（未到期）: %v", err)
	}
	if len(calls) != 0 {
		t.Fatalf("未到期不应派发: %+v", calls)
	}
	// 到点：认领 + 派发 + 锚点推进；第二实例（同库）再跑不重复。
	now = trig.NextRunAt.Add(time.Minute)
	if err := svc.RunTriggersDue(ctx); err != nil {
		t.Fatalf("RunTriggersDue（到点）: %v", err)
	}
	if len(calls) != 1 {
		t.Fatalf("到点应派发一次: %+v", calls)
	}
	fresh, _ := repo.GetRequirementTrigger(ctx, db, trig.ID)
	if fresh.LastStatus != "success" || fresh.LastDispatched != 1 || fresh.LastRunAt == nil {
		t.Fatalf("到点结果未持久化: %+v", fresh)
	}
	if fresh.NextRunAt == nil || !fresh.NextRunAt.After(now) {
		t.Fatalf("到点后锚点应推进到未来: %v", fresh.NextRunAt)
	}
	if err := svc.RunTriggersDue(ctx); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 {
		t.Fatalf("同拍二次扫描不应重复派发: %+v", calls)
	}

	// 停用配置不参与到点扫描；手动扫描仍可显式执行。
	seedReq(t, db, "停用后新需求", model.ReqStatusOpen, "", "wf/a", "alice", now.Add(-time.Minute))
	if _, err := svc.UpsertTrigger(ctx, RequirementTriggerInput{TeamID: "", Enabled: false, CronExpr: "*/5 * * * *"}, admin); err != nil {
		t.Fatal(err)
	}
	now = now.Add(20 * time.Minute)
	if err := svc.RunTriggersDue(ctx); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 {
		t.Fatalf("停用配置不应到点派发: %+v", calls)
	}
}

func TestTriggerDispatchFailureStatus(t *testing.T) {
	t.Run("全部失败 → failed", func(t *testing.T) {
		svc, db, ctx := svcFixture(t)
		now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.Local)
		svc.now = func() time.Time { return now }
		admin := viewer("boss", true)
		var calls [][2]string
		triggerChainSeam(t, svc, db, &calls, "", "bad req")
		seedReq(t, db, "bad req", model.ReqStatusOpen, "", "wf/a", "alice", now.Add(-time.Hour))
		trig, err := svc.UpsertTrigger(ctx, RequirementTriggerInput{
			Enabled: true, CronExpr: "*/5 * * * *", Statuses: []string{"open"},
		}, admin)
		if err != nil {
			t.Fatal(err)
		}
		res, err := svc.RunTriggerNow(ctx, trig.ID, admin)
		if err != nil {
			t.Fatal(err)
		}
		if res.Status != "failed" || res.Dispatched != 0 || !strings.Contains(res.Error, "测试注入") {
			t.Fatalf("全失败应为 failed 并带原因: %+v", res)
		}
		fresh, _ := repo.GetRequirementTrigger(ctx, db, trig.ID)
		if fresh.LastStatus != "failed" || !strings.Contains(fresh.LastError, "测试注入") {
			t.Fatalf("失败态未持久化: %+v", fresh)
		}
	})

	t.Run("部分失败 → partial", func(t *testing.T) {
		svc, db, ctx := svcFixture(t)
		now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.Local)
		svc.now = func() time.Time { return now }
		admin := viewer("boss", true)
		var calls [][2]string
		triggerChainSeam(t, svc, db, &calls, "", "bad req")
		seedReq(t, db, "bad req", model.ReqStatusOpen, "", "wf/a", "alice", now.Add(-2*time.Hour))
		seedReq(t, db, "good req", model.ReqStatusOpen, "", "wf/a", "alice", now.Add(-time.Hour))
		trig, err := svc.UpsertTrigger(ctx, RequirementTriggerInput{
			Enabled: true, CronExpr: "*/5 * * * *", Statuses: []string{"open"},
		}, admin)
		if err != nil {
			t.Fatal(err)
		}
		res, err := svc.RunTriggerNow(ctx, trig.ID, admin)
		if err != nil {
			t.Fatal(err)
		}
		if res.Status != "partial" || res.Dispatched != 1 || !strings.Contains(res.Error, "bad req") {
			t.Fatalf("部分失败应为 partial 且保留成功条: %+v", res)
		}
	})
}

func TestRunTriggersDueMalformedCronDisablesRow(t *testing.T) {
	svc, db, ctx := svcFixture(t)
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.Local)
	svc.now = func() time.Time { return now }
	past := now.Add(-time.Minute)
	if err := db.Create(&model.RequirementTrigger{
		TeamID: "", Enabled: true, CronExpr: "not a cron", Statuses: "open", MaxDispatch: 1, NextRunAt: &past,
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := svc.RunTriggersDue(ctx); err == nil {
		t.Fatal("坏 cron 应返回错误")
	}
	rows, _ := repo.ListRequirementTriggers(ctx, db)
	if len(rows) != 1 || rows[0].Enabled || rows[0].LastStatus != "failed" || rows[0].LastError == "" {
		t.Fatalf("坏 cron 配置应停用并留痕: %+v", rows)
	}
}

// TestTriggerCreateDisabledStaysDisabled 显式 enabled=false 建库必须落 false：
// GORM 对带 default:true 的 bool 零值字段会省略 INSERT，被 DB 缺省覆盖为 true
// （43 实弹抓到：新建停用配置回读 enabled=true）。模型去掉 default 标签后零值照常插入。
func TestTriggerCreateDisabledStaysDisabled(t *testing.T) {
	svc, db, ctx := svcFixture(t)
	svc.now = func() time.Time { return time.Date(2026, 12, 18, 10, 0, 0, 0, time.Local) }
	admin := viewer("boss", true)
	if err := db.Create(&model.Team{Slug: "team-off", Name: "Off", CreatedBy: "boss"}).Error; err != nil {
		t.Fatal(err)
	}
	row, err := svc.UpsertTrigger(ctx, RequirementTriggerInput{
		TeamID: "team-off", Enabled: false, CronExpr: "*/5 * * * *",
	}, admin)
	if err != nil {
		t.Fatal(err)
	}
	if row.Enabled {
		t.Fatalf("显式 enabled=false 建库应保持 false（GORM default 零值省略回归）: %+v", row)
	}
	fresh, err := repo.GetRequirementTrigger(ctx, db, row.ID)
	if err != nil || fresh == nil || fresh.Enabled {
		t.Fatalf("落库后仍应为 false: %+v err=%v", fresh, err)
	}
	// 显式 enabled=true 的创建路径同样生效（非零值显式插入）。
	onRow, err := svc.UpsertTrigger(ctx, RequirementTriggerInput{
		TeamID: "", Enabled: true, CronExpr: "0 9 * * *",
	}, admin)
	if err != nil || !onRow.Enabled {
		t.Fatalf("enabled=true 应落 true: %+v err=%v", onRow, err)
	}
}
