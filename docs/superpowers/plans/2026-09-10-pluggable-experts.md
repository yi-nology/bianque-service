# 专家可插拔体系（外置领域包+页面启停）Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 实现 docs/superpowers/specs/2026-09-10-pluggable-experts-design.md——bianque 平台化：专家全外置为领域包（experts/ 目录，二进制只带 init 种子），控制台新增「专家」页（名册/启停/重载），启停经落库+闸门全链生效。

**Architecture:** 三段式——①包加载层（`agents.LoadExperts(fs.FS)` 解析 pack.yaml/agent.yaml/disambiguation.yaml，扩展校验矩阵，产出 Registry+RoutingTable+Plugboard 快照）；②启停层（`bq_expert_toggle` 表 + `agents.Plugboard` 原子视图 + `ExpertSvc`，闸门点：IntentRouter 各层/消歧旁路/扇出构建/runAgentStep 兜底）；③接口层（hz 三端点 + 前端专家页）。reload=重扫目录→校验→重建 Guard/Runner/IntentRouter→原子 Swap。

**Tech Stack:** Go 1.x + GORM（SQLite/PG 双方言）+ hz(thrift) + agentkit（LLM 路由/MCP）；前端 React18+antd+zustand+vitest（只用 pnpm）。

## Global Constraints

- spec：`docs/superpowers/specs/2026-09-10-pluggable-experts-design.md`（§10 决策表是行为契约）
- 插拔语义：三道前置闸（路由命中/消歧分支/扇出构建）+ runAgentStep 统一兜底闸；trace 留痕 layer=`plug`
- 锁定：`platform/ask-ops` 平台固定锁；P0 条目默认锁；引用闭包锁（硬规则 target=`workflow/fault-diagnosis` + 全部消歧 target 必须 `pluggable: false`）
- `workflow/` 前缀=平台保留命名空间，包内声明即校验失败；priority/layer/kind 枚举平台固定，route_group 合法清单数据化在 `_shared/agents.yaml`
- 跨包冲突：route_keywords/symptoms 同层重复=失败、跨层=警告；消歧 keyword 跨包重复=失败；同层多命中排序=（包名字典序，包内声明序）
- 包文件路径引用必须 `fs.ValidPath`（禁 `..`/绝对路径），交叉引用仅 `_shared/` 前缀
- api_version 门：包 `api_version != 1` 主版本不符=失败（`PackAPIVersion=1`）
- 前端只用 pnpm（npm 因 ~/.npmrc 挂死）；go:embed 变更须重编译；8900 端口常有用户真实实例，手工验证用 `BQ_LLM_MOCK=1` + 独立端口/独立 sqlite
- 用户可能中途自行提交/编辑文件：**git add 一律按路径**；Edit 撞 "modified since read" 先重读再叠加
- 每 Task 结束 `go build ./... && go test ./...`（或对应范围）必须绿；e2e 存量 54 项到 Task 8 前不允许语义退化

---

### Task 1: seed/ 领域包内容迁移（纯数据，Go 零改动）

**Files:**
- Create: `internal/agents/seed/_shared/agents.yaml`（全局配置：api_version + route_groups）
- Create: `internal/agents/seed/_shared/scheduler.yaml`（ops-scheduler def 原文迁入）
- Create: `internal/agents/seed/_shared/prompts/platform-matrix.md`（自 prompts/shared/platform-matrix.md 复制）
- Create: `internal/agents/seed/os-basics/pack.yaml`、`disambiguation.yaml`、19 个专家目录（各 `agent.yaml`+`prompt.md`，可选 `ui.yaml` 暂不建）
- 旧路径 `internal/agents/defs/**`、`prompts/**`、`agents.yaml` 本任务**保留不动**（Task 5 才删）

**Interfaces:**
- Produces: seed/ 目录结构=加载器（Task 2）的输入契约。专家目录名=slug 尾段（如 `io-analysis`）；`agent.yaml` = 原 def 字段 + 原 agents.yaml 路由条目字段合并；`pluggable` 字段按 spec §2.1 补写（security-assistant=P0 显式 `false`；ask-ops 显式 `false`；fault-diagnosis 显式 `false`——闭包锁也要求，但显式声明可读；其余缺省 true 不写）

- [ ] **Step 1: 写迁移脚本并执行**

Create `scripts/migrate-seed.py`（一次性，执行后保留供追溯）：

```python
#!/usr/bin/env python3
"""defs+agents.yaml+prompts → seed/os-basics 领域包。一次性迁移，幂等（先清 seed/ 再生成）。"""
import shutil, yaml, pathlib, re

ROOT = pathlib.Path(__file__).resolve().parent.parent
AG = ROOT / "internal/agents"
SEED = AG / "seed"
if SEED.exists():
    shutil.rmtree(SEED)

routing = yaml.safe_load((AG / "agents.yaml").read_text())
routes = {r["slug"]: r for r in routing["agents"]}
disamb = routing["disambiguation"]

# defs 分包：specialists/*+workflow/*+platform/* 进 os-basics；ops-scheduler/compliance 平台级进 _shared
PACK_OF = {}   # slug -> pack name
EXPERTS = []   # (pack, dirname, def_yaml)
for f in sorted((AG / "defs").rglob("*.yaml")):
    d = yaml.safe_load(f.read_text())
    rel = f.relative_to(AG / "defs").with_suffix("")
    slug = d["slug"]
    if slug == "workflow/ops-scheduler" or f.name == "ops-scheduler.yaml":
        continue  # 平台调度器，单独处理
    if rel.parts[0] in ("compliance",):
        continue  # 治理节点随 _shared（change-control/post-verify）
    tail = slug.split("/")[-1]
    PACK_OF[slug] = "os-basics"
    EXPERTS.append(("os-basics", tail, d, f))

seed_pack = SEED / "os-basics"
seed_shared = SEED / "_shared"
seed_pack.mkdir(parents=True)
(seed_shared / "prompts").mkdir(parents=True)

# 1) pack.yaml / _shared/agents.yaml
(seed_pack / "pack.yaml").write_text(yaml.safe_dump(
    {"api_version": 1, "name": "os-basics", "version": "1.0.0",
     "description": "Linux/Unix 基础诊断参考包（bianque seed）"}, allow_unicode=True, sort_keys=False))
(seed_shared / "agents.yaml").write_text(yaml.safe_dump(
    {"api_version": 1,
     "route_groups": ["system", "storage", "network", "middleware", "infra",
                       "security", "offline", "tooling", "knowledge", "status_query"]},
    allow_unicode=True, sort_keys=False))

# 2) _shared/scheduler.yaml = ops-scheduler def 原文
shutil.copy(AG / "defs/ops-scheduler.yaml", seed_shared / "scheduler.yaml")
for n in ("change-control", "post-verify"):
    src = AG / f"defs/compliance/{n}.yaml"
    shutil.copy(src, seed_shared / f"{n}.yaml")
    pd = src.read_text().replace("prompt_file: compliance/", "prompt_file: _shared/prompts/")
    (seed_shared / f"{n}.yaml").write_text(pd)

# 3) 专家目录：agent.yaml = def + 路由条目合并；prompt 迁移 + 路径改写
LOCKED = {"specialists/security-assistant", "platform/ask-ops", "workflow/fault-diagnosis"}
for pack, tail, d, f in EXPERTS:
    slug = d["slug"]
    out = seed_pack / tail
    out.mkdir()
    merged = dict(d)
    if slug in routes:
        merged.update(routes[slug])   # route_priority/keywords/group/domain/symptoms/route_desc/want_plan
    if slug in LOCKED:
        merged["pluggable"] = False   # 闭包锁目标与 P0 显式声明；其余条目缺省 true 不写
    pf = merged.get("prompt_file", "")
    if pf:
        merged["prompt_file"] = "prompt.md"
        inc = merged.get("prompt_includes") or []
        merged["prompt_includes"] = [i.replace("shared/", "_shared/prompts/") for i in inc]
        src_md = AG / "prompts" / pf
        text = src_md.read_text()
        text = re.sub(r"shared/platform-matrix", "_shared/prompts/platform-matrix", text)
        (out / "prompt.md").write_text(text)
    (out / "agent.yaml").write_text(yaml.safe_dump(merged, allow_unicode=True, sort_keys=False))

# 4) 共享 prompt 段
shutil.copy(AG / "prompts/shared/platform-matrix.md", seed_shared / "prompts/platform-matrix.md")

# 5) disambiguation.yaml（原序保留）
(seed_pack / "disambiguation.yaml").write_text(yaml.safe_dump(
    {"disambiguation": disamb}, allow_unicode=True, sort_keys=False))
print("seed 迁移完成:", len(EXPERTS), "专家")
```

Run: `python3 scripts/migrate-seed.py && find internal/agents/seed -type f | wc -l`
Expected: 输出 `seed 迁移完成: 17 专家`（20 defs − ops-scheduler − compliance×2 = 17；含 websearch/heal-execute 等非路由条目），seed 文件数 ≈ 17×2+5+1

- [ ] **Step 2: 人工抽查合并结果**

Run: `cat internal/agents/seed/os-basics/io-analysis/agent.yaml`
Expected: 含原 def 全字段（slug/name/layer/kind/temperature/max_iterations/prompt_file: prompt.md/prompt_includes: [_shared/prompts/platform-matrix.md]/tools/dispatch_allow）+ 路由字段（route_priority: P6/route_group: storage/route_keywords/symptoms/domain），无 pluggable 字段（缺省 true）
Run: `grep -l "pluggable" internal/agents/seed/os-basics/*/agent.yaml`
Expected: 仅 security-assistant / ask-ops / fault-diagnosis 三个，且值为 false
Run: `head -20 internal/agents/seed/os-basics/disambiguation.yaml`
Expected: disambiguation 列表与原 agents.yaml 逐条一致（审计/报错/检查/切换）

- [ ] **Step 3: 确认 Go 侧零改动仍编译测试绿**

Run: `go build ./... && go test ./internal/agents/`
Expected: PASS（旧加载器仍读旧路径）

- [ ] **Step 4: Commit**

```bash
git add internal/agents/seed scripts/migrate-seed.py
git commit -m "feat(平台化): seed 领域包内容迁移——defs+agents.yaml+prompts 重组为 os-basics 包（数据先行，加载器后续接入）"
```

---

### Task 2: agents 包加载器 LoadExperts + Registry fs.FS 化 + 校验矩阵扩展 + Plugboard

**Files:**
- Create: `internal/agents/packs.go`（PackManifest/PackMeta/LoadExperts/路径与冲突校验）
- Create: `internal/agents/plugboard.go`
- Modify: `internal/agents/registry.go`（AgentDef 加 Pluggable/baseDir/extras；Registry 加 assets fs.FS；Prompt() 改读 assets；NewRegistry 扩展校验）
- Modify: `internal/agents/routing.go`（RouteEntry 加 pack 字段；LoadRoutingTable 支持自定义组合法清单与跨包冲突判定；导出 `HardRuleTarget = "workflow/fault-diagnosis"`）
- Test: `internal/agents/packs_test.go`（新）、既有 `registry_test.go`/`routing_test.go` 保持绿

**Interfaces:**
- Produces:
  - `func LoadExperts(fsys fs.FS, maxDepth int) (*Registry, *RoutingTable, []PackMeta, []string, error)`（fsys 根=experts/ 目录；返回警告=跨层重复词；error=任何硬校验失败）
  - `const PackAPIVersion = 1`；`type PackMeta struct { Name, Dir, Description string; APIVersion int; Experts []string }`
  - `func (d *AgentDef) Locked() bool`；`d.Extras map[string]string`（ui.yaml）
  - `type Plugboard struct{}`：`func NewPlugboard(all []string, disabled map[string]bool) *Plugboard`、`func (p *Plugboard) Enabled(slug string) bool`（nil 接收器=全部启用）、`func (p *Plugboard) Disabled() []string`
  - `func (r *Registry) PackOf(slug string) string`

- [ ] **Step 1: 写失败测试 packs_test.go**

测试用 `testing/fstest.MapFS` 构造最小双包布局（os-basics 精简版：2 专家+1 消歧+1 组清单；k8s-demo 包 1 专家验证跨包规则）：

```go
package agents

import (
	"testing"
	"testing/fstest"
)

func packFS() fstest.MapFS {
	return fstest.MapFS{
		"_shared/agents.yaml": f("api_version: 1\nroute_groups: [storage, container]\n"),
		"_shared/scheduler.yaml": f("slug: workflow/ops-scheduler\nname: 调度\nlayer: primary\nkind: engine\ndispatch_allow: []\n"),
		"os-basics/pack.yaml":     f("api_version: 1\nname: os-basics\nversion: 1.0.0\n"),
		"os-basics/disk/agent.yaml": f("slug: specialists/disk\nname: 磁盘\nlayer: expert\nkind: stub\nroute_priority: P6\nroute_group: storage\nsymptoms: [磁盘满]\n"),
		"os-basics/net/agent.yaml":  f("slug: specialists/net\nname: 网络\nlayer: expert\nkind: stub\nroute_priority: P6\nroute_group: system\nsymptoms: [断网]\n"),
		"os-basics/disambiguation.yaml": f("disambiguation:\n  - keyword: 检查\n    rules:\n      - {context: [\"*\"], target: specialists/disk}\n"),
		"k8s/pack.yaml":           f("api_version: 1\nname: k8s\nversion: 0.1.0\n"),
		"k8s/pod/agent.yaml":      f("slug: specialists/pod\nname: Pod\nlayer: expert\nkind: stub\nroute_priority: P6\nroute_group: container\nsymptoms: [pod重启]\n"),
	},
}

func f(s string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(s)} }

func TestLoadExpertsHappyPath(t *testing.T) {
	reg, tbl, metas, warns, err := LoadExperts(packFS(), 5)
	if err != nil || len(warns) != 0 {
		t.Fatalf("load: %v warns=%v", err, warns)
	}
	if len(metas) != 2 || reg.PackOf("specialists/pod") != "k8s" {
		t.Fatalf("metas=%v packOf=%v", metas, reg.PackOf("specialists/pod"))
	}
	if _, ok := tbl.BySlug("specialists/disk"); !ok {
		t.Fatal("disk 未登记路由")
	}
	// 注册即授权：主调度器 dispatch_allow 自动含全部路由条目
	sched, _ := reg.Get("workflow/ops-scheduler")
	if len(sched.DispatchAllow) != 3 {
		t.Fatalf("auto-grant 失败: %v", sched.DispatchAllow)
	}
	// 消歧闭包锁：disk 被消歧引用 → 必须 locked
	d, _ := reg.Get("specialists/disk")
	if !d.Locked() {
		t.Fatal("消歧 target 未被闭包锁定")
	}
}

func TestLoadExpertsAPIVersionGate(t *testing.T) {
	bad := fstest.MapFS{"p/pack.yaml": f("api_version: 2\nname: p\n")}
	if _, _, _, _, err := LoadExperts(bad, 5); err == nil {
		t.Fatal("api_version 主版本不符未拦截")
	}
}

func TestLoadExpertsWorkflowReserved(t *testing.T) {
	bad := packFS()
	bad["k8s/chain/agent.yaml"] = f("slug: workflow/k8s-chain\nname: x\nlayer: flow\nkind: engine\n")
	if _, _, _, _, err := LoadExperts(bad, 5); err == nil {
		t.Fatal("workflow/ 保留命名空间未拦截")
	}
}

func TestLoadExpertsSameLayerConflict(t *testing.T) {
	bad := packFS()
	bad["k8s/dup/agent.yaml"] = f("slug: specialists/dup\nname: d\nlayer: expert\nkind: stub\nroute_priority: P6\nroute_group: container\nsymptoms: [磁盘满]\n")
	if _, _, _, _, err := LoadExperts(bad, 5); err == nil {
		t.Fatal("同层 symptoms 跨包重复未拦截")
	}
}

func TestLoadExpertsCrossLayerWarn(t *testing.T) {
	fs2 := packFS()
	fs2["k8s/pod/agent.yaml"] = f("slug: specialists/pod\nname: Pod\nlayer: expert\nkind: stub\nroute_priority: P2\nroute_group: container\nroute_keywords: [磁盘满]\n")
	_, _, _, warns, err := LoadExperts(fs2, 5)
	if err != nil {
		t.Fatalf("跨层重复不应失败: %v", err)
	}
	if len(warns) == 0 {
		t.Fatal("跨层重复未产生警告")
	}
}

func TestLoadExpertsPathEscape(t *testing.T) {
	bad := packFS()
	bad["os-basics/disk/agent.yaml"] = f("slug: specialists/disk\nname: 磁盘\nlayer: expert\nkind: llm\nprompt_file: ../../etc/passwd\nmax_iterations: 3\n")
	if _, _, _, _, err := LoadExperts(bad, 5); err == nil {
		t.Fatal("prompt_file 路径逃逸未拦截")
	}
}

func TestPlugboard(t *testing.T) {
	p := NewPlugboard([]string{"a", "b"}, map[string]bool{"b": true})
	if p.Enabled("a") || p.Enabled("b") || p.Enabled("c") {
		t.Fatal("plug 语义错误") // c 不在册视为禁用（兜底闸必须拦未登记 slug？不——未登记 slug 走注册表错误，plug 视图只管登记过的；未登记视为启用）
	}
}
```

注意最后一测的语义修正：`Enabled` 对**未登记 slug 返回 true**（兜底闸只拦"登记过但被禁"的；未登记是 Reg.Get 的错误路径）。按此修断言：

```go
func TestPlugboard(t *testing.T) {
	p := NewPlugboard([]string{"a", "b"}, map[string]bool{"b": true})
	if !p.Enabled("a") || p.Enabled("b") || !p.Enabled("unknown") {
		t.Fatal("plug 语义错误")
	}
	var nilPlug *Plugboard
	if !nilPlug.Enabled("a") {
		t.Fatal("nil plug 应全启用（测试兼容）")
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/agents/ -run TestLoadExperts -v`
Expected: FAIL（LoadExperts undefined）

- [ ] **Step 3: 实现 plugboard.go**

```go
package agents

import "sync/atomic"

// Plugboard 专家插拔视图（登记 slug → 是否启用）。并发安全；nil 指针=全启用（测试/未接插拔时兼容）。
type Plugboard struct {
	v atomic.Pointer[map[string]bool] // value: slug→enabled
}

// NewPlugboard 构造：all=登记 slug 全集；disabled=被禁集合（含已卸载 slug 时忽略）。
func NewPlugboard(all []string, disabled map[string]bool) *Plugboard {
	m := make(map[string]bool, len(all))
	for _, s := range all {
		m[s] = true
	}
	for s := range disabled {
		if _, ok := m[s]; ok {
			m[s] = false
		}
	}
	p := &Plugboard{}
	p.v.Store(&m)
	return p
}

// Enabled 是否启用。未登记 slug 返回 true（注册表校验是它的错误路径，插拔不越权）。
func (p *Plugboard) Enabled(slug string) bool {
	if p == nil {
		return true
	}
	if m := p.v.Load(); m != nil {
		if en, ok := (*m)[slug]; ok {
			return en
		}
	}
	return true
}

// Disabled 返回被禁 slug 列表（诊断/展示用，按 map 序无稳定排序必要）。
func (p *Plugboard) Disabled() []string {
	var out []string
	if m := p.v.Load(); m != nil {
		for s, en := range *m {
			if !en {
				out = append(out, s)
			}
		}
	}
	return out
}
```

- [ ] **Step 4: 实现 packs.go 核心**

```go
package agents

import (
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"
	"sync/atomic"

	"gopkg.in/yaml.v3"
)

// PackAPIVersion 当前平台领域包契约版本（spec §2.2 api_version 门）。
const PackAPIVersion = 1

// HardRuleTarget 硬规则（处置/执行意图）固定引用的治理链入口——引用闭包锁定的锚点之一。
const HardRuleTarget = "workflow/fault-diagnosis"

type PackManifest struct {
	APIVersion  int    `yaml:"api_version"`
	Name        string `yaml:"name"`
	Version     string `yaml:"version"`
	Description string `yaml:"description"`
}

type PackMeta struct {
	Name        string
	Dir         string
	Description string
	APIVersion  int
	Experts     []string
}

// LoadExperts 扫描 experts 根（fsys）：_shared 全局配置 + 各领域包。全量校验过了才构建
// Registry+RoutingTable（fail-fast）；返回 warnings=跨层重复词等非致命问题。
func LoadExperts(fsys fs.FS, maxDepth int) (*Registry, *RoutingTable, []PackMeta, []string, error) {
	sharedRaw, err := fs.ReadFile(fsys, path.Join("_shared", "agents.yaml"))
	if err != nil {
		return nil, nil, nil, nil, fmt.Errorf("读取 _shared/agents.yaml: %w", err)
	}
	var shared struct {
		APIVersion  int      `yaml:"api_version"`
		RouteGroups []string `yaml:"route_groups"`
	}
	if err := yaml.Unmarshal(sharedRaw, &shared); err != nil {
		return nil, nil, nil, nil, fmt.Errorf("_shared/agents.yaml: %w", err)
	}

	dirs, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, nil, nil, nil, err
	}
	var packs []string
	for _, d := range dirs {
		if d.IsDir() && !strings.HasPrefix(d.Name(), "_") {
			packs = append(packs, d.Name())
		}
	}
	sort.Strings(packs) // 包名字典序：跨包判定与条目排序都与加载顺序无关

	var defs []*AgentDef
	var entries []*RouteEntry
	var disamb []DisambigRule
	var metas []PackMeta
	packOf := map[*AgentDef]string{}
	kwOwner := map[string]struct{ prio, pack string }{}   // 关键词/症状 → 首登
	disambOwner := map[string]string{}                    // 消歧 keyword → pack
	var warns []string

	for _, pack := range packs {
		meta, err := loadPack(fsys, pack, &defs, &entries, &disamb, packOf, kwOwner, disambOwner, &warns)
		if err != nil {
			return nil, nil, nil, nil, fmt.Errorf("包 %s: %w", pack, err)
		}
		metas = append(metas, *meta)
	}

	reg, err := NewRegistry(defs, maxDepth)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	reg.assets = fsys
	reg.packOf = packOf

	// 注册即授权：主调度器（layer=primary）dispatch_allow 自动并入全部路由条目 slug。
	autoGrantPrimary(reg, entries)

	// 引用闭包锁（spec §2.1）：硬规则 target + 全部消歧 target 必须存在且 locked。
	if err := closureLock(reg, entries, disamb); err != nil {
		return nil, nil, nil, nil, err
	}

	tbl, err := LoadRoutingTableGroups(buildTableYAML(entries, disamb), reg, shared.RouteGroups, warns)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	return reg, tbl, metas, warns, nil
}
```

`loadPack`：读 `pack.yaml`（api_version 门：`APIVersion != PackAPIVersion && APIVersion/PackAPIVersion >= 1 || APIVersion < PackAPIVersion` → 主版本判 `APIVersion/PackAPIVersion != 1` 报错，次版本漂移追加 warning）；遍历专家子目录读 `agent.yaml`——同一份 bytes 先 `yaml.Unmarshal` 进 `AgentDef` 再进 `RouteEntry`（字段不相交，slug 除外）；可读 `ui.yaml` 进 `def.Extras`。每个 def 记 `baseDir=<pack>/<expert>`。路径校验：`fs.ValidPath(ref) && !strings.HasPrefix(ref, "/") && !strings.Contains(ref, "..")`，且交叉引用必须 `_shared/` 前缀、其余相对 baseDir。专家 slug 若 `workflow/` 前缀 → 报错（保留命名空间）。消歧 keyword 查 `disambOwner` 跨包重复 → 报错。keywords/symptoms 逐词查 `kwOwner`：同包重复忽略（沿用现状）、跨包同 priority → 报错、跨包异 priority → warnings 追加。

`closureLock`：目标集 = {HardRuleTarget} ∪ 每条消歧规则的 target（跳过 action=clarify）；对每个目标 `reg.Get` 不存在 → 报错；`!def.Locked()` → **自动置锁并加 warning**（数据迁移期包里漏写 pluggable 的容错——校验失败会卡死用户装包，自动闭锁+警示更符合"引用即基座"语义）。

`autoGrantPrimary`：找 `layer=primary` 的 def，`DispatchAllow = dedup(DispatchAllow ∪ entry slugs)`（自动授权后的静态最深链校验在 NewRegistry 内做，需把 autoGrant 提到 NewRegistry 之前——实现时把「收集 entries→autoGrant→NewRegistry」的顺序保持如上即可，NewRegistry 的 defs 参数此时已带扩好的 allow）。

`buildTableYAML`：把 entries/disamb 重新序列化为 RoutingTable 的 yaml 形态（或重构 LoadRoutingTable 直收结构体——**采用后者**：抽出 `parseAndValidate(tbl *RoutingTable, reg *Registry, groups []string, warns *[]string) error`，`LoadRoutingTable(data, reg)` 保持旧签名=旧 validGroups 默认值+nil warns，`LoadRoutingTableGroups(data, reg, groups, warns)` 新签名；packs.go 直接 yaml.Unmarshal 进 RoutingTable 后调 parseAndValidate）。

- [ ] **Step 5: registry.go / routing.go 配套修改**

registry.go：
- `AgentDef` 增：`Pluggable *bool yaml:"pluggable"`、`Extras map[string]string yaml:"-"`、`baseDir string yaml:"-"`
- `func (d *AgentDef) Locked() bool { return d.Pluggable != nil && !*d.Pluggable }`
- `Registry` 增 `assets fs.FS`、`packOf map[*AgentDef]string` 字段；`Prompt()` 改：主文件 `path.Join(def.baseDir, def.PromptFile)`、include 若 `_shared/` 前缀直接用否则 `path.Join(def.baseDir, inc)`，从 `r.assets` 读（`LoadFS` 旧路径给 assets 塞一个以 defs/prompts 旧布局适配的 fstest 兼容层——**实现取简**：LoadFS 里构造 `adapterFS` 把旧 `prompts/x` 映射为旧 def baseDir="prompts" 下相对路径，见 Task 5 删除）
- `NewRegistry` 增两条校验：P0 条目 def 必须 `Locked()`（枚举 entries 由调用方传入或校验挪到 parseAndValidate——**放 parseAndValidate**，NewRegistry 不动）
- `func (r *Registry) PackOf(slug string) string`

routing.go：
- `RouteEntry` 增 `pack string yaml:"-"`；`validGroups` 改为默认清单变量，`parseAndValidate(tbl, reg, groups []string, warns *[]string)` 接收外部清单（nil=默认）
- 校验矩阵新增：P0 条目 locked 检查；同层跨包关键词重复（在 packs.go 已做，这里不重复）
- 条目排序 `entries` 改为 (priorityRank, pack, 登记序)——登记序已由 packs.go 的包名字典序保证，故排序键不变即可，注释写明

- [ ] **Step 6: 跑测试过 + 全包回归**

Run: `go test ./internal/agents/ -v`
Expected: 新 7 测全 PASS，既有 registry/routing 测试 PASS
Run: `go build ./...`
Expected: 无编译错误

- [ ] **Step 7: Commit**

```bash
git add internal/agents/packs.go internal/agents/packs_test.go internal/agents/plugboard.go internal/agents/plugboard_test.go internal/agents/registry.go internal/agents/routing.go
git commit -m "feat(平台化): 领域包加载器 LoadExperts——pack.yaml/api_version 门/注册即授权/引用闭包锁/跨包冲突分层判定/Plugboard 原子视图"
```

---

### Task 3: bq_expert_toggle 表 + ExpertSvc（List/SetEnabled/Reload）

**Files:**
- Modify: `internal/model/models.go`（+ExpertToggle）
- Modify: `internal/repo/repo.go`（Migrate + 三个 toggle 函数）
- Create: `internal/agents/snapshot.go`（SnapshotStore）
- Create: `internal/service/expert_svc.go`
- Test: `internal/service/expert_svc_test.go`

**Interfaces:**
- Consumes: Task 2 的 `LoadExperts`/`Plugboard`
- Produces:
  - `type Snapshot struct { Reg *agents.Registry; Table *agents.RoutingTable; Plug *agents.Plugboard; Metas []agents.PackMeta }`、`type SnapshotStore struct{}`：`Load() *Snapshot`、`Store(*Snapshot)`
  - `type ExpertSvc struct`：`func NewExpertSvc(db *gorm.DB, store *agents.SnapshotStore) *ExpertSvc`；`func (s *ExpertSvc) SetRebuild(fn func(snap *agents.Snapshot) error)`（main 注入：重建 Guard/Runner/Intent 并 Swap）；`List(ctx) ([]ExpertRow, []string, error)`；`SetEnabled(ctx, slug string, enabled bool, operator string) error`（locked→`ErrLocked`）；`Reload(ctx) ([]string, error)`
  - `var ErrLocked = errors.New("expert locked")`
  - repo：`ListExpertToggles/UpsertExpertToggle/DeleteExpertTogglesNotIn(ctx, db, slugs []string)`

- [ ] **Step 1: models.go 加表**

```go
// ExpertToggle 专家插拔开关（页面启停状态；文件管定义、DB 管状态）。表 bq_expert_toggle。
type ExpertToggle struct {
	Slug      string    `gorm:"primaryKey;size:128" json:"slug"`
	Disabled  bool      `json:"disabled"`
	UpdatedBy string    `gorm:"size:64" json:"updated_by,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (ExpertToggle) TableName() string { return "bq_expert_toggle" }
```

repo.Migrate 列表加 `&model.ExpertToggle{}`；repo.go 加：

```go
func ListExpertToggles(ctx context.Context, db *gorm.DB) ([]model.ExpertToggle, error) {
	var out []model.ExpertToggle
	return out, db.WithContext(ctx).Find(&out).Error
}

// UpsertExpertToggle 双方言 upsert：冲突则更新 disabled/updated_by/updated_at。
func UpsertExpertToggle(ctx context.Context, db *gorm.DB, t *model.ExpertToggle) error {
	return db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "slug"}},
		DoUpdates: clause.AssignmentColumns([]string{"disabled", "updated_by", "updated_at"}),
	}).Create(t).Error
}

// DeleteExpertTogglesNotIn 漂移清理：包卸载后残留的 toggle 行。
func DeleteExpertTogglesNotIn(ctx context.Context, db *gorm.DB, slugs []string) error {
	if len(slugs) == 0 {
		return db.WithContext(ctx).Where("1=1").Delete(&model.ExpertToggle{}).Error
	}
	return db.WithContext(ctx).Where("slug NOT IN ?", slugs).Delete(&model.ExpertToggle{}).Error
}
```

- [ ] **Step 2: snapshot.go**

```go
package agents

import "sync/atomic"

// Snapshot 引擎可热替换的只读切片：注册表+路由表+插拔视图+包元数据。
type Snapshot struct {
	Reg   *Registry
	Table *RoutingTable
	Plug  *Plugboard
	Metas []PackMeta
}

// SnapshotStore 全局唯一快照持有点；读无锁，换整体原子。
type SnapshotStore struct {
	v atomic.Pointer[Snapshot]
}

func (s *SnapshotStore) Load() *Snapshot { return s.v.Load() }
func (s *SnapshotStore) Store(snap *Snapshot) {
	if snap.Plug == nil { // 防御：无 plug 视图视为全启用
		snap.Plug = NewPlugboard(snap.Reg.Slugs(), nil)
	}
	s.v.Store(snap)
}
```

- [ ] **Step 3: 失败测试 expert_svc_test.go（sqlite 内存库）**

```go
package service

import (
	"context"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func svcFor(t *testing.T) (*ExpertSvc, *agents.SnapshotStore) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.ExpertToggle{}, &model.Event{}); err != nil {
		t.Fatal(err)
	}
	// 借用真实 seed 布局的最小子集：直接用 LoadExperts 的测试 FS 不便跨包共享，
	// 这里构造 SnapshotStore 手工塞快照（Loader 正确性已在 agents 包测过）。
	plug := agents.NewPlugboard([]string{"specialists/disk", "specialists/net"}, nil)
	store := &agents.SnapshotStore{}
	store.Store(&agents.Snapshot{Reg: testReg(t), Table: testTable(t), Plug: plug})
	return NewExpertSvc(db, store), store
}

func TestSetEnabledPersistsAndSwaps(t *testing.T) {
	svc, store := svcFor(t)
	rebuilt := false
	svc.SetRebuild(func(*agents.Snapshot) error { rebuilt = true; return nil })
	if err := svc.SetEnabled(context.Background(), "specialists/disk", false, "tester"); err != nil {
		t.Fatal(err)
	}
	if store.Load().Plug.Enabled("specialists/disk") {
		t.Fatal("视图未换新")
	}
	if !rebuilt {
		t.Fatal("rebuild 钩子未回调")
	}
	if err := svc.SetEnabled(context.Background(), "workflow/ops-scheduler", false, "tester"); err != ErrLocked {
		t.Fatalf("locked 未拦截: %v", err)
	}
}

func TestReloadDriftCleanup(t *testing.T) {
	svc, _ := svcFor(t)
	_ = svc.SetEnabled(context.Background(), "specialists/ghost", false, "tester") // 漂移行
	// Reload 由 main 注入 loader；svc 层只测 cleanup 逻辑——抽出 cleanToggles(slugs) 可测
	if err := svc.cleanToggles([]string{"specialists/disk", "specialists/net"}); err != nil {
		t.Fatal(err)
	}
	rows, _ := svc.listToggles(context.Background())
	for _, r := range rows {
		if r.Slug == "specialists/ghost" {
			t.Fatal("漂移行未清理")
		}
	}
}
```

（`testReg/testTable` 为测试内用 `NewRegistry`+`LoadRoutingTable` 构造的最小桩，同包已有类似构造可参考 `internal/agents` 测试。）

- [ ] **Step 4: 实现 expert_svc.go**

要点（完整实现按接口与测试写）：
- `List`：快照 Reg.Slugs() 遍历 → `ExpertRow{Slug,Name,Layer,Kind,Pack,Priority,Group,Keywords,Domain,Symptoms,Desc,Enabled,Locked,Extras}`（路由元数据来自 `Table.BySlug`，锁来自 `def.Locked()`；排序：Pack、Slug 字典序）；分组清单=去重 route_group
- `SetEnabled`：`mu.Lock()` 串行（与 Reload 互斥，spec 单写者）→ `def.Locked()` 返 `ErrLocked` → `UpsertExpertToggle` → 从 DB 重读全部 toggle 构建**新 Plugboard**（以 DB 为准，防并发窗口丢写）→ `store.Store(&Snapshot{...Plug: newPlug})`（复用当前 Reg/Table/Metas）→ `rebuild(snap)` → 发 `expert_toggled` 事件（payload: slug/enabled/operator）
- `Reload`：`mu.Lock()` → `LoadExperts(os.DirFS(cfgExpertsDir), maxDepth)` 失败原样返回错误（含逐条校验清单，旧快照不动）→ toggle 漂移清理（`DeleteExpertTogglesNotIn(新 slugs)`）→ 重读 toggle 构建合并 Plug → `store.Store` → `rebuild(snap)` → 返回 warnings
- 事件发布注入：`SetEmitter(fn func(sessionID, caseID string, typ, level string, payload map[string]any))`——system 级事件 sessionID/caseID 传空串（对齐 bq_event 可空列）
- 错误语义：handler 层把 `ErrLocked` 映射 403

- [ ] **Step 5: 测试过 + 回归 + Commit**

Run: `go test ./internal/service/ ./internal/repo/... && go build ./...`
Expected: PASS

```bash
git add internal/model/models.go internal/repo/repo.go internal/agents/snapshot.go internal/service/expert_svc.go internal/service/expert_svc_test.go
git commit -m "feat(平台化): bq_expert_toggle+ExpertSvc——页面启停落库/视图原子换/reload 漂移清理/单写者互斥"
```

---

### Task 4: 引擎闸门与热替换（IntentRouter/scheduler 四闸门 + Swap）

**Files:**
- Modify: `internal/engine/scheduler/intent.go`（plug 持有+各层闸+候选面重建）
- Modify: `internal/engine/scheduler/scheduler.go`（deps 原子化+Swap；clarify 旁路闸；patrolFlow/faultChain 扇出过滤；runAgentStep 兜底闸）
- Test: `internal/engine/scheduler/intent_test.go` 增 plug 用例；`scheduler_recovery_test.go` 回归

**Interfaces:**
- Consumes: `agents.Plugboard.Enabled`
- Produces:
  - `func NewIntentRouter(chatModel model.BaseChatModel, tbl *agents.RoutingTable, plug *agents.Plugboard) (*IntentRouter, error)`
  - `func (r *IntentRouter) SwapPlug(p *agents.Plugboard) error`（重建 LLM 候选面；失败保留旧面并返回 err）
  - `func (s *Scheduler) Swap(d deps)`（原子换 deps；`s.deps` 全部改经 `s.d()`）
  - TraceNode.Layer 新枚举值 `plug`

- [ ] **Step 1: IntentRouter 失败测试（intent_test.go 追加）**

```go
func TestClassifyPlugGate(t *testing.T) {
	ir := mustRouter(t) // 既有测试的确定性构造（chatModel=nil）
	// 既有用例：症状词命中某 P6 专家（挑一个现存的，如 specialists/io-analysis 域词）
	ir.SwapPlug(agents.NewPlugboard(allSlugs(ir.table), map[string]bool{"specialists/io-analysis": true}))
	d := ir.Classify(context.Background(), "磁盘满了")
	for _, n := range d.Trace {
		if n.Layer == "plug" {
			return // 有 plug 留痕即过
		}
	}
	if d.Target == "specialists/io-analysis" {
		t.Fatal("被禁专家仍被命中")
	}
}
```

- [ ] **Step 2: 实现 intent.go 改动**

- 结构体加 `chatModel model.BaseChatModel`、`plug atomic.Pointer[agents.Plugboard]`；`NewIntentRouter` 第三参收 plug 并存；路由面构建抽 `buildRoutes(tbl, enabled func(string) bool)`——被禁条目不生成 Route/llmByPath 项
- `SwapPlug(p)`：存 plug；`chatModel != nil` 时用新 enabled 视图重建 `agentkitrouter.New`（错误则回滚 plug 并返回 err）
- Classify 各层（硬规则循环、P0 循环、keyword 两轮、fallback、classifyDisambig 的规则匹配）在命中判定前：

```go
if !r.plug.Load().Enabled(e.Slug) {
    note("plug", "插拔闸门", e.Slug+" 已停用，本层跳过命中判定")
    continue
}
```

（消歧层在 rule target 上判；硬规则对 `rule.target` 判。）

- [ ] **Step 3: scheduler.go 改动**

- `s.deps` → `depsPtr atomic.Pointer[schedulerDeps]`；`func (s *Scheduler) d() *schedulerDeps`；`func (s *Scheduler) Swap(nd schedulerDeps)`；全文件 `s.deps.` 替换为 `s.d().`（`grep -n "s\.deps\." internal/engine/scheduler/scheduler.go` 逐处改，约 9 处）
- clarify 旁路闸（HandleTask 澄清衔接分支，ResolveClarify 返回 slug 后）：

```go
if ok {
    if !s.d().Plug.Enabled(slug) {
        dec = Decision{Priority: "P5", Target: TargetSelf, Source: "clarify",
            Reason: "澄清目标已停用",
            Question: "您此前澄清指向的「" + slug + "」专家已停用，请重新描述问题或联系管理员启用。",
            Trace: []TraceNode{{Layer: "plug", Label: "插拔闸门（澄清衔接）", Detail: slug + " 已停用，转引导话术"}}}
        ok = false
    }
}
```

- patrolFlow（:1127 domains 构建后）与 faultChain 子诊断扇出（:649 列表构建后）：

```go
var skipped []string
domains = slices.DeleteFunc(domains, func(d fanoutChild) bool {
    if !s.d().Plug.Enabled(d.slug) {
        skipped = append(skipped, d.slug)
        return true
    }
    return false
})
// skipped 非空时聚合报告 Summary 追加「（已停用跳过：io-analysis、…）」；全禁时直接返回降级报告
```

- runAgentStep 兜底闸（`Reg.Get` 之后、CreateStep 之前，与 Guard-deny 块同构）：

```go
if !s.d().Plug.Enabled(slug) {
    step := &model.CaseStep{...同后文...Status: "created"}
    if err := repo.CreateStep(ctx, db, step); err != nil { return nil, nil, err }
    stepID := step.ID
    s.pub(sid, cid, &stepID, eventbus.EventDispatchDenied, "error", map[string]any{
        "caller": caller, "callee": slug, "reason": "disabled_by_operator",
        "policy": "专家已被管理员停用；skip 留痕，不阻塞链条",
    })
    _ = repo.SetStepError(ctx, db, stepID, "专家已被停用（plug gate）")
    s.pubStepFinished(sid, cid, stepID, slug, "failed")
    return step, nil, fmt.Errorf("专家 %s 已被停用", slug)
}
```

（调用方既有语义：fanoutChild err→degradedReport；顶层 simpleAgentFlow err→会话失败——顶层在闸门 1 已拦，此处属竞态兜底，可接受。）

- deps 结构体加 `Plug *agents.Plugboard`（main 装配时传 `store.Load().Plug`）
- [ ] **Step 4: 测试过 + Commit**

Run: `go test ./internal/engine/... && go build ./...`
Expected: PASS

```bash
git add internal/engine/scheduler/
git commit -m "feat(平台化): 引擎四闸门——路由各层 plug 留痕/LLM 候选面随启停重建/clarify 旁路闸/扇出过滤/runAgentStep 统一兜底闸；deps 原子 Swap"
```

---

### Task 5: main.go 装配切换（init 种子 + experts.dir + Swap 闭环 + 旧路径删除）

**Files:**
- Modify: `main.go`（LoadFS→seed init+LoadExperts；ExpertSvc 装配；rebuild 闭包；`-init-experts` flag）
- Modify: `internal/conf/config.go`（`Experts struct { Dir string yaml:"experts" → yaml:"experts"` 块，默认 `./experts`）
- Modify: `internal/agents/seed Embed`：registry.go 顶部 `//go:embed seed` + `func SeedFS() fs.FS`（`fs.Sub(seedFS, "seed")`）
- Delete: `internal/agents/defs/`、`internal/agents/prompts/`、`internal/agents/agents.yaml`（`git rm -r`）；`LoadFS`/`loadEmbeddedRouting`/defsFS/promptsFS/routingYAML 移除
- Modify: `etc/config-local.yaml`（experts.dir 示例）
- Test: 既有 `internal/agents/registry_test.go`/`routing_test.go` 改用 `LoadExperts(SeedFS(), …)`

**Interfaces:**
- Produces: 启动流程=①`experts/` 缺失或空→seed 落盘（只补缺不覆盖）→②`LoadExperts(os.DirFS(dir))`→③SnapshotStore 初值→④rebuild 闭包（Guard/Runner/Intent 重建+scheduler.Swap）

- [ ] **Step 1: conf + SeedFS + main 装配**

conf（Config struct 加）：

```go
Experts struct {
    Dir string `yaml:"dir"` // 领域包根目录（默认 ./experts，相对服务工作目录）
} `yaml:"experts"`
```

加默认值填充（跟随现有默认值机制；`""` → `./experts`）。

main.go runApp 引擎装配段改为：

```go
// ── 专家包装配（平台化：文件管定义、DB 管状态）──
expertsDir := cfg.Experts.Dir
if err := seedExperts(expertsDir, log); err != nil {
    return fmt.Errorf("seed 专家包落盘失败: %w", err)
}
snap, warns, err := loadSnapshot(expertsDir, cfg.Scheduler.MaxDepth)
if err != nil {
    return fmt.Errorf("领域包校验失败: %w", err)
}
for _, w := range warns {
    log.Warnf("领域包警告: %s", w)
}
snapStore := &agents.SnapshotStore{}
snapStore.Store(snap)
```

`seedExperts`：目标目录不存在或为空 → 遍历 `agents.SeedFS()` 逐文件落盘（已存在绝不覆盖）；只读 FS 失败 → 明确报错含挂载建议。
`loadSnapshot(dir, maxDepth)`：`agents.LoadExperts(os.DirFS(dir), maxDepth)` 组装 Snapshot。
rebuild 闭包（ExpertSvc.SetRebuild 注入，toggle 与 reload 共用）：

```go
svc.SetRebuild(func(snap *agents.Snapshot) error {
    grd := dispatch.NewGuard(snap.Reg, cfg.Scheduler.MaxDepth)
    rnr := runner.NewRunner(snap.Reg, pool, models).WithSkills(skillLib).WithBuiltinTools(builtin)
    intent, err := scheduler.NewIntentRouter(intentModel(models), snap.Table, snap.Plug)
    if err != nil {
        return err
    }
    sched.Swap(scheduler.NewDeps(db, snap.Reg, grd, snap.Plug, rnr, intent /* …其余原 deps 字段原样 */))
    return nil
})
```

（`NewDeps` 为 scheduler deps 构造器，Task 4 顺带抽出；原字段逐一搬运。）初始 `sched` 构造也改用同一 deps 构造器。`-init-experts` flag：`seedExperts(force=true)` 仅补缺语义相同，加日志。

- [ ] **Step 2: 删旧路径 + 测试迁移**

```bash
git rm -r internal/agents/defs internal/agents/prompts internal/agents/agents.yaml
```

registry_test/routing_test 改：`LoadFS(...)` → `LoadExperts(agents.SeedFS(), …)`；断言 slug 数/校验行为等价（13 条目、P0 locked、消歧兜底等存量断言全部保留）。

- [ ] **Step 3: 全量回归**

Run: `go build ./... && go test ./...`
Expected: 全绿（存量 e2e 由 Task 8 守）

- [ ] **Step 4: 手工冒烟（mock，独立端口避开 8900 用户实例）**

Run: `BQ_LLM_MOCK=1 go run . -env smoke -port 8931`（按仓库既有 -env 机制）
Expected: 日志出现 seed 落盘提示；`./experts/` 生成；会话路由正常（巡检/自答）
Run: `rm -rf ./experts/os-basics/net-analysis && kill 重启`
Expected: 名册少一专家、toggle 表 ghost 行被清理

- [ ] **Step 5: Commit**

```bash
git add -A internal/agents internal/conf main.go etc/config-local.yaml
git commit -m "feat(平台化): 运行时纯外置切换——seed init 落盘/experts.dir/Swap 闭环；旧 defs/prompts/agents.yaml embed 移除"
```

---

### Task 6: hz API 三端点

**Files:**
- Modify: `idl/bianque.thrift`（service Console 增 3 方法 + 4 struct）
- Gen: `make idl-gen`（hz update 增量，已有 handler 体不覆盖——Makefile:24 既有机制）
- Modify: `biz/handler/handlers/bianque_api.go`（新方法体）
- Modify: `biz/handler/handlers/common.go`（Deps 加 `Experts *service.ExpertSvc`）
- Modify: `main.go`（handlers.Init 传 Experts）

**Interfaces:**
- Produces: `GET /api/v1/experts`、`POST /api/v1/experts/:slug/enabled`、`POST /api/v1/experts/reload`（JWT 同现有）

- [ ] **Step 1: thrift 追加**

```thrift
struct ExpertView {
    1: string slug
    2: string name
    3: string pack
    4: string layer
    5: string kind
    6: string route_priority
    7: string route_group
    8: list<string> route_keywords
    9: list<string> domain
    10: list<string> symptoms
    11: string route_desc
    12: bool enabled
    13: bool locked
    14: map<string, string> extras
}
struct ListExpertsView {
    1: list<ExpertView> experts
    2: list<string> groups
}
struct SetExpertEnabledReq { 1: string slug, 2: bool enabled }
struct ExpertToggleView { 1: string slug, 2: bool enabled }
struct ReloadExpertsView { 1: i32 expert_count, 2: list<string> warnings }
```

service Console 追加：

```thrift
    ListExpertsView ListExperts() (api.get="/api/v1/experts")
    ExpertToggleView SetExpertEnabled(1: SetExpertEnabledReq req) (api.post="/api/v1/experts/:slug/enabled")
    ReloadExpertsView ReloadExperts() (api.post="/api/v1/experts/reload")
```

- [ ] **Step 2: 生成 + handler 体**

Run: `make idl-gen`；`git diff biz/` 确认仅新增。三个方法体（模式对齐 GetApproval：`mw.SuccessResp/mw.Fail/mw.ErrorResp`）：

```go
func ListExperts(ctx context.Context, c *app.RequestContext) {
	rows, groups, err := deps.Experts.List(ctx)
	if err != nil {
		mw.Fail(ctx, c, err)
		return
	}
	out := handlers.ListExpertsView{Groups: groups}
	for _, r := range rows {
		out.Experts = append(out.Experts, toExpertView(r))
	}
	mw.SuccessResp(c, out)
}

func SetExpertEnabled(ctx context.Context, c *app.RequestContext) {
	var req handlers.SetExpertEnabledReq
	if err := c.BindAndValidate(&req); err != nil {
		mw.ErrorResp(c, 400, "请求参数非法: "+err.Error())
		return
	}
	operator := c.GetString(auth.OperatorContextKey)
	if err := deps.Experts.SetEnabled(ctx, req.Slug, req.Enabled, operator); err != nil {
		if errors.Is(err, service.ErrLocked) {
			mw.ErrorResp(c, 403, "该专家为链路基座，不允许停用")
			return
		}
		mw.Fail(ctx, c, err)
		return
	}
	mw.SuccessResp(c, handlers.ExpertToggleView{Slug: req.Slug, Enabled: req.Enabled})
}

func ReloadExperts(ctx context.Context, c *app.RequestContext) {
	warns, err := deps.Experts.Reload(ctx)
	if err != nil {
		mw.ErrorResp(c, 400, "重载失败（旧专家视图继续服务）: "+err.Error())
		return
	}
	mw.SuccessResp(c, handlers.ReloadExpertsView{Warnings: warns})
}
```

（view 转换函数 `toExpertView` 放 handlers/views.go，字段直拷。）

- [ ] **Step 3: 冒烟 + Commit**

Run: `BQ_LLM_MOCK=1 go run . -env smoke`，`curl -s :8931/api/v1/experts -H "Authorization: Bearer $TOKEN" | jq '.data.experts | length'`
Expected: ≥13

```bash
git add idl/bianque.thrift biz/ main.go
git commit -m "feat(平台化): 专家名册/启停/重载 API 三端点"
```

---

### Task 7: 前端「专家」页

**Files:**
- Modify: `web/src/types/api.ts`（ExpertView 等）
- Create: `web/src/api/experts.ts`
- Create: `web/src/store/expertsStore.ts`
- Create: `web/src/components/experts/ExpertsView.tsx`、`ExpertCard.tsx`、`registry.tsx`
- Modify: `web/src/App.tsx`（view 切换）、`web/src/components/layout/AppHeader.tsx`（会话/专家 Tab）、`web/src/components/timeline/IntentRouteCard.tsx`（layer=plug 节点样式）
- Test: `web/src/store/expertsStore.test.ts`、`web/src/components/experts/registry.test.tsx`

**Interfaces:**
- Consumes: Task 6 三端点
- Produces: `expertUIRegistry: Record<string, ComponentType<{ expert: ExpertView }>>`（新专家专属 UI 登记处；未登记回退 ExpertCard）

- [ ] **Step 1: api/experts.ts + types**

```ts
// 专家端点：名册 / 启停 / 重载。
import { BASE, get, post } from './client';

export interface ExpertView {
  slug: string; name: string; pack: string; layer: string; kind: string;
  route_priority: string; route_group: string;
  route_keywords: string[]; domain: string[]; symptoms: string[];
  route_desc: string; enabled: boolean; locked: boolean;
  extras?: Record<string, string>;
}
export interface ListExpertsResult { experts: ExpertView[]; groups: string[] }

export function listExperts(): Promise<ListExpertsResult> {
  return get(`${BASE}/experts`);
}
export function setExpertEnabled(slug: string, enabled: boolean) {
  return post(`${BASE}/experts/${encodeURIComponent(slug)}/enabled`, { slug, enabled });
}
export function reloadExperts(): Promise<{ expert_count: number; warnings?: string[] }> {
  return post(`${BASE}/experts/reload`, {});
}
```

- [ ] **Step 2: expertsStore.ts（zustand，模式同 sessionStore）**

```ts
import { create } from 'zustand';
import * as api from '../api/experts';

interface ExpertsState {
  experts: api.ExpertView[];
  groups: string[];
  loading: boolean;
  reloadWarnings: string[];
  fetch: () => Promise<void>;
  toggle: (slug: string, enabled: boolean) => Promise<boolean>;
  reload: () => Promise<boolean>;
}

export const useExpertsStore = create<ExpertsState>((set, get) => ({
  experts: [], groups: [], loading: false, reloadWarnings: [],
  fetch: async () => {
    set({ loading: true });
    try {
      const r = await api.listExperts();
      set({ experts: r.experts, groups: r.groups, loading: false });
    } catch {
      set({ loading: false });
    }
  },
  toggle: async (slug, enabled) => {
    try {
      await api.setExpertEnabled(slug, enabled);
      set({ experts: get().experts.map((e) => (e.slug === slug ? { ...e, enabled } : e)) });
      return true;
    } catch {
      await get().fetch();
      return false;
    }
  },
  reload: async () => {
    try {
      const r = await api.reloadExperts();
      set({ reloadWarnings: r.warnings ?? [] });
      await get().fetch();
      return true;
    } catch {
      return false;
    }
  },
}));
```

- [ ] **Step 3: ExpertsView + ExpertCard + registry**

ExpertsView：进入时 `fetch()`；按 groups 顺序分组渲染卡片栅格；顶部工具条=重载按钮（Popconfirm）+ 警告 Alert 列表（`reloadWarnings`）。ExpertCard：name+slug+pack Tag+layer Tag+priority Tag+route_desc 次要文案+`Switch`（locked 时 disabled+Tooltip「链路基座，不可停用」+🔒徽标）。registry.tsx：

```tsx
// 专家专属 UI 注册表：slug → 自定义卡片组件；未登记回退通用 ExpertCard（spec §6 三层递进第三层）。
import type { ComponentType } from 'react';
import type { ExpertView } from '../../api/experts';

export const expertUIRegistry: Record<string, ComponentType<{ expert: ExpertView }>> = {};
```

- [ ] **Step 4: App.tsx 视图切换 + AppHeader Tab**

App.tsx：`const [view, setView] = useState<'sessions' | 'experts'>('sessions')`；`view === 'experts'` 时 Content 渲染 `<ExpertsView />`、隐藏 Sider 与会话空态；AppHeader 增 props `view/onViewChange`，品牌右侧渲染 `Segmented(['会话','专家'])`。IntentRouteCard：trace 节点 `layer === 'plug'` 渲染为橙黄色调小标签（样式对齐既有 miss 节点分支，加一个 case）。

- [ ] **Step 5: vitest + 构建验证**

Run: `cd web && pnpm vitest run && pnpm tsc --noEmit && cd .. && make console-build`
Expected: 测试过、构建产物更新（console_dist.go 重新 go:embed 需 `go build`）

- [ ] **Step 6: Commit**

```bash
git add web/src make 出货物按仓库惯例（console-build 产物若入库则一并）
git commit -m "feat(平台化): 控制台「专家」页——分组名册/启停开关/重载/专属 UI 注册表回退/决策树 plug 节点"
```

---

### Task 8: e2e 验收（零编译插拔闭环）

**Files:**
- Modify: `scripts/e2e-acceptance.sh`（新增「平台化插拔」段，沿用既有 helper 约定）

- [ ] **Step 1: 追加场景（跟随脚本既有 curl+断言风格）**

场景序列（mock 服务、独立端口/库）：
1. `GET /api/v1/experts` → 专家数 ≥13，security-assistant `locked=true`
2. `POST /experts/specialists/io-analysis/enabled {enabled:false}` → 会话发「检查磁盘空间分布」→ 断言 intent_routed 事件 trace 含 `layer=plug` 且 target 落兜底（非 io-analysis）
3. 拷贝 mock 领域包（脚本内 `mkdir -p experts/demo-pack && cp` 内联生成 pack.yaml+agent.yaml+stub 专家）→ `POST /experts/reload` → `GET /experts` 含新 slug → 发命中其 symptoms 的输入 → 断言路由到新专家
4. 删包 → reload → 名册不含 → toggle 残留清理（查 DB 或再启停确认默认启用语义）
5. `POST /experts/workflow/fault-diagnosis/enabled {enabled:false}` → 403
Expected: 全部断言过；存量 54 项不受影响

- [ ] **Step 2: 全量回归 + Commit**

Run: `make test && bash scripts/e2e-acceptance.sh`
Expected: 54+新增全绿

```bash
git add scripts/e2e-acceptance.sh
git commit -m "test(平台化): e2e 插拔验收闭环——启停 trace 断言/拷包重载路由可达/删包消失/基座 403"
```

---

### Task 9: 文档（平台定位 + 领域包指南）

**Files:**
- Create: `docs/PACK_GUIDE.md`（领域包编写指南：目录结构/pack.yaml/agent.yaml 字段表/消歧包内化/校验规则清单（api_version 门、同层冲突失败跨层警告、workflow/ 保留、路径约束、闭包锁）/pluggable 语义/调试（reload 400 清单））
- Modify: `README.md` + `docs/SYSTEM_INTRO.md`（平台定位段：平台核心=引擎+控制台+工具底座；专家=领域包；一句话接入新领域流程）
- Modify: `CHANGELOG.md`

- [ ] **Step 1: 写文档**（内容以 spec §0/§2 为准改写为使用者视角）
- [ ] **Step 2: Commit**

```bash
git add docs/PACK_GUIDE.md README.md docs/SYSTEM_INTRO.md CHANGELOG.md
git commit -m "docs(平台化): 领域包编写指南+平台定位更新"
```

---

## Self-Review 记录

- **Spec coverage**：§2 包格式→T1/T2；§2.1 锁定→T2 closureLock+P0+T3 ErrLocked；§2.2 校验→T2；§3 种子→T1/T5；§4 闸门/LLM 重建/单写者/重装/审计→T3/T4（审计事件在 ExpertSvc emitter）；§5 API→T6；§6 前端→T7；§7 错误处理→T3/T5/T6（reload 400 旧视图继续=快照不动）；§8 测试→各 Task+T8；§9 迁移/文档→T1/T5/T9。**缺口检查**：extra_fields 的 ui.yaml→Extras→thrift extras 链路在 T2/T3/T6/T7 各有一环，闭合。
- **Type consistency**：`LoadExperts` 返回五元组在 T2 定义、T5 使用一致；`Plugboard.Enabled` nil 语义与 T4 闸门直接调用一致；`SwapPlug` 在 T2 之外（T4）定义、T5 rebuild 经 `NewIntentRouter(…, snap.Plug)` 传入一致。
- **已知实现期决策点**（计划内已给方向，不阻塞）：LoadRoutingTable 拆 parseAndValidate 的具体函数签名按编译器反馈微调；fanoutChild 字段名以定义处为准。
