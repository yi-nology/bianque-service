# 诊断链 v2（workflow 模板）Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 把 v1 线性只读包声明链升级为可编排诊断链 v2：五类节点 DSL、DB 链模板 CRUD、引擎 v2 执行、三入口触发（手动/自动化/告警）、控制台管理页。

**Architecture:** custom 链模板存 `bq_chain_template`（spec=ChainDef JSON），启用时合成注册进引擎视图（Chains map + 合成 def），但不进路由表（可派发不可路由）；执行复用 runPackChain 尾巴（聚合→合议→治理闭环），节点循环升级为按 type 分派；审批节点整段复用 `Gate.Submit + AwaitDecision` 内联模式。

**Tech Stack:** Go + GORM(SQLite/PG)、hz + thrift IDL、React(zustand+antd)、bash e2e。

**Spec:** `docs/superpowers/specs/2026-09-18-chain-v2-workflow-design.md`

## Global Constraints

- 一期不做（spec §1）：并行子图/循环/嵌套条件/execute 节点/路由词表并入/告警 conf 路由表。
- custom 链 slug 固定 `workflow/custom/<name>`，`^workflow/custom/[a-z0-9-]+$`；扁平节点总数 ≤ 12。
- 链节点永不直接产生写操作；写操作只走链尾 planAndApprove。
- e2e 一律隔离端口跑（`BQ_E2E_PORT=8933 make e2e`），绝不动本机 8900 用户实例；e2e 脚本自带沙盘勿裸改。
- 前端只用 pnpm；`make idl-gen` 只增量追加 handler 方法体。
- git 一律按路径 add，禁 `git add -A`（工作树有用户 WIP）。
- 提交信息风格：`feat(chain): 批次二十四——...`（沿用仓内批次编号惯例，下一批次=二十四）。

---

### Task 1: DSL v2 类型与校验（agents 包）

**Files:**
- Create: `internal/agents/chain_v2.go`
- Modify: `internal/agents/packs.go`（ChainStep 增加字段）
- Test: `internal/agents/chain_v2_test.go`

**Interfaces:**
- Produces: `ChainStep` 新增字段（yaml tag 见下）；`func ValidateChainSteps(slug string, steps []ChainStep) []string`（返回问题清单，空=合法）；`const ChainNodeMax = 12`；`func FlattenChainSteps(steps []ChainStep) int`（含分支内的扁平节点数）。

- [ ] **Step 1: ChainStep 扩展字段（packs.go）**

```go
// ChainStep 链步骤（v2：节点五类 agent|tool|condition|approval|notify；缺省 agent 即 v1 线性链）。
type ChainStep struct {
	Type        string         `yaml:"type"`        // agent(缺省)|tool|condition|approval|notify
	Agent       string         `yaml:"agent"`       // agent 节点：叶子专家 slug（禁 engine 与 workflow/ 前缀）
	Instruction string         `yaml:"instruction"` // agent 节点：委派指令模板
	Tool        string         `yaml:"tool"`        // tool 节点：MCP 工具真名（只读面）
	Args        map[string]any `yaml:"args"`        // tool 节点：参数模板（值支持 {{input}}/{{host}}）
	When        *ChainWhen     `yaml:"when"`        // condition 节点：判定条件
	Then        []ChainStep    `yaml:"then"`        // condition 节点：命中分支（线性）
	Else        []ChainStep    `yaml:"else"`        // condition 节点：未命中分支（可省）
	Prompt      string         `yaml:"prompt"`      // approval 节点：闸门问语
	Message     string         `yaml:"message"`     // notify 节点：通知文案模板
}

// ChainWhen 条件判定域（判定对象=最近一份产出报告的节点；确定性代码判定，不赌 LLM）。
type ChainWhen struct {
	Field string `yaml:"field"` // confidence|has_exec_advice|keyword
	Op    string `yaml:"op"`    // eq|ne|in|contains
	Value any    `yaml:"value"` // 字符串 / []string / bool
}
```

- [ ] **Step 2: 写失败测试（chain_v2_test.go）**

覆盖：合法 v1 链（无 type）通过；五类节点各一合法通过；非法 type 拒绝；condition 嵌套 condition 拒绝；节点总数 13 拒绝、12 通过；agent 节点 workflow/ 前缀拒绝；approval 缺 prompt 拒绝；notify 缺 message 拒绝；tool 缺 tool 名拒绝；condition 缺 when/then 拒绝；非法 when.field/op 拒绝；route_priority 出现在 v2 spec（经 ValidateChainDef 拒）。

```go
func TestValidateChainSteps(t *testing.T) {
	ok := []ChainStep{{Agent: "specialists/io-analysis", Instruction: "x {{input}}"}}
	if probs := ValidateChainSteps("workflow/custom/a", ok); len(probs) != 0 { t.Fatalf("v1 兼容链被判非法: %v", probs) }
	nested := []ChainStep{{Type: "condition", When: &ChainWhen{Field: "confidence", Op: "eq", Value: "low"},
		Then: []ChainStep{{Type: "condition", When: &ChainWhen{Field: "keyword", Op: "contains", Value: []string{"x"}}, Then: []ChainStep{{}}}}}}
	if probs := ValidateChainSteps("workflow/custom/a", nested); len(probs) == 0 { t.Fatal("嵌套 condition 未被拒绝") }
	// ……其余用例同构，逐条断言 probs 非空且文案含关键线索（如 "嵌套"/"12"/"prompt"）
}
```

- [ ] **Step 3: 跑测试确认失败** → `go test ./internal/agents/ -run TestValidateChainSteps`（编译错：函数未定义）

- [ ] **Step 4: 实现 chain_v2.go**

```go
package agents

import (
	"fmt"
	"regexp"
)

const ChainNodeMax = 12

var customChainSlugRe = regexp.MustCompile(`^workflow/custom/[a-z0-9-]+$`)

func ValidCustomChainSlug(slug string) bool { return customChainSlugRe.MatchString(slug) }

func stepType(s ChainStep) string { if s.Type == "" { return "agent" }; return s.Type }

// FlattenChainSteps 扁平节点总数（含分支内）；嵌套由 Validate 拒绝，这里只计数。
func FlattenChainSteps(steps []ChainStep) int {
	n := 0
	for _, s := range steps {
		n++
		if stepType(s) == "condition" {
			n += FlattenChainSteps(s.Then) + FlattenChainSteps(s.Else)
		}
	}
	return n
}

// ValidateChainSteps v2 全量校验，返回问题清单（空=合法）。
func ValidateChainSteps(slug string, steps []ChainStep) []string {
	var probs []string
	var walk func(ss []ChainStep, inBranch bool)
	walk = func(ss []ChainStep, inBranch bool) {
		for i, s := range ss {
			at := fmt.Sprintf("steps[%d]", i)
			switch stepType(s) {
			case "agent":
				if s.Agent == "" { probs = append(probs, at+": agent 节点缺 agent") }
				if strings.HasPrefix(s.Agent, "workflow/") || s.Agent == "ops-scheduler" {
					probs = append(probs, at+": 链步骤只能是叶子专家（禁 engine/workflow/ 前缀）")
				}
				if s.Instruction == "" { probs = append(probs, at+": agent 节点缺 instruction") }
			case "tool":
				if s.Tool == "" { probs = append(probs, at+": tool 节点缺 tool") }
			case "condition":
				if inBranch { probs = append(probs, at+": 分支内禁嵌套 condition（分支深度只有一层）") }
				if s.When == nil { probs = append(probs, at+": condition 缺 when") } else if p := validateWhen(*s.When); p != "" {
					probs = append(probs, at+": "+p)
				}
				if len(s.Then) == 0 { probs = append(probs, at+": condition 缺 then") }
				walk(s.Then, true); walk(s.Else, true)
			case "approval":
				if s.Prompt == "" { probs = append(probs, at+": approval 缺 prompt") }
			case "notify":
				if s.Message == "" { probs = append(probs, at+": notify 缺 message") }
			default:
				probs = append(probs, fmt.Sprintf("%s: 非法节点类型 %q（agent|tool|condition|approval|notify）", at, s.Type))
			}
		}
	}
	walk(steps, false)
	if n := FlattenChainSteps(steps); n > ChainNodeMax {
		probs = append(probs, fmt.Sprintf("扁平节点总数 %d 超上限 %d", n, ChainNodeMax))
	}
	return probs
}

func validateWhen(w ChainWhen) string {
	switch w.Field {
	case "confidence":
		switch w.Op { case "eq", "ne", "in": default: return "confidence 只支持 eq/ne/in" }
	case "has_exec_advice":
		if w.Op != "eq" { return "has_exec_advice 只支持 eq" }
	case "keyword":
		if w.Op != "contains" { return "keyword 只支持 contains" }
	default:
		return fmt.Sprintf("非法 when.field %q（confidence|has_exec_advice|keyword）", w.Field)
	}
	return ""
}
```

packs.go 的 chain.yaml 校验段加一行：`probs := ValidateChainSteps(chain.Slug, chain.Steps)`（loadPack 里追加，原有校验保留——v1 语义收敛进 ValidateChainSteps 后原逐条校验可由其替代，但为最小 diff 先并存）。

- [ ] **Step 5: 跑测试通过 + `go build ./...`** → Commit: `feat(chain): 链 v2 DSL 五类节点与校验（agents 包，v1 兼容缺省 agent）`

### Task 2: 链模板模型 + repo

**Files:**
- Modify: `internal/model/models.go`（ChainTemplate 结构 + TableName + AutoMigrate 列表）
- Modify: `internal/repo/repo.go`（CRUD 函数）与 `internal/repo/open.go`（迁移注册）
- Test: `internal/repo/chain_template_test.go`

**Interfaces:**
- Produces: `model.ChainTemplate{ID, Slug, Name, Description, Spec []byte, Enabled bool, CreatedBy, CreatedAt, UpdatedAt}`（表 `bq_chain_template`，Slug 唯一索引）；repo 函数 `CreateChainTemplate/GetChainTemplate/ListChainTemplates/ListEnabledChainTemplates/UpdateChainTemplate/DeleteChainTemplate/SetChainTemplateEnabled/GetChainTemplateBySlug/CountChainAutomations(db, slug) int`。

- [ ] **Step 1: 模型（models.go，Automation 结构后追加）**

```go
// ChainTemplate 控制台自定义诊断链（spec 2026-09-18-chain-v2-workflow §5）。
// Spec 是 agents.ChainDef 的 JSON 形态；Enabled 即运行真值（启动装配以 DB 为准）。
type ChainTemplate struct {
	ID          string    `gorm:"type:varchar(26);primaryKey" json:"id"`
	Slug        string    `gorm:"type:varchar(128);uniqueIndex" json:"slug"`
	Name        string    `gorm:"type:varchar(128)" json:"name"`
	Description string    `gorm:"type:varchar(512)" json:"description"`
	Spec        []byte    `gorm:"type:text" json:"spec"`
	Enabled     bool      `json:"enabled"`
	CreatedBy   string    `gorm:"type:varchar(64)" json:"created_by"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func (ChainTemplate) TableName() string { return "bq_chain_template" }
```

open.go 的 AutoMigrate 列表追加 `&ChainTemplate{}`（照 Automation 现状位置）。

- [ ] **Step 2: 失败测试**（sqlite 内存库照 pg_smoke_test/recovery_test 现成夹具起库）：Create→Get 往返、Slug 冲突报错、ListEnabled 过滤、Update、SetEnabled、CountChainAutomations（插 automation 行 entry='chain' expert_slug=slug 计数）。

- [ ] **Step 3: 实现 repo 函数**（照 bq_automation 现有 repo 函数风格，全走 WithContext+条件写）→ 跑绿 → Commit: `feat(chain): bq_chain_template 模型与 repo`

### Task 3: ChainSvc 服务层（校验/编译/启停/运行）

**Files:**
- Create: `internal/service/chain_svc.go`
- Test: `internal/service/chain_svc_test.go`

**Interfaces:**
- Consumes: Task 1 `agents.ValidateChainSteps/ValidCustomChainSlug/ChainDef`；Task 2 repo 函数；`ExpertSvc` 的快照读（`s.store.Load()` 同款——实施时以 expert_svc.go:395-411 视图重建处为准注入回调）。
- Produces: `type ChainSvc struct`; 方法 `Create(ctx, slug, name, desc string, spec []byte, by string) (*model.ChainTemplate, error)`、`Update`、`Delete`、`SetEnabled(ctx, id string, enabled bool) ([]string, error)`（返回警告清单）、`List/Get`、`Run(ctx, id, input, host, by string) (*model.Session, error)`、`EnabledChainDefs() map[string]*agents.ChainDef`（启动装配与重建视图用：读 DB enabled 模板 → `yaml.Unmarshal` 成 ChainDef）、`ValidateSpec(spec []byte) (*agents.ChainDef, []string)`（解析+平台面校验：步骤专家已注册、tool 在已启用 MCP 面）。

关键实现点：
- Create/Update 统一走 `ValidateSpec`：slug 规则（`ValidCustomChainSlug`）+ `ValidateChainSteps` + 与包链/其他模板 slug 冲突检查（包链冲突查 `EnabledChainDefs` 合并后的快照 Chains）+ 步骤目标注册检查（`reg.Get`）+ tool 面（mcpclient 已注册工具名清单，实施时取 engine 依赖里的 MCP 工具枚举路径）。
- `SetEnabled(true)` 时合成链顶 def 追加到快照：`def := &agents.AgentDef{Slug: t.Slug, Kind: agents.KindEngine, Layer: "flow", DispatchAllow: 步骤专家+workflow/verdict-judge, Pluggable: boolPtr(true)}`——照 `autoGrantVerdictJudge`（packs.go:733）同款操作 Registry 后走 `ExpertSvc` 的重建回调换快照；一期简化：ChainSvc 持有 `register func(*agents.AgentDef)`/`unregister func(slug)` 两个回调，由装配层接快照重建管线（实施时以 expert_svc.go buildNextLocked/commitLocked 可达性定，若不可达则把模板合并放进 Reload 的 Chains 装配点——expert_svc.go:313 `&agents.Snapshot{...Chains: chains...}` 处 merge `EnabledChainDefs()`，每次 reload/启用重算。**采用后者（Reload 装配点 merge + 启停即触发轻量 rebuild），避免动 Registry 内部**）。
- `Run`：`sessions.Create(ctx, "chain", input, host, slug /*粘性列载链 slug*/, "", "user:"+by)`（Create 的 entry 白名单/粘性校验在 Task 5 放行 chain）。

- [ ] **Step 1: 失败测试**（sqlite 夹具 + 假 sessions creator）：非法 slug/坏 DSL/未知步骤专家各 400；Create→EnabledChainDefs 往返；Delete 有 automation 绑定拒绝；Run 传参透传。
- [ ] **Step 2: 实现** → 绿 → Commit: `feat(chain): ChainSvc 模板校验/启停/手动运行`

### Task 4: 引擎 runPackChain v2（节点分派循环）

**Files:**
- Modify: `internal/engine/scheduler/flows.go`（runPackChain 升级）+ Create `internal/engine/scheduler/chain_nodes.go`（节点执行器与条件判定）
- Test: `internal/engine/scheduler/chain_nodes_test.go` + flows 既有 mock 夹具跑 v2 链

**Interfaces:**
- Consumes: Task 1 ChainStep/ChainWhen；`s.d().Gate.Submit/AwaitDecision`（plan.go:85/110 同款）；MCP 只读工具直调路径（实施时以 executors/post-verify 的 shell_execute 调用点为准——同一 client 面）；`s.d().Notify`（Notifer，若 deps 未挂则经 conf 回调注入，未配置=降级跳过）。
- Produces: `func evalChainWhen(w agents.ChainWhen, input string, last *protocol.Report) bool`；`func (s *Scheduler) runChainNode(ctx, sess, topID *uint64, seq int, chainSlug string, st agents.ChainStep, state *chainState) nodeOutcome`。

实现要点（全部确定性代码）：
- runPackChain 主循环改为按 `stepType(st)` 分派；agent 节点走原 `runAgentStep` 路径原样；每节点仍建子 step 行（StepType：agent/tool=readonly、approval=approval、notify=notify、condition 不建行只留 trace）。
- condition：`evalChainWhen` 判定（confidence 映射 protocol.Confidence 三值比较；has_exec_advice 看 last.Recommendation.Action!=None；keyword 对 input+last.Summary contains 任一）；命中分支节点顺延执行，未命中分支节点建 `skipped` step 行（时间线可见没走哪条路）+ TraceNode{Layer:"condition"}；last 指针在产出报告的节点后更新。
- approval：建 approval step → `Gate.Submit(ctx, sess, step, &protocol.Report{Conclusion: st.Prompt, Summary: "链内人工闸门"}, 1, nil)` → 会话 waiting_approval → AwaitDecision → approved=继续 / rejected|expired=链终止（后续节点全 skipped，报告 Summary 注记「人工闸门未通过」）/ 等待失败=plan.go:112-137 同款脱离 ctx 收尾。会话状态回写 waiting_approval→running 与 plan.go 同步。
- notify：`s.notifyChain(slug, message)` —— Notifier 增加导出方法 `ChainNotify(chainSlug, text string)`（内部走既有 `send`，未配置 webhook 直接返回 false）；返回 false 或出错 → 事件 `notify_skipped` 留痕不阻塞。
- tool：直调 MCP 工具（只读面），结果 JSON 截断后作 Evidence 追加链 artifacts；失败降级占位（同 agent 节点 degradedReport 语义）。
- 聚合/合议/治理尾巴与事件/metrics 不动（judge 的 flow 名仍 pack_chain）。

- [ ] **Step 1: evalChainWhen 失败测试→实现**（纯函数，直接表驱动）
- [ ] **Step 2: 节点执行器单测**（mock LLM 夹具照 scheduler_test 既有样例）：分支走向+skipped 行、approval 批准续跑/驳回终止、notify 降级留痕
- [ ] **Step 3: runPackChain 接线 v2 循环**，跑 flows 相关全量单测（v1 兼容链必须原绿）→ Commit: `feat(chain): 引擎节点分派 v2（条件/审批/通知/工具节点，v1 全兼容）`

### Task 5: 调度分派与粘性/入口接线

**Files:**
- Modify: `internal/engine/scheduler/scheduler.go`（Chains 装配 merge 点、pinned 链直派、updatePinned 保留链 slug）
- Modify: `internal/service/session_svc.go`（validEntry 加 `chain`；entry=chain 时 pinned 校验对象=链模板）
- Modify: `internal/service/alert_svc.go`（labels["chain"] 路由）
- Modify: `internal/service/automation_svc.go`（entry 白名单加 `chain`）
- Test: 各 svc 对应 _test 追加用例

实现要点：
- Chains merge：expert_svc.go:313 buildNextLocked 的 Snapshot 装配处 `chains` merge `chainSvc.EnabledChainDefs()`（Reload 与轻量 rebuild 两路都要覆盖；实施时确认 buildNextLocked 全部调用点）。分派 switch（scheduler.go:453）不动——Chains 命中即走；链停用=从 merge 结果消失 → 命中 `dec.Target` 落 default 单派失败？**不行**：default 会把链 slug 当专家直派报「未注册」。在 Chains 分支加 else：`s.d().Chains 有该键但被停用` → 引导话术（复用 453-466 现有「链被禁」分支文案，改为查 `chainSvc.GetBySlug` 判存在与否给不同话术）。
- pinned 直派：scheduler.go:682 `if pinned := ...` 处，pinned 前缀 `workflow/custom/` 且在 Chains → 构造 `Decision{Target: pinned, Source: "pinned", Reason: "会话绑定诊断链直派"}`（不进 ClassifyPinned——路由表无此条目必降级）；不在 Chains → 引导话术收口。
- updatePinned（scheduler.go:703）：`workflow/custom/` 前缀 slug 视同「真绑定」保留不清空。
- session_svc：`validEntry["chain"]=true`；`Create` 的 expertSlug 参数对 entry=chain 校验改为「链模板存在且 enabled」（防 automation/告警侧传脏 slug）。
- alert_svc.Webhook ④：`if chainSlug := strings.TrimSpace(in.Labels["chain"]); chainSlug != ""` → entry="chain"、绑定列=chainSlug（模板不存在/停用走现状 severity 映射，不告警失败）。
- automation_svc：validateSpec entry 白名单加 chain（绑定列语义=链 slug，注释写明）；validateEntry 处照 incident/patrol/query 同构。

- [ ] **Step 1: 逐文件失败测试先行**（alert labels 路由、automation entry=chain、session entry=chain + pinned 校验）
- [ ] **Step 2: 实现五处接线** → 各包单测绿 → `go build ./...` → Commit: `feat(chain): 三入口接线（手动/automation entry=chain/告警 labels.chain）与粘性链直派`

### Task 6: IDL chain 域 + handler + 前端类型

**Files:**
- Create: `idl/chain.thrift`
- Modify: `idl/bianque.thrift`（include + service 声明）、`web/src/types/api.ts`
- Modify（生成+填肉）: `biz/model/chain/*`、`biz/handler/bianque/chain.go`（make idl-gen 产出路由，handler 填肉调 ChainSvc）
- Test: 既有 `biz/handler/bianque/contract_test.go` 自动覆盖漂移

**IDL 端点**（照 automation.thrift 注解风格）：

```
POST /api/v1/chains                     CreateChainReq→ChainTemplateView
GET  /api/v1/chains                     ListChainsResp
GET  /api/v1/chains/:chain_id           ChainTemplateView（api.path）
PUT  /api/v1/chains/:chain_id           UpdateChainReq
DELETE /api/v1/chains/:chain_id         ChainIDReq
POST /api/v1/chains/:chain_id/enabled   SetChainEnabledReq{enabled}
POST /api/v1/chains/:chain_id/run       RunChainReq{input, host}
```

- [ ] **Step 1: 写 chain.thrift + bianque.thrift include** → `make idl-gen` → 编译
- [ ] **Step 2: handler 塞肉**（照 automation handler 注入与信封；校验失败 400 带清单数组）
- [ ] **Step 3: `go test ./...`（契约漂移测试自动验注册一致）** → api.ts 手写映射同步 → Commit: `feat(chain): chain 域契约与 handler（7 端点）`

### Task 7: 控制台链模板页

**Files:**
- Create: `web/src/api/chains.ts`、`web/src/components/chains/ChainsView.tsx`、`web/src/components/chains/ChainFormDrawer.tsx`
- Modify: `web/src/App.tsx`（import + 视图分支 + 导航入口）、`web/src/store/assetNavStore.ts`（view 联合类型加 'chains'）、`web/src/types/api.ts`

形态：列表（slug/名称/描述/启停 Switch/节点数/操作[运行·编辑·删除]）+ 抽屉表单（slug/name/description + **steps 用 YAML 文本域**（前端引 js-yaml 解析预检，保存提交结构化 JSON）+ 校验错误清单回显）+ 运行弹窗（input/host）。空态复用 BianqueEmpty。

- [ ] **Step 1: api/chains.ts + 类型映射** → **Step 2: ChainsView + 抽屉** → **Step 3: 挂航导航/视图分支** → **Step 4: `make console-build` + `cd web && pnpm vitest run`（现有纯函数测试不破）** → Commit: `feat(chain): 控制台链模板管理页`

### Task 8: e2e 断言段 + 全量验收

**Files:**
- Modify: `scripts/e2e-acceptance.sh`（新增「链模板 v2」段；mock 夹具走 BQ_LLM_MOCK）

断言清单（沿用 pass/fail 计数风格，编号续 CH-*）：
1. 坏 DSL 创建 → 400 且错误清单含「嵌套」；
2. 建两节点链（agent+condition eq low→approval）→ 200；
3. 手动 run（mock 报告 confidence=high）→ 终态 succeeded 且 approval 节点 skipped（时间线无审批等待）；
4. 再建链含 approval + notify，run 后 pending 审批出现 → 批准 → succeeded 且后续节点有 step 行；驳回路径：新会话 → rejected → 后续全 skipped；
5. notify 留痕事件存在（webhook 未配置走 notify_skipped）；
6. automation entry=chain 建单次 run_at → 到点会话 entry=chain 且终态成功；
7. 告警 webhook 带 labels.chain → 会话粘性=链 slug；
8. 停用链后 run → 400/引导话术；DELETE 有 automation 绑定 → 409。
- [ ] **Step 1: 加段** → **Step 2: `BQ_E2E_PORT=8933 make e2e` 全绿（存量 300 项不破）** → Commit: `test(chain): e2e 链模板段（CH-1..8）`

### Task 9: 文档同步 + 收尾提交

- [ ] SYSTEM_INTRO §3.2 链数据化段补 v2 一句 + 亮点表（链模板）；`make check`（fmt/vet/race/cover+pack-lint）全绿；按路径分批 commit；更新 ledger 记忆。
