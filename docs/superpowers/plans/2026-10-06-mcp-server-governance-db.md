# MCP server 治理面 conf→DB（激活+凭证绑定热生效）实施规划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 包声明 MCP server 的激活位与 per-server 凭证绑定从 conf（ssh+重启）迁到 DB 覆盖层——控制台激活/改绑定即热生效（池重建+Resync），GitLab 闭环最后一公里打通。

**Architecture:** 定义事实源不动（包声明+conf 基座，`EffectiveMCPServers` 语义不变）→ `bq_mcp_toggle` 扩列承载激活态/绑定态 DB 覆盖 → 新 `ApplyMCPOverlay` 解析器产出有效视图 → 组合根引入池持有者（`SetRebuild` 热替换回调改读持有者）→ 治理写面 `SetMCPServerGovernance`（校验→写行→重建池→Resync→审计）。boot 期 conf 引用 fail-fast 不变；DB 覆盖引用改温和降级（WARN+剔除）。

**Tech Stack:** Go（gorm/gqlgen-hz 形态不变）+ Thrift IDL（idl-gen/ts-gen 成对）+ React 19/antd 5 + vitest。

**Spec:** `docs/AGENT_OSS_GAP_ROADMAP_20261006.md` R2 + 配置面迁移评估结论（本文件 Task 内引用的全部 file:line 已于 2026-10-06 实读核实，HEAD=ecdd51e 后树）。

## Global Constraints

- 一切 go build/test 带 `CGO_ENABLED=0`（macOS SDK27 链接损坏，AGENTS.md 纪律）。
- `git add <具体路径>` 禁 `git add -A`；提交前 `make architecture-check`。
- 批次号：规划按**一百八十七**，提交前重读 `BATCHES.md` 尾行确认未撞（一百八十四重复占号在案），先追加行再提交。
- 改 IDL 必须 `make idl-gen && make ts-gen` 成对；idl-gen 若追出 overview/activity 空 stub 按一百七十一程序删除；漂移由 biz 契约测试拦截。
- 改 web/ 后 `make console-build` 与 `CGO_ENABLED=0 go build` **成对**。
- **并行 WIP 禁触清单**（2026-10-06 git status 在案）：`internal/service/memory_svc.go`、`dispatcher.go`、`alert_svc.go`、`alert_route_svc.go`、`ticket_svc.go` 及 scheduler 七文件——本批全部不触。
- 治理红线：**激活=开洞**——控制台激活必须 Popconfirm 显式确认，文案写明「激活后该 server 工具面立即对已授权专家可见」；不走 NL 草稿。
- 依赖方向：`agents` 不新增对 model/repo 的导入（覆盖层用平铺 struct `McpOverlay` 传入）；engine/scheduler 零触面。

---

### Task 1: 模型覆盖层——`bq_mcp_toggle` 扩列

**Files:**
- Modify: `internal/model/models.go:191-201`（McpToggle 结构体）
- Modify: `internal/repo/repo_toggle.go:45` 起（UpsertMcpToggle 全列写）

**Interfaces:**
- Produces: `McpToggle{Server, Disabled, PackActivated bool, CredsOverride string, UpdatedBy, UpdatedAt}`；
  `CredsOverride` 空=不覆盖（跟随定义），非空=JSON `[]string`（"type:*"/"type:name" 引用面）。

- [ ] **Step 1: 扩列**（gorm AutoMigrate 对存量表自动加列，零数据迁移；存量行零值=语义正确的缺省）：

```go
// McpToggle MCP server 运行时治理覆盖（页面管理；批次一百八十七起承载三轴：
// 运行时禁用（两态取与语义不变）/包声明 server 激活位（仅 FromPack 条目有意义，
// conf 原生条目激活仍归 conf）/凭证绑定覆盖（JSON []string，空=跟随定义））。
// 表 bq_mcp_toggle。运行时禁用=派发时工具不可见（agent 会话内如实降级告知），
// Pool 进程不杀（零流量闲置，agentkit 无断连 API）——池换面同此先例（run.go assemblePool）。
type McpToggle struct {
	Server        string    `gorm:"primaryKey;size:128" json:"server"`
	Disabled      bool      `json:"disabled"`
	PackActivated bool      `json:"pack_activated"`            // 包声明 server 激活位（conf 原生条目忽略）
	CredsOverride string    `gorm:"size:512" json:"creds_override,omitempty"` // JSON []string；空=跟随定义
	UpdatedBy     string    `gorm:"size:64" json:"updated_by,omitempty"`
	UpdatedAt     time.Time `json:"updated_at"`
}
```

- [ ] **Step 2: UpsertMcpToggle 全列写**。读 `repo_toggle.go` 现实现：若为 `Updates(struct)` 形态，gorm 跳零值——`PackActivated=false`/`CredsOverride=""` 将永远写不回去。改为整行覆盖：

```go
// UpsertMcpToggle 全列覆盖写（治理三轴整行落库；gorm Updates(struct) 跳零值——
// PackActivated=false / CredsOverride="" 是合法终态，必须 Select 全列）。
func UpsertMcpToggle(ctx context.Context, db *gorm.DB, row *model.McpToggle) error {
	return db.WithContext(ctx).Model(&model.McpToggle{}).
		Select("*").                                   // 全列（含零值）——禁改回 struct Updates
		Where("server = ?", row.Server).
		Assign(*row).
		FirstOrCreate(row).Error
}
```

（以现实现为准最小改：若已是 `Save(row)` 全列写则不动，只补注释。）

- [ ] **Step 3: 验证**：`CGO_ENABLED=0 go build ./internal/model/... ./internal/repo/...`；跑 `CGO_ENABLED=0 go test ./internal/repo/...`（存量绿）。

### Task 2: 解析器——`ApplyMCPOverlay` + `StripUndeclaredRefs`（agents 包，TDD）

**Files:**
- Modify: `internal/agents/mcpdecl.go`（追加两个函数）
- Test: `internal/agents/mcpdecl_test.go`

**Interfaces:**
- Consumes: `EffectiveMCPServers`（同文件 :115，语义不动）、`conf.MCPServer`。
- Produces:
  - `type McpOverlay struct { PackActivated bool; CredsOverride []string }`（CredsOverride nil=不覆盖）
  - `func ApplyMCPOverlay(servers map[string]conf.MCPServer, overlay map[string]McpOverlay) map[string]conf.MCPServer`
  - `func StripUndeclaredRefs(servers map[string]conf.MCPServer, soft map[string]bool, hasType func(string) bool) []string`

- [ ] **Step 1: 写失败测试**（追加到 mcpdecl_test.go）：

```go
func TestApplyMCPOverlay(t *testing.T) {
	on, off := true, false
	base := map[string]conf.MCPServer{
		// 包声明条目：EffectiveMCPServers 产出的形态（Enabled 强制 false + FromPack 溯源）
		"gitlab-ops": {Command: []string{"tools"}, Enabled: &off, FromPack: "gitlab-ops", Credentials: []string{"gitlab:*"}},
		// conf 原生条目：激活归 conf，覆盖位必须被忽略
		"sysprobe": {Command: []string{"tools"}, Enabled: &on},
	}
	overlay := map[string]McpOverlay{
		"gitlab-ops":  {PackActivated: true, CredsOverride: []string{"gitlab:prod"}},
		"sysprobe":    {PackActivated: true}, // conf 原生：不得翻转
		"not-exist":   {PackActivated: true}, // 未知 server：无操作
	}
	got := ApplyMCPOverlay(base, overlay)
	if !got["gitlab-ops"].IsEnabled() {
		t.Fatal("包声明条目 PackActivated 应翻 Enabled")
	}
	if got["gitlab-ops"].FromPack != "gitlab-ops" {
		t.Fatal("激活后 FromPack 溯源必须保留")
	}
	if !slices.Equal(got["gitlab-ops"].Credentials, []string{"gitlab:prod"}) {
		t.Fatalf("绑定覆盖未生效: %v", got["gitlab-ops"].Credentials)
	}
	if !got["sysprobe"].IsEnabled() || got["sysprobe"].FromPack != "" {
		t.Fatal("conf 原生条目不受覆盖位影响")
	}
	// 关激活：Enabled 回 false
	overlay["gitlab-ops"] = McpOverlay{PackActivated: false}
	if ApplyMCPOverlay(base, overlay)["gitlab-ops"].IsEnabled() {
		t.Fatal("关激活应回到硬关")
	}
}

func TestStripUndeclaredRefs(t *testing.T) {
	servers := map[string]conf.MCPServer{
		"a": {Credentials: []string{"gitlab:*", "ghost:x"}},
		"b": {Credentials: []string{"ghost:*"}},
	}
	soft := map[string]bool{"a": true} // 仅 a 是 DB 覆盖来源（软化），b 保持 fail-fast 语义由调用方处理
	stripped := StripUndeclaredRefs(servers, soft, func(typ string) bool { return typ == "gitlab" })
	if !slices.Equal(servers["a"].Credentials, []string{"gitlab:*"}) {
		t.Fatalf("未声明类型引用应被剔除: %v", servers["a"].Credentials)
	}
	if len(stripped) != 1 || !strings.Contains(stripped[0], "a") || !strings.Contains(stripped[0], "ghost:x") {
		t.Fatalf("剔除明细缺失: %v", stripped)
	}
	if !slices.Equal(servers["b"].Credentials, []string{"ghost:*"}) {
		t.Fatal("非 soft server 不得动")
	}
}
```

- [ ] **Step 2: 跑测试确认失败**：`CGO_ENABLED=0 go test ./internal/agents/ -run 'TestApplyMCPOverlay|TestStripUndeclaredRefs' -v` → 编译失败（函数未定义）。
- [ ] **Step 3: 实现**（mcpdecl.go 追加；注释写明语义边界）：

```go
// McpOverlay DB 覆盖层行投影（service 从 bq_mcp_toggle 映射；agents 不依赖 model——
// 平铺 struct 过依赖红线）。CredsOverride nil=不覆盖（跟随定义）。
type McpOverlay struct {
	PackActivated bool
	CredsOverride []string
}

// ApplyMCPOverlay 治理覆盖（批次一百八十七）：在 EffectiveMCPServers 产物上应用
// DB 覆盖层。语义边界：①仅 FromPack 条目受 PackActivated 影响（conf 原生条目激活
// 归 conf，改 etc 重启的刻意摩擦不破）；②激活后 FromPack 溯源保留（清单页/日志可辨
// 来源）；③CredsOverride 非 nil 即整体替换定义内 credentials（绑定态单源=DB）；
// ④未知 server 行无操作（包卸载后的残留行自然失活，不复活任何东西）。
func ApplyMCPOverlay(servers map[string]conf.MCPServer, overlay map[string]McpOverlay) map[string]conf.MCPServer {
	out := make(map[string]conf.MCPServer, len(servers))
	for name, s := range servers {
		out[name] = s
	}
	for name, o := range overlay {
		s, ok := out[name]
		if !ok {
			continue
		}
		if s.FromPack != "" {
			on := o.PackActivated
			s.Enabled = &on
		}
		if o.CredsOverride != nil {
			s.Credentials = append([]string(nil), o.CredsOverride...)
		}
		out[name] = s
	}
	return out
}

// StripUndeclaredRefs DB 覆盖引用软化（boot fail-fast 的 DB 侧豁免，批次一百八十七）：
// soft 集内 server 的 credentials 引用类型未声明（包未装/类型下线）时 WARN+剔除，
// 不杀进程——DB 态的生命周期比 conf 宽，坏行不得阻断启动；返回剔除明细（server+ref）
// 供调用方留痕。非 soft server 一概不动（conf 原生与包声明引用 fail-fast 语义不变）。
func StripUndeclaredRefs(servers map[string]conf.MCPServer, soft map[string]bool, hasType func(string) bool) []string {
	var stripped []string
	for name, s := range servers {
		if !soft[name] || len(s.Credentials) == 0 {
			continue
		}
		kept := make([]string, 0, len(s.Credentials))
		for _, ref := range s.Credentials {
			typ, _, _ := strings.Cut(ref, ":")
			if !hasType(typ) {
				stripped = append(stripped, fmt.Sprintf("%s: %s（类型未声明，覆盖引用已剔除）", name, ref))
				continue
			}
			kept = append(kept, ref)
		}
		s.Credentials = kept
		servers[name] = s
	}
	return stripped
}
```

- [ ] **Step 4: 跑测试过**：同 Step 2 命令 → PASS；`CGO_ENABLED=0 go test ./internal/agents/` 全绿。
- [ ] **Step 5: 提交**（可选随 Task 3 合并提交）。

### Task 3: service 治理写面——`SetMCPServerGovernance` + 清单行透出

**Files:**
- Modify: `internal/service/inventory_mcp.go`（McpRow 扩字段 + 新方法 + 注入缝）
- Modify: `internal/service/inventory_svc.go`（若 McpRow/注入缝落主文件则以实际为准）
- Test: `internal/service/inventory_mcp_gov_test.go`（新建）

**Interfaces:**
- Consumes: Task 1 的 model 列、Task 2 的解析器、既有 `s.resync`（=experts.Resync）、`s.mu`、`s.emit`。
- Produces:
  - `type McpGovernanceUpdate struct { Activated *bool; Credentials *[]string; ClearCredentials bool }`
  - `func (s *InventorySvc) SetMCPServerGovernance(ctx context.Context, server string, u McpGovernanceUpdate, operator string) error`
  - `func (s *InventorySvc) SetMCPConf(m map[string]conf.MCPServer)`（**无锁赋值**，注释注明「须持 s.mu（govApply 锁内）或 boot 单线程期」——共享锁裁定教训：govApply 在 s.mu 内被调，若本方法再取锁=自锁死锁）
  - 注入缝：`SetGovApply(func(ctx) error)`、`SetCredTypeOK(func(string) bool)`
  - McpRow 扩字段：`FromPack string`、`PackActivated bool`、`Credentials []string`、`CredsOverridden bool`

- [ ] **Step 1: 写失败测试**（sqlite 内存库，仿 inventory 既有测试的 db 装配；核心断言六例）：

```go
// 用例矩阵（每例独立 db）：
// 1. 未知 server → NotFoundError
// 2. conf 原生条目传 Activated → 报错「激活归 conf」
// 3. url 传输传 Credentials → 报错「url 传输不支持凭证引用」
// 4. 未声明类型引用 → 报错（credTypeOK 注入 false）
// 5. 合法激活：行落库（PackActivated=true）→ govApply 被调一次 → 事件 mcp_governance 发出
// 6. ClearCredentials=true → CredsOverride 回空串
```

- [ ] **Step 2: 跑测试确认失败**（方法未定义）。
- [ ] **Step 3: 实现**。要点（伪码级骨架，实码按既有 SetMCPServerEnabled :94-126 同形）：

```go
func (s *InventorySvc) SetMCPServerGovernance(ctx context.Context, server string, u McpGovernanceUpdate, operator string) error {
	s.mu.Lock(); defer s.mu.Unlock()
	cfg, ok := s.mcpServers[server]
	if !ok { return ekiterrors.NewNotFoundError(...) }
	if u.Activated != nil && cfg.FromPack == "" {
		return fmt.Errorf("server %s 为 conf 原生条目，激活归配置层（改 etc 后重启）", server)
	}
	if u.Credentials != nil {
		if cfg.URL != "" { return fmt.Errorf("url 传输不支持凭证引用（密钥走 headers $ENV）") }
		for _, ref := range *u.Credentials {
			typ, _, _ := strings.Cut(ref, ":")
			if s.credTypeOK != nil && !s.credTypeOK(typ) {
				return fmt.Errorf("凭证引用 %q 类型未声明", ref)
			}
		}
	}
	row, err := repo.GetMcpToggle(ctx, s.db, server); if err != nil { return err }
	if row == nil { row = &model.McpToggle{Server: server} }
	if u.Activated != nil { row.PackActivated = *u.Activated }
	if u.ClearCredentials { row.CredsOverride = "" } else if u.Credentials != nil {
		b, _ := json.Marshal(*u.Credentials); row.CredsOverride = string(b)
	}
	row.UpdatedBy, row.UpdatedAt = operator, time.Now()
	if err := repo.UpsertMcpToggle(ctx, s.db, row); err != nil { return err }
	if s.govApply != nil { if err := s.govApply(ctx); err != nil { return err } } // 行已落库，apply 失败下次 reload/boot 收敛（boot 同样应用覆盖层）
	s.emit("mcp_governance", "info", map[string]any{"server": server, "activated": row.PackActivated, "operator": operator})
	return nil
}
```

  McpRow 透出：`MCPServers()`（:138）循环内补 `FromPack: cfg.FromPack`、`Credentials: cfg.Credentials`；`PackActivated/CredsOverridden` 从 `repo.GetMcpToggle` 批量读（新增 `ListMcpToggles` 已有，循环外一次读入 map）。

- [ ] **Step 4: 跑测试过** + `CGO_ENABLED=0 go test ./internal/service/ -run Inventory -v`。
- [ ] **Step 5: eventbus 常量**（`internal/engine/eventbus/eventbus.go:118` 旁）：`EventMcpGovernance = "mcp_governance"`（emit 的字面量换常量——平台 slug 单源纪律）。

### Task 4: 组合根——池持有者 + 覆盖解析 + 热重建（run.go）

**Files:**
- Modify: `run.go`（:363 effectiveMCP 产出、:243 setupMCPPool 签名、:452 boot 调用、:737 SetRebuild 回调、run_services.go setupInventory :182）

**Interfaces:**
- Consumes: Task 2 解析器、`repo.ListMcpToggles`、既有 `setupMCPPool`。
- Produces（组合根局部，不外泄）：
  - `mcpRuntime{decls atomic.Value; pool atomic.Pointer[agentkitmcp.Pool]; effMu sync.Mutex; eff map[string]conf.MCPServer}`
  - `resolveEffective(ctx) (eff map[string]conf.MCPServer, soft map[string]bool, err error)`
  - `govApply(ctx) error`（重建池→换面→更新 experts/inventory 视图→预播种→Resync）

- [ ] **Step 1: setupMCPPool 加 soft 参数**：签名追加 `soft map[string]bool`；进入 fail-fast 循环前：

```go
if len(soft) > 0 {
	for _, note := range agents.StripUndeclaredRefs(servers, soft, func(typ string) bool { _, ok := credReg.Get(typ); return ok }) {
		log.Warnf("DB 覆盖引用软化: %s", note)
	}
}
```

- [ ] **Step 2: mcpRuntime + resolveEffective**（声明紧邻 setupMCPPool）：

```go
var mcpState mcpRuntime // 池与有效视图持有者（boot 装配；治理写面热换；SetRebuild 回调读）

resolveEffective := func(ctx context.Context) (map[string]conf.MCPServer, map[string]bool, error) {
	decls, _ := mcpState.decls.Load().(map[string]agents.MCPDecl)
	base := agents.EffectiveMCPServers(cfg.MCP.Servers, decls)
	rows, err := repo.ListMcpToggles(ctx, db)
	if err != nil { return nil, nil, err }
	overlay := map[string]agents.McpOverlay{}
	soft := map[string]bool{}
	for _, t := range rows {
		o := agents.McpOverlay{PackActivated: t.PackActivated}
		if t.CredsOverride != "" {
			var refs []string
			if json.Unmarshal([]byte(t.CredsOverride), &refs) == nil && len(refs) > 0 {
				o.CredsOverride, soft[t.Server] = refs, true
			}
		}
		overlay[t.Server] = o
	}
	return agents.ApplyMCPOverlay(base, overlay), soft, nil
}
```

- [ ] **Step 3: boot 重接线**（替换 :363 与 :452 两段）：

```go
mcpState.decls.Store(outcome.MCPDecls)                       // 原 effectiveMCP 行删除
eff, soft, err := resolveEffective(rootCtx); if err != nil { return err }
for _, note := range agents.StripUndeclaredRefs(eff, soft, func(typ string) bool { _, ok := credReg.Get(typ); return ok }) {
	log.Warnf("DB 覆盖引用软化: %s", note) // 剔除明细必须留痕——静默丢弃会让绑定生命周期失守
}
pool, stagedRefs, stagedOut, err := setupMCPPool(rootCtx, eff, ..., soft)
mcpState.pool.Store(pool); mcpState.setEff(eff)
```

  后续全部 `pool` 引用点（:647 sched.Deps、oauth 块）改读 `mcpState.pool.Load()`。
- [ ] **Step 4: SetRebuild 回调改读持有者**（:741-742）：

```go
nrnr := buildRunner(next.Reg, mcpState.pool.Load(), models, ...)
...
old.Pool = mcpState.pool.Load()
```

- [ ] **Step 5: govApply 闭包**（experts/inventory 就绪后装配，注入 inventory）：

```go
govApply := func(ctx context.Context) error {
	eff, soft, err := resolveEffective(ctx); if err != nil { return err }
	for _, note := range agents.StripUndeclaredRefs(eff, soft, func(typ string) bool { _, ok := credReg.Get(typ); return ok }) {
		log.Warnf("DB 覆盖引用软化: %s", note)
	}
	newPool, _, _, err := setupMCPPool(ctx, eff, ..., soft); if err != nil { return err }
	if old := mcpState.pool.Swap(newPool); old != nil {
		log.Infof("MCP 池已热换面（旧池不 Close 对齐运行时禁用先例，闲置回收兜底）")
	}
	mcpState.setEff(eff)
	experts.SetMCPConf(eff)      // requires_mcp 警告数据源跟着活
	inventory.SetMCPConf(eff)    // 无锁赋值：govApply 在 inventory s.mu 锁内被调（Task 3 注释呼应）
	inventory.PreseedMCPToolMetrics()
	return experts.Resync()      // SetRebuild 回调此刻读新池重建 Runner → sched.Swap
}
inventory.SetGovApply(govApply)
inventory.SetCredTypeOK(func(typ string) bool { _, ok := credReg.Get(typ); return ok })
```

- [ ] **Step 6: setupInventory 探针改持有者**（run_services.go :192-194）：

```go
inventory.SetMCPStatusProvider(func(ctx context.Context, server string) mcpclient.ServerStatus {
	p := mcpState.pool.Load(); if p == nil { return mcpclient.ServerStatus{Status: "off"} }
	... // 原 ProbeServerStatus 两分支不动，pool 换 p；effectiveMCP[server].Auth 判定改 mcpState.eff()
})
```

- [ ] **Step 7: 验证**：`CGO_ENABLED=0 go build ./...` + `CGO_ENABLED=0 go test ./internal/service/ ./internal/agents/`（组合根 main 包无单测，靠 Task 3 注入缝测试 + Task 8 沙盘实弹——runApp 组合根终态纪律：不为此拆测试缝）。

### Task 5: IDL 扩面 + regen 成对 + handler

**Files:**
- Modify: `idl/mcp.thrift`（McpServerView +4 字段；新增 SetMcpGovernanceReq/McpGovernanceView）
- Modify: `idl/bianque.thrift:227` 后（新路由行）
- Modify: `biz/handler/bianque/bianque_api.go:761` 后（SetMcpGovernance，仿 SetMcpEnabled 形态）
- 生成件：`make idl-gen && make ts-gen`（**成对，禁手编 web/src/types/api**）

- [ ] **Step 1: IDL**：

```thrift
    // McpServerView 追加（21-24）：
    21: string from_pack        (api.json="from_pack")        // 声明来源包（空=conf 原生）
    22: bool pack_activated     (api.json="pack_activated")   // 包声明 server 激活位（DB 覆盖层）
    23: list<string> credentials (api.json="credentials")     // 生效凭证绑定（定义或覆盖后）
    24: bool creds_overridden   (api.json="creds_overridden") // 绑定被 DB 覆盖中

struct SetMcpGovernanceReq {
    1: string server             (api.json="server")
    2: optional bool activated   (api.json="activated")          // 仅包声明条目可改
    3: optional list<string> credentials (api.json="credentials") // 绑定覆盖（整体替换）
    4: optional bool clear_credentials (api.json="clear_credentials") // 撤覆盖跟随定义
}
struct McpGovernanceView {
    1: string server (api.json="server")
    2: bool activated (api.json="activated")
}
```

  `idl/bianque.thrift`：`mcp.McpGovernanceView SetMcpGovernance(1: mcp.SetMcpGovernanceReq req) (api.post="/api/v1/mcp/governance")`。
- [ ] **Step 2: regen 成对 + 检查**：`make idl-gen && make ts-gen`；**核验生成 Go 结构 optional 字段是否指针化**——非指针（absent 不可辨）则退「显式三字段」形态（activated_set bool + activated bool、credentials_set bool + credentials、clear_credentials），同步改 IDL 重跑；idl-gen 追出的 overview/activity 空 stub 按一百七十一程序删。
- [ ] **Step 3: handler**（仿 :761 SetMcpEnabled：bind→service 调用→信封；operator 取法同 SetMcpEnabled）。
- [ ] **Step 4: 验证**：`CGO_ENABLED=0 go test ./biz/...`（TS 契约测试拦截漂移=绿才算 regen 成对）。

### Task 6: web——api 客户端 + McpView 治理 UI

**Files:**
- Modify: `web/src/api/inventory.ts`（setMcpGovernance）
- Modify: `web/src/components/mcp/McpView.tsx`
- Test: `web/src/components/mcp/McpView.test.tsx`（扩展）

- [ ] **Step 1: 客户端**：

```ts
// MCP server 治理（批次一百八十七）：激活位/凭证绑定 DB 覆盖。undefined=不改动该轴。
export function setMcpGovernance(
  name: string,
  patch: { activated?: boolean; credentials?: string[]; clear_credentials?: boolean },
): Promise<{ name: string; activated: boolean }> {
  return post(`${BASE}/mcp/governance`, { name, ...patch });
}
```

- [ ] **Step 2: McpView**：①来源列：`from_pack` 非空行加 Tag「包 <from_pack>」，未激活灰 Tag「未激活」+主操作按钮「激活」（`Popconfirm` 确认，文案含治理红线「激活后工具面立即对已授权专家可见」）；已激活行「停用激活」。②绑定列：`credentials` 空显示「未绑定」；行内「绑定凭证」打开小弹层：Select multiple，options=凭证实例清单（`listCredentials` 按 type 分组，每实例 `type:name`，每组首项 `type:*` 通配）+「清除覆盖（跟随定义）」按钮（`clear_credentials: true`）；`creds_overridden` 行加 Tag「已覆盖」。③既有运行时启停列不动（两态语义并存：激活位管池装配，运行时禁用管工具可见性，行内 Status 文案区分）。
- [ ] **Step 3: vitest**（jsdom，mock api 模块）：包行渲染未激活 Tag、激活按钮调 `setMcpGovernance(name,{activated:true})`、绑定弹层提交调 `{credentials:[...]}`、清除覆盖调 `{clear_credentials:true}` 四断言。
- [ ] **Step 4: 验证**：`cd web && npx tsc --noEmit && npm run lint && npx vitest run src/components/mcp src/api`。

### Task 7: 全量验证

- [ ] `CGO_ENABLED=0 go test ./...` 全绿（并行 WIP 存量红以 git stash 对照或预存基线豁免——动手前先跑一次记基线）。
- [ ] `make lint` 0；`make architecture-check` 过（agents 不新增 model/repo 导入）。
- [ ] `make console-build` + `CGO_ENABLED=0 go build ./...` **成对**。

### Task 8: 沙盘实弹 + 台账 + 提交

- [ ] **领号**：读 `BATCHES.md` 尾行确认一百八十七未被占，追加领号行。
- [ ] **沙盘**：动手前 `ls -lt /tmp/bianque-e2e-*-assert.log` 辨并行占用，选 8987 段起沙盘（config-local）；`mint` 管理凭证（`./bianque -env dev -mint <user>` 同法）。
- [ ] **实弹三连**（curl，走 `/api/v1` + Bearer）：
  1. 沙盘 experts 任一包置 `mcp/testsvc.yaml`（`definition: {command: ["${BQ_TOOLS_BIN}", "scriptx"]}`，sandbox-only 不提交）→ reload → `GET /mcp` 断言该行 `from_pack` 非空、`enabled=false`、状态 off；
  2. `POST /mcp/governance {server:"testsvc", activated:true}` → `GET /mcp` 断言 `enabled=true` + bq_event 有 `mcp_governance`；
  3. `POST /mcp/governance {server:"testsvc", credentials:["gitlab:*"]}`（若沙盘有 gitlab 类型；否则用任一已装类型）→ 断言 `creds_overridden=true`；再 `{server:"testsvc", activated:false}` 回滚断言 enabled=false。负例：`{server:"sysprobe", activated:true}`（conf 原生）必须 4xx。
- [ ] **e2e 不跑**：新端点属新增面，存量段零触（A31 nomcp 段不涉）；实弹以沙盘 curl 三连为准。
- [ ] `CHANGELOG.md` 补条目；`git add <本批具体路径>` 提交（feat(service+mcp): 批次一百八十七 …）。
