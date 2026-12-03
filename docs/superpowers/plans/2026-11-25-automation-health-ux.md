# 批681 定时任务健康与操作效率 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让定时任务健康成为一等公民——连败告警/可选熔断/健康摘要/补跑显形，列表支持搜索排序批量与运行历史抽屉，编辑页拆分并纳入失败处理配置。

**Architecture:** 服务端以 `SweepHealth`（1 分钟、leader 门）从 run 台账计算连败，写健康游标并按档位通知；熔断复用既有 `FailAutomationIfActive` CAS 原语。读面在 list API 追加健康字段与最近 5 次摘要（一条窗口查询）。前端列表纯函数化过滤/排序/批量，编辑页按职责拆三个子文件。

**Tech Stack:** Go 1.2x + GORM（sqlite/PG 双方言）、thriftgo（IDL→Go/TS 生成）、React 19 + antd 6 + vitest。

**Spec:** `docs/superpowers/specs/2026-11-25-automation-health-ux-design.md`

## Global Constraints

- 一切 `go build/test` 带 `CGO_ENABLED=0`（macOS 新 SDK 与 CLT linker 不兼容）。
- 批次号=**六百八十**，已领用（BATCHES.md）；提交信息主题以「批681」起头。
- IDL 变更必须 `make idl-gen && make ts-gen` 成对跑；`src/types/api/` 生成件禁手编。
- 依赖方向红线：model 零内部导入；repo 不上溯 service/engine。新代码不得新增跨层依赖，不改 `architecture-policy.yaml`。
- 写面纪律（腐化病防线）：写后必用独立读路径核盘（git diff / 重新 Read）；单调用块；照抄已验证源。
- 不新增 eventbus 事件词表；自动停用审计复用 `EventAutomationUpdated`。
- 通知缺省只告警；自动暂停=规则级开关、缺省关；`needs_review` 不计入硬失败。
- 前端门禁：`pnpm exec tsc --noEmit`、`pnpm test`（触面单跑 + 全量复核）、`pnpm build`。

---

### Task 1: 表结构四列 + repo 健康游标与运行摘要查询

**Files:**
- Modify: `internal/model/automation.go`
- Modify: `internal/repo/repo_automation.go`
- Test: `internal/repo/repo_automation_health_test.go`（新建）

**Interfaces:**
- Produces:
  - `model.Automation.FailureThreshold int` / `AutoPauseOnFailure bool` / `ConsecutiveFailures int` / `HealthNotifiedStreak int` / `AutoPauseSet bool`（`gorm:"-"`）
  - `repo.UpdateAutomationHealth(ctx context.Context, db *gorm.DB, id string, streak, notified int) error`
  - `repo.ListAutomationRunDigests(ctx context.Context, db *gorm.DB, ids []string, limit int) (map[string][]model.AutomationRun, error)`

- [ ] **Step 1: 写失败测试**

```go
// internal/repo/repo_automation_health_test.go
package repo

import (
	"context"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func TestUpdateAutomationHealth(t *testing.T) {
	db, ctx := repoFixture(t)
	a := seedAutomation(t, db, "auto-h1", true, "active", nil)
	if err := UpdateAutomationHealth(ctx, db, a.ID, 3, 3); err != nil {
		t.Fatalf("update health: %v", err)
	}
	var got model.Automation
	if err := db.First(&got, "id = ?", a.ID).Error; err != nil {
		t.Fatal(err)
	}
	if got.ConsecutiveFailures != 3 || got.HealthNotifiedStreak != 3 {
		t.Fatalf("health cursors = (%d,%d), want (3,3)", got.ConsecutiveFailures, got.HealthNotifiedStreak)
	}
}

func TestListAutomationRunDigests(t *testing.T) {
	db, ctx := repoFixture(t)
	a1 := seedAutomation(t, db, "auto-d1", true, "active", nil)
	a2 := seedAutomation(t, db, "auto-d2", true, "active", nil)
	now := time.Now().Unix()
	// a1: 7 条，只取最近 5，且 id DESC；a2: 1 条（负 fire_ts=手动拍占位）。
	for i := 0; i < 7; i++ {
		_, _ = CreateAutomationRun(ctx, db, &model.AutomationRun{
			AutomationID: a1.ID, FireTS: now - int64(100-i), Status: model.AutomationRunCreated,
		})
	}
	_, _ = CreateAutomationRun(ctx, db, &model.AutomationRun{
		AutomationID: a2.ID, FireTS: -now, Status: model.AutomationRunCreated,
	})
	got, err := ListAutomationRunDigests(ctx, db, []string{a1.ID, a2.ID}, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(got[a1.ID]) != 5 {
		t.Fatalf("a1 digests = %d, want 5", len(got[a1.ID]))
	}
	if got[a1.ID][0].FireTS <= got[a1.ID][1].FireTS {
		t.Fatalf("digests not newest-first: %+v", got[a1.ID])
	}
	if len(got[a2.ID]) != 1 {
		t.Fatalf("a2 digests = %d, want 1", len(got[a2.ID]))
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `CGO_ENABLED=0 go test ./internal/repo -run 'TestUpdateAutomationHealth|TestListAutomationRunDigests' -count=1`
Expected: FAIL（`UpdateAutomationHealth`/`ListAutomationRunDigests` 未定义或 health 列不存在）。

- [ ] **Step 3: 实现**

`internal/model/automation.go` 在 `LastError` 附近追加（注意 json 标签与注释风格）：

```go
	// 健康与失败处理（批681）：failure_threshold=连续失败阈值（0=缺省 3，有效 1..20）；
	// auto_pause_on_failure=跨阈自动置 failed（缺省关——缺省只告警，不静默停巡检）。
	FailureThreshold  int  `json:"failure_threshold"`
	AutoPauseOnFailure bool `json:"auto_pause_on_failure"`
	// AutoPauseSet 仅 Update 部分提交语义：true=请求携带了开关值（区分「不改」与显式 false）。
	AutoPauseSet bool `gorm:"-" json:"-"`
	// ConsecutiveFailures / HealthNotifiedStreak：健康扫描维护（批681）。前者=当前连败数
	// （列表直读）；后者=通知节流游标（T/2T/3T… 档位），内部字段不上 view（json:"-"）。
	ConsecutiveFailures  int `json:"consecutive_failures"`
	HealthNotifiedStreak int `json:"-"`
```

`internal/repo/repo_automation.go` 追加：

```go
// UpdateAutomationHealth 写健康游标（批681，扫描单源；恢复=传 0/0 清零）。
func UpdateAutomationHealth(ctx context.Context, db *gorm.DB, id string, streak, notified int) error {
	return db.WithContext(ctx).Model(&model.Automation{}).Where("id = ?", id).
		Updates(map[string]any{
			"consecutive_failures":  streak,
			"health_notified_streak": notified, // 需在 model 落 DB 列见下
		}).Error
}

// ListAutomationRunDigests 每条规则最近 limit 条运行摘要（批681 列表健康条）：
// 一条窗口查询取全，避免 N+1；sqlite(>=3.25)/PG 双兼容。id DESC=真实发生顺序
// （手动拍 fire_ts 为负占位，不能按 fire_ts 排）。
func ListAutomationRunDigests(ctx context.Context, db *gorm.DB, ids []string, limit int) (map[string][]model.AutomationRun, error) {
	out := make(map[string][]model.AutomationRun, len(ids))
	if len(ids) == 0 || limit <= 0 {
		return out, nil
	}
	var rows []model.AutomationRun
	err := db.WithContext(ctx).Raw(`
		SELECT * FROM (
			SELECT r.*, ROW_NUMBER() OVER (PARTITION BY automation_id ORDER BY id DESC) AS rn
			FROM bq_automation_run r WHERE automation_id IN ?
		) t WHERE rn <= ? ORDER BY automation_id, id DESC`, ids, limit).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.AutomationID] = append(out[r.AutomationID], r)
	}
	return out, nil
}
```

注意：`HealthNotifiedStreak` 必须落 DB 列，去掉 `gorm:"-"`（仅 `AutoPauseSet` 是瞬态）。
`go test` 的 AutoMigrate 会自动加列；存量 sqlite 文件随启动迁移。

- [ ] **Step 4: 跑测试确认通过**

Run: `CGO_ENABLED=0 go test ./internal/repo -run 'TestUpdateAutomationHealth|TestListAutomationRunDigests' -count=1`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add internal/model/automation.go internal/repo/repo_automation.go internal/repo/repo_automation_health_test.go
git commit -m "feat(repo): 批681 定时任务健康列与运行摘要查询"
```

---

### Task 2: 连败口径纯函数 `failureStreak`

**Files:**
- Create: `internal/service/automation/automation_health.go`
- Test: `internal/service/automation/automation_health_test.go`

**Interfaces:**
- Produces:
  - `const defaultFailureThreshold = 3`、`const maxFailureThreshold = 20`
  - `func normalizeFailureThreshold(n int) (int, error)`
  - `func failureStreak(rows []model.AutomationRun) int`（对传入行全量计数；取数条数由调用方决定）
  - `func lastFailureReason(rows []model.AutomationRun) string`

- [ ] **Step 1: 写失败测试**

```go
// internal/service/automation/automation_health_test.go
package automation

import (
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func TestFailureStreak(t *testing.T) {
	run := func(status, outcome string) model.AutomationRun {
		return model.AutomationRun{Status: status, Outcome: outcome}
	}
	cases := []struct {
		name string
		rows []model.AutomationRun // id DESC：最新在前
	}{
		{"成功截断", []model.AutomationRun{
			run(model.AutomationRunCreated, model.AutomationRunOutcomeSucceeded),
			run(model.AutomationRunCreated, model.AutomationRunOutcomeFailed),
			run(model.AutomationRunCreated, model.AutomationRunOutcomeFailed),
		}},
		{"needs_review 截断", []model.AutomationRun{
			run(model.AutomationRunCreated, model.AutomationRunOutcomeNeedsReview),
			run(model.AutomationRunCreated, model.AutomationRunOutcomeFailed),
		}},
		{"重跳过不算失败", []model.AutomationRun{
			run(model.AutomationRunSkippedOverlap, ""),
			run(model.AutomationRunCreated, model.AutomationRunOutcomeFailed),
			run(model.AutomationRunCreated, model.AutomationRunOutcomeFailed),
		}},
		{"pending 截断", []model.AutomationRun{
			run(model.AutomationRunPending, ""),
			run(model.AutomationRunCreated, model.AutomationRunOutcomeFailed),
		}},
		{"enqueue 失败计入", []model.AutomationRun{
			run(model.AutomationRunFailedEnqueue, ""),
			run(model.AutomationRunCreated, model.AutomationRunOutcomeFailed),
			run(model.AutomationRunCreated, model.AutomationRunOutcomeFailed),
		}},
	}
	want := map[string]int{"成功截断": 0, "needs_review 截断": 0, "重跳过不算失败": 2, "pending 截断": 0, "enqueue 失败计入": 3}
	for _, c := range cases {
		if got := failureStreak(c.rows); got != want[c.name] {
			t.Errorf("%s: streak=%d want %d", c.name, got, want[c.name])
		}
	}
	if got := failureStreak([]model.AutomationRun{
		run(model.AutomationRunCreated, model.AutomationRunOutcomeFailed),
		run(model.AutomationRunCreated, model.AutomationRunOutcomeFailed),
	}); got != 2 {
		t.Errorf("不足阈值: streak=%d want 2", got)
	}
}

func TestNormalizeFailureThreshold(t *testing.T) {
	if got, err := normalizeFailureThreshold(0); err != nil || got != 3 {
		t.Fatalf("0 => (%d,%v), want (3,nil)", got, err)
	}
	if got, err := normalizeFailureThreshold(20); err != nil || got != 20 {
		t.Fatalf("20 => (%d,%v)", got, err)
	}
	if _, err := normalizeFailureThreshold(21); err == nil {
		t.Fatal("21 应 400")
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `CGO_ENABLED=0 go test ./internal/service/automation -run 'TestFailureStreak|TestNormalizeFailureThreshold' -count=1`
Expected: FAIL（函数未定义）。

- [ ] **Step 3: 实现**（`automation_health.go` 头注写清口径与档位，引用 spec §3.1）

```go
package automation

import (
	"context"
	"fmt"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/oagentkit/textx/textutil"
	ekiterrors "github.com/oekit/pkg/errors"
)

const (
	defaultFailureThreshold = 3
	maxFailureThreshold     = 20
)

// normalizeFailureThreshold 0=缺省 3；1..20 合法；越界 400（批681）。
func normalizeFailureThreshold(n int) (int, error) {
	if n == 0 {
		return defaultFailureThreshold, nil
	}
	if n < 1 || n > maxFailureThreshold {
		return 0, ekiterrors.NewBadRequestError(
			fmt.Sprintf("failure_threshold 须在 1..%d（0=缺省 %d）", maxFailureThreshold, defaultFailureThreshold))
	}
	return n, nil
}

// failureStreak 连败口径（spec §3.1）：rows 须 id DESC（最新在前）；对传入行全量计数
// （取数条数由调用方按档位决定）。skipped_overlap 跳过不计；failed_enqueue 与
// outcome=failed 计 1；succeeded/needs_review/未决一律截断（needs_review=需人复核
// ≠跑挂，通知文案单独提示）。
func failureStreak(rows []model.AutomationRun) int {
	streak := 0
	for i := range rows {
		r := &rows[i]
		switch {
		case r.Status == model.AutomationRunSkippedOverlap:
			continue
		case r.Status == model.AutomationRunFailedEnqueue:
			streak++
		case r.Outcome == model.AutomationRunOutcomeFailed:
			streak++
		default:
			return streak
		}
	}
	return streak
}

// lastFailureReason 最近一条失败的摘要（通知文案用）。
func lastFailureReason(rows []model.AutomationRun) string {
	for i := range rows {
		r := &rows[i]
		switch {
		case r.Status == model.AutomationRunFailedEnqueue:
			return textutil.TruncEllipsis(r.Error, 200)
		case r.Outcome == model.AutomationRunOutcomeFailed:
			return "会话终态 failed"
		case r.Outcome == model.AutomationRunOutcomeNeedsReview:
			return "会话需人工复核"
		}
	}
	return "未知"
}
```

`textutil` 导入路径照抄 `automation_runner.go`：`github.com/oagentkit/textx/textutil`；
`eventbus` 路径：`github.com/yi-nology/goagent-kernel/eventbus`。

- [ ] **Step 4: 跑测试确认通过**

Run: `CGO_ENABLED=0 go test ./internal/service/automation -run 'TestFailureStreak|TestNormalizeFailureThreshold' -count=1`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add internal/service/automation/automation_health.go internal/service/automation/automation_health_test.go
git commit -m "feat(automation): 批681 连败口径纯函数"
```

---

### Task 3: `SweepHealth`（通知节流 + 可选熔断）

**Files:**
- Modify: `internal/service/automation/automation_health.go`
- Modify: `internal/service/automation/automation_svc.go`（`healthHook` 字段 + `SetHealthHook`）
- Test: `internal/service/automation/automation_health_sweep_test.go`

**Interfaces:**
- Consumes: Task 1 repo 原语、Task 2 纯函数、`repo.FailAutomationIfActive`（既有）
- Produces:
  - `AutomationSvc.healthHook func(a *model.Automation, streak, threshold int, autoPaused bool, lastReason string) error`
  - `func (s *AutomationSvc) SetHealthHook(fn func(a *model.Automation, streak, threshold int, autoPaused bool, lastReason string) error)`
  - `func (s *AutomationSvc) SweepHealth(ctx context.Context)`

- [ ] **Step 1: 写失败测试**

```go
// internal/service/automation/automation_health_sweep_test.go
package automation

import (
	"context"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

type healthCall struct {
	id         string
	streak     int
	autoPaused bool
}

func TestSweepHealthNotifyThrottleAndReset(t *testing.T) {
	f := NewAutoFixture(t)
	a := f.create(t, autoSpec())
	var calls []healthCall
	f.svc.SetHealthHook(func(x *model.Automation, streak, _ int, autoPaused bool, _ string) error {
		calls = append(calls, healthCall{id: x.ID, streak: streak, autoPaused: autoPaused})
		return nil
	})
	// 三次失败 → 推一次。
	f.seedHealthRuns(t, a.ID, model.AutomationRunCreated, model.AutomationRunOutcomeFailed, 3)
	f.svc.SweepHealth(context.Background())
	if len(calls) != 1 || calls[0].streak != 3 {
		t.Fatalf("calls=%+v, want 1 次 streak=3", calls)
	}
	// 同连败数再扫：不重复推。
	f.svc.SweepHealth(context.Background())
	if len(calls) != 1 {
		t.Fatalf("重复扫描重复推送: %+v", calls)
	}
	// 第 6 次 → 再推一次。
	f.seedHealthRuns(t, a.ID, model.AutomationRunCreated, model.AutomationRunOutcomeFailed, 3)
	f.svc.SweepHealth(context.Background())
	if len(calls) != 2 || calls[1].streak != 6 {
		t.Fatalf("calls=%+v, want 第 2 次 streak=6", calls)
	}
	// 成功 → 清零且不推。
	f.seedHealthRuns(t, a.ID, model.AutomationRunCreated, model.AutomationRunOutcomeSucceeded, 1)
	f.svc.SweepHealth(context.Background())
	if len(calls) != 2 {
		t.Fatalf("恢复后仍推送: %+v", calls)
	}
	var got model.Automation
	if err := f.db.First(&got, "id = ?", a.ID).Error; err != nil {
		t.Fatal(err)
	}
	if got.ConsecutiveFailures != 0 || got.HealthNotifiedStreak != 0 {
		t.Fatalf("恢复未清零: (%d,%d)", got.ConsecutiveFailures, got.HealthNotifiedStreak)
	}
}

func TestSweepHealthAutoPause(t *testing.T) {
	f := NewAutoFixture(t)
	a := f.create(t, autoSpec())
	if err := f.db.Model(&model.Automation{}).Where("id = ?", a.ID).
		Update("auto_pause_on_failure", true).Error; err != nil {
		t.Fatal(err)
	}
	var paused []healthCall
	f.svc.SetHealthHook(func(_ *model.Automation, streak, _ int, autoPaused bool, _ string) error {
		paused = append(paused, healthCall{streak: streak, autoPaused: autoPaused})
		return nil
	})
	f.seedHealthRuns(t, a.ID, model.AutomationRunCreated, model.AutomationRunOutcomeFailed, 3)
	f.svc.SweepHealth(context.Background())
	if len(paused) != 1 || !paused[0].autoPaused {
		t.Fatalf("未通知已自动暂停: %+v", paused)
	}
	var got model.Automation
	if err := f.db.First(&got, "id = ?", a.ID).Error; err != nil {
		t.Fatal(err)
	}
	if got.Status != model.AutomationStatusFailed || got.Enabled || got.NextRunAt != nil || got.LastError == "" {
		t.Fatalf("熔断终态不对: %+v", got)
	}
	// 已 failed 不在 active 扫描面：再扫不重复推。
	f.svc.SweepHealth(context.Background())
	if len(paused) != 1 {
		t.Fatalf("熔断后重复推送: %+v", paused)
	}
}

// seedHealthRuns 追加 n 条已结论 run（fire_ts 随既有条数递推，避开 (id,fire_ts) 唯一约束）。
func (f *AutoFixture) seedHealthRuns(t *testing.T, id, status, outcome string, n int) {
	t.Helper()
	var cnt int64
	if err := f.db.Model(&model.AutomationRun{}).Where("automation_id = ?", id).Count(&cnt).Error; err != nil {
		t.Fatal(err)
	}
	base := time.Now().Unix() + cnt*10
	for i := 0; i < n; i++ {
		if _, err := repo.CreateAutomationRun(context.Background(), f.db, &model.AutomationRun{
			AutomationID: id, FireTS: base + int64(i), Status: status, Outcome: outcome,
		}); err != nil {
			t.Fatalf("seed run: %v", err)
		}
	}
}
```

夹具用本包既有 `NewAutoFixture(t)`（`automation_svc_test.go`：`f.create` / `f.db` / `f.svc`，
viewer 用 `adminViewerOf()`）；`seedHealthRuns` 已在上面测试块内定义。

- [ ] **Step 2: 跑测试确认失败**

Run: `CGO_ENABLED=0 go test ./internal/service/automation -run 'TestSweepHealth' -count=1`
Expected: FAIL（`SweepHealth`/`SetHealthHook` 未定义）。

- [ ] **Step 3: 实现**

`automation_svc.go` 结构体加字段（紧邻 `outcomeHook`）：

```go
	// healthHook 连续失败健康告警缝（批681；生产=notifier.AutomationHealth；nil=不推）。
	healthHook func(a *model.Automation, streak, threshold int, autoPaused bool, lastReason string) error
```

加 setter（紧邻 `SetOutcomeHook`）：

```go
// SetHealthHook 注入连败健康告警回调（批681；nil=不推）。
func (s *AutomationSvc) SetHealthHook(fn func(a *model.Automation, streak, threshold int, autoPaused bool, lastReason string) error) {
	s.healthHook = fn
}
```

`automation_health.go` 追加：

```go
// SweepHealth 连续失败健康扫描（spec §3.2；1 分钟 leader 门，background 装配）。
// 只扫 enabled && status=active；连败 ≥ 阈值按 T/2T/3T 档位通知（health_notified_streak
// 去重）；auto_pause_on_failure=true 时跨阈经 FailAutomationIfActive 熔断（CAS 多副本安全）。
func (s *AutomationSvc) SweepHealth(ctx context.Context) {
	list, err := repo.ListActiveAutomations(ctx, s.db)
	if err != nil {
		s.errorf("健康扫描取规则失败: %v", err)
		return
	}
	for i := range list {
		a := &list[i]
		threshold, terr := normalizeFailureThreshold(a.FailureThreshold)
		if terr != nil {
			threshold = defaultFailureThreshold // 存量脏值（写路径已校验）回落
		}
		// 取数按档位回溯（spec §3.1）：未通知过取 T；已通知过取 notified+T（上限 200）。
		fetch := threshold
		if a.HealthNotifiedStreak > 0 {
			fetch = a.HealthNotifiedStreak + threshold
		}
		if fetch > 200 {
			fetch = 200
		}
		digests, derr := repo.ListAutomationRunDigests(ctx, s.db, []string{a.ID}, fetch)
		if derr != nil {
			s.errorf("健康扫描取运行历史失败: id=%s err=%v", a.ID, derr)
			continue
		}
		rows := digests[a.ID]
		streak := failureStreak(rows)
		notified := a.HealthNotifiedStreak
		if streak < threshold {
			notified = 0
		}
		shouldNotify := streak >= threshold && (notified == 0 || streak >= notified+threshold)
		reason := lastFailureReason(rows)
		autoPaused := false
		if shouldNotify && a.AutoPauseOnFailure {
			paused, perr := repo.FailAutomationIfActive(ctx, s.db, a.ID,
				textutil.TruncEllipsis(fmt.Sprintf("连续 %d 次失败自动暂停；最近失败：%s", streak, reason), 500))
			if perr != nil {
				s.errorf("健康熔断失败（下轮重试）: id=%s err=%v", a.ID, perr)
				shouldNotify = false // 停不了就别声称已暂停；下轮重试
			} else {
				autoPaused = paused
				if paused {
					s.emitAudit(ctx, eventbus.EventAutomationUpdated, a, map[string]any{
						"operator": "system:health", "auto_paused": true, "streak": streak,
					})
				}
			}
		}
		if shouldNotify && s.healthHook != nil {
			if herr := s.healthHook(a, streak, threshold, autoPaused, reason); herr != nil {
				// 未送达不写游标，下轮按同档重推（effects 键同档幂等）。熔断已生效的
				// 话本规则已离 active 面，卡片丢失由 failed 状态+last_error 兜底可见。
				s.errorf("健康告警未送达: id=%s streak=%d err=%v", a.ID, streak, herr)
			} else {
				notified = streak
			}
		}
		if streak != a.ConsecutiveFailures || notified != a.HealthNotifiedStreak {
			if uerr := repo.UpdateAutomationHealth(ctx, s.db, a.ID, streak, notified); uerr != nil {
				s.warnf("健康游标写失败: id=%s err=%v", a.ID, uerr)
			}
		}
	}
}
```

- [ ] **Step 4: 跑测试确认通过**

Run: `CGO_ENABLED=0 go test ./internal/service/automation -run 'TestSweepHealth' -count=1`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add internal/service/automation/automation_health.go internal/service/automation/automation_health_sweep_test.go internal/service/automation/automation_svc.go
git commit -m "feat(automation): 批681 健康扫描与可选熔断"
```

---

### Task 4: `notifier.AutomationHealth`（可靠队列 + 幂等键）

**Files:**
- Modify: `internal/service/common/notifier.go`
- Modify: `internal/service/common/notifier_effects.go`
- Test: `internal/service/common/notifier_effects_test.go`（追加）

**Interfaces:**
- Consumes: Task 3 hook 签名
- Produces:
  - `func AutomationHealthKey(occurrence string) string`（`notifier_effects.go`，仿 `AutomationFailedKey`）
  - `func (n *Notifier) AutomationHealth(a *model.Automation, streak, threshold int, autoPaused bool, lastReason, consoleBase string) error`

- [ ] **Step 1: 写失败测试**（仿既有 `TestNotifierAutomationFailed*` 的队列断言写法；键=`automation_health:<id>:<streak>`）

```go
func TestNotifierAutomationHealth(t *testing.T) {
	db := effectFixture(t)
	srv, _, _ := captureServer(t, http.StatusOK)
	n := NewNotifier(srv.URL, "raw", "https://console.example")
	n.SkipOutboundGuard = true
	q := effects.New(effects.Options{DB: db, Lease: time.Minute})
	if err := q.Register(effects.KindPush, n.PushHandler()); err != nil {
		t.Fatal(err)
	}
	n.SetEffectQueue(q)

	if err := n.AutomationHealth(automationRow("auto-1"), 6, 3, true, "会话终态 failed", "http://x/console"); err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	rows := queueRows(t, db)
	if len(rows) != 1 {
		t.Fatalf("rows=%d want 1", len(rows))
	}
	if want := AutomationHealthKey("auto-1:6"); rows[0].Key != want {
		t.Fatalf("key=%q want %q", rows[0].Key, want)
	}
	if !strings.Contains(rows[0].Payload, "已自动暂停") {
		t.Fatalf("缺自动暂停文案: %s", rows[0].Payload)
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `CGO_ENABLED=0 go test ./internal/service/common -run TestNotifierAutomationHealth -count=1`
Expected: FAIL（方法未定义）。

- [ ] **Step 3: 实现**

`notifier_effects.go`（紧邻 `AutomationFailedKey`）：

```go
// AutomationHealthKey 连败健康卡幂等键（批681）：id+连败档位——同档重放一张卡，
// 不同档（3/6/9…）各自独立一条事实。
func AutomationHealthKey(occurrence string) string {
	return "automation_health:" + occurrence
}
```

`notifier.go`：

```go
// AutomationHealth 定时任务连续失败健康告警（批681）：默认只告警；autoPaused=true 时
// 文案追加「已自动暂停」。走 effects 可靠队列（同键幂等）。
func (n *Notifier) AutomationHealth(a *model.Automation, streak, threshold int, autoPaused bool, lastReason, consoleBase string) error {
	if n == nil || a == nil {
		return nil
	}
	link := ""
	if consoleBase != "" {
		link = fmt.Sprintf("\n> [查看运行历史](%s/console#/workflows?tab=schedules&edit=%s)", consoleBase, a.ID)
	}
	pausedLine := ""
	if autoPaused {
		pausedLine = "\n> **已自动暂停**：修复后到控制台「重启」（清失败留痕）"
	}
	md := fmt.Sprintf("**扁鹊定时任务连续失败**\n> %s（%s）\n> 连续 %d 次失败（阈值 %d）：%s%s%s",
		a.Title, a.ID, streak, threshold, lastReason, pausedLine, link)
	return n.dispatch(effects.KindPush, AutomationHealthKey(fmt.Sprintf("%s:%d", a.ID, streak)), md)
}
```

`Markdown/plain` 细节照抄相邻方法；`effects` 包导入路径照抄同文件既有 import。

- [ ] **Step 4: 跑测试确认通过**

Run: `CGO_ENABLED=0 go test ./internal/service/common -run TestNotifierAutomationHealth -count=1`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add internal/service/common/notifier.go internal/service/common/notifier_effects.go internal/service/common/notifier_effects_test.go
git commit -m "feat(notify): 批681 定时任务连败健康卡"
```

---

### Task 5: 装配（leader 门 + hook 注入）

**Files:**
- Modify: `background.go`（新增 `automation-health` 后台协程）
- Modify: `run_services.go`（`SetHealthHook` 指向 notifier）

**Interfaces:**
- Consumes: Task 3 `SweepHealth`/`SetHealthHook`；Task 4 `AutomationHealth`

- [ ] **Step 1: 写编译期断言测试（无独立行为单测——装配面用既有 background 门测试兜底）**

Run（改前基线）: `CGO_ENABLED=0 go test ./... -run 'TestBackground' -count=1` — 先记录绿。

- [ ] **Step 2: 实现**

`background.go` 在 `automation-sweep` 之后追加（scope 注释明确 leader）：

```go
	// scope:leader — 连续失败健康扫描是全局副作用（通知+可选停用），多副本各跑一份 =
	// 重复推卡；幂等键/CAS 只是二道防线（批681）。
	app.GoBackground("automation-health", func(ctx context.Context) {
		loopTicker(ctx, time.Minute, func(ctx context.Context) {
			if !cpGate.IsLeader(ctx) {
				return
			}
			d.autoSvc.SweepHealth(ctx)
		})
	})
```

`run_services.go` 在 `SetManualOutcomeHook` 之后追加：

```go
	// 连败健康告警（批681）：缺省只告警；auto_pause_on_failure 由规则级开关决定。
	autoSvc.SetHealthHook(func(a *model.Automation, streak, threshold int, autoPaused bool, lastReason string) error {
		return notify.AutomationHealth(a, streak, threshold, autoPaused, lastReason, cfg.Notify.BaseURL)
	})
```

- [ ] **Step 3: 跑门禁确认通过**

Run: `CGO_ENABLED=0 go build ./... && CGO_ENABLED=0 go test ./internal/service/common ./internal/service/automation ./internal/repo -count=1`
Expected: PASS

- [ ] **Step 4: 提交**

```bash
git add background.go run_services.go
git commit -m "feat(wire): 批681 健康扫描 leader 门与告警注入"
```

---

### Task 6: IDL 契约 + Create/Update 配置面 + 列表健康摘要

**Files:**
- Modify: `idl/automation.thrift`
- Modify（生成）: `biz/model/automation/automation.go`、`biz/router/**`（`make idl-gen` 产物）
- Modify: `internal/repo/repo_automation.go`（`UpdateAutomationSpec` 补两列）
- Modify: `internal/service/automation/automation_svc.go`（Create/Update 校验 + `RecentRuns`）
- Modify: `biz/handler/bianque/bianque_api.go`（三个 handler 的字段映射 + List 取摘要）
- Modify: `biz/handler/bianque/views.go`（view 映射）
- Modify（生成）: `../bianque-frontend/src/types/api/automation.ts`（`make ts-gen` 产物）
- Test: `internal/service/automation/automation_health_cfg_test.go`

**Interfaces:**
- Produces:
  - `AutomationSvc.RecentRuns(ctx context.Context, ids []string, limit int) (map[string][]model.AutomationRun, error)`
  - IDL 字段名：`failure_threshold` / `auto_pause_on_failure` / `consecutive_failures` / `recent_runs`

- [ ] **Step 1: 改 IDL（字段号续接，注释写明缺省语义）**

`AutomationSpecReq` 末尾追加：

```
    15: optional i64 failure_threshold (api.json="failure_threshold") // 连续失败阈值；缺省/0=3，有效 1..20
    16: optional bool auto_pause_on_failure (api.json="auto_pause_on_failure") // 跨阈自动暂停（缺省 false=仅告警）
```

`UpdateAutomationReq` 末尾追加：

```
    16: optional i64 failure_threshold (api.json="failure_threshold") // 覆盖阈值；nil/0=不改（恢复默认传 3）
    17: optional bool auto_pause_on_failure (api.json="auto_pause_on_failure") // 覆盖开关；nil=不改
```

`AutomationView` 末尾追加：

```
    26: i64 failure_threshold (api.json="failure_threshold")
    27: bool auto_pause_on_failure (api.json="auto_pause_on_failure")
    28: i64 consecutive_failures (api.json="consecutive_failures")
    29: list<AutomationRunView> recent_runs (api.json="recent_runs") // 最近至多 5 次（健康条）
```

- [ ] **Step 2: 生成并核对**

Run: `make idl-gen && make ts-gen`
Expected: `biz/model/automation/automation.go` 出现 `FailureThreshold *int64` / `AutoPauseOnFailure *bool`；
前端 `automation.ts` 出现对应 optional 字段。**随后 `git diff --stat` 核对生成面只增不改**。

- [ ] **Step 3: 写失败测试**

```go
// internal/service/automation/automation_health_cfg_test.go
package automation

import (
	"context"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func TestCreateFailureThresholdDefaultsAndBounds(t *testing.T) {
	f := NewAutoFixture(t)
	a := f.create(t, autoSpec())
	if a.FailureThreshold != 3 || a.AutoPauseOnFailure {
		t.Fatalf("缺省应为 (3,false): %+v", a)
	}
	spec := autoSpec()
	spec.FailureThreshold = 5
	got := f.create(t, spec)
	if got.FailureThreshold != 5 {
		t.Fatalf("显式阈值未生效: %d", got.FailureThreshold)
	}
	bad := autoSpec()
	bad.FailureThreshold = 21
	if _, err := f.svc.Create(context.Background(), bad, adminViewerOf()); err == nil {
		t.Fatal("21 应 400")
	}
}

func TestUpdateFailurePolicyPartialSemantics(t *testing.T) {
	f := NewAutoFixture(t)
	a := f.create(t, autoSpec())
	// 未携带开关/阈值：不改。
	if _, err := f.svc.Update(context.Background(), a.ID, &model.Automation{Title: "改名"}, adminViewerOf()); err != nil {
		t.Fatal(err)
	}
	got, _ := f.svc.List(context.Background(), adminViewerOf())
	if got[0].AutoPauseOnFailure || got[0].FailureThreshold != 3 {
		t.Fatalf("普通编辑不应改失败策略: %+v", got[0])
	}
	// 显式携带 false→true。
	if _, err := f.svc.Update(context.Background(), a.ID, &model.Automation{
		AutoPauseOnFailure: true, AutoPauseSet: true, FailureThreshold: 5,
	}, adminViewerOf()); err != nil {
		t.Fatal(err)
	}
	got, _ = f.svc.List(context.Background(), adminViewerOf())
	if !got[0].AutoPauseOnFailure || got[0].FailureThreshold != 5 {
		t.Fatalf("显式覆盖未生效: %+v", got[0])
	}
	// 显式关回 false。
	if _, err := f.svc.Update(context.Background(), a.ID, &model.Automation{
		AutoPauseOnFailure: false, AutoPauseSet: true,
	}, adminViewerOf()); err != nil {
		t.Fatal(err)
	}
	got, _ = f.svc.List(context.Background(), adminViewerOf())
	if got[0].AutoPauseOnFailure {
		t.Fatalf("显式关闭未生效: %+v", got[0])
	}
}
```

- [ ] **Step 4: 跑测试确认失败**

Run: `CGO_ENABLED=0 go test ./internal/service/automation -run 'TestCreateFailureThreshold|TestUpdateFailurePolicy' -count=1`
Expected: FAIL（阈值未归一）。

- [ ] **Step 5: 实现**

`repo.UpdateAutomationSpec` 的 Updates map 追加：

```go
		"failure_threshold": a.FailureThreshold, "auto_pause_on_failure": a.AutoPauseOnFailure,
```

`svc.Create` 在 `normalizeSpec` 之后：

```go
	th, err := normalizeFailureThreshold(a.FailureThreshold)
	if err != nil {
		return nil, err
	}
	a.FailureThreshold = th
```

`svc.Update` 在 `normalizeSpec` 之前：

```go
	if in.FailureThreshold > 0 {
		th, terr := normalizeFailureThreshold(in.FailureThreshold)
		if terr != nil {
			return nil, terr
		}
		a.FailureThreshold = th
	}
	if in.AutoPauseSet {
		a.AutoPauseOnFailure = in.AutoPauseOnFailure
	}
```

`svc` 追加读面包装（handler 不直连 repo）：

```go
// RecentRuns 列表健康条数据（批681）：每条规则最近 limit 条运行，一条窗口查询取全。
func (s *AutomationSvc) RecentRuns(ctx context.Context, ids []string, limit int) (map[string][]model.AutomationRun, error) {
	return repo.ListAutomationRunDigests(ctx, s.db, ids, limit)
}
```

`handler` 三个写面映射（Create 的 spec 字面量后、Update 的 upd 字面量后）：

```go
	// Create：nil=缺省（svc 归一为 3/false）。
	if req.FailureThreshold != nil {
		spec.FailureThreshold = int(*req.FailureThreshold)
	}
	if req.AutoPauseOnFailure != nil {
		spec.AutoPauseOnFailure = *req.AutoPauseOnFailure
	}

	// Update：nil=不改；bool 靠 AutoPauseSet 携带标记区分「不改」与显式 false。
	if req.FailureThreshold != nil {
		upd.FailureThreshold = int(*req.FailureThreshold)
	}
	if req.AutoPauseOnFailure != nil {
		upd.AutoPauseOnFailure = *req.AutoPauseOnFailure
		upd.AutoPauseSet = true
	}
```

`handler.ListAutomations` 完整改法（替换现有函数体，错误处理保持原样）：

```go
	list, err := deps.Automations.List(ctx, viewerOf(c))
	if err != nil {
		mw.Fail(ctx, c, err)
		return
	}
	ids := make([]string, 0, len(list))
	for i := range list {
		ids = append(ids, list[i].ID)
	}
	digests, derr := deps.Automations.RecentRuns(ctx, ids, 5)
	if derr != nil {
		digests = nil // 摘要失败不拖垮名册：健康条退化为空
	}
	mw.SuccessResp(c, &automation.ListAutomationsView{Automations: toAutomationViews(list, digests)})
```

`views.go` 改签名并映射：

```go
func toAutomationView(a *model.Automation, recent []model.AutomationRun) *automation.AutomationView {
	return &automation.AutomationView{
		// …既有字段不动…
		FailureThreshold:    int64(a.FailureThreshold),
		AutoPauseOnFailure:  a.AutoPauseOnFailure,
		ConsecutiveFailures: int64(a.ConsecutiveFailures),
		RecentRuns:          toAutomationRunViews(recent),
	}
}

func toAutomationViews(list []model.Automation, digests map[string][]model.AutomationRun) []*automation.AutomationView {
	out := make([]*automation.AutomationView, 0, len(list))
	for i := range list {
		out = append(out, toAutomationView(&list[i], digests[list[i].ID]))
	}
	return out
}
```

单规则响应三处（Create/Update/SetEnabled）传 `nil`。

- [ ] **Step 6: 跑测试与编译确认通过**

Run: `CGO_ENABLED=0 go build ./... && CGO_ENABLED=0 go test ./internal/service/automation ./internal/repo ./biz/handler/bianque -count=1`
Expected: PASS（契约测试自动比对 TS 生成件）。

- [ ] **Step 7: 提交**

```bash
git add idl/automation.thrift biz internal/service/automation internal/repo ../bianque-frontend/src/types/api/automation.ts
git commit -m "feat(api): 批681 失败策略契约与列表健康摘要"
```

---

### Task 7: 会话侧 `cron_list` 摘要带连败数

**Files:**
- Modify: `internal/engine/tools/cron.go`
- Modify: `internal/service/automation/cron_port.go`
- Test: `internal/engine/tools/cron_test.go`（追加）

- [ ] **Step 1: 写失败测试**（在既有 `fakeCronPort` 返回的摘要上断言字段透传）

```go
func TestCronListCarriesConsecutiveFailures(t *testing.T) {
	port := &fakeCronPort{listed: []CronSummary{{AutomationID: "a1", ConsecutiveFailures: 4}}}
	tool, err := NewCronList(port)
	if err != nil {
		t.Fatal(err)
	}
	out, err := tool.InvokableRun(cronTestCtx("sess-1"), `{}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `"consecutive_failures":4`) {
		t.Fatalf("连败数未透传: %s", out)
	}
}
```

（`fakeCronPort.listed` / `cronTestCtx` 均为 `cron_test.go` 既有夹具，照抄相邻用例。）

- [ ] **Step 2: 跑测试确认失败**

Run: `CGO_ENABLED=0 go test ./internal/engine/tools -run TestCronListCarriesConsecutiveFailures -count=1`
Expected: FAIL（字段不存在）。

- [ ] **Step 3: 实现**

`CronSummary` 追加：

```go
	// ConsecutiveFailures 当前连败数（批681；健康扫描维护，agent 据此决定是否 pause_self）。
	ConsecutiveFailures int `json:"consecutive_failures,omitempty"`
```

`cron_port.go` 两处构造 `tools.CronSummary` 处补 `ConsecutiveFailures: r.ConsecutiveFailures`。

- [ ] **Step 4: 跑测试确认通过**

Run: `CGO_ENABLED=0 go test ./internal/engine/tools ./internal/service/automation -count=1`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add internal/engine/tools/cron.go internal/engine/tools/cron_test.go internal/service/automation/cron_port.go
git commit -m "feat(tools): 批681 cron_list 暴露连败数"
```

---

### Task 8: 后端统一调度预览（`previewCron` 扩 `schedule_rule`）

**Files:**
- Modify: `idl/automation.thrift`（`CronPreviewReq` 追加 optional 字段）
- Modify（生成）: `biz/model/automation/automation.go`
- Modify: `internal/service/automation/automation_spec.go`（`PreviewSchedule`）
- Modify: `biz/handler/bianque/bianque_api.go`（CronPreview handler 分支）
- Modify（生成）: `../bianque-frontend/src/types/api/automation.ts`
- Test: `internal/service/automation/automation_health_cfg_test.go`（追加）

**Interfaces:**
- Produces: `AutomationSvc.PreviewSchedule(rawJSON string) ([]string, error)`
- 前端调用：`previewCron(expr, scheduleRuleJson?)`（Task 11 的 Popover 用）

- [ ] **Step 1: 改 IDL**

`CronPreviewReq` 追加：

```
    2: optional string schedule_rule (api.query="schedule_rule") // JSON 文本；非空时优先于 expr（批681，调度数学后端单源）
```

- [ ] **Step 2: 写失败测试**

```go
func TestPreviewSchedule(t *testing.T) {
	f := NewAutoFixture(t)
	raw := `{"unit":"daily","interval":1,"hour":9,"minute":0}`
	times, err := f.svc.PreviewSchedule(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(times) != 5 {
		t.Fatalf("times=%d want 5", len(times))
	}
	for _, s := range times {
		if _, err := time.Parse(time.RFC3339, s); err != nil {
			t.Fatalf("非 RFC3339: %s", s)
		}
	}
	if _, err := f.svc.PreviewSchedule(`{"unit":"bogus"}`); err == nil {
		t.Fatal("非法规则应报错")
	}
}
```

- [ ] **Step 3: 跑测试确认失败**

Run: `CGO_ENABLED=0 go test ./internal/service/automation -run TestPreviewSchedule -count=1`
Expected: FAIL（`PreviewSchedule` 未定义）。

- [ ] **Step 4: 实现**

`automation_spec.go` 追加（紧邻 `PreviewCron`）：

```go
// PreviewSchedule schedule_rule 预览（批681）：未来至多 5 次，口径与 PreviewCron 一致。
// 调度数学单源在 Go——前端不复制一套 TS 调度器（语义漂移防线）。
func (s *AutomationSvc) PreviewSchedule(raw string) ([]string, error) {
	rule, err := ParseScheduleRule(raw)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, 5)
	cur := time.Now()
	for i := 0; i < 5; i++ {
		next, nerr := rule.NextAfter(cur)
		if nerr != nil {
			break // 无未来触发点：返回已得（与 PreviewCron 的宽容口径一致）
		}
		out = append(out, next.Format(time.RFC3339))
		cur = next
	}
	return out, nil
}
```

`CronPreview` handler 分支：

```go
	var times []string
	var err error
	if raw := req.GetScheduleRule(); raw != "" {
		times, err = deps.Automations.PreviewSchedule(raw)
	} else {
		times, err = deps.Automations.PreviewCron(req.Expr)
	}
	if err != nil {
		mw.Fail(ctx, c, err)
		return
	}
```

- [ ] **Step 5: 生成 + 跑测试确认通过**

Run: `make idl-gen && make ts-gen && CGO_ENABLED=0 go test ./internal/service/automation -run 'TestPreviewSchedule|TestAutomationPreviewCron' -count=1`
Expected: PASS

- [ ] **Step 6: 提交**

```bash
git add idl/automation.thrift biz internal/service/automation/automation_spec.go internal/service/automation/automation_health_cfg_test.go ../bianque-frontend/src/types/api/automation.ts
git commit -m "feat(api): 批681 schedule_rule 未来 N 次预览（后端单源）"
```

---

### Task 9: 列表纯函数（搜索/排序/批量/健康条/补跑）

**Files:**
- Create: `src/components/automation/automationListModel.ts`
- Test: `src/components/automation/automationListModel.test.ts`

**Interfaces:**
- Produces:
  - `export type AutomationSort = 'next' | 'recent' | 'created' | 'title'`
  - `export function filterAutomations(list: AutomationView[], query: string): AutomationView[]`
  - `export function sortAutomations(list: AutomationView[], sort: AutomationSort): AutomationView[]`
  - `export type HealthDot = 'ok' | 'failed' | 'review' | 'skipped' | 'pending' | 'enqueue'`
  - `export function healthDots(a: AutomationView): HealthDot[]`（旧→新，最多 5）
  - `export function isLateRun(r: AutomationRunView): boolean`（`fire_ts` 非空且 `created_at - fire_ts > 5min`）
  - `export interface BulkResult { ok: number; failed: number }`
  - `export async function runBulk(ids: string[], fn: (id: string) => Promise<unknown>): Promise<BulkResult>`

- [ ] **Step 1: 写失败测试**

```ts
import { describe, expect, it, vi } from 'vitest';
import { filterAutomations, sortAutomations, healthDots, isLateRun, runBulk } from './automationListModel';
import type { AutomationView, AutomationRunView } from '../../types/api';

const auto = (p: Partial<AutomationView>): AutomationView => ({
  id: 'a', title: 't', enabled: true, trigger_type: 'cron', cron_expr: '', run_at: '',
  entry: 'patrol', input: '', host: '', overlap: 'skip', max_runs: 0, run_count: 0,
  status: 'active', next_run_at: '', last_run_at: '', last_session_id: '', created_by: '',
  created_at: '2026-11-20T00:00:00Z', updated_at: '', expert_slug: '', policy_mode: '',
  cluster: '', team_id: '', last_error: '', failure_threshold: 3,
  auto_pause_on_failure: false, consecutive_failures: 0, recent_runs: [], ...p,
});

describe('list model', () => {
  it('搜索标题与指令', () => {
    const list = [auto({ id: '1', title: '磁盘巡检', input: '查盘' }), auto({ id: '2', title: '证书', input: '到期' })];
    expect(filterAutomations(list, '磁盘').map((x) => x.id)).toEqual(['1']);
    expect(filterAutomations(list, '到期').map((x) => x.id)).toEqual(['2']);
    expect(filterAutomations(list, '  ')).toHaveLength(2);
  });
  it('默认排序：下次运行升序，空值排后', () => {
    const list = [
      auto({ id: 'none', next_run_at: '' }),
      auto({ id: 'late', next_run_at: '2026-11-26T10:00:00Z' }),
      auto({ id: 'soon', next_run_at: '2026-11-25T10:00:00Z' }),
    ];
    expect(sortAutomations(list, 'next').map((x) => x.id)).toEqual(['soon', 'late', 'none']);
  });
  it('健康点映射（旧→新）', () => {
    const runs = [
      { status: 'created', outcome: 'failed' },
      { status: 'created', outcome: 'succeeded' },
      { status: 'skipped_overlap', outcome: '' },
      { status: 'failed_enqueue', outcome: '' },
      { status: 'run_pending', outcome: '' },
    ] as AutomationRunView[];
    expect(healthDots(auto({ recent_runs: runs }))).toEqual(['pending', 'enqueue', 'skipped', 'ok', 'failed']);
  });
  it('补跑判定', () => {
    const r = (fire: string, created: string) => ({ fire_ts: fire, created_at: created, manual: false }) as AutomationRunView;
    expect(isLateRun(r('2026-11-25T09:00:00Z', '2026-11-25T09:20:00Z'))).toBe(true);
    expect(isLateRun(r('2026-11-25T09:00:00Z', '2026-11-25T09:01:00Z'))).toBe(false);
    expect(isLateRun(r('', '2026-11-25T09:01:00Z'))).toBe(false); // 手动拍
  });
  it('批量汇总不中断', async () => {
    const fn = vi.fn(async (id: string) => { if (id === 'bad') throw new Error('x'); });
    await expect(runBulk(['a', 'bad', 'c'], fn)).resolves.toEqual({ ok: 2, failed: 1 });
    expect(fn).toHaveBeenCalledTimes(3);
  });
});
```

- [ ] **Step 2: 跑测试确认失败**

Run: `cd ../bianque-frontend && pnpm exec vitest run src/components/automation/automationListModel.test.ts`
Expected: FAIL（模块不存在）。

- [ ] **Step 3: 实现**（纯函数、无 React 依赖；`healthDots` 输入 `recent_runs` 为后端 id DESC=新→旧，输出反转成旧→新）

`runBulk` 用 `Promise.allSettled` 串行外壳（`for` await）实现，统计 fulfilled/rejected。

- [ ] **Step 4: 跑测试确认通过**

Run: `cd ../bianque-frontend && pnpm exec vitest run src/components/automation/automationListModel.test.ts`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
cd ../bianque-frontend
git add src/components/automation/automationListModel.ts src/components/automation/automationListModel.test.ts
git commit -m "feat(automation): 批681 列表过滤排序健康条纯函数"
```

---

### Task 10: 提取 `AutomationRunHistory`（编辑页复用 + 列表 Drawer）

**Files:**
- Create: `src/components/automation/AutomationRunHistory.tsx`
- Modify: `src/components/automation/AutomationEditView.tsx`（删内嵌 `RunHistory`，改 import）
- Test: `src/components/automation/AutomationRunHistory.test.tsx`

**Interfaces:**
- Produces: `export function AutomationRunHistory({ automationId, onOpenSession }: { automationId: string; onOpenSession: (id: string) => void })`

- [ ] **Step 1: 写失败测试**（mock `workflowsStore.loadRuns` 返回一行 failed run，断言表格出现状态与「补跑」Tag）

```tsx
// 照抄既有组件测试的 store mock 方式（AutomationEditView.test.tsx）
it('渲染运行行与补跑标记', async () => {
  mockLoadRuns.mockResolvedValue([{
    id: 1, automation_id: 'a1', fire_ts: '2026-11-25T09:00:00Z',
    created_at: '2026-11-25T09:20:00Z', manual: false, status: 'created',
    outcome: 'failed', session_id: 's1', error: '',
  }]);
  render(<AutomationRunHistory automationId="a1" onOpenSession={() => {}} />);
  expect(await screen.findByText('失败')).toBeTruthy();
  expect(await screen.findByText('补跑')).toBeTruthy();
});
```

- [ ] **Step 2: 跑测试确认失败**

Run: `cd ../bianque-frontend && pnpm exec vitest run src/components/automation/AutomationRunHistory.test.tsx`
Expected: FAIL（模块不存在）。

- [ ] **Step 3: 实现**

把 `AutomationEditView.tsx:1172-1254` 的 `RunHistory` 整体搬进新文件（**逐行搬移，不改行为**），导出为
`AutomationRunHistory`；「拍」列渲染追加补跑 Tag：

```tsx
render: (v: string, r) => (
  <Space size={4}>
    {r.manual ? <Tag color="geekblue">手动</Tag> : fmtDateTime(v)}
    {isLateRun(r) && <Tag>补跑</Tag>}
  </Space>
),
```

编辑页改为 `<AutomationRunHistory automationId={editing.id} onOpenSession={openSession} />`。

- [ ] **Step 4: 跑测试确认通过**

Run: `cd ../bianque-frontend && pnpm exec vitest run src/components/automation/AutomationRunHistory.test.tsx src/components/automation/AutomationEditView.test.tsx`
Expected: PASS（编辑页既有用例不回归）。

- [ ] **Step 5: 提交**

```bash
cd ../bianque-frontend
git add src/components/automation/AutomationRunHistory.tsx src/components/automation/AutomationRunHistory.test.tsx src/components/automation/AutomationEditView.tsx
git commit -m "refactor(automation): 批681 运行历史组件提取+补跑标记"
```

---

### Task 11: 列表页新交互（搜索/排序/批量/健康条/历史抽屉/未来 5 次）

**Files:**
- Modify: `src/components/automation/AutomationsView.tsx`
- Modify: `src/api/automations.ts`（`previewCron` 扩可选 `scheduleRule`）
- Test: `src/components/automation/AutomationsView.test.tsx`（追加）

- [ ] **Step 1: 写失败测试**（追加三条：搜索过滤、批量工具条出现、健康条渲染）

```tsx
it('搜索过滤与批量工具条', async () => {
  // 复用本文件既有 render + store 预置（两条 automations）
  await userEvent.type(screen.getByPlaceholderText('搜索标题或指令'), '磁盘');
  expect(screen.queryByText('证书任务')).toBeNull();
  await userEvent.click(screen.getByRole('button', { name: '批量管理' }));
  expect(screen.getByText(/已选 0/)).toBeTruthy();
});

it('健康条显示最近结果', async () => {
  // 预置一条 consecutive_failures=3 + recent_runs 三连 failed
  expect(await screen.findByText('连续失败 3')).toBeTruthy();
  expect(screen.getAllByTestId('health-dot')).toHaveLength(3);
});
```

- [ ] **Step 2: 跑测试确认失败**

Run: `cd ../bianque-frontend && pnpm exec vitest run src/components/automation/AutomationsView.test.tsx`
Expected: FAIL（新控件不存在）。

- [ ] **Step 3: 实现**

在现有 `AutomationsView` 上增量（保留既有卡片结构与 actions）：
- 工具条 `Space wrap` 内加：`Input.Search`（placeholder「搜索标题或指令」）、排序 `Select`（默认/最近运行/创建时间/标题）、`Button`「批量管理」。
- `const [query, setQuery]`、`const [sort, setSort]`、`const [bulk, setBulk]`、`const [selected, setSelected] = useState<string[]>([])`；
  派生 `visible = sortAutomations(filterAutomations(automations, query), sort)`（`useMemo`）。
- 批量模式：卡片左上角 `Checkbox`（`checked={selected.includes(a.id)}`，completed 禁启停但可删）；
  工具条替换为「已选 N / 暂停 / 恢复 / 删除 / 全选 / 退出」；动作走 `runBulk` + `message.success(...)` 汇总，
  删除前 `modal.confirm`；完成后 `refreshAll()`。
- 健康条：卡片底部渲染 `healthDots(a)` 色点（`data-testid="health-dot"`，Tooltip 显示时间/结果），
  `a.consecutive_failures >= 2` 渲染 `<Tag color="red">连续失败 {n}</Tag>`。
- 「更多」菜单加 `{ key: 'runs', label: '运行历史' }` → `setRunsFor(a.id)`；
  页面底部 `<Drawer …><AutomationRunHistory automationId={runsFor} onOpenSession={openSession} /></Drawer>`。
- 调度 Tag 外包 `Popover`：打开时统一调后端预览（调度数学单源）——
  `previewCron(a.cron_expr)`；`a.schedule_rule` 非空时 `previewCron('', JSON.stringify(a.schedule_rule))`。
  `src/api/automations.ts` 同步扩签名：

  ```ts
  export function previewCron(expr: string, scheduleRule?: string): Promise<CronPreviewView> {
    const q = scheduleRule
      ? `schedule_rule=${encodeURIComponent(scheduleRule)}`
      : `expr=${encodeURIComponent(expr)}`;
    return get(`${BASE}/automations/preview?${q}`);
  }
  ```

- [ ] **Step 4: 跑测试确认通过**

Run: `cd ../bianque-frontend && pnpm exec vitest run src/components/automation/AutomationsView.test.tsx`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
cd ../bianque-frontend
git add src/components/automation/AutomationsView.tsx src/components/automation/AutomationsView.test.tsx
git commit -m "feat(automation): 批681 列表搜索排序批量与健康可视化"
```

---

### Task 12: 编辑页失败处理区块 + 调度 builder 拆分

> 实施偏差（批681 实况）：builder/draft 的机械拆分因同仓并行会话正在改写同族文件而**本批不做**
> （纯位移零行为收益、冲突风险高）；本任务只落「失败处理」区块 + 已完成的 RunHistory 提取。

**Files:**
- Modify: `src/components/automation/AutomationEditView.tsx`
- Create: `src/components/automation/AutomationScheduleBuilder.tsx`
- Test: `src/components/automation/AutomationEditView.test.tsx`（追加）

- [ ] **Step 1: 写失败测试**

```tsx
it('失败处理：默认仅告警，可开自动暂停', async () => {
  // 复用既有 render 与 store 预置（editing=null 新建态）
  expect(screen.getByText('失败处理')).toBeTruthy();
  expect(screen.getByLabelText('自动暂停')).not.toBeChecked();
  await userEvent.click(screen.getByLabelText('自动暂停'));
  await userEvent.clear(screen.getByLabelText('连续失败阈值'));
  await userEvent.type(screen.getByLabelText('连续失败阈值'), '5');
  // 提交后断言请求体（mock api.createAutomation）
  await userEvent.click(screen.getByRole('button', { name: '保存' }));
  expect(mockCreate).toHaveBeenCalledWith(expect.objectContaining({
    auto_pause_on_failure: true, failure_threshold: 5,
  }));
});
```

- [ ] **Step 2: 跑测试确认失败**

Run: `cd ../bianque-frontend && pnpm exec vitest run src/components/automation/AutomationEditView.test.tsx`
Expected: FAIL（区块不存在）。

- [ ] **Step 3: 实现**

- 表单加「失败处理」`Card`/段落：`InputNumber`（min 1 max 20，默认 3，`aria-label="连续失败阈值"`）+
  `Switch`（`aria-label="自动暂停"`）+ 说明文案「缺省仅告警；开启后连续失败达阈值自动暂停并通知」。
- `Shape`/`initialShapeOf`/`dirty` 纳入 `failure_threshold` 与 `auto_pause_on_failure`；提交体带上两字段。
- 把调度 builder 区块（现 EditView 内的 builder 渲染与状态构造）搬进 `AutomationScheduleBuilder.tsx`，
  以 props 受控（`value` / `onChange`）；主文件只保留表单、提交、草稿与守卫。

- [ ] **Step 4: 跑测试确认通过**

Run: `cd ../bianque-frontend && pnpm exec vitest run src/components/automation/AutomationEditView.test.tsx src/components/automation/automationEditDraft.test.ts`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
cd ../bianque-frontend
git add src/components/automation/AutomationEditView.tsx src/components/automation/AutomationScheduleBuilder.tsx src/components/automation/AutomationEditView.test.tsx
git commit -m "feat(automation): 批681 编辑页失败处理与调度构建器拆分"
```

---

### Task 13: 门禁、台账与实弹

**Files:**
- Modify: `BATCHES.md`（状态→已提交）、`CHANGELOG.md`、`bianque-pending.md`（如需挂账）

- [ ] **Step 1: 后端门禁**

```bash
CGO_ENABLED=0 make check          # gofmt+vet+race+cover-gate
CGO_ENABLED=0 make architecture-check
```

- [ ] **Step 2: 前端门禁**

```bash
cd ../bianque-frontend
pnpm exec tsc --noEmit
pnpm test                          # 触面单跑已过，此处全量复核（后台跑、输出落文件）
pnpm build
```

- [ ] **Step 3: 实弹（本地）**

```bash
cd ../bianque-service
CGO_ENABLED=0 go build -o bin/bianque-680 .
# 起本地实例（端口 89xx 隔离），造一条 1 分钟任务指向不存在主机，
# 观察第 3 次失败后：/api/v1/automations 的 consecutive_failures=3、
# 健康卡入队（notifier 接收器/日志）、开关开启时 status=failed + next_run_at 空。
```

- [ ] **Step 4: CDP 走查**（搜索/排序/批量/健康条/运行历史 Drawer/未来 5 次）

- [ ] **Step 5: 台账回填 + 提交**

```bash
git add BATCHES.md CHANGELOG.md bianque-pending.md
git commit -m "docs(ledger): 批681 定时任务健康与操作效率台账"
```