# 专家粘性会话 + 自动化绑定专家 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 落地 spec `docs/superpowers/specs/2026-09-13-expert-pinned-session-design.md`——会话绑定专家（显式 + 首轮自动粘）+ 粘性短路路由 + 自动化任务绑定执行专家。

**Architecture:** 路由决策链拆出可复用的层函数（硬规则/P0/消歧/尾段），新增 `ClassifyPinned` 粘性路径（硬规则→P0→粘性判定→出域落全量链）；`Scheduler.HandleTask` 负责粘性锚点（Session.PinnedExpert）的读写回写；自动化经既有 sessionCreator 缝透传 ExpertSlug；IDL 加可选字段经 hz 重生成；前端四处入口。

**Tech Stack:** Go (hz/thrift IDL、GORM AutoMigrate、SQLite/PostgreSQL 双方言)、React+antd+zustand、bash e2e（sqlite3 断言）。

## Global Constraints

- 双方言安全：所有 SQL 纯参数比较，不用数据库时间函数（repo/open.go AutoMigrate 全表托管，加列零迁移）。
- hz 生成代码（biz/model、biz/handler 骨架）不手改，一律 `make idl-gen` 重生成；本次只加域文件字段，无新端点。
- e2e POST 必须带 `Content-Type: application/json`（hz 侧校验）；e2e 按端口隔离跑，勿在 8900（用户实例）；e2e 脚本会 rm -rf 自己的 data/，勿对工作树 data/ 裸跑。
- 工作树有大量用户未提交 WIP：**git 一律按路径 add，严禁 `git add -A`/`git add .`**。
- 注释/文案全中文，风格对齐既有代码（讲约束与为什么，不写"本次修改"）。
- 前端依赖只用 pnpm（`make console-build` 已固定）；vite base 严禁改。
- IntentRouter 重构与新增分层提交：重构 task 结束时现有全部测试必须原样全绿（行为零变化），之后才叠加粘性层。
- 端口纪律：单测/编译随意；冒烟起服务用独立端口+独立 data 目录，8900 是用户实例不可动。

---

### Task 1: 数据模型 + repo + 会话服务粘性缝

**Files:**
- Modify: `internal/model/models.go`（Session 结构体，~13-38 行；Automation 结构体，~148-168 行）
- Modify: `internal/repo/repo.go`（新增 SetSessionPinned）
- Modify: `internal/service/session_svc.go`（Create 扩参 + ValidateExpertSlug）
- Test: `internal/service/session_pinned_test.go`（新建）

**Interfaces:**
- Produces: `model.Session.PinnedExpert string`、`model.Automation.ExpertSlug string`
- Produces: `repo.SetSessionPinned(ctx context.Context, db *gorm.DB, sessionID, slug string) error`
- Produces: `SessionSvc.Create(ctx context.Context, entry, input, host, expertSlug string) (*model.Session, error)`（注意：签名+1 参，Task 5/6 修调用方）
- Produces: `SessionSvc.ValidateExpertSlug(slug string) error`

- [ ] **Step 1: 写失败测试**

新建 `internal/service/session_pinned_test.go`（sqlite 内存库 + AutoMigrate，模式对齐 approval_l4_test.go 的建库方式）：

```go
package service

import (
	"context"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func pinnedTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Session{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestValidateExpertSlug(t *testing.T) {
	// 依赖真实领域包注册表 + 插拔视图；装配方确认 sched.Deps().Reg/Plug 可用。
	// nil 安全分支：
	svc := &SessionSvc{}
	if err := svc.ValidateExpertSlug("specialists/security-assistant"); err == nil {
		t.Fatal("sched 未装配时应报错，不可放行")
	}
}

func TestSetSessionPinned(t *testing.T) {
	db := pinnedTestDB(t)
	ctx := context.Background()
	sess := &model.Session{SessionID: "sess-x-1", Status: "running"}
	if err := db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	if err := SetSessionPinned(ctx, db, "sess-x-1", "specialists/security-assistant"); err != nil {
		t.Fatal(err)
	}
	var got model.Session
	if err := db.Where("session_id = ?", "sess-x-1").First(&got).Error; err != nil {
		t.Fatal(err)
	}
	if got.PinnedExpert != "specialists/security-assistant" {
		t.Fatalf("pinned 未落库: %q", got.PinnedExpert)
	}
	if err := SetSessionPinned(ctx, db, "sess-x-1", ""); err != nil {
		t.Fatal(err)
	}
	_ = db.Where("session_id = ?", "sess-x-1").First(&got).Error
	if got.PinnedExpert != "" {
		t.Fatalf("清空失败: %q", got.PinnedExpert)
	}
}
```

注：ValidateExpertSlug 的名册命中/停用分支依赖完整装配（scheduler.Deps 带 Reg/Plug），在该测试文件内仅覆盖 nil 防呆分支；真实名册分支由 Task 3 的路由测试与 e2e 覆盖（避免在 service 测试里装配整套引擎）。若仓库已有可复用的装配测试夹具（grep `LoadFS` in internal/service/*_test.go），则补一个启用/停用断言用例。

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/service/ -run 'TestSetSessionPinned|TestValidateExpertSlug' -v`
Expected: FAIL（SetSessionPinned/PinnedExpert 未定义）

- [ ] **Step 3: 最小实现**

`internal/model/models.go` Session 结构体在 `PendingClarify` 字段（~21 行）后加：

```go
	// PinnedExpert 粘性锚点（专家粘性会话）：非空时后续轮次先走粘性直派路径
	//（硬规则→P0→粘性判定→出域才全量路由，spec 2026-09-13-expert-pinned-session §2）。
	// 空=未绑定（存量行为）；self/概念类落点不粘。
	PinnedExpert string `gorm:"size:64" json:"pinned_expert,omitempty"`
```

Automation 结构体在 `Host` 字段（~157 行）后加：

```go
	ExpertSlug    string     `gorm:"size:64" json:"expert_slug"`   // 绑定执行专家；空=按 entry 自动路由（存量不变）
```

`internal/repo/repo.go` 新增（放在会话相关函数附近）：

```go
// SetSessionPinned 会话粘性锚点回写（专家粘性会话）：slug 空=清空。
// 单列 update，单会话单编排协程调用，无并发面；失败由调用方告警（锚点是优化不丢功能）。
func SetSessionPinned(ctx context.Context, db *gorm.DB, sessionID, slug string) error {
	return db.WithContext(ctx).Model(&model.Session{}).
		Where("session_id = ?", sessionID).
		Update("pinned_expert", slug).Error
}
```

`internal/service/session_svc.go`：

1）import 块加 `"strings"` 与 `"git.enjoye.top/enjoydream/bianque/internal/agents"`。

2）新增校验方法（放 validateSessionInput 之后）：

```go
// ValidateExpertSlug 显式绑定校验：slug 须在名册（registry 已注册）且未被四闸门停用；
// stub 不可绑定（与路由表「不路由 stub」同款红线——stub 无真实现，绑定即产出失败会话）。
// 装配不完整（sched 未注入/名册未加载）一律拒绝，宁错杀不绕过。
func (s *SessionSvc) ValidateExpertSlug(slug string) error {
	if slug == "" {
		return nil
	}
	if s.sched == nil {
		return ekiterrors.NewBadRequestError("调度器未装配，不可绑定专家")
	}
	dp := s.sched.Deps()
	if dp.Reg == nil {
		return ekiterrors.NewBadRequestError("专家名册未装配，不可绑定专家")
	}
	def, ok := dp.Reg.Get(slug)
	if !ok {
		return ekiterrors.NewBadRequestError(fmt.Sprintf("expert_slug 未知: %q（未注册专家）", slug))
	}
	if def.Kind == agents.KindStub {
		return ekiterrors.NewBadRequestError(fmt.Sprintf("expert_slug %q 是 stub 占位，不可绑定", slug))
	}
	if !dp.Plug.Enabled(slug) {
		return ekiterrors.NewBadRequestError(fmt.Sprintf("expert_slug %q 已停用，请启用后再绑定", slug))
	}
	return nil
}
```

3）Create 改签名并在校验段落加绑定校验、落库带锚点：

```go
func (s *SessionSvc) Create(ctx context.Context, entry, input, host, expertSlug string) (*model.Session, error) {
	if err := validateSessionInput(entry, input, host); err != nil {
		return nil, err
	}
	expertSlug = strings.TrimSpace(expertSlug)
	if err := s.ValidateExpertSlug(expertSlug); err != nil {
		return nil, err
	}
	// ……（原有 host/entry 缺省逻辑不变）
	sess := &model.Session{
		// ……原字段不变……
		PendingInput: input, // worker 拉起语义：输入落库，dispatcher 认领后消费（Create 不再直起编排）
		PinnedExpert: expertSlug,
	}
	// ……其余不变
```

- [ ] **Step 4: 跑测试确认通过**

Run: `go build ./... && go test ./internal/service/ -run 'TestSetSessionPinned|TestValidateExpertSlug' -v`
Expected: PASS（`go build` 会报 automation_svc.go:57 与 biz handler 的签名不匹配——属预期，Task 5/6 修；本步只要求本包测试所涉代码编译。若 automation_svc.go 编译阻塞本包测试，临时同步该处调用为 `sessions.Create(ctx, entry, input, host, "")`，Task 5 再补语义。）

- [ ] **Step 5: 提交**

```bash
git add internal/model/models.go internal/repo/repo.go internal/service/session_svc.go internal/service/session_pinned_test.go
git commit -m "feat(session): 会话粘性锚点字段与显式绑定校验缝——PinnedExpert 落库 + ValidateExpertSlug（名册/四闸门/stub 红线）"
```

---

### Task 2: IntentRouter 重构——Classify 拆层函数（行为零变化）

**Files:**
- Modify: `internal/engine/scheduler/intent.go`（Classify ~231-459 行拆为 helpers；函数体原样搬移，不改任何判定语义与 trace 文案）
- Test: 回归 `internal/engine/scheduler/` 全部既有测试

**Interfaces:**
- Produces（Task 3 消费）:
  - `func (r *IntentRouter) wantPlanScan(lower string) (kw string, kwSlots Slots)`
  - `func (r *IntentRouter) classifyHard(lower string, en func(string) bool, trace *[]TraceNode) (Decision, bool)`
  - `func (r *IntentRouter) classifyP0Layer(lower string, en func(string) bool, kwSlots Slots, trace *[]TraceNode) (Decision, bool)`
  - `func (r *IntentRouter) classifyDisambigMerged(lower string, en func(string) bool, wpKw string, kwSlots Slots, trace *[]TraceNode) (Decision, bool)`
  - `func (r *IntentRouter) classifyTail(ctx context.Context, input, lower string, en func(string) bool, kwSlots Slots, trace *[]TraceNode, history ...string) Decision`
  - 包级 `func plugNote(trace *[]TraceNode, slug string)`

- [ ] **Step 1: 拆出层函数（只搬移，不改语义）**

`intent.go` 中做以下改动（各函数体内的代码从现 Classify 对应段**逐字搬移**，仅两处机械适配：闭包 `note/winT` 改为捕获 `*trace` 指针；`return Decision{...Trace: trace}` 改为不含 Trace、由调用方装配）：

1）包级新增 plugNote（放 TraceNode 定义之后）：

```go
// plugNote 插拔闸门留痕（被禁条目在该层跳过命中判定；各层 helper 共用）。
func plugNote(trace *[]TraceNode, slug string) {
	*trace = append(*trace, TraceNode{Layer: "plug", Label: "插拔闸门",
		Detail: slug + " 已停用，本层跳过命中判定"})
}
```

2）新增 wantPlanScan（吸收现 302-308 行）：

```go
// wantPlanScan 关键词面方案槽位扫描（正交槽位：路由目标由所在层决定，槽位与目标正交）。
func (r *IntentRouter) wantPlanScan(lower string) (string, Slots) {
	if wpKw, _, hit := r.firstWantPlanHit(lower); hit {
		return wpKw, Slots{SlotPlan: keywordPlanSlot(wpKw)}
	}
	return "", nil
}
```

3）新增 classifyHard（吸收现 246-300 行；闭包就地重建，返回 (Decision, bool)）：

```go
// classifyHard 硬规则层（决策链第 0 层；词面外置 _shared/hard_rules.yaml）：
// 处置/执行意图确定性命中，不咨询 LLM/消歧。ok=true 时 dec 为最终决策（Trace 由调用方装配）。
func (r *IntentRouter) classifyHard(lower string, en func(string) bool, trace *[]TraceNode) (Decision, bool) {
	note := func(layer, label, detail string) {
		*trace = append(*trace, TraceNode{Layer: layer, Label: label, Detail: detail})
	}
	for _, rule := range r.table.EffectiveHardRules() {
		maskedOnly := false
		hitCheck := func(kw string, boundary bool) bool {
			if !agents.KeywordHit(lower, kw) {
				return false
			}
			maskedOnly = true
			if boundary {
				return agents.KeywordHitBoundaryExcept(lower, kw, rule.Excludes)
			}
			return agents.KeywordHitExcept(lower, kw, rule.Excludes)
		}
		hitOnce := ""
		for _, kw := range rule.Keywords {
			if !hitCheck(kw, false) {
				continue
			}
			if !en(rule.Target) {
				plugNote(trace, rule.Target)
				continue
			}
			hitOnce = kw
			break
		}
		for _, kw := range rule.BoundaryKeywords {
			if hitOnce != "" {
				break
			}
			if !hitCheck(kw, true) {
				continue
			}
			if !en(rule.Target) {
				plugNote(trace, rule.Target)
				continue
			}
			hitOnce = kw
			break
		}
		if hitOnce != "" {
			*trace = append(*trace, TraceNode{Layer: "hard", Label: "硬规则「" + hitOnce + "」",
				Hit: true, Winner: true, Target: rule.Target, Detail: "处置/执行意图确定性命中（不咨询 LLM）"})
			return Decision{Priority: rule.Priority, Target: rule.Target, WantPlan: true,
				Slots:  Slots{SlotPlan: {Value: "true", Source: "keyword-hard", Evidence: hitOnce}},
				Reason: "硬规则命中「" + hitOnce + "」", Source: "keyword-hard"}, true
		}
		if maskedOnly {
			if excluded, ex := ruleExcluded(lower, rule); excluded {
				note("hard", "硬规则排除构式「"+ex+"」", "处置词仅出现在问句/名词性构式内，不触发执行链")
			}
		}
	}
	note("hard", "硬规则（执行/kill）", "无处置/执行意图词")
	return Decision{}, false
}
```

4）新增 classifyDisambigMerged（吸收现 310-320 行）：

```go
// classifyDisambigMerged 消歧层（二阶）+ 同句方案意图合并。ok=true 时 dec.Trace 已装配。
func (r *IntentRouter) classifyDisambigMerged(lower string, en func(string) bool,
	wpKw string, kwSlots Slots, trace *[]TraceNode) (Decision, bool) {
	if d, ok := r.classifyDisambig(lower, trace, en); ok {
		if wpKw != "" && d.Target != TargetSelf {
			d.Slots = Slots{SlotPlan: keywordPlanSlot(wpKw)}
			d.WantPlan = true
			d.Reason += "；同句方案意图「" + wpKw + "」"
		}
		d.Trace = *trace
		return d, true
	}
	*trace = append(*trace, TraceNode{Layer: "disambig", Label: "消歧规则（审计/报错/检查/切换）",
		Detail: "无消歧关键词命中"})
	return Decision{}, false
}
```

5）新增 classifyP0Layer（吸收现 322-341 行）：

```go
// classifyP0Layer P0 红线守门层：安全域确定性命中，先于 LLM——红线域不赌语义面。
// 仅 P0 提前；P1-P6 仍居 LLM 之后（LLM 面优先于词表层的既定拍板不变）。
func (r *IntentRouter) classifyP0Layer(lower string, en func(string) bool,
	kwSlots Slots, trace *[]TraceNode) (Decision, bool) {
	for _, e := range r.table.Entries() {
		if e.RoutePriority != "P0" {
			continue
		}
		if !en(e.Slug) {
			plugNote(trace, e.Slug)
			continue
		}
		for _, kw := range e.RouteKeywords {
			if agents.KeywordHit(lower, kw) {
				*trace = append(*trace, TraceNode{Layer: "p0", Label: "P0 红线词「" + kw + "」",
					Hit: true, Winner: true, Target: e.Slug,
					Detail: "安全域确定性守门（先于 LLM）→ " + e.Slug + planSuffix(kwSlots)})
				return Decision{Priority: e.RoutePriority, Target: e.Slug, WantPlan: kwSlots.PlanTrue(),
					Slots: kwSlots, Reason: "P0 红线词命中「" + kw + "」（确定性守门）", Source: "keyword"}, true
			}
		}
	}
	*trace = append(*trace, TraceNode{Layer: "p0", Label: "P0 红线词", Detail: "未命中，交 LLM 语义面"})
	return Decision{}, false
}
```

6）新增 classifyTail（吸收现 343-458 行 LLM→关键词→症状→自答四段，代码逐字搬移；段内 `note/winT` 闭包按原签名就地重建为捕获 `*trace`；`closeLLMWin` 调用处第二实参传 `trace` 指针不变；最终 `return Decision{... Trace: *trace}`）：

```go
// classifyTail 选路尾段：LLM 语义面 → 优先级 P1→P6 关键词 → P6 症状兜底 → 降级自答。
// 全量与粘性出域两条路径共用；history 只进 LLM 面（词表层必须只匹配本轮输入）。
func (r *IntentRouter) classifyTail(ctx context.Context, input, lower string,
	en func(string) bool, kwSlots Slots, trace *[]TraceNode, history ...string) Decision {
	note := func(layer, label, detail string) {
		*trace = append(*trace, TraceNode{Layer: layer, Label: label, Detail: detail})
	}
	winT := func(layer, label, target, detail string) {
		*trace = append(*trace, TraceNode{Layer: layer, Label: label, Hit: true, Winner: true,
			Target: target, Detail: detail})
	}
	// ↓↓ 以下自现 Classify「LLM 语义选路」注释行起逐字搬移至方法尾（⑤ 降级自答 return），
	// 仅把其中 `trace` 改写为 `*trace`、结尾 Trace 字段改 `Trace: *trace` ↓↓
	// （LLM 段：face.Load/llmInput 拼装/lctx 超时/dec.Route 映射/closeLLMWin/概念类仲裁；
	//   ③ 优先级路由 P1→P6 两轮全表扫描；④ P6 症状兜底；⑤ 降级自答。）
	...
	return Decision{Priority: "P5", Target: TargetSelf, Reason: "无匹配规则，按概念类自答",
		Source: "keyword", Trace: *trace}
}
```

（执行说明：上面 `...` 不是占位省略可自创——是「逐字搬移」指令；执行者打开 intent.go 现 Classify 343-458 行整段复制进 classifyTail，机械替换 trace 引用即可。）

7）Classify 重组为编排（替换现 231-459 行整个方法体）：

```go
func (r *IntentRouter) Classify(ctx context.Context, input string, history ...string) Decision {
	lower := strings.ToLower(input)
	var trace []TraceNode
	en := r.enabled()
	wpKw, kwSlots := r.wantPlanScan(lower)
	if d, ok := r.classifyHard(lower, en, &trace); ok {
		d.Trace = trace
		return d
	}
	if d, ok := r.classifyDisambigMerged(lower, en, wpKw, kwSlots, &trace); ok {
		return d
	}
	if d, ok := r.classifyP0Layer(lower, en, kwSlots, &trace); ok {
		d.Trace = trace
		return d
	}
	return r.classifyTail(ctx, input, lower, en, kwSlots, &trace, history...)
}
```

注意原方法头注释（决策链说明、ctx/history 语义）保留在 Classify 上。

- [ ] **Step 2: 回归现有测试**

Run: `go build ./... && go test ./internal/engine/scheduler/... 2>&1 | tail -5`
Expected: 全部 PASS（行为零变化；若任何用例失败，说明搬移引入了语义差异——修搬运，不改断言）

- [ ] **Step 3: 提交**

```bash
git add internal/engine/scheduler/intent.go
git commit -m "refactor(intent): Classify 拆层函数（hard/p0/disambig/tail）——为粘性路径复用做准备，判定语义与留痕零变化"
```

---

### Task 3: ClassifyPinned 粘性路径 + 单测

**Files:**
- Modify: `internal/engine/scheduler/intent.go`（新增 ClassifyPinned/classifyPinnedLayer；Decision.Source 注释补 pinned 枚举）
- Test: `internal/engine/scheduler/intent_pinned_test.go`（新建）

**Interfaces:**
- Consumes: Task 2 全部层函数
- Produces: `func (r *IntentRouter) ClassifyPinned(ctx context.Context, input, pinned string, history ...string) Decision`（Task 4 消费）

- [ ] **Step 1: 写失败测试**

新建 `internal/engine/scheduler/intent_pinned_test.go`（真实 seed 路由表、确定性模式，同 intent_test.go 的 testRouter 模式——该 helper 在同包测试里可直接复用）：

```go
package scheduler_test

import (
	"context"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
)

// traceLayers 抽取决策树层序列（断言辅助）。
func traceLayers(d scheduler.Decision) []string {
	out := make([]string, 0, len(d.Trace))
	for _, n := range d.Trace {
		out = append(out, n.Layer)
	}
	return out
}

func hasLayer(d scheduler.Decision, layer string) bool {
	for _, l := range traceLayers(d) {
		if l == layer {
			return true
		}
	}
	return false
}

// 粘性直派：无任何路由词的追问直接派绑定专家，零选路层（无 llm/keyword/fallback）。
func TestClassifyPinnedDirectDispatch(t *testing.T) {
	r := testRouter(t)
	d := r.ClassifyPinned(context.Background(), "继续深入看看", "specialists/security-assistant")
	if d.Target != "specialists/security-assistant" || d.Source != "pinned" {
		t.Fatalf("want pinned 直派 security-assistant, got target=%s source=%s", d.Target, d.Source)
	}
	if !d.Trace[len(d.Trace)-1].Winner {
		t.Fatal("pinned 节点应为唯一 winner")
	}
	for _, l := range []string{"llm", "keyword", "fallback"} {
		if hasLayer(d, l) {
			t.Fatalf("直派不应出现选路层 %s, trace=%v", l, traceLayers(d))
		}
	}
}

// 出域改派：绑定 security-assistant 后输入命中巡检词 → 粘性失效，全量链派 system-patrol。
func TestClassifyPinnedExitDomain(t *testing.T) {
	r := testRouter(t)
	d := r.ClassifyPinned(context.Background(), "帮我做一次全面巡检", "specialists/security-assistant")
	if d.Target != "workflow/system-patrol" {
		t.Fatalf("出域后应改派 system-patrol, got %s", d.Target)
	}
	if !hasLayer(d, "pinned") {
		t.Fatal("出域应留 pinned 层痕迹")
	}
}

// 硬规则先于粘性：绑定巡检后下达处置指令 → keyword-hard 照常命中（粘性不吞硬规则）。
func TestClassifyPinnedHardRuleBeatsPin(t *testing.T) {
	r := testRouter(t)
	d := r.ClassifyPinned(context.Background(), "把占内存最高的进程 kill 掉", "workflow/system-patrol")
	if d.Source != "keyword-hard" {
		t.Fatalf("kill 处置意图应走硬规则, got source=%s target=%s", d.Source, d.Target)
	}
}

// P0 红线先于粘性：绑定巡检后出现安全词 → P0 守门派 security-assistant。
func TestClassifyPinnedP0BeatsPin(t *testing.T) {
	r := testRouter(t)
	d := r.ClassifyPinned(context.Background(), "服务器疑似被入侵了", "workflow/system-patrol")
	if d.Target != "specialists/security-assistant" || !hasLayer(d, "p0") {
		t.Fatalf("安全词应走 P0 守门, got target=%s trace=%v", d.Target, traceLayers(d))
	}
}

// 绑定专家被停用 → 降级全量链（无词命中的输入落自答，不报错）。
func TestClassifyPinnedDisabledFallback(t *testing.T) {
	r := testRouter(t)
	if err := r.SetPlug(&agents.Plugboard{}); err != nil { // 空视图=全禁
		t.Skip("SetPlug 空视图语义不符，跳过（以 e2e 停用场景为准）")
	}
	d := r.ClassifyPinned(context.Background(), "继续深入看看", "specialists/security-assistant")
	if d.Target != scheduler.TargetSelf {
		t.Fatalf("绑定专家停用应降级全量链落自答, got %s", d.Target)
	}
	if !hasLayer(d, "pinned") {
		t.Fatal("停用降级应留 pinned 层痕迹")
	}
}
```

（执行者注：`Plugboard{}` 零值语义以 `internal/agents/plugboard.go` 实际为准——若零值=全启用，则改为构造仅含 `{slug:false}` 的视图或删除该用例交给 e2e；断言意图是「en(pinned)=false 时落 self 且留 pinned 痕」。`agents` import 相应补。）

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/engine/scheduler/ -run TestClassifyPinned -v`
Expected: FAIL（ClassifyPinned undefined）

- [ ] **Step 3: 实现**

`intent.go` 在 Classify 之后新增（Decision.Source 字段注释的枚举列表补 `|pinned`）：

```go
// ClassifyPinned 粘性会话的分类入口（专家粘性会话，spec 2026-09-13-expert-pinned-session §2）：
// 硬规则 → P0 红线（安全面不因粘性绕过）→ 粘性判定（出域词表检查）→ 出域/降级时接
// 消歧 + 选路尾段。与全量链的差异仅两处：P0 先于消歧（守门更早更严，仅粘性路径）、
// 域内输入直派绑定专家（跳过消歧/LLM/关键词/症状，本轮零选路调用）。pinned 空=全量链。
func (r *IntentRouter) ClassifyPinned(ctx context.Context, input, pinned string, history ...string) Decision {
	if strings.TrimSpace(pinned) == "" {
		return r.Classify(ctx, input, history...)
	}
	lower := strings.ToLower(input)
	var trace []TraceNode
	en := r.enabled()
	wpKw, kwSlots := r.wantPlanScan(lower)
	if d, ok := r.classifyHard(lower, en, &trace); ok {
		d.Trace = trace
		return d
	}
	if d, ok := r.classifyP0Layer(lower, en, kwSlots, &trace); ok {
		d.Trace = trace
		return d
	}
	if d, ok := r.classifyPinnedLayer(lower, pinned, en, kwSlots, &trace); ok {
		d.Trace = trace
		return d
	}
	if d, ok := r.classifyDisambigMerged(lower, en, wpKw, kwSlots, &trace); ok {
		return d
	}
	return r.classifyTail(ctx, input, lower, en, kwSlots, &trace, history...)
}

// classifyPinnedLayer 粘性直派判定：绑定专家被禁 → 降级全量链（不报错——停用/reload
// 窗口的韧性路径）；输入命中其他专家（非 P0——红线已在先；非绑定专家自身）的
// route_keywords → 粘性失效出域（want_plan 词/symptoms 泛词不作出域判据——前者跨域
// 共现，后者太宽，会把「检查」类追问全部打出域）；否则直派。
// Priority 用 P1 占位：粘性直派不参与优先级比较，仅决策树展示用。
func (r *IntentRouter) classifyPinnedLayer(lower, pinned string, en func(string) bool,
	kwSlots Slots, trace *[]TraceNode) (Decision, bool) {
	if !en(pinned) {
		*trace = append(*trace, TraceNode{Layer: "pinned", Label: "粘性直派（" + pinned + "）",
			Detail: "绑定专家已停用，降级全量路由"})
		return Decision{}, false
	}
	for _, e := range r.table.Entries() {
		if e.Slug == pinned || e.RoutePriority == "P0" || !en(e.Slug) {
			continue
		}
		for _, kw := range e.RouteKeywords {
			if agents.KeywordHit(lower, kw) {
				*trace = append(*trace, TraceNode{Layer: "pinned", Label: "粘性出域「" + kw + "」→ " + e.Slug,
					Hit: true, Target: e.Slug,
					Detail: "命中 " + e.Slug + " 的路由词（" + e.RoutePriority + "），粘性失效接全量链"})
				return Decision{}, false
			}
		}
	}
	*trace = append(*trace, TraceNode{Layer: "pinned", Label: "粘性直派 → " + pinned,
		Hit: true, Winner: true, Target: pinned,
		Detail: "会话绑定专家，跳过消歧/LLM/关键词/症状选路面"})
	return Decision{Priority: "P1", Target: pinned, WantPlan: kwSlots.PlanTrue(), Slots: kwSlots,
		Reason: "会话绑定专家粘性直派（零选路调用）", Source: "pinned"}, true
}
```

- [ ] **Step 4: 跑测试确认通过**

Run: `go test ./internal/engine/scheduler/ -v 2>&1 | tail -8`
Expected: 新增 5 用例 PASS + 既有全绿

- [ ] **Step 5: 提交**

```bash
git add internal/engine/scheduler/intent.go internal/engine/scheduler/intent_pinned_test.go
git commit -m "feat(intent): ClassifyPinned 粘性路径——硬规则/P0 不绕过、出域词表改派、停用降级，决策树 pinned 层留痕"
```

---

### Task 4: HandleTask 接线——粘性调用 + 锚点回写

**Files:**
- Modify: `internal/engine/scheduler/scheduler.go`（HandleTask ~225-252 分类段；新增 classifyFor/updatePinned）
- Test: `internal/engine/scheduler/scheduler_pinned_test.go`（新建，仅覆盖 updatePinned 纯逻辑）

**Interfaces:**
- Consumes: `ClassifyPinned`（Task 3）、`repo.SetSessionPinned`（Task 1）
- Produces: 粘性锚点全生命周期（首轮自动粘 / 出域改绑 / clarify 消解回绑 / 非专家清空）

- [ ] **Step 1: 写失败测试**

新建 `internal/engine/scheduler/scheduler_pinned_test.go`：

```go
package scheduler

import (
	"context"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// updatePinned 锚点回写语义：真专家绑定/改绑、self/websearch 清空、clarify 轮不动、无变化不写。
func TestUpdatePinned(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Session{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	sess := &model.Session{SessionID: "s1", PinnedExpert: "specialists/security-assistant"}
	if err := db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	s := &Scheduler{}

	cases := []struct {
		name string
		dec  Decision
		want string
	}{
		{"出域改绑真专家", Decision{Target: "workflow/system-patrol"}, "workflow/system-patrol"},
		{"落概念自答清空", Decision{Target: TargetSelf}, ""},
		{"落 websearch 清空", Decision{Target: TargetWebSearch}, ""},
		{"clarify 反问轮不动", Decision{Target: TargetSelf, Action: "clarify"}, "specialists/security-assistant"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_ = db.Model(&model.Session{}).Where("session_id = ?", "s1").
				Update("pinned_expert", "specialists/security-assistant").Error
			s.updatePinned(ctx, db, sess, tc.dec)
			var got model.Session
			_ = db.Where("session_id = ?", "s1").First(&got).Error
			if got.PinnedExpert != tc.want {
				t.Fatalf("want %q got %q", tc.want, got.PinnedExpert)
			}
		})
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/engine/scheduler/ -run TestUpdatePinned -v`
Expected: FAIL（updatePinned undefined）

- [ ] **Step 3: 实现**

`scheduler.go` HandleTask 分类段（现 225-252 行）改造：

1）两处 `dec = s.d().Intent.Classify(ctx, input, history)`（clarify 未命中分支 245 行与无挂起分支 251 行）均替换为 `dec = s.classifyFor(ctx, sess, input, history)`。

2）在 `payload := map[string]any{...}`（intent_routed 组装，~253 行）之前插入锚点回写：

```go
	// 粘性锚点回写（专家粘性会话）：真专家落点绑定/改绑；self/websearch 清空；
	// clarify 反问轮不动（下一轮消解后按落点回写——updatePinned 统一裁决）。
	// 首轮自动粘由此生效：存量会话首轮路由出专家落点后即获得锚点。
	s.updatePinned(ctx, db, sess, dec)
```

3）新增两个私有方法（放 HandleTask 之后）：

```go
// classifyFor 会话感知分类：绑定专家的会话走粘性路径（硬规则→P0→粘性判定→出域全量链），
// 其余（含锚点为空白格）走全量决策链。clarify 挂起的衔接在本方法之前已处理（其确定性
// 直派优先于粘性，语义同 spec §2 层序）。
func (s *Scheduler) classifyFor(ctx context.Context, sess *model.Session, input string, history []string) Decision {
	if pinned := strings.TrimSpace(sess.PinnedExpert); pinned != "" {
		return s.d().Intent.ClassifyPinned(ctx, input, pinned, history)
	}
	return s.d().Intent.Classify(ctx, input, history)
}

// updatePinned 粘性锚点回写裁决：真专家 slug（非 self/websearch/clarify 反问轮）→ 绑定；
// 其余清空；与现值相同不写库。失败仅告警——锚点是优化不丢功能，下轮大不了重路由。
func (s *Scheduler) updatePinned(ctx context.Context, db *gorm.DB, sess *model.Session, dec Decision) {
	if dec.Action == "clarify" {
		return // 反问本身不改话题归属；下一轮消解落点经本方法自然回绑
	}
	target := ""
	if dec.Target != TargetSelf && dec.Target != TargetWebSearch {
		target = dec.Target
	}
	if target == strings.TrimSpace(sess.PinnedExpert) {
		return
	}
	if err := repo.SetSessionPinned(ctx, db, sess.SessionID, target); err != nil {
		s.logf("session=%s 粘性锚点回写失败: %v", sess.SessionID, err)
	}
}
```

（说明：clarify 消解分支（dec.Target=消解 slug、无 Action）走到 updatePinned 时自然回绑，无需单独代码——plug-disabled 消解分支 dec.Target=TargetSelf 同样自然清空，语义正确。）

- [ ] **Step 4: 跑测试确认通过 + 全包回归**

Run: `go test ./internal/engine/scheduler/ 2>&1 | tail -3`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add internal/engine/scheduler/scheduler.go internal/engine/scheduler/scheduler_pinned_test.go
git commit -m "feat(scheduler): HandleTask 接入粘性路径——classifyFor 分流 + updatePinned 锚点回写（首轮自动粘/出域改绑/clarify 回绑）"
```

---

### Task 5: 自动化面——ExpertSlug 校验/触发透传/建议草稿

**Files:**
- Modify: `internal/service/automation_svc.go`（Create/Update 校验；默认 sessionCreator 签名）
- Modify: `internal/service/automation_runner.go`（fireSession 透传 + 停用降级）
- Modify: `internal/service/automation_suggest.go`（建议草稿带 expert_slug）
- Test: `internal/service/automation_svc_test.go` 既有假实现随签名更新 + 新用例

**Interfaces:**
- Consumes: `SessionSvc.Create(+expertSlug)`、`SessionSvc.ValidateExpertSlug`（Task 1）
- Produces: `sessionCreator func(ctx, entry, input, host, expertSlug string)`（handler 侧不直接消费；Task 6 修 biz handler 的 Sessions.Create 调用）

- [ ] **Step 1: 写失败测试**

`automation_svc_test.go` 追加（沿用文件内既有 svc 构造夹具；sessionCreator 假实现捕获实参）：

```go
// 绑定专家触发透传 + 停用降级：可用 slug 原样透传；停用 slug 触发时置空（自动路由）不 fail 整拍。
func (f *fixture) TestFireSessionExpertSlug(t *testing.T) { ... }
```

（执行者注：打开该测试文件，按其中真实夹具名/构造函数落地——捕获版假实现形态：

```go
	var gotSlug string
	svc.SetSessionCreator(func(ctx context.Context, entry, input, host, expertSlug string) (*model.Session, error) {
		gotSlug = expertSlug
		return &model.Session{}, nil
	})
```

若现夹具用字段注入而非 setter，则同步加 `setSessionCreatorForTest`。断言两组：`a.ExpertSlug="specialists/security-assistant"` 触发后 `gotSlug` 同值；将 ValidateExpertSlug 置停用（或注入返回 error 的校验缝）后触发 `gotSlug==""`。ValidateExpertSlug 依赖装配——给 AutomationSvc 加测试缝 `validateExpert func(string) error`（生产= s.sessions.ValidateExpertSlug），测试注入假校验即可。）

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/service/ -run TestFireSessionExpertSlug -v`
Expected: FAIL（编译错误：sessionCreator 签名）

- [ ] **Step 3: 实现**

`automation_svc.go`：

1）sessionCreator 字段与默认实现扩参：

```go
	sessionCreator func(ctx context.Context, entry, input, host, expertSlug string) (*model.Session, error)
```

```go
		sessionCreator: func(ctx context.Context, entry, input, host, expertSlug string) (*model.Session, error) {
			return sessions.Create(ctx, entry, input, host, expertSlug)
		},
```

2）新增校验缝与注入（NewAutomationSvc 内默认 `validateExpert: sessions.ValidateExpertSlug`）：

```go
	// validateExpert 绑定专家校验缝（生产=SessionSvc.ValidateExpertSlug；测试注入假校验）。
	validateExpert func(string) error
```

```go
// SetValidateExpert 注入绑定专家校验缝（测试用）。
func (s *AutomationSvc) SetValidateExpert(fn func(string) error) { s.validateExpert = fn }
```

3）Create 在 `normalizeSpec` 之后加：

```go
	if a.ExpertSlug != "" {
		a.ExpertSlug = strings.TrimSpace(a.ExpertSlug)
		if err := s.validateExpert(a.ExpertSlug); err != nil {
			return nil, err
		}
	}
```

4）Update 在 `if in.Host != ""` 块之后加（同 host 约定：只覆盖不清空）：

```go
	if in.ExpertSlug != "" {
		// 绑定专家覆盖：只校验请求携带值——存量值不复查（专家后停用不该卡死普通编辑）。
		if err := s.validateExpert(strings.TrimSpace(in.ExpertSlug)); err != nil {
			return nil, err
		}
		a.ExpertSlug = strings.TrimSpace(in.ExpertSlug) // MVP：同 host 只支持覆盖不支持清空（清空=删除重建）
	}
```

`automation_runner.go` fireSession 改为：

```go
func (s *AutomationSvc) fireSession(ctx context.Context, a *model.Automation) (*model.Session, error) {
	slug := strings.TrimSpace(a.ExpertSlug)
	if slug != "" && s.validateExpert(slug) != nil {
		// 绑定专家停用后到点触发：降级自动路由，不 fail 整拍——排期任务韧性优先，
		// 与粘性路径的停用降级同语义（会话层由锚点直派前查 Plugboard 兜底）。
		s.warnf("自动化 %s 绑定专家 %s 不可用，本次触发降级自动路由", a.ID, slug)
		slug = ""
	}
	return s.sessionCreator(ctx, a.Entry, a.Input, a.Host, slug)
}
```

（若该文件未 import strings 则补。）

`automation_suggest.go` draft 组装处（`draft := map[string]any{...}`）追加：

```go
	if pinned := strings.TrimSpace(sess.PinnedExpert); pinned != "" {
		draft["expert_slug"] = pinned // 巡检会话绑定的执行专家随建议带入规则（抽屉可改）
	}
```

- [ ] **Step 4: 跑测试确认通过**

Run: `go build ./... && go test ./internal/service/ 2>&1 | tail -3`
Expected: PASS（biz handler 的 Sessions.Create 调用此时仍会编译失败——handler 属 Task 6；若阻塞 build，先在 `biz/handler/bianque/bianque_api.go:71` 补第 4 实参 `req.ExpertSlug`（IDL 字段 Task 6 才生成，临时传 `""`，Task 6 换真值）。）

- [ ] **Step 5: 提交**

```bash
git add internal/service/automation_svc.go internal/service/automation_runner.go internal/service/automation_suggest.go internal/service/automation_svc_test.go
git commit -m "feat(automation): 任务绑定执行专家——创建/更新校验缝、到点触发透传（停用降级自动路由）、FR-11 建议草稿携带锚点"
```

---

### Task 6: IDL 字段 + hz 重生成 + handler/views 接线

**Files:**
- Modify: `idl/session.thrift`（CreateSessionReq +SessionView）
- Modify: `idl/automation.thrift`（AutomationSpecReq/UpdateAutomationReq/AutomationView）
- Regenerate: `biz/model/session/`、`biz/model/automation/`（make idl-gen）
- Modify: `biz/handler/bianque/bianque_api.go`（CreateSession ~71 行；CreateAutomation/UpdateAutomation 映射处）
- Modify: `biz/handler/bianque/views.go`（toSessionView ~16 行、toAutomationView ~163 行）

**Interfaces:**
- Consumes: Task 1/5 服务层签名
- Produces: HTTP 契约 `expert_slug`（建会话/建/改自动化请求）、`pinned_expert`（会话视图）、`expert_slug`（自动化视图）

- [ ] **Step 1: 改 IDL**

`idl/session.thrift` CreateSessionReq 加：

```thrift
    4: string expert_slug         (api.json="expert_slug")  // 显式绑定执行专家；空=自动路由
```

SessionView 尾部加：

```thrift
    15: string pinned_expert      (api.json="pinned_expert") // 粘性锚点（绑定专家；空=自动路由）
```

`idl/automation.thrift` AutomationSpecReq 加 `10: string expert_slug (api.json="expert_slug")`（注释：绑定执行专家；空=按 entry 自动路由）；UpdateAutomationReq 加 `11: string expert_slug (api.json="expert_slug")`；AutomationView 加 `20: string expert_slug (api.json="expert_slug")`。

- [ ] **Step 2: 重生成**

Run: `make idl-gen`
Expected: `biz/model/session/`、`biz/model/automation/` 出现新字段；无新端点（register.go 不动）

- [ ] **Step 3: handler/views 接线**

`bianque_api.go` CreateSession：

```go
	sess, err := deps.Sessions.Create(ctx, req.Entry, req.Input, req.Host, req.ExpertSlug)
```

CreateAutomation/UpdateAutomation 中 `model.Automation{...}` / 更新映射处补 `ExpertSlug: req.ExpertSlug`（按现有字段映射模式）。

`views.go` toSessionView 补 `PinnedExpert: s.PinnedExpert,`；toAutomationView 补 `ExpertSlug: a.ExpertSlug,`。

- [ ] **Step 4: 编译 + 既有测试**

Run: `go build ./... && go test ./internal/... ./biz/... 2>&1 | tail -5`
Expected: 全部 PASS

- [ ] **Step 5: 提交**

```bash
git add idl/session.thrift idl/automation.thrift biz/model/session biz/model/automation biz/handler/bianque/bianque_api.go biz/handler/bianque/views.go
git commit -m "feat(idl): 会话/自动化域契约加 expert_slug 与 pinned_expert——hz 重生成 + handler/views 透传"
```

---

### Task 7: 前端——类型/专家对话入口/会话徽章/自动化下拉/决策树

**Files:**
- Modify: `web/src/types/api.ts`（SessionView + AutomationView 类型；automation 类型若在 `web/src/types/api.ts` 或 automations.ts 内同步）
- Modify: `web/src/types/domain.ts`（RouteTraceNode 注释；AutomationSuggestDraft 类型若在此）
- Modify: `web/src/api/sessions.ts`（createSession 扩参）、`web/src/api/automations.ts`（类型透传）
- Modify: `web/src/components/session/CreateSessionModal.tsx`（可选绑定专家 prop）
- Modify: `web/src/components/experts/ExpertsView.tsx` + `ExpertCard.tsx`（「对话」入口）
- Modify: `web/src/components/session/SessionHeader.tsx`（绑定徽章）
- Modify: `web/src/components/automation/AutomationFormDrawer.tsx`（执行专家下拉 + 建议草稿预填）
- Modify: `web/src/components/timeline/IntentRouteCard.tsx`（LAYER_NAMES 加 pinned）

**Interfaces:**
- Consumes: Task 6 HTTP 契约
- Produces: `createSession(input, host, entry?, expertSlug?)`；`SessionView.pinned_expert`

- [ ] **Step 1: 类型与 API**

`web/src/types/api.ts` SessionView 尾部加 `pinned_expert?: string;`；AutomationView（grep 定位定义处）加 `expert_slug?: string;`。`web/src/types/domain.ts` RouteTraceNode 注释补 `pinned`；`AutomationSuggestDraft` 加 `expert_slug?: string;`。

`web/src/api/sessions.ts`：

```ts
export function createSession(
  input: string,
  host: string,
  entry = 'incident',
  expertSlug?: string,
): Promise<CreateSessionResult> {
  return post(`${BASE}/sessions`, { entry, input, host, expert_slug: expertSlug || undefined });
}
```

- [ ] **Step 2: 决策树 + 会话徽章**

`IntentRouteCard.tsx` LAYER_NAMES 加一行：`pinned: '粘性直派',`。

`SessionHeader.tsx` 元信息行（entry/host Tag 处）加：

```tsx
{session.pinned_expert && (
  <Tooltip title="会话绑定该专家：域内追问粘性直派，出域自动改派（决策树可见 pinned 层）">
    <Tag color="geekblue" style={{ marginRight: 0 }}>绑定 {session.pinned_expert.split('/').pop()}</Tag>
  </Tooltip>
)}
```

- [ ] **Step 3: 专家「对话」入口**

`CreateSessionModal.tsx` 加可选 prop `pinnedExpert?: string`；提交处 `createSession(input, host, entry, pinnedExpert)`；Modal 标题/说明在 pinnedExpert 存在时显示「将与 {slug} 专家对话（出域自动改派）」。

`ExpertCard.tsx` 卡片操作区（Switch 所在 extra 旁或底部）加「对话」按钮：

```tsx
<Button size="small" type="link" disabled={stopped}
  onClick={() => onChat?.(expert.slug)}>对话</Button>
```

（props 加 `onChat?: (slug: string) => void`；`ExpertsView.tsx` 传 `onChat={(slug) => setChatExpert(slug)}`，其内渲染 `<CreateSessionModal pinnedExpert={chatExpert} ... onCreated={(id) => { selectSession(id); setChatExpert(null); }} />`——selectSession 取自 `useSessionStore((s) => s.selectSession)`，创建成功后切到会话视图的导航沿用 CreateSessionModal 既有 onCreated 消费方式（先读其调用方现用法再落）。）

- [ ] **Step 4: 自动化表单执行专家下拉**

`AutomationFormDrawer.tsx`：

1）表单初值（`editing?.entry ?? draft?.entry ?? 'patrol'` 同段）加 `expert_slug: editing?.expert_slug ?? draft?.expert_slug ?? ''`；提交 payload 带 `expert_slug: v.expert_slug || undefined`。

2）entry 下拉之后加：

```tsx
<Form.Item name="expert_slug" label="执行专家（空 = 自动路由）">
  <Select
    allowClear
    placeholder="自动路由（按入口决策链选专家）"
    options={experts.filter((e) => e.enabled).map((e) => ({ label: `${e.name} (${e.slug})`, value: e.slug }))}
  />
</Form.Item>
```

experts 数据源：`useExpertsStore` 取名册（打开 `web/src/store/expertsStore.ts` 按其真实选择器用法落；若抽屉内无现成加载，则 `useEffect` 里调 `listExperts()` 存本地 state）。

- [ ] **Step 5: 构建与单测**

Run: `cd web && pnpm vitest run && pnpm build 2>&1 | tail -5`（或 `make console-build`）
Expected: 构建零错误；若 expertsStore/sessionStore 有类型断言测试同步更新

- [ ] **Step 6: 提交**

```bash
git add web/src/types/api.ts web/src/types/domain.ts web/src/api/sessions.ts web/src/api/automations.ts web/src/components/session/CreateSessionModal.tsx web/src/components/session/SessionHeader.tsx web/src/components/experts/ExpertsView.tsx web/src/components/experts/ExpertCard.tsx web/src/components/automation/AutomationFormDrawer.tsx web/src/components/timeline/IntentRouteCard.tsx
git commit -m "feat(console): 专家粘性会话前端——专家页对话入口、会话绑定徽章、自动化执行专家下拉、决策树粘性直派层"
```

---

### Task 8: e2e 场景 A35/A36 + 全量回归

**Files:**
- Modify: `scripts/e2e-acceptance.sh`（文件尾部追加两个场景）

**Interfaces:**
- Consumes: 全部前序任务；脚本既有 helpers：`say/pass/fail/wait_session/events`（sqlite3 断言）、`$BASE/$E2E_DATA` 变量

- [ ] **Step 1: 追加 A35 专家粘性会话**

（照文件尾部 A34 的排版：`say` + curl + python assert + pass/fail；POST 必带 `-H 'Content-Type: application/json'`。）

```bash
# A35 专家粘性会话（spec 2026-09-13-expert-pinned-session）：显式绑定 security-assistant
# 建会话 → 首轮 intent_routed source=pinned 直派 → 追问仍直派（零选路层）→ 出域词改派巡检。
say "A35: 专家粘性会话"
SID35=$(curl -s -m 5 -X POST "$BASE/api/v1/sessions" -H 'Content-Type: application/json' \
  -d '{"entry":"query","input":"检查本机SSH暴力破解风险","host":"localhost","expert_slug":"specialists/security-assistant"}' \
  | python3 -c 'import json,sys; print(json.load(sys.stdin)["data"]["session_id"])')
[ -n "$SID35" ] && pass "A35 显式绑定建会话" || fail "A35 建会话失败"
[ "$(wait_session "$SID35" 120)" = "succeeded" ] && pass "A35 首轮 succeeded" || fail "A35 首轮终态异常"
# 首轮直派断言（事件库断言：intent_routed source=pinned 且 target=security）
[ "$(events "$SID35" "type='intent_routed' AND json_extract(payload,'\$.source')='pinned'")" -ge 1 ] \
  && pass "A35 首轮粘性直派" || fail "A35 首轮未走粘性"
# 追问直派（无路由词输入）
curl -s -m 5 -X POST "$BASE/api/v1/sessions/$SID35/input" -H 'Content-Type: application/json' \
  -d '{"text":"继续深入看看"}' >/dev/null
[ "$(wait_session "$SID35" 120)" = "succeeded" ] && pass "A35 追问 succeeded" || fail "A35 追问终态异常"
PINNED_N=$(events "$SID35" "type='intent_routed' AND json_extract(payload,'\$.source')='pinned'")
[ "$PINNED_N" -ge 2 ] && pass "A35 追问仍直派（pinned×$PINNED_N）" || fail "A35 追问丢失粘性（pinned=$PINNED_N）"
# 出域改派（巡检词命中 patrol）
curl -s -m 5 -X POST "$BASE/api/v1/sessions/$SID35/input" -H 'Content-Type: application/json' \
  -d '{"text":"再帮我做一次全面巡检"}' >/dev/null
[ "$(wait_session "$SID35" 120)" = "succeeded" ] && pass "A35 出域轮 succeeded" || fail "A35 出域轮终态异常"
[ "$(events "$SID35" "type='intent_routed' AND json_extract(payload,'\$.target')='workflow/system-patrol'")" -ge 1 ] \
  && pass "A35 出域改派巡检" || fail "A35 出域未改派"
# 锚点已改绑（bq_session.pinned_expert=patrol）
[ "$(sqlite3 "$ROOT/$E2E_DATA/bianque.db" "SELECT pinned_expert FROM bq_session WHERE session_id='$SID35'")" = "workflow/system-patrol" ] \
  && pass "A35 锚点改绑巡检" || fail "A35 锚点未改绑"
# 未知 slug 必须 400
CODE35=$(curl -s -o /dev/null -w '%{http_code}' -m 5 -X POST "$BASE/api/v1/sessions" -H 'Content-Type: application/json' \
  -d '{"entry":"query","input":"x","host":"localhost","expert_slug":"specialists/not-exist"}')
[ "$CODE35" = "400" ] && pass "A35 未知专家 400" || fail "A35 未知专家未拒（HTTP $CODE35）"
```

- [ ] **Step 2: 追加 A36 自动化绑定专家**

```bash
# A36 自动化绑定专家（cron 绑定执行者）：建规则带 expert_slug → 立即触发 → 触发会话首轮直派。
say "A36: 自动化绑定执行专家"
AID36=$(curl -s -m 5 -X POST "$BASE/api/v1/automations" -H 'Content-Type: application/json' -H 'X-Operator: e2e' \
  -d '{"title":"A36 绑定专家巡检","trigger_type":"cron","cron_expr":"0 9 * * *","entry":"query","input":"检查本机SSH暴力破解风险","host":"localhost","expert_slug":"specialists/security-assistant"}' \
  | python3 -c 'import json,sys; print(json.load(sys.stdin)["data"]["automation"]["id"])')
[ -n "$AID36" ] && pass "A36 建规则" || fail "A36 建规则失败"
SID36=$(curl -s -m 5 -X POST "$BASE/api/v1/automations/$AID36/trigger" -H 'X-Operator: e2e' \
  | python3 -c 'import json,sys; print(json.load(sys.stdin)["data"]["session_id"])')
[ -n "$SID36" ] && pass "A36 立即触发" || fail "A36 触发失败"
[ "$(wait_session "$SID36" 120)" = "succeeded" ] && pass "A36 触发会话 succeeded" || fail "A36 触发会话终态异常"
[ "$(events "$SID36" "type='intent_routed' AND json_extract(payload,'\$.source')='pinned'")" -ge 1 ] \
  && pass "A36 触发会话首轮直派" || fail "A36 触发会话未直派"
curl -s -m 5 -X DELETE "$BASE/api/v1/automations/$AID36" -H 'X-Operator: e2e' >/dev/null
```

（执行者注：`X-Operator` 头、trigger/delete 端点路径、响应包裹层级（`data.`）以脚本内 A29/A30 自动化场景既有写法为准对齐——打开脚本 grep `automations` 后照抄既有调用形态，上例仅示意断言语义。）

- [ ] **Step 3: 全量 e2e**

Run: 后台跑全量（脚本自带端口隔离与 fresh data），等待完成后看汇总。
Expected: 含 A35/A36 在内全绿（基线 180 断 + 新增约 11 断）。

- [ ] **Step 4: 提交**

```bash
git add scripts/e2e-acceptance.sh
git commit -m "test(e2e): A35 专家粘性会话 + A36 自动化绑定执行专家——显式绑定/追问直派/出域改派/锚点改绑/未知 slug 400/触发直派"
```

---

### Task 9: mock 冒烟收尾

- [ ] **Step 1: 独立端口 mock 冒烟**

Run: 以 mockcheck 独立 env/端口/data 起服务（参考仓库既有 mockcheck 启动方式；8900 用户实例勿动），控制台建一条绑定 security-assistant 的会话，决策树应见「粘性直派」层；重启一次验证锚点持久（AutoMigrate 加列）。
Expected: 页面/决策树/徽章正常；6s+ health 等待（MCP 拉起慢）。

- [ ] **Step 2: 收尾报告**

汇总：提交清单、e2e 结果、冒烟截图要点、遗留（实弹 token 对比基线下降的量化留给用户实弹环境验证）。
