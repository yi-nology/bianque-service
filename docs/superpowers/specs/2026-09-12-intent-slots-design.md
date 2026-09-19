# 意图槽位化重构（2026-09-12）设计

> 状态：已实施——槽位化随 a7da8f7 落地（2026-09-19 登记复核）

上午加固批（见 [2026-09-12-intent-hardening-design.md](2026-09-12-intent-hardening-design.md)）
把「备选方案 3：意图槽位化」列为远期方向；本批将其落地。

## 问题

意图识别原型的输出是「目标 + 附带标志」：`Decision{Target, WantPlan, Action}` 里
WantPlan/Action 是挂在不同层胜出点上的补带标志，不是独立分类维度。后果：

1. **方案意图只有词表面**——LLM 胜出时 WantPlan 仅由关键词词表决定，「彻底解决一下」
   这类无词表命中的语义诉求恒丢（上午批只是把词表面补齐到各层，语义面仍缺席）。
2. **槽位与目标耦合在一个扁平结构里**——新增意图维度（如「是否紧急」「是否需要对比」）
   只能继续往 Decision 上加 bool 字段、在每层胜出点复制补带逻辑。

## 设计：意图 = 目标 + 槽位

### 槽位模型（bianque `scheduler/slots.go`）

- `Slot{Value, Source, Evidence}`：取值 + 来源（keyword-hard|keyword|llm|disambig，
  与 Decision.Source 同词表）+ 证据（命中词）。
- `Slots map[string]Slot`：`plan`（方案/处置意图，"true"/"false"）与 `action`
  （clarify=消歧反问；缺席=正常路由）。
- `Decision.Slots` 随 intent_routed 事件落台账；`WantPlan`/`Action` 字段保留为
  **槽位投影**——faultChain/runPackChain、既有事件消费者与控制台零改动。

### 填充管线（与目标分类正交）

1. **确定性面（治本兜底，LLM 不可推翻）**：`firstWantPlanHit` 扫 want_plan 词表
   （agents.yaml 各条目 `want_plan_keywords`，唯一事实源不变）→ keyword 槽位；
   硬规则命中 → keyword-hard 槽位；消歧 clarify → action 槽位。
2. **LLM 面（同调用顺带提取，零额外延迟/费用）**：agentkit router 槽位扩展在
   分类提示词追加槽位说明，模型在同一 JSON 回复里给出 `slots` 对象。合成规则：
   关键词命中 > LLM 值 > 未填充；LLM 值归一布尔字面量，其余视为幻觉丢弃。
3. 决策树胜出节点以 `planSuffix` 留痕「方案意图『命中词/llm』」，与上午批格式一致。

### agentkit 通用件下沉（commit 8556c72，待随 v0.9.3 打标）

- `router.SlotSpec{Name, Description}` + `Config.Slots`（nil=纯选路，提示词与解析
  原样，完全向后兼容）+ `Decision.Slots map[string]string`。
- 自守恒：未配置槽位名一律丢弃、空值丢弃、值截断 64 字节——槽位提取失败不影响选路。

## 兼容性

- 决策链顺序、agents.yaml 格式、确定性路径行为逐字节不变（mock e2e 基线 153/156）。
- 真实模式行为增益：LLM 可补 plan 槽位（此前词表静默即恒 false）。
- 控制台不识别的 payload 键自动忽略，前端零改动。

## 测试

- agentkit：槽位过滤/截断/未配置丢弃/纯选路提示词不变（`TestRouterClassifySlots` 等）。
- bianque：LLM plan 槽位投影（`TestClassifyLLMPlanSlot`）、词表优先合成
  （`TestClassifyPlanSlotKeywordOverLLM`）、action 槽位（`TestClassifyActionSlot`）、
  上午批既有回归全绿。

## 后续方向（未做）

- 新槽位只需：定义 SlotSpec + 确定性词表 + 投影消费点，不再动决策链。
- plan 槽位消费面扩大（如 perf-tuning 域内方案环节）时按 target×slot 组合判定。
