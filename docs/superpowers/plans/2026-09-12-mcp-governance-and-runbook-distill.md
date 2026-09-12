# MCP 治理加固 + 会话提炼 Runbook 闭环 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 落地 OpenOcta 调研中确认有价值的两批借鉴：① MCP 治理加固（池失败可观测、工具超时可配置、远程接入面、降级显式化）；② 会话→Runbook（SKILL.md）提炼闭环（提炼草稿 → 确认入库 → 热生效 → 页面可编辑）。

**Architecture:** Phase 1 全部是对现有 agentkit Pool / Runner / conf 装配层的小改动，不引入新依赖（所需能力 Pool.OnError、ServerConfig.URL/Headers、agentkit skill.ParseRichFrontmatter 均已在 agentkit v0.9.3 中存在）。Phase 2 新增 RunbookSvc（素材组装 + LLM 提炼 + mock 确定性兜底），复用 InventorySvc 既有的「写文件→自动 reload→审计事件」管线与 SkillsView 编辑器通道；API 走 IDL→hz→handler→svc 标准套路。

**Tech Stack:** Go + cloudwego/eino v0.9.19 + agentkit v0.9.3 + GORM（glebarez/sqlite / postgres 双方言）+ hz v0.9.7 代码生成；前端 React18 + antd + zustand + vite（pnpm）。

## 调研结论 → 范围修正（为什么是这两批）

- **技能按需加载（渐进披露）：扁鹊已具备**，不引入 eino `adk/middlewares/skill`。`runner.assemble`（internal/engine/runner/runner.go:201-221）已实现 `static`（全文注入）与 `on_demand`（清单 + `use_skill` 工具按需取全文）双模式，页面可切换（`POST /api/v1/skills/mode`）。OpenOcta 用同一 eino 中间件做的事，扁鹊自研机制已覆盖。
- **MCP 四项治理**，现状核实：超时「有但硬编码 120s」；复用「已有 Pool 长连接」；**OnError 钩子全仓库零赋值（建连失败/白名单 miss 完全静默，agent 拿空工具表无从排查）**；鉴权「agentkit 支持 HTTP+Headers 但 conf 未暴露 url/headers 字段，远程 MCP 配置面不可达」；「Pool 为 nil 时已批准方案静默降级 DryRun」（scheduler/plan.go:186-199）无任何留痕。
- **会话提炼 Runbook**：现有知识飞轮（main.go:620-657）只把 FinalReport 原文归档到 `knowledge/cases/`，没有「会话 → 提炼成技能库资产」的机制；技能新建 API 不存在（只有编辑正文/切 mode）。本计划补全这条闭环。
- **明确不做**（记录备查）：IM 渠道入站（独立 spec，量级大）；eino summarization/reduction 中间件（多轮历史已有截断策略，收益存疑，留评估项）；OpenOcta 的 Swarm/A2A/`.so` 插件（半成品/死代码）。

## Global Constraints

- 代码注释、文档、commit message 全部中文（与仓库既有风格一致）。
- 前端构建只用 pnpm（`make console-build` 已固定 npmmirror）；vite `base` 严禁改动。
- 经 hz 的 POST 接口，前端 fetch 必须带 `Content-Type: application/json`（`web/src/api/client.ts` 的 `post()` 已处理，新增 API 沿用）。
- git 提交按显式路径 `git add <path>`，严禁 `git add -A`（工作树可能有用户草稿）。
- 服务层错误用 ekit BizError（`ekiterrors.NewBadRequestError/NewNotFoundError/NewConflictError`），handler 统一 `mw.Fail(ctx, c, err)` 映射 HTTP 码；参数类低级校验直接 `mw.ErrorResp(c, 400, ...)`。
- `experts/` 目录是运行时唯一事实源（磁盘可写热更新），技能文件改动无需重编译；IDL 改动必须 `make idl-gen`。
- e2e 套路：`scripts/e2e-acceptance.sh`（`make e2e`），`BQ_LLM_MOCK=1`、独立数据目录、trap 清理；新用例放在 A29 之后顺序编号。
- 每个任务收尾跑 `go build ./... && go vet ./...`；Phase 1/2 各自结束跑全量 `make e2e`。
- 涉及中文批量编辑后 `grep -rP '\xEF\xBF\xBD' <改动文件>` 自检 U+FFFD 乱码。

---

# Phase 1：MCP 治理加固

### Task 1: 系统级事件出口 + MCP 池失败留痕（OnError 接线）

**Files:**
- Create: `internal/service/systevent.go`
- Modify: `internal/service/inventory_svc.go:279-294`（emit 委托复用）
- Modify: `internal/engine/eventbus/eventbus.go:57`（事件词表加 `EventMCPPoolError`）
- Modify: `main.go:322`（bus 创建后给 pool 接 OnError）
- Test: `internal/service/systevent_test.go`

**Interfaces:**
- Produces: `service.EmitSystemEvent(ctx context.Context, db *gorm.DB, bus *eventbus.Bus, typ, level string, payload map[string]any)`——无会话归属事件的统一出口（落 bq_event + 广播）；`eventbus.EventMCPPoolError = "mcp_pool_error"`。Task 4 不直接依赖，但审计查询 `/api/v1/audit?type=mcp_` 前缀因此可用。

- [ ] **Step 1: 写失败测试**

```go
package service

import (
	"context"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestEmitSystemEvent(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file::memory:?cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("开库失败: %v", err)
	}
	if err := db.AutoMigrate(&model.Event{}); err != nil {
		t.Fatalf("建表失败: %v", err)
	}
	bus := eventbus.New()
	sub, cancel := bus.Subscribe(context.Background())
	defer cancel()

	EmitSystemEvent(context.Background(), db, bus, "mcp_pool_error", "warn",
		map[string]any{"server": "ghost", "error": "dial failed"})

	// 落库断言
	var row model.Event
	if err := db.Where("type = ?", "mcp_pool_error").First(&row).Error; err != nil {
		t.Fatalf("事件未落库: %v", err)
	}
	if row.Level != "warn" || row.SessionID != "" {
		t.Fatalf("事件字段不符: level=%s session=%s", row.Level, row.SessionID)
	}
	// 广播断言
	select {
	case ev := <-sub:
		if ev.Type != "mcp_pool_error" || ev.ID != row.ID {
			t.Fatalf("广播事件不符: %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("事件未广播")
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/service/ -run TestEmitSystemEvent -v`
Expected: FAIL，`undefined: EmitSystemEvent`

- [ ] **Step 3: 实现 EmitSystemEvent，并把 InventorySvc.emit 委托过去**

新建 `internal/service/systevent.go`（import 集合与 inventory_svc.go 相同：context/time/logredact/model/repo/eventbus + gorm）：

```go
// 系统级事件统一出口（无会话归属）：InsertEvent 落库拿 bq_event 自增 ID → Broadcast 实时扇出，
// 与会话内事件同一单调游标空间。MCP 池异常、后续平台级审计事件共用，避免各处手写落库时序。
func EmitSystemEvent(ctx context.Context, db *gorm.DB, bus *eventbus.Bus, typ, level string, payload map[string]any) {
	if db == nil {
		return
	}
	if payload == nil {
		payload = map[string]any{}
	}
	payload, _ = logredact.RedactValue(payload).(map[string]any)
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	row := model.Event{SessionID: "", Type: typ, Level: level,
		Payload: repo.MustPayload(payload), CreatedAt: time.Now()}
	if err := repo.InsertEvent(ctx, db, &row); err != nil {
		return
	}
	if bus != nil {
		bus.Broadcast(eventbus.Event{
			ID: row.ID, Type: typ, Level: level, Payload: payload, OccurredAt: row.CreatedAt,
		})
	}
}
```

`internal/service/inventory_svc.go` 的 `emit`（:279-294）整体替换为委托（行为不变：5s 超时、脱敏、落库、广播）：

```go
func (s *InventorySvc) emit(typ, level string, payload map[string]any) {
	EmitSystemEvent(context.Background(), s.db, s.bus, typ, level, payload)
}
```

- [ ] **Step 4: 跑测试确认通过 + service 包回归**

Run: `go test ./internal/service/ -run TestEmitSystemEvent -v && go test ./internal/service/`
Expected: 全部 PASS（现有 inventory/expert/lineage/contracts 测试不受影响）

- [ ] **Step 5: 事件词表 + main.go 接线 OnError**

`internal/engine/eventbus/eventbus.go` 在 `EventMcpToggled` 行后加：

```go
	EventMCPPoolError    = "mcp_pool_error"    // MCP 池建连/列举失败留痕（此前完全静默，agent 拿空工具表无从排查）
```

`main.go` 在 `bus := eventbus.New()`（:322）之后紧跟（`pool` 可能为 nil——nil 时跳过；`db` 已在 :174 初始化、`models` 在 :257，均早于此处，顺序安全）：

```go
	if pool != nil {
		// OnError 接线（agentkit v0.9.3 起提供但一直未赋值）：建连失败/列举失败/白名单
		// 全 miss 此前只进池内静默跳过，运维侧完全不可见——统一落 mcp_pool_error 审计。
		pool.OnError = func(server string, err error) {
			log.Warnf("MCP server %s 异常: %v", server, err)
			EmitSystemEvent(rootCtx, db, bus, eventbus.EventMCPPoolError, "warn",
				map[string]any{"server": server, "error": err.Error()})
		}
	}
```

（`EmitSystemEvent` 与 `service` 同包可直接调用；main.go 需 `service.EmitSystemEvent`——main 在 package main，改为 `service.EmitSystemEvent(rootCtx, db, bus, ...)`，确认 main.go 已 import eventbus 与 service。）

- [ ] **Step 6: 编译 + 单测再验证 OnError 触发路径（池级）**

在 `internal/service/systevent_test.go` 追加（验证真实 dial 失败会触发回调；agentkit Pool 懒建连，Tools 时才拨号）：

```go
func TestObservablePoolOnErrorEmits(t *testing.T) {
	db, _ := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{})
	_ = db.AutoMigrate(&model.Event{})
	bus := eventbus.New()

	pool := agentkitmcp.NewPool(agentkitmcp.ServerConfig{
		Name: "broken", Command: []string{"/nonexistent-mcp-bin-xyz"}, Timeout: time.Second,
	})
	pool.OnError = func(server string, err error) {
		EmitSystemEvent(context.Background(), db, bus, eventbus.EventMCPPoolError, "warn",
			map[string]any{"server": server, "error": err.Error()})
	}
	_, _ = pool.Tools(context.Background(), []agentkitmcp.ToolSpec{{Server: "broken", Allow: []string{"x"}}})

	var count int64
	_ = db.Model(&model.Event{}).Where("type = ?", "mcp_pool_error").Count(&count).Error
	if count == 0 {
		t.Fatal("建连失败未产生 mcp_pool_error 事件")
	}
}
```

（import 增加 `agentkitmcp "git.enjoye.top/enjoydream/agentkit/mcp"`；该用例不依赖 venv，纯二进制不存在路径，CI 可跑。）

Run: `go build ./... && go test ./internal/service/ -run 'TestEmitSystemEvent|TestObservablePool' -v`
Expected: PASS

- [ ] **Step 7: Commit**

```bash
git add internal/service/systevent.go internal/service/systevent_test.go internal/service/inventory_svc.go internal/engine/eventbus/eventbus.go main.go
git commit -m "feat(observability): MCP 池失败留痕——OnError 接线 + 系统级事件统一出口"
```

### Task 2: MCP 工具调用超时可配置（mcp.tool_timeout）

**Files:**
- Modify: `internal/conf/config.go:99-102`（MCP struct）、`:154`（Timeout 注释纠偏）
- Modify: `internal/engine/runner/runner.go:237-253`（timeoutTool 携带时长）、Runner struct + `WithToolTimeout` 链式、`toolsFor:291-295`
- Modify: `main.go`（Runner 装配链上注入配置值）
- Modify: `etc/config-local.yaml`（注释示例）
- Test: `internal/engine/runner/runner_internal_test.go`（追加用例）

**Interfaces:**
- Produces: `conf.Config.MCP.ToolTimeout Duration`（yaml `mcp.tool_timeout`，缺省 2m）；`runner.WithTimeoutFor(d time.Duration, t tool.InvokableTool) tool.InvokableTool`；`(r *Runner) WithToolTimeout(d time.Duration) *Runner`。`runner.WithTimeout` 保持原签名（调度器 plan.go:183、steps.go:225 调用点零改动）。

- [ ] **Step 1: conf 增加 ToolTimeout + 纠偏注释**

`internal/conf/config.go:99-102`：

```go
	MCP struct {
		Servers     map[string]MCPServer `yaml:"servers"`
		ToolTimeout Duration             `yaml:"tool_timeout"` // 单次 MCP 工具调用统一超时（采集/执行兜底），缺省 2m
	} `yaml:"mcp"`
```

`:154` 注释由「建连/调用超时」改为「建连 + Initialize 超时（调用超时统一走 mcp.tool_timeout）」。

- [ ] **Step 2: 写失败测试（runner_internal_test.go 追加；包内已有 fake 工具/模型可复用，无则按下方自足实现）**

```go
func TestWithTimeoutForExpires(t *testing.T) {
	slow := fakeSlowTool{delay: 50 * time.Millisecond}
	inv := WithTimeoutFor(10*time.Millisecond, slow)
	if _, err := inv.InvokableRun(context.Background(), "{}"); err == nil {
		t.Fatal("10ms 超时未生效")
	}
	// 零值回落默认：不应立刻超时
	ok := WithTimeoutFor(0, fakeSlowTool{delay: 1 * time.Millisecond})
	if _, err := ok.InvokableRun(context.Background(), "{}"); err != nil {
		t.Fatalf("零值超时应回落默认(2m): %v", err)
	}
}

// fakeSlowTool 最小可调用工具（若包内已有等价 fake 则复用）。
type fakeSlowTool struct{ delay time.Duration }

func (f fakeSlowTool) Info(ctx context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{Name: "fake_slow"}, nil
}
func (f fakeSlowTool) InvokableRun(ctx context.Context, args string, _ ...tool.Option) (string, error) {
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-time.After(f.delay):
		return "ok", nil
	}
}
```

Run: `go test ./internal/engine/runner/ -run TestWithTimeoutFor -v`
Expected: FAIL（`undefined: WithTimeoutFor`）

- [ ] **Step 3: 实现——timeoutTool 携带时长 + Runner 链式注入**

`runner.go:237-253` 替换为：

```go
// defaultToolTimeout 单次 MCP 工具调用缺省超时（实弹教训：stdio server 串行处理 + 请求层
// 无超时，远端命令挂起会冻结整个 agent——采集类 120s 足够覆盖跳板两跳 + 慢命令）。
// 可经 mcp.tool_timeout 配置覆盖（WithToolTimeout）。
const defaultToolTimeout = 120 * time.Second

// timeoutTool MCP 工具调用超时包装：超时返回错误（agent 可如实降级），不永久阻塞。
type timeoutTool struct {
	timeout time.Duration
	tool.InvokableTool
}

func (t timeoutTool) InvokableRun(ctx context.Context, args string, opts ...tool.Option) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, t.timeout)
	defer cancel()
	return t.InvokableTool.InvokableRun(ctx, args, opts...)
}

// WithTimeout 给工具套默认超时（导出给调度器真执行路径复用——远端命令挂起不冻结调用协程）。
func WithTimeout(t tool.InvokableTool) tool.InvokableTool { return WithTimeoutFor(defaultToolTimeout, t) }

// WithTimeoutFor 给工具套指定超时（≤0 回落默认）。
func WithTimeoutFor(d time.Duration, t tool.InvokableTool) tool.InvokableTool {
	if d <= 0 {
		d = defaultToolTimeout
	}
	return timeoutTool{timeout: d, InvokableTool: t}
}
```

Runner struct（:52-61）加字段 `toolTimeout time.Duration`；构造区追加链式方法（与 WithSkills 等并列）：

```go
// WithToolTimeout 注入 MCP 工具调用统一超时（mcp.tool_timeout；≤0 用缺省 2m）。
func (r *Runner) WithToolTimeout(d time.Duration) *Runner {
	if d > 0 {
		r.toolTimeout = d
	}
	return r
}
```

`toolsFor` 的包装处（:291-295）改为：

```go
	for i, t := range mcpTools {
		if it, ok := t.(tool.InvokableTool); ok {
			mcpTools[i] = WithTimeoutFor(r.toolTimeout, it) // 请求级超时兜底（Pool.Timeout 只管建连）
		}
	}
```

- [ ] **Step 4: main.go 装配注入**

main.go Runner 装配处（:357 附近，`runner.NewRunner(...)` 链上）追加：

```go
		runner.WithToolTimeout(cfg.MCP.ToolTimeout.Std()).
```

（`Duration.Std()` 与 main.go:312 `sc.Timeout.Std()` 同款。）

- [ ] **Step 5: 配置样例注释（etc/config-local.yaml mcp 段）**

```yaml
mcp:
  tool_timeout: 2m # 单次工具调用统一超时（缺省 2m；慢链路目标机可调大）
  servers:
    ...
```

- [ ] **Step 6: 跑测试 + 编译**

Run: `go test ./internal/engine/runner/ ./internal/conf/... && go build ./... && go vet ./...`
Expected: 全部 PASS

- [ ] **Step 7: Commit**

```bash
git add internal/conf/config.go internal/engine/runner/runner.go internal/engine/runner/runner_internal_test.go main.go etc/config-local.yaml
git commit -m "feat(mcp): 工具调用超时可配置（mcp.tool_timeout，缺省 2m 不变）"
```

### Task 3: 远程 MCP 接入面（url/headers + $ENV 展开）

**Files:**
- Modify: `internal/conf/config.go:148-161`（MCPServer 加 URL/Headers）
- Create: `internal/mcpclient/assemble.go`（纯函数装配，从 main.go 抽出 stdio 分支）
- Modify: `main.go:284-314`（循环改调装配函数；url 模式禁凭证引用 fail-fast）
- Modify: `etc/config-local.yaml`（mcp 段注释示例）
- Create: `docs/MCP_REMOTE.md`
- Test: `internal/mcpclient/assemble_test.go`

**Interfaces:**
- Produces: `conf.MCPServer.URL string`（yaml `url`）、`conf.MCPServer.Headers map[string]string`（yaml `headers`）；`mcpclient.BuildServerConfig(name string, sc conf.MCPServer, envExtra []string) (agentkitmcp.ServerConfig, error)`——command/url 互斥与缺失在此 fail-fast，stdio CWD 包装（原 main.go `joinArgs`）一并迁入。

- [ ] **Step 1: conf 字段**

`MCPServer` struct（:149-158）追加：

```go
	// URL HTTP（streamable）传输端点；与 command 二选一，都配/都空启动即败。
	URL string `yaml:"url"`
	// Headers HTTP 请求头（如 Authorization: Bearer ...），仅 url 模式生效；
	// 值支持 $VAR / ${VAR} 环境变量展开（空展开=丢弃该头并告警，头值不落日志）。
	Headers map[string]string `yaml:"headers"`
```

- [ ] **Step 2: 写失败测试**

```go
package mcpclient

import (
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
)

func TestBuildServerConfigStdio(t *testing.T) {
	sc, err := BuildServerConfig("ask-ops", conf.MCPServer{
		Command: []string{"python", "-m", "srv"}, CWD: "/opt/tools",
		Env: []string{"FOO=1"}, Timeout: conf.Duration(time.Minute),
	}, []string{"TOKEN=x"})
	if err != nil {
		t.Fatalf("stdio 装配失败: %v", err)
	}
	if len(sc.Command) != 3 || !strings.Contains(sc.Command[2], "cd /opt/tools") {
		t.Fatalf("CWD 包装缺失: %v", sc.Command)
	}
	if sc.URL != "" || len(sc.Env) != 2 {
		t.Fatalf("env 合并不符: %+v", sc)
	}
}

func TestBuildServerConfigURLHeaders(t *testing.T) {
	t.Setenv("TEST_MCP_TOKEN", "sekret-1")
	sc, err := BuildServerConfig("remote", conf.MCPServer{
		URL:     "https://mcp.example.com/mcp",
		Headers: map[string]string{"Authorization": "Bearer ${TEST_MCP_TOKEN}", "X-Empty": "$UNSET_VAR_XYZ"},
		Timeout: conf.Duration(30 * time.Second),
	}, nil)
	if err != nil {
		t.Fatalf("url 装配失败: %v", err)
	}
	if sc.Headers["Authorization"] != "Bearer sekret-1" {
		t.Fatalf("$ENV 展开失败: %v", sc.Headers)
	}
	if _, ok := sc.Headers["X-Empty"]; ok {
		t.Fatal("空展开的 header 应被丢弃")
	}
}

func TestBuildServerConfigRejects(t *testing.T) {
	if _, err := BuildServerConfig("both", conf.MCPServer{Command: []string{"a"}, URL: "http://x"}, nil); err == nil {
		t.Fatal("command+url 并存应报错")
	}
	if _, err := BuildServerConfig("none", conf.MCPServer{}, nil); err == nil {
		t.Fatal("都缺应报错")
	}
	if _, err := BuildServerConfig("cred", conf.MCPServer{URL: "http://x", Credentials: []string{"ssh:*"}}, []string{"K=V"}); err == nil {
		t.Fatal("url 模式带凭证注入应报错")
	}
}
```

（`conf.Duration` 的确切类型名以 config.go 现有定义为准；若是 `type Duration time.Duration` 则测试里直接 `conf.Duration(time.Minute)` 可编译。）
Run: `go test ./internal/mcpclient/ -run TestBuildServerConfig -v`
Expected: FAIL（`undefined: BuildServerConfig`）

- [ ] **Step 3: 实现 assemble.go（把 main.go 的 stdio 装配逻辑整体迁入）**

```go
// MCP server 装配：conf 声明 → agentkit 连接配置（纯函数，可单测）。
// stdio（command）与 HTTP（url）互斥；CWD 包装、env 合并、$ENV 头展开都在此收口。
package mcpclient

import (
	"fmt"
	"os"
	"strings"
	"time"

	"git.enjoye.top/enjoydream/agentkit/mcp"
	"git.enjoye.top/enjoydream/bianque/internal/conf"
)

// BuildServerConfig 装配单个 server。envExtra 为凭证 staging 产出的 KEY=VALUE 追加项
// （仅 stdio 有意义；url 模式凭证走 headers，注入式凭证显式拒绝）。
func BuildServerConfig(name string, sc conf.MCPServer, envExtra []string) (mcp.ServerConfig, error) {
	command, url := sc.Command, strings.TrimSpace(sc.URL)
	switch {
	case len(command) > 0 && url != "":
		return mcp.ServerConfig{}, fmt.Errorf("MCP server %s: command 与 url 互斥，只配其一", name)
	case len(command) == 0 && url == "":
		return mcp.ServerConfig{}, fmt.Errorf("MCP server %s: 缺少 command 或 url 之一", name)
	case url != "":
		if len(envExtra) > 0 || len(sc.Credentials) > 0 {
			return mcp.ServerConfig{}, fmt.Errorf("MCP server %s: url 传输不支持凭证引用（密钥请放 headers 的 $ENV 引用）", name)
		}
		headers := make(map[string]string, len(sc.Headers))
		for k, v := range sc.Headers {
			expanded := os.ExpandEnv(v)
			if expanded == "" {
				log.Warnf("MCP server %s 头 %s 环境变量展开为空，已丢弃（原值长度 %d）", name, k, len(v))
				continue
			}
			headers[k] = expanded
		}
		return mcp.ServerConfig{Name: name, URL: url, Headers: headers, Timeout: timeoutOr(sc.Timeout, 30*time.Second)}, nil
	default:
		joined := strings.Join(command, " ")
		if sc.CWD != "" {
			joined = fmt.Sprintf("cd %s && exec %s", shellQuote(sc.CWD), joinArgs(command))
		}
		return mcp.ServerConfig{
			Name: name, Command: []string{"/bin/sh", "-c", joined},
			Env: append(append([]string{}, sc.Env...), envExtra...),
			Timeout: timeoutOr(sc.Timeout, 30*time.Second),
		}, nil
	}
}
```

把 main.go:749-759 的 `joinArgs`（单引号转义）原样迁入本文件，并补 `shellQuote(s string) string`（同款单引号包裹）；`timeoutOr(d conf.Duration, def time.Duration) time.Duration { if d.Std() > 0 { return d.Std() } ; return def }`。注意原 main.go 用的 `fmt.Sprintf("cd %s && exec %s", sc.CWD, joinArgs(command))` 未对 CWD 转义——迁移时补上 `shellQuote`（行为增强，注释说明）。

- [ ] **Step 4: main.go 循环改调装配函数**

main.go:304-313 的 command/CWD/ServerConfig 组装段替换为（staging 逻辑 :290-303 保持在前）：

```go
			if sc.URL != "" && len(sc.Credentials) > 0 {
				return fmt.Errorf("MCP server %s: url 传输不支持凭证引用", name)
			}
			sc, err := mcpclient.BuildServerConfig(name, sc, envExtra)
			if err != nil {
				return err
			}
			cfgs = append(cfgs, sc)
```

（循环变量名与 `conf.MCPServer` 形参同名冲突，实现时把循环变量改名 `srv`。）删除 main.go 中迁走的 `joinArgs`。

- [ ] **Step 5: 配置样例 + docs/MCP_REMOTE.md**

etc/config-local.yaml 的 mcp 段头部注释追加：

```yaml
  # 远程 MCP（可选）：url 与 command 二选一。headers 支持 $ENV 展开（如 Bearer $MY_TOKEN）。
  # remote-x:
  #   url: https://mcp.example.com/mcp
  #   headers:
  #     Authorization: "Bearer $REMOTE_MCP_TOKEN"
```

新建 `docs/MCP_REMOTE.md`：一段定位（远程 MCP 面向 SaaS/集中部署的 MCP 服务；本机 stdio 仍是默认形态）、上面的 yaml 样例、安全注意三条（$ENV 展开值不落日志；headers 不进审计事件；凭证平面不覆盖 url 模式——密钥走环境变量）。

- [ ] **Step 6: 测试 + 编译 + 回归**

Run: `go test ./internal/mcpclient/ -v && go build ./... && go vet ./... && go test ./internal/conf/...`
Expected: PASS（mcpclient 的 smoke_test.go 不受影响——它不经 BuildServerConfig）

- [ ] **Step 7: Commit**

```bash
git add internal/conf/config.go internal/mcpclient/assemble.go internal/mcpclient/assemble_test.go main.go etc/config-local.yaml docs/MCP_REMOTE.md
git commit -m "feat(mcp): 远程接入面——url/headers 配置（$ENV 展开）+ 装配逻辑收口可测"
```

### Task 4: 执行面降级（DryRun）显式留痕

**Files:**
- Modify: `internal/engine/eventbus/eventbus.go`（词表加 `EventExecutionDegraded`）
- Modify: `internal/engine/scheduler/plan.go:186-199`（DryRun 分支前发布 warn 事件）
- Modify: `scripts/e2e-acceptance.sh`（start_bianque 支持 -env 参数；末尾新增 A30 用例）
- Create: `etc/config-nomcp.yaml`

**Interfaces:**
- Produces: `eventbus.EventExecutionDegraded = "execution_degraded"`（会话时间线 warn 事件，payload `{"reason":"mcp_pool_unavailable","host":...}`）；`start_bianque [extra_env] [env_name]`（第二参缺省 local）。

- [ ] **Step 1: 事件词表 + plan.go 发布**

eventbus.go 在 `EventExecutionDryrun` 行后加：

```go
	EventExecutionDegraded = "execution_degraded" // 执行面缺失（MCP 池未装配），已批准方案降级 DryRun 的显式留痕
```

plan.go 的 `} else {`（Pool == nil → DryRun）分支，在 `exec, err = executors.DryRun(...)` 之前插入：

```go
		// Pool 未装配（MCP 全禁用/未配置）：已批准方案此前静默降级为演练——执行语义变了
		// 却无任何留痕。显式发 warn 事件（时间线可见 + 审计可查），报告内 dry-run 标注不变。
		pub(eventbus.EventExecutionDegraded, "warn", map[string]any{
			"reason": "mcp_pool_unavailable", "host": sess.Host,
		})
```

（`pub` 闭包在本分支作用域已存在——plan.go:163-165。）

- [ ] **Step 2: 单测（如 scheduler 包已有 planAndApprove 级测试夹具则加断言；没有则以 e2e 为准，跳过本步）**

Run: `go build ./... && go test ./internal/engine/scheduler/`
Expected: 编译通过，既有测试不受影响

- [ ] **Step 3: etc/config-nomcp.yaml**

```bash
cp etc/config-local.yaml etc/config-nomcp.yaml
```

然后把其中 `mcp.servers:` 下的 5 个 server 条目整体删除，保留段结构：

```yaml
mcp:
  servers: {}
```

（其余段落——storage/auth/notify/knowledge——原样保留；此 env 仅 e2e A30 使用。）

- [ ] **Step 4: e2e 支持指定 -env + 新增 A30**

`scripts/e2e-acceptance.sh` 的 `start_bianque()`（:80-94）：签名注释改为 `# $1 = 额外 env（如 BQ_MOCK_PLAN） $2 = 配置 env 名（缺省 local）`，启动行改为：

```bash
  ("./$E2E_BIN" -env "${2:-local}" > "$E2E_LOG" 2>&1 &)
```

脚本末尾（A29 之后、收尾统计之前）新增：

```bash
say "A30: MCP 池未装配时执行面降级显式留痕"
start_bianque "BQ_MOCK_PLAN=$PLAN_JSON" nomcp
SID=$(curl -s -X POST -H 'Content-Type: application/json' "$BASE/api/v1/sessions" \
  -d '{"entry":"patrol","host":"kylin-39","input":"A30 降级留痕演练"}' | python3 -c 'import sys,json;print(json.load(sys.stdin)["data"]["session_id"])')
wait_approval "$SID" 60
APPROVAL_ID=$(curl -s "$BASE/api/v1/approvals?session_id=$SID" | python3 -c 'import sys,json;d=json.load(sys.stdin)["data"];print(d["approvals"][0]["id"])')
curl -s -X POST -H 'Content-Type: application/json' "$BASE/api/v1/approvals/$APPROVAL_ID/decision" -d '{"decision":"approved","reason":"A30"}' > /dev/null
wait_session "$SID" 120 "succeeded"
sqlite3 "$ROOT/$E2E_DATA/bianque.db" "SELECT count(*) FROM bq_event WHERE session_id='$SID' AND type='execution_degraded'" | grep -q '^1$' \
  && pass "A30 降级事件落库" || fail "A30 降级事件未落库"
sqlite3 "$ROOT/$E2E_DATA/bianque.db" "SELECT payload FROM bq_event WHERE session_id='$SID' AND type='execution_degraded'" | grep -q 'mcp_pool_unavailable' \
  && pass "A30 降级原因标注" || fail "A30 降级原因缺失"
```

（审批 API 的确切路径/字段以脚本内 A29 现有写法为准——A29 已走通「MOCK_PLAN 巡检 → 审批 → 终态」全链，`wait_approval`/`wait_session`/`PLAN_JSON` 均已存在，直接复用其调用形态；会话创建报文照抄 A16/A28 的 patrol 用例字段。）注意：A30 用 nomcp env 起的服务会一直用到脚本结束，必须放在所有依赖 MCP 的用例之后（即脚本最末）。

- [ ] **Step 5: 跑 e2e（全量）**

Run: `make e2e`
Expected: 原 157 断言全过 + A30 新增 2 断言

- [ ] **Step 6: Commit**

```bash
git add internal/engine/eventbus/eventbus.go internal/engine/scheduler/plan.go scripts/e2e-acceptance.sh etc/config-nomcp.yaml
git commit -m "feat(scheduler): 执行面降级（DryRun）显式留痕——execution_degraded 事件 + A30"
```

---

# Phase 2：会话提炼 Runbook 闭环

### Task 5: RunbookSvc——素材组装 + LLM 提炼 + mock 确定性兜底

**Files:**
- Create: `internal/service/runbook_svc.go`
- Test: `internal/service/runbook_svc_test.go`

**Interfaces:**
- Consumes: `repo.GetSession / repo.ListEventsByType(ctx, db, sid, eventbus.EventUserInput, 5) / repo.ListStepsBySession`；`llm.ModelRouter.For(slug)`、`llm.NewStaticRouter`（测试）；`akskill ParseRichFrontmatter`（`git.enjoye.top/enjoydream/agentkit/skill`，校验生成物 frontmatter 可被加载器解析）。
- Produces: `service.NewRunbookSvc(db *gorm.DB, router *llm.ModelRouter) *RunbookSvc`；`(s *RunbookSvc) Distill(ctx context.Context, sessionID string) (*SkillDraft, error)`；`type SkillDraft struct { Name, Description, Pack, Content string; Mock bool }`（Pack 恒为空串，由前端/用户定）。Task 6 的 handler 消费。

- [ ] **Step 1: 写失败测试**

```go
package service

import (
	"context"
	"errors"
	"testing"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/llm"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// fakeChatModel 最小 eino 模型桩（若 runner_test 已有等价实现可复制其形态）。
type fakeChatModel struct{ text string }

func (f fakeChatModel) Info(ctx context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{Name: "fake"}, nil
}
func (f fakeChatModel) Generate(ctx context.Context, in []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	return &schema.Message{Role: schema.Assistant, Content: f.text}, nil
}
func (f fakeChatModel) Stream(ctx context.Context, in []*schema.Message, _ ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	return nil, errors.New("stream 未实现")
}

func seedDistillSession(t *testing.T) *gorm.DB {
	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("开库失败: %v", err)
	}
	if err := db.AutoMigrate(&model.Session{}, &model.Event{}, &model.CaseStep{}); err != nil {
		t.Fatalf("建表失败: %v", err)
	}
	db.Create(&model.Session{SessionID: "sess-t1", Status: "succeeded", Entry: "patrol",
		Host: "h1", Title: "磁盘 IO 异常排查", FinalReport: "## 结论\n\niowait 偏高，罪魁为 fio 压测残留。"})
	db.Create(&model.Event{SessionID: "sess-t1", Type: "user_input", Payload: []byte(`{"text":"机器 IO 很卡，查一下"}`)})
	db.Create(&model.CaseStep{SessionID: "sess-t1", AgentSlug: "io-analysis", Status: "succeeded",
		ReportJSON: []byte(`{"summary":"iowait 45%"}`)})
	return db
}

func TestDistillMockDeterministic(t *testing.T) {
	db := seedDistillSession(t)
	svc := NewRunbookSvc(db, llm.NewStaticRouter(nil)) // mock 路径不触模型，nil 安全
	draft, err := svc.Distill(context.Background(), "sess-t1")
	if err != nil {
		t.Fatalf("mock 提炼失败: %v", err)
	}
	if !draft.Mock {
		t.Fatal("静态路由(非 mock)时应走 LLM 路径——本用例改用 router.Mock() 为 true 的构造，见下")
	}
}
```

（说明：mock 判定来自 `llm.ModelRouter.Mock()`，`NewStaticRouter` 的 mock=false。为让本用例确定性，`NewRunbookSvc` 接受第二个构造 `NewRunbookSvcForTest(db, mock bool)`，或直接给 RunbookSvc 加包内字段 `mockOverride *bool`，测试置 true。下述实现采用后者最简形态。）

再补两个用例：
- `TestDistillRealPathValidatesFrontmatter`：`llm.NewStaticRouter(fakeChatModel{text: "---\nname: io-triage\ndescription: IO 故障定位\nmode: on_demand\nversion: 0.1.0\nmaturity: experimental\n---\n\n步骤正文"})` → Distill 成功，`draft.Name == "io-triage"`、`draft.Mock == false`；模型输出缺 frontmatter（`text: "废话"`）→ 返回错误含「frontmatter」。
- `TestDistillRejectsNoReport`：FinalReport 为空的会话 → 错误。

Run: `go test ./internal/service/ -run TestDistill -v`
Expected: FAIL（`undefined: NewRunbookSvc`）

- [ ] **Step 2: 实现 runbook_svc.go**

```go
// 会话→技能提炼（OpenOcta extractSkill 借鉴，K1 知识飞轮的姊妹闭环）：
// 读取成功会话素材 → LLM 提炼 SKILL.md 草稿（mock 模式走确定性兜底）→ 返回草稿不落盘，
// 用户确认后经 InventorySvc.CreateSkill 入库。与飞轮的分工：飞轮归档原始报告（knowledge/cases/），
// 本服务产出可复用的方法论资产（experts/<pack>/skills/）。
package service

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"sync"

	akskill "git.enjoye.top/enjoydream/agentkit/skill"
	"github.com/cloudwego/eino/schema"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/llm"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// 提炼模型 slug：走 ModelRouter 选链（未配置专用链时自然回落缺省模型）。
const runbookModelSlug = "platform/runbook-distill"

// 素材截断预算（字节）：控制提炼调用成本，终报告是主料给足，环节与输入是辅料。
const (
	maxFinalReportBytes = 6000
	maxStepBytes        = 1500
	maxSteps            = 12
	maxInputs           = 5
	maxInputBytes       = 500
)

type SkillDraft struct {
	Name        string // 规范 slug（LLM 输出 name 经 slugify；mock 由标题派生）
	Description string
	Pack        string // 恒为空：落哪个包由用户确认
	Content     string // 完整 SKILL.md（frontmatter+正文）
	Mock        bool   // true = mock 模式确定性占位草稿
}

type RunbookSvc struct {
	db     *gorm.DB
	router *llm.ModelRouter
	mu     sync.Mutex // 提炼串行（LLM 调用秒级，防同会话并发重复提炼）

	mockOverride *bool // 仅测试注入：强制 mock/真实路径
}

func NewRunbookSvc(db *gorm.DB, router *llm.ModelRouter) *RunbookSvc {
	return &RunbookSvc{db: db, router: router}
}

func (s *RunbookSvc) Distill(ctx context.Context, sessionID string) (*SkillDraft, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, err := repo.GetSession(ctx, s.db, sessionID)
	if err != nil {
		return nil, fmt.Errorf("会话不存在: %w", err)
	}
	if strings.TrimSpace(sess.FinalReport) == "" {
		return nil, fmt.Errorf("会话 %s 无最终报告（仅成功会话可提炼）", sessionID)
	}
	mat := s.material(ctx, sess)

	mock := s.router.Mock()
	if s.mockOverride != nil {
		mock = *s.mockOverride
	}
	var content string
	if mock {
		content = mockDraft(sess, mat)
	} else {
		content, err = s.llmDraft(ctx, mat)
		if err != nil {
			return nil, err
		}
	}
	name, desc, err := validateDraft(content)
	if err != nil {
		return nil, fmt.Errorf("提炼产物校验失败: %w", err)
	}
	draft := &SkillDraft{Name: name, Description: desc, Content: content, Mock: mock}
	if mock { // mock 草稿的 name 从标题派生（frontmatter 里是占位名）
		draft.Name = slugify(sess.Title, sess.CaseID)
	}
	return draft, nil
}
```

配套私有函数（同文件，实现要点全给出）：

```go
type distillMaterial struct {
	Title, Entry, Host, FinalReport string
	Inputs, Steps                   []string
}

func (s *RunbookSvc) material(ctx context.Context, sess *model.Session) *distillMaterial {
	mat := &distillMaterial{Title: sess.Title, Entry: sess.Entry, Host: sess.Host,
		FinalReport: truncateRunes(sess.FinalReport, maxFinalReportBytes)}
	evs, _ := repo.ListEventsByType(ctx, s.db, sess.SessionID, eventbus.EventUserInput, maxInputs)
	for _, e := range evs {
		var p struct {
			Text string `json:"text"`
		}
		_ = json.Unmarshal(e.Payload, &p)
		if p.Text != "" {
			mat.Inputs = append(mat.Inputs, truncateRunes(p.Text, maxInputBytes))
		}
	}
	steps, _ := repo.ListStepsBySession(ctx, s.db, sess.SessionID)
	for _, st := range steps {
		if len(st.ReportJSON) == 0 {
			continue
		}
		if len(mat.Steps) >= maxSteps {
			break
		}
		mat.Steps = append(mat.Steps, fmt.Sprintf("### 环节 %s（%s）\n%s",
			st.AgentSlug, st.Status, truncateRunes(string(st.ReportJSON), maxStepBytes)))
	}
	return mat
}

const distillPrompt = `你是运维平台「扁鹊 · 智能运维」的 Runbook 编辑。把下面这次成功诊断会话提炼成可复用的运维技能文档（SKILL.md）。

硬性要求：
1. 只输出一个 markdown 文档，以 --- frontmatter 开始，不输出任何解释。
2. frontmatter 字段：name（小写字母/数字/连字符）、description（50 字以内概括适用症状）、mode: on_demand、version: 0.1.0、maturity: experimental。
3. 正文是方法论：症状特征 → 排查步骤（可执行的检查命令与判读标准）→ 判定结论 → 处置建议。
4. 脱敏：目标机名/IP/账号一律替换为 <host> 等占位符；不得保留本次会话的敏感输出。

会话素材：
`

func (s *RunbookSvc) llmDraft(ctx context.Context, mat *distillMaterial) (string, error) {
	tpl := distillPrompt + fmt.Sprintf("标题：%s\n入口：%s 目标机：<host>\n\n用户输入：\n%s\n\n环节报告：\n%s\n\n最终报告：\n%s\n",
		mat.Title, mat.Entry,
		strings.Join(prefixEach(mat.Inputs, "- "), "\n"),
		strings.Join(mat.Steps, "\n\n"),
		mat.FinalReport)
	mdl := s.router.For(runbookModelSlug)
	resp, err := mdl.Generate(ctx, []*schema.Message{
		{Role: schema.User, Content: tpl},
	})
	if err != nil {
		return "", fmt.Errorf("提炼 LLM 调用失败: %w", err)
	}
	return strings.TrimSpace(resp.Content), nil
}

// validateDraft 用加载器同款解析器预检：frontmatter 合法（LibMeta.Validate）才允许出草稿。
func validateDraft(content string) (name, desc string, err error) {
	content = stripFence(content)
	meta, _, err := akskill.ParseRichFrontmatter("draft", content)
	if err != nil {
		return "", "", fmt.Errorf("frontmatter 解析失败: %w", err)
	}
	name = slugify(meta.Title(), "")
	if name == "" {
		return "", "", fmt.Errorf("frontmatter name 缺失或非法")
	}
	return name, meta.Description, nil
}

// mockDraft mock 模式确定性草稿：不调 LLM（mock 的 Generate 返回固定报告 JSON，不能用作提炼）。
func mockDraft(sess *model.Session, mat *distillMaterial) string {
	return fmt.Sprintf(`---
name: %s
description: （mock 占位）会话 %s 的自动提炼草稿，请人工审校改写
mode: on_demand
version: 0.1.0
maturity: experimental
---

# %s

> 本草稿由 mock 模式生成：内容为最终报告的原文归档，仅用于打通「提炼→入库」链路。

## 症状

- %s

## 过程与结论

%s
`, slugify(sess.Title, sess.CaseID), sess.SessionID, sess.Title,
		strings.Join(prefixEach(mat.Inputs, "- "), "\n"), mat.FinalReport)
}
```

通用小函数（同文件）：`slugify(title, fallback string) string`（小写、非 `[a-z0-9]`→`-`、压连字符、去首尾 `-`、空则 `runbook-<fallback或时间戳>`）；`truncateRunes(s string, n int) string`（按 rune 截断加 `…`）；`prefixEach(items []string, p string) []string`；`stripFence(s string) string`（剥 ```markdown 围栏）。注意 mock 路径 frontmatter 的 name 是占位（slugify(Title)），与 `draft.Name` 一致——`validateDraft` 对 mock 产物同样会通过（`akskill.ParseRichFrontmatter` 对目录名 "draft" 与 name 不一致是容忍的，name 记 Title）。若 LibMeta 无 `Title()` 方法，改用其导出字段（以 agentkit@v0.9.3/skill/library.go:47-63 的 LibMeta 定义为准，`grep Title` 确认；无则从 frontmatter 原文提取 name 字段）。

- [ ] **Step 3: 跑测试通过**

Run: `go test ./internal/service/ -run TestDistill -v && go build ./...`
Expected: PASS

- [ ] **Step 4: Commit**

```bash
git add internal/service/runbook_svc.go internal/service/runbook_svc_test.go
git commit -m "feat(runbook): 会话提炼服务——素材组装/LLM 提炼/mock 确定性兜底/frontmatter 预检"
```

### Task 6: CreateSkill 服务 + distill/create API（IDL→hz→handler）

**Files:**
- Modify: `internal/service/inventory_svc.go`（新增 CreateSkill，紧随 SetSkillMode 之后）
- Modify: `idl/bianque.thrift`（structs + 2 方法）
- Run: `make idl-gen`
- Modify: `biz/handler/handlers/bianque_api.go`（DistillSession + CreateSkill handler 填肉）
- Modify: `biz/handler/handlers/common.go`（Deps 加 Runbook 字段）+ `main.go`（注入）
- Test: `internal/service/create_skill_test.go`

**Interfaces:**
- Consumes: Task 5 `RunbookSvc.Distill`；`akskill.ParseRichFrontmatter`。
- Produces: `POST /api/v1/sessions/:session_id/distill` → `SkillDraftView{name,description,pack,content,mock}`；`POST /api/v1/skills` → `CreateSkillView{name,path}`（409=已存在）；`(s *InventorySvc) CreateSkill(pack, name, description, content, operator string) (string, error)`。

- [ ] **Step 1: 写 CreateSkill 失败测试**

```go
package service

import (
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

const draftSkillMD = `---
name: test-distilled
description: 测试提炼技能
mode: on_demand
version: 0.1.0
maturity: experimental
---

步骤正文
`

func newInvForCreate(t *testing.T) (*InventorySvc, string) {
	dir := t.TempDir()
	// 最小 pack 骨架：os-basics/pack.yaml + _shared/
	agents.WriteTestPackSkeleton(t, dir) // 若无此 helper：手写 os.WriteFile(dir+"/os-basics/pack.yaml", []byte("api_version: 1\nname: os-basics\nversion: 1.0.0\n")) 与 MkdirAll(dir+"/_shared")
	return NewInventorySvc(agents.NewSnapshotStoreForTest(t), nil, dir, nil, nil), dir
}

func TestCreateSkillHappyPath(t *testing.T) {
	inv, dir := newInvForCreate(t)
	path, err := inv.CreateSkill("os-basics", "test-distilled", "测试提炼技能", draftSkillMD, "tester")
	if err != nil {
		t.Fatalf("创建失败: %v", err)
	}
	if !strings.HasSuffix(path, "os-basics/skills/test-distilled/SKILL.md") {
		t.Fatalf("路径不符: %s", path)
	}
	if _, err := os.Stat(filepath.Join(dir, path)); err != nil {
		t.Fatalf("文件未落盘: %v", err)
	}
}

func TestCreateSkillRejects(t *testing.T) {
	inv, dir := newInvForCreate(t)
	if _, err := inv.CreateSkill("no-such-pack", "a-b-c", "d", draftSkillMD, "t"); err == nil {
		t.Fatal("未知 pack 应报错")
	}
	if _, err := inv.CreateSkill("os-basics", "Bad_Name", "d", draftSkillMD, "t"); err == nil {
		t.Fatal("非法 slug 应报错")
	}
	if _, err := inv.CreateSkill("os-basics", "a-b-c", "d", "没有 frontmatter", "t"); err == nil {
		t.Fatal("frontmatter 非法应报错")
	}
	if _, err := inv.CreateSkill("os-basics", "test-distilled", "d", draftSkillMD, "t"); err != nil {
		t.Fatalf("首次创建应成功: %v", err)
	}
	if _, err := inv.CreateSkill("os-basics", "test-distilled", "d", draftSkillMD, "t"); err == nil {
		t.Fatal("重复创建应报 409 冲突")
	}
	_ = dir
}
```

（`agents.NewSnapshotStoreForTest`/`WriteTestPackSkeleton` 若不存在：直接 `agents.NewSnapshotStore()`（查 snapshot.go 构造名）+ 上面注释里的手写两行。CreateSkill 对 `snap == nil` 的容忍是实现要求之一：快照未就绪时只挡「重名检测」可跳过，唯一性由目录存在性检查兜底。）标注：`reload` 未注入（nil）时创建照常成功——与 SetSkillContent 的 nil 容忍一致。

Run: `go test ./internal/service/ -run TestCreateSkill -v`
Expected: FAIL（`inv.CreateSkill undefined`）

- [ ] **Step 2: 实现 CreateSkill（inventory_svc.go，SetSkillMode 之后；import 增 `akskill "git.enjoye.top/enjoydream/agentkit/skill"` 与 `regexp`）**

```go
var skillNameRe = regexp.MustCompile(`^[a-z][a-z0-9-]{1,63}$`)

// CreateSkill 新建技能文件：experts/<pack>/skills/<name>/SKILL.md → 自动 reload 热生效。
// pack 为既有领域包（含 pack.yaml）或 _shared；重名/目录冲突显式 409（快照与磁盘双检）。
// description 进 frontmatter 由调用方拼好（content 需过 ParseRichFrontmatter 预检）。
func (s *InventorySvc) CreateSkill(pack, name, description, content, operator string) (string, error) {
	if !skillNameRe.MatchString(name) {
		return "", ekiterrors.NewBadRequestError("技能名需匹配 ^[a-z][a-z0-9-]{1,63}$: " + name)
	}
	if _, err := akskill.ParseRichFrontmatter(name, content); err != nil {
		return "", ekiterrors.NewBadRequestError("SKILL.md 格式非法: " + err.Error())
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch pack {
	case "_shared":
		if _, err := os.Stat(filepath.Join(s.expertsDir, "_shared")); err != nil {
			return "", ekiterrors.NewNotFoundError("_shared 目录不存在")
		}
	default:
		if _, err := os.Stat(filepath.Join(s.expertsDir, pack, "pack.yaml")); err != nil {
			return "", ekiterrors.NewNotFoundError(fmt.Sprintf("领域包 %q 不存在（缺 pack.yaml）", pack))
		}
	}
	if snap := s.store.Load(); snap != nil && snap.Skills != nil {
		if _, ok := snap.Skills.Body(name); ok {
			return "", ekiterrors.NewConflictError(fmt.Sprintf("技能 %q 已存在", name))
		}
	}
	dir := filepath.Join(s.expertsDir, pack, "skills", name)
	if _, err := os.Stat(dir); err == nil {
		return "", ekiterrors.NewConflictError(fmt.Sprintf("目标目录已存在: %s", filepath.ToSlash(pack)+"/skills/"+name))
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("建目录失败: %w", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(content), 0o644); err != nil {
		return "", fmt.Errorf("写盘失败（文件系统只读？）: %w", err)
	}
	if s.reload != nil {
		if err := s.reload(); err != nil {
			return "", fmt.Errorf("已写入但重载失败（下次 reload 生效）: %w", err)
		}
	}
	s.emit(eventbus.EventSkillUpdated, "info", map[string]any{
		"name": name, "kind": "create", "pack": pack, "operator": operator,
	})
	return filepath.ToSlash(filepath.Join(pack, "skills", name, "SKILL.md")), nil
}
```

Run: `go test ./internal/service/ -run TestCreateSkill -v`
Expected: PASS

- [ ] **Step 3: IDL 增补**

`idl/bianque.thrift`：struct 区（SkillView 附近，:246 后）追加：

```thrift
struct DistillSessionReq {
    1: string session_id (api.path="session_id")
}

struct SkillDraftView {
    1: string name        (api.json="name")
    2: string description (api.json="description")
    3: string pack        (api.json="pack")
    4: string content     (api.json="content")
    5: bool   mock        (api.json="mock")   // true = mock 模式确定性占位草稿
}

struct CreateSkillReq {
    1: string pack        (api.json="pack")
    2: string name        (api.json="name")
    3: string description (api.json="description")
    4: string content     (api.json="content")
}

struct CreateSkillView {
    1: string name (api.json="name")
    2: string path (api.json="path")
}
```

service 块（:645 SetSkillContent 之后）追加：

```thrift
    SkillDraftView DistillSession(1: DistillSessionReq req) (api.post="/api/v1/sessions/:session_id/distill")
    CreateSkillView CreateSkill(1: CreateSkillReq req) (api.post="/api/v1/skills")
```

Run: `make idl-gen`
Expected: `biz/model/handlers/bianque.go` 出现 `DistillSessionReq/SkillDraftView/CreateSkillReq/CreateSkillView`；`biz/router/handlers/bianque.go` 出现两条新路由；`biz/handler/handlers/bianque_api.go` 出现空的 `DistillSession`/`CreateSkill` 函数（已有函数体不被覆盖——hz 契约）。

- [ ] **Step 4: handler 填肉 + 依赖注入**

`biz/handler/handlers/bianque_api.go`（照 SetSkillContent :525-544 的形态）：

```go
// DistillSession 会话提炼 SKILL.md 草稿（不落盘；入库需再调 CreateSkill）。
// @router /api/v1/sessions/:session_id/distill [POST]
func DistillSession(ctx context.Context, c *app.RequestContext) {
	var req handlers.DistillSessionReq
	if err := c.BindAndValidate(&req); err != nil {
		mw.ErrorResp(c, 400, "请求参数非法: "+err.Error())
		return
	}
	draft, err := deps.Runbook.Distill(ctx, req.SessionID)
	if err != nil {
		mw.Fail(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &handlers.SkillDraftView{
		Name: draft.Name, Description: draft.Description,
		Pack: draft.Pack, Content: draft.Content, Mock: draft.Mock,
	})
}

// CreateSkill 新建技能文件并热生效（重复名 409）。
// @router /api/v1/skills [POST]
func CreateSkill(ctx context.Context, c *app.RequestContext) {
	var req handlers.CreateSkillReq
	if err := c.BindAndValidate(&req); err != nil {
		mw.ErrorResp(c, 400, "请求参数非法: "+err.Error())
		return
	}
	operator := c.GetString(auth.OperatorContextKey)
	if operator == "" {
		operator = "anonymous"
	}
	path, err := deps.Inventory.CreateSkill(req.Pack, req.Name, req.Description, req.Content, operator)
	if err != nil {
		mw.Fail(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &handlers.CreateSkillView{Name: req.Name, Path: path})
}
```

`biz/handler/handlers/common.go` 的 `Deps` struct 加 `Runbook *service.RunbookSvc`；`main.go` 在 `deps.Inventory = ...` 注入点附近加：

```go
	deps.Runbook = service.NewRunbookSvc(db, models) // models = main.go:257 llm.NewModelRouter 返回值
```

Run: `go build ./... && go test ./biz/handler/handlers/ -run TestContract -v`
Expected: 编译通过，契约测试 PASS（若契约测试是全路由快照式，按其报错补两条新路由的契约行——沿用文件内既有模式）

- [ ] **Step 5: Commit**

```bash
git add internal/service/inventory_svc.go internal/service/create_skill_test.go idl/bianque.thrift biz/model/handlers/bianque.go biz/router/handlers/bianque.go biz/handler/handlers/bianque_api.go biz/handler/handlers/common.go main.go
git commit -m "feat(api): 会话提炼草稿 + 技能新建端点（distill/create，409 防重）"
```

### Task 7: 前端——提炼入口 + Runbook 草稿抽屉 + 技能新建

**Files:**
- Modify: `web/src/api/inventory.ts`
- Create: `web/src/components/skills/RunbookDrawer.tsx`
- Modify: `web/src/components/session/SessionHeader.tsx`（succeeded 会话加「提炼 Runbook」按钮）
- Modify: `web/src/components/skills/SkillsView.tsx`（顶栏加「新建技能」）

**Interfaces:**
- Consumes: Task 6 两个端点；`client.ts` 的 `get/post`。
- Produces: `invApi.distillSession(sessionId)` / `invApi.createSkill(payload)`；`<RunbookDrawer open draft onClose onCreated />`（draft=null = 空白新建模式）。

- [ ] **Step 1: api 封装（inventory.ts 追加）**

```ts
// 会话提炼草稿（mock 模式返回确定性占位草稿，前端黄条提示）。
export interface SkillDraftResult {
  name: string;
  description: string;
  pack: string;
  content: string;
  mock: boolean;
}

export function distillSession(sessionId: string): Promise<SkillDraftResult> {
  return post(`${BASE}/sessions/${encodeURIComponent(sessionId)}/distill`, {});
}

export interface CreateSkillPayload {
  pack: string;
  name: string;
  description: string;
  content: string;
}

export function createSkill(payload: CreateSkillPayload): Promise<{ name: string; path: string }> {
  return post(`${BASE}/skills`, payload);
}
```

- [ ] **Step 2: RunbookDrawer.tsx（新建，全量）**

```tsx
// Runbook 提炼/新建抽屉（双入口共用）：会话头「提炼 Runbook」传入 draft（LLM 草稿预填），
// 技能页「新建技能」传 draft=null（空白表单）。确认后 POST /skills 落盘并热生效。
import { App as AntApp, Alert, AutoComplete, Button, Drawer, Form, Input, Space, Tag } from 'antd';
import { useEffect, useState } from 'react';
import { createSkill, type SkillDraftResult } from '../../api/inventory';

const { TextArea } = Input;

// 落包候选：内置包 + 平台级 _shared（服务端会校验存在性，此处仅提示常用项，允许自由输入）。
const PACK_OPTIONS = ['os-basics', '_shared'].map((v) => ({ value: v }));

interface FormValues {
  pack: string;
  name: string;
  description: string;
  content: string;
}

export function RunbookDrawer({
  open,
  draft,
  onClose,
  onCreated,
}: {
  open: boolean;
  draft: SkillDraftResult | null;
  onClose: () => void;
  onCreated?: (name: string) => void;
}) {
  const { message } = AntApp.useApp();
  const [submitting, setSubmitting] = useState(false);
  const [form] = Form.useForm<FormValues>();

  useEffect(() => {
    if (!open) return;
    form.setFieldsValue({
      pack: draft?.pack || 'os-basics',
      name: draft?.name || '',
      description: draft?.description || '',
      content: draft?.content || '',
    });
  }, [open, draft, form]);

  const submit = (v: FormValues) => {
    setSubmitting(true);
    void createSkill(v)
      .then((r) => {
        message.success(`技能「${r.name}」已创建并热生效`);
        onCreated?.(r.name);
        onClose();
      })
      .catch((e) => message.error(e instanceof Error ? e.message : '创建失败'))
      .finally(() => setSubmitting(false));
  };

  return (
    <Drawer
      title={draft ? '提炼 Runbook（确认入库）' : '新建技能'}
      width={760}
      open={open}
      onClose={onClose}
      destroyOnClose
      extra={
        <Button type="primary" size="small" loading={submitting} onClick={() => form.submit()}>
          创建并生效
        </Button>
      }
    >
      <Space direction="vertical" style={{ width: '100%' }} size={10}>
        {draft?.mock && (
          <Alert
            type="warning"
            showIcon
            message="mock 模式草稿"
            description="当前服务为 mock LLM：以下内容是最终报告的占位归档，入库前请人工改写方法论正文。"
          />
        )}
        <Form form={form} layout="vertical" onFinish={submit}>
          <Space size={8} style={{ display: 'flex' }}>
            <Form.Item name="pack" label="归属领域包" rules={[{ required: true, message: '必填' }]}>
              <AutoComplete options={PACK_OPTIONS} style={{ width: 180 }} placeholder="os-basics" />
            </Form.Item>
            <Form.Item
              name="name"
              label="技能名"
              rules={[
                { required: true, message: '必填' },
                { pattern: /^[a-z][a-z0-9-]{1,63}$/, message: '小写字母开头，仅小写字母/数字/连字符' },
              ]}
            >
              <Input style={{ width: 260 }} placeholder="io-triage" />
            </Form.Item>
          </Space>
          <Form.Item name="description" label="描述（frontmatter description，50 字内）">
            <Input placeholder="适用症状一句话概括" />
          </Form.Item>
          <Form.Item
            name="content"
            label="SKILL.md 全文（frontmatter + 正文）"
            rules={[{ required: true, message: '必填' }]}
          >
            <TextArea rows={20} style={{ fontFamily: 'monospace', fontSize: 12 }} />
          </Form.Item>
        </Form>
        <Space size={6}>
          <Tag>保存后自动 reload 热生效</Tag>
          <Tag>新技能默认 experimental，可在技能页切换注入模式</Tag>
        </Space>
      </Space>
    </Drawer>
  );
}
```

- [ ] **Step 3: SessionHeader 入口**

`web/src/components/session/SessionHeader.tsx` 顶部 import 增加：

```tsx
import { App as AntApp, Button } from 'antd';
import { useState } from 'react';
import { distillSession, type SkillDraftResult } from '../../api/inventory';
import { RunbookDrawer } from '../skills/RunbookDrawer';
```

主组件（`SessionHeader`）内加状态与动作：

```tsx
  const { message } = AntApp.useApp();
  const [distilling, setDistilling] = useState(false);
  const [draft, setDraft] = useState<SkillDraftResult | null>(null);
  const canDistill = session.status === 'succeeded';

  const doDistill = () => {
    setDistilling(true);
    void distillSession(session.session_id)
      .then(setDraft)
      .catch((e) => message.error(e instanceof Error ? e.message : '提炼失败'))
      .finally(() => setDistilling(false));
  };
```

在主组件 return 的最外层包一层 `<>`（若已是单元素则改为 Fragment），把按钮放进顶部 `<Space ...>`（与状态 Tag 同行，`Tooltip title="把本次会话提炼为可复用的 Runbook 技能草稿"`）：

```tsx
  {canDistill && (
    <Button size="small" loading={distilling} onClick={doDistill}>
      提炼 Runbook
    </Button>
  )}
```

Fragment 尾部（`</Space>` 之后）挂抽屉：

```tsx
      <RunbookDrawer open={!!draft} draft={draft} onClose={() => setDraft(null)} />
```

- [ ] **Step 4: SkillsView 新建入口**

`web/src/components/skills/SkillsView.tsx`：import 增加 `RunbookDrawer`；组件内加状态：

```tsx
  const [creating, setCreating] = useState(false);
```

在顶栏 `<Space style={{ width: '100%', justifyContent: 'space-between' ... }}>` 左侧说明文字后（或右侧成熟度总览前）加按钮：

```tsx
            <Button size="small" onClick={() => setCreating(true)}>
              新建技能
            </Button>
```

组件 return 的 `<Drawer ...>`（正文编辑器）之后挂：

```tsx
      <RunbookDrawer
        open={creating}
        draft={null}
        onClose={() => setCreating(false)}
        onCreated={() => fetchList()}
      />
```

- [ ] **Step 5: 构建验证**

Run: `make console-build`
Expected: vite 构建成功、无 TS 报错；`grep -rP '\xEF\xBF\xBD' web/src/components/skills/RunbookDrawer.tsx` 无输出

- [ ] **Step 6: Commit**

```bash
git add web/src/api/inventory.ts web/src/components/skills/RunbookDrawer.tsx web/src/components/session/SessionHeader.tsx web/src/components/skills/SkillsView.tsx
git commit -m "feat(console): Runbook 提炼抽屉——会话头入口/技能页新建入口/草稿确认入库"
```

### Task 8: e2e A31 + 文档收口

**Files:**
- Modify: `scripts/e2e-acceptance.sh`（A31 提炼→入库→名册→防重）
- Modify: `docs/PACK_GUIDE.md`（新增「从会话提炼技能」节）
- Modify: `CHANGELOG.md`

- [ ] **Step 1: e2e A31（放在 A30 之后；mock 模式全程确定性）**

```bash
say "A31: 会话提炼 Runbook 闭环（mock 确定性草稿 → 入库 → 名册 → 防重）"
# A30 结束时服务是 nomcp env，且 start_bianque 每次 rm -rf $E2E_DATA——本组自建成功会话：
# 重启回 local env，用 A16/A29 的 MOCK_PLAN 套路跑一个 patrol 到 succeeded。
start_bianque "BQ_MOCK_PLAN=$PLAN_JSON" local
SID=$(curl -s -X POST -H 'Content-Type: application/json' "$BASE/api/v1/sessions" \
  -d '{"entry":"patrol","host":"kylin-39","input":"A31 提炼演练"}' | python3 -c 'import sys,json;print(json.load(sys.stdin)["data"]["session_id"])')
wait_approval "$SID" 60
APPROVAL_ID=$(curl -s "$BASE/api/v1/approvals?session_id=$SID" | python3 -c 'import sys,json;d=json.load(sys.stdin)["data"];print(d["approvals"][0]["id"])')
curl -s -X POST -H 'Content-Type: application/json' "$BASE/api/v1/approvals/$APPROVAL_ID/decision" -d '{"decision":"approved","reason":"A31"}' > /dev/null
wait_session "$SID" 120 "succeeded"
# 提炼草稿（POST 带空 JSON 体 + Content-Type）
DRAFT_JSON=$(curl -s -X POST -H 'Content-Type: application/json' "$BASE/api/v1/sessions/$SID/distill" -d '{}')
echo "$DRAFT_JSON" | python3 -c 'import sys,json;d=json.load(sys.stdin)["data"];assert d["mock"] is True;assert d["name"];assert d["content"].startswith("---")' \
  && pass "A31 mock 草稿形态正确" || fail "A31 草稿形态异常"
SKILL_NAME=$(echo "$DRAFT_JSON" | python3 -c 'import sys,json;print(json.load(sys.stdin)["data"]["name"])')
# 入库（content 含换行/引号 → python 组包）
echo "$DRAFT_JSON" | python3 -c '
import sys, json, urllib.request
d = json.load(sys.stdin)["data"]
body = json.dumps({"pack": "os-basics", "name": d["name"], "description": d["description"], "content": d["content"]}).encode()
req = urllib.request.Request("'"$BASE"'/api/v1/skills", data=body, headers={"Content-Type": "application/json"}, method="POST")
r = json.load(urllib.request.urlopen(req))
assert r["code"] == 0 and r["data"]["path"].endswith("os-basics/skills/%s/SKILL.md" % d["name"])
' && pass "A31 技能入库" || fail "A31 入库失败"
# 名册可见 + 正文可读
curl -s "$BASE/api/v1/skills" | grep -q "\"$SKILL_NAME\"" && pass "A31 名册可见" || fail "A31 名册缺技能"
curl -s "$BASE/api/v1/skills/content?name=$SKILL_NAME" | grep -q '"body"' && pass "A31 正文可读" || fail "A31 正文不可读"
# 防重：二次创建必须 409
CODE=$(curl -s -o /dev/null -w '%{http_code}' -X POST -H 'Content-Type: application/json' "$BASE/api/v1/skills" \
  -d "{\"pack\":\"os-basics\",\"name\":\"$SKILL_NAME\",\"description\":\"x\",\"content\":\"---\\nname: $SKILL_NAME\\ndescription: x\\n---\\n\\nbody\"}")
[ "$CODE" = "409" ] && pass "A31 重复创建 409" || fail "A31 防重失效（HTTP $CODE）"
# 清理：技能写进了仓库 experts/ 目录，用后即删（保持工作树干净）
rm -rf "experts/os-basics/skills/$SKILL_NAME"
```

注意：审批 API 的确切路径/字段以脚本内 A29 的现成写法为准（`wait_approval`/`wait_session`/`PLAN_JSON` 已存在，直接复用其调用形态）；A31 放在脚本最末（A30 之后），因为它最后启动的 local env 服务不再被后续用例依赖。

- [ ] **Step 2: 文档**

`docs/PACK_GUIDE.md` 末尾新增小节（措辞对照既有文风）：

```markdown
## 从会话提炼技能（Runbook 闭环）

成功的诊断会话可以直接沉淀为技能资产：会话详情页（状态=succeeded）点「提炼 Runbook」→
平台读取该会话的输入/环节报告/最终报告，LLM 生成 SKILL.md 草稿（mock 模式为确定性占位稿）→
人工确认名称/归属包/正文后入库 `experts/<pack>/skills/<name>/SKILL.md`，自动 reload 热生效。

与知识飞轮（`knowledge/cases/`）的分工：飞轮归档原始报告作案例语料（RAG 检索面）；
提炼产物进技能库（专家 `use_skill` 按需引用面）。入库技能默认 `maturity: experimental`、
`mode: on_demand`，请人工审校后再转 stable。

API：`POST /api/v1/sessions/:session_id/distill`（出草稿）、`POST /api/v1/skills`（入库，重复名 409）。
```

`CHANGELOG.md` 顶部按既有格式追加本次批次条目（Phase 1 + Phase 2 各一行）。

- [ ] **Step 3: 全量回归**

Run: `make e2e && go test ./... && make pack-lint`
Expected: e2e 原 157 + A30(2) + A31(5+) 断言全过；go 测试全过；pack-lint 无新告警（确认 A31 清理干净）

- [ ] **Step 4: git 状态自检 + Commit**

```bash
git status --short   # 必须只剩本任务的三个文件改动；experts/ 无残留
git add scripts/e2e-acceptance.sh docs/PACK_GUIDE.md CHANGELOG.md
git commit -m "test(e2e): A31 提炼闭环用例 + PACK_GUIDE/CHANGELOG 收口"
```

---

## 自审记录（Self-Review）

- **覆盖度**：调研建议 4 项 → Task 1/2/3/4（MCP 四项）+ Task 5/6/7/8（提炼闭环）；「渐进披露」按调研修正记录为「已具备，不做」；IM 渠道独立 spec（不在本计划，见「调研结论 → 范围修正」）。✔
- **占位符扫描**：所有代码步骤给出可编译级代码；两处显式标注「以文件内既有形态为准」的复用点（A29 审批调用形态、LibMeta.Title() 字段名）均给出确切文件:行号与替代写法，非 TBD。✔
- **类型一致性**：`SkillDraft{Name,Description,Pack,Content,Mock}`（Task 5 产出）↔ handler `SkillDraftView{name,description,pack,content,mock}`（Task 6）↔ `SkillDraftResult`（Task 7）字段一一对应；`WithTimeoutFor(d, t)` 在 Task 2 定义、Task 2 测试与 toolsFor 使用一致；`EmitSystemEvent(ctx, db, bus, typ, level, payload)` Task 1 定义、Task 1 main.go 接线一致；`CreateSkill(pack,name,description,content,operator) (string,error)` Task 6 定义与测试/handler 一致。✔
- **任务边界**：每个任务独立可测可交付、可被单独评审；Task 5/6 之间以 `SkillDraft`/`CreateSkill` 签名交接，Task 7 仅依赖 Task 6 的 HTTP 契约。✔

## 后续（独立 spec，不在本计划）

1. **IM 渠道入站**：企微/钉钉/飞书回调接入 → 静态绑定到专家/会话（复用 notifier.go 的四通道契约做回程）；需要独立设计与安全评审（回调验签、防重放、租户边界）。OpenOcta 的「渠道→员工静态绑定」可直接对照，但扁鹊应接决策树路由而非静态绑定。
2. **eino summarization 中间件评估**：多轮历史当前是固定截断（dialogueHistory：近 8 条×300 字 + 上轮报告 1600 字）；若实测长会话上下文不足，再评估 eino v0.9.19 自带 `adk/middlewares/summarization`。
3. **MCP per-call 审批**：当前 ReAct 循环内 MCP 工具（只读类）不经审批，靠 allow 白名单 + prompt 铁律 + server 端黑名单三层；如需收紧，方案是「按 server/工具名单的写类工具拦截到 ApprovalGate」，独立评审后立项。
