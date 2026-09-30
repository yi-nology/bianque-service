# 诊断链钉技能（Chain Skill Pin）设计 spec

日期：2026-09-30 · 状态：已拍板（方案 A：三层正交 + 链节点钉技能）

## 0. 背景与定位

插件市场/专家/诊断链三者关系重构的落地批。概念模型（三层正交）：

- **资产平面**（插件市场）：包 = 唯一分发单元，四类资产同权（专家/技能/链/MCP）
- **能力平面**（专家+技能）：专家=执行者（谁来做），技能=过程知识（怎么做）
- **流程平面**（诊断链）：链=跨专家编排（什么顺序做）

核心缺口：链的 agent 节点只引用专家 slug + 自由文本 instruction，技能对链不可见——
执行确定性打折（LLM 自觉调 use_skill 才走技能路径），市场里技能的版本/血缘治理
链消费不到。本批把**技能升为链 agent 节点的可选钉扎（pin）**：钉了=该步强制
static 注入技能全文执行确定程序；不钉=维持自由委派。两种形态并存。

不做（否决留档）：
- 链归专家所有（跨专家接力装不下；治理节点归平台铁律冲突）
- 技能完全替代 instruction（粒度错配；版本区间 vs 快照语义冲突）
- 独立 skill 节点类型（技能离不开执行者，agent 节点挂可选字段「谁执行」恒明确）

## 1. 数据模型

### 1.1 ChainStep.Skill（internal/agents/packs.go）

```go
type ChainStep struct {
    ...
    // Skill agent 节点专用可选：钉扎技能（链步骤钉技能=该步强制 static 注入全文，
    // 不靠 LLM 自觉 use_skill）。YAML 兼容裸串与 {name,version} 双形态（SkillRef）。
    Skill *SkillRef `yaml:"skill"`
}
```

- 仅 agent 节点支持；tool/condition/approval/notify/execute/parallel 带 skill =
  校验问题（防笔误，「skill 仅 agent 节点支持」）
- agent 带 skill 但 name 空 = 校验问题
- 版本区间语义照旧（semver 表达式，VersionInRange 求解）

### 1.2 语义

| 形态 | instruction | 执行 |
|---|---|---|
| 自由委派（现状） | 必填 | 专家按自身技能/工具自由裁量 |
| 钉技能 | 可留空（技能即指令） | 该步强制 static 注入技能全文 + 指令（如有）补充上下文 |

## 2. 校验（两源一条法律）

### 2.1 结构校验（agents.ValidateChainSteps，纯函数）

- 非 agent 节点带 skill → 问题
- agent 节点 skill.name 空 → 问题

### 2.2 技能库联动校验（新，装在两调用点）

**包链（agents.LoadExperts 后置环）**：技能库先行构建（packs.go:205），链合成后遍历：

- 技能不存在 → **error**（fail-fast 整体拒载，快照不受影响）
- 版本区间不满足 → **error**
- 技能不在步骤专家技能集（文件基座 def.Skills）→ **warning**（新诊断码
  `chain_skill_unattached`，落 Diag；页面挂摘可对齐，不阻断——钉扎执行注入
  本就不依赖挂摘）

**自定义链（service.ChainSvc.ValidateSpec）**：新缝 `SetSkillCheck(func(agentSlug
string, ref agents.SkillRef) string)`——返回问题文案（空=通过），⚠ 前缀=建议级
（blockingProbs 过滤约定）。生产接线在 run.go：快照 Skills 库做存在性/版本
（error），快照 Reg def.Skills ⊕ SkillsOverride 做挂摘感知（warning）。
Create/Update/SetEnabled/PreviewSpec 四入口一处收口（复用 ValidateSpec 汇聚点）。

## 3. 执行（scheduler → runner）

### 3.1 runner.RunRequest.PinnedSkills（internal/engine/runner/runner.go）

```go
// PinnedSkills 本步钉扎技能（链 skill 字段）：无视挂摘/运行模式，强制 static
// 全文注入系统提示——流程确定性优先于专家自由裁量。
PinnedSkills []string
```

assembleSegs 注入规则（技能分流段之后）：

- 已 static 注入过的 → 不重复
- 在 on_demand 名单中的 → 本步移出名单（全文已给，清单条目冗余）
- 新段名 `skills_pinned`（ContextRing 构成条可见），段头明示：
  `本步骤钉扎技能（链流程指定，必须遵循其操作流程）`
- 库中缺失（运行时漂移）→ 跳过注入 + OnWarn 留痕（装在链节点事件兜底）

### 3.2 scheduler 透传（steps.go / chain_nodes.go）

- `runAgentStep` 加 variadic 选项 `withPinnedSkills([]string)`——14 个既有调用
  点零改动；链 agent 节点两处（主干 execChainSteps + parallel 分支）传入
- chain_node 事件 extra 带 `"skill": name`（画布/审计可见钉扎）
- instruction 钉技能且留空时兜底一句「按钉扎技能 {name} 的流程执行」

## 4. 门面三处（市场/专家/编辑器）

### 4.1 市场门面补「链」（PluginView.Chains）

- `ChainDef.Pack()` 导出访问器（pack 字段私有）
- `InventorySvc.Plugins()`：snap.Chains 按包聚合 → `PluginView.Chains []string`
- 前端包详情抽屉加「链」Section（Tag 点击 navigate('chains', slug)）；
  卡片 meta 行加「链 N」计数

### 4.2 专家卡链引用（ExpertView.ChainRefs）

- ExpertSvc 新缝 `SetChainRefs(func() map[string][]string)`（expert slug →
  引用它的链 slug 清单，包链+启用自定义链），run.go 装配（chainsSvc 提供
  自定义链侧数据，避免 service 互相直依）
- 前端 ExpertCard 加「链」行：Tag 点击 navigate('chains', slug)

### 4.3 链编辑器三段式（ChainDagEditor StepPropPanel agent 分支）

选专家 → 钉技能（下拉=该专家有效技能，可清空）→ 补充指令（可选）。

- chainGraph.ts：ChainStepVM 加 `skill?: string; skill_version?: string`；
  YAML 往返双形态（裸串=仅名；{name,version}=带区间，画布编辑保无损）；
  前端校验镜像补「skill 仅 agent 节点支持」
- 换型保属性：agent↔其它类型往返时 skill 字段随 agent 语义保留

## 5. 测试与验收

- Go 单测：chain_v2（结构校验）/ packs（装载校验两态）/ chain_svc（skillCheck
  缝两态）/ runner（assembleSegs 注入与去重、构成条含 skills_pinned）
- e2e CH-10（夹具=seed 自带 specialists/security-assistant + security-ssh-attack）：
  1. 钉技能链创建成功（挂摘在位→零警告）
  2. 钉不存在技能 → 400
  3. 运行 → chain_node 事件带 skill 字段 + context_composition 含 skills_pinned 段
- 前端 vitest：chainGraph skill 往返用例
- 全量：go build/test（CGO_ENABLED=0）/ architecture-check / console-build 与
  go build 成对 / e2e 安全端口（8933/8939/8944+）

## 6. 分期

P1（模型/校验/执行）+ P2（门面三处）+ P3（专家页「生成操作流程链」一键草稿：
按已挂技能顺序逐技能生成钉扎节点，chainDraftStore 跨页递给编辑器预填，保存仍走
全量校验）均已交付（P1+P2=246b6ba，P3 同日续笔）。
