# 对话中断与运行中接管（插入）实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 落地 spec 2026-09-13-interrupt-insert——前端停止按钮（暴露既有 cancel API）+ 运行中 takeover 接管注入（ErrSteered 原因型协作取消，复用自动续跑管线）+ 被接管轮环节摘要带入下一轮 + 修停止后排队气泡卡死。

**Architecture:** 接管 = `SessionSvc.InjectInput(takeover=true)` 条件覆写 `pending_input` → `user_input{queued,takeover}` 事件 → `sched.CancelCause(id, ErrSteered)`；`HandleTask` 收尾两个取消检查点识别 `ErrSteered`：detached ctx 写环节摘要报告 → `running→created` → `session_finished{cancelled,steered,continued}`，迁移只由原编排协程执行（无双跑窗口），dispatcher 300ms 认领开新一轮。

**Tech Stack:** Go（gin/hz biz 三层、GORM、SQLite/PG）、thrift IDL + `make idl-gen` 代码生成、React 19 + antd + @ant-design/x、vitest、bash e2e。

## Global Constraints

- 规格源：`docs/superpowers/specs/2026-09-13-interrupt-insert-design.md`（拍板：双轨插入/环节摘要带入/仅本副本取消）。
- 无新端点、无新表新列；`InjectInputReq`/`InjectInputView` 加字段向后兼容；IDL 改动必须走 `make idl-gen` 重生成，不改手写文件。
- 前端依赖只用 pnpm（npm 因 ~/.npmrc 挂死）；`make console-build` 验证编译。
- 存量语义红线：普通取消路径的报告/终态语义由 `TestCancelDuringAgentRun` 锁死，不得改动；无排队/无接管路径行为与现状逐字节一致。
- git 一律按显式路径 add（用户会中途自行提交，提交前先 `git log --oneline -1` 核对 HEAD）；提交信息中文、`feat:`/`test:`/`fix:` 前缀对齐仓内风格。
- Go 测试：`go test ./internal/...`；前端测试：`cd web && pnpm test`。
- e2e 用独立端口跑（`BQ_E2E_PORT=8933`），勿动 8900 用户实例。

---

### Task 1: engine 原语——ErrSteered / CancelCause / 先清后迁 / steeredReport

**Files:**
- Modify: `internal/engine/scheduler/scheduler.go`（ErrUserCancelled 旁加 ErrSteered，约 L160-162；HandleTask 认领段清列重排，约 L183-205）
- Modify: `internal/engine/scheduler/recovery.go`（Cancel 拆出 CancelCause，L40-50）
- Create: `internal/engine/scheduler/steer.go`
- Test: `internal/engine/scheduler/steer_test.go`

**Interfaces:**
- Produces: `scheduler.ErrSteered`（error）；`func (s *Scheduler) CancelCause(sessionID string, cause error) bool`；`func steeredReport(ctx context.Context, db *gorm.DB, sessionID string) string`（Task 3 收尾分支与 Task 2 svc 分流消费）。

- [ ] **Step 1: 写失败测试** — 新建 `internal/engine/scheduler/steer_test.go`（内部测试包，`package scheduler`——`steeredReport` 非导出，外部测试包拿不到；自带最小 sqlite 夹具，与 `session_pinned_test.go` 同风格）：

```go
package scheduler

// 接管摘要构建单测（spec 2026-09-13-interrupt-insert §5）：只计 StatusSucceeded 环节，
// 失败/skipped 环节不计入；畸形 ReportJSON 按空 summary 容错。

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func TestSteeredReport(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.CaseStep{}); err != nil {
		t.Fatal(err)
	}
	rows := []struct {
		agent, status, summary string
	}{
		{"specialists/diag", "succeeded", "发现内存占用 95%"},
		{"specialists/security-assistant", "failed", "不应出现"},
		{"specialists/io-analysis", "succeeded", "磁盘 IO 正常"},
	}
	for i, r := range rows {
		rep, _ := json.Marshal(protocol.Report{Summary: r.summary})
		step := &model.CaseStep{SessionID: "sess-steer-rep", CaseID: "c1", Seq: i,
			AgentSlug: r.agent, StepType: "diagnose", Status: r.status, ReportJSON: rep}
		if err := db.Create(step).Error; err != nil {
			t.Fatal(err)
		}
	}
	got := steeredReport(context.Background(), db, "sess-steer-rep")
	if !strings.Contains(got, "已按新指令接管") ||
		!strings.Contains(got, "发现内存占用 95%") || !strings.Contains(got, "磁盘 IO 正常") {
		t.Fatalf("摘要应含成功环节产出: %s", got)
	}
	if strings.Contains(got, "不应出现") {
		t.Fatal("失败环节不应计入摘要")
	}
	// 零成功环节：占位文案而非空串。
	if got := steeredReport(context.Background(), db, "sess-none"); !strings.Contains(got, "尚未完成任何环节") {
		t.Fatalf("零成功环节应有占位: %s", got)
	}
}
```

- [ ] **Step 2: 跑测试确认失败** — `go test ./internal/engine/scheduler/ -run TestSteeredReport -v`；预期编译失败 `undefined: steeredReport`。

- [ ] **Step 3: 实现** —

`internal/engine/scheduler/scheduler.go`：在 `var ErrUserCancelled = ...`（L162）之后加：

```go
// ErrSteered 用户运行中注入 takeover（接管）：与 ErrUserCancelled 同走 ctx 协作中止，
// 但收尾语义不同——不落 cancelled 终态，而是写环节摘要后回 created 立即续跑
//（spec 2026-09-13-interrupt-insert §4；收尾分流见 HandleTask 尾段两个取消检查点）。
var ErrSteered = errors.New("会话被用户新输入接管")
```

`internal/engine/scheduler/recovery.go`：把现有 `Cancel`（L40-50）替换为薄壳 + CancelCause：

```go
// Cancel 协作式取消运行中的会话：以 ErrUserCancelled 原因触发编排 ctx 中止
// （本副本注册表命中才算数）。返回 false = 会话不在本副本执行
// （cluster 下他副本编排中，或已结束/非运行态）。
func (s *Scheduler) Cancel(sessionID string) bool {
	return s.CancelCause(sessionID, ErrUserCancelled)
}

// CancelCause 以指定原因触发协作取消：ErrUserCancelled=用户停止（落 cancelled 终态）、
// ErrSteered=运行中接管（写环节摘要后回 created 续跑）。收尾按 Cause 分流（HandleTask 尾段）。
func (s *Scheduler) CancelCause(sessionID string, cause error) bool {
	s.mu.Lock()
	cancel := s.cancels[sessionID]
	s.mu.Unlock()
	if cancel == nil {
		return false
	}
	cancel(cause)
	return true
}
```

`internal/engine/scheduler/scheduler.go` HandleTask 认领段：把「消费待编排输入」的 `_ = repo.ClearSessionPendingInput(ctx, db, sess.SessionID)`（现位于 session_created 事件发布之后，约 L205）整体搬到 `started, err := repo.UpdateSessionStatus(ctx, db, sess.SessionID, "created", "running")` 之前，注释改为：

```go
	// 消费待编排输入：输入已由认领查询捕获（dispatcher 的 input := sess.PendingInput），
	// 先清后迁——若先迁 running 再清，「迁 running→清列」窗口内接管覆写
	//（SetSessionPendingInput 以 status='running' 为条件）会被清掉。
	_ = repo.ClearSessionPendingInput(ctx, db, sess.SessionID)
```

原位置的旧清列调用与旧注释删除。

新建 `internal/engine/scheduler/steer.go`：

```go
package scheduler

// 接管（运行中 takeover 注入）的收尾语义：环节摘要报告构建。
// spec 2026-09-13-interrupt-insert §5——机械拼接不调 LLM：收尾在 detached ctx 里跑，
// 须快且不引入新失败面；摘要经下一轮 dialogueHistory 的「上一轮系统结论」槽自动进 prompt。

import (
	"context"
	"encoding/json"
	"strings"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/agentkit/textutil"
	"git.enjoye.top/enjoydream/bianque/internal/engine/statemachine"
	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// 摘要体量上限：单环节 summary 截 150 字、全文截 1200 字（dialogueHistory 的上一轮结论
// 槽截 1600 字，为标题与尾注留余量）。
const (
	steerStepSummaryCap = 150
	steerReportCap      = 1200
)

// steeredReport 被接管轮的收尾报告：已完成环节（StatusSucceeded）产出摘要。
// 只计成功环节——skipped/rolled_back/rejected 无有效产出，失败环节留给下一轮重新评估。
func steeredReport(ctx context.Context, db *gorm.DB, sessionID string) string {
	steps, err := repo.ListStepsBySession(ctx, db, sessionID)
	if err != nil {
		return "## 已按新指令接管\n\n当前编排被用户的新输入中断（环节明细读取失败）。"
	}
	var b strings.Builder
	b.WriteString("## 已按新指令接管\n\n当前编排被用户的新输入中断，已完成环节：\n")
	n := 0
	for _, st := range steps {
		if st.Status != string(statemachine.StatusSucceeded) {
			continue
		}
		var rep protocol.Report
		_ = json.Unmarshal(st.ReportJSON, &rep) // 畸形报告按空 summary 处理，不因单环节阻断收尾
		b.WriteString("\n- ")
		b.WriteString(st.AgentSlug)
		b.WriteString("：")
		b.WriteString(textutil.TruncEllipsis(strings.TrimSpace(rep.Summary), steerStepSummaryCap))
		n++
	}
	if n == 0 {
		b.WriteString("（尚未完成任何环节）")
	}
	b.WriteString("\n\n未完成部分将结合新指令重新评估。")
	return textutil.TruncEllipsis(b.String(), steerReportCap)
}
```

- [ ] **Step 4: 跑测试确认通过** — `go test ./internal/engine/scheduler/ -v`（全包，确认重排未破坏既有用例）。预期 PASS。

- [ ] **Step 5: 提交**

```bash
git add internal/engine/scheduler/steer.go internal/engine/scheduler/steer_test.go internal/engine/scheduler/scheduler.go internal/engine/scheduler/recovery.go
git commit -m "feat(scheduler): 接管原语——ErrSteered 原因型取消/CancelCause/环节摘要构建/认领先清后迁"
```

---

### Task 2: repo 覆写 + IDL takeover 字段 + svc 分流 + handler 透传

**Files:**
- Modify: `internal/repo/repo.go`（ClearSessionPendingInput 后加 SetSessionPendingInput）
- Modify: `idl/session.thrift`（InjectInputReq/InjectInputView，L75-83）
- Regen: `make idl-gen`（生成 biz/model/session）
- Modify: `internal/engine/scheduler/dialogue.go`（PublishUserInput 加 takeover 参数）
- Modify: `internal/service/session_svc.go`（Cancel 三分支清列；InjectInput 签名与分流；L145/252/261 调用点）
- Modify: `biz/handler/bianque/bianque_api.go`（InjectInput L97-112）
- Test: `internal/repo/set_pending_test.go`（新）；`internal/engine/scheduler/scheduler_test.go`（追加 TestInjectTakeoverFallbackNonRunning）

**Interfaces:**
- Consumes: Task 1 的 `CancelCause` / `ErrSteered`。
- Produces: `func SetSessionPendingInput(ctx, db, sessionID, text string) (bool, error)`；`func (s *SessionSvc) InjectInput(ctx context.Context, sessionID, text string, takeover bool) (sess *model.Session, degraded bool, err error)`；`func (s *Scheduler) PublishUserInput(sessionID, caseID, text string, queued, takeover bool)`；IDL `InjectInputView.degraded`。

- [ ] **Step 1: 写失败测试** —

`internal/repo/set_pending_test.go`（新建）：

```go
package repo

// SetSessionPendingInput 接管覆写单测：running 状态守卫（非 running 零行）、覆写语义（非追加）。

import (
	"context"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func TestSetSessionPendingInput(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Session{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := db.Create(&model.Session{SessionID: "s1", Status: "running", PendingInput: "旧排队"}).Error; err != nil {
		t.Fatal(err)
	}
	ok, err := SetSessionPendingInput(ctx, db, "s1", "新指令")
	if err != nil || !ok {
		t.Fatalf("running 会话应覆写成功: ok=%v err=%v", ok, err)
	}
	var got model.Session
	if err := db.Where("session_id = ?", "s1").First(&got).Error; err != nil {
		t.Fatal(err)
	}
	if got.PendingInput != "新指令" {
		t.Fatalf("应为覆写而非追加, got %q", got.PendingInput)
	}
	if err := db.Model(&model.Session{}).Where("session_id = ?", "s1").Update("status", "succeeded").Error; err != nil {
		t.Fatal(err)
	}
	if ok, err := SetSessionPendingInput(ctx, db, "s1", "迟到的指令"); err != nil || ok {
		t.Fatalf("非 running 应零行: ok=%v err=%v", ok, err)
	}
}
```

`internal/engine/scheduler/scheduler_test.go` 末尾追加（外部测试包，复用 fixture；`service.Create` 是 worker 拉起语义、不直起编排，直接建行即可）：

```go
// 接管注入的非 running 回退（spec 2026-09-13-interrupt-insert §2）：终态/created 收到
// takeover=true 一律回退现状行为（重启/排队），不报错、不发 takeover 事件。
func TestInjectTakeoverFallbackNonRunning(t *testing.T) {
	f := newFixture(t, time.Minute)
	ctx := context.Background()

	// 终态（cancelled）：回退终态重启路径——开新一轮。
	sess := &model.Session{SessionID: "sess-takeover-term", CaseID: "tt-1",
		Entry: "incident", Host: "localhost", Status: "cancelled", FinalReport: "## 会话已取消"}
	if err := f.db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	got, degraded, err := f.sessions.InjectInput(ctx, sess.SessionID, "重新查内存", true)
	if err != nil || degraded {
		t.Fatalf("终态接管注入应走重启: degraded=%v err=%v", degraded, err)
	}
	if got.Status != "created" {
		t.Fatalf("终态注入应重启 created, got %s", got.Status)
	}

	// created（待认领）：回退排队路径——状态不变、落 pending_input、事件带 queued 不带 takeover。
	sess2 := &model.Session{SessionID: "sess-takeover-created", CaseID: "tt-2",
		Entry: "incident", Host: "localhost", Status: "created"}
	if err := f.db.Create(sess2).Error; err != nil {
		t.Fatal(err)
	}
	if _, degraded, err := f.sessions.InjectInput(ctx, sess2.SessionID, "补充一句", true); err != nil || degraded {
		t.Fatalf("created 接管注入应走排队: degraded=%v err=%v", degraded, err)
	}
	row, _ := repo.GetSession(ctx, f.db, sess2.SessionID)
	if row.Status != "created" || !strings.Contains(row.PendingInput, "补充一句") {
		t.Fatalf("created 应排队: status=%s pending=%q", row.Status, row.PendingInput)
	}
	var ev model.Event
	if err := f.db.Where("session_id = ? AND type = ?", sess2.SessionID, "user_input").First(&ev).Error; err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(ev.Payload), `"queued":true`) || strings.Contains(string(ev.Payload), `"takeover":true`) {
		t.Fatalf("回退排队事件应带 queued 且不带 takeover: %s", ev.Payload)
	}
}
```

- [ ] **Step 2: 跑测试确认失败** — `go test ./internal/repo/ -run TestSetSessionPendingInput && go test ./internal/engine/scheduler/ -run TestInjectTakeoverFallbackNonRunning`；预期编译失败（`SetSessionPendingInput`/`InjectInput` 新签名未定义）。

- [ ] **Step 3: 实现 repo** — `internal/repo/repo.go` 在 `ClearSessionPendingInput` 之后加：

```go
// SetSessionPendingInput 接管覆写（运行中 takeover 注入）：以 status='running' 为条件的
// 单列覆写——接管消息是下一轮的 prompt 主语，不能与既有排队文本追加合并；零行 = 会话已
// 不在 running（终态收敛/他路接手），调用方回退排队路径。被覆写的排队文本不丢——
// dialogueHistory 读 user_input 事件流，历史上下文仍进下一轮。
func SetSessionPendingInput(ctx context.Context, db *gorm.DB, sessionID, text string) (bool, error) {
	res := db.WithContext(ctx).Model(&model.Session{}).
		Where("session_id = ? AND status = ?", sessionID, "running").
		Update("pending_input", text)
	return res.RowsAffected > 0, res.Error
}
```

- [ ] **Step 4: 实现 dialogue.go** — `PublishUserInput` 换签名，同 commit 内修三处调用点（否则编译断）：`session_svc.go` L145 → `(sess.SessionID, sess.CaseID, input, false, false)`；L252 → `(..., false, false)`；L261 → `(..., true, false)`（排队回退路径不带 takeover；takeover 事件只从接管分支发）。新函数体：

```go
// PublishUserInput 用户输入事件出口（SessionSvc 创建/注入时调用）：用户侧对话留痕——
// 时间线可见，且是下一轮跨轮历史（dialogueHistory）的数据源。queued=true 表示运行中
// 注入排队（本轮不消费）；takeover=true 表示接管注入（前端显示「接管中」，当前轮将以
// 本消息重启——ErrSteered 协作中止，见 HandleTask 收尾）。
func (s *Scheduler) PublishUserInput(sessionID, caseID, text string, queued, takeover bool) {
	payload := map[string]any{"text": textutil.TruncEllipsis(text, 2000)}
	if queued {
		payload["queued"] = true
	}
	if takeover {
		payload["takeover"] = true
	}
	s.pub(sessionID, caseID, nil, eventbus.EventUserInput, "info", payload)
}
```

- [ ] **Step 5: 改 IDL 并重生成** — `idl/session.thrift`：

```
struct InjectInputReq {
    1: string session_id          (api.path="session_id")
    2: required string text       (api.json="text")
    3: optional bool takeover     (api.json="takeover")  // 接管：中断当前轮，立即以本消息开新一轮（缺省=排队续跑）
}

struct InjectInputView {
    1: string session_id          (api.json="session_id")
    2: string status              (api.json="status")
    3: bool degraded              (api.json="degraded")  // true=取消句柄未命中，接管降级为排队续跑
}
```

跑 `make idl-gen`。注意：hz 生成的 optional bool 是 `*bool`，handler 里须 nil 安全解引用。

- [ ] **Step 6: 实现 svc** — `internal/service/session_svc.go`：

① `Cancel` 三分支（created / waiting_approval / running）各自 `UpdateSessionStatus` 成功后追加：

```go
		// 排队输入随取消作废（文本仍在 user_input 事件流，下一轮历史上下文不丢）；
		// 不清会让前端气泡永远卡「排队中」，且下次注入被静默覆写。
		_ = repo.ClearSessionPendingInput(ctx, s.db, sessionID)
```

② `InjectInput` 整体替换为（终态分支体不变，仅返回值加 degraded；switch 改 cond 形式分流接管）：

```go
// InjectInput 多轮注入：终态会话重置为 created 续跑新一轮；运行中（created/waiting_approval）
// 排队挂到 pending_input，本轮成功收尾后由 HandleTask 自动续跑下一轮；takeover=true 且
// running 时走接管（spec 2026-09-13-interrupt-insert §4）：覆写排队列 + ErrSteered 协作
// 中止当前轮，收尾回 created 后 dispatcher 立即以本消息开新一轮。
// degraded=true = 取消句柄未命中（编排恰在收尾/他副本），已自动降级为排队续跑。
func (s *SessionSvc) InjectInput(ctx context.Context, sessionID, text string, takeover bool) (*model.Session, bool, error) {
	if text == "" {
		return nil, false, fmt.Errorf("text 必填")
	}
	if len(text) > maxInputLen {
		return nil, false, ekiterrors.NewBadRequestError(fmt.Sprintf("text 超长（>%d 字节），请精简后重试", maxInputLen))
	}
	// 状态在读写间隙可能被编排收敛（running→succeeded 等）：一路零行/状态漂移就按新状态
	// 重判一次，两轮后仍落空再报冲突（正常调度节奏下不可达）。
	for i := 0; i < 2; i++ {
		sess, err := repo.GetSession(ctx, s.db, sessionID)
		if err != nil {
			return nil, false, err
		}
		switch {
		case sess.Status == "succeeded" || sess.Status == "failed" || sess.Status == "cancelled":
			// 终态续跑：直接以新输入开新一轮（pending_input 覆写，遗留排队作废）。
			// title 不动——标题是会话的话题锚点（创建时定死），追问覆盖会把
			// 「检查本机内存」一路漂成「继续」「继续啊」，列表里无法辨认会话。
			if err := s.db.WithContext(ctx).Model(&model.Session{}).
				Where("session_id = ? AND status IN ?", sessionID, []string{"succeeded", "failed", "cancelled"}).
				Updates(map[string]any{"status": "created", "pending_input": text, "owner": ""}).Error; err != nil {
				return nil, false, err
			}
			s.sched.PublishUserInput(sessionID, sess.CaseID, text, false, false)
			return repo.GetSession(ctx, s.db, sessionID)
		case takeover && sess.Status == "running":
			// 接管：条件覆写（0 行 = 恰好收敛出 running，重读重判回退排队）→ 事件 →
			// ErrSteered 协作中止。CancelCause 未命中不报错——编排收尾的 queuedInput
			// 检查会自动续跑本消息，体验降级为「本轮结束后续跑」（degraded 标志供前端提示）。
			ok, err := repo.SetSessionPendingInput(ctx, s.db, sessionID, text)
			if err != nil {
				return nil, false, err
			}
			if !ok {
				continue
			}
			s.sched.PublishUserInput(sessionID, sess.CaseID, text, true, true)
			hit := s.sched.CancelCause(sessionID, scheduler.ErrSteered)
			got, err := repo.GetSession(ctx, s.db, sessionID)
			if err != nil {
				return nil, false, err
			}
			return got, !hit, nil
		default:
			ok, err := repo.QueueSessionInput(ctx, s.db, sessionID, text,
				[]string{"created", "running", "waiting_approval"})
			if err != nil {
				return nil, false, err
			}
			if ok {
				s.sched.PublishUserInput(sessionID, sess.CaseID, text, true, false)
				return repo.GetSession(ctx, s.db, sessionID)
			}
			// 恰好收敛进终态：重读后走终态续跑分支。
		}
	}
	return nil, false, ekiterrors.NewConflictError("会话状态连续变化，请刷新后重试")
}
```

③ 修编译：`biz/handler/bianque/bianque_api.go` InjectInput：

```go
	sess, degraded, err := deps.Sessions.InjectInput(ctx, req.SessionID, req.Text, req.Takeover != nil && *req.Takeover)
	if err != nil {
		mw.Fail(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &session.InjectInputView{SessionID: sess.SessionID, Status: sess.Status, Degraded: degraded})
```

- [ ] **Step 7: 跑测试与编译** — `go build ./... && go test ./internal/repo/ ./internal/engine/scheduler/ -v`。预期全部 PASS。

- [ ] **Step 8: 提交**

```bash
git add internal/repo/repo.go internal/repo/set_pending_test.go idl/session.thrift internal/engine/scheduler/dialogue.go internal/service/session_svc.go biz/handler/bianque/bianque_api.go biz/model/ internal/engine/scheduler/scheduler_test.go
git commit -m "feat(api,service): 运行中接管注入——takeover 条件覆写+ErrSteered 分流+degraded 降级标志；取消清空排队列"
```

---

### Task 3: HandleTask 收尾 ErrSteered 分支 + 接管集成测试

**Files:**
- Modify: `internal/engine/scheduler/scheduler.go`（错误路径检查点 ~L355 与成功后检查点 ~L367）
- Test: `internal/engine/scheduler/scheduler_test.go`（追加 TestSteerDuringAgentRun / TestCancelClearsPendingInput）

**Interfaces:**
- Consumes: Task 1 `steeredReport`/`ErrSteered`；Task 2 新 `InjectInput` 签名。
- Produces: HandleTask 返回值新增 `"created"`（接管轮收尾）；`session_finished` payload 新增 `steered`/`continued` 标志（Task 4 前端消费）。

- [ ] **Step 1: 写失败测试** — `scheduler_test.go` 末尾追加（gatedModel 夹具已存在于该文件，勿重复定义）：

```go
// 运行中接管（spec 2026-09-13-interrupt-insert §4）：takeover 注入 → ErrSteered 协作中止
// → 收尾写环节摘要回 created（不落终态）→ 第二轮消费接管消息、摘要经 dialogueHistory 进 prompt。
func TestSteerDuringAgentRun(t *testing.T) {
	f := newFixture(t, time.Minute)
	var gotPrompt atomic.Value
	gm := &gatedModel{entered: make(chan struct{}), release: make(chan struct{}), inner: llm.NewMockChatModel()}
	gm.inner.Reply = func(lastUser string) string {
		gotPrompt.Store(lastUser)
		return llm.MockReplyText()
	}
	sched := f.newSchedWithModel(t, gm)

	sess, err := f.sessions.Create(context.Background(), "incident", "检查本机内存", "localhost", "")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	var status string
	go func() {
		defer close(done)
		status, _ = sched.HandleTask(context.Background(), sess, "检查本机内存")
	}()
	select {
	case <-gm.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("编排未进入 LLM 调用")
	}

	got, degraded, err := f.sessions.InjectInput(context.Background(), sess.SessionID, "改查磁盘 IO", true)
	if err != nil {
		t.Fatalf("接管注入应受理: %v", err)
	}
	if degraded {
		t.Fatal("本副本编排中不应降级")
	}
	if got.Status != "running" {
		t.Fatalf("接管受理不改变状态（收尾异步）, got %s", got.Status)
	}
	row, _ := repo.GetSession(context.Background(), f.db, sess.SessionID)
	if row.PendingInput != "改查磁盘 IO" {
		t.Fatalf("接管消息应覆写 pending_input, got %q", row.PendingInput)
	}

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("接管后编排未退出")
	}
	if status != "created" {
		t.Fatalf("被接管轮应回 created, got %q", status)
	}
	row, _ = repo.GetSession(context.Background(), f.db, sess.SessionID)
	if row.Status != "created" {
		t.Fatalf("会话应回 created 待认领, got %s", row.Status)
	}
	if !strings.Contains(row.FinalReport, "已按新指令接管") {
		t.Fatalf("报告应为接管摘要: %s", row.FinalReport)
	}
	var fin model.Event
	if err := f.db.Where("session_id = ? AND type = ?", sess.SessionID, "session_finished").
		Order("id DESC").First(&fin).Error; err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(fin.Payload), `"steered":true`) || !strings.Contains(string(fin.Payload), `"continued":true`) {
		t.Fatalf("终局事件应带 steered+continued: %s", fin.Payload)
	}

	// 第二轮（dispatcher 视角）：消费接管消息，摘要进「上一轮系统结论」槽。
	row, _ = repo.GetSession(context.Background(), f.db, sess.SessionID)
	status2, err := sched.HandleTask(context.Background(), row, "改查磁盘 IO")
	if err != nil || status2 != "succeeded" {
		t.Fatalf("第二轮应收敛 succeeded: %s %v", status2, err)
	}
	p, _ := gotPrompt.Load().(string)
	if !strings.Contains(p, "已按新指令接管") || !strings.Contains(p, "改查磁盘 IO") {
		t.Fatalf("第二轮 prompt 应携带接管摘要与新指令, got: %.300s", p)
	}
}

// 停止时清空排队列（spec §4 顺手修）：排队后取消，pending_input 不残留（治气泡卡「排队中」）。
func TestCancelClearsPendingInput(t *testing.T) {	f := newFixture(t, time.Minute)
	gm := &gatedModel{entered: make(chan struct{}), release: make(chan struct{}), inner: llm.NewMockChatModel()}
	sched := f.newSchedWithModel(t, gm)

	sess := &model.Session{SessionID: "sess-cancel-clear", CaseID: "cc-1",
		Entry: "incident", Host: "localhost", Status: "created"}
	if err := f.db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = sched.HandleTask(context.Background(), sess, "对主机做一次安全审计")
	}()
	<-gm.entered
	if _, _, err := f.sessions.InjectInput(context.Background(), sess.SessionID, "排队一句", false); err != nil {
		t.Fatal(err)
	}
	if ok := sched.Cancel(sess.SessionID); !ok {
		t.Fatal("取消应命中注册表")
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("取消后编排未退出")
	}
	row, _ := repo.GetSession(context.Background(), f.db, sess.SessionID)
	if row.Status != "cancelled" {
		t.Fatalf("应落 cancelled 终态, got %s", row.Status)
	}
	if row.PendingInput != "" {
		t.Fatalf("取消应清空排队列, got %q", row.PendingInput)
	}
}

// 接管降级（spec §2）：svc 持有的 sched 与实际编排的 sched 是不同实例 → CancelCause 未命中
// → 不报错、degraded=true；本轮成功收尾的 queuedInput 检查自动续跑（回 created），第二轮消费。
func TestSteerDegradedFallsBackToContinue(t *testing.T) {
	f := newFixture(t, time.Minute)
	gm := &gatedModel{entered: make(chan struct{}), release: make(chan struct{}), inner: llm.NewMockChatModel()}
	runnerSched := f.newSchedWithModel(t, gm) // 实际编排者；f.sessions 内部持有 fixture 默认 sched（空取消注册表）

	sess, err := f.sessions.Create(context.Background(), "incident", "检查本机内存", "localhost", "")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	var status string
	go func() {
		defer close(done)
		status, _ = runnerSched.HandleTask(context.Background(), sess, "检查本机内存")
	}()
	select {
	case <-gm.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("编排未进入 LLM 调用")
	}

	got, degraded, err := f.sessions.InjectInput(context.Background(), sess.SessionID, "改查磁盘 IO", true)
	if err != nil {
		t.Fatalf("接管注入降级也应受理: %v", err)
	}
	if !degraded {
		t.Fatal("取消句柄在另一实例注册表，应报 degraded=true")
	}
	if got.Status != "running" {
		t.Fatalf("降级受理不改变状态, got %s", got.Status)
	}

	close(gm.release)
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("编排未收尾")
	}
	if status != "created" {
		t.Fatalf("成功收尾应自动续跑（回 created）, got %q", status)
	}
	row, _ := repo.GetSession(context.Background(), f.db, sess.SessionID)
	status2, err := runnerSched.HandleTask(context.Background(), row, "改查磁盘 IO")
	if err != nil || status2 != "succeeded" {
		t.Fatalf("降级路径第二轮应收敛 succeeded: %s %v", status2, err)
	}
	row, _ = repo.GetSession(context.Background(), f.db, sess.SessionID)
	if row.PendingInput != "" {
		t.Fatalf("第二轮认领应消费接管消息, got %q", row.PendingInput)
	}
}
```

（注：上一测试与多轮测试的既有语义一致——收尾自动续跑只做 `running→created` 迁移，**不清** `pending_input`；清列发生在下一轮认领时，故第二轮断言消费。）

- [ ] **Step 2: 跑测试确认失败** — `go test ./internal/engine/scheduler/ -run 'TestSteerDuringAgentRun|TestCancelClearsPendingInput|TestSteerDegradedFallsBackToContinue' -v`。预期：Steer 用例失败（被接管轮走「进程停机」语义搁浅或落 cancelled）、Cancel 清列失败（pending_input 残留）；降级用例可能已 PASS（走的是既有续跑路径），以前两者为准据。

- [ ] **Step 3: 实现收尾分支** — `scheduler.go` 两处：

① 错误路径检查点（`switch {` 内、`case context.Cause(ctx) == ErrUserCancelled:` 之前）插入：

```go
		case context.Cause(ctx) == ErrSteered:
			// 接管：不落终态——写环节摘要后回 created，dispatcher 认领即以接管消息开新一轮
			//（与自动续跑同一管线；迁移只由本协程执行，无双跑窗口）。detached ctx：编排
			// ctx 已取消，GORM 会直接中止查询。
			dctx, dcancel := detachedCtx()
			defer dcancel()
			_ = repo.SetSessionFinalReport(dctx, db, sess.SessionID, steeredReport(dctx, db, sess.SessionID))
			if ok, _ := repo.UpdateSessionStatus(dctx, db, sess.SessionID, "running", "created"); ok {
				s.pub(sess.SessionID, sess.CaseID, nil, eventbus.EventSessionFinished, "info",
					map[string]any{"status": "cancelled", "steered": true, "continued": true})
				return "created", nil
			}
			// 迁移零行 = 他路已接手：不再写任何东西。
			return "", nil
```

② 成功后检查点（`if context.Cause(ctx) == ErrUserCancelled {` 之前）插入对称分支：

```go
	// 成功但已接管：流程产出作废为环节摘要（接管消息才是下一轮主语），回 created 续跑。
	if context.Cause(ctx) == ErrSteered {
		dctx, dcancel := detachedCtx()
		defer dcancel()
		_ = repo.SetSessionFinalReport(dctx, db, sess.SessionID, steeredReport(dctx, db, sess.SessionID))
		if ok, _ := repo.UpdateSessionStatus(dctx, db, sess.SessionID, "running", "created"); ok {
			s.pub(sess.SessionID, sess.CaseID, nil, eventbus.EventSessionFinished, "info",
				map[string]any{"status": "cancelled", "steered": true, "continued": true})
			return "created", nil
		}
		return "", nil
	}
```

- [ ] **Step 4: 全包测试** — `go test ./internal/engine/scheduler/ -v`。预期全 PASS（含既有 TestCancelDuringAgentRun/TestMultiTurnQueueAndAutoContinue 回归）。

- [ ] **Step 5: 提交**

```bash
git add internal/engine/scheduler/scheduler.go internal/engine/scheduler/scheduler_test.go
git commit -m "feat(scheduler): HandleTask 接管收尾——ErrSteered 写环节摘要回 created 续跑；停止清排队列回归"
```

---

### Task 4: 前端——停止按钮 / 接管按钮 / 气泡状态机 / store 防闪烁

**Files:**
- Modify: `web/src/types/api.ts`（InjectInputResult，L80-83）
- Modify: `web/src/api/sessions.ts`
- Modify: `web/src/types/domain.ts`（TimelineItem user-msg 变体，L190-198）
- Modify: `web/src/utils/timeline.ts`（user_input case，L327-334）
- Modify: `web/src/components/timeline/UserMessage.tsx`
- Modify: `web/src/components/timeline/EventTimeline.tsx`（L135 渲染分派）
- Modify: `web/src/components/session/Composer.tsx`
- Modify: `web/src/App.tsx`（submitInput L83-99、Composer 渲染 L164-167）
- Modify: `web/src/store/sessionStore.ts`（applyEvent session_finished 分支）
- Test: `web/src/utils/timeline.test.ts`、`web/src/store/sessionStore.test.ts`（各追加用例）

**Interfaces:**
- Consumes: 后端 `InjectInputView{session_id,status,degraded}`、`POST /sessions/:id/cancel`、`user_input` payload `takeover`、`session_finished` payload `steered`。
- Produces: `injectInput(sessionID, text, opts?: { takeover?: boolean })`；`cancelSession(sessionID)`；Composer props `running/onTakeover/onStop`。

- [ ] **Step 1: 写失败测试** —

`web/src/utils/timeline.test.ts` 追加（复用文件内 `ev()`/`session` 夹具）：

```ts
describe('user-msg 排队气泡状态机', () => {
  it('takeover 注入带 takeover 标记；取消终局后排队消息翻 dropped（steered 终局不算）', () => {
    const queued = ev({ id: 2, type: 'user_input', payload: { text: '补一句', queued: true } });
    const takeover = ev({ id: 3, type: 'user_input', payload: { text: '改查磁盘', queued: true, takeover: true } });
    const cancelFin = ev({ id: 4, type: 'session_finished', level: 'warn', payload: { status: 'cancelled' } });
    const items = buildTimeline(session, [], [ev({ id: 1, type: 'session_created', payload: {} }), queued, cancelFin], {}, null);
    const msgs = items.filter((i) => i.kind === 'user-msg') as Extract<TimelineItem, { kind: 'user-msg' }>[];
    expect(msgs[0].dropped).toBe(true);
    expect(msgs[0].consumed).toBe(false);

    // steered 终局不是「作废」：接管轮其后必开新一轮，消息不算被丢弃。
    const steeredFin = ev({ id: 4, type: 'session_finished', level: 'info', payload: { status: 'cancelled', steered: true, continued: true } });
    const items2 = buildTimeline(session, [], [ev({ id: 1, type: 'session_created', payload: {} }), takeover, steeredFin], {}, null);
    const msgs2 = items2.filter((i) => i.kind === 'user-msg') as Extract<TimelineItem, { kind: 'user-msg' }>[];
    expect(msgs2[0].takeover).toBe(true);
    expect(msgs2[0].dropped).toBe(false);
  });

  it('consumed 优先于 dropped：取消后又有新一轮，排队消息已续跑', () => {
    const queued = ev({ id: 2, type: 'user_input', payload: { text: '补一句', queued: true } });
    const items = buildTimeline(
      session,
      [],
      [
        ev({ id: 1, type: 'session_created', payload: {} }),
        queued,
        ev({ id: 3, type: 'session_finished', level: 'warn', payload: { status: 'cancelled' } }),
        ev({ id: 4, type: 'session_created', payload: {} }),
      ],
      {},
      null,
    );
    const msgs = items.filter((i) => i.kind === 'user-msg') as Extract<TimelineItem, { kind: 'user-msg' }>[];
    expect(msgs[0].consumed).toBe(true);
    expect(msgs[0].dropped).toBe(false);
  });
});
```

`web/src/store/sessionStore.test.ts` 追加（refetchDetail 有 200ms 去抖，等 260ms；用调用计数差值防跨用例去抖泄漏）：

```ts
it('接管轮终局（steered）不重拉详情（避免 cancelled 闪烁）；普通终局重拉', async () => {
  reset();
  vi.mocked(sessionsApi.getSession).mockResolvedValue(detail({ status: 'running' }));
  const s = useSessionStore.getState();
  const before = vi.mocked(sessionsApi.getSession).mock.calls.length;
  s.applyEvent(ev({ id: 1, type: 'session_finished', payload: { status: 'cancelled', steered: true, continued: true } }));
  await new Promise((r) => setTimeout(r, 260));
  expect(vi.mocked(sessionsApi.getSession).mock.calls.length).toBe(before);
  s.applyEvent(ev({ id: 2, type: 'session_finished', payload: { status: 'cancelled' } }));
  await new Promise((r) => setTimeout(r, 260));
  expect(vi.mocked(sessionsApi.getSession).mock.calls.length).toBeGreaterThan(before);
});
```

- [ ] **Step 2: 跑测试确认失败** — `cd web && pnpm vitest run src/utils/timeline.test.ts src/store/sessionStore.test.ts`。预期新用例 FAIL（字段不存在/分支未分流）。

- [ ] **Step 3: 实现类型与 API** —

`web/src/types/api.ts`：

```ts
export interface InjectInputResult {
  session_id: string;
  status: string;
  /** true=取消句柄未命中，接管降级为排队续跑 */
  degraded: boolean;
}
```

`web/src/api/sessions.ts`：

```ts
export function injectInput(
  sessionID: string,
  text: string,
  opts?: { takeover?: boolean },
): Promise<InjectInputResult> {
  // takeover=接管注入：中断当前轮，立即以本消息开新一轮（缺省=排队续跑）
  return post(`${BASE}/sessions/${encodeURIComponent(sessionID)}/input`, {
    text,
    takeover: opts?.takeover || undefined,
  });
}

export function cancelSession(sessionID: string): Promise<{ session_id: string; status: string }> {
  return post(`${BASE}/sessions/${encodeURIComponent(sessionID)}/cancel`, {});
}
```

`web/src/types/domain.ts` user-msg 变体（L190-198）加两字段：

```ts
  | {
      kind: 'user-msg'; // 用户输入气泡（多轮对话用户侧显性回显）
      text: string;
      queued: boolean; // 运行中注入排队（本轮不消费，收尾自动续跑）
      consumed: boolean; // 排队消息其后已开启新一轮 → 已续跑
      takeover: boolean; // 接管注入（中断当前轮，立即以本消息开新一轮）
      dropped: boolean; // 排队消息随取消作废（其后取消终局且无新一轮）
      ev: WireEvent;
    }
```

- [ ] **Step 4: 实现 timeline 与气泡** —

`web/src/utils/timeline.ts` user_input case 替换：

```ts
      case 'user_input': {
        // 用户消息气泡（多轮对话用户侧显性回显）：queued=运行中注入排队。
        // consumed：其后出现新一轮 session_created → 已续跑。
        // takeover：接管注入（当前轮将以本消息重启，前端即时显示「接管中」）。
        // dropped：其后出现取消终局（steered 除外——接管轮其后必开新一轮）且无新一轮
        //   → 随取消作废（治停止后气泡永久卡「排队中」）。
        flushGroup();
        const queued = ev.payload?.queued === true;
        const takeover = ev.payload?.takeover === true;
        const consumed = queued && sorted.some((e) => e.type === 'session_created' && e.id > ev.id);
        const dropped =
          queued &&
          !consumed &&
          sorted.some(
            (e) =>
              e.type === 'session_finished' &&
              e.payload?.status === 'cancelled' &&
              e.payload?.steered !== true &&
              e.id > ev.id,
          );
        items.push({ kind: 'user-msg', text: str(ev.payload?.text), queued, consumed, takeover, dropped, ev });
        break;
      }
```

`web/src/components/timeline/UserMessage.tsx`：props 加 `takeover: boolean; dropped: boolean;`，标签区改为单一 `stateTag`：

```tsx
  const stateTag = (() => {
    if (queued && consumed)
      return (
        <Tag color="green" style={{ fontSize: 11, lineHeight: '16px', marginInlineEnd: 0, borderRadius: 4 }}>
          已续跑
        </Tag>
      );
    if (queued && dropped)
      return (
        <Tag style={{ fontSize: 11, lineHeight: '16px', marginInlineEnd: 0, borderRadius: 4 }}>已取消</Tag>
      );
    if (queued && takeover)
      return (
        <Tag color="orange" style={{ fontSize: 11, lineHeight: '16px', marginInlineEnd: 0, borderRadius: 4 }}>
          接管中 · 正在停止当前编排
        </Tag>
      );
    if (queued)
      return (
        <Tag color="gold" style={{ fontSize: 11, lineHeight: '16px', marginInlineEnd: 0, borderRadius: 4 }}>
          排队中 · 本轮结束后续跑
        </Tag>
      );
    return null;
  })();
```

（原两个条件 Tag 删除，头部渲染 `{stateTag}`。）

`web/src/components/timeline/EventTimeline.tsx` L135 分派补传 props：

```tsx
    case 'user-msg':
      return {
        color: 'blue',
        children: fadeUp(
          <UserMessage
            text={item.text}
            queued={item.queued}
            consumed={item.consumed}
            takeover={item.takeover}
            dropped={item.dropped}
            ev={item.ev}
          />,
        ),
      };
```

- [ ] **Step 5: 实现 Composer 与 App** — `web/src/components/session/Composer.tsx` 整体替换：

```tsx
// 底部输入条：@ant-design/x Sender（Enter 提交 / Shift+Enter 换行）。
// 终态会话的注入重开一轮编排；运行中注入自动排队、本轮成功收尾后续跑（后端消费）；
// 运行中另有「接管并重启」（takeover：中断当前轮立即开新一轮）与「停止」（取消编排）。
// onSubmit/onTakeover 返回 false（注入失败）时保留输入——长故障描述打两遍是真痛苦。
// composerDraftStore 外部预填（澄清快捷应答）：draft 变化即并入输入框，确认权在用户。
import { PauseCircleOutlined } from '@ant-design/icons';
import { Sender } from '@ant-design/x';
import { Button, Popconfirm, Space, Tooltip } from 'antd';
import { useEffect, useState } from 'react';
import { useComposerDraftStore } from '../../store/composerDraftStore';

export function Composer(props: {
  terminal?: boolean;
  running?: boolean;
  onSubmit: (text: string) => Promise<boolean> | boolean | void;
  onTakeover?: (text: string) => Promise<boolean> | boolean | void;
  onStop?: () => void;
}) {
  const { terminal, running, onSubmit, onTakeover, onStop } = props;
  const [value, setValue] = useState('');
  const draft = useComposerDraftStore((s) => s.draft);
  const seq = useComposerDraftStore((s) => s.seq);
  const consume = useComposerDraftStore((s) => s.consume);

  useEffect(() => {
    if (seq > 0 && draft) {
      setValue(draft);
      consume();
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [seq]);

  const takeoverSend = () => {
    const text = value.trim();
    if (!text || !onTakeover) return;
    setValue('');
    void Promise.resolve(onTakeover(text)).then((ok) => {
      if (ok === false) setValue(text);
    });
  };

  return (
    <div style={{ padding: 12, borderTop: '1px solid var(--border)' }}>
      <Sender
        placeholder={
          terminal
            ? '会话已结束：输入内容将重新触发一轮编排'
            : '补充信息（本轮结束后自动续跑）/ 多轮续跑（Enter 发送，Shift+Enter 换行）'
        }
        value={value}
        onChange={setValue}
        onSubmit={(text) => {
          void Promise.resolve(onSubmit(text)).then((ok) => {
            if (ok !== false) setValue('');
          });
        }}
      />
      {running && (
        <Space size={8} style={{ marginTop: 8 }}>
          <Popconfirm
            title="停止当前编排？"
            description="进行中的编排将被中断并落 cancelled 终态"
            okText="停止"
            cancelText="继续跑"
            onConfirm={() => onStop?.()}
          >
            <Button size="small" danger icon={<PauseCircleOutlined />}>
              停止
            </Button>
          </Popconfirm>
          <Tooltip title="中断当前编排，立即以这条消息开新一轮（已完成环节的摘要会带入下一轮）">
            <Button size="small" type="primary" ghost disabled={!value.trim()} onClick={takeoverSend}>
              接管并重启
            </Button>
          </Tooltip>
        </Space>
      )}
    </div>
  );
}
```

`web/src/App.tsx`：import 加 `cancelSession`；`submitInput` 替换为：

```tsx
  // 返回 false = 注入失败（Composer 据此保留输入原文，长描述不丢）
  const submitInput = async (text: string, takeover = false): Promise<boolean> => {
    if (!selectedId || !text.trim()) return false;
    try {
      const r = await injectInput(selectedId, text.trim(), { takeover });
      // 回包 status 是注入后的会话状态：created=终态已重开一轮；running/waiting_approval=运行中排队
      if (r.status === 'created') {
        message.success('已注入，新一轮编排已排入');
        beginAwaitReply(); // 空窗期等待指示（状态翻转后由诊断等待屏接管）
      } else if (takeover && r.degraded) {
        message.info('本轮即将结束，消息将在收尾后自动续跑');
      } else if (takeover) {
        message.success('已接管，正在停止当前编排并以新指令重启');
      } else {
        message.success('已收到，本轮结束后自动续跑');
      }
      return true;
    } catch (e) {
      message.error(e instanceof Error ? e.message : '注入失败');
      return false;
    }
  };

  const stopSession = async (): Promise<void> => {
    if (!selectedId) return;
    try {
      await cancelSession(selectedId);
      message.success('已停止当前编排');
    } catch (e) {
      message.error(e instanceof Error ? e.message : '停止失败');
    }
  };
```

Composer 渲染（约 L164）补 props：

```tsx
              <Composer
                terminal={['succeeded', 'failed', 'timed_out', 'cancelled'].includes(session.status)}
                running={session.status === 'running'}
                onSubmit={(t) => void submitInput(t)}
                onTakeover={(t) => void submitInput(t, true)}
                onStop={() => void stopSession()}
              />
```

- [ ] **Step 6: 实现 store 防闪烁** — `web/src/store/sessionStore.ts` applyEvent：把 `session_finished` 从 `step_started/step_finished/session_finished` 组里拆出：

```ts
        case 'step_started':
        case 'step_finished':
          refetchDetail();
          break;
        case 'session_finished':
          // needs_review：链路完成但存在失败环节/验证低置信，会话头部标"待人工复核"（后端置位）
          if (ev.payload?.needs_review === true) {
            set({ needsReview: true });
          }
          // 接管轮终局：即将回 created 开新一轮（session_created 到达时重拉），不闪 cancelled
          if (ev.payload?.steered === true) break;
          refetchDetail();
          break;
```

- [ ] **Step 7: 跑前端测试与编译** — `cd web && pnpm test && pnpm build`（build 含 tsc --noEmit 全量类型检查）。预期全 PASS。

- [ ] **Step 8: 提交**

```bash
git add web/src/types/api.ts web/src/types/domain.ts web/src/api/sessions.ts web/src/utils/timeline.ts web/src/utils/timeline.test.ts web/src/components/timeline/UserMessage.tsx web/src/components/timeline/EventTimeline.tsx web/src/components/session/Composer.tsx web/src/App.tsx web/src/store/sessionStore.ts web/src/store/sessionStore.test.ts
git commit -m "feat(console): 对话中断与接管前端——停止/接管按钮、气泡接管中/已取消态、steered 终局防闪烁"
```

---

### Task 5: e2e A38/A39 + 全量回归 + 文档计数同步

> 勘误（执行期）：原计划编号 A38/A39 与既有「专家粘性会话/自动化绑定专家」用例撞号，且插在 A28 定时类用例前的轮询等待会拖慢时间线挤多 cron 触发计数——已改为 **A38/A39 并置于脚本末尾**。

**Files:**
- Modify: `scripts/e2e-acceptance.sh`（A23 块之后插入 A38/A39）
- Modify: e2e 总数引用的文档（以 `grep -rn "203" docs/*.md` 实际命中为准，通常 docs/SYSTEM_INTRO.md 的 e2e 计数）

**Interfaces:**
- Consumes: 全部前序任务的后端行为（running 窗口、takeover 语义、cancel 清列）。
- Produces: e2e A38（运行中接管）/ A39（运行中停止）两用例。

- [ ] **Step 1: 写 e2e 用例** — `scripts/e2e-acceptance.sh` A23 块之后插入（脚本 `set -u`，变量一律 `${VAR}` 花括号——紧贴全角括号的裸 `$VAR` 是已踩过的坑）：

```bash
# A38 运行中接管（takeover 注入：ErrSteered 中断当前轮 → 摘要回 created → 立即开新一轮）
say "A38 运行中接管"
A38_SID=$(curl -s -m 5 -X POST -H 'Content-Type: application/json' "$BASE/api/v1/sessions" -d '{"entry":"patrol","input":"变更前巡检","host":"localhost"}' | python3 -c "import sys,json;print(json.load(sys.stdin)['data']['session_id'])")
A38_RUNNING=0
for _ in $(seq 1 20); do
  [ "$(sqlite3 "$ROOT/$E2E_DATA/bianque.db" "SELECT status FROM bq_session WHERE session_id='${A38_SID}'")" = "running" ] && { A38_RUNNING=1; break; }
  sleep 1
done
if [ "$A38_RUNNING" = "1" ]; then
  curl -s -m 5 -X POST -H 'Content-Type: application/json' "$BASE/api/v1/sessions/${A38_SID}/input" -d '{"text":"改查内存占用","takeover":true}' | grep -q '"status":"running"' && pass "A38 接管注入受理" || fail "A38 接管注入受理"
  [ "$(wait_session "${A38_SID}" 120)" = "succeeded" ] && pass "A38 接管后新一轮 succeeded" || fail "A38 接管后新一轮终态"
  sqlite3 "$ROOT/$E2E_DATA/bianque.db" "SELECT payload FROM bq_event WHERE session_id='${A38_SID}' AND type='user_input'" | grep -q '"takeover":true' && pass "A38 接管事件留痕" || fail "A38 缺 takeover 事件"
  FIN_N=$(events "${A38_SID}" "type='session_finished'")
  [ "$FIN_N" = "2" ] && pass "A38 被接管轮+新一轮双终局" || fail "A38 session_finished 应 2 条 ($FIN_N)"
  sqlite3 "$ROOT/$E2E_DATA/bianque.db" "SELECT payload FROM bq_event WHERE session_id='${A38_SID}' AND type='session_finished'" | grep -q '"steered":true' && pass "A38 steered 标志留痕" || fail "A38 缺 steered 标志"
else
  fail "A38 未捕捉到 running 窗口（mock 轮次过快）——语义由单测 TestSteerDuringAgentRun 锁定"
fi

# A39 运行中停止（cancel：协作中断 + pending_input 清空 + 无幽灵续跑）
say "A39 运行中停止"
A39_SID=$(curl -s -m 5 -X POST -H 'Content-Type: application/json' "$BASE/api/v1/sessions" -d '{"entry":"patrol","input":"帮我巡检磁盘","host":"localhost"}' | python3 -c "import sys,json;print(json.load(sys.stdin)['data']['session_id'])")
A39_RUNNING=0
for _ in $(seq 1 20); do
  [ "$(sqlite3 "$ROOT/$E2E_DATA/bianque.db" "SELECT status FROM bq_session WHERE session_id='${A39_SID}'")" = "running" ] && { A39_RUNNING=1; break; }
  sleep 1
done
if [ "$A39_RUNNING" = "1" ]; then
  curl -s -m 5 -X POST -H 'Content-Type: application/json' "$BASE/api/v1/sessions/${A39_SID}/cancel" | grep -q '"status":"cancelled"' && pass "A39 取消受理" || fail "A39 取消受理"
  [ "$(wait_session "${A39_SID}" 60)" = "cancelled" ] && pass "A39 终态 cancelled" || fail "A39 应为 cancelled"
  [ "$(sqlite3 "$ROOT/$E2E_DATA/bianque.db" "SELECT pending_input FROM bq_session WHERE session_id='${A39_SID}'")" = "" ] && pass "A39 排队列已清空" || fail "A39 pending_input 残留"
  sleep 3
  [ "$(sqlite3 "$ROOT/$E2E_DATA/bianque.db" "SELECT status FROM bq_session WHERE session_id='${A39_SID}'")" = "cancelled" ] && pass "A39 无幽灵续跑" || fail "A39 取消后状态漂移"
else
  fail "A39 未捕捉到 running 窗口——语义由单测 TestCancelDuringAgentRun/TestCancelClearsPendingInput 锁定"
fi
```

（`events` 助手第二参是 SQL 条件，已有定义可直接用。）

- [ ] **Step 2: 全量 Go 回归** — `go build ./... && go vet ./... && go test ./internal/...`。预期全 PASS。

- [ ] **Step 3: e2e 全量** — `BQ_E2E_PORT=8933 bash scripts/e2e-acceptance.sh`（后台跑、独立端口；输出尾部 PASS/FAIL 统计）。预期 A38/A39 各 4~5 项 pass，整体零 fail（A38/A39 的 running 窗口有 20s 轮询，mock 巡检多环节通常 2~8s，可捕捉；若恰逢过快走 fail 分支，重跑一次确认——连续两次捕捉失败则把用例输入换成更慢场景再评估，不允许静默跳过）。

- [ ] **Step 4: 前端全量** — `cd web && pnpm test && cd .. && make console-build`。预期全 PASS、构建成功。

- [ ] **Step 5: 文档计数同步** — `grep -rn "203" docs/*.md | grep -i "e2e\|验收"` 找到 e2e 总数引用（当前 203 = 全绿基线），新增 A38/A39 后总数变 205，把命中的计数更新为 205（保持原文案格式）。若无命中则无需改动（用例索引以脚本本身为准）。

- [ ] **Step 6: 提交**

```bash
git log --oneline -1  # 核对 HEAD（用户可能中途自行提交）
git add scripts/e2e-acceptance.sh docs/SYSTEM_INTRO.md
git commit -m "test(e2e): A38 运行中接管/A39 运行中停止——takeover 全链与取消清列断言；文档计数同步"
```
