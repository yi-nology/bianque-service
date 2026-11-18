# 工作流自动化对标 ZCode——后端实施计划(批608+批609)

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 把 ZCode Automations 的调度语义层(scheduleRule 权威/cron 兼容展示/anchorAt/生命周期四态/run 台账 outcome)移植到扁鹊 automation 域,并补会话侧 Cron 五工具,存量 cron-only 规则行为逐字不变。

**Architecture:** schedule_rule.go 纯函数族(校验+下次触发计算+兼容 cron 生成)落在 `internal/service/automation`;调度桥(链式续约)只换「下一拍计算」这一个函数;status 单源、Enabled 写通兼容;Cron 工具走 platform 内置工具注册表(run.go 组合根装配,CronPort 窄接口,engine 不依赖 service)。

**Tech Stack:** Go 1.27(gorm/AutoMigrate 加列)、oekit cron(仅兼容展示与存量回退)、eino InferTool、thrift IDL(`make idl-gen && make ts-gen` 成对)。

**Spec:** `docs/superpowers/specs/2026-11-19-workflow-automation-zcode-design.md` §4(批1)、§5(批2)。

## Global Constraints

- 一切 go build/test 带 `CGO_ENABLED=0`(macOS SDK/CLT linker 不兼容)。
- `web/src/types/api/` 是 IDL 生成件禁手编;改 IDL 必须 `make idl-gen && make ts-gen` 成对跑。
- 改 web/ 后 `make console-build` 与 go build 成对(embed 进二进制)。
- 提交只 `git add <具体路径>`,不提交并行会话在制品(`.mavis/`、`ossync` 未跟踪件不碰)。
- 依赖方向红线:engine 不依赖 service;model 零内部导入。
- 存量兼容硬约束:ScheduleRule 为空的存量规则,调度行为与今日逐字一致(回退 cron 解析)。
- 门禁:`make architecture-check`(新文件同模块无新依赖边,预期绿)。

---

## 批608 任务分解

### Task 1: ScheduleRule 领域类型与纯函数

**Files:**
- Create: `internal/service/automation/schedule_rule.go`
- Test: `internal/service/automation/schedule_rule_test.go`

**Interfaces(Produces,后续任务消费):**
```go
type ScheduleRule struct {
    Unit        string `json:"unit"`         // minute|hourly|daily|weekly|monthly|yearly
    Interval    int    `json:"interval"`     // 1..200
    Hour        int    `json:"hour"`         // 0..23(daily/weekly/monthly/yearly 必填)
    Minute      int    `json:"minute"`       // 0..59
    AnchorAt    int64  `json:"anchor_at"`    // Unix 秒;minute/hourly 锚点语义
    Weekdays    []int  `json:"weekdays,omitempty"`  // 0=周日..6=周六(weekly 必填)
    MonthDays   []int  `json:"month_days,omitempty"` // 1..31(monthly+date 模式必填)
    Months      []int  `json:"months,omitempty"`     // 1..12(yearly 必填)
    MonthlyMode string `json:"monthly_mode,omitempty"` // 空|date(v1 只支持 date)
}
func ParseScheduleRule(s string) (*ScheduleRule, error)          // JSON 解析+Validate,非法整体拒绝
func (r *ScheduleRule) Validate() error                          // 单位/interval 1..200/时间域/必需字段
func (r *ScheduleRule) NextAfter(from time.Time) (time.Time, error) // 权威下次触发;搜索上限 4096 步
func (r *ScheduleRule) CompatCron() string                       // 兼容展示 cron(调度不认它)
func (r *ScheduleRule) HumanSummary() string                     // 中文摘要(前端卡片/列表明示)
```

- [ ] **Step 1: 写失败测试**(表驱动,锚点语义是灵魂):每10分钟锚点 11:46→首拍 11:56→12:06;每61分钟(cron 表达不了的形态);每天 09:00;每周一/五 09:30;每月 1/15 日 09:00 interval=29(CompatCron=`0 9 1,15 * *` 固定 month=*,不编码 interval);每年 3 月 1 日;非法:unit 空/interval 0/interval 201/hour 24/weekly 缺 weekdays/monthly 缺 month_days/monthly_mode=weekday(v1 拒)/minute 单位带 weekdays;NextAfter 4096 步内无解返回 error。
- [ ] **Step 2:** `CGO_ENABLED=0 go test ./internal/service/automation/ -run TestScheduleRule` → FAIL(文件不存在)。
- [ ] **Step 3: 实现 schedule_rule.go。**要点:minute/hourly 从 `AnchorAt` 步进 `Interval×单位时长`,**从 from 起第一个严格大于 from 的步进点**(锚点推进不漂移);daily/weekly/monthly/yearly 用本地日历时刻遍历候选(月度遍历月份,日期不存在跳过如 2 月 31);MonthlyMode 只认 `""|"date"`;全部时间计算用 `time.Local`(与 cron 语义同域)。JSON 解析失败/Validate 失败返回 `ekiterrors.NewBadRequestError`(带字段名)。
- [ ] **Step 4:** 同命令 → PASS。
- [ ] **Step 5:** `CGO_ENABLED=0 go build ./...` 绿 → `git add internal/service/automation/schedule_rule.go schedule_rule_test.go` + commit `feat(automation): 批608 scheduleRule 领域纯函数(权威调度/兼容cron/人话摘要)`。

### Task 2: model 扩列 + repo 状态迁移原语

**Files:**
- Modify: `internal/model/automation.go`(Automation 加 3 列、AutomationRun 加 1 列、状态词表常量)
- Modify: `internal/repo/repo_automation.go`(加 3 个 CAS 迁移函数)
- Test: `internal/repo/repo_automation_test.go`(追加用例)

**Interfaces:**
- Consumes: 现有 `repo.AdvanceAutomationNext/SetAutomationNext/CompleteAutomationIfAnchor`。
- Produces:
```go
// model
const (AutomationStatusActive="active"; AutomationStatusPaused="paused"; AutomationStatusCompleted="completed"; AutomationStatusFailed="failed")
// Automation 新列:ScheduleRule string `gorm:"type:text"`(JSON,空=存量 cron);LastError string `gorm:"size:512"`
// AutomationRun 新列:Outcome string `gorm:"size:16;index"`(空=未回写;succeeded|failed|needs_review)
// repo(全部带 CAS 谓词防复活):
func SetAutomationStatus(ctx, db, id, from, to string, clearNext bool) (bool, error) // UPDATE ... SET status=?,enabled=(to=="active")[,next_run_at=NULL] WHERE id=? AND status=?
func FailAutomationIfActive(ctx, db, id string, errMsg string) (bool, error)         // active→failed+last_error(写入前 TruncEllipsis 500)
func SetRunOutcomeBySession(ctx, db, sessionID, outcome string) (int64, error)       // 回写该会话名下 outcome 为空的 run 行
```

- [ ] **Step 1: 写失败测试**:SetAutomationStatus active→paused 成功且 enabled 写 false;paused→active 成功 enabled true 且 next_run_at 清空(from=completed 拒);FailAutomationIfActive 只对 active 生效;SetRunOutcomeBySession 只写 outcome 空的行,二次写不覆盖。
- [ ] **Step 2:** 跑 → FAIL。
- [ ] **Step 3: 实现。**`enabled = (to == AutomationStatusActive)` 写通——status 单源、Enabled 是兼容读面。模型注释互指(spec 纪律:配置段双主人须互指,此处 status/Enabled 同款)。
- [ ] **Step 4:** `CGO_ENABLED=0 go test ./internal/repo/ -run TestAutomation` → PASS(AutoMigrate 在 repo 测试基座自动加列,无需手写迁移)。
- [ ] **Step 5:** commit `feat(automation): 批608 model 扩列(schedule_rule/last_error/outcome)+ repo 四态 CAS 迁移原语`。

### Task 3: svc 语义升级(Create/Update/SetEnabled/调度桥)

**Files:**
- Modify: `internal/service/automation/automation_svc.go`(Create/Update/SetEnabled)
- Modify: `internal/service/automation/automation_spec.go`(normalizeSpec 校验 scheduleRule)
- Modify: `internal/service/automation/automation_runner.go`(scheduleNext 换 nextFireUnified)
- Test: `internal/service/automation/automation_svc_test.go`(追加)

**Interfaces:**
- Consumes: Task 1 `ParseScheduleRule/NextAfter/CompatCron`、Task 2 repo 原语。
- Produces:
```go
func nextFireUnified(a *model.Automation, from time.Time) (time.Time, error) // ScheduleRule 非空→rule.NextAfter;空→nextFireCron(存量逐字不变)
// SetEnabled 语义映射:enabled=false→pause(active→paused,清 next 锚点);enabled=true→resume(paused→active 重锚 now;failed→active 清 last_error;completed→409 明确错误"一次性/已达上限任务请复制重建")
// Create:入参带 schedule_rule JSON→ParseScheduleRule 校验→CronExpr=rule.CompatCron()(兼容展示单源)→首拍=rule.NextAfter(now)
// Update:trigger 面变更检测加 schedule_rule 字段;改排期=重算锚点(分钟/小时类 anchorAt=修改时刻)
```

- [ ] **Step 1: 写失败测试**:①Create 带 scheduleRule(每 61 分钟)成功,落库 CronExpr=兼容 cron、NextRunAt=now+61min;②SetEnabled(false)→paused+enabled false+next_run_at 空;SetEnabled(true)→active 重锚;completed 规则 SetEnabled(true)→409;③存量 cron-only 规则(无 schedule_rule)Create/触发/推进用例不改动断言原样通过(回归底线);④Update 改 schedule_rule 重锚且 anchorAt=修改时刻。
- [ ] **Step 2:** 跑 → FAIL。
- [ ] **Step 3: 实现。**normalizeSpec 加 scheduleRule 分支(校验失败整体拒绝);scheduleNext 的 `nextFireCron(a.CronExpr, firedAnchor)` 换 `nextFireUnified(a, firedAnchor)`(一处,链式续约/ArmAll/SweepDue 全走它);SetEnabled 重写为状态机映射(pause 用 SetAutomationStatus(from=active,clearNext=true);resume 用 SetAutomationStatus(from=paused/failed)+scheduleNext(fresh))。HandleFire 的 `!a.Enabled || a.Status != "active"` 判据不动(写通后双判据冗余但零成本)。
- [ ] **Step 4:** `CGO_ENABLED=0 go test ./internal/service/automation/` 全绿(含存量用例)。
- [ ] **Step 5:** commit `feat(automation): 批608 scheduleRule 接入 CRUD/调度桥 + 生命周期四态语义(enabled 端点映射 pause/resume/restart)`。

### Task 4: run 台账 outcome 回写(FR-12 顺势接线)

**Files:**
- Modify: `internal/service/automation/automation_svc.go`(notifyOutcome 内加一行回写)
- Test: 追加用例

**Interfaces:**
- Consumes: Task 2 `repo.SetRunOutcomeBySession`。
- Produces: run 行 outcome 面会话终态自动回写(succeeded/failed/needs_review),Runs() 透出。

- [ ] **Step 1: 失败测试**:模拟 notifyOutcome(session 终态 failed)→该 session 名下 run 行 outcome=failed;已写行不覆盖。
- [ ] **Step 2:** FAIL → **Step 3:** notifyOutcome 里在既有终态推送逻辑旁加 `repo.SetRunOutcomeBySession`(best-effort,失败 warn 不炸推送)。outcome 映射:session status succeeded→succeeded;needs_review→needs_review;其余→failed。
- [ ] **Step 4:** PASS → **Step 5:** commit `feat(automation): 批608 run 台账 outcome 回写(FR-12 终态面顺势接线)`。

### Task 5: IDL 扩展 + 生成件 + handler

**Files:**
- Modify: `idl/automation.thrift`(ScheduleRule struct + AutomationSpecReq/UpdateAutomationReq/AutomationView/AutomationRunView 新字段)
- Modify: `biz/handler/bianque/bianque_api.go`(automation handler 段透传 schedule_rule)
- 生成: `make idl-gen && make ts-gen`

**Interfaces:**
```thrift
struct ScheduleRule {
    1: string unit (api.json="unit"); 2: i64 interval (api.json="interval")
    3: i64 hour (api.json="hour"); 4: i64 minute (api.json="minute"); 5: i64 anchor_at (api.json="anchor_at")
    6: list<i64> weekdays (api.json="weekdays"); 7: list<i64> month_days (api.json="month_days")
    8: list<i64> months (api.json="months"); 9: string monthly_mode (api.json="monthly_mode")
}
// AutomationSpecReq/UpdateAutomationReq: optional ScheduleRule schedule_rule (api.json="schedule_rule")
// AutomationView: 24: optional ScheduleRule schedule_rule; 25: string last_error; status 注释扩四态
// AutomationRunView: 9: string outcome
```

- [ ] **Step 1:** 改 IDL → `make idl-gen && make ts-gen`(契约测试会红在 handler 未透传)。
- [ ] **Step 2:** handler:AutomationSpecReq→model.Automation 的组装处加 schedule_rule JSON 序列化(嵌套 struct→`json.Marshal` 存 text 列;View 反向 `ParseScheduleRule` 失败时透出空+warn,不让坏数据炸列表)。
- [ ] **Step 3:** `CGO_ENABLED=0 go test ./biz/... ./internal/service/automation/` 绿(ts 契约测试同步绿)。
- [ ] **Step 4:** `make console-build`(生成件进 embed 前置)+ `CGO_ENABLED=0 go build ./...` 成对。
- [ ] **Step 5:** commit `feat(automation): 批608 IDL ScheduleRule/四态/outcome 透出 + handler 透传`。

### Task 6: 批608 收口

- [ ] `make architecture-check` 绿;`CGO_ENABLED=0 go test ./internal/... ./biz/...` 绿;BATCHES.md 批608 行改「已提交(<hash>)」。

---

## 批609 任务分解

### Task 7: CronPort 接口与五工具(engine/tools)

**Files:**
- Create: `internal/engine/tools/cron.go`
- Test: `internal/engine/tools/cron_test.go`

**Interfaces(Produces):**
```go
// CronPort 会话侧定时任务执行缝(组合根注入;tools 包不依赖 service——依赖方向红线)。
type CronCreateSpec struct{ Title, TriggerType, CronExpr, RunAt, Entry, Input, Host, Overlap, PolicyMode string; MaxRuns int }
type CronCreated struct{ AutomationID, Title, Status, NextRunAt string }
type CronUpdateSpec struct{ AutomationID, Title, Input, CronExpr string; MaxRuns int }
type CronSummary struct{ ID, Title, Status, TriggerType, CronExpr, NextRunAt, RunCount string/int... }
type CronPort interface {
    Create(ctx context.Context, spec CronCreateSpec) (CronCreated, error)
    List(ctx context.Context) ([]CronSummary, error)
    Update(ctx context.Context, spec CronUpdateSpec) error
    Delete(ctx context.Context, automationID string) error
    PauseSelf(ctx context.Context) error // 目标=ctx 会话 creator 反解的本轮 automationId
}
// 工具名(仓例 snake_case):cron_create / cron_list / cron_update / cron_delete / cron_pause_self
func NewCronTools(port CronPort) ([]tool.InvokableTool, error)
```
- 工具描述纪律:create 描述明示「创建即激活,到点将自动创建会话执行」+「达配额时不会自动清理,须人去工作流页处理」;pause_self 描述明示「仅暂停本次运行所属的定时任务(如目标达成后停轮),输入恒空」。
- 业务失败(配额/校验拒/防递归拒)走 `toolFailJSON`(errorAsObservation 语义——观察回喂 LLM 自纠,不冒泡);组合根装配缺席=toolFailJSON。

- [ ] **Step 1: 失败测试**(fake CronPort):五工具 schema 名与入参;配额错误→返回 JSON 观察含「上限」不含 panic;PauseSelf 空 creator→明确观察文本;port nil→「未装配」观察。
- [ ] **Step 2:** FAIL → **Step 3: 实现**(照 askuser.go 形态:InferTool+ctx 取 `mcpclient.MetaSessionID`;防递归判定**不在此层**——port 实现负责)。
- [ ] **Step 4:** `CGO_ENABLED=0 go test ./internal/engine/tools/` PASS → **Step 5:** commit。

### Task 8: 组合根 adapter(run.go 装配)

**Files:**
- Create: `internal/service/automation/cron_port.go`(AutomationSvc 侧 adapter 实现 CronPort)
- Modify: `run.go`(builtinRegistry 注册五工具)

**Interfaces:**
- Consumes: Task 7 `CronPort`;`repo.GetSession`(creator/team 反解);Task 2/3 svc 方法。
- Produces: adapter 语义——
  - 身份反解:sessionID→`repo.GetSession`→`Creator/TeamID/CreatedBy`;Viewer 从 `model.CreatorUser` 前缀剥出 sub 构造 `identity.Viewer{Identity: sub}`(webhook/automation/外部 creator 一律拒 mutation:「会话身份不可管理定时任务」)。
  - **防递归**:creator 前缀 `automation:`→Create/Update/Delete 拒(观察文本说明原因);**PauseSelf 恰相反:只在该前缀会话可用**,从 creator 剥出 automationID 调 SetEnabled(false)。
  - Create 落 TeamID=会话 TeamID;audit 事件 `automation_created` 载荷带 `via: "session_tool"`。
  - Update/Delete 走 svc 既有团队闸(IdentityTeamWriteAllowed 用反解 Viewer)。

- [ ] **Step 1: 失败测试**(automation 包):automation 会话 Create→拒;普通用户会话 Create→落库+via 留痕;PauseSelf 在 automation 会话→状态 paused;普通会话 PauseSelf→拒。
- [ ] **Step 2:** FAIL → **Step 3: 实现 adapter + run.go 装配**(注册进 `builtinRegistry`,与 memory_search 同款五键)。
- [ ] **Step 4:** `CGO_ENABLED=0 go test ./internal/service/automation/ ./internal/engine/tools/` + `CGO_ENABLED=0 go build ./...` 绿 → **Step 5:** commit `feat(tools): 批609 会话侧 Cron 五工具(platform 注册表+身份反解+防递归)`。

### Task 9: seed 授予 + 契约面

**Files:**
- Modify: `internal/agents/seed/_shared/generalist.yaml`、`knowledge-base.yaml`、`explore.yaml`(tools 加 `server: platform` allow 五名——若已有 platform 授予行则并入其 allow)

**Interfaces:**
- Consumes: `agents.ToolGrant`(server: platform + allow 按名解析)。
- Produces: 通用面专家(generalist/knowledge-base/explore)会话内可用五工具;专家包(hub)侧授予**本期不加**(hub 内容单源,挂账 hub 仓)。

- [ ] **Step 1:** 改三份 seed YAML(遵循既有 YAML 形态;`skills-lock.json` 若因 seed 文件计数变化报错,按锁文件既有纪律同步——packlint 只对「目录有锁没有」报计数警告,agent.yaml 改 tools 不动文件数,预期无锁变更)。
- [ ] **Step 2:** `CGO_ENABLED=0 go test ./internal/agents/...`(registry 加载校验:悬空 allow 引用会启动失败——**五工具名必须在 builtinRegistry 有键,否则 LoadExperts 校验红**;若 registry 校验平台工具名的机制不存在则跳过此断言,由 Task 8 注册保证)。
- [ ] **Step 3:** 收口:`make architecture-check` + 全量 `CGO_ENABLED=0 go test ./internal/... ./biz/...` 绿;BATCHES.md 批608/609 状态改已提交;commit `feat(agents): 批609 通用面专家授予 cron 五工具`。
