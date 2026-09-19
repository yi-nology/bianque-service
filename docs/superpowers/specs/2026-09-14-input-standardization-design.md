# 输入标准化层设计（术语归一 → 场景维度 → 专业反问）

> 状态：已实施——term_map 词表/standard_symptom 槽/flowInput 注入/@term @done 反问；后置否定下沉 agentkit KeywordPostNegated（2026-09-19 登记复核）

> 日期：2026-09-14。背景：用户输入从进入系统到专家 prompt 全程原样透传（唯一加工是 lowercase 匹配与截断）——无口语→术语映射（全仓搜 synonym/归一/normalize 零命中）、无标准化场景概念（agent.yaml schema 无 scenarios/SOP 字段，diagnosis-sop skill 是引用遗留 `.opencode/registry` 的死件）、症状词只作 P6 兜底与巡检域裁剪（不进 prompt、不参与 LLM 仲裁、不进事件结构化字段）、clarify 只在域间歧义触发（全仓仅「审计」一条规则，「负载很高帮我看看」这类模糊症状从不反问）。但承载归一层的骨架件全齐：agentkit 词表内核四件套（`KeywordHit` 子串+否定+边界+排除构式）、plan 槽位已验证「同一次分类调用顺带提取+词表优先不可推翻」的扩展模式、clarify 有状态化全套（pending_clarify 挂起→确定性衔接→选项+序数→前端快捷应答→跨重启持久）、`flowInput` 单点组装咽喉、路由数据外置+校验矩阵+`context_from_symptoms` 派生先例、intent_routed 全量留痕。本设计是**补件不是新建**。

**拍板记录**（2026-09-14）：①路线=方案 A（路由内联归一），专家 prompt 软指示句顺带补充（C 方案作辅料）；②反问克制——仅当模糊维度影响决策点（故障诊断链 / 方案意图）才反问，且必带「不清楚，全面查」逃生选项；③term_map 全局一份起步（`experts/_shared/term_map.yaml`），条目级 `domain` 字段消解跨域冲突；④维度标签一期只做 prompt 注入+留痕+反问触发，**不裁剪** faultChain 扇出、不做独立 scenario 实体（`ChainDef`/`runPackChain` 数据化链能力已就位，维度成熟后二期接 chain.yaml）。

## 1. 范围与非目标

**做**：
1. `term_map` 数据面：口语词→{维度, 标准术语[], 反问模板}，外置 `experts/_shared/term_map.yaml` + seed 基座同步（experts/ 不入库的坑已知），照 `context_from_symptoms` 先例走 RouteEntry/加载器校验。
2. 确定性归一：输入词表扫描（复用 KeywordHit，自带否定守门——「负载不高」不误归一），产出 `Decision.Standardized{Dimension, Terms, Source}`。
3. LLM 归一：`routerSlotSpecs` 加 `standard_symptom` 槽（**值=维度键[:细分维度]，从 term_map 动态枚举的菜单里选**），同一次分类调用顺带产出、零额外调用；未知维度视为幻觉丢弃（照 plan 槽语义）；64 字符 cap 对「维度键」格式足够，**无需动 agentkit slotValueCap**。
4. 注入：`flowInput` 组装处（scheduler.go:216）追加「【症状标准化】」段，全链（扇出指令/包链模板/专家 prompt）生效；原始输入永不被替换。
5. 标准化反问：term_map 条目 `vague: true` 且命中决策点（TargetFault 或 WantPlan）时走 clarify 全套（挂起/序数/快捷应答/跨重启持久），选项由 term_map 子维度确定性生成。
6. 留痕与观测：intent_routed payload 加 standardized 键；前端意图卡「标准化」chip（维度+术语+来源 词表/LLM）；`ObserveTermNormalized` 指标。

**不做**（含理由）：
- 独立归一 LLM 调用（方案 B）：+1 次延迟/成本，mock/超时/失败全要多一套路径；二期若需更强改写，A 的槽位升格为独立调用，接口不变。
- faultChain 扇出裁剪/优先排序：误判漏根因风险大（磁盘满可能是进程疯写，需进程维度）；一期维度只做「重点提示」，等实弹数据再评估。
- 路由仲裁权重改动：term_map 命中不加入 `suppressedKeywordHits`、不翻 LLM 判定——「负载误判巡检」已由巡检域裁剪+ask-ops symptoms 修复过，不重开战场；归一只留痕。
- host/时间从文本抽取：host 是 API 结构化字段有校验语义，文本抽 host 引入注入面；不在本层职责内。
- LLM 生成反问话术：term_map 模板确定性生成。
- pending_clarify 旧值兼容改造之外的状态机变更。

## 2. 三条不变式

1. **原始输入永不改写**：归一是「补充段」不是「替换」——词表层、user_input 事件、跨轮历史（dialogueHistory 读事件流）全部保持原文；现有回归行为零变动。
2. **词表治本、LLM 只补齐且不可推翻**：确定性命中优先；LLM 槽位仅在词表未命中该维度时生效，且值必须是 term_map 枚举内的维度键。
3. **归一与路由解耦**：归一结果不改变路由目标（含粘性/消歧/P0 各路径），只影响下游注入、反问与留痕——分类器行为可单独回归。

## 3. term_map 数据面

`experts/_shared/term_map.yaml`（seed 基座 `internal/agents/seed/_shared/term_map.yaml` 逐字节同步）：

```yaml
term_map:
  - word: 负载                      # 口语词，子串匹配（复用 KeywordHit 含否定守门）
    dimension: system_load          # 标准维度键（全小写下划线，校验非空+去重）
    terms: ["系统负载 load average", "CPU 利用率", "运行队列长度"]   # 标准术语，注入用
    vague: true                     # 模糊维度：命中决策点时反问
    clarify:
      question: 负载高具体指哪类资源紧张？
      options: [CPU, 内存, 磁盘 IO]   # 选项=子维度词（应同时是 term_map 词条或维度别名）
      fallback: 不清楚，全面查         # 逃生选项：选中=不反问直接全量
    domain: ""                      # 空=全域；填专家 slug 限定
  - word: 磁盘满了
    dimension: disk_space
    terms: ["磁盘使用率", "inode 使用率", "大文件定位"]
    vague: false
```

- 加载与校验照 `context_from_symptoms` 先例（routing.go 加载+packs.go 校验矩阵）：word 去重、dimension 键规范、clarify.options 非空当且仅当 vague=true、domain 必须是已注册专家（空放行）；vague 词条与专家 route_keywords 同词时告警（该词路由会被反问劫持，seed 须改词或去 vague——「卡顿」即此情形，定稿为 vague:false 保留归一注记）。
- 维度键全集 = term_map 内出现过的 dimension 去重——LLM 槽位的合法菜单与 `routerSlotSpecs` 描述由它动态生成，不另维护一份清单。
- 起始 seed 词条覆盖高频口语：负载/卡顿/卡/慢/磁盘满/内存泄漏/内存爆/网络断/丢包/CPU 飙高/进程僵死/服务挂了/日志报错 等（实现时按 ask-ops/fault-diagnosis 现有 symptoms 对齐，避免与路由词表打架）。

## 4. 归一逻辑（internal/engine/scheduler/normalize.go 新文件）

```
normalizeInput(lower 输入, termMap) -> []TermHit{word, entry}
  对每条 term_map 词条 KeywordHit（否定守门：「负载不高」命中但作废该处，四件套现成语义）

合成 Decision.Standardized{Dimension, Terms, Source, Refined}：
  ① 词表命中 → Dimension=首命中条目 dimension，Terms 合并（去重，保序），Source=rule
  ② 词表未命中 & classifyTail 跑了 LLM → standard_symptom 槽值校验（∈维度全集）→ Source=llm，
     Terms=该维度下全部条目的 terms 并集（LLM 只给维度键，术语展开交给词表）
  ③ 两者都无 → Standardized 零值，全链无感
```

- 归一扫描与路由层级无关：硬规则直派/P0 守门/粘性路径同样执行（输入扫描纯函数，成本 O(词条数×命中) 可忽略）。
- LLM 槽位值格式 `dimension[:sub_dimension]`，`sub` 进 `Refined`（反问回填用，见 §5）。
- 多词条命中不同维度：取命中位置最靠前者（与 P6 症状兜底的组内精确优先风格一致），其余维度进 Terms 不丢弃。

## 5. 注入与反问

**注入**（scheduler.go flowInput 组装处，单点改动）：

```
【症状标准化】（系统补充，仅供分析参考，原始表述以用户输入为准）
维度: system_load（来源: 词表）
标准术语: 系统负载 load average、CPU 利用率、运行队列长度
```

- Source=llm 时标注「（来源: 语义推断）」；零值不注入任何内容，flowInput 与现状逐字节一致。

**标准化反问**（新触发源，Decision 构造处 intent.go:763 附近）：

- 触发条件全部满足：①命中的词条 `vague: true`；②本轮路由走向 `TargetFault` 或 WantPlan=true（巡检/查询不问——全量扫本身就是答案）；③Refined 为空（已细分过不重复问）；④本会话本轮无其他 clarify；⑤**输入未命中任何 route_keywords（显式指令守卫）**——用户点名了某工作流/域（如「执行例行巡检并输出负载结论」的「巡检」）时，模糊词是产出对象而非求助症状，反问会对抗明确指令（实弹回归：e2e A29/A35 曾被劫持，A40-A45 批次同此输入）。
- 触发动作：走现有 clarify 出口（问题+选项落事件与 pending_clarify），问题/选项来自 term_map 模板；选项词=子维度词，用户回答含选项词 → 下一轮 term_map 自然命中细分词，Refined 由 §4② 的 LLM 或词表直填，反问不重复触发。
- 序数指代/快捷应答/跨重启持久/换话题清挂起：全部复用现有机制。pending_clarify 若现为纯文本存储，序列化加 `type: term_refine` 标记（兼容旧值：无 type 按 disambiguation 处理）；序数命中时把选项词注入 Refined。
- 逃生选项 fallback 不写入 options 序数表之外的任何状态——用户选它 = 本轮照常全量执行。

## 6. 前端

1. 意图卡（slots 来源/证据已有）：加「标准化」chip——维度 + 术语列表 + 来源徽标（词表/语义推断）。
2. 标准化反问：复用 clarify 快捷应答按钮链路（options 已镜像 timeline.ts），fallback 选项同渲染。
3. 决策树留痕：归一作为 intent_routed 内字段随现有 trace 渲染，不新增树节点（避免树结构噪音）。

## 7. 测试与验收

- 单测：normalizeInput 词表命中/否定守门/多词条/空表；LLM 槽位合法性（未知维度丢弃、cap 截断）；合成优先级（词表>LLM、Refined 回填）；注入格式逐字节断言（零值=现状不变）；反问触发四条件与负例（巡检不问/已细分不问/非 vague 不问）；ResolveClarify term_refine 分支（序数/选项词/换话题）。
- 回归：现有 scheduler/intent 全套不动语义；mock 模式（intentModel=nil）下归一纯词表，A 场景不依赖 LLM。
- e2e：编号从当时最大 A 号顺延（暂定 A45 起，若四模式批次先落地则后移）——
  - 口语输入「服务器负载很高帮我看看」→ intent_routed 带 standardized{system_load, source:rule}，故障链 prompt 含标准化段（原始输入同在）；
  - vague 词条 + TargetFault → 反问轮 + 选项快捷应答回填 Refined + 第二轮不重复反问；
  - 逃生选项 → 无反问直达全量诊断；
  - LLM 槽位归一（真实模式冒烟，词表未命中的口语表述 → source:llm）。

## 8. 实现期核实项

1. pending_clarify 列的现有序列化格式（models.go:19-21 + ResolveClarify 读法）——决定 type 标记的加法方式。
2. flowInput 与扇出指令的精确消费关系（flows.go:40-45 用 `input` 拼接 vs flowInput）——若扇出另有拼接点，注入需覆盖该点，保证「全链生效」成立。
3. term_map 词条与现有 route_keywords/symptoms 的重叠（如「负载」已在 ask-ops symptoms）——归一词表与路由词表语义不同（前者不改路由），重叠无害，但 seed 撰写时避免把高区分度路由词当 vague 口语词（防止反问劫持已能确定性路由的输入）。
4. agentkit router 槽位描述长度上限（菜单枚举维度键后的描述体积）——超长则描述只列维度键不展开术语。
