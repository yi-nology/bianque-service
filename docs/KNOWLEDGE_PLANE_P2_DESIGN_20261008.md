# 知识平面二期设计——从管理面到治理闭环（2026-10-08）

> 批次二百三十四（d88e984）补齐了行业基本盘（文档管理/状态显形/召回测试）。
> 本文回答「下一层复杂功能做什么」：对拍行业深水区功能，结合 bianque 独有数据
> 基础给出两条轨五个候选，附推荐与拍板点。

## 0. 判断：二期该做什么

行业知识库（Dify/FastGPT/RAGFlow）是「人上传 → 应用查询」的单向流，其复杂功能
（爬取同步/父子分段/GraphRAG）都在优化这条流。bianque 不是这个形态：

1. **知识自动生长**：飞轮把 succeeded 会话归档成案例（生产 134 篇/107 组）——知识
   供给侧已经自动化；
2. **消费行为全程留痕**：agent 的 `search_knowledge` 调用落 `bq_event`——
   `tool_call` 事件存 query（args，CapToolArgs=500 字够用），`tool_result` 按
   call_id 配对存结果文本（含【file】出处行，CapToolResult=2000）。

**二期主张：把这两个独有数据源变成功能——让知识「从使用中生长、按证据治理」。**
行业要靠埋点才能做的「检索分析/语料运营」，bianque 数据已经在库里。

## 轨 A：知识治理闭环（bianque 特色，零部署依赖，纯本仓）

### A1 检索观测与零命中挖掘（价值最高）

**问题**：语料该往哪长，现在靠猜。

**方案**：新增 `GET /api/v1/knowledge/insights`，聚合 bq_event 中 `tool=search_knowledge`
的调用对：

| 观测件 | 数据源 | 产出 |
|---|---|---|
| 文档热度榜 | tool_result 文本聚合【file】引用 | 每篇文档「被 agent 引用 N 次」——手册 vs 案例谁真在被用，证据驱动裁汰 |
| 零命中查询榜 | tool_call(query) 配对空 result | 语料缺口清单：用户在问什么而库里没有 |
| 检索趋势 | 调用量/零命中率按周 | 治理动作（清淤/补料）前后的效果对照 |

前端：知识页新增「检索观测」Tab（复用 charts 图表族）；零命中榜支持一键跳转新建
文档（预填 query 为素材）。

**注意点**：tool_result 是截断摘要（2000 字）且为多会话聚合，解析【file】用「行首
【」锚定+容错；零命中判据=result 为空串（search_knowledge 空结果即空串，已核实）；
聚合走现算（量级 ~10^3 事件）或懒汇总，不做汇总表（YAGNI）。

**复杂度**：中（一个聚合 handler+遍历查询+前端图表 Tab）。**价值**：飞轮平台独有
的元能力——行业对标无先例可抄，也是领先面。

### A2 知识组治理台

**问题**：同输入反复诊断各归档一份（215 实测 4441 份仅 259 组、>94% 重复副本），
清淤靠一次性运维（bq-kbclean --dedupe CLI），饱和闸拦截只有 INFO 日志——治理
不可持续、不可见。

**方案**：

- 组视图：`GET /api/v1/knowledge/groups`（组键/案例数/饱和度 X/cap/最新更新时间，
  键语义单源 internal/kbgroup，生产 107 组全量现算无压力）
- 组折叠：`POST /api/v1/knowledge/groups/collapse`（组内保最新删其余——复用本批
  delete 通道：文件删除+Milvus DeleteFile+LocalRescan；bq-kbclean --dedupe 的
  控制台化，语义同源）
- 前端：文档管理页加「按组聚合」视图（组卡片→组内案例清单→折叠/保留按钮）；
  飞轮闸拦截记录从日志透出为 API（background.go 饱和跳过时发一个 metric/事件）

**复杂度**：中。**价值**：把 10-08 清淤从一次性运维变成持续运营动作。

### A3 案例→手册提升（知识质量升级通道）

**场景**：飞轮案例是好素材但糙（含会话脚手架/引导话术）；手册精炼但少。

**方案**：文档详情抽屉加「提升为手册」——案例内容预填进新建弹窗（可编辑）→
落 knowledge 根成 manual 手册 → 原案例可选删除。纯前端为主（复用本批 create
modal + docs 数据），可选 `POST /knowledge/doc/promote` 服务端拷贝改名一步到位。

**复杂度**：低。**价值**：飞轮产原料、人炼成品的闭环——与「会话沉淀工作流」
（promote-draft，会话→工作流）理念同源，补上「案例→知识」这第三条沉淀通道。

## 轨 B：检索质量升级（行业对标深水区，动 agentkit/部署）

### B1 heading 富化（RAG 评估挂账 P2，本批实测补锤）

**实测依据（批次二百三十四视检）**：查标题词（手册/加固/SSH）0 命中——切块语义
标题进 metadata 不进索引文本，正文词（fail2ban）才命中。

**方案**：agentkit 索引侧把 heading 路径拼进打分/embedding 输入（`heading\ncontent`），
**展示 content 与工具输出不变**（工具侧已有【file > heading】包装）；TF-IDF 路改
tokenize 输入、milvus 路改 embed 输入。milvus 需全量重索引——v0.14.3 IndexQuiet+
批末 Flush 已把成本从 22min/135 文件压下来（批 236），重索引成本可控。

**复杂度**：中（agentkit 改+bianque 升版+重索引+bq-ragbench 对拍验证增益）。

### B2 召回对比测试（FastGPT 招牌）

召回测试页加对比模式：同 query 三路（dense/sparse/hybrid）并排命中+重合度标注。
依赖 milvus 形态（local 降级单路）。价值：215 上调 backend/阈值时从拍脑袋变看数据。
**复杂度**：中。建议随 B1 同窗做（对拍基建共享）。

### B3 rerank（RAG 评估挂账 P1）

TEI 部署 bge-reranker-v2-m3 → hybrid RRF 后 top20 精排 top5。跨仓（agentkit rerank
阶段）+215 部署+校准对拍，**复杂度高**。建议 B1 落地后用 bq-ragbench 对拍数据决定
是否值得（清淤后 dense 已 +18pp，rerank 边际收益需重测）。

## 推荐与拍板点

**推荐组合：A1+A2+A3+B1**（一批或 A/B 分两批）。

- A 轨三件纯本仓、零部署依赖，把飞轮平台独有数据变成功能——「检索观测」是行业
  没有的领先面，「组治理」「案例提升」把 10-08 的清淤经验产品化；
- B1 依据最硬（实测标题词零命中）且与 236 的 Flush 批量化红利衔接；
- B2 可随 B1 捎带（对拍基建共享）；B3 挂账等对拍数据。

**拍板点**：
1. 范围：A+B1 一批做完 vs 只做 A 轨（B1 动 agentkit 需重索引，节奏独立更稳）？
2. A1 零命中榜的隐私边界：query 原文直出（运维场景内部工具，建议直出）vs 脱敏？
3. B3 rerank：等 B1 对拍数据再定 vs 本批一起上（不推荐，校准周期长）？
