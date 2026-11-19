# RAG 现状评估与行业对标（2026-10-08）

> 评估性质：决策依据文档。回答三个问题——现状是什么样、行业主流怎么做、我们差在哪
> 怎么补。所有生产实态数据为 2026-10-08 对 215 实机实测；对拍实验工具
> `cmd/bq-ragbench`（贴生产代码路径，两路同语料同覆盖）。
> 关联：docs/EMBEDDING_RUNBOOK.md（TEI 运维）、bianque-pending.md R10（检索质量挂账）。

## TL;DR

1. **生产检索实态 = 纯 TF-IDF 本地面**。`rag.backend` 未配置（缺省 local），215 boot
   日志实证「知识检索后端: local dir=knowledge」；Milvus 容器虽 up 但 **连
   `agentkit_knowledge` 集合都不存在**——生产从未接过向量路。此前记忆中「Milvus 500
   截断 vs 5954 归档」的覆盖暗坑，实态是**截断根本没发生（因为向量面根本没开）**。
2. **语料 97% 是 mock 时代残留**：215 的 4441 份归档中 4319 份是 9 月共享目录时代
   的 e2e/测试残留（2224 份带显式 mock 标记），真实案例仅 125 份/105 组（10 月）。
   **P0 的真身是语料清淤，不是检索器升级**——对拍实证三检索方法在现语料上打平
   （标题词面上界场景 hit@5 都只有 ~24%），任何检索器升级都在给垃圾做精排。
3. **向量路开闸三个前置雷，全部实弹实证**：①TEI `max_input_length=512` +
   `auto_truncate=false`，超长输入直接 413 拒绝（实测 540~1680 tokens 被拒，400 份
   采样失败 7 份），而 chunker 块上限 4000 rune；②`MilvusStore.Index` 逐文件 Flush，
   实测均值 ~19.9 秒/文件，全量 ≈ 12 小时/次启动重索引；③启动全量重索引上限 500
   文件（run_knowledge.go:154）。

## 1. 现状架构：薄装配 + 跨仓核心库

检索核心全部住在 agentkit `knowledge/rag` 包（v0.14.0，约 1500 行），本仓只做装配与
消费。这个形态本身是健康的：核心可单测、可被其他项目复用，本仓不养检索算法。

| 层 | 位置 | 要点 |
|---|---|---|
| 后端选型 | run_knowledge.go:40-89 | milvus/local 两态；连接失败回退 local——「检索面永不因向量面缺失而禁用」 |
| sparse 路 | AK/local.go | TF-IDF 纯内存，ASCII 词+CJK 二元组分词；10 分钟惰性重扫 |
| dense 路 | AK/milvus.go | milvus-sdk-go v2.4.2；IVF_FLAT nlist=128、COSINE、nprobe 16 |
| 融合 | AK/hybrid.go | 双路各取 topK×2，RRF(k=60)，单路失败降级另一路 |
| embedding | AK/embedder.go | OpenAI 兼容唯一实现；批 16、30s 超时、**无缓存无重试** |
| 切块 | AK/local.go:262-374 | 标题切块，目标 ~600 rune、overlap 100、硬上限 4000 rune；metadata 仅 file+heading |
| 写入飞轮 | background.go:296-385 | succeeded 会话归档 knowledge/cases/<caseID>.md，5 分钟事件驱动+24h sweep |
| 全量重索引 | run_knowledge.go:160-246 | 启动异步；**500 文件 mtime 截断**；并发 2+限流退避 |
| 消费面×4 | — | search_knowledge 工具（topK=5 固定）/控制台知识页/意图语义层/记忆语义检索 |
| 语义路由层 | internal/engine/scheduler/semantic.go | 条目向量预计算+内存 cosine；miss 静默旁路落 LLM 面（增益件非正确性件） |

**三主共用**：一个 `rag.embedding` 端点同时喂知识索引、意图语义路由、记忆语义检索
（config.go:155-158 互指）。改动该端点=三面同时动，热更刻意不含它。

## 2. 生产实态盘点（2026-10-08 实测 215）

| 项 | 实测值 | 含义 |
|---|---|---|
| 检索后端 | local（boot log 实证） | 向量面未接线，Milvus 容器空转 |
| Milvus 集合 | `agentkit_knowledge` 不存在 | 500 截断从未实际发生；pending.md:41「案例>500 再启」的判断对象不存在 |
| 语料 | 4441 案例 + 4 静态 md（19MB） | 本机另有 5958 份（两环境各自生长） |
| **知识组数** | **259 组**（头部组 452/307/266/201…；单例组占 64%） | **>94% 索引行是重复内容副本**：同输入反复诊断各归档一份，在 topK 里互相挤位压低检索多样性（本机更甚：5958 份→246 组，最大组 1218 份） |
| 知识组数 | 远小于文件数（对拍报告给精确值） | 同输入重复归档，知识面被稀释 |
| TEI | cpu-1.7.4 + bge-small-zh-v1.5，fp32 CLS pooling | `max_input_length=512`，`auto_truncate=false` |
| TEI 超长行为 | 632 tokens → HTTP 413 拒绝（实测） | **开 milvus 即踩雷**：>512 rune 块的文件整个索引失败 |
| 索引速率 | ~19.5 s/文件（实测 60 文件 9m49s） | 全量 4440 文件 ≈ 12h；主要成本在 MilvusStore 逐文件 Flush |
| LLM | aliyun MaaS deepseek-v4.1-flash（token-plan） | 语义层/报告同一供给 |
| 语义层 | min_score=0.60 已开闸 | 校准档：路由类 3/21 接管、负类零误接管（保守安全、增益低） |

## 3. 行业主流（2025 末-2026）与逐项对标

行业收敛出的标准管线：**hybrid 召回（dense+BM25/sparse，top~100）→ cross-encoder
rerank 精排 → 上下文装配**，向上叠加 agentic 编排与检索质量评测。

| # | 行业主流 | 我们现状 | 判断 |
|---|---|---|---|
| 1 | hybrid 两段式：召回+rerank | RRF 融合有了，rerank 无（挂账 pending R10） | 差一跳，rerank 是共识性价比最高项（+10-25% precision） |
| 2 | Milvus 2.5+ 内置 BM25 全文（sparse-BM25）+多语种分词，集合内 hybrid | 自搓 TF-IDF+CJK 二元组；milvus standalone v2.4.15 | 若走向量路线，升级后可原生替代自搓 sparse 路 |
| 3 | Chunk 富化：Anthropic contextual retrieval（-35~67% 检索失败率）或 late chunking | metadata 仅 file+heading，embedding 文本=裸块 | 可先做零 LLM 成本版：文档标题+heading 路径拼入 embedding 文本 |
| 4 | Embedding：BGE-M3 生产使用率第一（dense+sparse+ColBERT 三模）；Qwen3-Embedding 指令感知（query 侧须带 instruction） | bge-small-zh 512d（m3 因宿主 OOM 弃用有案）；Qwen3 raw 模式实测反退步 | 行业共识与我们 10-04 实测归因一致：**指令感知模型必须代码侧加 instruction 前缀**，换模型不解决问题 |
| 5 | Agentic RAG（检索即工具，agent 自主决定何时查/多跳/自纠） | **已经是**：search_knowledge 工具化+专家自主调用+generalist 4 次预算 | 领先面，无需动 |
| 6 | 评测：检索命中率/groundedness 常态化回归 | golden 32 条路由评测+bq-routecheck 阈值扫描；检索质量对拍本次补上 | 半步差距：缺检索侧常态化基准（本次 bench 可沉淀为跑批） |
| 7 | GraphRAG/多跳/多模态 | 无 | **不建议追**：运维案例库无跨文档实体推理刚需，YAGNI |

来源：[Anthropic Contextual Retrieval](https://www.anthropic.com/engineering/contextual-retrieval)、
[Reconstructing Context (arXiv 2504.19754)](https://arxiv.org/html/2504.19754v1)、
[Milvus 2.6 multilingual FTS](https://milvus.io)、
[RAG Techniques Compared](https://blog.starmorph.com/blog/rag-techniques-compared-best-practices-guide)、
[Agentic RAG Survey](https://arxiv.org/html/2501.09136v4)。

## 4. 对拍实验设计（cmd/bq-ragbench）

- **三方法**：sparse（rag.NewLocal TF-IDF）/ dense（rag.NewMilvusStore，IVF_FLAT
  COSINE nprobe16，与生产同参数）/ hybrid（rag.NewHybrid RRF）——全部生产代码路径。
- **同语料同覆盖**：沙盘复制 sampled 文件，两路索引同一集合，探针只从向量路索引成功
  面采样（413 失败文件不计入，避免覆盖不对齐污染结论）。
- **双查询族**：title（用户输入文本=文档原文，词面上界）/ paraphrase（deepseek 改写
  口语化症状问句，禁照抄——真实分布）。
- **组级判定**：命中=返回块所属知识组（用户输入文本）==目标组。同输入多案例归档是
  语料常态，doc 级判定会把兄弟案例误判为 miss。
- 指标：hit@1 / hit@5 / MRR / p50 / p95 时延；索引成本（耗时、413 失败面、TF-IDF
  内存增量）。

## 5. 对拍结果（2026-10-08，215 实机，sample=400）

**索引成本（向量路开闸的代价面）**：

| 项 | 值 | 外推全量 4441 份 |
|---|---|---|
| 索引成功面 | 393/400，失败 7 全因 TEI 413（540~1680 tokens 被拒，1.8%） | ~80 份索引失败 |
| 索引耗时 | 1h6m20s（均值 19.9s/文件，Flush 主导） | **≈12 小时/次启动重索引** |
| TF-IDF 内存 | 10 MB（400 文档） | ~110 MB，可忽略 |

**检索质量（topK=5，组级命中；标题族 n=200 有效）**：

| 查询族 | 方法 | hit@1 | hit@5 | MRR | p50 ms |
|---|---|---|---|---|---|
| title | sparse | 21.5% | 23.5% | 0.220 | 0 |
| title | dense | 10.5% | 24.5% | 0.136 | 9 |
| title | hybrid | 19.5% | 35.5% | 0.254 | 10 |

> 改写族（n=32）数据**作废**：`qcase` 无 json tag，改写缓存序列化成空壳对象，复载后
> 整族退化成空查询（工具缺陷已修，含 deepseek-flash 推理模型 max_tokens 烧空问题；
> 复测挂账到清淤后的干净语料——在 97% 残留的语料上复测无意义）。

**解读（三条决定性结论）**：

1. **三方法在标题族打平**（hit@5：sparse 23.5% ≈ dense 24.5%）——查询文本=文档原文
   的词面上界场景，向量路都拉不开差距，**向量面开闸在当前语料上零增益**。
2. 根因是语料而非检索器：标题族连 24% 都不到，因为区分性信号（用户输入）只占每份
   案例的一个标题行，正文是近乎相同的 mock 样板/长报告，embedding 和 TF-IDF 都在
   噪声里排序。
3. **语料构成实锤（清淤才是 P0）**：215 的 4441 份中 **4319 份（97%）是 mock 时代
   残留**（9 月共享目录时代 e2e/测试落下的；其中 2224 份带显式 mock 标记可被存量
   bq-kbclean 直接识别），**真实案例仅 125 份 / 105 组**（10 月）。检索任何升级都在
   给垃圾做精排。

**向量路开闸裁决输入**：当前语料下不成立——零检索增益 + 12h/次索引成本 + TEI 413
前置修复 + Milvus 常驻内存。清淤后若真实知识组增长到 TF-IDF 词面明显不够用（同义
改写召回需求实证），再按 §6 P0-b 前置修复后重开对拍。

**挂账**：①215 存量清淤执行序（bq-kbclean mock 标记 → --dedupe → 09xx 日期启发
剩余 ~2000 份挂运维拍板，dry-run 先行）；②干净语料上 bq-ragbench 复测（改写族修后
首测）；③MilvusStore Flush 批量化（agentkit 侧，仅当向量路线复活才立项）。

## 5.5 追加：清淤执行与语义面事故（2026-10-08 晚，同窗落地）

**清淤已执行**（备份 `/opt/bianque/knowledge-cases-pre-dedupe-20261008.tar.gz`）：
4446 → **127 文件 / 107 组**（19MB → 1.3MB）。三连：mock 标记 2330 → 09xx 日期启发
1989 → dedupe 收尾 0（10 月组内最大 3 份，keep=3 零删）。真身即 §5 判断：清完只剩
10 月真实案例。

**连带发现并修复生产事故：语义面静默关闭**。清淤后重跑 bge 基线校准时撞 TEI 413
——某路由条目（route_desc+触发词行）514 tokens 超 TEI 512 上限，**生产 boot 装配与
治理热更双 WARN 后语义层一直处于关闭态**（静默旁路设计的代价面：故障只有 WARN 无
告警）。修复=TEI 重建加 `--auto-truncate`（裸布尔形态；413 变 200）。教训：语义面
装配失败这类「增益件静默降级」需要观测显形（挂账：WARN 计数进 metrics/总览告警）。

**五路校准对拍（golden 32 例=27 路由+5 负类；零误接管档）**：

| 配置 | 路由类正确 | 建议 min_score |
|---|---|---|
| **bge 基线（现役）** | **4/27 @ 0.60** | **维持 0.60 不变** |
| qwen 裸 | 2/27 @ 0.70 | 弃 |
| qwen+instrA（官方 Instruct/Query 形态） | 2/27 @ 0.65 | 弃 |
| qwen+instrB（短中文指令） | 3/27 @ 0.65 | 弃 |
| bge+instrA（对照组） | 1/27 @ 0.65 | 前缀伤非指令模型（预期内） |

裁决：**instruction 前缀未解锁 Qwen3**（均不敌 bge 基线），批次 230 代码件保留为
能力、`query_instruction` 配置不启用；qwen 侧车用毕即撤（GGUF 留盘）。语义层真瓶颈
=**条目面自混淆**：77 条目间 719 对 cosine ≥0.60（imports/* 家族语义拥挤）——增益
杠杆在条目文本加富/合并，不在 embedding 模型侧。

## 5.6 追加二：干净语料复测 → 开闸裁决修正（2026-10-08 晚）

清淤后全量复测（132 文件/111 组，10 月真实案例；改写族 n=11 小样本但方向明确）：

| 查询族 | 方法 | hit@1 | hit@5 |
|---|---|---|---|
| title（n=100） | sparse | 47% | 78% |
| title | dense | 47% | 75% |
| title | **hybrid** | **55%** | **81%** |
| paraphrase（n=11） | sparse | 18% | 72.7% |
| paraphrase | **dense** | **54.5%** | **90.9%** |
| paraphrase | hybrid | 36.4% | 81.8% |

**裁决修正：向量路开闸成立**。上午「零增益」是 mock 垃圾语料的结论（正文样板化，
无语义信号可提）；真实案例（丰富诊断报告正文）上 dense 在改写族 +18pp——语义改写
与报告原文措辞差异大，正是 dense 的主场。且开闸成本已坍缩：语料 132 << 500 截断线、
索引 22 分钟一次性后台、Milvus 容器本就常驻（零新增内存）、TEI 413 已修。

**已执行**（同窗发版 ead2d73）：config-prod 开 `rag.backend: milvus`（address
milvus:19530）→ boot 日志实证「知识检索后端: hybrid（milvus 向量 + TF-IDF 词料，
RRF 融合）」；语义面复活（「意图语义层已装配 min_score=0.60 query_instruction=false」
——TEI auto_truncate 修复生效）；飞轮组去重闸在产显形（cap=5）。回滚=config-prod
摘 backend 行重启（bak-pre-ragmilvus-20261008 已留）。

复测附注：rebench 用的 bench 产物是 228 首跑版（qcase json tag/max_tokens 两修前的
构建）——改写族 n=11 直接评自内存 out 未过缓存往返故数据有效，但 49/60 空产出（旧
max_tokens）与缓存空壳缺陷仍在；工具修后版本已随 228 入仓，下次复测用新构建。

## 6. 建议路线（待拍板）

- **P0-a 语料质量先于检索器（已实施为批次二百二十七）**：飞轮归档按用户输入组饱和
  上限（`knowledge.flywheel_group_cap`，缺省 5，显式 0 关）+读出侧组内去重包装
  （topK×3 超采样后组内保首个，三后端形态统一生效）+存量压缩工具
  `bq-kbclean --dedupe`（215 存量 4441 份→259 组，回收 ~94% 重复行挂运维拍板执行）。
  知识组数是检索质量的第一杠杆：>94% 索引行是重复副本时，任何检索器升级都在给
  副本做精排。
- **P0-b 向量路开闸三前置**（结论待对拍数据支撑）：TEI 开 auto_truncate（docker run
  参数级）或 chunker 块长收敛到 512 token 内；MilvusStore Flush 批量化（agentkit 侧
  改造，19.5s/文件预计降一个量级）；500 截断改为配置化+告警显形。
- **P1 rerank**：TEI 部署 bge-reranker-v2-m3（CPU 可跑），召回 topK 20→精排 5。
- **P1 语义层增益**：embedder 支持 query 侧 instruction 前缀（解锁 Qwen3 类指令感知
  模型正确用法）+语义条目文本加富（症状词+样例句）——10-04 实测已定位根因，代码侧
  小改直接抬 3/21 接管率。
- **P2 chunk 富化零 LLM 版**：文档标题+heading 路径拼入 embedding 文本。
- **不做**：GraphRAG、多模态、自建向量库。

## 7. 挂账

- 对拍工具 bq-ragbench 是否入册常态化（如按周跑批观测检索质量漂移）——待对拍结论后定。
- milvus standalone v2.4.15 → 2.5+（内置 BM25 hybrid）升级——仅当拍板走向量路线才立项。

## 5.7 追加三：条目加富实验（2026-10-09，批次二百四十七，诚实收口）

hub oo-devops 1.2.0（19 条 route_desc 差异化：产品症状词+「走某某专家」边界句）热同步 215 后：

| 指标 | 改前 | 改后 |
|---|---|---|
| boot 自混淆审计 | 749 对 | **721 对**（-28） |
| 校准 0.60 档接管 | 4/27、零误接管 | **4/27、零误接管（逐档全等）** |

**结论：混淆计数下降但接管率不动**——根因两层：①golden 未命中 23 例主体是「链/平台条目 vs
域专家」之争（fault-diagnosis/system-patrol/ask-ops 期望被 memory-analysis/host-quick-audit 抢位），
与产品家族对无交；②0.55-0.60 近失带是 bge-small-zh 在该条目群的判别天花板（workflow 多数已带
边界 desc，通用润色被实测证伪）。裁决=1.2.0 保留（混淆降+LLM 候选面边界更清晰、零副作用），
**停止投机堆词**。下一档真杠杆（未做，需实验设计）：症状样例句入 desc（few-shot 形态而非散文
润色）或更强嵌入模型（宿主 11G 内存约束在案，bge-m3/Qwen3 fp16 均不可行）。
