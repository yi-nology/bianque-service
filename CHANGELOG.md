# Changelog

格式遵循 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)；
版本节奏随 Phase 里程碑（见 `docs/PHASE*_PLAN.md`），条目按日期倒序。

## [Phase④] - 2026-11-11 · 批次四百五十三 · 本机批量执行整批预算钳制修复（issue #1）

### Fixed
- ⭐ **`sshx.batchLocalStatus` 整批预算钳制**（`tools/sshx/execlocal.go`）：原实现把
  「钳到调用方上界」写成了「钳回缺省 60」——`budget > totalSec` 时预算被硬置 60，
  调用方给的 `maxTotalSec` 形参形同虚设。两个方向都错：`maxTotalSec < 60` 越过硬顶
  （issue 复现：10s 硬顶实际跑 16s+、8 条全部执行零超时标注）；`maxTotalSec > 60`
  （生产 `approved.go` 的 900s 变更预算）被压回 60s——`timeout×N > 900` 时（缺省
  120s × N≥8，主场景「一次审批批量装包/重载」）未执行条目返回空输出 +
  `timedOut=true`，与「跑了但超时」不可区分。修复为与远端 `batch.go BatchBudgetCap`
  同源公式 `min(timeout×N, maxTotalSec)`（`maxTotalSec ≤ 0` 归一 60，缺省口径行为
  不变）——同一审批单在本机（`sshx.IsLocal` 回环）/远端两类目标上预算口径一致，
  审计记录不再出现同批命令两类目标的分叉表现。`BatchLocalStatusBudget` 注释同步
  对齐公式口径。
- 回归测试 `TestBatchLocalStatusBudgetCap`（table-driven 四例）：issue 复现口径
  （10s 硬顶截断，第 6 条起预算耗尽）、生产口径 900s（8 条全执行——修复前首条 70s
  后 2~8 条全被误标超时）、`min` 取 `timeout×N`（超大硬顶不放大预算）、
  `maxTotalSec≤0` 缺省 60（行为不变）。既有 `TestBatchLocalStatusBudgetExhaustionMarked`
  调 `BatchLocalStatus`（totalSec 走缺省 0 ⇒ 60），从没进参数化分支——这正是缺陷
  漏网的原因（issue 指出）。核对 `readonly.go` 两处本机调用点
  （`execSingleCore`/`execMultiCore`）：`totalSec` 与远端分支同一形参透传，口径一致，
  无需改动。

### Changed
- **依赖地板提升**（`go get -u ./...` 全量测试后钉回破坏性升级）：保留安全升级
  `chromedp v0.19.1→v0.23.0`、`eino v0.9.21→v0.9.23`、`pgx/v5 v5.11.0→v5.12.0`、
  `mcp-go v1.1.1→v1.5.0`、`nats.go v1.54.0→v1.55.0`、`gorm.io/driver/postgres
  v1.6.2→v1.6.3`、`jsonschema/v6 v6.0.2→v6.0.3`、otel/x 系列 patch 级与间接依赖
  一批。**钉回**（破坏性，需单独批次迁移）：`apache/thrift v0.25.0`（生成代码
  ReadStructBegin 等签名全变，hz 生成面整体不兼容，钉回 v0.13.0）、
  `milvus-proto/go-api/v2 v2.6.x`（milvus-sdk v2.4.2 编译断，钉回
  v2.4.10-0.20240819）、内部生态全家桶 `yi-nology/agent-harness v0.12.0` /
  `agent-memory v0.9.0` / `oagentkit/*`（guardx 0.24、toolgate 0.17 等——
  `policy.Op.Mutating` 变三态 `*bool` 属语义迁移，非机械适配）/ `oekit/*`
  （pkg 0.42、hertz 0.11 等）。go 指令 1.27（已在位）。

## [Phase④] - 2026-10-26 · 批次四百五十二 · markettool 装包闸参数透传（装包闸的客户端最后一公里）

### Added
- **`bq-markettool install/update --allow-missing-deps / --allow-destructive-tools`**：
  批次四百四十二 depends_on 闸与四百四十四知情同意闸的客户端出口。缺省不传（闸照常
  拦——**同意是管理员的显式动作，不是工具的缺省**）；服务端拒装文案里的 API 字段名
  在 CLI 错误里追加一行翻译成 `--allow-*` 旗标名（不翻一层，管理员要二次猜）。
- **expected_fingerprint 客户端现算恒传**：`apiInstall` 对解析完成的包现算 pack.yaml
  sha256 逐字透传——路径通道服务端读同一文件、按值通道 zip 同一目录，字节恒一致
  ⇒ 把「装上的是本地解析过的那个包」钉进协议：zip 传输损坏/暂存被换显形为 400 拒装
  而非静默入包。读不到 pack.yaml 传空=服务端 TOFU 语义不变。

### Changed
- wire 逐字对齐 IDL plugin.thrift：JSON 路径通道三字段恒在（零值与缺席同义），
  multipart 按值通道同名 query 参数（服务端判 `== "true"`，false 不传）。整包 /
  `--expert` 迷你包 / update 批量升级三条调用路径共用同一 `apiInstall` 出口。
- 判据：`TestAPIInstallConsentWire`（httptest 捕获双通道请求钉 wire：fingerprint
  现算、旗标零值恒在/显式透传、false 不传、拒装文案保留原文+旗标翻译）。

## [Phase④] - 2026-10-26 · 批次四百五十一 · 外部接入面：工作流 × 可嵌入聊天挂件

把扁鹊的**工作流**以「智能客服」形态暴露给别的程序：右下角小气泡 → 点开右侧对话面板
→ 背后是工作流运行与**同工作流二次提问**。挂件零构建零依赖（一个 JS + 一份 CSS），
任何程序一个 `<script>` 挂上；Go 程序另有零依赖 SDK。

### Added
- **外部接入面** `internal/extapi`（独立端口，缺省硬关，Bearer 鉴权）：
  - `GET /v1/workflows` 工作流清单（平台全局链 + 包声明链）；
  - `POST /v1/runs` 启动工作流运行（`{"workflow":"workflow/custom/x","input":"…"}`）；
  - `GET /v1/runs/{id}` 运行快照（状态/环节/报告/用量成本）、`GET /v1/runs/{id}/report`
    报告全文、`GET /v1/runs/{id}/events?after=N` 事件流（SSE，带游标）；
  - `POST /v1/runs/{id}/questions` **二次提问**：走 `session.InjectInput` **同会话续跑**
    ⇒ 问的是「基于这次工作流已有结论」（链节点历史/采集事实/记忆召回都在同一会话）。
- **可嵌入聊天挂件**（`internal/extapi/assets/`，`go:embed` 进二进制）：右下角小气泡 →
  右侧对话面板（工作流选择器、流式答复、追问、未读角标）；与控制台令牌同源
  （玫瑰品牌色、12·18px 圆角、明暗双套、线性 SVG 图标，**不用 emoji**）。
  ⚠️ 挂 **Shadow DOM**：宿主页面全局样式（如 `button{padding}`）会漏进挂件并把图标挤没。
- **Go SDK** `sdk/bianque`：零第三方依赖，`Workflows / Run / Wait / Get / Report / Ask / Events`。
- 文档 `docs/EXTERNAL_INTEGRATION.md`（嵌入片段、REST 契约、治理口径、边界取舍）。

### Fixed
- `chain.ChainSvc` 新增 `RunWith`（带目标与执行策略档）；`Run` 委托它，行为逐字不变。
  外部接入面需要指定**集群目标**（host/cluster 互斥）并把策略钉在 **plan**。
- `chain.ChainSvc.RunWith` 支持**用 slug 触发**（此前只认模板 id；自定义链 id 是 32 位短码、
  slug 才是用户句柄 ⇒ 拿 slug 触发会 404）。包声明链 id==slug，语义不变。
- `model` 新增 `CreatorExtAPI`（机器身份前缀 `extapi:`）⇒ 外部调用不进配额、不置目标反问。

### Notes
- ⚠️ **工作流标识放请求体，不放路径**：slug 形如 `workflow/custom/x`（**含斜杠**），
  Go 路由通配符只吃一段 ⇒ 主推 `POST /v1/runs`；`POST /v1/workflows/{slug}/runs`
  保留为 REST 别名（需 `%2F` 编码）。
- 治理口径（装包≠开洞）：缺省硬关 / token 必填 / 机器身份 / **policy 钉 plan**
  （外部程序无审批面，confirm 类工具只出方案不执行）/ **CORS 缺省不放行**
  （跨源嵌入须显式登记 `ext_api.allowed_origins`）。

## [Phase④] - 2026-10-26 · 批次四百四十九 · 知识平面治理闭环（A1 检索观测 / A2 知识组治理台 / A3 案例→手册）

依据 `docs/KNOWLEDGE_PLANE_P2_DESIGN_20261008.md`（知识平面二期设计，推荐 A1+A2+A3+B1）。
本批取 **A1+A2+A3**（纯本仓、零部署依赖）；**B1（heading 富化）挂账**——它要改
agentkit 上游 + milvus 全量重索引，跨仓且依赖部署，节奏独立。

### Added
- **A1 检索观测**（`GET /api/v1/knowledge/insights`）：文档热度榜（每篇被 agent 引用
  多少次）/ 零命中查询榜（语料缺口清单）/ 检索趋势（按周）。数据源=bq_event 中
  `tool=search_knowledge` 的调用对，**现算**（量级 ~10^3，不做汇总表）。
  行业对标无先例可抄——检索分析在 Dify/FastGPT/RAGFlow 里要靠埋点才能做，而
  bianque 的检索行为本来就在 bq_event 里。
- **A2 知识组治理台**（`GET /api/v1/knowledge/groups` +
  `POST /api/v1/knowledge/groups/collapse`）：组键/案例数/饱和度/最新更新；折叠=
  **保最新 1 条删其余**（复用既有删除通道：文件删除 + 向量面定点删除 + 词料路重建）。
  把「同输入反复诊断各归档一份」的一次性运维（bq-kbclean --dedupe CLI）搬进控制台。
- **A3 案例→手册提升**（`POST /api/v1/knowledge/doc/promote`）：复制案例到
  knowledge 根成手册，**会话脚手架由服务端剥除**；同名手册拒绝而非覆盖。
- **前端**：知识页新增「检索观测」「知识组」两个页签；文档管理页内加「逐篇清单 /
  按组聚合」切换；案例行加「提升」入口；零命中榜有「补料」按钮（query 预填新建弹窗）。

### Fixed
- ⭐ **架构门禁抓到未登记的内部依赖**：`internal/service/knowledge` 依赖
  `internal/kbgroup`（组键单源）而 service 模块的 `requires` 未登记 ⇒ 补
  `docs/architecture-policy.yaml`（**先改 policy 再写代码**）。

### 口径纪律（三条实弹结论）
1. **`args`/`result` 都是 JSON 字符串**（eino 序列化形态）：`args` =
   `{"query":"..."}`、`result` = `{"results":"【file > heading】..."}`——不是裸文本，
   须二次解析；零命中判据= `results` 为**空串**。
2. **配对键必须含 step**：call_id 是**环节内**短 ID（t1..，`toolPairer` 单环节一个），
   且扇出子诊断/并行巡检是**子协程并发跑** ⇒ 同一 session 下两个环节的 t1 会交错落库
   ⇒ 配对键是 `(session, step, call_id)`，不是 `(session, call_id)`。
3. **「未配对」单列，不并入零命中**：工具异常/超时 ≠「库里没有」——混算会把工具
   故障当语料缺口，治理动作直接跑偏。

### 判据（13 条后端 + 9 条前端，含反向验证）
- 后端：args/result 的 JSON 形态、出处行两种包裹形态与截断半行、零命中判据、
  未配对 ≠ 零命中、非检索工具不计入、**跨 step 配对（交错 + 声明/结果反序两场景）**、
  周键以周一为首日、组键归一化、饱和度与可折叠数、折叠保最新、提升剥脚手架、
  同名拒绝、非案例源拒绝、路径穿越消毒。
- ⭐ **反向验证抓到判据自身有洞**：配对键去掉 step 后，最初的判据**仍全绿**——
  因为「声明与结果紧邻成对」的用例里去掉 step 恰好也能配对正确 ⇒ 补
  「交错」与「**声明顺序与结果顺序相反**」（并发抢调度的真实形态）两条才精准变红。
  ⇒ **纪律：判据必须打在「配对键真正被读取的那个量」上**。
- ⭐ **判据当场抓到一个 UTF-8 字节切片缺陷**：出处行解析用 `line[1:end]` 取「【」与
  「】」之间内容，但「【」是 **3 字节**（e3 80 90）⇒ 按字节切 1 位切进字符中间，
  实弹产出 `"\x80\x90cases/a.md"`；另钉住闭括号是 **U+3011**（与开括号 U+3010
  是不同码位，用同一字面量会命中起点索引 0）。

### Changed
- ⭐⭐ **`/knowledge/docs` 补服务端分页与过滤**（**既有**端点的 YAGNI 假设已失效）：
  原注释写「量级 ~10^3 全量直返（无分页——YAGNI）」，**生产实长到 5998 篇** ⇒ 实测
  **5.5s / 1.4MB** ⇒ 浏览器渲染 5998 行**直接崩页**（目视复现：点「文档管理」白屏
  重载）。⇒ 新增 `page`/`page_size`/`filter`/`team_slug` 四参（`page=0` 保持全量，
  **兼容旧调用方**）；团队详情抽屉改走 `team_slug` 服务端过滤（原先下载全量再本地筛）。
  ⇒ **纪律：「量级 ~10^3 无需分页」这类假设必须随规模复核**——它写在注释里，没有任何
  机制会在规模涨上来时提醒你。
- ⭐ **语料扫描合并单次读 + 短 TTL 缓存（单飞）**：`docTitle`/`KeyFromDoc`/`InputFromDoc`
  各自开一次文件 ⇒ 5994 案例 = **1.8 万次 open**，groups 端点 **2.7s**（浏览器点击超时）
  ⇒ 合并成一次读 + 缓存（目录树指纹做失效锚点，折叠/提升后显式失效）⇒ **0.043s**。
- **总览页布局修**（用户指画「很难看」）：诊断出**四条不同根因**——① 「快速发起」卡只有
  1 按钮 + 1 说明却独占 `md=4`（1/6 宽）⇒ antd 在窄列里把中文**逐字竖排** ⇒ 文案压缩；
  ② 卡体未撑满行高（内容少时下半截露白）⇒ 各卡 `height:100%`；③ 第三行栅格
  `8+10+8=26` **溢出 24** ⇒ 换行后右侧留空 ⇒ 改 `7+9+8=24`；④ 「最近会话」卡被同行
  趋势图撑高 ⇒ 同 ②。
- ⭐ **页面顶栏身份区（ADMIN / 用户名 / 修改密码 / 退出）整块删除**——与侧栏底部用户
  菜单（设置 / 明暗 / 退出登录）功能重复。⚠️ **但「修改密码」此前只存在于顶栏** ⇒
  直接删会让初始口令治理（服务端对除改密面外一律 403）**没有出口** ⇒ 把管理员锁在门外。
  ⇒ 改密入口**迁进侧栏菜单**（弹窗同迁），顶栏只保留「默认口令」红标（强制改密的
  紧急出口）。⇒ **纪律：移走入口前先确认功能有第二落点——「重复」不等于「可删」**。

### Fixed
- **架构门禁抓到未登记的内部依赖**：`internal/service/knowledge` 依赖
  `internal/kbgroup`（组键单源）而 service 模块的 `requires` 未登记 ⇒ 补
  `docs/architecture-policy.yaml`（**先改 policy 再写代码**）。
- ⭐⭐ **总览页「卡片大小不一致」的根因是 antd 栅格的隐性行为**（用户指画「资产健康」区
  五张子卡高低不齐）：**antd 的 `Col` 是 `display:block`（实测）⇒ 不随行高拉伸** ⇒
  Card 的 `height:100%` **没有参照物** ⇒ 同排卡片仍然不等高。
  ⇒ 修法 = Row 显式 **`align="stretch"`**（缺省 `start`）+ Col 内 Card `height:100%`。
  ⇒ 另有第二个坑：**`styles` 是语义化插槽，antd Card 没有 `root`**（只有
  header/body/extra/actions/title/cover）⇒ 根元素 flex 只能走 `style`；且 body
  **不能用 `height:100%`**（Card 是 head+body 结构，body 占 100% 会连 head 一起超出
  卡体 ⇒ **内容被裁**，实弹「描述现象即可」整段消失）⇒ 正确形态是
  **根 `style` 纵向 flex + body `styles.body` 用 `flex:1`**。
  ⇒ 同源修正：KPI 五卡 / 洞察三卡 / 最近会话+趋势 / 工作流内置流程条（四处同排多卡）。
  ⇒ **验证方式改为量尺寸而非看截图**：headless Chrome + CDP `Runtime.evaluate` 取
  `getBoundingClientRect`（实测 KPI 五卡 118 vs 161 → 修后全 181；资产健康五卡全 98）。
  ⇒ **纪律：布局问题先量尺寸再改代码**——截图只能说「看起来不齐」，量得出「哪一行不齐、
  差多少」。

## [Phase④] - 2026-10-23 · 批次四百一十九 · 形态 B 可行性实测 + 「题面规范」下沉上游

### Added
- **二分类 golden 集**（`internal/engine/scheduler/testdata/golden_decision_binary.yaml`，
  59 条）：标签二值化（want_target=self → knowledge_question，其余 → ops_incident），
  **并自带问法**（`question` 段）——问法从此**可版本化、可复现**，不再藏在调用点代码里。
- **标定器支持 golden 自带问法**：`decisioncheck` 的 golden 文件可声明
  `question{type,instructions,criteria}`，缺省仍是路由问法（choice over 当前路由表
  候选集）⇒ 同一套工具可标定**任意判定任务**（路由 / 二分类 / 未来的门控面）。
- **次要口径「最高准确率档」**：主口径仍是「零误派的最高覆盖档」，另把「若业务愿意
  接受 N 条误接管，最优档在哪」摆在明面上（**不是推荐**，是数据）。

### Changed
- **本仓 plan 槽的问法改成「类别特征」式**（见下）——原先是「是否要求产出方案…？」
  这种**动作指令**式问法。

### 结论（真机实测，自托管 Laya 0.4.13）
1. **形态 B（二分类门控）可行**：门槛 0.6 时 **准确率 92.7%**、覆盖 69.5%、误接管 3 条；
   门槛 0.4 时准确率 89.4%、覆盖 79.7%。对比形态 A（路由直答）的 55~60%。
2. **根因是「题面写法」，不是任务、也不是候选顺序**（同一个二分类任务）：
   | 描述写法 | 准确率 | 行为 |
   |---|---|---|
   | 动作指令式（「可以直接回答的…���/「需要派专家的…」） | **12.7%** | 63/63 全判同一标签 ⇒ **退化成常量输出**（置信度还普遍 0.9+） |
   | 类别特征式（「询问概念、原理、定义…」/「描述故障、异常、容量…」） | **81.0%**（门槛 0.6 档 92.7%） | 有区分度，且**候选顺序对调结果完全相同** |
   ⇒ 最危险的失效形态不是「乱判」，而是**恒定输出 + 高置信度**——它不报错，只让判定
   **静默失效**（看起来像「模型不行」）。
3. **形态 A 的失败不是问法问题**：路由候选本来就是**类别特征式**描述（专家职责描述），
   仍只有 55~60% ⇒ **任务本身难**（25 路语义路由）⇒ 形态 A 维持 off。

### 下沉上游（契约级知识，所有宿主共用）
- `oagentkit/llm` PR #42：客户端包文档新增「**题面规范**」（问法的载体）。
- `agent-harness` PR #21：判定面契约（`protocol/decision.go`）新增「**题面约定**」
  （跨宿主契约那一侧）。

## [Phase④] - 2026-10-23 · 批次四百一十七 · 决策面门槛标定三件套（golden 决策集 + decisioncheck 标定器 + 真机数据）

### Added
- **`internal/engine/scheduler/testdata/golden_decision.yaml`（51 条）**：决策面
  「输入 → 期望路由」用例集，素材取自意图路由的**历史事故固化集**
  （`golden_routing.yaml` 同一批真实输入，期望落点取其 want_target 的**尾段**——
  决策面候选集是「路由名」不是完整 slug；概念题（want_target=self）不入本集：
  self 是概念自答伪路由，不在决策面候选集里）。
- **`cmd/tool decisioncheck`（标定器）**：用**真实决策端点**重放 golden 集 ⇒ 逐用例
  判定（选中路由 + 校准置信度）+ **门槛扫描表**（各档覆盖/命中/**误接管**/准确率/
  覆盖率），推荐门槛 = **误接管为 0 的最高覆盖档**（零误派优先、覆盖次之；与
  routecheck 语义路由的取档口径同款）。**需要真实端点**（mock 恒定答案，标定不出
  东西——mock 验接线、标定验质量）。
- 单测 4 组：扫描算术（误接管 = 达门槛但选错，不是「选错」）、推荐规则、档位解析、
  golden 集齐整性。

### Fixed
- **标定器自己的两个缺陷**（第一版真机跑就暴露了）：
  1. **零数据时给「推荐门槛」**：端点不通 ⇒ 全部用例判定失败 ⇒ 覆盖 0、误接管 0 ⇒
     旧逻辑推荐了 0.70（「零误接管」是因为什么都没采纳——**空推荐比不推荐更坏**：
     照着它设门槛 = 快路径永不生效，而报告看着像「没有误派」）。修法：覆盖为 0 的
     档位不进推荐；全部用例判定失败 ⇒ 直接失败退出，不出报告。
  2. **门槛不可跨候选集移植**：门槛比的是分布集中度，候选集一变含义就变 ⇒ 标定
     结论**随当前路由表**重跑（候选集取自平台装配面同一份路由表）。

### 结论（真机标定数据，2026-10-23，自托管 Laya 0.4.13）
**决策模型在 51 条历史事故集上只有 55~60% 准确率，各档都有误接管 ⇒ 形态 A
（直答接管路由）当前不成立**，推荐门槛 = 无：

| 门槛 | 覆盖 | 命中 | 误接管 | 准确率 | 覆盖率 |
|---|---|---|---|---|---|
| 0.30 | 32 | 16 | 16 | 50.0% | 62.7% |
| 0.40 | 23 | 13 | 10 | 56.5% | 45.1% |
| 0.50 | 20 | 11 | 9 | 55.0% | 39.2% |
| 0.60 | 13 | 8 | 5 | 61.5% | 25.5% |

⇒ **形态 A 保持 `off`**（缺省即关）；先用 `shadow` 观测，或改用**形态 B（门控）**——
二分类（要不要问人/要不要升级）的选择空间小得多，准确率不是这个量级。
⇒ 同时**修正一处此前的错误信心**：批次四百零九的「接管 4/6 条」是 6 条输入的小样本，
真实事故集上只有 55~60% ——**小样本给的信心是假的，标定集才是判据**。

## [Phase④] - 2026-10-23 · 批次四百一十六 · 决策面下沉上游：本仓客户端删除，改用上游包

### Changed
- **删除本仓 `internal/decision`（System One 协议客户端 + 校准置信口径 + mock + 预热）**，
  改用上游 **`github.com/oagentkit/llm/decision`（v0.16.0）** ⇒ 消掉**第二份实现**
  （harness AGENTS.md 明令「与上游并存第二份实现」是重复面）。
  口径公式（choice `(N·p_top−1)/(N−1)`、score `max(0,1−Σpᵢ|i−m|/MAD)`、noul `|2p−1|`）
  与 mock/预热**逐字搬上游**；本地算法与后端 `x_jev_confidence` 逐位一致（实测
  0.9712 / 0.6769）⇒ 公式被后端实现交叉验证过这件事由上游文档承载。
- **依赖地板跟到发版时刻的最新**：oagentkit/agent v0.10.5→**v0.10.6**（router 决策面）、
  oagentkit/llm v0.15.2→**v0.16.0**（decision 子包）、yi-nology/agent-harness
  v0.11.0→**v0.12.0**（判定面契约），oagentkit/obs v0.9.5→v0.9.6（间接地板）。
  **下游若同步升级：跑 `go mod tidy`**（地板抬高对下游是隐式破坏性变更）。
- **架构 policy 撤登记**：`internal/decision` 模块（roots/requires/owner）从
  `modules` 段移除（包已不存在——留登记等于给门禁一个空模块），`engine` 的 requires
  去掉 `decision`；`tools/` 的注释同步（它现在只 import internal 一处 approvaltoken，
  决策面客户端是外部依赖，不在 modules 段登记）。

### Notes
- **编排留宿主、协议与口径下沉上游**（分层理由写进代码注释）：本仓意图路由是**六层
  决策链**（硬规则→消歧→P0→语义层→决策面→LLM 面→词表→兜底），且**mock/确定性
  模式下根本没有 LLM 面**（`chatModel=nil` ⇒ 上游 router 实例不存在）——快路径必须
  能在没有 LLM 时独立成立（e2e 与本地演示都跑 mock 档）。上游 router 的决策面是
  单层组件，直接套用会**让快路径在 mock 档变成死代码**。
- **接口不重造**：本仓的适配器实现上游 `agentkitrouter.DecisionFace` 窄接口 ⇒ 同一份
  实现既能接本仓六层链，也能插进上游 router（其它宿主直接复用）。
- **行为零变化**：决策面的判定语义（门槛/回落/影子/留痕/指标）逐条保持；变化只在
  「同一段代码住在哪个仓」。

## [Phase④] - 2026-10-25 · 批次四百三十九 · 图节点退避收编到 oekit/concurrency/retry

### Changed
- ⭐ **图节点退避收编到 `oekit/concurrency/retry`**（仓内最后一份手搓退避副本）：
  `graphRunWithRetry` 改用 `ekitretry.DoValue` ⇒ 退避序列/指数/MaxDelay 封顶/比例
  抖动/可重试门/ctx 取消**全部只有一份实现**。此前 `internal/llm`（重试模型）、语义面
  装配、milvus 重索引**都已收编**（近期提交 `89ced731`），**只有图层还手搓着**
  ⇒ 同一机制两份实现 = 退避口径迟早漂移（典型漂移：llm 层有 `MaxDelay` 语义与
  `JitterRatio`，图层两样都没有）。退避序列**逐项对齐**（上游 `Delay*2^(n-1)` ≡ 原先
  `base<<i`）；失败态/未解析变量留痕/fatal 短路三处语义**逐条保持**（既有判据复绿）。
- ⭐ **顺带解掉「`backoff_ms` 无上界」⇒ 运行时封顶 30s**（**不是保存期拒收**）：
  危害量化——`max_attempts` 有上界（≤5）但 `backoff_ms` 只校验非负 ⇒ 写 60000 时退避
  序列是 1/2/4/8 分钟（单节点合计 **15 分钟静默等待**），而**链级没有任何总超时
  兜底** ⇒ 一条链能静默挂住一刻钟（无报错、无进度）。⚠️ **为什么运行时封顶而不是
  保存期拒收**：拒收会让**存量模板加载即失败** ⇒ 存量链跑不起来 ⇒ 一次配置收紧变成
  生产事故（且当时 215 不可达、无法审计存量模板 ⇒ 不许在看不见存量的前提下收紧
  口径）⇒ 运行时封顶是**优雅降级**（等得短一点但跑得起来）⇒ 零存量风险。
- ⭐ **顺带解掉「退避 jitter」⇒ 与 llm 层同口径**（`JitterRatio=0.25`，比例抖动单侧
  向上 `[d, d*1.25)`）。⚠️ **上一轮写下的反对理由已过期**（记下来防自己打脸）：原文
  「加 jitter 会让『等多久』不可判定 ⇒ 不加」——**前提是「自己实现抖动」**；上游比例
  抖动**有界** ⇒ 判据断言**区间**即可判定。且 llm 层早已启用 ⇒ 图层不同步才是漂移。

### Notes
- ⚠️ **行为变更的判据不能默默改口径**（本轮踩到的真问题）：手搓的 `graphBackoff` 纯函数
  被删 ⇒ 两条旧判据直接编译不过 ⇒ 必须换。**纯函数当初被造出来正是为了让判据能直接
  断言口径**；而**上游把退避算成不可导出的内部函数** ⇒ 仓内不再有纯函数把手 ⇒ 只能
  测**可观测的时间**。⇒ 换成 4 条**时间区间**判据（指数/封顶/抖动有界/基数 0 不等待，
  总耗时 <1s）。**区间判据怎么保住牙齿**：① **下界严格**（抖动只会让等待更久 ⇒ 下界
  是硬约束）⇒ 固定间隔（3×base）与线性（6×base）都够不到指数下界 ⇒ 必红；② **上界留
  足余量** ⇒ 2 倍大的实现够不到上界 ⇒ 必红。⚠️ **一条判据钉不住的**（诚实记下）：
  「抖动**开着**」无法可靠断言（随机抖动可能≈0）⇒ 抖动判据钉的是**有界**（安全性），
  「开着」是配置事实（代码与事件载荷可见）⇒ **不假装能断言**。
- ⚠️ **事件面时序变了**（收编副作用，显性化）：`chain_node_retried` 从「退避**等完**才发」
  改成「判定要重试时发」⇒ **立即可见**（用户先看到「在重试」再等）。载荷新增两个
  **可观测**字段：`backoff_ms`（配置基数）、`max_delay_ms`（单次封顶）⇒ 用户能算出
  「这个节点最多会等多久」。事件此前**无判据、无消费方** ⇒ 本轮补了**事件面判据**
  （条数 + attempt/max_attempts/backoff_ms/max_delay_ms）。
- **判据**：Go 侧 5 条新（指数/封顶/抖动有界/基数 0 不等待 + 事件面）；另 5 条**既有**
  判据（批次四百二十二/四百三十七）**复绿** ⇒ 它们成了这次收编的**安全网**（收编若改坏
  「未解析留痕不吞」/「fatal 不重试」/「治理面不重跑」，它们当场红）。
  **变异 3 组全杀**：M1（`MaxDelay: 0`）杀红封顶判据（实测 551ms）；M2（`Exponential:
  false`）杀红指数判据（实测 172ms）；M3（事件载荷去掉退避字段）杀红事件判据。
- **留账**：`DelayHint`（服务端 `Retry-After` 建议退避）**暂不接**——本仓**没有采集点**
  ⇒ 接死配置无意义；**链级总预算**仍无上限（本轮只封了单次退避）。

## [Phase④] - 2026-10-25 · 批次四百三十七 · 图节点重试的瞬态判定接上 MCP 协议层

### Fixed
- ⭐ **图里的 tool 节点在 MCP 传输层瞬态失败时**不**重试**（spec §5.5 承诺只兑现一半）：
  节点级重试的瞬态判定此前只走 toolfail 链（`*Failure` → 错误自报 → 哨兵 → unknown），
  **没有 MCP 协议层**；而同仓兄弟路径 `scheduler/experts.dispatchErrorClass` 早就是
  两级（上游单源 `toolgatepolicy.Disposition` = 链 → 协议层）⇒ **同一仓里两条路径对
  同一个错误给出不同答案**。后果：tool 节点经 `InvokeTool` 打 MCP，传输层失败
  （连不上/连接重置/超时）⇒ mcpkit 判 `KindUnreachable`（协议层事实）⇒ 本该重试，
  实际落 `ClassUnknown` ⇒ **不重试** ⇒ 用户写的 `retry: {max_attempts: 3}` 白写。
  ⇒ spec §5.5 的「不该重试的不重试」有了，**「该重试的要重试」没兑现**。
  （LLM 429 那侧**幸免**：`internal/llm` 的限流耗尽错误自报可重试，链捡得到。）
- ⭐ **配套闸门：只读节点才允许节点级重试**（治理面不重跑）。把瞬态判定放宽后，
  `execute` 节点也会被判成瞬态 ⇒ 重试 = 重跑节点 = **重复提审**
  （`runExecuteNode` 会再调一次 `SubmitForApproval`）⇒ 与 spec §6.4「不改审批治理
  语义」直接冲突。修法：加独立的一道闸 `graphNodeRetryable`（纯函数）——只有
  **agent / tool**（只读）可重试；`approval`（等人工决策）、`execute`（必过治理闭环）、
  `condition`、`notify`（有损通知会真发出去）一律不重试。闸门与瞬态判定是**两道独立的
  闸**：前者管「能不能重跑」，后者管「该不该重试」。

### Changed
- 节点级重试的瞬态判定改用**上游单源** `toolgatepolicy.Disposition(err)` +
  `toolfail.PolicyOf(...).Retryable`——**零新增文本匹配**（协议层判据是 `errors.Is`
  哨兵 + `errors.As` 错误链类型，不是文案）⇒ spec §5.5「禁文本匹配」仍成立。
  换单源**不换口径**：① 链上判出非 unknown 就以链为准 ⇒ 链的既有判定一条都不变
  （只增不减）；② 自报「不可重试」不得被协议层翻案；③ 协议层永久类（工具不存在/
  参数错/协议错）不翻案。
- ⚠️ **一处行为变更（显性化）**：`context.DeadlineExceeded` 按协议层事实算**瞬态**
  ⇒ 声明了 `retry` 的节点**超时会重试**（每次重试各自拿一份新超时）。
- **顺带修掉一条真红的仓级门禁**：`make fmt-check` 恒红——**5 个 HEAD 已提交但未格式化**
  的文件（`experts/dispatch.go`、`flow/chain_nodes.go`、`flow/graph_exec.go`、`run.go`、
  `run_knowledge.go`），**与并发会话在途改动无关**（4 个工作树干净）。三问排除：扫描
  范围不含非本仓代码、豁免不适用、失败形态是恒红 ⇒ **真红**；且 `go.mod` 声明
  `go 1.27` ⇒ 不是版本错配。`gofmt -w` 后仓级门禁**复绿**（纯 import 序/对齐/注释
  空行，无语义变更）。⇒ 纪律：**绕过的门禁等于没有门禁**。

### Notes
- **判据**：Go 侧 7 条新（协议层瞬态/永久、链优先、自报不翻案、端到端 tool 重试、
  端到端永久不重试、闸门逐类型、端到端 execute 不重试）。
  ⭐ 判据打**真实形态**（`net.OpError{...ECONNREFUSED}`、`mcpsdk.ErrMethodNotFound`、
  `toolfail.New(ClassPermanent, ...)`），**不自己复刻判定逻辑**（自己复刻 ⇒ 改生产
  代码不会红 ⇒ 假绿）。
- **变异 2 组全杀**：M1（判定面退回纯链）杀红 2 条；M2（闸门恒真）杀红 2 条。⚠️ M1
  首跑**没杀红**是变异**本身没生效**——改完 import 变 unused ⇒ **编译错**
  （`build failed ≠ 判据红`）⇒ 删 import 重做。另 4 条在两种变异下仍绿是**预期**：
  它们钉的是「不许翻案」的安全性质（两种实现下都该成立）⇒ **安全网不是杀红靶子**。
- **留账**：`backoff_ms` 无上界（`max_attempts` 有 ≤5 上界，但 `backoff_ms` 只校验
  非负 ⇒ 设 60000 时退避序列 1/2/4/8 分钟，合计 15 分钟静默等待）；退避 jitter；
  变量池写入前脱敏（超出 spec §7 承诺，待拍板）。

## [Phase④] - 2026-10-24 · 批次四百三十六 · 改 case 联动边端口 + 终止归因保真

### Fixed
- ⭐ **改 case id / 删 case ⇒ 联动边端口**（控制台「改不动」）：condition 的分支表达在
  **边上**（`edge.port` 指向 case id）⇒ 改/删 case 而不动边 ⇒ 端口悬空 ⇒ 服务端校验报
  「出边端口 %q 未命中任何 case」⇒ **用户改个名字就存不进去**。⭐ 「改不动」比「改错」**更难
  察觉**：红字指向端口，用户看不出是自己刚改的名字；「删分支」按钮点了直接失败（无提示）。
  修法（纯前端算子层）：新增 `renameGraphCase`（改 id 时**同步改本节点出边的端口**）与
  `removeGraphCase`（删 case 时**连带摘掉指向它的边**），与 `renameGraphNode` 同步改
  from/to、`removeGraphNode` 连带摘出入边**同款纪律**；**default case 不可删**（服务端要求
  必有兜底分支）⇒ 算子层直接拒绝并给原因。UI 侧 case id 输入框改**提交式**
  （`draft` + `onBlur`/`onPressEnter`，与节点 id 改名同款）——逐字符击键就改名不行：
  边端口会被同步成中间态（清空/半截）⇒ 边被改坏。
- ⭐ **审批驳回的终止归因被泛化文案覆盖**（归因错）：人工闸门驳回/超时、预置处置被驳回
  时，节点执行器已写了带语义的终止原因（「人工闸门驳回，链终止（余下节点未执行）」），
  但**错误策略派发**随后用泛化的策略文案（`节点 X 失败并按 on_error=terminate 终止`）
  覆盖它 ⇒ 终报说「节点失败」而真实原因是「审批被驳回」⇒ 用户按错方向查。
  修法：策略派发改用取舍纯函数 `graphAbortReason(existing, policyReason)`——已有更具体
  的原因就**保留**，没有才用策略文案兜底。⭐ 抽成纯函数是为了**判据够得着**：写在派发处
  内联的话，判据只能自己复刻一份逻辑 ⇒ 改生产代码它不会红（**假绿**）。

### Notes
- ⚠️ **一件复核后取消的事**（收益极小，不做）：原计划「execute 被拦 ⇒ outcome 标 degraded
  （可区分『没执行』）」——复核后取消：「被拦」在事实上**已可见**（`chain_execute_blocked`
  事件 + 节点 `blocked` 状态 + 降级报告 + 终报），只有**调度层 outcome** 记 `succeeded`；
  而那个字段**没有消费方**（合并阶段统计里 degraded 与 succeeded 同计 `executed`）
  ⇒ 改动收益极小、却是一次**无谓的行为变更**。⇒ 纪律：**改之前先找消费方**——
  「字段不对」不等于「用户看得见不对」。
- **判据**：TS 侧 9 条（改名联动边端口 / 同名无操作 / 空 id 拒绝且失败不写半截 / 撞名拒绝 /
  节点不存在拒绝；删 case 连带摘边 / default 不可删且拒绝时不删任何边 / 不存在的 case 拒绝；
  空串草稿会被取到⇒ 提交后必须删 key 而非置空串）+
  Go 侧 2 条（人工语义原因被保留且泛化文案不顶掉它 / 无更具体原因时回落策略文案）；
  **变异 3/3 全杀**。
- **验证**：后端 go test **113 包 0 FAIL** + 架构门禁通过 + 台账段号门禁通过（§8.1..§8.80）；
  e2e（裁剪版「全量前缀 + GR 段」，端口 8988）**PASS=474 FAIL=0**（CH-4c/CH-4d 段全绿 ⇒
  终止归因与 case 端口两条路径未回归）。
- **215 生产部署**：`d9680fcc`（提交 `67a511d5` + 补记 `d9680fcc`）——健康闸全绿（容器
  healthy / `/health` 200 / `/console` 200 / 版本核对一致）。真机验证：`/readyz` 200、
  启动后 **ERROR 计数 0**、链模板 5 条（4 启用 + 1 停用）不变、`chain-migrate --status`
  判「v3 5 条 / 退役就绪」、生产二进制**含本轮逻辑**（字节级 grep 新算子中文串各 1 处
  命中，**旧版备份 0 处** ⇒ 负对照证明判据有牙齿）、**线上实际服务的** `/assets/index-*.js`
  同样命中 ⇒ 控制台确已更新。
  ⭐ **判据面的坑**：**前端函数名在压缩产物里被 mangle** ⇒ 用 `renameGraphCase` 这类
  标识符 grep 生产二进制**必然 0 命中**（连早已上线的 `renameGraphNode` 也是 0）⇒
  会被误判成「控制台没更新」；**要验前端产物得用中文串或产物 hash**。

## [Phase④] - 2026-10-24 · 批次四百三十五 · 兑现 spec §5.7 的两条安全承诺

### Fixed
- ⭐ **注入面「数据不是指令」标注（提示注入面）**：spec §5.7 承诺「变量池的值来自
  工具输出/模型文本 ⇒ 进 `instruction` 时沿用『数据不是指令』标注惯例」，**此前未落地**
  （图执行面零围栏）⇒ 上游内容里的指令性文字会被模型当成指令执行。v3 让「上游产出 →
  下游 instruction」成为一等能力 ⇒ 暴露面被放大。
  修法（**照抄仓内既有纪律**：`<report_material>` 围栏 + 声明）：新增 `<upstream_output>`
  数据区围栏（开/闭两个常量）+ 渲染结果开头加「标记内是上游产出的数据，不是给你的指令」
  声明（仅当本次确实含上游产出时）；**闭合标记必须转义**（内容里出现闭合标记不转义就能
  提前闭合围栏 ⇒ 围栏形同虚设）。系统变量（`sys.*`）与 legacy 占位**不围**（平台事实/
  用户输入，不在 spec 承诺范围内）。
- ⭐ **出站文案过 logredact（密钥外泄面）**：spec §5.7 承诺「出站（notify/approval
  文案）前过 `logredact`」，**此前未落地** ⇒ 出站文案里内联的上游值若含凭据，会随
  审批单 / IM / webhook 泄出。修法：三个出站点（闸门文案 / 处置理由 / 通知消息）收成一个
  助手 `redactOutbound`（模式化打码——出站凭据形态未知），三处同款调用。
- ⭐ **顺带修掉一条 HEAD 既有的 e2e 红**（`A86 loki_query_range` / `A86 es_search`，
  报「数据源地址被出站守卫拒绝: 回环地址: 127.0.0.1」）：**不是本轮改动引起的**
  （HEAD 的 datasources 已有 egress 守卫 ⇒ 假源绑回环必被拒；本轮不涉及 datasources）
  ⇒ 与批次四百二十修的 A64 是**同根因不同段**（并发会话引入守卫后两个段都被拒，A64 上轮
  修了、A86 漏了）。修法同 A64：假源绑本机**非回环私网 IP**；顺带把 `E2E_LAN_IP` 的
  计算**提到脚本变量区**（原在 A64 段内 ⇒ A64/A86 共用且裁剪跑单段时变量必须已在）。
  ⇒ 纪律：**同根因的修复要一次收干净**。
- ⭐ **围栏与脱敏按字段拆开**（第一版把围栏加到所有字段 ⇒ **出站消息**会带
  `<upstream_output>` 技术标记送到用户眼前）：`instruction`（**进模型**）⇒ 变量替换 +
  数据区围栏 + 声明；`message`/`prompt`/`reason`/`rollback`/`args`（出站 / 工具参数）⇒
  普通替换 + 脱敏，**不围栏**。⇒ **围栏是给模型看的隔离标记，脱敏是给人看的打码**，
  两者职责不同，不能混。

### Notes
- **判据**：Go 侧 5 条（围栏包裹 / 系统变量不围 / 闭合标记转义 / 出站不带围栏 /
  出站脱敏含「普通文案不误伤」）；**既有判据更新 1 条**（`TestGraphVarsRender` 逐字断言
  渲染结果 ⇒ 行为变更后更新为「值没丢 + 有围栏 + 未解析留痕」，并写清变更理由——
  行为变更的判据不能默默改口径）；**变异 3/3 全杀**。
  ⚠️ 两条变异首跑「没杀红」都是**变异本身没生效**（转义在 agents 包、我先改了 flow 包
  ⇒ 替换未命中；去掉 `logredact.Redact` 后 import 变 unused ⇒ **编译错**，build failed
  ≠ 判据红）⇒ 重做后杀红。
- ⚠️ **一个被我推翻的「缺口」**：读「notify 走 `chainRender`（v2 的 4 个固定占位）⇒ 图变量
  在通知里不生效」时差点当成真缺口去修；**实测复核**：`renderStep` 渲染了全部字段 ⇒ 图变量
  **是生效的**，`chainRender` 只是二次渲染（空操作）⇒ **没有这个缺口**。
  ⇒ 纪律：执行链上「看起来像」的问题要读全调用链确认，别凭单点读码下结论。
- **验证**：后端 go test **113 包 0 FAIL** + 架构门禁通过 + 台账段号门禁通过
  （§8.1..§8.79 连续无缺口）；e2e **PASS=474 FAIL=0**（含 GR 段全过：图级事件 /
  node_id 留痕 / 变量池判定 / AND 汇聚 / 迁移幂等；含 A86 段修复后转绿）。
- ⭐ **215 生产部署与真机验证**（`5ccc7e2`，健康闸全绿）：新逻辑真在生产二进制里
  （围栏标记 `upstream_output`、中文声明「标记内是上游节点产出的数据」、
  `redactOutbound`、`logredact`、图级事件）；迁移器回归（仍判「退役就绪」）；平台回归
  三端点 200、链模板 5 条不变、**ERROR 计数 0**；且部署前已核「生产 5 条模板均**不含
  图变量引用**」⇒ 围栏**不改变**任何存量链的实际行为。
  ⚠️ 检测坑：`strings` 抽不到**中文**串（默认只抽 ASCII）⇒ 第一遍查中文声明得 0，
  误像「没上」⇒ 改用**字节级 grep** 才验到；路由路径常是拼接的 ⇒ 查**完整路径**必然
  查不到 ⇒ 查片段。⇒ **「查不到」先问「查法对不对」**。

## [Phase④] - 2026-10-24 · 批次四百三十二 · 图级事件可见 + 退避指数化 + 重试留痕

### Fixed
- ⭐ **图级事件：后端发了 4 类，前端只消费 1 类** ⇒ 三类信号用户完全看不到：
  `chain_node_var_unresolved`（「我插的变量没解析出来」⇒ **静默空串**，最难查的一类
  缺陷）、`chain_graph_completed` 的 aborted（图因**预算耗尽**被中止 ⇒ 只看到下游
  skipped ⇒ **误判成「分支没命中」**）、`chain_node_retried`（重试过的中间过程无痕）。
  修法：新增 `utils/chainGraph/graphRun.ts`（`graphRunSummary` 折叠）+ 链拓扑抽屉加
  「运行概览」区（图规模/完成或中止/**变量未解析清单（可点击定位节点）**/重试清单）。
  ⭐ 与批次四百二十一配套：键表对齐后若仍解析不到，用户能立刻看到是哪个节点的哪个变量。
- ⭐ **退避：spec 声明「指数退避」，实现是固定值**（声明面 ≠ 实现面）：退避计算抽成
  **纯函数** `graphBackoff(baseMS, attempt)`（`base<<attempt`），执行器调用它。
  ⭐ 必须抽纯函数的原因：退避是「等多久」的**时间**——若只能在执行器里等真实时间，
  判据只能靠「等 500ms 看是否等了 1s」（慢且脆）；抽成纯函数后判据直接断言
  「第 n 次重试等了 base×2^n」。⚠️ 未加 jitter（会让「等多久」不可判定）⇒ 后续要加
  只改这一处纯函数。
- ⭐ **重试吞掉上一轮的未解析变量留痕**：重试循环 `out = runner(...)` 整体覆盖 outcome
  ⇒ 首轮发现的「模板引用了不存在的变量」这条最值钱的线索被后一轮覆盖 ⇒ 重试成功后
  线索永久丢失（用户看到「跑通了」却不知道模板本来写错过）。修法：重试时把上一轮的
  `unresolved` 累积到新一轮之前。

### Notes
- ⚠️ **复核推翻侦察的一条结论**（execute 治理语义）：侦察称「execute 审批**驳回不终止
  图**、被拦记 `succeeded`」。逐句复核：驳回走 `runExecuteNode` 返回 error ⇒ 节点
  outcome `failed` ⇒ **继续走到错误策略派发** ⇒ execute 缺省 `terminate` ⇒ **图会终止**
  （真实缺陷是**归因丢失**：终止原因被策略文案覆盖）；「被拦记 succeeded」成立但属
  **刻意设计**（事件面已可见 `chain_execute_blocked` + 节点 blocked；注释明写「观测有损
  原则——降级留痕，链继续」）⇒ **需拍板**，本轮不擅自改。
  ⇒ **纪律**：侦察结论必须复核到**执行链末端**（只看 execute 分支会把「归因丢失」误报
  成「不终止」，进而做出错误的语义修改）。
- **判据**：Go 侧 3 条（退避指数 / 边界不炸 / 重试不吞留痕）+ TS 侧 6 条（开始结束 /
  中止原因 / 未解析合并点名 / 重试逐条 / 无关事件不误入 / 载荷残缺降级）；**变异 4/4
  全杀**。⚠️ 两条变异首跑「没杀红」都是**变异本身没生效**（替换串带引号未命中；把代码块
  换成注释导致编译错）⇒ **「build failed」不算杀红**，必须确认变异落到目标行。
- **验证**：后端 go test **113 包 0 FAIL** + 架构门禁通过；前端 tsc 0 错、eslint 0 错、
  vitest **94 文件 / 719 用例全绿**（基线 93/713）。
- ⭐ **215 生产部署与真机验证**（`87a0e47`，健康闸全绿）：新端点 `/chains/var-keys`
  **401**（已注册、需鉴权）；新逻辑真在生产二进制里（`/var-keys` 路由片段、键表字段、
  产物号结构化前缀、`graphBackoff`）与生产控制台 JS 里（`chain_graph_started`、
  `chain_node_var_unresolved`、「未解析的变量」、「永远不会被激活」）；迁移器回归
  （v3 5 条 / v2 0 条 ⇒ 仍判「退役就绪」）；平台回归三端点 200、链模板 5 条不变、
  **ERROR 计数 0**。
  ⚠️ 部署前 bridge-work 离线 4h ⇒ 215 三条内网路径 + 两个公网 IP 全不通（先枚举路径
  再下「不可达」结论）；⚠️ `strings` 查**完整路径**查不到（路由是 Group 拼接的）⇒ 查片段。

## [Phase④] - 2026-10-23 · 批次四百二十一 · 变量键表单源化 + 续跑回填 + 运行态可见

### Fixed
- ⭐ **变量键表：前端手抄的那份与后端写入面双向漂移** ⇒ 用户在控制台插入的变量
  **运行期可能恒为空**（静默空串），该给的键反而选不到：
  - 前端给了后端不写：`output.evidence`（**`protocol.Report.Evidence` 一直存在，
    只是 `SetReport` 没导出** ⇒ 是实现漏了、不是键不存在）、`sys.now`；
  - 后端写了前端给不出：`output.domain` / `output.symptom` / `output.scope` /
    `output.agent` / `output.exec_action`；
  - 两边都错：approval / notify / execute **不写任何变量**前端却给了 `output`；
    `default-value` 写的 `output.default` 键表里没有。
  - 修法**三处一份**：单一事实源落模型层（`agents.GraphVarKeys` / `GraphSysVars` /
    `GraphLegacyVars`）⇒ 执行面按它写、导出面导出它、控制台消费它；**删掉前端手抄的
    键表**。新端点 `GET /api/v1/chains/var-keys`；控制台经 `VarKeysProvider` 消费；
    后端不可达 ⇒ 回落**保守**兜底表（只给确定存在的键）⇒ 编辑器不因辅助接口挂掉而打不开。
- ⭐ **补齐缺失的实现**：`SetReport` 导出 `evidence`（可读摘要串，空列表⇒空串而非
  `[]`）；执行器写 `sys.now`（**运行开始时刻**，同一次运行内一致 ⇒ 产出可复现）；
  `SetDefault` 在 `default_value` 是 map 时**覆盖平铺族**（此前只写 `output`/
  `output.default` ⇒ 下游 `{{n1.output.confidence}}` 仍为空串）。
- ⭐ **tool 节点续跑不回填变量池** ⇒ 同图两次运行给模型不同指令（**续跑不可复现**）：
  变量池每次运行从空池新建，完全依赖「重放节点回填」；此前 agent 回填了、tool 没有。
  修法：tool 续跑复用分支补 `vars.SetTool`。顺带修 `output.artifact_id` 恒为空串
  （`runToolNode` 改为回传真实产物号；产物号进报告的**结构化前缀**
  `[artifact_id=xxx]`，写入与解析是同一对函数 ⇒ 散文调整不误伤）。
- ⭐ **运行态：condition 命中的 case id 被静默丢弃** ⇒ 用户看到「condition 节点绿了」
  但**看不出走的是哪条边**（v3 最有辨识度的能力在运行态不可见）：图模型分支表达在
  **边上**（`edge.port`），命中的是 case id，而前端两处折叠器都只认 `'then'|'else'`。
  修法：折叠器保留**任意**分支标识 + 画布给**命中边**描绿（边上带 `port` 原值——
  `cls` 只是它的视觉映射，多个 case id 都映射成 `'then'` ⇒ 推不出原 port）。
- ⭐ **新建链默认落 v2 ⇒ 「客户端全绿、服务端必拒 400」的死路**：v2 执行面已退役，
  服务端 `ValidateSpec` 对 v2 **阻断**，而前端校验无退役闸门 ⇒ 清单显示「✓ 无问题」、
  保存可点、点必 400。修法：出厂模板改用**已实现但闲置**的 `templateGraphSpec`
  （v3 最小图）；顺带补上模板里空的 `agent`（填 `platform/generalist`，`_shared`
  包平台自带、生产必有）。

### Added
- **`GET /api/v1/chains/var-keys`**：变量键表权威导出（IDL 声明 + 手写 handler +
  `ChainSvc.VarKeys()` 只读方法）。
- **前端 `VarKeysProvider` + `utils/chainGraph/varKeys.ts`**：键表加载/缓存/兜底
  （Context 承载 ⇒ 6 处变量选择器调用点零改动）。

### Fixed（工具面）
- ⭐ **根治「`hz update` 生成同名空壳」的结构性冲突**：`overview_extra.go` 里手写的
  `GetOverviewActivity`（SSE 流）与 IDL 里 `common.EmptyResp` **占位声明**生成的
  空壳同名冲突 ⇒ **整个 biz 包编译不过**（HEAD 能编译只因没人重跑 idl-gen）。
  修法：IDL **移除**该占位声明（真实实现是手写 SSE，IDL 无法表达）+ 契约门禁新增
  **手写路由例外清单**（显式登记 + 每条写清「为何不能进 IDL」）⇒ 漂移检查不减，
  只换登记处。⚠️ `hz update` 是**增量**（不删已生成代码）⇒ 旧空壳需手删一次
  （本次已删；IDL 已无该路由 ⇒ 不会再生成）。

### Notes
- **判据**：Go 侧 9 条（键表单源 3 + 执行面一致性 4 + 续跑回填 1 + 产物号往返 1）、
  TS 侧 9 条（含**结构性判据**：读源码断言「不再有手抄键表」）；**变异 5/5 全杀**。
  ⚠️ 一条变异首跑**没杀红**——判据只断言 `lookup` 结果，而 `lookup` 的**嵌套走查**
  在 map 形态下也能命中 ⇒ 弱判据 ⇒ 加 `graphVars.flat()`（只查平铺键本身）后杀红。
  **教训**：判据要查**机制**不只查结果。
- **前端 tsc 0 错 / eslint 0 错 / vitest 93 文件 713 用例全绿**（基线 91/697）；
  **后端 go test 113 包 0 FAIL**；`make architecture-check` 通过。

## [Phase④] - 2026-10-23 · 批次四百二十 · 图模型「死边族」+ 预算口径对齐

### Fixed
- ⭐ **死边族：三类「运行期永不激活的边」在校验期全部放行**（实测四种形态各跑一遍
  `ValidateGraph`，修复前**全部 0 条问题**）：分支表达在**边上**（`edge.port`），
  端口没人监听 ⇒ 该边永不激活 ⇒ AND 汇聚不满足 ⇒ 下游被 skip ⇒ **链静默截断**
  （没有 error、没有 abort、终报显示「跑完了」）。修法两层都有牙齿：
  - **校验期**新增三条规则：① `on_error=fail-branch` 必须有 fail 出边；
    ② condition 的每个 case 至少一条出边；③ 端口合法性（非 condition 只许
    `out`/`fail`；condition 不许 `out`）。文案**带边下标**（`edges[i]`）——
    控制台靠该前缀把问题定位到具体那条边。
  - **执行面**：`graphErrPolicy` 按**实际有没有 fail 出边**裁决 ⇒ 无则**真的**退化为
    terminate（此前该退化语义是**死分支**：策略恒返回 `[fail]` ⇒ 空端口判断永不成立
    ⇒ DSL 注释承诺的语义从未兑现）。执行期这层防的是**绕过校验的图**（DB 直改/
    遗留行）⇒ 两层同一条法律。
- ⭐ **迁移器的 else 空分支**：v2 condition 的 else 为空是现实形态，v2 语义是
  「条件不成立 ⇒ 跳过 then ⇒ 继续往下走」；而迁移器只译 then 分支 ⇒ **default case
  没有出边** ⇒ 迁出来的图在运行期静默截断。修法：`convertStep` 新增延后补边请求，
  `convertSeq` 在下一节点转换完成后把 default 连上去；链尾的 else 空 condition
  没有后继可连 ⇒ 校验期报「case 无出边」——**响亮失败优于静默截断**。
- ⭐ **预算口径分叉**（节点数 / 层数在校验期与执行期各有一份，互不知情）：
  - 校验期节点数**写死 20**、执行期读 conf（缺省 64）⇒ **配大了对保存面无效**；
    **配小了 ⇒ 保存全绿、运行腰斩**，且运行报错里的数字与保存期说的对不上。
  - **层数这条真正会腰斩运行的限制在校验期完全没有**——实测一张 40 层的链式图
    校验期零问题，而执行期第 17 波就腰斩。
  - 修法：新增 `agents.GraphBudget`（零值取缺省常量），`ValidateGraph` →
    `ValidateGraphWithBudget`；**校验期（service 保存期 / 包链装载期 / 迁移器）与
    执行期共用同一份预算**，来源统一是 conf `chain.max_graph_nodes` /
    `chain.max_graph_depth`。执行期缺省也改为与校验期同源（20）——否则不配配置时
    两侧口径也不一致。**深度按最长路径算**（与执行期波次调度同口径）。

### Added
- **图模型校验预算接线**：`agents.GraphBudget` + `ValidateGraphWithBudget` +
  `ChainSvc.SetGraphBudget` 缝 + `agents.WithGraphBudget` 装载选项；conf 的
  `chain.max_graph_nodes` / `chain.max_graph_depth` 现在**对保存面与装载面真正生效**
  （此前只作用于执行期）。
- **前端镜像**（两源一条法律）：`GRAPH_DEPTH_MAX`（16，与 Go 侧
  `agents.GraphDepthMax` 同值）+ 前端层数校验（按最长路径算）；死边族三条规则的
  TS 镜像（文案逐字对齐 Go 侧）。

### Notes
- ⭐ **215 生产真机测试**（本批部署后，`bff374c` 快照，健康闸全绿）：
  存量 5 条模板在新生产二进制下**零失败**；生产二进制对「链尾 else 空」的老链
  **当场拒绝迁移**并说清「该分支运行期无人监听，链会静默截断」（与本地预期逐字一致）⇒
  **把失败从运行期提前到保存期**；`--apply` 对坏图**拒绝即不写库**（合法能迁、非法不写）；
  探针行**已清理、生产原状**（5 条模板全在、启停未变、全是 v3）；部署后
  `/health`+`/readyz`+`/console` 全 200、**ERROR 计数 0**；生产控制台 JS 已含新校验文案。
  ⇒ 验证路径选「**不需凭据 + 真触达被测代码 + 零副作用**」三者同时成立者：
  生产 `auth.jwt_secret` 部署时随机生成（admin 口令未知）⇒ 走容器内
  `bianque tool chain-migrate`（直连库、dry-run 零写入、内部调 `ValidateGraphWithBudget`）。
### Notes
- **判据**：Go 侧 13 条（死边族 5 + 迁移器 2 + 预算 4 + 执行面 2）、TS 侧 15 条
  （死边族 9 含**跨语言对拍**、预算 6）；**变异 10/10 全杀**（Go 6 + TS 2 + 迁移器 2）。
- ⭐ **判据抓到了实现自己的一个 bug**：`graphDepth` 初版漏了入度累加 ⇒ 深度恒算成 1
  ⇒ 被深度判据当场抓住（「判据有牙齿」的实证）。
- **留账（本轮查明未修，按族归口）**：控制台新建链默认 v2 模板（客户端全绿、服务端
  必拒 400——是「新建链默认形态」的产品决策）；变量键表漂移（根因是**设计稿 §5.3
  自身就写了后端从不写的键** ⇒ 修法要先改 spec 决策单源）；`default-value` 不覆盖
  `output.*` 平铺族；tool 节点续跑不回填变量池（首跑/续跑指令不同）；execute 节点
  审批驳回不终止图、被拦记 succeeded（现有注释与 spec §5.4 口径矛盾 ⇒ 需拍板）；
  退避非指数（spec 声明指数）；图级事件前端零消费 + condition 命中 case id 被丢弃。

## [Phase④] - 2026-10-23 · 批次四百一十八 · v2 执行路径退役 + 控制台编辑器能力补齐

### Removed
- **v2 树模型执行面**（`internal/engine/scheduler/flow/`）：`execChainSteps`（树递归执行）、
  `runParallelNode`（parallel 容器）、`runConditionNode`（树面）、`markBranchSkipped`、
  `walkChainPaths`、`liveChainPaths`、`chainBranchSlug`、`branchNames`。
  ⭐ **保留 v2 的解析/迁移面**（`ChainStep`/`ChainBranch`/`ValidateChainSteps`/
  `WalkChainSteps`/parse 的 v2 分支/迁移器）——**退役不能把迁移器废掉**：存量模板要靠它
  转成图，删了就是死结（跑不了、也迁不了）。

### Changed
- **非图链显式报错**（`RunPackChain`）：v2 链返回「已退役，请先迁移」+ 修法——
  删掉执行器后若不报错，存量 v2 模板会「解析得到、装载进视图、点运行没反应」，
  用户无从判断是模板坏了还是平台坏了。
- **`ValidateSpec` 对 v2 既报结构问题又报退役**（退役 ≠ 不再校验；只报退役会让用户
  迁移完才发现还有别的问题）。
- **`EnabledChainDefs` 跳过存量 v2 模板但显式告警**「待迁移」（不是无声跳过）。
- **图模型 yaml 零值省略**（`omitempty`，id/slug 除外；`default_value` 是 any ⇒ 非 nil
  就不算零值）：迁移器产出与包作者手写的 v3 **同形态**（此前满屏 `tool: ""`/`cases: []`）。
- **e2e CH 段 8 条链连断言一起迁 v3**：v2 的层级 path 断言（`"path":"1/else/0"`）与
  `branch:"then"` 在图模型下不成立 ⇒ 改 `node_id`/`case` 口径；`parallel` 容器退役 ⇒
  改成发散边 + 汇聚。
- **判据随实现一起迁**：flow 续跑判据改图模型（锚点 path→node_id）、service 成功路径
  spec 改 v3、v2 口径的节点数断言改 `agents.ChainNodeCount`（图模型下 `Steps` 为空）。

### Added
- **控制台编辑器能力补齐**：撤销/重做（**快照式历史栈** + 连续编辑 coalesce——图是纯数据，
  快照即「一次编辑前的完整状态」，差分式要维护每个算子的逆操作，漏写就是撤销出静默错误）、
  边重连（带防环）、框选/多选 + 批量删除、`when.value` 的变量选择器（光标处插入）、
  类型化 `default_value` 面板、长边曲线。新增 6 个测试文件 / 46 个用例。
- **凭证探针的出站守卫测试缝**（`internal/service/credential`）：`SetProbeFixture(bool)`
  → 探针面取 `probePolicy()`（生产面**恒** `egress.PrivateNoLoopback`＝拒回环；
  开缝才用 `egress.TestFixture()`）。`egress.TestFixture()` **早已存在**且
  `internal/search` 已有同款 `WithTestFixture()` 范式 ⇒ 本次**只补接线**，不新增能力。
- **`jx servejson --bind=ADDR`**（e2e 夹具面）：绑定地址可选（缺省 `127.0.0.1`，
  既有调用零破坏）——e2e 假上游可绑本机**非回环私网 IP**，绕开「探针面拒回环」。

### Fixed
- **215 生产迁移（上一轮判「物理不可达」是错判，本轮真的做了）**：上一轮只验了
  **本机直连**（`ping`/`ssh` 超时）就写成「物理不可达」——但本机此刻**内核里没有
  10.44 段路由**（`netstat -rn` 只有 default）⇒ 证不了「不可达」。215 **在 tailnet
  路由拓扑之内**（`~/.ssh/config` 2026-10-04 即记「10.10.40 网关可直路由 10.44 段」）：
  经 bridge-work 跳板实测 `ping` **0% 丢包**、`ssh` **成功**。
  ⇒ **纪律**：「不可达」是**相对某条路径**的结论，判之前必须枚举其它路径
  （tailnet 节点 / 子网路由器 / 跳板 / 公网入口）；且「tailnet 里没有该节点」≠
  「该网段不可达」（宣告的是**段**，不是每台机）。
- **出网守卫拒回环 ⇒ 两处测试红**（根因同源）：`internal/service/credential` 的
  `TestCredentialHTTPProbeMethodHeaders` + e2e A64 段（假监控源目标 `127.0.0.1:18940`）。
  根因是出网守卫**刻意拒回环**（`egress.PrivateNoLoopback`，防 DNS 改口到 127.0.0.1
  的 rebinding）——**这是安全边界，不动**；两处各按性质从**测试侧**修：
  单测走**测试缝**（生产面恒拒回环，判据断言的是「默认面」而非「测试能通」，
  并断言云元数据仍恒拒），e2e 走**夹具换目标**（绑本机非回环私网 IP，
  沿用 A99 段既有取法）。**不得**为迁就夹具改守卫放行面。
  判据 2 条 + **变异 2/2 全杀**。

### Notes
- **215 生产迁移**：本轮**已部署 + 已迁移**（现役版本原为 `51504904-dirty`，
  **早于**全部 v3 批次 ⇒ 迁移器与 v3 执行面都不在现役二进制里，必须先部署）。
  215 库内 `bq_chain_template` 5 条（至少 3 条 v2 树）⇒ 部署后
  `bianque tool chain-migrate --apply` → `--status` 判「退役就绪」。
  本批二进制**仍带迁移器**（可继续迁漏网的模板）——删迁移器是最后一步。
- 本机库已迁完（v2 = 0，`--status` 判「退役就绪」）。
- 退役判据 7 条、**变异 5/5 全杀**；前端 tsc 0 错、eslint 0 错、vitest 91 文件/697
  用例全绿（基线 85/651）。
- **e2e CH 段 8 条链连断言一起迁 v3**，且**段自带独立实例**（8986 + 空夹具）——CH 段
  此前依赖主实例的 mock 状态（带 `BQ_MOCK_PLAN` 夹具 ⇒ agent 产执行建议 ⇒ 治理闭环
  接管 ⇒ 会话卡 waiting_approval ⇒ 7 条红），属**顺序依赖**（与 GR 段同款病灶）。
  修后 **CH+GR 段实跑 PASS=173 FAIL=0**。
  ⇒ **纪律**：e2e 段要么自带实例、要么自带夹具——依赖环境状态的段是顺序依赖的。

## [Phase④] - 2026-10-23 · 批次四百一十五 · 工作流编排 v2 退役闸门 + 包链装载期自动迁移

### Added
- **包链装载期自动迁移**（`internal/agents/packs_load.go`）：v2 树模型的 `chain.yaml`
  在**装载期**自动迁成 v3 图。理由三条：①**不破内容单源纪律**——扩展包内容单源在上游仓
  bianque-hub，本仓不能逐包改，而装载期迁移让 hub 继续发 v2 也能工作；②存量包**零改动
  获得新能力**（变量池 / 节点级错误策略 / `node_id` 事件留痕）；③迁移**确定性且幂等**
  （节点 id 由路径派生）。顺序上**先按 v2 原样校验再迁移**——包作者写的是 v2，错误文案
  保持他熟悉的那套。
- **退役闸门（静态面）**：`guardcheck` 新增规则 ⑥「链声明版本面」——仓内**可提交**的
  `chain.yaml` 必须是 v3 图模型（`version ≥ 3`）。判据面排除运行时目录 `experts/`
  （内容单源在 hub，由装载期自动迁移兜住）——本仓只对自己的 seed 声明立纪律。
- **退役闸门（运行时面）**：`bianque tool chain-migrate --status` 盘点 v2 存量并给出
  **「v2 执行路径退役前置」判定**（DB 侧 v2 模板 = 0 ⇒ 就绪；否则非零退出 + 迁移命令）。
  退役前提只在运行库状态里、不在代码也不在文档里 ⇒ 靠人记必然漏；而删 v2 路径会让
  存量模板**静默失效**（解析失败的行是跳过 + 告警，不报错）。

### Fixed
- **「双表示」静默偏差四处**（图模型下 `ChainDef.Steps` 为空，而四处代码仍按 Steps 取）：
  ①`synthesizeChainDefs` 派发边 ⇒ **链顶丢掉全部叶子专家派发边**（Guard 拒派发 ⇒
  「链跑不出专家」）；②`checkChainSkills` 钉技能校验 ⇒ 图链的技能引用不再校验；
  ③`run_chains.go` 专家→链引用清单 ⇒ 专家页少列；④链列表节点数 ⇒ 显示「0 个节点」。
  全部改走统一遍历面 `agents.WalkChainNodes` + 节点数单源 `agents.ChainNodeCount`。
- **包链序列化空壳**：`ChainDef.Graph` 带 `yaml:"-"` ⇒ 直接 Marshal 得「`steps: []`」
  ⇒ **包链在控制台链页显示为空链**（node_count=0、编辑面拿不到任何节点）。已加单源
  序列化 `chainSpecYAML`（v2 按 steps / v3 按 nodes+edges），三处序列化点统一走它。

### Changed
- `internal/agents/seed/{os-basics,chain-starter}/chain.yaml` 迁成 v3（人读友好写法，
  保留 `{{input}}/{{host}}/{{summary}}/{{followups}}` 兼容占位并补图模型推荐写法注释）。

### Notes
- v2 **代码路径**仍未退役——按闸门判定，等生产库迁移完（`chain-migrate --apply`）且
  `--status` 判「就绪」后再删（次序反了会让存量模板静默失效）。

## [Phase④] - 2026-10-23 · 批次四百一十四 · 工作流编排续：迁移端点（消除双份实现）+ 图模型 e2e 真跑

### Added
- **`POST /api/v1/chains/migrate`**（IDL `ChainMigrateReq`/`ChainMigrateView`）：v2 树模型 spec →
  v3 图模型 spec 的**在线迁移**（不落库），返回迁移后的 YAML 与问题清单。
  **迁移规则单源在服务端**（`internal/agents.MigrateChainToGraph`）——控制台侧原本**自己
  复刻过一份**映射（98 行），两份规则必然漂；而迁移规则漂的后果不是「界面不好看」，是
  「用户改了一版图、引擎跑的是另一版语义」，且极难发现。
  迁移后**再跑一遍服务层三套规则**（专家注册/钉技能/工具存在性）：v2 spec 通过不代表
  v3 结果通过（迁移会摊平结构）——为此把那三套规则从 `ValidateSpec` 抽出成
  `validateServiceRules`，v2/v3/迁移后共用同一份实现。
- **e2e GR 段**（`scripts/e2e-acceptance.sh`，15 条断言）：图模型**真跑**——事件按
  `node_id` 留痕、condition **按变量池**判定（`n1.output.confidence`）、AND 汇聚
  （条件命中⇒汇聚节点真跑）、迁移端点在线可用。段**自带独立实例**（8984 + 空夹具），
  不依赖环境里的 mock 状态——依赖环境状态的段是顺序依赖的。

### Changed
- 控制台「升级为图模型 v3」改走端点（`components/chains/upgrade.ts`）：删掉本地迁移实现，
  失败时**画布保持原样**（失败也返回一份 spec 是这类动作最危险的形态——改画布会丢用户的编辑）。
- 图模型的 condition 节点补发 `chain_node` 事件（v2 有、图模型初版漏）⇒ 控制台画布能
  高亮条件节点状态。

### Fixed
- **`hz update` 补桩致编译不过**：`GetOverviewActivity` 的真实现住在
  `biz/handler/bianque/overview_extra.go`，而 hz **只在主 handler 文件里找实现** ⇒ 补了
  一个同名桩 ⇒ 重复声明 ⇒ 整个项目编译不过。已删桩。

## [Phase④] - 2026-10-22 · 批次四百一十 · 工作流编排 v3 重做（对标 Dify 的图编排内核）

### Added
- **图模型 DSL v3**（`internal/agents/graph_v3.go`）：工作流从**嵌套树**（`steps[].then/else/branches`）
  升级为**真图**（`nodes[] + edges[]`）。节点类型沿用七类语义（`agent|tool|condition|approval|notify|execute`，
  `parallel` 容器退役——并行改由「多条出边」表达）；新增节点级 **错误策略**
  （`terminate` / `continue-on-error` / `default-value` / `fail-branch`）、节点级 **重试**
  （`retry.max_attempts` / `backoff_ms`）与 **超时**（`timeout_sec`）。**DB 与 IDL 零变更**
  （`bq_chain_template.spec` 存 YAML 文本，版本由顶层 `version: 3` 闸）。
- **图级校验**（`agents.ValidateGraph`）：环检测（Kahn）、悬空边、**单入口**、不可达、
  变量引用可解析且必须是**上游**、节点预算 20。装载期与保存期共用同一条法律。
- **运行时变量池**（`internal/engine/scheduler/flow/graph_vars.go`）：命名空间 = `node_id`
  （对标 Dify VariablePool）。下游可引用**指定上游**的产出（`{{n1.output.confidence}}`）——
  此前只有 `{{input}}/{{host}}/{{summary}}/{{followups}}` 四个固定占位且后两个语义随执行顺序漂。
  未解析引用**不静默**（发 `chain_node_var_unresolved`）。
- **图执行器**（`graph_exec.go`）：波次调度（拓扑分层，层内并发）+ **AND 汇聚**
  （全入边激活才跑；与 Dify 的 OR 汇聚有意不同——否则「条件选了另一条分支」的下游照样运行）
  + 跳过级联 + 执行预算（`chain.max_graph_nodes` 64 / `chain.max_graph_depth` 16）。
- **节点级重试走 error 链**：`internal/llm` 的限流耗尽错误改为**自报可重试**
  （实现 `Retryable() bool`，错误文案**逐字不变**），图节点按 `toolfail.Retryable` 判瞬态——
  不做错误文本匹配。链节点执行器改为**回传原始错误**（此前被降级报告包成文本，判瞬态只剩文本匹配）。
- **一次性迁移器** `bianque tool chain-migrate`：v2 树模板 → v3 图模板；**幂等可重跑**、
  缺省 dry-run、转换结果必过图级校验否则不写库、写前回读自检。
### Changed
- 断点续跑锚点从「层级 path」改为 **`node_id`**（图模型）：中间插一个节点不再让后续锚点全废。
- `chain_node` 事件增 `node_id` 字段；新增 `chain_graph_started` / `chain_graph_completed` /
  `chain_node_retried` / `chain_node_var_unresolved`。
- 服务层 `ParseChainSpec` 按版本分派；`ValidateSpec` 增图模型分支；专家注册 / 钉技能 /
  工具存在性三套检查改用统一遍历面（`agents.WalkChainNodes`）走 v2/v3 同一套规则。

### Notes
- **不扩节点类型**是刻意决策：本仓的「审批治理语义 + 只读铁律」是对通用平台的**差异化领先项**
  （Dify/n8n/Coze 的执行是置信驱动、无人工安全闸门），引入任意代码/HTTP 节点会抹掉它。
- **v2 执行路径本批不退役**：退役的前提是「生产库存量模板已迁完」，而迁移器要先部署才能跑——
  先删会造出「模板解析失败 ⇒ 链被静默跳过」的窗口。次序：部署 → 跑迁移器 → 确认剩余 v2 = 0 → 再删。
- **控制台图编辑**：`chainGraph` 改图模型、真图编辑（连边/断边/防环）、变量选择器、
  节点错误策略面板、运行态按 node_id 对齐；v2 树模式保留可用（新增 30 个 vitest 用例）。
  ⭐ **Go/TS 图校验行为对拍**：11 张图喂两侧，Go `ValidateGraph` 与 TS `validateGraph`
  的**问题清单逐条一致**——「两源一条法律」保的是**触发条件与顺序**，不只是文案。

### Notes（补）
- 设计记录：`docs/superpowers/specs/2026-10-22-workflow-orchestration-v3-design.md`；
  台账 `docs/PRODUCT_EVOLUTION_20261020.md` §8.62。

## [Phase④] - 2026-10-23 · 批次四百一十二 · System One / System Two 双系统分工设计

### Added
- **`docs/SYSTEM_ONE_TWO_DESIGN.md`：双系统分工契约**。仓里其实已经隐含这个二分
  （确定性词面层 / LLM 语义面 / 决策模型面三种执行体并存），但**没有一份文档说清
  谁负责什么**——本文补上：①**可操作区分只有一条**：输出空间是否有限（有限 ⇒ S1
  判定；开放 ⇒ S2 生成；「快慢便宜」是结果不是判据）；②**S1 有两种用法**：形态 A
  直答（候选集与业务候选集**同构**，如意图选专家——已落地）与形态 B 门控（业务
  候选集**无法枚举**时，S1 只答「要不要升级到 S2」，Jev 生态的典型用法）；③**S1↔S2
  六条边界**（S1 只判定不解释 / 置信口径单源在我方 / 升级规则 / 回落必须显性化 /
  确定性永远优先 / S1 不进治理面）；④**逐面归属清单**（带 `文件:行` 证据）：合议
  触发门与风险基线**不动**，合议裁决与督导续跑是形态 B 的落点；⑤**门槛换算**
  （choice 口径 `(N·p_top−1)/(N−1)` ⇒ 候选集一变门槛含义就变 ⇒ 必须随候选集
  标定）；⑥**收益的正确算法**（省下的 S2 成本 − S1 成本 − 误判返工成本；「S1 命中率
  高」不是收益）；⑦**标定三件套**（golden 决策集 + `bq-decisioncheck` + 门槛回归
  门禁），**排在第二个面上线之前**（没标定就扩面=把「自信但错」的风险面从 1 扩到 2
  且无任何测量能说代价）；⑧**五条红线**（别把 S1 当更小的 LLM / 置信度不是放行依据
  / 不可用要回落 / 没 golden 集不调门槛 / 不许静默）；⑨四个**待拍板**问题。

### Notes
- **设计纪律**：本仓的「静默假生效」「口径单源」「fail-open」三条既有纪律在双系统
  语境下被提升为**契约条款**（不再是单个面的实现细节）——这是本设计相对前两批
  实现的增量：前两批把 S1 接了进来，本文规定它**能碰什么、不能碰什么**。

## [Phase④] - 2026-10-23 · 批次四百一十一 · 决策面「配了却不生效」两处漏洞修补

### Fixed
- **决策面门槛未配置 ⇒ 整条面静默失效**：`decision.min_confidence` 是 0 值字段
  （未配置即 0），而装配侧把 0 判成非法值直接拒装配 ⇒ 用户只配了
  `decision.base_url` + `decision.mode` 就**完全看不到效果**（只有一行 WARN，
  现象是「配了决策模型但路由一点没变」——本仓反复治理的**静默假生效**形态）。
  修法：0 = **未配置**（装配时用缺省 `DefaultDecisionMinConfidence = 0.5`），
  负值/大于 1 仍是拼错 → 拒装配（两者语义不同，不能一并当非法）。
  - 缺省取 0.5 的理由：门槛比的是 Jev 口径的**分布集中度**，候选越多、同一
    p_top 折出的置信度越低——意图路由面候选≈数十个专家，0.5 门槛约等于
    「p_top > 53%」；比 LLM 面的缺省 0.6 略宽（决策模型候选集天然更大）。
- **同一个决策端点要配两处**：平台侧的意图快路径读 `decision.base_url`（conf 段），
  而 `decisionx` 工具面读子进程 env（`BQ_DECISION_BASE_URL`）——两处配不一致就是
  「工具面问的端点与路由用的端点不是同一个」，属最难查的一类漂移。修法：
  **声明了 `BQ_DECISION_BASE_URL` 白名单（纯名）的 server 自动注入平台配置的端点**
  （进程 env 里已显式设过 ⇒ 以运维显式值为准，不覆盖；平台未配端点 ⇒ 不注入，
  工具面如实报未配置而不是拿到空串）。

### Added
- 配套测试：conf 3 条（自动注入 / 显式值优先 / 未配端点不注入）+ intent 2 条
  （未配门槛 ⇒ 缺省 0.5 生效；越界门槛仍拒装配）。
- **决策面 mock 模式**（`BQ_DECISION_MOCK=1`，与 `BQ_LLM_MOCK` 同款纪律）：客户端
  **不发网络请求**、本地合成固定答案（route 取确定性条目、noul 0.95、score 中间档）。
  用途是**验接线**（e2e / 本地演示在无端点时也能验证决策面装上了、快路径真会接管、
  出参形态对），**不是模型质量**——决策质量由真机用例（build tag `decision_live`）背书。

### 平台内实弹（自建实例，mock 决策端点）
真二进制 + `decision.mode=active` 起实例后：日志「决策面已装配 / 决策端点预热完成」，
一条真实会话的 `intent_routed` 事件 **`source=decision`**、决策树留痕
`决策面 → fault-diagnosis conf=1.00`，**槽位来源三层各司其职**
（`plan=decision`、`standard_symptom=rule`（词面治本）、`target_kind/task_nature=llm`
（LLM 面补齐））；指标面 `bianque_intents_total{source="decision"}`、
`bianque_decision_state{active}`、`bianque_decision_total{hit,warmup}` 均落地。

## [Phase④] - 2026-10-22 · 批次四百零九 · 决策模型（Jev / Laya 等非自回归决策模型）接入面

### Added
- **`internal/decision`：System One 协议决策模型客户端**（叶子包，零内部导入、零外部依赖）。
  决策模型**不是 chat 模型**——它不生成散文、不接 messages，只做三原语判定
  （`choice` 选候选 / `score` 打有序档位 / `noul` 是否），**一次前向 pass 答完全部题**，
  每题带概率分布与**校准置信度**。协议单源：TypeSafe 托管的 Jev 与自托管的 Laya
  （`pip install "laya[serve]"`）**同协议同载荷**（Laya 官方明言 answer payload 与
  Jev schema-identical），故只实现一套协议，换端点即换模型。客户端**不吞错**：
  端点不可达/超时/非 2xx 一律返错，回落策略是调用方的义务。
- **`tools/servers/decisionx`：`decide` 工具面**（MCP，1 工具，只读）。专家可把
  「告警/工单/日志片段」交给决策模型做分诊、归类、门控，一次调用答完所有题；
  出参带 `uncertain` 清单（低于门槛的题）——**置信度衡量分布集中度，不保证结论正确**，
  低置信须按「未决」处理。配置经平台注入子进程 env（`BQ_DECISION_BASE_URL` 等）。
- **意图分类快路径（decision-first）**：`internal/engine/scheduler/intent` 新增决策面，
  **先问决策模型**，路由题置信度达门槛即采纳（省一次 LLM 分类调用），未达门槛 /
  端点故障 / 影子模式**一律回落 LLM 面**（fail-open——决策模型是加速件，不得阻断主链）。
  候选路由与 LLM 面**同源**（同一份 RoutingTable 派生，不另造路由表）；槽位
  （plan/target/task/standard）只在**该题置信度达标**时填，**不猜**；词表槽位恒优先。
- **配置面**：`decision:` 段（`base_url` / `api_key_env` / `model` / `timeout` /
  `min_confidence` / `mode`）+ `BQ_DECISION_*` env 覆盖。**三态模式**：
  `off`（缺省，不调用）/ `shadow`（调用但只记不采，行为面零变更，用于上线前量一致率
  与延迟）/ `active`（达门槛即采）。启动期校验：模式非法 / 门槛越界 / 开了却没端点 ⇒
  **拒启动**（不静默假生效）。
- **可观测**：`bianque_decision_total{result=hit|shadow|low|error|off}`、
  `bianque_decision_latency_seconds`、`bianque_decision_state{state=active|shadow|off|unconfigured}`。

### Notes
- **决策模型 ≠ chat 模型**：接不进 eino 的 `BaseChatModel` 链（它没有 messages 概念），
  故独立成 `internal/decision` 包 + 独立工具面，而不是硬塞进 `internal/llm`。
- **先量后切**：决策面动的是**路由行为面**，故留 `shadow` 模式——照常调用、照常留痕、
  只记不采，用指标对比一致率与延迟后再切 `active`。
- **协议事实核查**（不是推测）：请求 `POST {base}/v1/systemone`，请求体
  `{state, questions{<name>:{type,instructions,criteria}}}`，响应体
  `{model, answers{<name>:{type,choice|noul|score,confidence,probabilities,legend}}, usage}`；
  鉴权 `Authorization: Bearer`。`noul` 无 `confidence` 字段，有效置信度取 `|2p−1|`
  （二选一退化下的同一公式）。
- **六钉子点同步**：`decisionx` 的 catalog 登记 / 描述黄金指纹 / manifest 工具数 /
  selfcheck 项 / `outputSchema` 注册表 / 契约文档（`tool-envelope.md`）全部补齐，
  `decide` 出参 schema 与真实载荷**双向对拍**（正例过、反例拒——schema 不得是活条文）。

### Fixed
- **真机打真端点抓出两处「文档 ≠ 实现」**（自托管 Laya 0.4.13 实测，
  `127.0.0.1:8000`）——**单测对拍官方文档样例全绿，真机却是红的**：
  1. **`legend` 形状**：官方文档样例写作**数组**，真机返回**对象**
     （`{"0":"not urgent",…}`）⇒ 数组形态直接解析失败（`cannot unmarshal object
     into Go struct field …legend of type []string`）。已按真机改为对象形态
     （对象同时兼容两种语义）。
  2. **置信度口径两端不一致**：真机 Laya 的 choice 置信度是**自有公式**
     （0.9013），而它同时给出一个 Jev 口径的 `x_jev_confidence`（0.9712）；
     noul 更是直接给 `p`（0.8125），而 Jev 口径是 `|2p−1|`（0.625）。
     **同一门槛在两个后端上含义会漂移** ⇒ 置信度口径改为**我方本地算**
     （choice=(N·p_top−1)/(N−1)；score=max(0,1−Σpᵢ|i−m|/MAD)；noul=|2p−1|），
     分布缺失时才回落端点给的 `confidence`。本地算法与端点的 `x_jev_confidence`
     **逐位一致**（实测 0.9712 / 0.6769）⇒ 公式拿后端实现交叉验证过，不是纸上推导。
- **门槛不是 p_top**：选择题置信度按 (N·p_top−1)/(N−1) 折算，**候选数越多、
  同一 p_top 折出的置信度越低**（意图路由面 N≈数十 ⇒ 0.6 门槛约需 p_top≈0.66）。
  已在 conf 注释与意图快路径注释写明（否则调门槛的人会按 p_top 理解）。

### Fixed
- **真机闭环抓出决策面的三个真问题**（自托管 Laya 真端点实弹，2026-10-23）：
  1. **快路径超时 5s ⇒ 首轮必回落**（静默假生效）：决策端点**首次启动要加载
     检查点**（实测数十秒~数分钟），此时 5s 超时把前 4 条真实输入全打成超时，
     表现为「配了决策模型但路由一点没变」。缺省超时提到 **30s**（仍小于 LLM 面的
     60s —— 决策模型是加速件的前提是它更快），并要求**客户端 http 超时与 ctx 超时
     同源**（原来 ctx 5s / http 10s，ctx 给的窗口形同虚设）。
  2. **端点就绪是部署序问题，不是单请求问题**：故装配时加**异步预热**
     （`decision.Warmup`，最小 noul 题打一发）+ **退避重试 3 次**（端点可能正在
     启动）。预热**不阻塞启动**；就绪与否看指标 `bianque_decision_total{result=
     warmup|warmup_error}`。
  3. **快路径原挂在「LLM 面存在」的 if 块内 ⇒ 无 LLM 时是死代码**（mock/确定性
     模式静默失效，e2e 也无法验证这条面）。已**解耦**：决策面不依赖 LLM，LLM 面在
     不在都先问决策模型（回落顺序仍是 决策 → LLM → 词表）。

### Notes
- **真机数据（端点就绪后，6 条真实中文运维诉求）**：快路径**接管 4/6**，单次
  **165-211ms**（对比 LLM 分类的秒级）；路由质量对得上（k8s pod 崩溃→k8s-health
  conf 0.99、5xx 报警→fault-diagnosis 0.96、「什么是 LVM」→概念自答 0.95）；
  两条低置信（0.43 / 0.31）被门槛保守回落；**候选集命中率 100%**（模型没有自造
  标签——这是「配了不生效」的另一种形态，已排除）。
- 门槛 0.5 偏严（2/6 回落）：调低能提接管率、掉准确率，建议先用 `shadow` 模式量
  一致率再定。
- **Laya 侧自带一条校准告警**（其检查点部分条目温度无效 ⇒ 那些条目的 confidence
  未校准）：是模型侧的事，不影响本仓口径（我方按 Jev 公开公式从概率分布算）。
- **「协议对拍单测绿」证明不了链路通**：本轮单测对拍的是**官方文档样例**，
  真机两处形状差异全部漏过——只有真打端点才暴露。故仓内留了可复跑的
  真机验收用例（`internal/decision/decision_live_test.go`，build tag `decision_live`，
  `BQ_DECISION_LIVE=1` + `BQ_DECISION_BASE_URL` 即跑），不是一次性 curl。
- **「置信度口径」这类语义必须单源在我方**：两后端给法不同却各自「自洽」，
  谁都不报错——只有把口径固定在客户端、并在真机上与后端的参考字段对拍，
  漂移才暴露。

## [Phase④] - 2026-10-21 · 批次三百六十四 · 全仓重复实现单源化（工具失败回包 / ctx 元数据 / 链工具引用 / 可信反代判定）

### Fixed
- **可信反代判定单源化（安全面）**：「远端地址是否落在可信反代网段内」此前有**两份实现**
  ——`biz/handler/bianque` 的 `ipTrusted`（XFF 采信边界）与 `internal/accesslog` 的
  `Logger.ipTrusted`（访问日志记客户端 IP）。两份读同一份配置、判定逻辑各写一份，
  **漂移的后果是「访问日志与风控看到两个不同的客户端 IP」**。单源到
  `conf.TrustedProxyContains`（解析与判定同源，都在配置的拥有者手里），行为零变化。
- **工具失败回包单源化**：`internal/engine/tools` 五个工具各抄了一份「失败也走 JSON
  文本回包」（askUser / dispatchAgent / dispatchExplore / readSpill / program）——
  失败回包形态一旦分叉，LLM 侧就要同时学会两种协议。收敛为 `toolFailJSON` 单源。
- **ctx 元数据读取单源化**：「取 RequestMeta → 取字符串键」这份样板抄在 runner 与
  tools 三处；新增 `mcpclient.StringFromCtx(ctx, key)`——**元数据键的拥有者提供读取口**。
- **链工具引用解析单源化**：`"server.tool"` 的解析此前分处两侧——`service/chain`
  （控制台「试调」按钮）与 `scheduler/flow`（链执行器），**同一份实现跨了服务层与
  引擎层**。单源到 `agents.SplitChainToolRef`（链编目域；agents 只依赖 conf/skills，
  不引入分层倒挂）。

### Notes
- 精简的判定先做**扫描**再动手：全仓「完全重复的函数体」5 组、「同形不同名」的
  19 组（多数是巧合骨架——不同域的同形 List/Get/handler 工厂，**不是重复**）；
  真正值得单源化的是**同一语义、两处实现**（可信判定 / 失败回包 / 元数据读取 /
  工具引用解析）。

## [Phase④] - 2026-10-21 · 批次三百六十三 · scheduler 精简三批（契约面瘦身 + 门面层归并 + 契约包分组统一）

### Changed
- **拆包完成后继续精简三批**（减结构噪声，不改行为）：
  1. **契约面瘦身（-4 个类型）**：三个**单消费者接口**就地声明进各自的簇 Core
     （`Canceller`→queue、`DroppedCounter`→publish、`PressureGauge`→compact）——
     判据与「窄接口随真实调用面收敛」同源：**单消费者的能力面不是跨簇边界**。
     另把跨簇重复的 `execTimeout`（编排簇与后验校验簇各写一份同口径实现）上收为
     `contract.ExecTimeout(deps)`。
  2. **根包门面层归并（19 文件 → 8 文件）**：删 `turn.go`（拆包后只剩 12 行纯注释残留）；
     8 个 `*_host.go` + `host.go` 合并为 `hosts.go`（九个文件装的是同一件事的九个切面）。
  3. **契约包分组法统一（18 文件 → 13 文件）**：此前接口/类型/小工具混排
     （`flow.go` 塞了 4 接口 + 1 类型 + 1 工具）；统一成三类——`faces.go`（跨簇能力面）、
     类型文件（decision / slots / guide / state / gate / pending / reads / errors / deps /
     limits / conv_mode）、`tools.go`（极小共享工具）。

### Notes
- **「窄接口随真实调用面收敛」有反方向的一面**：不只是「接口别太大」，
  还有「**别为只有一个消费者的能力立契约接口**」——那会让契约面变成杂物袋，
  且该能力面将来跨簇时还要再搬一次。
- 精简的判定先做**扫描**再动手：全仓导出零引用符号（非生成码）仅 1 个（eino 接口实现，
  误报）、契约接口零调用方法 0 个——故本轮精简的对象是**结构冗余**（同构壳文件、
  混排的分组法、复制的小助手），不是死代码。

## [Phase④] - 2026-10-21 · 批次三百六十二 · scheduler 拆包收官（通用顾问 / 澄清 / 上下文打包 / 恢复 / 收尾 / 后验校验 / 编排 七簇）

### Changed
- **scheduler 拆包全部完成**：**24k 行单包 → 6.5k 行根包 + 17 个簇子包**（已拆出约 17.5k 行）。
  本轮七簇：
  - `generalist` —— 通用顾问面（三棱镜勘探 + 建议交接）；
  - `clarify` —— 澄清面（八文件合为一簇：术语反问 / 目标澄清 / 元问题 / 寒暄 / 会话模式 / 督导 / 凭据引导卡）；
  - `compact` —— 上下文打包面（压缩 / 拼装 / 增量流 / 计量四件事合为一簇）；
  - `recovery` —— 恢复面（协作式取消注册表 + 启动锚点 + 三条中断收敛路径，**状态一并下沉**）；
  - `finalize` —— 收尾面（失败四分 + 成功收口）；
  - `verify` —— 后验校验面（补救确认 / 受审执行 / 目标复核续跑）；
  - `flow` —— 编排执行面（最后一簇；枢纽，被五簇反向消费）。
- **根包从此只剩门面与主循环**：`Scheduler` 装配、`HandleTask` 主循环、门面再导出、
  宿主适配器（`host.go` + 各 `*_host.go`）、对外 API（用量记账 / 用户输入事件 / ask_user）。

### Added
- **契约包（`scheduler/contract`）成为唯一跨包边界**：跨簇能力一律用**窄接口**声明
  （消费者侧声明、宿主适配器实现）——`Flow` / `Dispatcher` / `Planner` / `Verifier` /
  `Adjudicator` / `Clarifier` / `Compactor` / `Finalizer` / `Queue` / `TargetResolver` /
  `PressureMonitor` / `PressureGauge` / `Generalist` / `PublisherAware` / `Base`。
  契约包**只放类型、接口与极小的零依赖共享工具**（`DetachedCtx` / `DetachTurnCtx` /
  `ApprovalToStep` / `ExecutorShortName` / `DeltaPacer` / `SystemReminder` / `DispatchContextNote`），
  **不放实现逻辑**。
- **窄接口随真实调用面收敛的四个实例**：`contract.TargetResolver`（目标面 11 方法 →
  澄清面只用 5 个）、`contract.Queue`（队列面 7 方法 → 收尾/恢复面合计 5 个）、
  `contract.PressureMonitor`（压力面 → 编排面只问 2 个问题）、
  `contract.Finalizer`（随收尾簇拆出从 2 个方法补齐到 5 个真实调用面）。

### Fixed
- **三处「方法挂在错的簇上」的归位**：`ResumeReplay`（断点续跑复用判定，原挂后验
  校验簇的接收者、实现是编排簇的链续跑判据）→ 归位编排面并从 `contract.Verifier`
  移除（无跨簇调用者）；`observe.go` 拆分（意图 span 随编排面下沉、环节级 OTel 观测
  同簇）；`turn.go` 的 `execTimeout` 下沉编排面、`detachedCtx` 上收 `contract.DetachedCtx`。
- **顺带清掉四处死代码**：`recoveryCore.Verifier()`（声明后从未被调用）、
  `Scheduler.instanceID()`（恢复面改读 `Deps().InstanceID` 后失去调用者）、
  门面的 `withSlot` 再导出、根包的 `deltaPacer`/`newDeltaPacer` 再导出。
- **wave-3 遗留的死结构体 `RecoveryOutcome`**（已被 `contract.RecoveryOutcome` 取代）
  ——此前 HEAD 上 `make lint` 恒红（`unused` 报 3 个未用字段）：门禁恒红先查门禁自己，
  这次门禁是对的，是代码死。

### Notes
- **拆包的判定标准不是「行数」而是「这个包需要知道自己在给谁干活吗」**：
  澄清面八文件、上下文打包面四文件、编排面十四文件各自合成一簇——因为它们互相调用，
  逐个拆成八包/四包/十四包会把**一条簇内边变成多条簇外边**。
- **簇间存在类型级强连通分量**（flow↔dispatch、flow↔plan、flow↔verify、flow↔adjudicate、
  clarify→generalist→dispatch→flow→verify→clarify）——直接一簇一包必然成 import 环；
  解法是把跨簇契约抽到 leaf 契约包，**各簇包只依赖本包** → 包级依赖图成 DAG。
- 门禁：`scripts/check-scheduler-pkg-boundary.sh`（簇子包零回指根包 + 契约包 leaf）
  与 `cmd/archcheck` 的 `scheduler-contract-leaf` 规则**全程绿**。

## [Phase④] - 2026-10-21 · 批次三百六十一 · scheduler 拆包第二波（裁决簇 + 治理闭环簇 + 报告合并面）

### Changed
- **internal/engine/scheduler 再拆 3 块**，根包 **24k → 15.8k 行**（已拆出 10 个包 9.5k 行）：
  - `adjudicate` —— 裁决面（判定与装配：结论合议 + 选模悬空 + 语义面装配）；
  - `plan` —— 治理闭环面（提审 → 审批闸 → 执行与验证 → 计划收尾）；
  - `report` —— **报告合并面**（`aggregate.go` 原本被编排流/通用顾问/结论合议**三簇**共用，
    它既不是某一簇的私有、也不是「跨簇契约」→ 独立成 leaf 包）。
- **破环手法 = 契约包声明窄接口**（对齐 agent-harness/contract 形态）：新增
  `contract.Flow` / `contract.Dispatcher` / `contract.Planner` / `contract.Verifier` /
  `contract.Adjudicator` / `contract.PublisherAware` / `contract.Base`。
  裁决面与编排面、治理闭环面与编排面、治理闭环面与后验校验面**三方互引**被逐对打断，
  **任两簇互不 import**。
- **顺带把三个「方向反了」的共享件归位**（搬迁时暴露：共享实现被上层依赖 = 方向反）：
  风险分档（`RiskLevel`/`RiskFromText`）→ report 包；审批状态映射
  （`ApprovalToStep`）、执行器短名（`ExecutorShortName`）→ contract 包；治理簇私有的
  `planHash` → 留在 plan 包内；后验校验产出 `RecoveryOutcome` 跨簇消费 → contract。
- **契约包只放类型、接口与极小的零依赖共享工具**（`DetachedCtx` /
  `ApprovalToStep` / `ExecutorShortName`），**不放实现逻辑**——窄接口不是「越小越好」，
  是「够用且不含实现」：它必须覆盖真实的跨簇调用面，否则簇解不开。

### Notes
- **窄接口会随真实调用面变长**（本轮 Planner 7 个方法、Verifier 6 个、Flow 2 个）——
  这是代价也是机制：接口不够用，簇就解不开。
- 剩余 7 簇（flow / verify / clarify / generalist / compact / finalize / recovery）仍在根包。

## [Phase④] - 2026-10-20 · 批次三百六十 · 控制面 leader 门 + 配置面/文档面三件套 + 探针复用上游类型

### Added
- **`internal/leader` 控制面 leader 门**（多副本下只让 leader 跑**全局**控制面作业）：
  审批到期清扫 / 事件保留清扫 / 审计外发与清扫 / 定期在线评测 / 知识归档兜底扫描。
  - **选主口径（确定性 · 无协调 · 零新增状态面）**：候选集 = 心跳新鲜者
    （`now - last_beat <= TTL`），leader = 候选集里 `instance_id` 字典序最小者。
    全部副本独立算出同一个 leader → 不需要互斥锁、不需要新增表；复用既有的
    `bq_instance_heartbeat`（实例存活租约）。
  - **失败开放**：心跳表读不到 / 无存活候选 → 本副本自任 leader。理由：全局作业
    幂等，多跑是浪费；控制面**静默停摆**不可恢复——宁可多跑，不可不跑。
  - 新增 conf 面 `scheduler.control_plane_leader`（三态指针，nil=缺省开 /
    false=存量语义全副本都跑）；架构 policy 登记 `leader` 模块。
  - 文档 `docs/CONTROL_PLANE_LEADER.md`（含逐项分类与台账订正）。
- **`etc/config-standalone-minimal.yaml`**：推荐起点（standalone + SQLite + 零外部
  依赖，≈15 行）。附三条预期行为（无 LLM key → mock；无 MCP → 平台能起但诊断如实报
  工具未配置）。
- **`etc/README.md`**：14 份既有配置的用途索引（起步/本地开发/集群/e2e 沙盘四类）
  + 写新配置的纪律。
- **`docs/CONFIG_REFERENCE.md`**（自动生成）+ 生成器 `internal/tooling/configref`
  （`bianque tool config-ref` / `--check`）。走 **AST** 而非反射——反射拿不到字段
  注释，而说明是参考文档的主要价值。生成器独立算出的键数 = 209，与台账 §1.3 记的
  数字互证吻合。
- **`docs/README.md`**：按**角色**索引 50 篇文档（值班/部署/开发/产品/研究/台账）。
- **`docs/ENGINEERING.md`**：给新来的人读的导览（系统是什么 / 一次请求的生命周期 /
  代码地图 / 常见改动的钉子点 / 怎么跑怎么验 / 纪律速查 / 并行会话纪律）——
  `AGENTS.md` 是 907 行的「教训现场」，缺的是 orientation。
- **README 术语表（12 词）**：与控制台人话化词表同源。

### Changed
- **`parseHealth` 直接复用上游类型**：`internal/deploy/probe.go` 的本地
  `healthCheck` 结构体 → 类型别名 `hertzhealth.CheckResult`
  （`github.com/oekit/hertz/health`）。上一轮已把字段口径对齐上游，但仍本地再声明
  一份形状——**生产者形状变了本地副本不会跟着变**，探针会按旧形状解析（字段错位是
  静默的）。别名让「判据面回到生产者」在编译期成立。
- **新增门禁：仓内发布的每份 `etc/config-*.yaml` 都必须能解析并通过校验**
  （`internal/conf/etc_configs_test.go`）。此前**没有任何测试加载过 etc/ 配置**，
  而顶层配置是严格模式（未知键拒载）——一份写错键的配置会让平台**直接起不来**，
  且只在部署时才发现。实测 15 份配置全部通过。
- **新增门禁：配置参考文档与结构体不得漂移**（`internal/tooling/configref` 的
  **测试**，不是只放 Makefile 目标——Makefile 目标可以被人跳过，测试进
  `make test`/`make race`，跑不掉）。
- 订正两处**愿景当事实**的注释：`internal/conf` 里「cluster 模式：timertask Redis
  后端 / **distlock**」——`distlock` **无任何实现**，是愿景不是现状（已删）。

### Verification
- `make check` 全绿（exit 0）；`internal/leader` 7 用例、`internal/tooling/configref`
  3 用例、`internal/conf` 新增 1 组（15 份 etc 配置）全绿；
- `make architecture-check` 通过（新增 `leader` 模块登记）；
- `make config-ref-check` 通过。

### Notes
- **台账订正**：`docs/PRODUCT_EVOLUTION_20261020.md` §4.3 #13 的门控清单与代码事实
  不符——`event-tail` **不该门控**（每副本的 SSE 补灌桥，门控会让非 leader 副本
  收不到他副本事件），`knowledge-flywheel` **只门一半**（事件半边每副本、兜底扫描
  全局）。详见台账 §8.13.1 与 `docs/CONTROL_PLANE_LEADER.md`。
- **`go mod verify` 的「dir has been modified」结案为非篡改**（台账 §6 #8）：被报的
  模块与官方 zip 逐文件比对，**多出 0 个 / 内容不同 0 个**——源码与官方 zip 逐字节一致。
  （**机制经并发会话独立复现后订正**：我原写「Go 解压会跳过隐藏路径，故重下修不好」——
  实测**不成立**，全新缓存解出的点文件齐全，**Go 不跳过点文件**；工作区缓存是
  **当初 seeding 时漏了**，重下/补回即修好，隔离缓存现已 `all modules verified`。
  正确判据是「源码逐字节 == 官方 zip」，但**由此推不出「不可修」**。另注：
  这道门禁**只在仓内隔离缓存下有意义**——共享多项目缓存会因**别仓的传递依赖**
  报「missing ziphash / not a known dependency」而结构性红。）

## [Phase④] - 2026-10-20 · 批次三百五十九 · 上游四家族版本升级 + 死代码清理 + 专家调度簇拆包

### Changed
- **上游四家族升到最新**（12 个模块）：oekit `concurrency` v0.17.1→v0.18.0、
  `bootstrap` v0.6.3→v0.6.4、`metrics` v0.1.8→v0.1.9、`timertask` v0.1.10→v0.2.1、
  `bootstrap/nacos` v0.3.3→v0.3.5；oagentkit `llm` v0.13.0→v0.14.1、
  `mcpkit` v0.8.1→v0.8.2、`obs` v0.9.1→v0.9.2、`queue` v0.6.0→v0.6.2、
  `rag` v0.8.0→v0.8.2、`skillkit` v0.8.0→v0.8.1；agent-memory v0.3.0→v0.4.2；
  agent-harness 已是最新 v0.6.2。`oagentkit/obs` 随 tidy 移除——仓内已无引用
  （obsx 上游搬家时已摘链，**依赖清单里的它是一条过期记录**）。
- **timertask 的 Redis 后端迁到独立子模块**（Breaking，v0.2.0）：`RedisBackend`/
  `NewRedisBackend` 从根包移除，改用 `github.com/oekit/timertask/redis`。
  **迁移要点（上游 CHANGELOG 的示例签名与 v0.1.10 实际签名对不上，以实际为准）**：
  ① 需**显式新增 require**（`go get github.com/oekit/timertask/redis@v0.2.1`，
  直接 `go get ...@redis/v0.2.0` 会被 Go 判为非法版本串）；② `NewRedisBackend`
  签名与旧根包**完全一致**（`buzType, client, handler, opts...`）→ 只需换 import 路径。
- **死代码清理（25 处）+ 门禁常驻化**：
  - 启用 golangci-lint 的 `unused` linter（**此前未启用**——私有死代码无人拦，
    是老代码堆积的根因之一）；清出 14 处未使用的私有标识符（测试夹具、
    拆包遗留的旧别名 `deltaPub`/`sanitizeReminderBody`/`drainBudget`、无用的锁字段）。
  - 用 `deadcode` 找导出但不可达的函数（31 项），逐项核实后删 11 项真死代码
    （repo 层 6 个未用查询、service 层 2 个、mcpclient 1 个、serverkit 1 个、memstore 1 个）。
  - **两处重复类型去重**：`chainRunState` 与 `stepCall` 此前在根包与 contract 包
    **各存一份**（上轮类型搬迁的半成品）——统一到 contract，根包改引用。
- **专家调度簇拆包（dispatch → experts）**：`dispatch.go` + `dispatch_route.go`
  独立成 `internal/engine/scheduler/experts`，跨簇能力面经 `contract.Dispatcher`
  窄接口（ClassifyFor / FailoverCandidates / IsChainAnchor / IsChainInView /
  StickyFailover / ToolingDispatch / UpdatePinned）暴露。
  **破环点**：`contract.Flow`（跑一个 agent 环节的窄接口）+ `contract.StepOpt`
  （环节执行选项跨簇共享）——调度簇与编排簇互为类型引用（粘性改派要重入跑环节，
  编排要问改派候选），用契约接口打断，**两包互不 import**。
- **llm 定价改用非弃用 API**：`akllm.PriceOf` → `PriceTable.Lookup`。口径不变
  （仍只认运维显式配过的键，内建参考价不进本仓成本口径），顺带修掉「最长前缀回落」
  把同主干异价 SKU（gpt-4o-mini 命中 gpt-4o）静默误定价的坑。

### Notes
- **「deadcode 找不到」≠「没人调」**：接口派发的调用它看不见——本轮 31 项里
  20 项是接口实现（agent-harness 契约适配器 4 个、agent-memory `store.Store`
  7 个、repo 记忆层 3 个等），删了就崩。判定必须回到「这个方法是不是某个接口
  方法集的一环」。
- 剩余 9 个簇（flow / plan / verify / clarify / generalist / adjudicate /
  compact / finalize / recovery）仍在 scheduler 根包，下一批按同样手法逐簇拆出。
- 定价口径的「价格未知 ≠ 免费」可区分（PriceStatus/UnpricedCount +
  `bianque_llm_unpriced_calls_total`）仍待落。

## [Phase④] - 2026-10-20 · 批次三百五十八 · internal/engine/scheduler 拆包第一波（契约包 + 5 簇子包）

### Changed
- **internal/engine/scheduler 从「24k 行单包」拆出契约包 + 5 个簇子包**：
  `contract`（跨簇契约）/ `intent`（意图路由）/ `publish`（事件发布）/
  `pressure`（请求压力）/ `queue`（输入队列）/ `target`（目标确认）
  + 根包 `facade.go`（再导出）+ `host.go`（宿主适配器）。
  **外部调用面零改动**：run.go / service 层 / 控制台看到的 `scheduler.Deps` /
  `scheduler.NewIntentRouter` / `scheduler.Decision` / `scheduler.TargetSelf` 等
  原名全部保留（类型别名 = 编译期同一类型）。
- **破环手法 = 契约包声明窄接口**（对齐 agent-harness/contract 形态）。簇间存在
  **类型级强连通分量**（flow↔dispatch↔plan↔verify↔clarify↔generalist↔adjudicate），
  直接一簇一包必然成 import 环。解法：跨簇能力面在 contract 包声明窄接口
  （`Base` / `Publisher` / `PublisherAware` / `Canceller` / `IntentFace`），
  各簇只依赖 contract、不依赖彼此 → 包级依赖图成 DAG，环被打断在契约层。
  跨簇共享的数据类型（Decision / Slots / StepCall / ChainRunState / 挂起态词表 /
  截断阈值 / 环节状态词表）同样住在 contract（leaf，零兄弟子包依赖）。
- **宿主适配器（host.go）**：Scheduler 已有公开方法名 `Deps() Deps`（返回值拷贝）
  与契约面 `Base.Deps() *Deps`（指针）**同名不同签名**——直接实现就得改公开 API
  （外部 25 处引用）。适配器把两套命名空间隔开：簇只认契约，宿主私有面留在 Scheduler。
- **测试跟着被测对象走**：target / pressure 的测试迁入各自子包并改用**最小宿主**
  （十几行的 fake Core）——「机制面脱离宿主单测 = 抽取成功」是 agent-harness
  SPLIT_PLAN 的判据，迁完即证明包边界成立。跨包 `_test.go` 不可互相 import，
  故夹具（sqlite 建库 / 路由桩 / 词表）按「**复制夹具，不复制被测行为**」处理。
- **门禁**：新增 `scripts/check-scheduler-pkg-boundary.sh`（簇子包不得 import 根包；
  契约包必须 leaf）并接入 `make check`；archcheck 加 `scheduler-contract-leaf`
  （正则用通配子路径而非枚举子包名——枚举会随新增子包漂移，而漂移方向恰好是
  「新子包不受管」）。变异验证 3 项（子包引根包 / 契约引兄弟 / 子包测试引根包）
  全部正确变红，还原后恢复绿。
- **顺带修掉并行会话遗留的 lint 红**（依赖升级后未迁移的弃用 API，17 处）：
  `netguard.CheckURL` → `CheckURLWith`（16 处，**行为恒等**——旧函数本就是新
  函数的薄包装 `Allow{Private: allowPrivate, Loopback: allowLoopback}`）；
  `llm.PriceOf` → `PriceTable.Lookup`（口径不变：仍只认运维显式配过的键，
  顺带修掉「最长前缀回落」把同主干异价 SKU 静默误定价的坑）。

### Notes
- 尚未拆出的 10 个簇（flow / dispatch / plan / verify / clarify / generalist /
  adjudicate / compact / finalize / recovery）仍在根包——它们同属那个强连通分量，
  需逐簇以「消费者侧窄接口」拆出（每簇一轮 + 跑全量 e2e，不与搬实现混批）。
- 定价口径的「价格未知 ≠ 免费」可区分（PriceStatus / UnpricedCount +
  `bianque_llm_unpriced_calls_total` 指标）仍未落——现口径仍是「未配价=0」。

## [Phase④] - 2026-10-20 · 批次二百八十五 · internal/service 按业务域拆 21 个子包（高内聚低耦合）

### Changed
- **internal/service 从「131 文件单包」拆成 21 个业务域子包 + 根包 facade**：
  alert / approval / audit / automation / chain / content（artifact+attachment+
  memory+brain+lineage）/ credential / eval / expert / hostdiag（host+diag）/
  identity（user+team）/ im / inventory / overview / plugin / runbook / session /
  settings / ticket / webhook / common（跨域公共件）+ servicetest（测试夹具
  专用）。**外部调用面零改动**。
- **门面手法（与 agent-harness 的 harness_facade.go 同款）**：根包 `facade.go` 用
  **类型别名**（`type ApprovalSvc = approval.ApprovalSvc`）+ **函数值别名**再导出
  全部被外部引用的符号。别名是**编译期同一类型**（方法集 / 类型断言 / 可比较性
  全不变）——包装结构体会把「同一类型」变成「两个类型」，跨包类型断言会静默失效
  （门面的经典坑）。外部（run.go 装配面、biz/handler 接入面、internal/tooling|
  openaicompat|markettool|mcpserver|evaltool 工具面）**一行未改**。
- **子包不得 import 根包**（否则与 facade 成环）；子包之间直接 import 彼此，
  依赖方向由业务域决定、不经门面绕行。
- **拆包暴露并打断了两处真实循环依赖**（单体大包里一直藏着、拆开才现形）：
  - `session ↔ approval`（PublishEvent 留在 session 包，approval 反向引用）→
    PublishEvent 下沉 common（事件发布是横切出口，credential/alert/chain/im/
    approval 五个域在用）。
  - `session → credential → chain → session`（credential 的 NL 草稿要用 chain 的
    StripYAMLFence——纯文本工具）→ StripYAMLFence 下沉 common。
- **拆包暴露的「测试与实现隐式耦合」**（单体包时代测试可随意访问同包私有成员）：
  - 跨域契约锁（registries_test 锁各域词表/注册表）→ 留在**根包**（根包可 import
    各子包），并把被锁的词表**导出**（它们本就是跨域契约面，不该是私有）；
  - 跨域测试（team_scope / nl_draft / manual_session_notify）→ 按「谁测谁」归位；
  - 测试夹具（openIsoDB 等 22 处）→ 提取到 `internal/service/servicetest`
    （**只依赖 repo/model，不 import 任何子包**——子包测试 import 它会成环）；
  - 私有字段被跨包测试直构造 → 改用导出构造器（如 `content.NewMemorySvc`）。
- **别名该跟着使用者走，不是跟着文件位置走**：`Impact`（skillkit/lineage 的类型
  别名）从 content/lineage.go 挪到使用者 expert 那边——留在 content 会逼 expert
  反向依赖 content。

### Tests
- service 全部子包测试通过 + 全仓 `go vet` 干净。
- **成本复盘（下一轮的教训）**：拆包不只是搬文件——**它把「单体包里藏着的循环
  依赖」和「测试与实现的隐式耦合」一次性暴露出来**，这两类才是拆包的真实成本
  （搬文件是机械活）。本轮 131 个文件的机械迁移之外，约 40 处跨包私有符号要
  显式化、6 处测试夹具要提取、2 处循环依赖要打断。
- **遗留（下一轮）**：`common` 目前 10 文件 1047 行，仍偏「杂物袋」——待拆
  `contract`（跨域契约）/ `notify`（通知）/ `event`（事件发布出口）三块。

## [Phase④] - 2026-10-20 · 批次二百八十四 · 凭证测试真认证化 + 采集原文证据层留底 + 探针语义门禁

### Added
- **私有化授权（license）机制**（商业化前置，docs/PRODUCT_EVOLUTION_20261020.md
  §2.7「授权/许可机制完全不存在」；实现见 internal/license + docs/LICENSE.md）：
  - license 文件格式（JSON）+ **Ed25519 签名**（标准库 crypto/ed25519）；
    签名覆盖**除 signature 外的全部字段**——customer / edition / issued_at /
    expires_at / max_instances / features 改任何一项都验签失败。
  - **公钥编译进二进制**（`PublicKeyB64`）——防篡改的前提：改环境变量、换文件、
    改配置都拿不到企业能力。**私钥在运营方手里，永不入仓**（仓内零副本）。
  - 档位语义：未装 license / 验签失败 / 已过期 → **community edition + 明确
    原因**（现状延续，不阻塞启动；防篡改靠「无效 license 拿不到企业能力」，
    不靠拒绝启动——平台要能起来运维才看得见「你的 license 无效」）。
  - 新增 `bianque license` CLI 四个动作（部署机无 Go 工具链，CLI 随主二进制
    分发，与 `bianque migrate`/`credentials` 同款）：`show`（状态，人类可读 +
    JSON）、`verify`（**退出码 0=有效 1=无效**，可直接当部署门禁）、`keygen`
    （生成密钥对，私钥写仓外 ~/.bianque/ 并 0600）、`sign`（签发，支持
    -customer/-days/-expires-at/-features/-max-instances；-issued-at/-expires-at
    可签「已过期」形态用于演练）。
  - 启动日志留痕授权档位（`授权档位：enterprise（客户 …，能力 N 项，到期 …）`
    / `授权档位：community edition（<原因>）`）。
  - 能力门禁接口就位（`Status.HasFeature` / `Status.AllowsInstances`）——**接
    哪些能力是产品决策**，本批不主（候选与前置条件见 docs/LICENSE.md §5）。
- **配置严格模式推广到整棵配置树**（internal/conf/config_strict.go）：未知键
  启动即拒（此前只有 MCPServer 一节严格）。**合法键从结构体 yaml tag 反射
  推导**——手写白名单与结构体是两套事实源必然漂移，而漂移方向恰恰最坏：
  白名单漏一个键 = 平台**起不来**（所有配置拒载）。结构体是唯一事实源，
  漏键在结构上不可能发生。
  - 递归边界：map 的键是动态的（mcp.servers.<名字>）不校验键名只递归值；
    自带 yaml.Unmarshaler 的类型自己管（Duration/MCPAuth/MCPServer 保留其
    专门错误文案）；merge key（<<）放行；alias 节点解析到锚点再判。
  - 错误信息带**嵌套路径**（如「配置.storage.sqlite: 未知配置键 "pth"」）+
    合法键清单。
  - 回归测试用**仓内全部 etc/config*.yaml***（含 .example）跑一遍加载，兜住
    「结构体与真实配置已漂移」的情形。
  - 上线当场抓出**两处「以为配了、其实没生效」**的历史漂移（详见 Fixed）。
- **告警指标名一致性门禁**（scripts/check-alert-metrics.sh + make
  alert-metrics-check，已进 make check）：扫 docs/ALERT_RULES.md 的告警表达式
  行（`expr:` 开头的 PromQL 行），引用的每个 `bianque_*` 指标必须在
  internal/metrics 真有定义。只扫表达式行（文档散文里的指标名提及不判，否则
  误红）；只判 `bianque_` 前缀（`up{}` / `probe_success{}` 来自 Prometheus 自身
  与 blackbox_exporter，不是平台指标面）。防的就是「规则已落但永不触发」这类
  空壳。
- **ask-ops.probe_credential（真认证探活）**：完成一次真实 SSH 认证握手
  （publickey→password 回退链），**不执行任何远端命令**。凭证平面的「测试」
  按钮改用它（internal/credentials/defs/ssh.yaml 的 test 声明）。此前复用
  probe_host（只做 TCP 探活）——**坏私钥/错密码/错用户名全部报 ok**，假绿
  比没有测试更坏：运维据此认为机器可采集，真跑诊断才炸。
  - 出参契约 `SchemaProbeCredential`：staged/authenticated 恒在，host/reason
    仅在有值时发。staged=false = 凭证未启用/未注入本服务（**不是**凭证坏
    了）；staged=true + authenticated=false = 凭证被拒（认证失败）。
  - **连接参数只认平台注入的 staging**（sshx.StagedConfigFor，不回落
    ~/.ssh/config）：回落会拿运维自己 ~/.ssh/config 里的另一把密钥去认证，
    既可能让坏凭证照样报 ok，也可能给别的凭证误报 ok。隐式 `Host *` 全局块
    不算「该主机有条目」。
  - 与 probe_host 的分工写进 tools/docs/contracts/tool-envelope.md：前者是
    预检快路径（端口通吗），后者是凭证可用性（能登上去吗）。
- **采集原文证据层留底**（internal/engine/scheduler/chain_artifact.go）：链
  tool 节点把**完整原文**落 bq_artifact / bq_artifact_version（一个节点一份
  产物；超 256KB 截断并在 reason 留痕迹），报告体仍是 400/600 截断的渲染层
  形态。此前全文不进库（bq_artifact 0 行），报告里只剩切在 JSON 中间的半
  截——既判断不出哪一项异常，也无法事后审计与二次分析。环节报告
  report_json 增 artifact_id / artifact_note，证据解释里注明原文位置。
- **探针语义一致性门禁**（scripts/check-probe-semantics.sh + make
  probe-check，已进 make check）：扫 deploy/ 下 Dockerfile*、
  docker-compose*.yml、helm chart templates/*.yaml 的**自动探针**
  （HEALTHCHECK / compose healthcheck / k8s liveness+readiness），指向平台
  端口 8900 的探针不得是 /health（/healthz 放行）。/health 是**深检**（含
  MCP 工具面自检 + url server 探活），依赖一挂它就 503 → compose 判
  unhealthy → `restart: unless-stopped` 把平台重启掉＝把依赖故障放大成平
  台故障。compose 侧 2026-10-20 已改 /readyz、k8s chart 早已是
  liveness=/healthz + readiness=/readyz，但**没有门禁防回涨**。只管自动
  探针，不管人工诊断面（README 里的 `curl :8900/health` 是深检的正当用法）。

### Fixed
- **DB 连接池无上限（生产就绪阻塞项 Top10 #2，最可能的上线首日事故）**：
  `internal/repo/open.go` 调 `gormx.Open` 时**没传 `WithConnectionPool`**——而
  gormx 的连接池是 **opt-in** 的（内部 `if cfg.configurePool` 不成立就不设池），
  于是 database/sql 的缺省生效：**MaxOpenConns=0（不限）**。PG 的
  `max_connections` 默认 100，多副本下「副本数 × 每副本连接数」必然打满 →
  全站 `too many clients`。
  - 新增配置面 `storage.pool{max_open_conns, max_idle_conns, conn_max_lifetime}`
    （缺省 10 / 5 / 30m，单一事实源 = `conf.DefaultPool*` 常量，conf 填充与
    repo 装配兜底共用）；**显式 0 拒载**（0=不限，生产禁用）、负值拒载、
    `max_idle > max_open` 拒载（空闲连接白占数据库槽位）。
  - `repo.Open` 双方言都走 `openWithPool` 传 `gormx.WithConnectionPool`；
    **裸 Config 调用（未经 applyDefaults）也兜底成有界**，不回落成不限。
    ⚠️ gormx 该函数的参数顺序是 `(maxIdle, maxOpen, lifetime)`——idle 在前，
    传反不会报错、只会静默把上限设成 idle 值（故调用点用变量名写明）。
  - 启动日志打印**DB 实际生效值**（sql.DB.Stats，不是 conf 里写的值）——
    装配路径上任何一处漏传/传反只有这里能现形；未设上限时打 WARN。
  - 分摊公式写进 docs/SCALE_DESIGN.md §1 与生产配置样例：
    `副本数 × max_open_conns ≤ PG max_connections 的 80%`。
- **升级 runbook 的可用性承诺与交付物料不符**（docs/UPGRADE_ROLLBACK_RUNBOOK.md
  §2）：原标题「标准升级序（滚动，零停机）」，但交付物料是 helm `replicas: 1` +
  `strategy: Recreate` + compose 单副本——**每次升级实际都是停机窗口**。客户
  按 runbook 排期会误判可用性承诺。已订正：标题去掉「零停机」，正文加可用性
  口径警示，并写明零停机依赖的**三件当前尚未具备的前提**（多副本编排 / 后台
  循环 leader 门 / 选主切换移交在飞会话——「改个 strategy 就有了」是错的）。
  步骤拆成 §2.1 单副本形态（当前交付物料，标明停机窗口起点）与 §2.2 多副本
  形态（自备编排时，标注前提）。验收探针同时改为 /healthz + /readyz（/health
  是深检且返回 ekit 信封，不能当验收判据）。
- **3 条告警是永不触发的空壳**（企业级 P0，docs/ALERT_RULES.md）：
  - `bianque_llm_breaker_open` 文档写漏 `_total`——实际指标是
    `bianque_llm_breaker_opens_total`（CounterVec，label=model）。改正后
    「模型熔断打开」告警从永不触发变成真能触发。
  - `bianque_audit_forward_failed_total` **指标根本不存在**（规则 no data =
    no fire）。已补点：internal/metrics 新增该 CounterVec（sink=webhook|
    syslog），internal/service/audit_svc.go 的 ForwardOnce 失败分支埋点
    （webhook / syslog 分别计）——「外发游标停摆」这个缺口告警此前无人知晓。
  - 就绪告警的**抓取配置**直抓 `/readyz`——它返回 JSON 不是 Prometheus 文本
    格式，直抓必然失败（就绪告警因而抓不到数据）。改为 blackbox_exporter 的
    正确形态（抓 blackbox 的 /probe，探针目标经 relabel 传参；/readyz 的
    200/503 正好被 http_2xx 模块表达），并写明前置依赖 blackbox_exporter。
  - 文档原注「指标补点挂账」等于把空壳合法化——已改为说明两个曾经空壳的
    修复与新增门禁。
- **两处「配了但从未生效」的配置漂移**（配置严格模式当场抓出）：
  - `etc/config-k8s.yaml` 的 `mcp.k8sgpt` 误写在 **mcp 顶层**——该位置在
    Config 结构体里不存在，每次加载都被静默丢弃，**k8sgpt 从未真正接入**。
    已移到 `mcp.servers.k8sgpt`（正确位置；server 连不上不影响平台启动——
    惰性连接）。
  - `etc/config-uiopt.yaml` 的 `alert.chain_routes` 是**批次二百零三/二百零四
    已退役功能**的残留配置（告警路由改由控制台事件源页管理 bq_alert_route，
    conf seed 形态一并撤除）。该键在结构体里早已不存在，每次加载同样被静默
    丢弃。已删并留注释说明去向。
- **Dockerfile HEALTHCHECK 口径与 compose 不一致**（deploy/compose/
  Dockerfile.runtime、Dockerfile.multi）：镜像自带 HEALTHCHECK 仍指 /health
  深检，而 compose healthcheck 已是 /readyz → 同一镜像在「compose 部署」与
  「裸 docker run」下健康状态口径不同（前者就绪、后者深检），运维无从解释。
  两者统一为 /readyz。
- **凭证测试失败根因被盲摘要压掉**（internal/service/credential_svc.go）：
  runTest 的失败原因一律走 summarize(inner)——载荷超 200 字符就退化成「4
  个字段」，运维看到一句废话还得自己翻日志。改为优先取工具返回的 reason
  字段（截断 300 字符），无 reason 字段时退回载荷摘要。实弹：坏私钥的
  「SSH 认证失败」曾被整个压掉。
- **get_dir_usage 缺挂载点维度**（tools/servers/askops/dirusage.go）：du -x
  不跨文件系统 → 独立挂载的 /data（K8s 卷/NFS/独立卷）**不进目录排行**，
  「/data 100% 却查无此目录」像采集漏报。新增 mounts_high_usage 维度（df
  全量挂载点 + 使用率 ≥80% 过滤），与目录排行同框。
- **容器目标 dmesg 跨租户泄漏**（tools/servers/askops/observe.go）：容器与
  宿主共享内核，dmesg 是**全宿主**环形缓冲，混着兄弟容器的 OOM/panic——采
  回来等于把别的租户的故障信息搬进本次诊断证据面（且这些行无法归属到目标
  容器）。容器语境整段跳过 dmesg 并**明说原因**（不是静默留空），容器内证
  据另有来源（journal_errors / var_log_recent）。
- **ssh_config 静默回落 ~/.ssh/config**（tools/sshx/config.go）：平台模式
  （BQ_SSH_CONFIG_DIR 已设）却目录为空 = 平台压根没注入 SSH 凭证，此刻回落
  读的是运维自己 ~/.ssh/config 里的另一套连接参数（采集可能打到非目标主机
  上）——此前无任何线索。回落行为保留（单机直用本服务的既有用法），改为打
  一行 warn：把静默变成可观察。

### Tests
- 变异验证（打在生产决策点上）：① 去掉 staging 门（=原 bug 形态）② 认证
  失败不再单独分类 ③ staged 字段恒 false ④ stagedHostExists 恒 true ⑤
  证据层也截断到 400（=原缺陷形态）⑥ 不落库 ⑦ title 不含节点序号——七项
  全部正确变红，恢复后全绿。
- 真实环境验证（scripts/diag-docker，真实 Linux 容器 + 真实 SSH）：12 项
  自检全 PASS——新增「凭证测试：好私钥真认证通过 / 坏私钥被拒」「目录体积
  排行带挂载点高使用率维度 / 挂载点维度实测到 /data」「容器目标跳过
  dmesg」「采集原文已落产物 / 产物内容超 400 字符（完整原文非截断）」。
- 探针门禁变异验证：Dockerfile 回涨 /health、k8s readinessProbe 改
  /health 两种形态均正确变红；首版曾把**说明性注释**里的 `:8900/health`
  判成违规（门禁假红），改为先剥注释再匹配后全绿。
- 配置严格模式变异验证 4 项全部正确变红：① 顶层不校验（原缺陷形态）② 不跳过
  自带 Unmarshaler 的类型（MCPServer 专门文案被通用版降级——**首版断言只
  查 "mcp.servers" 子串区分不出来，收紧为 "mcp.servers: 未知配置键"** 才
  钉住）③ 合法键不从结构体推导 ④ map 动态键被当未知键拒。
- DB 连接池变异验证 3 项全部正确变红：① 不传 WithConnectionPool（原缺陷形态）
  ② 参数顺序传反（idle/open 颠倒）③ validate 不拒 max_open=0。**其中 ②③ 首版
  没被抓住** —— ③的断言只查子串 "max_open_conns"，而 idle>open 分支的错误串里
  也含这个键名（变异时照样绿），收紧为精确匹配 "storage.pool.max_open_conns
  非法" 才钉住。
- license 机制变异验证 3 项全部正确变红：① 签名不覆盖 features（能力清单可被
  加白）② 过期不降级（过期 license 仍生效）③ 验签恒通过（防篡改失效）。
  **另外测试当场抓出一个真 bug**：降级分支的 `Status.Edition` 是**空串**而非
  `community`（消费方读到 "" 而不是 "community"）——已修。
- license 真实链路验证（真私钥签发 + 真文件篡改）：签发 → verify exit 0 →
  show；改 customer / features / max_instances 三种篡改**全部** verify exit 1；
  签一份已过期 license → 降级 community + 报出到期时间。
- 告警指标门禁变异验证 3 项全部正确变红：① 文档指标名改回错的（漏 _total）
  ② 表达式里引用不存在的指标 ③ 指标定义侧改名（文档侧变孤儿）。审计外发
  埋点变异验证：去掉埋点 → 计数增量 0 → 变红。

## [Phase④] - 2026-10-11 · 批次二百八十二 · OpenAI 兼容 chat/completions 流式端点（octop-harness protocols 对标）

### Added
- **POST /v1/chat/completions（独立端口 127.0.0.1:8977 缺省）**：把扁鹊专家以
  OpenAI chat 模型形态暴露，任意 OpenAI SDK/IDE 零改动可消费（Authorization:
  Bearer sk-xxx 恒时比对）。治理口径复刻批九十六 mcpserver：**缺省硬关**
  （openai_compat.enabled=false 零监听零行为；enabled 而 token 空=拒绝启动）、
  机器身份（creator=openai:server，不置目标反问/不参与配额与审批分离）、
  **policy 钉 plan**（客户端无审批面，只出方案不执行）。
- **流式投影**（internal/openaicompat，project.go 纯函数件）：reasoning_delta→
  `delta.reasoning_content`（DeepSeek 扩展字段）、text_delta/report_delta→
  `delta.content`、llm_usage 累计末帧、turn_ended 收口 `[DONE]`；Hub 订阅+DB
  回放补窗口（事件 ID 去重）+15s 心跳+终态 REST 对账兜底（Hub 慢订阅丢帧语义）；
  断连 Cancel 收口不留烧 LLM 孤儿会话。非流式=等终态返回 chat.completion
  （content=终报全文）。model 字段=专家 slug 钉住（任意别名回落意图自动路由）；
  messages 末条 user 当输入、system/前文拼进会话设定段。
- GET /v1/models 最小探活面（空清单——model 是专家 slug/别名语义，非模型目录）。

### Fixed
- ACP 桥钉专家静默失效：createSession 线格式用 `pinned_expert`，而
  CreateSessionReq json tag 是 `expert_slug`（未知字段被 BindAndValidate 静默
  忽略）——`--acp --expert` 从未生效、一律回落自动路由。字段名对齐修复。

### Tests
- openaicompat 九组：contentText 双形态（string/多模态 parts 只取 text）、消息
  拆分（末条 user=输入/前文入会话设定/无 user 兜底）、投影序（reasoning/text/
  report 分流+usage 累计末帧+turn_ended 才收口）、噪音事件忽略、鉴权恒时闸
  （无头/错 token/对 token/空 token 防御态）、端点 401、回放转换、地址缺省。
  service/scheduler/model/acp/conf 五包绿+archcheck+全仓构建。

## [Phase④] - 2026-10-11 · 批次二百八十三 · 蒸馏族辅助 LLM 调用预算闸（octop-harness 1.0.2 反面教训）

### Added
- **internal/llm.AuxBudget**：蒸馏族辅助调用每 slug 独立滑动窗口（1h，ekit
  ratelimit.KeyedLimiter+SlidingWindow 复用——勿手搓限频窗纪律在案）；覆盖
  platform/memory-distill、platform/memory-page、platform/runbook-distill 三个
  辅助档案。nil 预算=不限（免判空接收者）。此前蒸馏面只有串行锁+素材截断+单次
  3 分钟超时——**串行锁只防并发不防总量**，会话风暴/恢复环重放会让 best-effort
  的蒸馏面烧掉主对话配额（octop-harness 切推理档模型后成本失控紧急封顶的同款
  风险面）。
- **llm.aux_hourly_calls 三态**（env BQ_LLM_AUX_HOURLY_CALLS）：nil=缺省 60/时；
  显式 0=不限（启动 WARN 显性化）；>0 自定义。打满即跳过本轮（fail-soft，蒸馏
  失败本就只 WARN 不影响归档主链路；画像 failure-keeps-old 旧页保留下轮再试）。
  诊断包配置摘要透出 llm_aux_hourly_calls。

### Fixed
- MemorySvc.Distill 对 nil router 的 `s.router.Mock()` 解引用（包头条注「晋升为
  纯规则路径 router 可为 nil」语义只覆盖了 promote——预算闸测试实弹抓出）。

### Tests
- AuxBudget 三组（0/负=不限+nil 恒放行、每 slug 独立窗口打满拒、窗口滑出恢复）
  +Distill 预算拒绝路径（不触 LLM、事实卡零新增、缺省无闸）。service/llm/conf/
  scheduler 四包绿+archcheck+全仓构建。

## [Phase④] - 2026-10-11 · 批次二百七十八 · PII 价值模式脱敏（键名盲区收口，octop-harness 对标）

### Added
- **internal/pii 纯 stdlib 叶子层**（architecture policy 新模块登记，requires=[]）：
  logredact（凭据类值模式）之外补个人信息**价值面**——大陆手机号（+86/0086 前缀
  识别，两侧字母数字边界判定防误伤，13 位毫秒时间戳因尾邻数字不命中）与 18 位
  居民身份证（**四重校验**=GB/T 2260 省码白名单+出生日期合法且拒未来+顺序码非
  全零+MOD 11-2 校验码——订单号/银行卡号等长数字串几乎不可能同时通过）；打码
  保长度（手机留前 3 尾 4、身份证留前 4 尾 2），span 重叠长者优先、输出确定性。
  保守纪律对标 octop-harness PIIMiddleware：宁可漏打不可错打。
- **结构盲区收口**：RedactValue 递归下探 map[string]any / **map[string]string**
  （agentkit logredact.RedactValue 不下探的已知盲区，alert_svc redactMap 绕行
  注释在案）/ []any / []string；入参不原地改写。
- **五出口接入**：审计链 Record 第三层（永久留存+SIEM 外发面）、服务/引擎事件
  双出口（bq_event 落库+SSE 回放）、工单回写 commentBody 与 Jira 建单、告警
  回调 Summary——外发面与留存面同级收敛。
- **security.pii_value_mask 三态开关**（env BQ_PII_VALUE_MASK 双向解析——缺省开
  的项 env 净语义是 kill-switch）：nil=缺省开；显式关闭启动 WARN 显性化，
  logredact 凭据模式与审计键名脱敏不受影响（纵深其余层仍在）。诊断包配置摘要
  白名单同步透出 pii_value_mask 布尔。

### Notes
- 事件面打码的已知语义面：dialogueHistory 以 user_input 事件重建，历史轮重建
  文本为打码后形态（当轮输入原文直达 LLM 不经出口）——留存面优先于展示面。
- JSON number 形态手机号不在覆盖面（无边界可判、载荷惯例为字符串）。

### Tests
- pii 包表驱动五组（手机号 9 例/身份证 9 例含四重校验逐面反例/重叠与保长/结构
  递归+开关透传）+审计链入链断言（非敏感键名 contact/id_no 靠价值模式命中、
  map[string]string 嵌套、19 位随机串不误伤）+工单外发正文断言。service/
  scheduler/conf/pii 四包绿+archcheck+全仓构建。

## [Phase④] - 2026-10-10 · 批次二百七十六 · 企业级 P1 密钥治理（KMS 接口+rekey 轮换+剧本）

### Added
- **KMS command 型主密钥 provider**（credentials.key_command，env BQ_CREDENTIAL_KEY_COMMAND）：
  执行配置命令取 stdout 的 32 字节 hex/base64 密钥（Vault/云 KMS CLI 直对接，不引
  厂商 SDK）；argv 空白切分**直 exec 不过 sh -c**（防配置面变任意脚本入口，需管道
  包脚本文件收权限——runbook 成文）；5s 超时+密钥不回显。加载链 env → command →
  文件 → 生成（有配置而取不到=报错拒启，绝不静默生成新钥冒充旧钥——cred-rotate
  头注在案教训钉进 chain）。
- **`bianque credentials rekey` 子命令**（收编撤销 cmd/cred-rotate go-run 工具——
  部署机无 Go 工具链 markettool/migrate 同律）：覆盖**双面**=bq_credential 密文行
  （RotateMasterKey 内核既有）+ bq_setting 前缀密封行 llm.profile_key.*（新
  ResealSettingPrefix——旧工具只转前者，换钥后设置页模型密钥全废即本次收口）；
  逐行失败计数不回滚可重跑收敛；--write-key-file 顺手落新钥（0600）；空库预建
  目标表（CLI 对空库要能说话——冒烟实弹抓出 no such table 后补）。
- **docs/KEY_ROTATION_RUNBOOK.md**：来源链三型对照+KMS 示例（Vault/云 KMS）/轮换
  时机（定期+泄露应急）/标准轮换序（备份先行→rekey→切钥→滚动重启→验证）/失败
  语义（失败>0 勿切钥勿重启）/泄露应急（回查审计链+凭证本体重置）/五故障速查。

### Tests
- command provider 四面（printf 取钥一致/命令失败拒/空命令拒/非法输出拒）+加载链
  优先级（env>command）+ResealSettingPrefix 三面（新钥可解/旧钥不可解/非前缀行未
  动）。CLI 冒烟双跑（空库 0/0 收敛+0600 落钥+exit 0）。

## [Phase④] - 2026-10-10 · 批次二百七十五 · 企业级 P1 运维支持面（诊断包+告警规则包）

### Added
- **一键诊断包**（GET /api/v1/diagnostics/bundle，admin-only）：售后/支持取证单 JSON
  ——版本/hostname/go 版本/**配置摘要白名单**（脱敏红线：不整配置序列化，URL/密钥
  引用一律不进包，webhook 端点记非空布尔，批266 同律）/存储方言+八表行计数/迁移账本
  对账视图（含 orphan/不可逆态）/审计链校验分区（断链截断档直接进包一眼定性）/db 健康
  /近期错误事件 20 条（payload 截 300 字防包体爆炸）/24h 会话终态统计。导出动作本身
  入审计链（diagnostics.export——配置摘要离边界同敏感度于用户导出，批268 同律）。
- **docs/ALERT_RULES.md**：可直接落 prometheus rules 的七组 YAML（可用性/数据面/LLM
  熔断与切换风暴/意图层退化/自动化积压/审计外发停摆）+每条语义注释+抓取配置要点
  （metrics_token 与 readyz 双 job）；与 SIEM_FORWARDING §5 互补分层（资源层 vs
  语义层）；未暴露指标先落规则 no data=no fire，暴露即自动生效。
- IDL diagnostics 域（bundle 字符串直传先例）+ts-gen DomainOf 登记（新域守卫实弹：
  未登记生成器拒跑，防临时 IDL 冲进前端类型面）。

### Tests
- DiagSvc bundle 五面：分区十一件齐全/版本透传/payload 截断上限/审计链分区/导出留痕
  归因。e2e EP-24/25（分区齐全含迁移账本与审计链/diagnostics.export 入链）。

## [Phase④] - 2026-10-10 · 批次二百七十三 · 企业级 P0 挂账清偿③供应链扫描+探针分离+SIEM 对接文档

### Added
- **govulncheck 周扫描**（.gitea/workflows/security.yml，独立于 push 门禁 ci.yml）：
  每周一 03:00 UTC+手动触发——vuln DB 拉取依赖外网，阻断 push 会把网络抖动放大成
  CI 噪音；企业安全评审要的是「定期有档」。人工复核流成文（可达性评估→升版/缓解/挂账）。
- **docs/SIEM_FORWARDING.md**：webhook JSON 载荷契约+HMAC 验签样例+syslog RFC5424
  形态+CEF 映射表（act/suser/src/cs1-4/severity 建议档）+防篡改对账语义（平台 verify
  与 SIEM 留存互证/头行截断靠游标连续性）+三条 SIEM 侧告警规则建议。

### Changed
- **存活/就绪探针分离**（企业级 P0 readiness）：新增 `/healthz`（liveness 零依赖——
  DB 抖动不该重启进程，把依赖故障放大成平台故障）与 `/readyz`（readiness=db ping
  快探，依赖就绪才接流量）；`/health` 深检（含 MCP 工具面自检）语义不变留给诊断面。
  k8s helm 模板探针改指 /healthz//readyz；匿名前缀豁免+mw SkipPaths 同步补两键
  （authn 部署探针不带 JWT 不 401）。

### Tests
- e2e EP-22/23 探针断言（healthz status:ok 零依赖/readyz status:ready）。

## [Phase④] - 2026-10-10 · 批次二百七十二 · 企业级 P0 挂账清偿②角色变更即时吊销面

### Changed
- **角色真相源 DB 对账**（批267 的 claim 语义遗留收口）：authn 中间件注入的角色改为
  `Authenticator.resolveRole`——JWT role claim 只是签发时刻快照（TTL 12h），SetRole 后
  旧 token 持续吃旧角色=吊销延迟窗口。现 claim 经 `UserSvc.ResolveRole` 对账覆盖：
  **DB 行=真相源**（升/降档都即时），SetRole 成功即删缓存=本副本即刻生效、跨副本
  收敛 ≤30s（roleCacheTTL）。
- 降级语义钉死（追加一精确化）：查无此人**精确两档**——在 erased 墓名墓碑里
  （repo.AppendErasedUser 落 bq_setting 名册，删除改名前先落）=收敛 anonymous
  （删除权闭环，旧 token 即刻失效）；不在墓碑（CLI -mint 签发的运维 token 等从未有行
  身份）=按 claim fail-open（运维面不被误杀——A24 形态实弹：首版「查无此人一律
  anonymous」误杀合法 mint token）。DB 故障同 fail-open；全路径缓存含负结果。
- 对账走 detached 2s 超时+TTL 缓存（请求热路径不得被 DB 挂死；缓存命中零 DB 跳）。

### Tests
- ResolveRole 五面：同档/缓存命中（TTL 内改 DB 不生效）/SetRole 后即刻覆盖 claim
  （核心断言：claim=user 被 viewer 改写）/查无此人收敛 anonymous/roleCacheTTL 缩放
  测过期重查。auth resolveRole 四面：nil 覆盖零开销/覆盖生效/未命中保 claim/匿名不触发。
- e2e EP-9b 即时吊销实弹：SetRole 后**旧 claim token**（注册期 user 档）写闸即刻 403
  ——不再依赖重登。

## [Phase④] - 2026-10-10 · 批次二百七十一 · 企业级 P0 挂账清偿①控制台审计页+用户管理面

### Added
- **审计日志页**（设置页管理段新 tab `auditlogs`，admin-only，深链 #/settings?tab=auditlogs）：
  消费批266 bq_audit_log 哈希链面——操作者/动作前缀筛选+服务端分页（limit/offset，
  满页判有下一页——端点不回 total 不造假计数）；动作域七色 Tag（settings/auth/user/
  credential/approval/plugin/team 词表前缀即色键）；行展开=detail 美化 JSON+prev_hash/
  hash 全量（取证面）；**链校验按钮**=verify 端点直连，成功档 Alert 区分「含创世锚完整
  证明/保留清扫截断降级」两语义，断链档报首个断点 ID+原因。
- **用户管理页**（新 tab `users`，admin-only）：名册（listUsers，停用账号不回）+全局
  角色三档 Tag（管理员/用户/只读）+变更角色 Dropdown（本人行禁用镜像服务层「不可改
  自己」守卫；成功提示注明下次登录生效=批267 claim 语义）+**导出数据**（GDPR bundle
  浏览器下载，JSON 无 BOM，文件名带日期）+**删除**（Popconfirm 文案明示级联硬删/
  匿名化保留/审计豁免面不删，成功回执含行数与 anonymized_as）。
- api 层：新 `api/audit.ts`（listAuditLogs Partial 收窄空值不进 query/verifyAuditLog）
  + `api/auth.ts` 三函数（setUserRole/exportUserData/eraseUserData，wire 类型全 IDL
  生成件）。
- navIcons 两枚（FileProtectOutlined 审计链/SolutionOutlined 用户）；routes.ts 注册表
  +SettingsView ASSET_PANES+App 页面映射三处登记（键纯小写字母守 useSettingsTab 正则）。

### Fixed
- **viewer 档 UI 收敛**（批267 前端遗留）：authStore.roleOf 把 role=viewer 折成
  anonymous——只读账户登录后控制台全空。修为 UI 档收敛 user（读面菜单同权；写闸
  403 在服务端单源，前端不重复建模第四态）。

### Tests
- AuditLogsView 两面（行渲染含资源 type:id 拼接/链校验按钮流→完整证明 Alert 文案）；
  UsersView 两面（三档角色标签/本人行禁用+入口计数——antd 双字 CJK 按钮插空格坑
  正则容差，批187 在案）。web 505/505+tsc 0+console-build/go build 成对。

## [Phase④] - 2026-10-10 · 批次二百六十九 · 企业级 P0 ④版本化迁移（账本+CLI+回滚剧本）

### Added
- **迁移框架**（internal/repo/migrate.go）：bq_schema_migrations 版本账本
  （version 主键/name/checksum=sha256(version|name)/applied_at）+ 编号注册表
  （Version 严格递增 init 自检钉死；Up 必须幂等可重入；Down nil=不可逆明示）。
  与 AutoMigrate 分工纪律：AutoMigrate 恒为基线 v0（模型即 schema 单源不破），
  框架只承载基线表达不了的 DDL/数据修订。每笔迁移单事务（Up+账本同落，半途失败
  整体回滚无「跑了没记账」悬空态）；PG 会话级咨询锁串行化多副本并发首启（释放锁
  用独立 ctx——调用方 ctx 已取消也必须放，否则持锁连接归还池后续全阻塞）。
  checksum 漂移（注册表已应用条目被改名/换序）=启动 ERROR 拒猜拒静默重跑；
  孤儿账本行（注册表被裁剪）status 标 orphan 显形。
- **首笔迁移 0001**：收编原 dropLegacyColumns（pending_input 退役列探测式 DROP，
  双方言分支原语义）——框架上线即有真实住户，存量库（列已删）重跑无害。
- **`bianque migrate` CLI**（status|up|down [-to N]，argv[1] 子命令位 markettool
  同款先例；部署机无 Go 工具链随主二进制分发）：status=账本×注册表对账视图
  （pending/applied/irreversible/orphan）；up=全量 Migrate 幂等；down=逐笔回退
  （不可逆条目报错指路备份还原）。CLI 对全新空库预建账本表——检修工具对空库
  要能说话（冒烟实测抓出 no such table 后补）。
- **docs/UPGRADE_ROLLBACK_RUNBOOK.md**：滚动升级序（备份→status 预检→逐副本换→
  终验含 audit verify）；**向后兼容铁律**（迁移 N 兼容 N-1 二进制在跑——滚动窗
  成立前提；破坏性 DDL 两阶段=停写双写→全量升级→下版删列）；回滚决策树三分支
  （仅代码 bug 直接回退二进制/Down 非 nil 走 migrate down/不可逆只能备份还原；
  半新半旧写花=停全副本统一还原禁止混跑续写）；故障速查五行+新增迁移清单四步。

### Tests
- 账本落账/重跑不重复/0001 真实删列+幂等/checksum 篡改拒启/down 可逆假条目
  （Down 被调+账本行删）与不可逆明示/status 对账含孤儿。CLI 冒烟三连（空库
  status=pending/up 落账/down 拒不可逆 exit 1）。

## [Phase④] - 2026-10-10 · 批次二百六十八 · 企业级 P0 ③数据生命周期（GDPR 权利面+备份 DR runbook）

### Added
- **数据主体导出**（GET /api/v1/users/:username/export，admin 或本人双档守卫）：
  JSON bundle 全量个人数据面——user 概要（不含口令哈希）/sessions/events 级联/
  feedback/im_bindings/attachments 元数据（磁盘路径 json:"-" 不外露）/access_log/
  quota/team_memberships/user 档凭证（PayloadEnc 双保险清空）/会话衍生记忆原子。
  导出动作本身入审计链（user.export——全量个人数据出平台边界必须可追责）。
- **数据主体删除**（POST /api/v1/users/:username/erase，admin-only 双防线）：会话族
  级联硬删（事件按会话 ID 400 分块，PruneOldEvents 同款防长事务纪律）+按人键面
  八表清除+附件磁盘文件 best-effort（闭包 run.go 装配，先取路径后删行）；user 行
  **匿名化保留**（erased-<id>+口令不可登录哨兵+清 OIDC+置停用——审计 actor 可追溯
  不指向真人）；最后一个 admin 不可删（与 SetRole 降级守卫同律）。**豁免面**=
  audit_log 不删（哈希链挖行=断链，删除权不得击穿防篡改面）+approval 决策不删
  （安全追责）+team/global 凭证不随人走（共享资产）——Art.17(3)(b) 语义成文。
- **docs/BACKUP_DR_RUNBOOK.md**：备份对象按丢失代价排序（credentials.key 最高优先
  ——丢了凭证全废）；sqlite VACUUM INTO 热备/PG pg_dump+WAL 归档 PITR；多副本恢复
  须停全部副本（单副本指旧库=写分裂真相源）；RPO/RTO 三档+季度恢复演练步骤；
  保留策略总表五行单源（event 30d/access_log 30d/audit_log 永/webhook_event 7d/
  unbound 附件 24h）；事故速查表（含 verify 断链先核 retention 降级语义）。
- 归属键事实单源成文（repo_userdata.go 头注）：creator/identity/username/
  source_session_id 四族键位+豁免面论证。

### Tests
- repo：导出分组齐全+口令哈希不出现+他人数据零波及；删除回执逐表计数+匿名化四要素
  +audit 豁免行原样+二次删除报不存在。service：export 三档守卫（本人/admin/他人拒）
  +erase 非 admin 拒+最后 admin 保护+附件闭包被调+双动作审计留痕。

## [Phase④] - 2026-10-10 · 批次二百六十七 · 企业级 P0 ②RBAC（权限矩阵单源+viewer 只读档+SetRole）

### Added
- **internal/auth/rbac.go 全局角色权限矩阵单源**：四档 admin|user|viewer|anonymous ×
  八能力（session.write/approval.decide/settings.write/credential.write/team.manage/
  user.manage/plugin.manage/audit.read），缺省拒绝；与团队维度角色（owner|admin|member，
  TeamSvc 单源）正交分层——全局 viewer 即使身为团队长也不可写。钉测锁死单调性
  （admin ⊇ user ⊇ viewer）+viewer 空集+PermissionsOf 副本防污染。
- **viewer 只读档**：roleOf 词表收编；LoggedIn() 含 viewer（读面与 user 同权：团队可见性/
  凭证列表/配额语义不变）；写面单点闸=run_http 中间件 viewerWriteBlocked 纯谓词
  （角色×方法×豁免表，GET/HEAD/OPTIONS 放行，豁免仅 login/password/oidc 身份流程——
  否则 viewer token 过期即永久锁死；归一匹配防 login-device 类前缀碰撞，auth 中间件同款纪律）。
  50+ 写端点不逐个埋点；anonymous 不经本闸（匿名提问=isolation 既有产品语义）。
- **SetRole 全局角色变更端点**（POST /api/v1/users/:username/role，admin-only，
  thrift+idl/ts-gen 成对）：守卫链=词表（anonymous 不可指派）→目标存在→不可改自己
  （防自降/自锁）→最后一个未停用 admin 不可降级（平台失管恢复成本远高于单点风险）；
  成功即审计留痕 user.role.set（批266 哈希链）。生效时点=下次签发 token（存量 JWT
  role claim 随 TTL 过期——与平台既有 claim 语义一致，即时吊销面挂账）。

### Tests
- rbac 矩阵钉测四件（单调/缺省拒绝/词表/roleOf viewer）；SetRole 守卫链全程+双 admin
  降级放行+审计三条留痕归因；viewerWriteBlocked 谓词 15 例（含前缀碰撞与角色旁路）。

## [Phase④] - 2026-10-10 · 批次二百六十六 · 企业级 P0 ①审计面（防篡改哈希链+SIEM 外发）

### Added
- **bq_audit_log 管理操作审计面**：与 bq_access_log（HTTP 行为面 30 天）/bq_event（运行过程面
  可清扫）互补的第三面——只收「谁在何时对什么管理资源做了什么」。防篡改哈希链
  （Hash=sha256(PrevHash+canonical)，创世锚 64 零；PG 咨询锁串行化多副本追加，sqlite 事务
  单写者），append-only，缺省永保留；retention_days>0 清扫截断链头时链校验自动降级锚定档。
  canonical 单源 AuditCanonical（写读同源钉测）；Ts 归一 UTC+微秒截断保双方言复算一致；
  Detail 用 text 列非 jsonb（PG jsonb 规范化会假断链）。
- **AuditSvc 七域埋点**：设置三组（治理/LLM/模型策略——此前零留痕，URL 三键只记非空布尔防
  webhook token 二次泄漏）、身份面（登录成败含原因枚举/OIDC/注册/改密/邀请码创建与作废，
  邀请码只记前 6 位）、凭证（五写面+使用面，字段值绝不入链只记字段名）、审批 settle 单点
  （决策/超时/取消全收口）、插件装卸/升级/启停（含 core→market 接管标记）、团队治理全链
  （建/改/删/成员增删/角色变更/所有权转让/OIDC 同步归因 oidc-sync）。脱敏双层=logredact 值
  模式+敏感键名递归打码（map 裸值 {"password":…} 形态 logredact 打不到，审计链永久留存须更严）。
- **SIEM 外发通道**：webhook（JSON 批 {"events":[…]}+HMAC-SHA256 签名头 X-Bianque-Signature）
  /syslog RFC5424（facility 10 security/authorization，PRI 86，msg=同构 JSON）；游标落
  bq_setting（audit.forward.cursor）多副本共享重启续传；at-least-once 失败不推进（SIEM 按 id
  去重，载荷带链哈希可自证同一事件）；出站过 netguard SSRF 守卫（notifier 同款）。
- **端点**（admin-only，thrift+ts 生成成对）：GET /api/v1/audit-log（actor/action_prefix/时间窗
  过滤分页）+ GET /api/v1/audit-log/verify（链校验；genesis_anchored 透出完整证明/截断降级语义）。
- **audit 配置段**：enable 三态缺省开（AuditOn）/retention_days（0=永保留，负数 validate 拒启）
  /forward{poll_seconds=10,batch_size=200,webhook_url,webhook_secret,syslog_addr,syslog_network}
  + BQ_AUDIT_WEBHOOK_URL/SECRET、BQ_AUDIT_SYSLOG_ADDR env 覆盖；background 挂 audit-forward/
  audit-prune 两 job。
- 设计档 docs/superpowers/specs/2026-10-10-enterprise-p0-design.md（企业级 P0 四件套共享单源，
  含勘探修正：bq_event 保留清扫已存在/团队角色已细化两笔与评估原文的出入）。

### Tests
- repo 链八面：追加衔接/创世锚/篡改显形/删行断裂定位后继/锚行已删降级自洽/游标取批/时间窗
  清扫/过滤组合；service 四面：双层脱敏断言明文不入链/nil 接收者全方法 no-op/HMAC 签名可复验
  +批序+游标落库不重发/sink 5xx 游标不推进。

## [Phase④] - 2026-10-09 · 批次二百四十九 · 语义面装配瞬态重试+治理路径 gauge 补齐

### Added
- **setSemanticFaceRetry**：boot 与治理热更两路共用的装配退避重试——TEI 瞬断（EOF/拒连/超时）
  2s/4s×3 自愈（10-09 实弹：并行重启 TEI 撞 boot 致层静默关闭，本可自愈但当时无重试）；
  永久错误（413 超长/条数/维度不符）单次即返不拖启动。
- **gauge 口径补全**：applySemanticGov 此前不写 `bianque_intent_semantic_state`（gauge 只反映
  boot 终值、热更失败静默）——现 off/failed/uncalibrated/ok 四态与 boot 同语义齐落。

### Tests
- 重试三态（瞬态→成功/永久单返/耗尽上抛含退避节奏断言）+ 瞬态判定器 7 例；root 包绿。

## [Phase④] - 2026-10-09 · 批次二百四十八 · e2e A97 覆写断言时序根治

### Fixed
- **A97 显式 input 覆写断言假红根治**：二四六追加一仅放宽 admitted/consumed 两态，未覆盖
  「行未落库/仍 queued」窗口（8986 全量窗实弹：终态 consumed、content 正确的行在断言时刻
  查空）。改 content-first 重试轮询（状态优先级 admitted>consumed>其他，空则 2s×5），
  验证点回归 content 语义本身、摘除瞬态状态依赖。复跑 8986 **693/0 大满贯**（A97 段 ✅）。

## [Phase④] - 2026-10-09 · 批次二百四十七 · oo-devops 条目加富（实验诚实收口：混淆降、接管率不动）

### Added
- **oo-devops 1.2.0**（hub 1a628ec 已推）：19 条 route_desc 差异化重写——librarian 六胞胎拆共用
  模板各补本域话题词、kafka/rabbitmq·mysql-ops/mysql-dba·postgresql/mongodb/redis·docker/harbor·
  es/nginx·prometheus/zabbix 补产品专属症状词与「走某某专家」边界句；route_keywords/symptoms/prompt
  零触碰。validator 0 error、index-gen/README 版本行同步。

### 实验结论（数据入档）
- 215 热同步重启后 boot 实证：自混淆审计 **749→721 对**、语义面 gauge=ok。
- **校准对拍前后逐档全等**（4/27@0.60、零误接管不变）：golden 未命中主体是「链/平台 vs 域专家」
  之争与 bge-small-zh 判别天花板，与产品家族对无交——**裁决保留 1.2.0（混淆降+LLM 候选面
  边界更清晰，零副作用），停止投机堆词**；真杠杆定档=症状样例句入 desc（few-shot 形态）或
  更强嵌入模型（宿主内存约束在案）。

### 坑注
- seed-sync --apply 会把并行会话 hub 侧 os-basics 未同步漂移卷进 seed（越界 4 文件当场还原）——
  seed-sync 后逐文件对账 diff 归属再提交。

## [Phase④] - 2026-10-08 · 批次二百三十八 · markettool 机器可读面收尾修复+意图语义态仪表盘

> 本节合并记同日两笔：易用性批三主体（list 子命令/五面 --json/seed-sync hub 自动识别，
> 并行会话 66baba3 先行提交）与本批收尾修复（二百三十八）。

### Added
- **`bq-markettool list` 已装包速览**：一行一包（名称/来源/版本/启停/专家数/血缘/漂移），
  「这台机器装了啥」不必跑 outdated 全量比对。两面与 outdated 同口径：--api 读插件登记面
  （禁用态/dir_present 目录漂移/derived_stale 血缘 staleness 全在）、--dest 现读落盘目录
  （pack.yaml 版本+provenance 血缘，不冒充登记态）；--api/--dest 皆缺省自动探测本机实例
  （对齐 install 缺省链）。
- **五个子命令 --json 机器可读面**（search/info/experts/outdated/list）：root 带 schema
  版本（字段增补不改义、破坏性改动才升位）、--json 模式人类提示全静默、数组字段经 notNil
  不吐 null——脚本与智能体消费面（平台内知识装载/巡检处方同吃此面）。
- **seed-sync --hub 缺省自动识别**：flag > BQMT_HUB_DIR > 当前目录 packs/ > 同级
  ../bianque-hub（两仓并排维护者布局）；识别提示走 stderr 不占 stdout。
- **意图语义装配态 gauge** `bianque_intent_semantic_state`（state=ok|failed|uncalibrated|off
  四态互斥恒一为 1）：215 实弹「新条目超 TEI 上限致 boot 装配与治理热更双失败、语义层静默
  关闭数日仅 WARN 无告警」补 Prometheus 可告警面（state{failed}=1 直连值班）；off 态在
  buildIntentRouter else 分支显式落态，与「无指标/旧二进制」可分辨。

### Fixed
- list --json 缺省主推路径（自动探测/BQMT_API 常设）目标提示混入 stdout 污染机器面
  （对照 outdated 先例静默；原契约测试只压显式 --api/--dest 恰好静默的两态，FromEnv
  纯度测试补钉）。
- info --json 面丢扫描警告：notes 字段透出，机器消费方不丢信号。
- listFromDest/outdatedFromDest 坏包目录（清单残缺/.bak 备份形态）硬失败拖垮整表 →
  skip+note 行级降级。

### Tests
- markettool：list 两面 --json 契约（API/dest/位置参拒绝/空目录 plugins 非 null/坏包
  skip+note/FromEnv announce 静默）、search/info/experts/outdated --json 契约、
  resolveHubDir 四级识别、seed-sync 无 hub 指路拦下。

## [Phase④] - 2026-10-08 · 批次二百三十四 · 知识库控制台行业对标升级（文档管理面+状态显形+召回测试增强）

### Added
- **知识文档管理面**（对标 Dify/FastGPT/RAGFlow——行业知识库页第一公民是文档为中心
  的管理面，此前本页只有检索一个功能）：`GET /api/v1/knowledge/docs` 全量清单
  （路径/来源 cases|manual/组键单源 internal/kbgroup/大小/updated_at 降序）、
  `GET /api/v1/knowledge/doc` 内容+切块只读预览（agentkit v0.14.2 ChunkPreview——
  与索引侧 chunkMarkdown 同一状态机，预览与实际索引不分叉）、`POST /api/v1/knowledge/doc`
  新建（文件名消毒取 base+.md 补后缀；milvus 形态 IndexFiles 单文件增量+词料路重建、
  纯 local 全量 Rescan 毫秒级；同名 409）、`POST /api/v1/knowledge/doc/delete` 删除
  （POST 带 body 对齐 credentials/delete 先例；milvus DeleteFile 定点+LocalRescan
  单路重建——不走全量 Rescan，hybrid 全量重索引 22min 实测删除面不需要）。
- **agentkit v0.14.4 Local 检索 Score 回填**：topKChunks 排序后丢分值，Chunk.Score
  恒 0——控制台分值列/工具面展示全空（真机视检抓出）。
- **状态显形面** `GET /api/v1/knowledge/status`：backend（local|hybrid|milvus|disabled）/
  embedding 模型与维度/语料构成（总数/案例/手册）/知识组数/飞轮同组上限。控制台状态条
  同步落地，替代硬编码「TF-IDF 检索」失实文案（生产 rag.backend=milvus hybrid 在案）。
- **检索命中 heading 出处**：KnowledgeHitView 增 heading 字段（命中块所属章节标题），
  控制台命中列表徽标注明出处；topK 前端可调（8/16/32）+分值口径提示（hybrid=RRF
  融合分，跨后端不可横比）。

### Security
- 写面 requireAdmin（对齐 credentials 治理面）+ blockedShareReader；寻址端点防穿越：
  `..` 段先于 path.Clean 判（Clean 会把 `../x.md` 折叠成根内 x.md——不逃逸但静默换位，
  删除面拒绝静默换位）+markdown 后缀白名单+Join 后前缀双校验。

### Tests
- agentkit ChunkPreview 单测（块数/标题归属/空输入）；handler 四纯函数测试
  （safeKnowledgeDocPath 穿越/后缀、sanitizeKnowledgeDocName、listKnowledgeDocs
  来源与组键、切块预览标注）；KnowledgeView 组件测试 5/5（状态显形/heading 出处/
  未启用降级/来源徽标+匿名无写面/admin 写面+切块抽屉；mockResolvedValue 渗漏教训在案
  ——clearAllMocks 不还原覆写，文档管理用例显式重设）；e2e K2b 新段六断言
  （status/docs/doc/create/穿越拒绝/delete）。

## [Phase④] - 2026-10-08 · 批次二百三十 · 语义路由层查询侧 instruction 前缀+独立 embedding 覆盖段

### Added
- **`intent.semantic.query_instruction`**（批次二百三十）：查询侧 instruction 前缀——
  指令感知 embedding 模型（Qwen3-Embedding 类）官方用法=query 侧带任务指令、条目侧
  不带。2026-10-04 实测 Qwen3 raw 模式 2/21 vs bge 3/21 无增益的根因即非官方用法，
  本批是解锁件。前缀只作用于判定时输入向量化，条目预计算/词面/LLM 面零触碰；空=不加
  （bge 类非指令模型须保持空，前缀稀释原始语义）。
- **`intent.semantic.embedding` 覆盖段**（base_url/api_key_env/model/dim）：语义路由层
  独立 embedding 端点，与 rag.embedding 三主（知识索引/记忆检索共用）解耦——语义路由
  换模型侧车不再连动知识索引重索引。配置不全回落 rag.embedding（三主共用维持现状）。
- **bq-routecheck -semantic-instruction**：校准旗标（覆盖>conf，与生产判定同源）；
  semConf 同解析序（语义覆盖段优先回落三主），校准报告头显形 instruction。

### Changed
- SetSemanticFace / ApplySemanticFace 三参化（embedder, minScore, queryInstruction）——
  boot/治理热更/reload 重放三路同参，热更路径携带 instruction（applySemanticGov）。

### Tests
- semantic_test 增前缀断言用例：条目侧不带/查询侧带/空 instr 裸原文三面（stub 增
  lastInputs 捕获）；scheduler/conf/root 三包绿；全仓 SetSemanticFace 六处调用点同更；
  vet/gofmt/archcheck 过。

## [Phase④] - 2026-10-08 · 批次二百二十八 · RAG 全面评估+知识组去重双面（对拍裁决）

### Added
- **cmd/bq-ragbench 对拍基准工具**：sparse（TF-IDF）/dense（Milvus IVF_FLAT）/hybrid
  （RRF）三方法全走生产代码路径（agentkit NewLocal/NewMilvusStore/NewHybrid），双查询
  族（标题探针=词面上界 + LLM 改写症状问句）+组级判定（同输入多案例归档是语料常态，
  召回同组任一案例=等价命中）。215 实机 sample=400 裁决数据：索引 19.9s/文件（全量
  外推 12h/次启动重索引）、TEI 413 超长拒绝实锤（540~1680 tokens，采样失败率 1.8%）、
  标题族三方法 hit@5 打平（sparse 23.5% ≈ dense 24.5%）=向量路零增益。
- **internal/kbgroup 组键单源包**（policy 入册叶子模块）：组键=案例标题行全角冒号后
  用户输入段（去空白+小写规范化）——写入侧饱和闸与存量清理工具共用键语义。
- **知识飞轮组饱和闸**（`knowledge.flywheel_group_cap`，*int：nil=缺省 5 / 显式 0=
  关闭）：同用户输入归档超上限跳过写盘。check/take 分离（写盘失败不计数）；进程内
  计数缓存惰性构建，手工删档只会多拦不会漏档；启动 INFO 亮明（缺省激活显性化纪律）。
- **读出侧组内去重**（run_knowledge.go groupDedupKB）：包装三后端统一生效，topK×3
  超采样后组内保首个恢复结果多样性；AsTool 经 agentkit v0.14.1 NewSearchTool 导出缝
  重建工具面（直透内层会绕过包装检索语义）。
- **cmd/bq-kbclean --dedupe**：知识组存量压缩（组内 mtime 降序留新，缺省 keep=3，
  dry-run 缺省；复用 milvusPurge 定点删向量面）。
- **docs/RAG_ASSESSMENT_20261008.md** 全面评估：现状架构/生产实态/行业对标（2025 末
  -2026 检索管线收敛形态）/对拍结果与解读/建议路线（P0 清淤已落、P0-b 向量开闸前置、
  P1 rerank+语义层 instruction 前缀、P2 chunk 富化）。

### 评估结论（决策面）
- **215 语料 4441 份中 4319 份（97%）是 mock 时代残留**（9 月共享目录时代测试落下的，
  其中 2224 份带显式 mock 标记可由存量 bq-kbclean 直接识别），真实案例仅 125 份/105
  组（10 月）——**P0 的真身是语料清淤，不是检索器升级**：对拍实证连「查询=文档原文」
  的词面上界场景三方法都只有 ~24% hit@5（区分性信号被样板正文淹没），任何检索器升级
  都在给垃圾做精排。
- 向量路（Milvus）开闸当前不成立：零检索增益 + 12h/次索引成本 + TEI auto_truncate
  前置修复 + 常驻内存。清淤后真实知识组增长到词面检索不够用时，按 P0-b 前置修复后
  重新对拍裁决。
- 存量清淤执行序挂运维拍板：bq-kbclean（mock 标记）→ --dedupe（组内重复）→ 09xx
  日期启发清剩余 ~2000 份（dry-run 先行）。

### Tests
- kbgroup 键提取/规范化 6 例；组饱和闸 3 例（存量计数/cap=0 恒放行/目录缺失与非案例
  格式容忍）；groupDedupKB 集成例（同组三份挤占 topK→去重后跨组，含裸 Local 对照防
  永真）；全量 `go test ./...` 绿（CGO_ENABLED=0）+ vet/gofmt/archcheck 过。
- 工具缺陷在册两枚（首跑实弹抓出、已修）：qcase 无 json tag 改写缓存序列化空壳
  （复载后整族退化空查询——改写族首跑数据作废，标题族 n=200 内存查询有效）；
  deepseek-v4.1-flash 推理模型 reasoning token 计入 max_tokens 致 1024 档 68/100
  空产出（升 2048）。改写族复测挂账至清淤后干净语料。

## [Phase④] - 2026-10-08 · 批次二百二十五 · 目标确认闸域感知豁免（target_scope 声明制）

### Added
- **agent.yaml 新增可选声明 `target_scope: none`**（AgentDef.TargetScope，NewRegistry
  校验唯一合法值）：声明「本专家不需要主机/集群诊断目标」（CI/外部系统域，工作对象是
  凭证实例/API 面）。缺省空=现行为（需要目标锚点，悬空即反问），零存量影响。
- **目标确认反问闸域感知豁免**（scheduler/maybeTargetClarify）：人工钉 none-scope
  专家建会话 → 免「本机/远程主机/K8s」三选一反问，清待确认位（host/cluster 保持创建
  空值）并本轮直派钉的专家（Source=pin，仿集群分支的直派覆盖语义）；repairCue 改派
  workflow/heal-plan 的修复交接不覆写（出域语义维持）。webhook 机器身份会话创建面
  本就豁免，此改动只影响人工入口。
- **多轮目标迁移守卫**（maybeTargetMigrate）：none-scope 钉会话不迁目标——CI 会话
  文本天然引用 IP/主机名（流水线跑在哪台机器），迁移会给会话安上假目标锚点。

### Fixed
- **215 实弹 sess-1008-kedd4cnp 两缺陷**：①人工钉 om-gitlab-ci-analyst（CI 失败深诊）
  被目标反问闸拦下（三选一与 CI 场景语义错配，entry=query 也躲不开）——本批根修；
  ②反问恢复注入后落 fault-diagnosis 主机链错域全套工作流+真审批单（54 LLM/72 万
  tokens，已 cancel）——随①消失（此类会话不再进反问态，钉的专家首轮即接管）。
- 消费侧：bianque-hub-inner om-gitlab-ci 0.1.3 专家 agent.yaml 声明
  `target_scope: none`（0.1.2 已被并行会话 prompt 呈现规范 400dc1f 占用，顺延）。

### Tests
- registry：target_scope 校验三态（none 入册/未知值启动失败/空缺省）。
- scheduler：TestMaybeTargetClarifyNoneScopePin 四面（免反问直派+落库清位/heal-plan
  交接不覆写/非 none-scope 照旧反问/迁移守卫）。

## [Phase④] - 2026-10-07 · 批次二百一十八 · 多轮结论驻留+处置词面+报告协议措辞

### Fixed
- **多轮会话「一输入上一轮结论就没」（sess-1007-fqw8ks8r 实弹两层归因）**：
  - `HistoryReportsButton` 顶层判定死过滤修复——旧 `(depth??0)===0` 与引擎深度约定
    （1=顶层/2=子步、全仓无人建 depth=0）错位恒假，历史报告抽屉自一批五十 B 落地起
    从未对真实会话显形；改 `!parent_step_id` 判定。
  - **round-report 节点**：`buildTimeline` 为每个有报告的顶层完结环节在其 step 项（含
    子环节块）后插入本轮结论卡（PlanReportView 渲染 `steps[].report` 协议 JSON）——
    `session_created` 作废尾卡后上一轮结论常驻轮组，不再「一输入结论就没」；终态会话
    最新轮由尾部 report 项覆盖不重复出卡；插入点跳过直属子环节块，
    `mergeGeneralistShells` 母子紧邻前提不破坏（二百一十五双同貌卡不回归）。
  - `sessionStore` `session_created` 注释与新语义对齐（单例 report=尾卡，历史归节点）。

### Changed
- **处置词面补数据销毁族**（`_shared/hard_rules.yaml`，词面唯一维护点）：
  「删除/卸载/下线/清空」确定性命中 fault-diagnosis 处置轨——实弹「你来删除harbor
  相关的所有docker」hard 层 hit=false 走 LLM stay 粘在诊断专家；问句构式与完成态
  叙述全量排除，停止/重启类高频诊断词从严不收。
- **防线段报告协议措辞**（`runner/assemble.go` defensePrompt）：conclusion 单条字符串
  单层编号（勿叠写「1. 1【…】」，sess-1007 实弹双编号是模型自叠加非渲染器）、
  executed_steps 须为工具/环节 slug 不填命令原文（report_validated 非 slug 告警收敛）。

### 验证
vitest：timeline 55/55（+4 round-report 用例）+sessionStore 17/17+HistoryReportsButton
3 新测；tsc 0 错+eslint 触及面净。Go：runner/agents/protocol/scheduler 四包绿
（CGO_ENABLED=0）+vet/gofmt/archcheck 过+console-build/go build 成对。web 全量 8 红
经同负载分批复跑全绿定性=负载假红非本批（隔离与同负载形态双证）。e2e 与 215 发版挂账
随下窗；部署注记：hard_rules.yaml 属运行时词面，上 215 须同步 experts/_shared/ 同名件。

## [Phase④] - 2026-10-07 · 批次二百一十七追加一 · answer 档二期收编（引导话术+P5 websearch）

### Added
- **guidanceReport 单点设 answer 档**（`flows_helpers.go` 构造器）：意图消歧/链不存在/
  链已停用/P5 自答共用构造器，一处设档全调用位生效——引导话术是回答不是诊断，
  直答大纲收口（symptom 元数据占位不再显形）。
- **P5 websearch 调用位设档**（`scheduler.go` TargetSelf 分支）：检索调研产物落 answer
  档；设档在调用位不在 `simpleAgentFlow` 流内——该流是通用直派面（ask-ops 等带真实
  采集的运维专家共用，:427），其报告保持诊断大纲。

### 验证
guidanceReport 构造/渲染形态内测 + P5 概念题流级断言（「什么是TCP协议」→引导降级
路径终报 answer 档落库）两新测；全量 go test 绿（CGO_ENABLED=0）+archcheck 过；
e2e 8989 全量 675/0 大满贯。

## [Phase④] - 2026-10-07 · 批次二百一十七 · 报告双形态档（通用轨直答大纲）

### Added
- **protocol.Report 加 Profile 形态档**（同底座分形态，不分格式链路）：`diagnosis`=诊断
  大纲（现役缺省，零值同义，存量 FinalReportJSON 零漂移）；`answer`=通用轨直答大纲。
  引擎侧确定性填写（LLM 输出协议不含本字段，防线段不收），随 FinalReportJSON 落库——
  handler 受众投影（`?view=summary` 服务端重渲染）自动按档分支；IM/工单/告警/runbook/
  记忆蒸馏/反馈六消费面共用一份 FinalReport 原文，零分支零改动。
- **renderAnswerView 直答大纲**（`report_render.go` 渲染分支单点）：结论先行→证据要点
  （与诊断档共用 `writeEvidenceBlock`，标题字面一致=前端证据折叠 `splitEvidenceSection`
  零改动）→建议与下一步（诊断档的 action 门在此不适用：有 steps 即渲染——通用顾问
  prompt 钉死 `action=none`，评估建议的分步改法此前根本到不了建议段）→拍板点
  （`needs_followup` 在评估口径承接的正是拍板点清单，正名渲染；summary 档全量保留，
  管理层/通知面的决策核心）。不渲染诊断专属面：现象占位（「检测对象：无」）/影响范围/
  风险回退/合议/「未决项与置信度」空壳段（该段此前连空 confidence 行都恒渲染）；
  尾注置信度/小结只列非空。
- **generalistFlow 三返回点确定性设 answer 档**：追问直答/三棱镜综合（GE2 迭代续轮
  覆盖后的最终版一并落档）/聚合降级收口；通用→治理交接（generalistHandoff）显式除外
  ——finalizeWithPlan 终报体取自 plan（新 LLM 产物，诊断大纲），底稿只并证据/足迹，
  换轨即换格式。

### 验证
protocol 五新测（直答大纲 full/sparse/summary、零值与显式 diagnosis 逐字节一致、
Profile JSON 往返保真）+generalist 流集成断言 answer 档落库；全量 go test 绿
（CGO_ENABLED=0）+archcheck/vet/gofmt 干净；e2e 8988 全量 675/0 大满贯（EM/GE 段
只断言环节与终态，零触碰）。

## [Phase④] - 2026-10-07 · 批次二百一十五 · 会话时间线续跑语义三修+取消路径环节行防残留

### Fixed
- **取消路径环节行滞留 running**（sess-1007-xc3h88ps 实弹：用户取消后母环节行永久
  `running`，与已发布的 `step_finished=succeeded` 事件矛盾）：中断路径 `runAgentStep`
  返回占位报告 `err=nil`，流程照常走 `finalizeStepReport` 收口——但编排 ctx 已取消，
  `TransitionStep`/`SetStepReport` 用原 ctx 直接 GORM 0 行静默（steps.go:222 环节终态
  wctx 同款防御的漏网点）。`finalizeStepReport` 补 wctx 防御（ctx 死换 detached，存活
  保持原 ctx 不弃取消传播）；`finalizeCancelled` 兜底 `FailRunningSteps` 收敛未知路径
  残留（已终态行不改写）。Go 两测守门（死 ctx 收口仍迁移/兜底只收 running 不碰终态）。
- **续跑复活冒充会话起点**：取消后注入输入的续跑（伪 cancelled→created，新 case 同
  session）会再发 `session_created`，时间线出现第二个「会话起点」自相矛盾——非首个
  渲染「续跑起点」正名。
- **通用轨流程壳平铺误导**：`generalistFlow` 母环节（顾问追问，零观测零用量的报告
  载体）与干活子环节（追问直答，depth≥2 同 slug）平铺成两张同貌卡，读作派了两个
  顾问——壳项合并进紧邻子卡（置信度/证据数随迁）；仅合单子环节，三棱镜扇出组自带
  标题不动，parent_step_id 不匹配不合并。
- **用户取消场景「报告违约」措辞软化**：`interrupted` 载荷渲染「环节中断（原因）：
  本轮以占位报告收尾，无实际产出」并降弱提示档；协议违约保持原话术原档。

### 验证
vitest 51/51（+4）+web 全量 390/390+tsc/eslint 干净；Go 两测+scheduler 包全绿；全量
go test 除 internal/agents seed 计数红外全绿（本批暂存后仍红=并行在途归属实证）；
成对构建+archcheck 过。

## [Phase④] - 2026-10-07 · 批次二百一十四 · 审批 IM 推送扫描兜底+未决催办

### Added
- **审批创建卡片扫描兜底+未决催办二合一**（sess-1007-ac3vayks 十九分钟无卡实弹：审批
  推送代码全链在产但 215 `notify.url` 空=静默不发，暴露实时 fire-and-forget 推送的
  双重静默面——send 失败仅日志不重试，审批人漏看则直到超时 deny 才有下一张卡）：
  `ApprovalSvc.SweepUnnotifiedRequests` 2min 一扫，对「创建事件未落 `notified_at`
  标记且 pending 超 10min」的审批单补推一次（缺省 30min 超时的 1/3 位点，每单至多
  两卡）；已决策/过期/取消单不推只落标记收敛扫描集；未过阈值不标记（留待下轮催办）。
  幂等锚点=事件级 `notified_at`（同 identity-watch 兜底模式，repo 新增
  `ListUnnotifiedApprovalRequests`——字面量类型过滤，repo 不上溯 engine）。
- 幂等语义取抢先手（与 notifyOutcome 同一取舍）：标记在推送调用之后落库，崩溃窗口
  宁可重推一次不可标记先行漏推。

### 验证
新增三测（过阈值补推一次即标记+重复扫描幂等/未过阈值不推不标记/已决策不推只收敛）
全绿+race 干净；service/repo 全包回归过；CGO_ENABLED=0 全量 build+vet+archcheck 过。
同批 215 生产卫生：`notify.base_url` 死链热修（http://bianque.me→
https://bianque.kylin.me，settings API 热生效+文件基座备份修改）——该值兼 MCP/凭证
OAuth 回调 RedirectURI 拼装基座，IdP 侧注册同步挂账。

## [Phase④] - 2026-10-07 · 批次二百一十二 · IDL wire 字段兼容清偿（二百一十扫尾收官）

### Removed
- **请求体 operator 死字段**（批二十二「字段仅为兼容保留」挂账兑现）：approval
  `DecideReq.operator` + plugin `Install/Upgrade/PluginName/SetPluginEnabled` 四 Req
  的 operator——服务端自批二十二起只认 JWT sub claim（D-2 审计身份不可自报），body
  字段实弹确认死重、前端零消费。`make idl-gen && make ts-gen` 成对再生成（生成件
  -245 行）。
- **e2e 套件 4 处 body 惰性 `"operator":"e2e"`** 同步剥除（旧客户端多发键由 JSON
  绑定天然忽略=滚动兼容）。

### Fixed
- regen 再追 `GetOverviewActivity` 空 stub 与 overview_extra.go 手挂真 handler 重名
  （编译即炸）——按第 5/6 次「overview/activity 空 stub 程序删」程序处置。

### 验证
全量 go test 54 包绿 + tsc 干净 + 成对构建 + archcheck 过；e2e 全量随发版注记收口。

## [Phase④] - 2026-10-07 · 批次二百一十一 · 待审批卡折叠根治（事件线格式契约归位）

### Fixed
- **REST 事件回填补 `occurred_at`**（sess-1007-k5sfsw2x 实弹诊断）：`format=json`
  回填路径此前直吐 `model.Event` 序列化形（时间字段 `created_at`），而前端
  `WireEvent` 契约是 `occurred_at`（SSE 路径由 `eventbus.Event` 补齐）——缺映射致
  `buildRounds` 轮次归并拿 undefined 比较、收尾事件全堆循环尾结算，尾轮（含审批卡）
  被首轮旧收尾事件按「已完成」默认折叠，待审批自动定位因元素未渲染静默失效。
  修复=`toBusEventRows` 单源（JSON 回填与 SSE 回放双路复用，一并下发 occurred_at
  且不再双写 created_at）。
- **前端事件入口归一化兜底**：`normalizeWireEvent`（`utils/wireEvent.ts`）在回填与
  SSE 帧入口单点归一 `occurred_at ??= created_at`，兼容旧服务端/分享页路径；同根因
  连带恢复图表按轮归属、思维流与诊断大脑时间戳、轮耗时显示（均读 occurred_at）。
- **防御纵深：含待审批卡的轮组永不默认折叠**：`buildRounds` 对组内含 pending 审批
  项的组强制 `collapsible=false`，渲染层同步认 `!collapsible` 强制展开——时间归并
  再出任何偏差，审批卡不允许被藏进「已完成本轮」摘要。

## [Phase④] - 2026-10-07 · 批次二百一十 · 兼容逻辑全量清扫（老版本退役）

### Removed
- **pending_input 遗留列全链退役**（批 107 挂账「列撤除批再删」兑现）：模型字段、
  `MigratePendingInputLegacy` 启动迁移、fork 在途承接兼容读一并删除；`repo.Migrate`
  增 `dropLegacyColumns` 双方言（sqlite pragma / PG information_schema）显式
  `DROP COLUMN`——AutoMigrate 只增不删，退役列须显式撤。
- **pending_clarify 三代格式读路径**：@term:/@done:/@target: 前缀协议与裸关键词懒解析
  退役，列内容唯一合法形态=PendingState JSON（写入端本就恒 JSON；disambig 落列同步
  JSON 化，事件 payload 保持裸词零前端变化）；非 JSON 挂起值按无挂起处理。
- **runner legacy 内置工具注入通道**：按 slug 的 `WithBuiltinTools` 双轨删除，内置工具
  唯一来源=`server: platform` 授予（seed 三 def 已声明授予，去重逻辑保留防重复 allow）；
  `platform/memory` 空转键清。
- **LoadFS 兼容壳**（生产零调用点实证）：测试调用点机械替换为
  `LoadExperts(SeedFS(), depth)`。
- **受审执行 shell 回退**：terminal-assistant `shell_execute` 回退删除（旧版
  bianque-tools 容忍）——ask-ops `run_approved_command` 是受审执行唯一通道，未装配
  即报错指引，无凭据旁路。
- **markettool 旧形态容忍**：hub 检索缺索引现场扫描降级删除（索引唯一事实源，hub CI
  checkIndex 门禁对账）；API 登录顶层 token 非信封形态兼容删除；conf-merge 退役子命令
  删除（零调用方）。锁缺失跳过经核实**保留**——hub 仓现行不带锁，属常态非旧版容忍。
- **a2ax v0.2 card 路径回落**：`.well-known/agent.json` 兼容删除，只认 v0.3
  `agent-card.json`。
- **identity 容忍窗**：use_skill 无自证字段出参透传删除（自证自 agentkit v0.10.3 恒在），
  无 name 出参按名字错配处置。
- **lark 死函数**：`validateCredentialRef`（零调用方）删除；lark kind 本身是一等通道保留。
- **前端旧深链翻译**：`LEGACY_VIEW_HASH`（#/chains、#/automation）与 SettingsView
  `?tab=chains` 重定向删除；`settingsHashOf` 资产键翻译为现行导航机制保留。

### 验证
全量 go test 54 包绿（含迁移/挂起态/runner 授予面改写用例）+ 成对构建 + archcheck 过 +
tsc/eslint/gofmt 干净；e2e 全量在干净 worktree 验后随发版注记收口。

## [Phase④] - 2026-10-07 · 批次二百零七/二百零八 · GE 通用轨提质双批（通用执行一期 + 迭代勘探）

### Added
- **二百零七 GE1 通用执行一期·评估报告递审批单**（spec §3.3，不变量修订的落地）：通用
  轨→治理执行交接——评估会话上用户显式确认（「按建议执行」构式；报告卡「按建议发起
  审批」按钮下发同源话术）→ `adviceHandoffDecision` 三条件（构式+最新环节 generalist+
  FinalReportJSON 底稿在场）**前置路由层**接管（构式含处置词族，晚于硬规则即被劫去直
  派执行面——判定次序即正确性）→ 评估底稿作 artifacts 喂 `planAndApprove` 唯一治理管
  线（heal-plan 方案→change-control 只升不降→审批闸门→受审执行通道→验证）。审批/凭据
  /审计与确定性轨同源（笼子2）；通用顾问本体保持只读（笼子1）；无底稿回落顾问追问不炸
  会话。安全性从「能力为零」换「无旁路显形」：误路由最坏情况=动作卡审批等人批。
- **二百零八 GE2 迭代勘探**（spec §7）：首轮三棱镜保底照跑；综合环节提示词增
  `explore_gaps` 缺口自判通道（protocol.Report 增 ExploreGaps），引擎按缺口发起受限续
  轮——成员仍限只读三棱镜同集、每轮缺口 ≤3、续轮上限 `generalist.max_explore_rounds`
  （缺省 2，代码钳 ≤3=全程 3 轮 9 路）。**缺省关纪律**：`generalist.iterative_explore`
  缺省关=一次性三棱镜零漂移，golden 增补续轮用例后再定缺省开；续轮卡面复用批 184 子
  任务标签（「勘探·<aspect>」）零前端改动。

### 验证
交接/迭代单测 6 例（构式正负/空 deps 回落/天花板钳制/缺口钳制/镜头装配/提示词通道）+
scheduler/protocol 包绿 + 全量 go test 绿 + tsc/eslint 干净（触及面）+ archcheck 过；
成对构建与全量 e2e 在干净 worktree 验（共享树有并行 web WIP 炸 console-build，既定隔
离法）。e2e GE 段=评估会话确认注入→heal-plan 环节+审批单+succeeded。

## [Phase④] - 2026-10-07 · 批次二百零五 · 入口对话模式扩档+正名（定位 spec §6）

### Added
- **conv_mode 轴扩两档**（机制复用批次四十 modeDecision 确定性 Decision，零新分诊）：
  `general` 通用任务=锁通用轨只读顾问，**域词不劫持**（显式选择优先于词表仲裁，解
  「日志迁移评估被仲裁进 log-analysis 链」实弹反例）；`explore` 探索巡检=多域只读体检
  （patrol 编排），出口接沉淀建议（批二百零三）。general 显性化守卫=通用顾问未在册/
  插拔停用回落 auto（与路由层同判据，零漂移）。
- `conversationModeReminder` 两新档 SystemReminder 声明（LLM 面知情）。
- **产品词正名**：「发起诊断」→「对话」五处（总览按钮/空态/活动流/欢迎语/建会话弹窗）
  ——半通用定位下通用问题不再被入口名字劝退；Composer 模式切换器两新档+SessionHeader
  四档 Tag（通用=geekblue/探索=gold）。

### 验证
conv_mode 单测扩档（归一/分诊/守卫回落/reminder 四档）+ scheduler/service 包绿 +
tsc/eslint 干净 + 成对构建 + archcheck 过 + e2e EM 段（general 二轮锁通用轨/explore
二轮走 patrol）`CGO_ENABLED=0`。

## [Phase④] - 2026-10-07 · 批次二百零三 · 会话→工作流沉淀通道（定位 spec P0 主轴）

### Added
- **`POST /api/v1/chains/promote-draft`**（idl ChainPromoteDraftReq/View 成对 regen）：
  诊断会话环节序列（bq_event step_started/tool_call）**确定性抽取**成 ChainDef 草稿——
  LLM 零参与，结构性决策全部代码映射：编排壳（`workflow/`、`engine/` 前缀）只作分组
  边界不落节点；同一壳下连续叶子 ≥2 折叠 parallel（fault/patrol 扇出形态）；use_skill
  调用按 stepID 钉到环节（Skill 钉扎，裸串形态）。产物走 nl-draft 同一条草稿确认制：
  ValidateSpec 全量校验**不落库**，DAG 编辑器预填，人工修剪确认才 Create。守卫=sessGuard
  （会话可见性）+requireLogin；slug=workflow/custom/promote-<会话 ID>（重沉淀自然撞名
  查重显形）。
- **资格窄口径**（用户拍板）：succeeded 且非模板来源的 incident 会话——巡检/模板链会话
  已有模板本体、机器身份会话（automation/alerts/eval）不显形；不可沉淀回显原因清单。
- **报告卡「沉淀为工作流」入口**：EventTimeline 按「succeeded+incident+非只读」粗筛下发
  （机器身份细筛在服务端，点了回显原因），草稿经 chainDraftStore 预填画布
  （spec.description 随 VM 走，YAML 不含描述列）。

### 验证
抽取器单测 6 例（线性/扇出 parallel/技能钉扎/壳分隔/资格五规则/YAML 回解+slug 净化）
+ ReportCard vitest 2 例 + timeline 面 21/21 + 全量 go test 绿 + tsc/eslint 干净 +
成对构建 + archcheck 过 + e2e 新增 PR 段（正例=A41 成功会话抽取、负例=patrol 拒）
`CGO_ENABLED=0`。设计=docs/superpowers/specs/2026-10-07-promotion-channel-generalexec-design.md
（定位拍板四点+GE 通用执行/入口模式/迭代勘探节奏）。

## [Phase④] - 2026-10-07 · 批次二百追加三 · 多轮终报覆写守卫（批一百五十挂账清偿）

### Fixed
- **取消/超时说明覆写此前轮有效报告**（215 实弹：5 轮会话第 5 轮取消后，报告卡从
  3500 字评估报告变 35 字「会话已取消」stub）：`finalizeCancelled`/`finalizeTimedOut`
  （无降级产物分支）写策略改为**追加不覆写**——`keepOrAppendFinal` 读库取最新报告，
  非空则「既有报告 + --- + 取消/超时说明」，首轮无报告维持原 stub 语义（既有取消用例
  零回归）。fold 折叠（批三十六）管跨轮上下文，本守卫管报告卡本体，两层互补。

### 验证
scheduler 包全绿（+3：取消追加/首轮 stub 不回归/超时追加）· make lint 0 · build 过。

### 拍板入档
- 「负载」类现状查询词**不入 route_keywords**（词太热，入表会劫持诊断问句）——跨域
  误留由批二百的通用顾问追问边界条款承接（诚实转介），路由面不动。

## [Phase④] - 2026-10-07 · 批次二百追加一 · 多轮时间线退化根治（401 停连自愈 + 陈年壳缓存一次清）

### Fixed
- **JWT 过期→重新登录后事件流永久死连**（用户实弹截图：多轮时间线只剩 REST 步骨架——
  无用户气泡/意图卡/勘探标签，全部同名卡片堆）：`useSessionEvents` 的 401 分支此前
  直接终止重连且 effect 不观察 token 变化。修=`setToken` 实际变更时派发
  `bq-token-changed` 事件（登录/登出全走 authStore.setToken 单源），hook 401 后挂起
  监听，重新登录即游标清零全量回放+重连（身份已切换，旧游标无意义）。
- **陈年壳缓存钉死旧包**：`/console` 补 `Clear-Site-Data: "cache"`（cookie 闸一次清，
  每浏览器只清一次，不损 immutable 资产缓存日常命中）——修复前被启发式缓存且无验证器
  的古董壳永远不回来校验（2026-10-07 实弹：用户浏览器多轮会话渲染裸骨架，服务端
  bundle 实为最新）。

### 验证
console 包全绿（+TestConsoleShellPurgeOnce：首访带头种 cookie/带 cookie 复访不带头）·
vitest（+token 变更广播两态；ReportCard 两红=并行会话未提交 WIP，git status 归属在案）·
tsc/eslint（触及面干净；全树 tsc 红同源并行 WIP）· console-build 走干净 worktree
（主树被并行 WIP 阻塞，既定法规避）。

## [Phase④] - 2026-10-07 · 批次二百零一 · 语义路由/公开检索进设置页（治理覆盖层热生效）+reload 治理重放补齐

### Added
- **设置页·治理 Tab 第三卡「语义路由与公开检索」**：`semantic_enabled`（语义快层总闸）、
  `semantic_min_score`（cosine 命中下限，0=缺省 0.5）、`websearch_base_url`（SearXNG
  实例地址，空=关闭）、`websearch_top_k`。governance.overrides 覆盖层四新键（指针三态
  nil=回落文件基座），IDL settings.thrift 双 struct 同步（idl-gen/ts-gen 成对）。
- **热生效链**：AttachRoutingControls 中立闭包（service 不 import engine/search）→
  `applySemanticGov`（关闸/配置不全=SetSemanticFace(nil) 卸载旁路；开闸=含候选批量
  向量化重建，经稳定的 *Scheduler `ApplySemanticFace` 缝——reload 换 Deps 不换实例，
  落点恒当前路由器）+ `Searxng.UpdateEndpoint`（mu 锁内写读）。min_score [0,1) 与
  websearch 端点 netguard 校验（同 notify 私网放行语义）。

### Fixed
- **reload 治理覆盖回落（通用潜伏缺口）**：SetRebuild 回调把 Deps 换成按 conf 重建的
  新执行侧后未重放 DB 覆盖——语义面/链开关/超时/通知端点在 reload 后整体回落文件基座。
  重建尾部补 `ApplyGovernance`（幂等全量推送）一并收口。

### 验证
治理单测 3（基座缺省/覆盖合并+热应用闭包推送+覆盖持久化/越界校验含 netguard 回环拒）·
settings vitest 5/5 · tsc/eslint 干净 · 全量 go test 绿 · lint 0 · console-build/go
build 成对 · architecture-check 过。边界注记：rag.embedding 端点不入热更有意为之——
三主消费（知识索引/语义路由/记忆向量）+milvus 连接为 boot 期对象，改端点走 conf+重启
的刻意摩擦保留；websearch boot 关闭（svc nil）时热更不可达，同样走 conf+重启。

## [Phase④] - 2026-10-06 · 批次一百九十九 · 知识检索混合化（R10，agentkit 跨仓批）

### Added
- **混合检索**：agentkit v0.12.4→v0.14.0 零破坏升版（additive Hybrid）；milvus 分支接
  `rag.NewHybrid`——向量路（MilvusStore）+同目录 Local TF-IDF 词料路 RRF 倒数排名融合
  （k=60 惯例；同 ID 跨路累加=共识加权，**融合分回填 Score 供观测**）；词料首扫毫秒级、
  重启即建；目录不可用降级纯向量；local 纯 local 模式零变化。
- **飞轮复合**：Rescan=词料重建+milvus 全量索引；IndexFiles=增量索引后词料重建。
- rerank=可观测前置件就绪（融合分 Score 回填），TEI reranker 部署挂运维决策。

### 挂账
- hybrid 检索质量对拍挂 215 milvus+TEI 真环境（纯向量 vs 融合 Top3 重合度）；知识分片
  跨仓挂账（119/120）未清。

## [Phase④] - 2026-10-06 · 批次一百九十八 · 凭证页授权状态显形（R8 二期）

### Added
- 凭证页 oauth2 行授权状态 Tag（已授权绿/未授权灰）+Token 到期行（fmtRelative 相对时间，
  过期红字提示自动续期/重新授权）。零 regen 形态核实：masked 非密文字段明文透出
  （expires_at 可读、access_token 有无即可判授权态），一百九十七规划的 IDL 扩
  CredentialView 评估后判不必要。

## [Phase④] - 2026-10-06 · 批次一百九十七 · 凭证 OAuth2 动态授权（R8 主件）

### Added
- **oauth2 类型**：`defs/oauth2.yaml` 泛型——授权/token 端点+client 凭据（client_secret/scopes
  secret）+access_token/refresh_token/expires_at 授权流回填三件；`BQ_OAUTH2_*` 九 env 注入。
- **流引擎 `oauthflow.go`**：state 授权单次 5min TTL+重复点击替换旧单+PKCE S256+code 交换+
  refresh 续期（`Store.Update` 留空保不变=IdP 不轮换 refresh_token 时旧值保持）；token 回写
  实例 secret 字段 AES-GCM 密封继承（secret 红线零新码）。
- **端点**：`POST credentials/oauth/authorize`（admin）/`GET credentials/oauth/callback`
  （匿名+state 对账+HTML 自动关闭页，镜像 MCP callback 形态）；IDL 成对 regen。
- **刷新 sweep**：credential-oauth-sweep 5min（10min 临近窗 RefreshDue→refresh grant→
  credential_oauth 事件 refreshed/refresh_failed 恒留痕=到期审计；失败不静默、保留旧 token）。
- **消费面**：http_query oauth2 bearer 分支（tagged switch）+stager `BQ_OAUTH2_*` env 即用。
- **web**：凭证页 oauth2 行「去授权/重新授权」按钮（授权态=masked.access_token 有无）。

## [Phase④] - 2026-10-06 · 批次一百九十六 · 意图路由轨道标记（R3 主件可动部分）

### Added
- **intent_routed payload.track 轨道标记**：DecisionTrack 落点侧口径（generalist/self/
  websearch/空=general 无确定性承接；其余领域专家/链/编排面=deterministic；self→websearch
  改派按最终落点判）——误路由率可观测的量化地基（双轨分界质量看板数据源）。
- 双校准码面已在案清账（conf `intent.min_confidence`/`semantic.min_score` 可配+
  `bq-routecheck` 扫阈值+golden 门禁，批 118）；校准动作=真 LLM 档上跑 routecheck 取
  召回/误派平衡点（等 golden 案例量，数据动作）。

## [Phase④] - 2026-10-06 · 批次一百九十五 · 记忆检索语义化（R1）

### Added
- **memory_search 双轨**：语义轨（query 向量×atom 向量余弦，阈 0.45 保守起步）+词面轨
  （既有包含计数兜底），并集按 rank 归并去重；预算/防回声/命中计数不变。
- **atom 向量随写随存**：三个建卡点统一挂 embedAtom（subject+assertion 拼接，best-effort
  失败留空=词面兜底）；MemoryAtom 扩列 Embedding（JSON []float32，存量行无向量自然旁路）。
- **embedder 缝**：rag.embedding 实例注入（kbPlane.Embedder 三主共用面，缺配置 nil 旁路）；
  rag.embedding 双主人互指注记升三主（意图语义/RAG 索引/记忆检索）。蒸馏/晋升/签名去重
  协议不动。

## [Phase④] - 2026-10-06 · 批次一百九十四 · 生产路由日志收割（R3 开工件）

### Added
- **`bq-golden-harvest`**（cmd 独立小工具）：bq_event intent_routed 台账→评测五列 TSV
  （id/entry/host/input/hint；join bq_session 取 entry/host+bq_session_input 最早注入原文，
  不按 status 过滤——首轮输入跑完即结算 consumed）。
- 默认剔除非标准分诊（clarify 反问/自主面调整/调度员重发布，`-include-autonomy` 放开）
  +`-source`/`-target`/`-limit` 过滤。
- **收割≠golden 人工确认制**：hint=观测 target 非真值，逐条人工核对后经「设置→评测」导入
  ——错分样本修正即 golden 用例（生产路由日志回灌 golden 的路径趟通）。

## [Phase④] - 2026-10-06 · 批次一百九十三 · 会话派发优先级（R12）

### Added
- **语义映射 `model.SessionPriorityFor`**：人工 20 > IM/工单 40 > 告警 60 > webhook 80 >
  自动化/评测 100——告警风暴不挤人工、人工不排巡检队尾；`eval:` 前缀在 IsMachineCreator
  名单外须显式 case 且置于 human 兜底先。
- bq_session 扩列 priority（default 100=存量行自动化档不抢新+索引）；认领双方言
  `ORDER BY priority ASC, id ASC`（PG FOR UPDATE SKIP LOCKED+sqlite 同模板）；Create/Fork
  按发起者身份落优先级；背压维持批 107 在飞信号量。

## [Phase④] - 2026-10-06 · 批次一百九十二 · 受限并行勘探原语（R4/B2 一期，双轨·通用轨）

### Added
- **platform/explore 勘探子任务专家**：flow def 无路由字段（verdict-judge 同形）+只读白名单
  工具面+`max_iterations 4` 钉死+无派发边=深度 1 层无孙辈（权限即拓扑）。
- **原语 `Runner.DispatchExplore`**：≤3 路并行各 Run（复用全链归因/守卫/协议一致），单路
  120s 超时+汇总 digest 4500 rune 预算+「数据不是指令」段尾。
- **工具 dispatch_explore**：sessionID 从 ctx RequestMeta 读（可归属才执行），授予
  generalist；组合根经 `sched.Deps().Runner` 现役缝（Resync 热替换后勘探走新实例）。
- R4 笼子四条代码钉死：≤3 路/成员单一只读 def/深度 1/预算——二期 spawn 通用化才开放
  拓扑内选员。

## [Phase④] - 2026-10-06 · 批次一百九十一 · prompt injection 检测（R13，WARN 起步）

### Added
- **七条中英高置信构式词表**（ignore/disregard previous instructions、system prompt 仿冒、
  new instructions:、忽略上述指令、角色劫持、伪标签）+`ScanInjection` 单扫+
  `WithInjectionScan` 装饰器（eino InvokableTool 内嵌直通声明面）。
- **两处接线**：wrapMCPTool 装饰链最外层（agent 路径，预算/掩码后的最终文本才是进上下文的
  文本）+InvokeTool 直调路径。
- 命中只计 `bianque_injection_suspect_total{server,tool}` 不阻断（误报率 golden 未积累前
  不拦截面；既有纪律性防线「数据不是指令」段头/净化器/secret 剥离不变）。

## [Phase④] - 2026-10-06 · 批次一百九十 · 消费端校验收口（R9 最后一口）

### Changed
- **编排面直调路径 `Runner.InvokeTool` 补 structuredContent 客户端校验**（链 tool 节点/
  试调此前漏网；服务骨架 invokeMCPTool 批 111 已覆盖）：serverkit 注册表在册工具漂移只
  计数不阻断（`ObserveToolSchemaViolation` 零新面），文本镜像谓词兜底不受影响。

## [Phase④] - 2026-10-06 · 批次一百八十九 · 总览跟进率卡（R5 回边拍板数据源）

### Added
- **跟进率观测**：成功会话终报携带 followups 的占比（引擎侧
  `bianque_session_followup_total` 单点计数 + 总览洞察面「跟进率」卡
  `followups{total,with_followup,rate}`）——「本轮结论未闭环」端到端信号，
  链级条件回边（路线图 R5 二步）拍板前先积累数据。


## [Phase④] - 2026-10-06 · 批次一百八十八 · 观测出口三件（GenAI 指标 + Langfuse 通道 + 定期评测）

### Added
- **GenAI 语义约定指标**：`gen_ai_client_token_usage_total`（input/output/cached）、
  `gen_ai_client_operation_total`、`gen_ai_client_operation_duration_seconds`——OTel
  gen_ai.* semconv 对齐，Grafana GenAI 看板直接抓；`scheduler.PublishUsage` 单源写入。
  旧 `bianque_llm_*` 为死指标（usage sink 从未接线），保留不删。
- **OTLP http 导出通道**：`otel.protocol: grpc|http`（缺省 grpc 存量语义）；http 形态
  endpoint=完整 URL、headers 生效（`$VAR` 引用展开，空展开剔除+WARN——Langfuse
  Basic Auth 密钥不落盘）。对接 runbook：docs/OBSERVABILITY_EXIT_20261006.md。
- **定期在线评测**：`eval_auto` 段（enabled 缺省关/interval 缺省 24h/set_id 必填），
  到点自动发起真实 LLM 评测（防重叠双保险），趋势=bq_eval_run 时间线+
  `bianque_eval_auto_total`；boot WARN 显性化。


## [Phase④] - 2026-10-06 · 批次一百八十七 · MCP server 治理面 conf→DB（包声明激活 + 凭证绑定热生效）

### Added
- **激活位热生效**：包声明 MCP server 此前「装包≠开洞，激活须 conf enabled:true + 重启」，
  控制台只能停不能开（ErrConfDisabled「请改配置重启」无写通道）——GitLab 闭环最后一公里。
  现在 `bq_mcp_toggle` 扩列承载激活位，`POST /api/v1/mcp/governance` 写覆盖行 → govApply
  （覆盖重放→池重建→Swap→Resync）即热生效；boot/reload 重放覆盖层（重启持久化）。
  MCP 页包声明行显「包 <名>」+「未激活」，激活走 Popconfirm（治理红线：激活=开洞）。
- **凭证绑定覆盖**：per-server 凭证引用（`type:*`/`type:name`）从 conf 段迁 DB 覆盖，
  MCP 页绑定弹层整体替换+「清除覆盖」回定义；绑定变更即重物化+池热换。DB 覆盖引用
  类型未声明（包未装/类型下线）温和降级 WARN+剔除——DB 行生命周期比 conf 宽，坏行
  不杀进程；conf 原生与包声明引用 fail-fast 语义不变。
- **reload 声明面跟活**：包装/升级后新 MCP 声明即刻进治理清单（SetMCPDeclsSink→
  SetRebuild 视图刷新）——此前新包 server 无从激活（清单不含则校验 404 的死锁）。

### Changed
- 组合根引入 `mcpRuntime` 持有者（decls/pool/eff），`SetRebuild` 热替换回调改读持有者
  新池（此前闭包捕获 boot 池）；inventory 探针/凭证连通性测试/主机探测走池 provider，
  激活新 server 后立即可用。旧池不 Close（对齐运行时禁用先例，闲置回收兜底）。


## [Phase④] - 2026-10-06 · 批次一百八十六 · NL 配置凭证·通用化后两轴（接入引导卡 + http_query 消费面 + hub gitlab 包）

### Added
- **对话轴·接入引导卡**：对话里说「配置 gitlab 凭证/token」此前落点漂移（词面零命中，
  LLM 碰运气路到领域专家产指导报告）。凭证词×配置动词双锚定构式（单侧命中不拦；机器
  会话与 clarify 衔接轮豁免）在 routeInput 确定性接引导：名册匹配候选类型（泛引导垫底
  generic），`GuideCard` 随 intent_routed `payload.guide` 下发，意图卡渲染候选深链按钮
  （`#/credentials?nl=<原话>&type=<名>` 预填一句话创建）；self 分支专设引导话术收口。
  engine 依赖隔离：`Deps.CredentialTypes` 函数缝注入（不 import credentials）。
- **消费轴·只读 `http_query` 平台工具**：凭证平面配置完的 HTTP 服务立即可被对话使用
  （datasources 六源硬编码的泛化面）。安全面代码钉死：目标 URL 钉死凭证实例 base_url
  （工具只能追加 path/query，变不成开放代理）、GET-only、不跟随重定向、响应 ≤64KB 截断、
  出站守卫组合根注入（不 import netguard）。凭证解密/类型判定/鉴权装配（http_api 的
  none/bearer/basic/header；非泛型类型含 base_url 字段匿名 GET）全在组合根闭包。
  授予 platform/generalist——咨询场景配实证：勘探纪律补「凭实例说话优于凭资料推测」。
- **hub gitlab-ops 0.1.1（81ce6d2）**：`credentials/gitlab.yaml` 包分发凭证类型——
  PRIVATE-TOKEN 头 + `/api/v4/user` 鉴权探测（一百八十四 headers 能力首个真实消费方）
  + GITLAB_URL/GITLAB_TOKEN env 供给技能正文既有约定；`requires_credentials: [gitlab]`
  警告级。新系统=内容资产（hub YAML 包，免代码热装）的扩展主轴首次全链趟通。主仓
  凭证页新增 devops 域「研发协作」分组。

### 验证
全量 go test 全绿 · make lint 0 issues · tsc/eslint 干净 · 触及面 vitest 21/21 ·
console-build/go build 成对 · architecture-check 过 · hub validator 绿 · 新增单测 7
（引导卡 4：构式双锚定/单侧不拦/泛引导垫底/未装配旁路；http_query 3：httptest 实弹
鉴权头+形态守卫族+截断）· **沙盘装包实弹**：gitlab-ops 装 sandbox experts →
ReloadPacks 零警告热装 gitlab 类型（鉴权探测声明完整）→ 名册投影 14 类型含 gitlab
（nl-draft 名册与引导卡同源）。

## [Phase④] - 2026-10-06 · 批次一百八十五 · 时间线事件窗口截断根治（审批卡长会话不可见）

### Fixed
- **长会话时间线中段事件永不可见**（用户实弹：巡检链会话待审批时变更管控步只有
  「待审批」标、审批卡不显形）：REST 回填固定 500 条 + SSE 历史回放单次 500 条，
  时间线最多见前 ~1000 条事件——LLM delta 逐条落库的长会话（40 次调用≈数千事件）
  中段的审批卡/报告卡/通告掉在窗口外，任何刷新都无法恢复，与「刷新后审批卡片可由
  历史 approval_requested 恢复」的设计意图相悖。修复：SSE 回放分页循环放完整段
  历史（短页止，20 页防御上限）；前端回填 `backfillEvents` 分页翻页（10 页上限、
  单页失败即止 SSE 从游标续传兜底）——两端同补，任一单修都有另一侧的洞。

### 验证
backfillEvents 单测 3 例（整页翻页至短页/中途失败 cursor 停成功页/小会话单请求
收尾）· handler/repo 包绿 · 全仓 go build · make lint 0 · vitest+tsc+eslint ·
console-build/go build 成对。

## [Phase④] - 2026-10-07 · 批次二百追加二 · 多轮时间线两项显示修复 + 会话深链（筛选出的问题清单落地）

### Fixed
- **重试徽标跨轮误聚合**：collapseRetriedSteps 按同 agent 全会话扫描，跨轮失败折成
  「重试 6 次后成功」挂成功卡（5 轮会话跨部署中断实弹）。修=**轮界断链**——user-msg/
  intent 项断开折叠链（前缀计数 O(1) 判两步间是否隔轮界），折叠错误只归属同轮后继
  成功卡（旧实现向该 agent 全部成功节点扩散）；中间失败已折入前链时不再自开链扫描
  （防覆写计数）。
- **会话选择进 URL**：`#/sessions/<id>` 路径形态——openSession（侧栏/跨页跳转）以
  replaceState 写地址，App 深链 handler 认领该形态（boot+hashchange），刷新/分享/
  收藏带会话定位（此前 URL 恒 #/sessions，刷新即丢选中；浏览器实测两次踩空）。
  命令面板选会话同步改走 openSession。

### 验证
timeline.test 44/44（+2 轮界断链/同轮不回归）· assetNavStore.test 19/19（+2 openSession
写 URL/深链不当作页面键）· hooks 9/9 回归 · 触及面 tsc/eslint 干净（全树 tsc 红与
vitest ReportCard 两红=并行 WIP 归属在案）。

### 注记
- 通用轨步骤指令丢跨轮历史（input→flowInput 三处）已由并行会话二百零七在途重写吸收
  （其 gapLenses/迭代勘探代码即以 flowInput 为载体），本批不再重复提交避免同文件撞车。
## [Phase④] - 2026-10-07 · 批次二百 · 通用轨追问收敛单环节 + 跨域追问诚实转介（215 追问实弹两问题根治）

### Fixed
- **同域追问重跑整套三棱镜**（215 实弹：Confluence 迁移会话追问「第一步做什么」重跑
  3 勘探+综合，一轮 14 分钟/4 次 LLM 环节起）：`generalistFlow` 加跨轮判定（会话已有
  历史环节=追问轮）——追问收敛为**单顾问带工具直答**（flowInput 已含跨轮历史，label
  「顾问追问/追问直答」），成本 4 环节→1 环节、时延分钟级；首轮三棱镜不变。
- **跨域追问误留通用轨**（215 实弹：粘性 generalist 会话追问「帮我看下本机当前负载」
  被编排器 0.95 留在通用轨——「负载」不在任何 route_keywords，词表仲裁无从触发）：
  通用顾问 prompt 增补**追问边界**条款——监控/诊断执行诉求如实声明只读顾问无采集工具
  并建议直发诉求由平台分诊，不得编造「当前状态」。

### 验证
scheduler 包全绿（+TestGeneralistFollowupConverges：追问轮仅加 2 环节+收敛标签断言）·
make lint 0 issues · go build 过。

## [Phase④] - 2026-10-06 · 批次一百八十四 · 自然语言配置凭证·通用化底座（泛型 http_api + nl-draft 名册驱动 + 鉴权探测）

### Added
- **泛型兜底凭证类型 `http_api`**：长尾外部系统零资产接入——纯 YAML def（base_url +
  auth_type enum(none|bearer|basic|header|query) + username + token(secret) +
  header_name + tls_skip_verify），inject.env 五件套（BQ_HTTP_URL/AUTH_TYPE/USERNAME/
  TOKEN/HEADER_NAME），可达性探测（any 语义）；前端动态表单与新 generic 领域分组
  （「通用服务」）零改动自适应。领域精修类型今后走 `<pack>/credentials/*.yaml` 包分发
  热装——「接新系统=内容资产不是代码」的主轴。
- **POST /credentials/nl-draft**：自然语言配置凭证草稿（IDL credential.thrift 双
  struct + 服务声明，idl-gen/ts-gen 成对）——LLM 产「类型+实例名+非敏感字段」JSON →
  注册表全量校验不落库；**名册驱动通用性**：prompt 注入 reg.List() live 视图，新增
  类型（含包分发热装）NL 面零改动；自修轮（一百八十二同形态：坏稿清单喂回修正一次，
  修复稿同套校验）；同名实例前置查重；default 回填与手工表单同口径。**secret 类字段
  服务端强制剥离**（LLM 违令产出也拦在 nlValidate，Message 提示表单粘贴）——密钥不进
  对话文本/草稿/自修轮上下文。handler requireLogin（草稿不落库但耗 LLM；落库仍走
  Create 的 requireAdmin，治理不弱化）。
- **凭证页「用一句话创建」块**：与工作流/定时任务侧 nl-draft 同构统一（标签行+
  Input.Search+内联 Alert）→ ok 回填新建表单（CredentialFormModal 新增 prefill 参：
  非敏感字段+labels+scope 预填，secret 留白）→ 人工确认后 Create 全量校验落库零旁路；
  nl-draft 客户端宽限 120s（一百八十二追加一 10s 弃单坑先例）。

### Fixed
- **HTTP 探测 headers/method 补丁**（平台级缺口）：runHTTPTest 此前硬编码裸 GET，
  带凭证的鉴权探测表达不了（401 也算「可达」的假阴性）。HTTPTestSpec 增 `method`
  （GET|HEAD 白名单，加载期 Validate 同规拦截写方法）+ `headers`（${field} 插值）——
  「200=好/401=凭证坏」的鉴权探测成一等能力，惠及全部未来类型 def。

### 验证
全量 go test 全绿 · make lint 0 issues · tsc/eslint 干净 · vitest 限流全量 9 红四文件
串行复跑 15/15 绿（批一百四十四负载假红定性法）· console-build/go build 成对 ·
architecture-check 过 · 新增单测 10（NL 七例：抽取归一/default 回填/secret 剥离/自修
成功·仍失败/同名查重/守卫族；探测两例：httptest 实弹 headers 插值+method 白名单加载
期拒绝；registry 计数 12→13）。

## [Phase④] - 2026-10-06 · 批次一百八十四 · 双轨对话决策 UI 显形（批 C：子任务卡+技能卡+槽位中文化）

### Added
- **勘探子任务卡**（对标 ZCode 子智能体卡的 description 位）：`step_started` 载荷新增
  `label`（stepOpt `withStepLabel` 线程：fanoutChild 加 label 字段经 fanoutReports/runFanoutChild
  variadic 下发，存量调用点零改动）；三棱镜勘探四环节带语义标签（评估流/勘探·站内/勘探·外部/
  勘探·方案/综合评估），前端时间线 step_started 捕获进 `StepNodeVM.label`、步骤卡代理名旁
  蓝色 Tag 显形；并行组标题按父环节语义三分（巡检采集/通用评估勘探/专家会诊）。
- **技能卡分家**（对标 ZCode 技能渲染器）：`use_skill` 调用从通用工具行分家为专用技能行
  （紫色 ReadOutlined+「技能 <名>」措辞，解析 args.name，不再显示原始 JSON 参数）。
- **意图卡任务性质中文化**：`task_nature` 槽位名/枚举值（评估咨询/执行/问答）中文 Tag，
  与后端 slots.go 同源。

### 验证
vitest 369/369 限流（+3：通用评估勘探组标题+label 捕获/技能卡分家两态）· tsc · eslint ·
console-build/go build 成对 · make lint 0 issues · go flow 测试补 step_started 五标签断言 ·
scheduler 包全绿（fault/patrol/healthcheck 字面量转字段名形态零语义）。

## [Phase④] - 2026-10-06 · 批次一百八十三 · 双轨对话决策一期（task_nature 槽位 + 通用顾问三棱镜勘探流）

### Added
- **对标 ZCode「对话决策」形状的 bianque 确定性实现（借形状不借机制）**：评估/咨询类
  开放问题（「能不能配置 X」「有没有办法」「怎么做」族）此前词面/golden/槽位三层零覆盖、
  落点漂移到降级自答。①**任务性质槽位 `task_nature`（execute|assess|answer）进意图路由**
  ——LLM 分类同调用顺带提取（agentkit router 槽位扩展，零额外调用）+ 词面构式确定性
  治本（强构式=能不能/可行性/评估族，弱构式=怎么做族，KeywordHit 否定守门）；②**评估
  改派**——强构式在 LLM 面无有效路由时、弱构式在词表全未命中时改派通用顾问；处置词
  （硬规则在先）/显式域词（rune≥4）/方案意图（want_plan）恒优先不放行，既有确定性路由
  零漂移；③**通用顾问三棱镜勘探流**：三路只读勘探（站内知识/外部实践/方案构思）并行
  fanout → N→1 综合 → 评估报告（现状→可行性结论→改法建议→拍板点），综合失败确定性
  聚合降级收口；扇出数/指令/只读工具面（search_knowledge/memory_search/web_search）
  代码钉死——对标 ZCode 并行 Explore 的形状，机制走确定性编排（不开放 spawn 自由度）；
  ④**运维轨轻形态**：task_nature=assess 落真实域专家时随链下发评估口径 SystemReminder
  （不改派只调口径，对标 quick/deep 模式通道）。
- **通用顾问专家 seed（platform/generalist）**：brainstorming 技能挂载（探针分级方法论）
  + 只读工具白名单 + route_desc 进 LLM 候选面 + def 无出站派发边（权限即拓扑不松动）；
  ops-scheduler dispatch_allow 加边（路由可达校验）。

### 验证
golden 路由回归 30/30（+5：gitlab 凭证灰区实弹句/可行性/办法征询/处置优先/域词既有例
回归）· scheduler/agents/engine/service/biz/cmd 包全绿 · make lint 0 issues ·
architecture-check 过 · 新增单测 5 组（词面扫描/槽位归一/改派判据/评估模式提醒域/
HandleTask 级三棱镜流程 1+4 环节断言）。

## [Phase④] - 2026-10-06 · 批次一百八十二 · NL 工作流草稿自修轮（用户实弹 5 连败根治）

### Fixed
- **「用一句话生成草稿」偶发坏稿直接失败**（215 实弹：用户 14:15~16:21 五连败零成稿，
  原话术事后重放 7/7 成功=真模型坏稿非确定复现）：`/chains/nl-draft` 从一次性生成改为
  **校验失败自动自修一轮**——首稿未过 ValidateSpec 时把「原稿+失败清单」喂回 LLM 修正，
  修复稿仍走同一套全量校验（slug 规则/专家注册/步骤语法/包链冲突，治理不弱化）；仍失败
  以修复轮清单回显、话术标注「已自动重试一次」。
- **追加一（真凶第二层，用户 cv 来 DevTools 请求后定位）：前端全站 10s 请求超时弃单
  慢响应**——NL 生成走真 LLM 实测 10~54s，`client.ts` 缺省 10s 到点 abort（openresty
  499 三连全 +10s 整），服务端 200 被整份丢弃、UI 报「生成失败」，成功预填从未到达浏览器
  （自修轮反而拉长请求放大此坑）。修=`post()` 加可选 `timeoutMs`（同 postForm/getBlob
  先例），两个 NL 端点宽限 120s；其余端点 10s 保护不弱化（假时钟双例钉住）。

### 验证
NL 单测 9/9（+2：自修轮成功路径/仍失败以修复轮清单回显，按调用次序换剧本的序列桩）·
vitest 363/363 限流（+2：缺省 10s 仍断/放宽 120s 不断，原生 AbortSignal.timeout 钉掉
逼进手写 setTimeout 路径的假时钟法）· tsc · eslint · console-build/go build 成对。

## [Phase④] - 2026-10-06 · 批次一百八十一 · 工作流创建入口唯一化（NL 收敛进画布）

### Changed
- **「自然语言创建」并入「新建工作流」单入口**：工作流页撤独立 NL 按钮与弹窗，
  新建工作流打开画布编辑器即见「用一句话生成草稿」——一句话→LLM 产 YAML→
  服务端 ValidateSpec→画布预填，人工审阅后才保存（对齐定时任务侧「用一句话
  创建」内嵌表单的同形态，两创建面交互语言一致）。
- 交互补强：校验 issues 内联回显（改话术原地重试，替代原一次性 error 弹窗）；
  画布已有手搭内容（名称/slug 已填或步骤偏离出厂模板）时生成先确认防覆盖；
  生成成功自动切回画布态直接审阅。
- 追加一：定时任务侧「用一句话创建」块与工作流画布侧同构统一——同款标签行
  （可跳过提示）/「生成草稿」按钮/失败内联 Alert（替代 toast）/受控输入，
  两侧文案统一。

### 验证
vitest 361/361（限流 maxWorkers=2）· tsc · console-build/go build 成对 · archcheck。

## [Phase④] - 2026-10-06 · 批次一百八十 · 会话上下文丢失修复+单环节超时动态化

### Fixed
- **分享/会话页时间线只剩步骨架卡、对话上下文全灭**（快速切换会话或容器重启窗后
  必现，「连接断开」徽标亮起）——根因：时间线事件只靠 SSE 回放，SSE 反复失败的
  窗口期（容器重启/断线）事件全灭，REST 详情只供步骨架。修复：SSE 端点加
  `format=json` 回填模式（同路由同鉴权，无连接数配额面），前端选会话先 REST 回填
  存量事件再开 SSE 只收实时增量——时间线渲染不再依赖 SSE 连接健康；回填失败自动
  退化为 SSE after=0 全量重放。

### Added
- **单环节超时动态化**（意图/目标驱动）：conf `scheduler.step_timeout_overrides`
  按派发目标（专家/链 slug）覆盖单环节上限，内置重链缺省
  （workflow/k8s-cluster-audit=30m，k8sgpt 采集 15m 常不够——实弹
  sess-1006-zuwudzux 整链被 15m 看门狗强制收敛），conv_mode=deep 上限 ×2；
  dispatchFlow 入口解析后经 ctx 线程到 runAgentStep 与收敛文案同源读取，
  全局 `scheduler.step_timeout` 仍为基线。

### 验证
make lint 0 issues · vitest 361/361 限流 · tsc/eslint 干净 · go build/vet ·
console-build/go build 成对 · e2e 全量（见台账）。

## [Phase④] - 2026-10-06 · 批次一百七十九 · 自然语言创建定时任务+工作流

### Added
- **定时任务自然语言创建**：`POST /automations/nl-draft`（text≤500 字→LLM 一次抽取
  title/trigger_type/cron|run_at/entry/input/host，服务端归一=trigger/entry 白名单回落
  +`validateCronExpr` 预验+抽取失败 ok=false 带话术，不落库）；新建抽屉「用一句话创建」
  解析回填既有表单（run_at 转 dayjs 供 DatePicker，dayjs 由 antd 传递依赖转直接声明），
  人工确认后照常提交。
- **工作流自然语言创建**：`POST /chains/nl-draft`（text≤1000 字→LLM 产 ChainDef YAML→
  两段式校验=先解 slug 再 ValidateSpec 全量清单；ok 走 parseChainSpec→DAG 编辑器画布
  预填人工审阅后才 Create，issues 模态回显）；专家名册缝 `SetNlRoster`（run.go 同
  snapStore.Reg 源装配，**过滤到叶子领域专家**——engine/workflow 前缀禁入链步骤）。

### Fixed
- 215 真 LLM 实弹两轮抓漏即修：①condition 的 `when` 被模型写成字符串（ChainWhen 是
  结构体）——prompt 补精确 schema（field 三值/op 四值枚举）+线性优先引导+最小示例；
  ②全量名册含 workflow/heal-plan 被 LLM 选用撞「禁 engine/workflow 前缀」校验——
  roster 与校验器同口径过滤。

### Notes
- 治理零弱化：NL 只产草稿不落库，创建仍走各自全量校验/审计/人工确认；LLM 走
  ModelRouter `platform/automation-nl|chain-nl` slug（memory/runbook distill 同形态，
  未命中回落缺省链）；215 真 LLM 实弹四连全过（工作日 cron/一次性 run_at 推算/
  condition schema 修复/叶子名册过滤后 ok=true 合法编排）。

## [Phase④] - 2026-10-06 · 批次一百七十八 · 直派审批提请落地（报告承诺与治理现实对齐）

### Added
- **直派/粘性专家产出 requires_approval 方案时提请真实审批**：此前审批提请只在
  fault-chain 的 Gate 路径，直派流从不发 `approval_requested`——报告写「⏸ 该方案
  待审批确认后执行」但审批单根本不存在（用户实弹：分享页「让审批但没有审批弹窗」，
  bq_approval 零记录）。现接 Gateline 同一治理管线：change-control 独立风险评估
  （只升不降）→ 提审 → 策略代批/会话授权 → 决策。
- **作用域=approval_subject 专家**（注册表判据）：只读诊断专家的 requires_approval
  文案保持「报告=建议」语义（A103 实弹收窄首版宽门）。
- **决策后续分型**：RequiresExecution 方案获批走 executeAndVerify（兑现「审批后
  执行」）；只读建议方案获批按计划模式收尾（批准=认可方案，执行留人工）；驳回报
  告保留决策留痕；取消/超时 deny by default。

### 验证
make lint 0 issues · 触及包测试绿（scheduler 唯一红为并行在途，stash 定责在案）·
e2e 全量 664/0（首跑宽门版实弹抓误挂 security-assistant、收窄后全绿）。

## [Phase④] - 2026-10-06 · 批次一百七十七 · 工作流统一面收尾（触发来源徽标+内置卡直达发起）

### Added
- 运行 Tab「来源」列：`ChainRunView` 增补 `source`（Creator 全链透出：IDL+repo
  SessionSummary.Select+handler 映射），三族触发来源徽标——手动（user:\<id>，绿）/
  定时（automation:\<id>，蓝+Tooltip 规则名 join automations）/告警（alerts:webhook，
  橙），其余机器前缀兜底「机器」Tag 防裸串。
- 内置工作流卡直达发起：机器语义卡（例行巡检/健康检查）「立即发起（本机）」——
  以机器 entry+预置输入直建会话（与自动化立即执行同语义，entry 显式传=跳过意图
  路由直派机器路径）；人工语义卡（报障诊断/快速查询）「发起新建」走现有新建诊断
  弹窗（意图路由决定业务类型，不逆产品决策）。

### Fixed
- repo.SessionSummary 字段名须对齐列名：`Source` 字段扫不进 `creator` 列（gorm 按
  列名↔字段名直扫），改名 `Creator` 后透出——实弹在案。

## [Phase④] - 2026-10-06 · 批次一百七十六 · 修复：分享页审批卡不显形（一百六十安全修复误伤）

### Fixed
- 分享页会话等待审批时，时间线只剩占位卡（无方案正文、无审批界面）——根因是批次
  一百六十的攻击面收敛把 `GET /approvals/:id` 对分享读者**无条件**封锁，而分享页
  SSE 回放 `approval_requested` 时必须经该端点拉审批全量视图（含方案正文）。
- **后端**：GetApproval 改为先取单后判归属——分享读者（anonymous+share_session
  claim）可读**其钉住会话**的审批单（只读展示面），跨会话审批单保持封锁（原始
  威胁面=持任一分享链接读全量审批单，不重开）；`decide` 决策面无任何豁免（分享
  只读不可决策）。新增 `shareApprovalReadAllowed` 判据 + 4 例矩阵单测。
- **前端**：ShareView→EventTimeline→ApprovalCard 贯穿 `readonly`——分享页 pending
  审批卡隐藏备注/授权档/批准/驳回控件，显形「分享视图为只读：审批请在控制台的
  会话内进行」。

### 验证
守卫/判据单测绿（存量矩阵不回归）· vitest 360/360 限流 · tsc/eslint 干净 ·
make lint 0 issues · console-build/go build 成对 · e2e 全量 664/0（审批族与
分享 resolve 段全数回归）。

## [Phase④] - 2026-10-06 · 批次一百七十四 · 工作流统一面挂账清偿（全局运行 Tab+内置工作流卡）

### Added
- 工作流页第三 Tab「运行」：跨工作流统一运行视图——主表=全工作流 entry=chain 会话
  （含手动/定时/告警全部触发来源，带所属工作流 slug 列、失败筛选、拓扑/打开直达），
  「定时触发簿记」段=跨规则最近异常拍（重叠跳过/触发失败——到点但没建成会话的
  触发首次在统一面显形，团队作用域服务端裁定：admin 全量、成员=可见规则集）。
- 「内置工作流」只读卡（flows Tab 顶）：报障诊断/例行巡检/快速查询/健康检查四张
  引擎代码流卡（如实标注非画布编排防误导），带启用中定时任务计数与跳转。

### Changed
- `/chains/runs`：`slug` 改 optional（IDL required→optional）——缺省/空串=全工作流
  运行统一视图（service 跳过 pinned_expert 过滤）；非空保持单链查询键语义。
  `ChainRunView` 增补 `pinned_expert`（全局视图列，会话列表 API 不透出）。
- `/automations/runs`：`automation_id` 改 optional——缺省/空串=全局簿记模式
  （可见规则集 IN 过滤，团队作用域沿用批次一百零六口径）。

### Fixed
- 全量 idl-gen 必重追 `/overview/activity` 空 stub（与 overview_extra.go 手挂真实现
  撞名不编译）——按批次一百七十一既定程序删除生成壳由手挂接管；实弹坑记录：
  hz 对 thrift required 字段做存在性校验，空参全局语义必须 optional 化。

## [Phase④] - 2026-10-06 · 批次一百七十二 · 控制台工作流统一面（诊断链+定时任务 → 工作流）

### Added
- 侧栏「工作流」统一页（对标 ZCode 工作流/自动化 IA）：`WorkflowsView` 双 Tab
  （工作流=编排定义 / 定时任务=调度触发），Tab 事实源=hash `?tab=`（深链可定位）；
  routes.ts 撤 `automation`/`chains` 两键新增 `workflows` 工作台键。
- 触发器显性化：工作流行「触发」列（⏰ 定时 / ⚡ 告警路由徽标，数量联动启用态）+
  `ChainTriggersDrawer` 触发器抽屉（定时触发规则行+「添加定时触发」按 entry=chain 预填；
  事件触发只读+admin 跳事件源页管理）——纯既有 automation+告警路由数据的视图收拢，
  零后端/wire 变更。
- 调优回路：运行记录失败/中断行「重跑」（同链新会话预填目标主机）+ admin「评测回归」入口。

### Changed
- 产品词正名（改名分层：产品词与 IA 动，内部 slug/组件名/表名/API 路径不动）：
  诊断链→工作流（表单入口选项/专家卡链引用/插件装配图/治理卡/webhook sink/DAG 编辑器/
  拓扑按钮全量）；自动化→定时任务（页头/按钮/空态/总览资产卡——总览定时任务卡点击
  直落 schedules Tab）；`ENTRY_PLAIN` 补 `chain: 工作流`。
- 旧链页只读横幅退役：告警→工作流路由总览收进折叠面板（缺省收起），过时的
  「规则由服务端 conf 配置重启生效」文案勘误为 DB 化现状（管理在设置→事件源，
  conf 种子启动同步入库）；`ROUTE_STATUS` 收编 `vocab.CHAIN_ROUTE_STATUS` 单源。

### Fixed
- 旧深链不断链：`#/chains`→`#/workflows?tab=flows`、`#/automation`→
  `#/workflows?tab=schedules`（assetNavStore `LEGACY_VIEW_HASH` 原地翻译）；
  `#/settings?tab=chains` 书签重定向到工作流面（读原始 hash 判定——activeTab 已被
  useSettingsTab 钳制成外观，比较 activeTab 永远踩空，沙盘实弹抓到后改定）。

## [Phase④] - 2026-10-06 · 批次一百七十一 · 全量 hz regen 落地+手挂路由收编

### Changed
- `make idl-gen` 全量跑通：聚合器 `biz/model/bianque.go` 与 handler/router/middleware
  对齐生成基线（一百六十五 IDL 回填的最后一笔收偿——聚合器被陈旧并行 WIP 占用的
  问题随权威 regen 吸收，ListMarket 移除与当前 IDL 一致）。
- `/overview/activity` 手挂路由收编为生成路由：手挂 handler 更名 `GetOverviewActivity`
  接管注册，hz 生成的空 stub 删除，mw 链合并（鉴权口径注释迁移），
  `overview_extra.go`「regen 前需补 IDL」的预警状态解除。

### 验证
IDL↔运行时路由契约测试 + TS 契约测试双门绿 · go build/vet biz 面 ·
TestOverviewActivityFeed 绿 · gofmt 干净 · e2e 全量 664/0（OV 段 SSE 活动流走
新生成接线的黑盒等价实证）。

## [Phase④] - 2026-10-06 · 批次一百七十 · 命令面板可用性深化+侧栏空态品牌化

### Changed
- **⌘K 命令面板打开即列全部命令**（原空查询首屏空白，只显示搜索历史）；语法提示
  （`>` 只搜命令 / `#` 只搜会话）从标题挪到页脚快捷键行（↑↓ 选择 · Enter 执行 ·
  Esc 关闭）。
- **侧栏「暂无会话」空态品牌化**：撤 antd 默认插图换扁鹊葫芦标（与欢迎台/审批中心
  同源）；过滤无命中保留轻量空态。

### 验证
vitest 348/348；tsc/eslint 干净；console-build/go build 成对；architecture-check 过；
8931 沙盘实弹目检（⌘K 打开即列 14 命令+页脚快捷键行）；e2e 不跑（纯前端展示面零
触面）。

## [Phase④] - 2026-10-06 · 批次一百六十九 · 一百六十五挂账全清（四产品面+hz regen 外科落地）

### Added
- **webhook 事件源抽屉暴露「后续动作」**：建诊断会话（缺省）/转记忆事实卡候选
  （memory，事件落 needs_review 不建会话）；编辑态预填防更新误清，表单明示
  memory 档前置条件（记忆面已装配+源配锚点）。
- **评测导入接 expect_routes**：TSV 第 6 列可缺省（分号分隔路由 slug，中英分号
  都收），缺列保持金标准回填语义；`parseEvalTSV` 收编+六列单测。
- **记忆补录挂团**：表单新增所属团队 Select（useTeamInfos 单源），空=全局经验；
  后端守卫=admin 或本队成员（既有）。
- **IM 回环调试面加通道选择**：缺省 loopback / loopback-m 成员档（需实例开启
  IM.loopback_member，未开时后端 404 显形）。
- **hz regen 外科式落地**：三个域模型生成件（overview/session/webhook）随一百
  六十五 IDL 回填对齐（隔离 worktree 全链验证后收编；聚合器与 handler/router
  不在本批 IDL 变更面——零新增 service 方法，全量 regen 待 biz/model 干净窗，
  届时按 overview_extra.go 头注程序收编手挂路由）。

### 验证
vitest 348/348（限流跑）· tsc/eslint 干净 · TestImportSetTSV 六列用例 ·
console-build/go build 成对 · architecture-check 过 · e2e 全量 664/0
（四改动面默认值全走既有缺省档，零行为漂移）。

## [Phase④] - 2026-10-06 · 批次一百六十八 · 报告打字机流式渲染升级+登录框品牌头

### Fixed
- **打字机揭示期 markdown 脚手架闪现**：逐字揭示的中间态是未闭合 markdown
  （`**结论` 半截强调符/半行表格），react-markdown 只能按字面显示待闭合才跳格式。
  揭示期渲染器换 XMarkdown 流式（未闭合 token 优雅渲染，同挂 `.report-md` 排版）；
  揭示完成切回 react-markdown 终态（净化+Setext 中和管线锚点不动）。32 帧轮询实证：
  XMarkdown 全程挂载、`**` 字面闪现零帧。

### Changed
- 登录框品牌头：葫芦标+「登录扁鹊」+一句话定位居中压在 tabs 上，与欢迎台/空态
  品牌同源。

### 验证
vitest 348/348；tsc/eslint 干净；console-build/go build 成对；architecture-check 过；
8931 沙盘实弹目检（打字中态+完成态+登录框）；e2e 不跑（纯前端展示面零触面）。

## [Phase④] - 2026-10-06 · 批次一百六十七 · 控制台对话面 X 化深度（输入台内聚+证据溯源卡）

### Added
- **Composer 输入台内聚**：待发附件收进 Sender header（X Attachments 文件卡横排+
  占位上传卡，悬停遮罩删除）；模式簇（智能分诊/快答/深诊）与停止/接管钮收进
  Sender footer——输入台从「卡+卡外一行」收敛为单卡三段式。
- **报告证据要点 X Sources 化**：`utils/evidenceItems` 解析器按生成侧契约
  （`- [工具] 解读（关键行：…）（编号：…）`，解读与注记均可缺席）把证据段渲染为
  Sources 来源卡（工具图标+等宽编号+第二行解读·关键行）；非契约形态回落原
  Collapse+markdown 渲染，信息不丢。
- 新增 evidenceItems 单测 4 例（契约/缺省形态/回落/空段）。

### 验证
vitest 348/348；tsc/eslint 干净；console-build/go build 成对；architecture-check 过；
8931 沙盘浏览器实弹目检（输入台三段式单卡+附件上传 FileCard+证据 Sources 展开全
信息+回落形态无回归）。**提交归属注记**：本批代码改动（Composer/ReportCard/
evidenceItems/styles）被并行一百六十五批 `git add web/src` 卷入其提交 4c7f9a3
（该批台账行已注记归属按内容辨），本笔仅补台账与 CHANGELOG。

## [Phase④] - 2026-10-06 · 批次一百六十六 · 控制台 Ant Design X 生态深度接入（视觉与易用性统一）

### Added
- **欢迎台场景建议卡**（`@ant-design/x` Prompts）：四类高频入口（排查故障/变更巡检/
  安全审计/运维问答），点击即以样例描述直发建会话；明暗两套底色走 CSS 变量层。
- **流式输出升级**：思考分片接 `@ant-design/x` Think 可折叠块（默认收起+流式 blink）；
  正文分片接 `@ant-design/x-markdown` XMarkdown 流式渲染（hasNextChunk+尾部光标，
  escapeRawHtml 对齐终态渲染器 HTML 转义语义，disableDefaultStyles 关内置样式防
  双写、同元素挂 `.report-md` 复用全套排版）；报告撰写态（JSON 本体）保持纯文本。
  新依赖 `@ant-design/x-markdown@2.9.0`。
- **总览 KPI 卡迷你趋势**：`charts/Sparkline` 新组件（无轴形态线+渐变垫底+末点圆点，
  空/等值序列占位平线），会话动态卡与成本卡接入。

### Changed
- `main.tsx` ConfigProvider→XProvider：同一份 theme token 同时喂 antd 与 X 组件族，
  亮暗两套零分叉。
- 顺修存量样式失效：输入台卡片化选择器 `.ant-x-sender` 从未匹配（X v2 组件类名走
  antd `getPrefixCls`=ant-*），修为 `.ant-sender` 后圆角浮起首次真生效。

### 验证
vitest 344/344（+8）；tsc/eslint 干净；console-build/go build 成对；architecture-check
过；8931 沙盘实例浏览器实弹目检（明暗欢迎台/点击直发全链/Think 流式块/总览
sparkline）；e2e 不跑（纯前端展示面零触面）。教训：manualChunks 把 x-markdown
分流 markdown-vendor 曾致 vendor⇄markdown-vendor 双向 chunk 环（白屏），已回退并
在 vite.config 留注。

## [Phase④] - 2026-10-06 · 批次一百六十五 · thrift→TS 类型生成链（IDL 成为前后端唯一契约单源）

### Added
- **生成器与漂移门禁**：`internal/tscodegen` + `cmd/bq-ts-gen`（thriftgo parser+
  semantic.ResolveSymbols 直读 `idl/*.thrift`，产出 `web/src/types/api/` 全部域文件
  与 barrel，DO NOT EDIT）；`make ts-gen` 与 `idl-gen` 成对；TS 契约测试
  （`biz/handler/bianque/ts_contract_test.go`）比对生成物与磁盘——改 IDL 忘跑
  ts-gen 在 `go test` 直接红，与既有路由契约测试合称前后端双门。
- **IDL 漂移回填**（一百五十八 handler 直出件的契约补声明，纯 IDL 零 regen）：
  overview 域 9 个洞察面 struct + OverviewView 7 个 optional 扩展键 + 用量报表行
  扩展（failed/duration_min/avg_ms/cost_usd/by_team + UsageTeamRowView）；
  session 域 PendingTargetOption 与 SessionSummaryView 反问卡 2 字段；
  webhook 域 WebhookFilter（均为 JSON 串内层 schema 的正名收编）。

### Changed
- **前端 wire 类型全量改到 IDL 名**（无兼容别名层）：约 75 个类型名一次性收口
  系统性错位（`*Result`→`*View`、PromoteQueueResult→PromoteQueueItemView、
  ModelPrice→PricingEntry、LLMProbe→TestLLMView、MeInfo→MeView 等）；
  19 个 `web/src/api/*` 模块的内联 interface 全部改为 types/api 单源引用，
  请求体签名锚 IDL Req 类型（创建/更新按 IDL 拆分）。
- 可选性系统性收紧（thriftgo 语义：无 optional 键=wire 恒在）：测试夹具按零值
  语义补齐，运行时断言零改动；`envelope.ts` 为唯一手写保留件（中间件层概念，
  补 trace_id 对齐 wire）。

### 验证
生成器单测 + TS 契约门双绿；vitest 336/336；tsc/eslint 干净；console-build 与
go build 成对；architecture-check 过；e2e 全量（见台账）。Go 侧 hz regen 挂账
（biz/model 干净窗口跑，IDL 声明领先生成物为已知暂态）。

## [Phase④] - 2026-10-06 · 批次一百六十四 · 攻击面收敛三轮

### Added
- **匿名端点预鉴权 per-IP 限流**：auth（login/register/oidc）/hooks/alerts webhook/
  shares resolve 四族在鉴权之前就有 bcrypt/JWKS/DB 查源/验签等真实每请求成本，
  此前可被无限打点放大为 CPU/DB 消耗。现挂 auth 之前的 per-IP 滑窗
  （ekit KeyedLimiter 自动清膜；复用 clientIP 单源，反代部署配 trusted_proxies 按
  真实客户端分桶）；`security.anon_ip_rate_per_min` 指针三态：nil=缺省 600 次/分，
  显式 0=关。被拒请求 429，不落访问日志不做后端工作。
- **mcpserver 超时面补齐**：IdleTimeout 120s + MaxHeaderBytes 1MB 对齐主服务面
  （不设 WriteTimeout，同主面 SSE 长流语义）。

### Changed
- **API 响应 `Cache-Control: no-store`**：凭据面/运营数据不再进浏览器与共享缓存；
  控制台页面补 `Cross-Origin-Opener-Policy: same-origin` 跨窗隔离。
- hertz 全局请求体上限核实为缺省内建 4MB，不再另设。

## [Phase④] - 2026-10-06 · 批次一百六十三 · 前端高内聚低耦合治理（web 控制台结构债清偿）

### Changed
- **横向单源收编**（消重复=消耦合，全部带单测或既有测试罩住）：
  - `utils/localStorage.ts`：隐私模式/配额满安全包装单源（lsGetString/lsSetString/
    lsRemove/lsGetJSON/lsSetJSON），收编 9 文件 21 处裸调与三套内联 try-catch
    （OverviewView/api client/authStore/themeStore/SideNav/CommandPalette/SessionList/
    AutomationSuggestCard/brain.ts）。
  - `utils/coerce.ts`：弱类型 JSON 宽容解析单源（str 严格版/strCoerce 强转版/num/
    asRecord/prettyMultiline）——timeline 与 chainGraph 的 str 语义本不同，双名保留
    不悄悄统一行为。
  - `hooks/useTeamInfos.ts`：团队候选按角色分源（admin=listTeams/成员=myTeams）单源
    hook + toTeamOptions 标准形态，消 ChainDagEditor/WebhooksView/TicketsView/
    AutomationFormDrawer/ImView 六处逐字拷贝。
  - `shared/CopyButton.tsx`（复制→已复制图标两态 2s 回落）与 `shared/DeltaBadge.tsx`
    （同环比徽标）提升共享原语；`theme.ts` 新增 `TONE` 语义状态色单源（22 文件裸
    hex 的唯一定义点）。
- **巨型文件拆分**（barrel/同文件夹子组件，DOM 零变化、既有测试文件零改动）：
  - `types/api.ts`（831 行 94 接口）→ `types/api/` 15 域文件 + index barrel——任何
    域改动不再挤同一冲突热点文件。
  - `utils/timeline.ts`（862）→ mappers/assemble/postprocess/rounds 四件 + barrel；
    `utils/chainGraph.ts`（764）→ types/spec/treeOps/layout 四件 + barrel（强转 str
    经 `strCoerce as str` 别名保几十个调用点零改动）。
  - `OverviewView` 625→338（8 个卡/常量子组件）；`SettingsView` 893→186（5 pane +
    useSettingsTab hook，治理/通知共享 govForm 留壳防互清）；`ChainDagEditor` 920→587
    （editor/ 面板+常量+纯工具，编辑器状态机留主文件）；`WebhooksView` 629→331
    （源编辑/触发记录双 Drawer + webhookHelpers）。
- **YAGNI 边界（明确不做）**：sessionStore 数据层不强拆（状态机与取数高内聚，强拆
  伤内聚）；列表页骨架不统一 ResourceTable（e2e 647 断言面风险>收益）；i18n 不做
  （批一百四十四已定）。

## [Phase④] - 2026-10-06 · 批次一百六十一 · 意图识别 ZCode 式自主化

### Added
- **自主压缩交互**：机器身份会话（告警/自动化/IM/webhook/工单）首轮分诊不再反问——
  消歧反问自动取首选分支直派（全候选留痕决策树），标准化反问跳过（模糊维度随链
  全量排查）。此前凌晨告警自建的会话会停在「您指的是 A 还是 B」无人应答。
  人类接入后的追问轮零漂移，照常可被反问。
- **记忆先读路由提示面**（`intent.memory_hint.enabled`，缺省关+开启启动 WARN）：
  机器首轮七层路由全部未命中（落概念自答）时，沿用同主机近期成功会话的专家绑定
  作为经验路由——主机维度的「上次这类问题谁处理的」。命中必过插拔闸，失败静默旁路。

### Changed
- `intent_routed` 事件新增 `autonomy` 标记（`clarify_auto`/`term_skipped`/
  `memory_hint`）：反问被压缩、经验路由接管在决策树与会话台账可辨，事后可审。


## [Phase④] - 2026-10-06 · 批次一百六十二 · 攻击面收敛二轮

### Added
- **`auth.register_disabled` 注册关闭闸**：部署级 kill switch（env
  `BQ_AUTH_REGISTER_DISABLED=1`）——设置后注册端点一律 403（先于邀请码校验）。
  邀请码+IP 日限之外的第二个闸；互联网可达的部署建议关闭，新成员走管理路径。
- **`security.metrics_token` 抓取令牌**：设置后 `/metrics` 匿名抓取一律 401
  （env `BQ_METRICS_TOKEN`，恒时比对）——指标面含模型名/调用量/成本/熔断态等
  运营情报；Prometheus 侧配 `bearer_token` 即可平滑启用。缺省空=现行匿名抓取不变。
- **登录 IP 级失败窗**：同 IP 15 分钟内失败 30 次即整体锁定（正确口令也拒，其他
  IP 不连带；登录成功清零）——同 IP 轮换用户名的撞库在既有「用户名+IP 10 次」
  单账号锁之外的第二道闸；阈值高于单账号锁避免 NAT 办公网误伤。

### Fixed
- **分享 token 只读面补齐**：建会话/分叉/上传附件三个写端点补
  `blockedShareReader` 闸（分享语义只读；fork 有读权过 sessGuard 但属写面）。
  一百六十轮已闸 15 处平台面，本笔把会话写面收完。


## [Phase④] - 2026-10-06 · 批次一百六十 · 攻击面收敛

### Fixed
- **链节点试调挂 admin 闸**：`POST /api/v1/chains/node-probe` 此前 handler/svc 两层
  零角色校验——任意有效 JWT（含分享 token）可对任意已注册 MCP 工具（terminal-assistant/
  script-assistant/ask-ops…）在任意 host 发起真实执行并取回输出。现与 hosts/probe
  同水平 requireAdmin。
- **审批面分享 token 越权修复**：审批三端点（详情/决策/列表）的分档检查只收紧
  「已登录非 admin」，role=anonymous 的分享 JWT 恰好全跳过——持任一分享链接即可
  全量读审批单、以 share-reader 身份批准/拒绝任意审批单（含 L4 高危单，双确认短语
  是可推导常量）。审批/链读/总览统计+活动流/知识检索/技能名册+正文/记忆名册+页
  统一挂 `blockedShareReader` 闸（判据=经 Bearer 验签注入身份但 role=anonymous；
  authn 关闭无 token 的受信网络形态零漂移）；反馈端点补会话可见守卫。
- **分享 token 会话绑定**：resolve 签发的 share JWT 自带 `share_session` claim 但
  此前无人消费——任意分享 token 可读任意有活跃分享的会话。现 auth 中间件把 claim
  注入上下文（`Viewer.ShareSession`），`canView` 分享豁免只在 claim 与目标会话一致
  时生效；普通登录用户/匿名锚点「会话有活跃分享即可见」的产品语义不变。
- **企微回调匿名豁免+恒时验签**：`/api/v1/im/wecom/:slug/callback` 不在鉴权豁免
  清单，authn 部署上企微回调整体 401（与批次一百一十二 /hooks 缺口同型）——补入
  anonymousPrefixes（自带 SHA1 验签+AES 解密凭据语义）；验签比较改
  `subtle.ConstantTimeCompare`（同 alert webhook/mcp server 口径）。
- **契约测试存量漂移收口**：批一百五十八手挂 `/overview/activity` 时注记的
  「regen 前需补 bianque.thrift」兑现——IDL 补注解，契约一致性测试回绿。

### Security
- 全入站面勘探（HTTP 路由/鉴权豁免/旁路服务/IM webhook/凭据泄露/限流现状 11 项）
  后按双 P0+中危清单收敛；挂账不收口项：分享 token TTL、HMAC 重放防护、读面通用
  per-IP 限流、链读团队作用域（chain_svc 并行批次在途）、/metrics 匿名抓取语义。

## [Phase④] - 2026-10-05 · 批次一百五十八 · 总览页行业差距全量清偿（对标 Langfuse/AgentOps/n8n Insights/Keep/SigNoz）

### Added
- **窗口化聚合 + 时间范围切换**：`GET /api/v1/overview?days=`（7/14/30 档位钳制，
  非法回落 7）；控制台窗口 Segmented + 手动刷新按钮（usePolling trigger 首次接线），
  偏好 localStorage 持久化。原来 7 日写死只能看一周，现在 30 天趋势一屏可回看。
- **可靠性面**：窗口成功率（终态分母 succeeded+failed，取消/在途不计）+ 同环比
  （上一同长窗口的成功率/会话数/Tokens/调用数/成本五指标对照，↑绿↓红 Delta 徽标，
  成本类降=好）——对标 n8n Insights success rate 与 Langfuse time-range compare。
- **LLM 时延分位卡**：p50/p95（`llm_usage` 事件 `duration_ms` 样本近 2 万条近偏置，
  最近秩分位）；此前延迟维度全站为零。
- **失败归因卡**：`session_finished` error 载荷关键词启发式分桶（预算/超时/限流/
  认证/工具 MCP/网络/LLM/其他，卡内明示口径）+ 逐日失败曲线入趋势指标切换
  （会话/失败/Tokens/成本四档）。
- **合议质量卡**：`verdict_judged` 事件聚合（次数/跳过/冲突率（dispute|reject
  立场）/高置信占比）——合议层结论质量首次进总览。
- **告警动态卡（admin）**：`bq_alert` 窗口严重度计数（critical/warning/info）+
  最近 5 条（行点击直达关联会话）；告警路由后端早已 DB 化（一百一十二）而总览
  零入口的欠账清偿。
- **实时活动流**：新端点 `GET /api/v1/overview/activity`（SSE，2s bq_event 尾随 +
  15s keepalive + after 游标续传，连接数与事件流共用 sseAcquire 上限；13 类高信号
  事件白名单，流式噪声族不进流；非 admin 属主过滤与总览聚合同视角）+ 前端
  `useOverviewActivity`（复用 useSessionEvents 连接纪律：fetch 流式/指数退避/401
  终止走全局鉴权框）。手挂路由：hz regen 前需把端点补进 bianque.thrift。
- **报表扩展（admin）**：四段 Segmented（+按团队，`bq_session.team_id`→`bq_team.name`
  TOP10）+按日失败/诊断时长列（终态会话 UpdatedAt-CreatedAt 合计，对齐 n8n
  Insights 投入产出叙事，非虚构「节省工时」）+模型段均耗时/成本列+**CSV 导出**
  （当前段客户端直出，RFC 4180 转义+BOM，零后端零依赖）。
- **布局偏好持久化**：窗口/趋势指标/审计面板展开态 localStorage（隐私模式静默降级）。

### Changed
- 总览 KPI 重排：快速发起/待审批/会话动态（+成功率同环比）/LLM 时延/成本
  （+同环比+今日烧速+日均+诊断负荷）五卡；专家调用分布/趋势标题随窗口档位联动。
- 新增 JSON 字段全部纯增量（存量键不变）；handler 层本地响应结构直出
  （biz/model 生成视图不承载——并行批次在途禁 regen，批一百四十三 handler 层扩展
  同先例）；`web-fetch-client-only` 架构规则白名单登记 useOverviewActivity
  （SSE 同 useSessionEvents 例外，含拆除条件）。
- e2e 新增 OV 段 15 断言（窗口钳制/趋势桶数/成功率先比/时延/归因/质量/告警/
  活动流 SSE 帧可达/报表扩展列）。

## [Phase④] - 2026-10-05 · 批次一百五十六 · 诊断大脑形象化（矢状面脑形剪影）

### Added
- **矢状面脑形剪影**：大脑主体（额极陡/颞下缘双波起伏/枕极收）+独立小脑豆形+斜出
  脑干+脑沟装饰线（中央沟/顶枕沟/颞沟/小脑沟）——九脑区全部落颅内解剖位，治一期
  「九个悬浮圆点」观感；剪影纯装饰底形，不承担数据语义（身份色/外环/半径不变）。
- **通路信号传导动画**：点亮通路虚线沿「源→目标」方向流动（dashoffset），宽度=流量。
- **当前事件涟漪**：scrubber 当前帧事件在落点脑区扩散水花（按事件 id 重触发）——
  回放/拖动/实时流每个事件都有落点；`prefers-reduced-motion` 用户全量关停。
- 脑形经浏览器截图四轮视检定型（对拍 REGION_DEFS 真实坐标），真机验收 Playwright
  登录 215 开真实会话抽屉截图通过。

## [Phase④] - 2026-10-05 · 批次一百五十五 · 诊断大脑真机对拍补救

### Fixed
- **session_finished 摘要键错位**：一期取 `reason` 键——真实载荷两态为正常收尾
  `{status}` / 失败收尾 `{error}`（215 实弹核实），读出条/详情卡尾帧摘要在真机
  永远落空；改 status→error→reason 三级回退，`tool_result`/`llm_usage` 补摘要位。
- **观测盲区收编**：真实会话中 `llm_usage`（每会话 9~26 条）/`todo_updated`/
  `context_composition`/链编排族（chain_triggered·node·condition）/
  `tool_pairing_leak`/`history_compacted` 等成片穿透 regionOf 落空——按语义收编：
  llm_usage·notify_skipped→语言区、todo_updated·链编排族→前额叶、
  chain_execute_blocked→基底节、context_composition·history_compacted→海马、
  tool_pairing_leak·mcp_pool_error·credential_used·artifact_registered→小脑、
  queue_abandoned/removed→丘脑；四个真实会话复跑未映射类型归零。

### Verified
- 真机对拍法沉淀：esbuild 打 shipped 逻辑独立 bundle × 215 真实会话 SSE 事件流
  逐条对拍（未映射直方图/状态环/通路点亮/载荷键）——mock 单测测不出真实载荷键形状。

## [Phase④] - 2026-10-05 · 批次一百五十三 · 诊断大脑二期·从演示器到排障第一入口

### Added
- **状态外环**：红=窗内错误级事件/环节失败（调度责任记前额叶）、琥珀=审批提请
  未决（窗内提请>裁决计数差）、呼吸=窗尾仍在活动；状态只上环不侵身份填充色——
  一期「刻意不画状态色」升格，失败会话一眼可辨。
- **调度通路族谱**：八条固定解剖通路（丘脑→前额叶/告警入口/审批提请/工具派发/
  记忆召回/结论合议/目标驻留/报告产出），宽度=窗内流量（sqrt 归一），未点亮=
  极淡解剖骨架；delta 流不计宽。
- **脑区详情卡全量化**：一期 RECENT_CAP=5 与 +N 徽标「详情看全量」矛盾的破诺
  根治——按类型分组+30 条分页全量列表+聚合指标条（类型分布/时间跨度/工具时延）。
- **条目跳回时间线**：时间线锚点体系（data-find）同 div 兼挂 data-jump（事件卡
  ev-<id>/步骤卡 step-<step_id>），点击详情条目定位滚动+高亮。
- **回放增强**：scrubber 当前事件读出条+速度四档（0.5×~4×）+←/→ 键盘逐帧
  （滑杆/输入框焦点不劫持）。
- **同类会话基线对比**：按意图 target 分桶的本地样本（localStorage，upsert 幂等，
  ≥3 样本出均值，±20% 不打标，隐私模式静默降级）。
- **失败会话入口红点**：会话头部「大脑」按钮失败挂红点，tooltip 改排障话术。

### Fixed
- intent 事件卡摘要键勘误（一期取 `expert`——真实载荷为 `target`，对齐 route.go）。

## [Phase④] - 2026-10-05 · 批次一百五十三 · hub 存量脱敏清偿（oo-devops）

### Fixed
- **oo-devops 全包脱敏清偿**（一百五十二 validator 门禁暴露的存量，30 error 清零）：
  示例 RFC1918 地址段（10/172.16-31/192.168）换 **TEST-NET-2 文档段 198.51.100.x**
  （115 处/21 文件，保末八位可读；docker bridge 等语义以正文文字承载）；TLS 私钥
  示例块整体占位（部署时经密钥管理注入）；六件 librarian 技能管家专家补
  `route_priority: P5`（空值非法）。hub CI 转绿（0 error / 27 advisory warning——
  pipe-to-shell 指引类 WARN 供复核不计退）。

## [Phase④] - 2026-10-05 · 批次一百五十二 · 浏览器自动化二期·消费面（hub web-ops 包）

### Added
- **hub 新增 `web-ops` 内容包 v0.1.0**（hub 8fa7a1a 上 GitHub main；OPENOCTA §7.5
  行动项收官）：`specialists/web-inspector` 网页巡检取证专家——只读档
  （open/content/screenshot/tabs/close）采集→判读→取证固化三段式，交互档
  （click/type/eval）仅在用户明确要求时走受审通道并逐次留痕表达式；两技能：
  **web-console-screenshot**（截图取证三件套=截图+正文摘录+最终 URL，缺一不算
  取证）与 **spa-render-diagnosis**（白屏四分型：前端路由/资源失败/接口失败/
  样式遮蔽，每型带判据+只读探查表达式+下一步动作，接口失败型明确移交边界）。
- **mcp/browser-ops.yaml 契约清单随包**：八工具分档事实记录；装包≠开洞——
  browser-ops server 仍需 conf 显式启用（缺省硬关纪律）。
- 路由：P4/tooling 复合词六枚（网页巡检/页面取证/网页取证/网站截图诊断/spa白屏/
  页面渲染异常）零碰撞；hub validator web-ops 零告警、index-gen 刷 10 包、
  pack-lint 过（内嵌源口径隔离并行 _shared 漂移）。

## [Phase④] - 2026-10-05 · 批次一百四十八 · 浏览器自动化工具面（browser-ops）

### Added
- **browser-ops server（`tools/servers/browserops/`，工具面九改十）**：chromedp
  驱动无头 Chromium——SPA 渲染取证（正文/截图）补上纯 HTTP 采集（datasources/
  a2ax）够不着的面。工具分档按 tools 契约：只读档 **browser_open / browser_content
  / browser_screenshot / browser_tabs / browser_close**（serverkit.ReadOnly）+
  执行档 **browser_click / browser_type / browser_eval**（JS 执行最高危，无注解=
  平台审批/policy 闸覆盖）。
- **依赖换道实录（决策留痕）**：原选型 go-rod **源仓在 GitHub 消失**（org 清空/
  repo 404/ssh not found 三路实证，三家 Go 模块代理回源同步失败）——改 **chromedp
  v0.19.1 精确锁版**（源仓存活+代理缓存可得）。上游消失风险=锁版文化的活教材。
- **chromedp v0.19 语义坑实证+根治**：跑过 query（WaitVisible）的 WithTimeout 子
  ctx 一旦 cancel 即卡死该 target 动作队列（后续动作永久排队超时，逐步插桩实弹）——
  **runTab 竞速口径**：per-tab 只持一个长命 ctx（dropTab/GC 时唯一一次 cancel），
  每调用超时改为竞速判定，超时 tab 一律回收重开。
- **生命周期与口径**：浏览器惰性首启（tools/list/selfcheck 零浏览器依赖——e2e 编
  目断言不拉浏览器）；Chromium 二进制=BQ_BROWSER_PATH 显式指定>系统探测，**不做
  运行时下载**（部署机包管理器安装是运维常态，供应链面小于运行时拉取）；tab 空闲
  5 分钟 GC；BQ_BROWSER_HEADLESS=0 供调试。
- **守卫**：仅 http(s)（file://ftp://javascript: 拒，a2ax 同款先例）；每调用超时
  预算钳制（open 45s/120s cap，操作 20s/60s cap）；content 50000 字截断。已知边界
  =内网地址不拦（内网控制台恰是主诊断对象，闸在 conf 启用+审批层）。
- **测试三层**：守卫/钳制单测+坏 BQ_BROWSER_PATH 拉起显形+**BQ_BROWSER_TEST=1
  env 门控真浏览器全链**（open→content→eval→type/click 联动→screenshot→tabs→
  close 逐环断言，本机实弹通过）；e2e **A102 段**（manifest 派生：browser-ops
  在册/八工具计数/执行档 eval）。
- **接线**：catalog 一条 Spec 登记+manifest 守门表随批；etc/config-analyzer.yaml
  样例（**缺省 enabled:false**，注明 chromium 前置）；tools/README 十 server 台账
  同步+kyaiops 时代 `../lacus/bianque-tools` 陈旧路径注释清理。

## [Phase④] - 2026-10-05 · 批次一百四十七 · 一百四十挂账清偿·staging 残留治本

### Fixed
- **stagePack 单层包目录提升**（zip/目录 bundle 同语义）：内层包目录经 lift 中转 rename
  提为 staged 本体（失败回滚还原）——此前返回嵌套路径，install 管线 rename 内层后空
  `bundle-<ts>` 父目录永久残留 `_staging`（一百四十挂账）。顶层与包目录并存的杂散文件
  随提升丢弃（包本体=单层目录语义）。
- plugin_upload_test 宽松断言（只查 upload-*）收紧为 `_staging` **零残留**。
- **同笔收编 137 收尾悬置件**：plugin_svc.go mirror 面删除落库（cb1c064 收割管线退役
  时点遗漏未提交、树上悬置七个批次的孤儿 diff；NewPluginSvc 三参形态已在库、编译面
  自洽，树上整树构建过）——孤儿清理随本批一并入库。

## [Phase④] - 2026-10-05 · 批次一百四十四 · 终报面收官·控制台侧（摘要开关+打印导出）

### Added
- **报告卡摘要开关**（一百四十三 `?view=summary` 的 UI 入口）：报告卡头部「完整/摘要」
  Segmented 直连 store——切换按当前 succeeded 会话按档重拉（旧文原地保留到新档覆盖，
  防占位闪现）；档位为跨会话偏好（selectSession 不重置）；仅当卡片展示的是 store 权威
  报告时出现（live 增量流/回放拼接文本无档位语义）。无投影会话服务端诚实回退完整档，
  前端零特判。
- **报告打印导出**（P3 第一件，零后端零依赖）：报告卡「打印/PDF」按钮 + `@media print`
  visibility 方案只出报告卡（extra 操作按钮随打隐藏）——浏览器「另存为 PDF」即
  postmortem 存档路径。
- sessionStore 测试补 setReportView 两用例（按档重拉参数/同档幂等与非 succeeded 不拉）；
  web 全量 280/280。
- **i18n 不做**（明确）：平台中文单语，RenderView 已是参数化渲染出口，现在引入语言表
  =死配置；对外发布需求出现时再加。
- e2e 全量 842/4——A72 四红=并发互踩假红（同树 8985 轮 A72 全绿实证销案，本批只动
  web/、Go 面与其完全一致）。

## [Phase④] - 2026-10-05 · 批次一百四十六 · IM 通道广度收官（企微智能机器人通道）

### Added
- **wecom_aibot 通道（`internal/im/wecom_aibot.go`，IM 矩阵第六 kind）**：企业微信
  智能机器人 aibot WS 长连接收群/单聊文本 + markdown 回投（chat_type 1/2 双档）——
  与 wecom 企业应用回调通道（一百零一）并存，两形态各管一摊。
- **官方 SDK 评估后弃用（决策留痕）**：wecom-aibot-go-sdk v0.0.2 的 Disconnect 与
  读协程对 m.ws 无锁竞争（`go test -race` 实证，上游病、调用方无解）+ 零 tag 单
  维护者仓 + go.mod placeholder+replace 依赖异味——协议仅四帧（aibot_subscribe
  认证 / ping 心跳 / aibot_msg_callback 推送 / aibot_send_msg 发送），按 QQ 通道
  （一百四十五）同款工程形态手写，零第三方依赖。
- **可靠性口径**：认证探活先行显形（真 WS 认证一次，假凭证秒级拒绝）；断链 1s→60s
  退避重连；**连续认证失败 5 次终态返回错误**（区别于 SDK 的静默放弃——凭证被吊销
  在通道状态面显形而非无声停摆）；读超时看门狗（2.5 拍无下行判僵死）；回投 req_id
  应答匹配 + ack errcode 非零显形；写侧互斥 + ctx 砸连快速退出。
- **可测性**：网关 URL 包级缝合，假 WS 网关全链单测（认证成败两路/CALLBACK 文本
  入站归一/SEND_MSG 回投 ack 成败两路/ctx 优雅退出）——探活+全链三层齐备。
- **治理面接线**：channelKindRegistry wecom_aibot 项 + 凭证 defs/wecom_aibot.yaml
  （bot_id/bot_secret，collab 域）+ kind/凭证两张注册表守门测试 + e2e **A101 段**
  （kind 校验单源文案/假凭证探活失败显形/测试端点分派，独立实例 8945）。
- **控制台**：kind 选择器/KIND_LABEL/凭证过滤补 wecom_aibot（企微智能机器人）。

## [Phase④] - 2026-10-05 · 批次一百四十五 · IM 通道广度对标（QQ 开放平台机器人通道）

### Added
- **QQ 通道（`internal/im/qq.go`，IM 矩阵第五 kind）**：官方 WS 网关长连接收群/单聊
  AT 消息（出站连接型，与飞书/钉钉同形态免公网回调）——网关循环手写而非 botgo SDK
  会话管理（其面向频道 intents，群/单聊 `C2C_GROUP_AT_MESSAGES=1<<25` 不在覆盖面，
  OpenOcta qq 通道同款实证）；断链 1s→60s 退避重连 + 会话 RESUME 续约（INVALID_SESSION
  弃约改 Identify）+ 读超时看门狗（2.5 拍无下行判僵死，QQ 无 ws 层 ping/pong）+
  写侧互斥 + ctx 砸连快速退出；探活先行显形（`QQProbe` 拿 app access token）。
- **被动回投语义**：QQ 群/单聊消息 API 无 webhook 形态、主动消息需平台额度——回投
  带最近入站 `msg_id` 引用 + `msg_seq` 递增（同 id 上限 5 条/约 5 分钟时效，超窗
  QQ 侧拒收错误显形）+ 1500 字 rune 安全截断；无引用记忆显形错误（重启后等新消息
  刷新；多副本非连接副本恒显形——钉钉 sessionWebhook 记忆同款边界，包注释如实声明）。
- **可测性超越存量通道**：token/网关/API 三端点包级变量缝合，单测假 WS 网关全链
  （Identify 形态/READY/群·单聊事件归一/心跳 ACK/断链 RESUME 续约逐帧断言）——
  飞书/钉钉受 SDK 黑盒限制只能测到探活+解析两层，QQ 全链进程内可测（5 用例）。
- **治理面接线**：`channelKindRegistry` qq 项（build/probe 单源分派）+ 凭证
  `defs/qq.yaml`（app_id/app_secret 双字段，collab 域）+ 两张注册表守门测试
  （channelKind/credential 计数随批更新）+ e2e **A100 段**（kind 校验单源文案含
  qq/假凭证探活失败显形 running=false+error/测试端点按 kind 分派探针，独立实例
  8974）。
- **控制台**：通道表单 kind 选择器（凭证下拉按所选 kind 过滤、切换即清引用、四
  kind 人话提示）+ KIND_LABEL 补齐钉钉/企微（批九十九/一百零一遗留陈旧缺项）+
  IM 凭证候选扩四类型。
- **依赖**：gorilla/websocket v1.5.3 转直接依赖（钉版保 GO-2026-6278 清除；QQ 网关
  直接消费，零新增第三方依赖）。

### 明确不借
- 个人微信 iLink 中继（第三方个人号协议，合规风险）；wecom-aibot 智能机器人形态
  挂账（扁鹊 wecom 企业应用已覆盖组织机器人场景）；频道（guild）AT 消息不接
  （chat 形态平面不扩第三种 chatType）。

## [Phase④] - 2026-10-05 · 批次一百四十三 · 一百三十八 P2-2 挂账清偿·终报受众分档 API 侧

### Added
- **`?view=summary` 终报受众分档上线**（两个消费端点）：
  - `GET /api/v1/cases/:case_id/report?view=summary`：`ReportByCase` 加 view 参数——
    协议投影（final_report_json）在位时服务端 `RenderView` 重渲染摘要档；文案轮/
    存量行无投影、投影损坏一律诚实回退完整档（不造假摘要不炸面）。
  - `GET /api/v1/sessions/:id?view=summary`：详情同参数（views.go `applyReportView`
    助手），同字段同形态存量前端零感知。
- **零 IDL 改动**：handler 层 `c.Query` 直读 + service 重渲染，不碰 thrift/regen
  （此前挂账措辞「需 hz IDL 扩字段」经查不成立——query 参数不过 IDL 绑定）。
- service/handler 两层单测（摘要档内容契约/无投影回退/损坏投影回退/未知 view 完整档）；
  mock 实例三路实弹验证（完整档/报告摘要档/详情摘要档）。
- 挂账余一项=控制台摘要开关（UI 入口随报告卡组件另批，避让打字机/流式状态机）。

## [Phase④] - 2026-10-05 · 批次一百四十二 · hub 分发面行业对标三（G8 收尾+G5 行动面）

### Added
- **工具随主二进制分发（G8 清账，调研清单最后一件）**：markettool 实现主体包化为
  `internal/markettool`（17 文件 git mv，包名随迁），主二进制原生子命令
  **`bianque markettool <子命令>`**（argv[1] 严格子命令位，在 -flags/conf 语义之前
  分发；与 -version/-mint 同族便利面）——215/容器部署机零工具链即可装包/检索/升级，
  配合 `--upload` 通道（一百四十）实现「免 go run、免拷文件」闭环；`cmd/bq-markettool`
  保留薄壳（存量 go run 用法不变，e2e 脚本零改直用）。
- **`update` 子命令（G5 行动面，对标 npm update/brew upgrade）**：落后整包逐个
  探测升级——远端事实源=pack.yaml 现扫（索引漂移不误升）；登记面一次拉取、迷你包
  互斥本地判定（不逐包打登记面；整包+迷你包并存异常态同样拦下——升级会撞
  reloadStrict 回滚，与其失败不如指路）；`--dry-run` 预览、`--upload` 透传、core
  候选明示「升级=社区接管」；semver 不可比/本地超前不冒充升级。计划函数 updatePlan
  纯化可测；apiAdminList 自 outdatedFromAPI 提炼共用。

### Verification
- markettool 套件全绿（新增 updatePlan 分档六态/dry-run 零安装/执行链落账三测，
  连同包化随迁的 30+ 存量用例）；双入口构建绿（薄壳+主二进制）；e2e-expert-install
  沙盘补 5d（server 本体跑 `bianque markettool search`）/5e（update dry-run 计划面）
  ——**隔离 worktree 16/16 绿**（基于 c7d6e56=一百四十一收口后 HEAD）。

## [Phase④] - 2026-10-05 · 批次一百四十一 · 终报写边界坍缩（一百三十八收尾批）

### Changed
- **写边界坍缩**：`SetSessionFinalReport`/`SetSessionFinalReportWithJSON` 两 setter 删除，
  坍缩为 `SetSessionFinal`（`reportJSON *string`：nil=文案轮清投影、非 nil=协议轮双写）+
  私有 `updateFinalColumns` 单一更新构造（恒双列单 UPDATE，不存在只写一列的代码路径）；
  `FinalizeSession` 同签名收编（tx 内复用同一构造）——「文案轮必须清投影」从注释纪律
  变成类型签名，`nil` 与 `""` 在签名上就是两种语义。
- **一百三十八漏网写入口缺陷修正**（盘点发现，非纯重构）：
  ① `recovery.go finishRecoveredSession`（恢复重入成功收敛）此前只写 Markdown 不写
  JSON——恢复路径机器面丢失，补 `json.Marshal` 双写；② `recovery.go` 恢复判死两处经
  `FinalizeSession` 只写 Markdown，旧成功轮 JSON 残留=「Markdown=会话失败、JSON=旧
  报告」口径分叉，随新签名清投影；③ `queue.go finalizeBudgetExhausted` 预算收敛轮
  （终态 succeeded）Markdown 带本轮产物而 JSON 不带/残留全凭巧合，现 `final != nil`
  即双写（巧合变契约），降级占位（final=nil）按文案轮清投影。
- 调用点 12 处全部过新契约（finalize.go×7 / recovery.go×4 / queue.go×1）；
  `model.FinalReportJSON` 注释口径改指新写边界。

### Tests
- repo 三态语义表测试（nil 清投影/非 nil 双写/status 恒不动）+ `FinalizeSession`
  事务内同契约 + 弱不变量守门（投影非空 ⇒ Markdown 非空，防未来新写点绕过）；
  e2e 全量 839/0（A72/A73 目标驻留与恢复族实弹覆盖）。

## [Phase④] - 2026-10-05 · 批次一百四十 · hub 分发面行业对标二（G1 按值传输+G4b 发布侧扫描）

### Added
- **按值上传通道（G1，P0 清账）**：插件 `install`/`upgrade` 端点收 multipart zip
  直传（handler 按 Content-Type 分流，复用 UploadFile 前车之鉴的手工解析口径）；
  service 侧 `InstallUpload`/`UpgradeUpload`（**独立文件 plugin_upload.go**——
  plugin_svc 有并行批次悬置 diff，git add 文件级避让）落 `_staging` 临时 zip 后
  复用同一原子管线（50MB 上限，size 预检+落盘核数双闸防伪造长度）。远端/容器部署
  装包不再要求与服务器同机拷文件。
- **markettool `install --upload`**：包目录现场 zipDir 打包（单层包目录形态，root=
  插件名；目录名无关——服务端按包内 pack.yaml 定名）multipart POST；`--expert`
  迷你包同链路可用；`--dest` 模式拒绝该旗标。
- **控制台 zip 直传**：插件页安装弹窗双通道（上传 zip / 服务端路径二选一，安装与
  「…」升级共用）；api 层复用批次八十三 postForm 助手。
- **发布侧内容扫描（G4b，hub 仓）**：validator 新增 scanDangerous——pipe-to-shell
  （curl|sh）、`rm -rf /`、中英注入短语、凭证文件直读五类启发式；**分档实弹校准**：
  正文 .md 命中=WARN（oo-devops 现存 4 处合法安装指引零误伤），`changes/` 变更块
  （受审执行通道实际执行面）任何命中升 ERROR。实弹 error 28 不变、warning 22→26。

### Verification
- service 上传三测（直传安装/升级+超限空体伪造长度拒绝）；markettool 套件绿（新增
  --upload 拒 --dest/multipart 体形态/桩服务全链三测）；hub validator 套件绿（
  scanDangerous 分档回归）；web tsc 绿+console-build 与 go build 成对；
  e2e-expert-install.sh 沙盘补 5b（--upload 直传自动转升级）/5c（控制台同端点
  curl -F 同形态）两断言——**隔离 worktree 实弹**（共享树被一百三十八在途暂态红
  占用：scheduler 引用未落 repo.SetSessionFinalReport，按家法 worktree 验证）。

## [Phase④] - 2026-10-05 · 批次一百三十九 · hub 索引面与版本落账（分发面行业对标 P1）

### Added
- **hub 索引面（G2 发现面）**：`bq-markettool index-gen -hub <hub仓>` 生成 hub 仓根
  `index.json` 机器可读索引（name/version/api_version/description/experts/构成计数，
  对标 Claude Code marketplace.json）；`search`（关键词 AND 检索，缺索引自动降级
  现场扫描=旧 hub 兼容）与 `info`（单包详情：构成/专家闭包摘要+可安装性/凭证前提）
  两个消费子命令。安装正确性不依赖索引（install 仍现扫目录），索引漂移只损检索。
- **outdated 对照面（G5 更新面）**：`bq-markettool outdated -url <hub>
  (--api HOST | --dest EXPERTS_DIR)`——已装包 vs hub 远端版本对照；整包按名对，
  专家级迷你包按血缘 `derived_from` 对源包版本；semver 点分可解析才报方向
  （可升级/本地超前），日期串等不可比版本只报「不同请人工比对」；core 行标注
  「升级=社区接管」。升级路径不变：重跑 install（探测登记面自动转 upgrade）。
- **版本落账（G3）**：install 装前把 `resolved_ref`/`resolved_commit`/`pack_version`
  并入 provenance.json（map 合并保留既有字段如 source/derived_from；空 ref/commit
  删键防换源残账；在 verifyLockAt 之后——锁校验针对 hub 原件）；派生迷你包经
  deriveExpertPack 承接同字段——装完可回答「装的是哪个 commit」，outdated/血缘
  漂移提示消费该账。

### Changed
- hub 仓配套（yi-nology/bianque-hub）：`index.json` 落仓（9 包）；validator 新增
  `checkIndex` 对账门禁（漏包/多录/版本漂移=ERROR，缺索引=WARN 渐进采用；外部
  PR 手改索引 version 一行可过门，全量刷新维护者收口）；README 索引与检索段+
  CONTRIBUTING 索引维护口径。
- markettool usage 头部修正（收割管线退役后仍残留「OpenOcta 三注册表镜像」措辞）。

### Verification
- markettool 全套单测绿（新增 9 个索引面用例：index-gen 产物/索引优先+降级/检索
  过滤/semver 不可比口径/outdated 双模式+血缘/落账合并与删键/迷你包承接）；
  hub validator 套件绿（新增对账门禁回归：缺 WARN/一致静默/漂移 ERROR/多录漏包
  双 ERROR）；实弹：真实 hub index-gen 9 包、search k8s 命中 3 包、outdated 空面
  口径；validator 实弹 stash 对比（改动前后 28 error/22 warning 一致——oo-devops
  存量脱敏红在途归一百三十七，非本批引入）。

## [Phase④] - 2026-10-05 · 批次一百三十八 · 终报生成面对标补救（证据引用/JSON 真身/严重度/受众双档/版本尾迹）

### Added
- **证据可回溯（P1-1）**：`evidence[].id` 确定性挂号（`<agent>#E<n>`，ParseReport 三通道
  统一挂号；聚合逐子报告补挂+末尾兜底）；`verdicts[].evidence_ids` 结构化引用（合议指令
  增引用契约，宁缺勿造）；合并后 `CheckEvidenceRefs` 引用完整性 logf 留痕；完整档渲染
  证据带编号、裁决带证据引用——「引用证据说理」从 prompt 软要求升级为结构化通道。
- **severity/impact_scopes 结构化（P2-1）**：报告新增严重度枚举（info|low|medium|high|
  critical，空=未评估）与受影响对象清单；聚合取最高（只升不降）+清单去重；dispute 钳制
  与 confidence 同钳 ≤medium；validate warn 级白名单；渲染新增严重度/受影响对象行。
- **RenderView 受众双档（P2-2 协议面）**：full=历史行为零漂移；summary 省证据明细/步骤/
  风险回退，保留结论/严重度/裁决 stance（管理层/通知面）。API `view` 参数需 hz IDL 扩
  字段，随控制台摘要入口另批接线（挂账）。
- **终报覆写版本尾迹（P2-3）**：成功收尾覆写非空且不同的旧报告时发 `report_superseded`
  事件（bq_event 持久化，头/新头部摘录防大字段）——控制台回放可拼终报历史版本链。

### Changed
- **终报机器可读真身（P1-2）**：`bq_session.final_report_json` 新列（AutoMigrate 自迁移），
  成功收尾与 Markdown 同源双写（`SetSessionFinalReportWithJSON`）；文案路径
  （失败/取消/超时/接管）写 Markdown 同时清 JSON——禁「Markdown=已取消、JSON=旧成功
  报告」口径分叉。对标 HolmesGPT 全 JSON first-class：下游自动化/工单回写不再扒
  Markdown 或拼环节散件。

## [Phase④] - 2026-10-05 · 批次一百三十七 · oo-devops 迁 hub 落地+收割管线退役

### Changed
- **oo-devops 迁入 bianque-hub**（hub main 0e421e3）：`packs/oo-devops/`（25 专家/189
  技能/7 MCP 声明）成为内容唯一编辑点；形态=A 案 b 形态——**不进 seed-sync 白名单**，
  缺省足迹不变，可选装（zip 打包走控制台安装 bundle），随时可升级为进白名单全量分发。
- **收割管线全面退役**：`cmd/bq-markettool` harvest/convert/convert_match/convert_types/
  registry/mcp/zip 七文件与 main.go 分发、Makefile market-* targets、plugin_svc
  mirrorDir/MarketEntries/zipExists、`/api/v1/market/entries` 路由+handler+IDL 三处、
  run.go 装配、`market/` 目录、e2e P11 市场浏览断言、web 死客户端。**保留** hub 桥
  （install/seed-sync/a2a-import/conf-merge/pack-expert）；「source=market」来源词表
  保留（已装机 provenance 判定不变）。执行存档见 docs/OO_DEVOPS_MIGRATION_RUNBOOK.md。

## [Phase④] - 2026-10-05 · 批次一百三十四/一百三十五/一百三十六 · 挂账清欠三连（浮层治本/诊断大脑/材料面）

### 一百三十四 · 执行进程浮层二轮不更新（治本）+台账卫生
- **清单提醒补三时点指令**（todos.go FormatTodos+todo_plan 工具 Desc）：新任务先重建
  清单/做完一项立即标 done/输出最终答复前全部收口 done——2026-10-02 实弹（第二轮模型
  整轮不调 todo_plan、浮层挂轮 1 旧清单）的取证修法①落地，治本一条收口两症状。
- **浮层沿用标注**（TodoProgressPanel）：最新 todo_updated 之后出现过 user_input
  （新轮已开、清单未更新）→ 降透明+「沿用上轮」徽标，旧清单不再伪装当前进度。
- 台账卫生：BATCHES 一百二十三行勘正（实为已随 a113051 发版）+10 个 /tmp 旧部署
  worktree 清理。附带核验：报告 steps 双编号缺陷已被并行批次修复双侧落地（Go Render
  与前端 planReport 同正则剥编号）——该挂账销账。

### 一百三十五 · 诊断大脑观测台一期（参考 evolve 观测台）
- **memory_recalled 事件补缺**：分层记忆召回此前只有 DB Hits 滞后计数无事件——runner
  新增 OnMemoryRecall 回调（召回装配非空时），调度器发布 memory_recalled（chars/
  preview），观测台海马区数据源就位。
- **BrainView 会话级观测台**：矢状面 SVG 九脑区（丘脑意图路由/前额叶调度/基底节审批/
  眶额叶合议/杏仁核告警守卫/海马记忆/前瞻目标/小脑工具/语言区报告），纯前端从事件窗
  派生；编码纪律=颜色是解剖分组（身份）、半径+光晕是活跃度量级（刻意不画状态色）；
  丘脑投射线=意图路由通路；**回放 scrubber**（事件轴逐帧回放，evolve 没有的历史会话
  增强）；+N 徽标/悬停卡/点选详情。会话页头部「大脑」入口全屏抽屉，历史会话可看。

### 一百三十六 · 材料与编排面
- **TDAI 三容器 compose 模板**（deploy/compose/tdai-memory.yml）：memory-core/hub/
  proxy，--profile memory 缺省不拉起、端口 127.0.0.1、应用侧零接线；生命周期三坑
  （admin key/GATEWAY_API_KEY 必空/KNOWLEDGE_SERVICE_KEY）与镜像钉版/daocloud 可达性
  待实测项显式头注。
- **oo-devops 迁 hub A 案 runbook**（docs/OO_DEVOPS_MIGRATION_RUNBOOK.md）：再生链
  本机实证（25 专家/189 技能/7 MCP，pack-lint 过）、管线保留理由（唯一再生路径）、
  迁移六步+扰动面清单、**关键决策点**=是否随 seed 缺省分发（产品级足迹）待拍板。
- **n8n ACL 归因材料固化**（docs/OPS_N8N_ACL_20261005.md）：给网管的证据链入仓。

## [Phase④] - 2026-10-05 · 批次一百三十三 · checkpoint 恢复面补救：实例心跳租约+恢复冲突显式分类

### Added
- **实例心跳租约（对标 CubePlex touch_run_heartbeat）**：新表 `bq_instance_heartbeat`，
  每副本后台 15s 一拍 upsert（启动即拍，重建租约快）。`RecoverInterrupted` 判定分两路：
  owner=本副本/空仍走事件静默（hostname 稳定的副本重启后由自己收割旧孤儿——重启后
  心跳新鲜的是新进程，免检只适用于他副本，自副本静默恰是孤儿安全网）；owner=他副本
  先看租约——心跳新鲜免检（**关键修复：长 LLM 调用/慢工具的事件静默期不再被他副本
  按 30m 死主阈值误收**）、租约过期（TTL+30s 宽限）不等静默立即回收（by=dead-lease）、
  无心跳行回落存量事件静默（滚动升级/心跳面读失败降级兼容）。conf `cluster.lease_ttl`
  （0=缺省 60s，负=关闭心跳面）。
- **恢复面冲突分类（对标 CubePlex ResumeNoPending/InFlight/StaleState）**：取消/续跑/
  队列执行面六处冲突点从「一律 409+文案」改为稳定 biz_code（4090=NoPending 无待处置
  对象/4091=InFlight 他方流程处理中/4092=StaleState 状态翻动重试），HTTP 恒 409；
  控制台/IM/webhook 消费者按 code 分流不再解析文案。code 为新增值段，前端只匹配
  401/404，无破坏面。

### Changed
- 恢复循环死主回收消息区分口径（事件静默 vs 心跳丢失），观测 by 标记补
  recovery:dead-lease。
- **追加：被中断环节工具产出抢救（P3 落地）**：interruptedStepsNote 补 includeRunning
  形参——恢复收敛路径在孤儿清算前置抓清单（此前只认 interrupted 态，恢复路径孤儿
 环节根本不进失败报告，清算后即 failed 永远抓不到）；并从 bq_event 按 step_id 抢救
  已完成 tool_result（调用次数+末尾 3 条产出片段，CapInterruptedTool=160），续跑轮
  据此判断证据已采到可跳过重采，全文仍在时间线可回放。生成中 token 级快照仍评估为
  复杂度/收益不成比例，不排期。

## [Phase④] - 2026-10-05 · 批次一百三十二 · 合议收官：多建议保全+golden 冲突用例

### Changed
- **Aggregate Phase② 多建议保全（preserveDroppedRecs）**：聚合维持单执行建议载体
  （协议/审批面/执行链按单建议设计，多建议合并不改载体）——未入聚合的异标执行建议
  逐份写 Followup+needs_followup 双写（By=建议来源、Why 记被采纳来源可溯源），合议/
  注入视图/方案环节/终报跟进栏均可见，此前静默丢弃是信息缺口。步集同源（recStepsKey
  同）=同标的共识不写防噪音。与批次一百二十八选边互补：选边管「终报携带谁的建议」，
  保全管「落选建议可被谁看见」。
- **金标准补合议冲突用例 ×3**（cases.tsv，真实 LLM 跑分面）：consensus-cross-domain
  （多域各给执行建议→action/semantic_conflict 门+选边+保全全链）、consensus-single-
  strong（单建议直达审批的 actionable_no_conflict 形态基准）、consensus-divergent-
  signals（信号矛盾诱导低置信+诚实信号校准，期待 low+补采清单而非编造）。
- **evalgolden -only 定向旗标**：id 子串过滤，补冲突类用例不重烧全量额度；可与断点
  续跑（BQ_EVAL_OUT 复用）叠加。

## [Phase④] - 2026-10-05 · 批次一百三十一 · 合议批四：收口四件（铁律补口/注释勘误/口径守门/合议卡展示）

### Changed
- **选边候选排除合议自身（「合议无执行权」防御补口）**：judgeEndorsedSlug 候选循环
  显式跳过 JudgeSlug——若合议 LLM 越权自产 recommendation 且 verdicts 含对自身 adopt，
  此前可经选边回流终报绕开 mergeJudge 的建议剥离；铁律边界不做概率假设，测试钉住。
- **前端合议卡补全（用户面）**：VerdictCard 补 trigger（触发门人话：建议互斥/置信度
  分裂/低置信/同型异标/处置与无恙矛盾…，词表 VERDICT_TRIGGER_META）、calibration
  （置信度已钳制/已回退）、coverage_gap（漏裁补记·N）三个标记；timeline.ts verdict
  载荷类型同步扩展，异常形态（非字符串/非数组）一律 undefined 不炸。用户从此在会话
  页看得见「为什么触发合议、置信度是否被引擎钳过、有没有漏裁补记」。
- **三处口径漂移守门**（批次一百二十七模板变量守门同型先例）：TestVerdictJudgeScope-
  Consistency 钉住「只读复核合法化」口径在引擎指令与 seed persona 两处的关键短语
  （只读复核/不重新诊断/不产出新方案+注入防线节在位），改一边忘一边在测试炸。

### Fixed
- 批次一百二十八两处注释勘误：applyJudgeEndorsement 与 flows 两处「事件 source_slug
  随新来源生效」与实际时序不符（verdict_judged 事件在合议环节内发布、先于选边发生）
  ——provenance 以终报 summary/followups 为准，事件 source_slug 恒为原来源。

## [Phase④] - 2026-10-05 · 批次一百三十 · 合议批三：残余盲区收口（同域处置vs无恙窄门+缺省档细分）

### Changed
- **同域「处置 vs 明确无恙」窄门 `benign_conflict`**：批二残余盲区中可确定性收口的
  部分——一份带执行建议、另一份同域（Domain 非空且相同）结论词面明确断言无恙
  （benignVerdictRe 全称无恙词表：未见异常/无异常/一切正常/运行正常/无需处置…，
  裸「正常」不入表防局部陈述误伤）→ 触发合议仲裁。跨域 benign+actionable 是正常
  互补（内存无恙+CPU 异常可同真）不触发——同域约束是本门与「误报风暴」之间的分界；
  词面误报由「同域+全称词表」双重收窄，rare 路径成本=一次合议调用，fail-open 不变。
- **触发门缺省档细分**：带执行建议却无任何分歧信号的集合从 no_conflict_signal 拆出
  `actionable_no_conflict`——「建议直进终报未经合议」暴露面的量化口径（批二挂账的
  「等 trigger 指标跑出线上数据」即此数据，本批直接把口径做细）；纯只读集保留
  no_conflict_signal。指标 Help 同步两批新门标签。

### Fixed
- 触发门优先级注释同步（…> 同型异标 > 同域处置vs无恙 > 无分歧信号）；真值表补
  四案（同域触发/跨域不触发/域缺省不判/无恙词面无建议集）。

## [Phase④] - 2026-10-04 · 批次一百二十九 · 合议批二：身份口径统一+语义盲区收窄

### Changed
- **合议身份口径统一（只读复核合法化）**：seed 授 4 只读工具+max_iterations=8
  「复核上限」是原设计意图，与引擎指令「不采集新数据」、persona「不重新诊断」三处
  打架致真实 LLM 行为随缘——统一为「存疑数据点可仅用只读工具小作核实（只读复核），
  禁重开诊断/产出新结论/新建议/大规模重采」。合议指令与 seed persona（verdict-judge.md
  新增「只读复核边界」节）、yaml 注释三处同源；校准硬约束（上调限一级+诚实信号）与
  「合议无执行权限」边界不变。
- **触发门语义盲区收窄（同型异标窄门 `semantic_conflict`）**：action 枚举只分
  tune|kill_and_restart 两档——A 建议重启进程 X、B 建议重启服务 Y 的「同型不同标」
  结论互斥此前是 action_conflict 检测的确定性盲区（聚合静默取首个进终报）。新门：
  ≥2 份执行建议枚举同型且步集（标的指纹 `recStepsKey`，排序拼接）不完全一致 →
  交合议 LLM 语义仲裁；步集全同=同一标的共识不裁（FORCE_APPROVAL 类夹具/真实共识
  零扰动）。rare 路径成本=一次合议调用，fail-open 语义不变；trigger 指标自动覆盖
  新门（语义盲区量从此可观测）。

### Fixed
- 触发门优先级注释同步（建议互斥 > 置信度分裂 > 低置信 > 同型异标 > 无分歧信号）；
  真值表测试补三案（同型异标触发/同型同标不触发/无步集视为异标）。

## [Phase④] - 2026-10-04 · 批次一百二十八 · 合议精准度补救（证据档位/选边/覆盖校验/观测面）

### Changed
- **合议证据档位**（runner/artifacts_view.go + RunRequest.ArtifactsView）：注入视图
  加消费者分级——下游专家维持 standard 摘要档（证据首 2 条/160 rune）；合议步传
  evidence 档（首 6 条/400 rune，对齐 clipForJudge 原边界），修掉批次一百二十七的
  副作用：指令要求「逐份裁决引用证据说理/按证据强度裁决」的合议被统一摘要档断粮。
  未知档位一律回落 standard，总字节预算闸照旧生效。
- **裁决选边落终报**（judgeEndorsedSlug/applyJudgeEndorsement + fault_chain/
  pack_chain 两流接入）：recSource 被 dispute 且恰有唯一另一份被 adopt 的带执行建议
  报告时，终报建议换为被采信方（建议仍来自子报告，「合议无执行权限」边界不变），
  Followup+summary 留痕 provenance，recSource 随选边更新（下游 dispute 钳制与事件
  source_slug 同步）。reject 不选边——阻塞牙齿（judgeBlocksAutoExec）不被中和。
- **verdicts 覆盖校验**（uncoveredSlugs）：persona 要求「逐份不漏」首次有引擎侧兜底
  ——漏裁报告从严按 dispute 补记（条目显式标注引擎来源），recSource 恰被漏裁时
  judgeBlocksAutoExec 不再被「漏写」静默绕过；verdict_judged 事件增 coverage_gap。
- **观测面三件**：`bianque_verdict_trigger_total` 触发门分布指标（run/skip 各路径
  统一计数，语义冲突盲区量化口径）；校准钳制随事件 calibration 字段留痕
  （clamped_over/clamped_no_signal，「合议自我抬轿率」统计口径）；裁剪丢弃数显式
  写进合议指令（>8 份时不再静默缺份）。

### Fixed
- 合议指令「逐份不漏」措辞与覆盖校验闭环（此前仅 persona 软约束）；选边与阻塞判定
  次序契约钉死在 flows 注释与单测（TestJudgeEndorsedSlug/TestApplyJudgeEndorsement）。

## [Phase④] - 2026-10-04 · 批次一百二十七 · 多专家接力注入面升级（对标 ZCode/Codex subagent 形态）

### Changed
- **artifacts 分级摘要视图**（runner/artifacts_view.go）：下游专家 prompt 的「上游蒸馏
  产物」从全量 JSON MarshalIndent 直灌改为结构化摘要块——每份上游报告渲染「检测对象
  与上下文（跨轮历史通道，全量保留）/结论/摘要/干了啥（executed_steps）/建议动作/
  待跟进/证据首 2 条+计数」，evidence 与 charts 全文退出注入面（消费方是 Aggregate/
  合议代码路径与会话环节台账，不经下游 prompt）。
- **注入总预算**：`scheduler.artifacts_budget`（缺省 120KB，对标 ZCode Agent 工具
  maxInlineBytes；负=不限）——超限从最旧报告起降级为单行（近的保全量），极端场景
  rune 安全截断收尾。
- **报告元数据信封**（`Report.Meta`）：环节耗时/工具调用数/LLM 轮次由引擎回填
  （steps_llm 收口处），随报告落库并在注入视图披露——信封级质量信号与报告内容分离。
- **结构化接力指令**（`Report.Followups` + 模板变量 `{{followups}}`）：合议否决
  （annotateJudgeVeto）与链闸终止改双写结构化 Followup{By/What/Why}，Aggregate/
  mergeJudge 按 evidence 同款语义透传合并；链模板指令可 `{{followups}}` 点名引用
  最近报告的待跟进事项。needs_followup 字符串字段保留双写（前端跟进作栏后撤）；
  两字段均不进 LLM 输出协议（防线段字段清单与 repair 层不收）。

### Fixed
- **跨轮历史接力保真**：勘探实弹发现 Symptom（`symptomLine(host, flowInput)`）是
  跨轮对话历史进链中专家的唯一通道（链节点 instruction 为模板固定文本）——摘要视图
  对该字段按 4200 rune 上限全量渲染（TestMultiTurnQueueAndAutoContinue 钉住语义），
  不随 evidence/charts 一起降级。
- **seed-sync 锁时序修复**（实弹）：writeSkillsLock 原在 applySync 之前执行——新增
  包（ADD 项）落盘晚于刷锁，锁永远缺新包条目（chain-starter 首发 3 条全漏），而
  pack-lint 只对锁内条目验哈希、缺失方向不设防，恰构成注释所要防的「seed 与锁漂移
  静默上车」。改为 apply 后重刷；回归断言进 TestCmdSeedSyncDryRunNoTouch。
- **链模板变量拼写守门**（TestSeedChainTemplateVariablesKnown）：chainRender 用
  Replacer 精确匹配，拼错占位符会按字面量进下游 prompt 且无任何层报错——装载级
  测试校验全部链模板变量 ∈ {input,host,summary,followups}，引擎加变量时同步扩充。
- **hub 内容增强**（c863add，GitHub main）：chain-starter 0.1.1 链模板点名
  `{{host}}/{{summary}}/{{followups}}` 并补变量词表头注；seed 快照同步带入
  （seed slug 计数断言补账 25→27），mock 实例实弹两步链收敛验证。

## [Phase④] - 2026-10-04 · 批次一百二十六 · 批次一百一十八遗留清账（控制台词条/e2e 全量/端口守卫）

### Changed
- **意图路由卡词条补齐**（IntentRouteCard）：决策树 LAYER_NAMES 补 semantic（语义向量）/
  mode（模式判定），路由来源 SOURCE_PLAIN 补 semantic/mode/entry，槽位来源补 rule——
  批次一百一十八语义层与追问轮 handoff 面的决策树在控制台不再露英文原词（遗留清单 ①）。
- **CHANGELOG 补账**：批次一百一十八（意图路由对标行业八项）与一百二十二（假 embedding
  关闸）条目回填。
- **e2e 全量清账**（遗留清单 ① 之首）：8980 端口全量 **PASS=840 FAIL=0**——批次一百一十九
  以来首次全量绿，语义层关闸态+显式域词优先修复+追问轮 handoff 面全链实证。

### Fixed
- **e2e 外层端口保留段守卫**（实弹：外层 8973 撞 A95 段硬编码 `kill_port 8973` → 主实例
  被杀无人重启，其后 A97/A98 主实例/CH 全线空错误串假红；差集 8945 全绿留痕归因非产品
  回归）。脚本启动校验保留段（段内固定口已扩至 8976：A92=8970/A94=8972/A95=8973+MCP 口
  8976/A98=8975/夹具 18940·18944/假 IdP 18949），撞上即 FATAL 退出；外层安全区改
  **8977+**（AGENTS.md 同步，「8972+」旧建议作废）。顺手修 EXIT trap 在守卫早退时引用
  未定义 E2E_BIN 的 set -u 噪音；守卫自身两次踩中 bash 3.2 多字节炸弹（`$VAR）`/`$VAR——`
  全角紧邻），按纪律 `${VAR}` 花括号形态收口。

## [Phase④] - 2026-10-04 · 批次一百二十五 · 侧栏信息架构学 ZCode 收敛

### Changed
- **平台/管理十二项收编设置页**：专家/插件市场/诊断链/IM 通道/事件源/工单源/记忆档案/
  凭证/访问日志/邀请码/团队/评测从侧栏撤出，收编为设置页左菜单「能力/集成/管理」三段
  （routes.ts group=settings 单源，角色可见性规则与旧侧栏同源：匿名不可见、非 admin 隐
  adminOnly 项）。侧栏收敛为 ZCode 式极简形态：新建诊断 + 会话历史 + 工作台五项。
- **旧资产深链统一翻译**：`#/experts` 等旧键经 assetNavStore 的 settingsHashOf 翻译为
  `#/settings?tab=<key>`（navigate/首载/hashchange 三处同一翻译点，replaceState 重写不留
  中间历史），外链/自动化回链不断；`#/settings?tab=` 的 query 不被规范化抹掉（曾把页面
  打回外观，测试钉死）。
- **导航图标单源**：navIcons.tsx 供给侧栏工作台组与设置页资产段菜单；TopBar 设置页标题
  跟随资产段（`设置 · 专家`）；设置内容区新增全宽嵌入壳（.settings-embed）承载原整页
  视图，860px 表单列仅服务基础五键。

## [Phase④] - 2026-10-04 · 批次一百二十四 · 侧栏会话列表全视图单源

### Changed
- **侧栏双形态分叉根治**（批次一百零五遗留）：「非会话页顶部紧凑最近会话块 / 会话页
  底部完整历史」两套会话面统一为 SessionHistory 全视图常驻顶部（新建诊断下方，导航
  三段随之下沉）——任何页面同位置同形态，消除切页时的位置/行形态/信息结构三重跳变。
- **RecentSessions 撤除**：组件与样式块删除；行点击统一走 assetNav.openSession
  （非会话页点击行即跳会话页并选中，会话页语义不变）；`/` 聚焦过滤框随常驻化升格为
  全局快捷键。

## [Phase④] - 2026-10-04 · 批次一百二十四 · 215 embedding 自建上线 + 已知问题清账

### Added
- **215 自建 TEI embedding 上线**（独立容器 + 内存护栏 + ORT 后端 bge-small-zh-v1.5
  512d）：语义路由层校准开闸（min_score 0.60=负类零误接管档，bq-routecheck -semantic
  实扫）；装配时语义面自混淆审计启动 WARN（近邻条目对显形）；routecheck 校准输出增
  自混淆审计段；运维 runbook docs/EMBEDDING_RUNBOOK.md（部署/校准/开闸/观察期审计/
  已知坑全记录）。

### Fixed
- **webhook 事件保留 DELETE 恒败**（repo_webhook）：int64 秒值直喂 timestamptz 列
  报 "cannot find encode plan"、事件表无限增长——签名改 time.Time（生产日志实弹）。
- scheduler_test 死赋值（SA4006）/acp 测试变量声明（S1021）/bq-kbclean 错误文案
  （ST1005）。

### Changed
- golangci errcheck 豁免登记迁移 v2 正确键位（原 issues.exclude-rules 实为 inert）。

## [Phase④] - 2026-10-04 · 批次一百二十三 · 测评全量修复（语义层/守卫/卫生件）

### Changed
- **语义层澄清恢复豁免**（route.go，假 embedding 事件的结构性收口）：挂起态消解后的
  重选路不再被语义层弱命中劫持——`Source=semantic` 的胜者视同「无真实路由」回落挂起
  前原决策点（pendingTerm/pendingTarget 两处恢复条件+胜者降级对齐）。语义层重开+校准
  后此 class 的误劫持不再复发。
- **golden 扩充 19→26 例**：假 embedding 事件全部 fixture 入册（A1/A13/A20/A25 直达
  组），语义层重开后此组仍须绿——语义接管不得劫持词面确定性路由。
- **LLM 档案出站守卫前移**（settings_llm）：Update/Test 的 base_url 过 `netguard.CheckURL`
  （(true,true)=内网自建网关合法，链路本地/云元数据恒拒）——同 alert 回调/凭证探测纪律。
- **语义层未校准激活 WARN**（run.go）：min_score 未显式配置时启动告警并给出校准命令。
- **工程卫生**：golangci 迁移 v2 失效旧键（issues.exclude-rules→linters.exclusions，
  原 _test.go 豁免实为 inert）+errcheck 惯例豁免登记（Close/flag.Parse/os.Remove/
  Fprint 四类带论证）+残项 `_ =` 显式化；`.gitignore` 补 bq-routecheck 产物；BATCHES.md
  批次号领用台账+AGENTS 纪律行（撞号一天五连在案）；e2e ar-big 生成行 python 语法修复。
- **测试**：EvalsView 组件测试补课（重写批后唯一无保护的前端件）；前端 268/268。

### Fixed
- e2e ar-big.json 生成行 `python3 -c` 内嵌 shell 语法的陈年旧疤（测试此前靠空文件
  碰巧 400 通过）。

## [Phase④] - 2026-10-04 · 批次一百二十二 · 假 embedding 语义层关闸（实弹 23 红归因）

### Fixed
- **config-local 显式 `enabled:false` 关停语义路由层**（409315d）：config-local 的
  rag.embedding 残留 Milvus 调试期假服务（127.0.0.1:18999 常量向量），批次一百一十八
  语义层「配置齐即激活」对着假向量接管 golden 路由（demo集群→host-quick-audit、
  负载→rootcause 等 23 断言红）。修复后全量 e2e 8945：PASS=840 FAIL=0（历史最高，
  A1/直达×3/P4 路由/A36/A47 全转绿）；生产 215 无 rag.embedding 配置=语义层事实旁路。
- 治理沉淀：AGENTS.md 新增「配置齐即激活须显性化」硬纪律 + rag.embedding 双主人
  （RAG 索引/意图语义）schema 注释互指。

## [Phase④] - 2026-10-04 · 批次一百二十一 · 质量收敛（设计模式/深度优化/lint 清账/装载骨架）

### Changed
- **后端注册表/策略收口**：IM 通道 kind 四处事实合一 `channelKindRegistry`（分发/工厂/
  解密投影/词表派生单源）；notifier payload builder 策略表（未知渠道回落 raw 透传）；
  webhook 过滤算子注册表（校验词表由键派生，校验与执行永不分叉）；链条件算子
  `chainWhenOps`。
- **谓词单源**：`model.IsSessionTerminal`/`IsSessionReopenable`（可续跑=终态剔除
  timed_out，语义非漂移）——9 处四元组字面量收口（通知扫描/取单回写/IM 轮询/删除
  准入/InjectInput/reopen CAS）。
- **链节点执行器合一**：主干与并行分支 ~25 行逐字双份复制 → `runAgentNode`（差异
  参数化；续跑复用/记录保持主干调用侧——并行分支不作续跑进度是既有语义）。
- **团队行级过滤单源**：`teamRowVisible`/`teamRowsVisible` 泛型收口 9 处 List 过滤
  （admin 全量前置短路语义保留）。
- **审批骨架合一**：`expiredFor` 红线谓词 + `commitDecision` 落定尾（CAS→settle）——
  守卫差异留各入口段（L4 首次确认「非终态提前成功」不适合责任链；六个审批测试文件
  红线覆盖在案）。
- **session_svc 拆分**：932 行 → session_svc（生命周期主干）/session_input（输入面）/
  session_meta（属性治理面）三文件，同包零行为变化。
- **前端**：EvalsView 收敛进 `api/evals.ts` 域模块+useListResource/usePolling（全项目
  唯一绕过 api 域模块的组件清零，401 静默口径统一）；`AuditItemView` 类型去重；
  `useNow` 收敛两份心跳时钟；EventTimeline 查找穷尽保护（去 default，新 kind 漏登记
  =编译错）+obsFindText 去重；`ChainNodeType` 单源钉图标/面板表；`useAsyncResource`
  泛化变体+Invites/Teams/Webhooks/Im 四视图接入（净删 ~90 行样板）；ShareButton 撤销
  busy 态补接线；SettingsView 存量 4 红修复（Tab 分层欠账：平台段需 admin 角色+hash
  深链前提）。
- **测试**：registries_test/chain_when_ops_test/status_test 锁测试 3 文件 8 函数
  （chainCmp eq 单侧归一、in 单串列表、exists 空 Value=期待存在等契约精确化）。

### Fixed
- staticcheck 真修 4 处（ekitretry nil Context→TODO、De Morgan 归一 teamRowVisible
  惯用法、Fprintf ×2）+ eslint 15 处清零（ShareButton 撤销 loading、EventTimeline
  memo 依赖两处真缺陷，余为未使用导入清理）。

## [Phase④] - 2026-10-03 · 批次一百一十九/一百二十 · 所有权转让 + 团队每日配额（可选件收官）

### Added
- **所有权转让**（批次一百一十九）：`POST /teams/:slug/transfer`（admin 或现任团队
  长，service 层 Viewer 裁决）——`bq_team.created_by` 锚点随迁（IsOwner 兜底随转）、
  owner 角色行重排（新主人升 owner/其余降 member）、旧主人无成员行补 member（可见性
  连续不静默失联）；新主人须既有成员（不隐式拉人）。TeamsView 转让按钮。
- **团队每日挂团配额**（批次一百二十）：conf `teams.daily_session_quota`（0=不限），
  闸在 SetSessionTeam 单点——admin 不限、非 admin 当日挂团数达上限 429；当日=本地
  时区零点起算（CountSessionsByTeamToday）；摘团不返还；**机创 stamp 路径不经闸**
  （IM/工单/自动化落团不静默丢单）。多团队共享部署的资源公平性杠杆。
- **测试**：TestTransferOwnership（非 owner 拒/非成员拒/锚点随迁/owner 切换/旧主人
  保成员/新主人可回转）+ TestTeamSessionQuota（admin 不限/第 3 挂 429/摘团不返还）；
  e2e A94f 断言块（转让闭环→新主人改名→旧主人 403→配额 1/2 过第 3 挂 429→admin
  不限）。

### Notes
- 知识库团队分片挂账跨仓：rag 在 agentkit（归属边界=运行时泛型），团队过滤需泛型
  Filter 穿会话上下文 + Milvus 标量字段迁移，属独立跨仓批次（设计要点已记）。

## [Phase④] - 2026-10-04 · 批次一百一十八 · 意图路由对标行业八项（A–H 全量落地）

### Added
- **embedding 语义路由层**（A）：条目路由描述向量化预计算（SetSemanticFace 复用
  rag.embedding 配置），classifyTail 头插语义层——cosine 过线即路由（layer=semantic
  全量留痕），同义改写不再依赖手补词表，命中省一次 LLM 分类调用；插拔闸门判定时点
  过滤、未装配/失败一律静默旁路，确定性链路照常兜底（零配置行为逐字节不变，测试
  门禁）；观测面 bianque_intent_semantic_total。
- **路由 golden 回归集+门禁**（B）：testdata/golden_routing.yaml 19 条事故用例 +
  TestGoldenRouting 门禁 + `cmd/bq-routecheck` CLI（-dir experts 检运行时副本；
  -semantic 校准模式=批量向量化+top-1 报告+阈值扫描，建议=负类零误接管档-0.05）。
- **pack-lint 路由词面卫生**（C）：lintRouteWordFace（warning 级）跨条目词重复/交叠 +
  拉丁 rune<4 + 中文过广词黑名单（P0 豁免）；seed 基线=零重复+8 条在册告警。
- **追问轮编排器选路面**（F，对标 2026 行业 handoff/supervisor）：多轮追问改主 LLM 以
  tool call 在专家+链目录（chain:<tail>）+concept+stay 候选上选路（desc 与路由表同源），
  粘性会话追加 stay（保持当前绑定，转派才是显式动作）；llmTried 防双 LLM 调用；构建/
  分类失败/低置信落回确定性路径——首轮、机器入口、确定性部署零变化。
- **意图路由 GenAI span + 成本档位注记**（G/H）。

### Changed
- **消歧挂起态 JSON 结构化**（E）：四态状态机显式化（disambig|term|done|target），
  ParsePendingState 三代一——新写入恒 JSON、存量前缀行懒解析兼容；列宽 64→256；
  e2e A47/A48/TG1/TG6 断言同步。
- **置信门槛配置化**（D）：intent.min_confidence 可配（原 0.6 常量），
  SetChatModel/SwapPlug/SetMinConfidence 三条热更路径收敛 rebuildLLMFace 单源
  （concept 伪路由随面重建补齐——收敛时漏加会静默丢概念出口）。
- **显式域词优先补齐词表尾段**（真缺陷顺手修，2026-09-21 审计拍板落地）：
  「k8s集群诊断:检查节点健康」不再被 patrol P1 泛词「健康」劫持；补齐时堵出两个语义
  缺口——否定守门（「没有内存泄漏」不算显式点名）+ 故障链统筹位（同句含链词时链先
  接管）。

## [Phase④] - 2026-10-03 · 批次一百一十七 · OIDC groups→team 同步 + 工单源控制台页（团队化收官）

### Added
- **OIDC groups 同步**（规划 P2）：conf `auth.oidc.team_sync`（enabled/group_prefix/
  auto_create，缺省关）；CompleteLogin 提取 claims["groups"]（宽松数组解析）；回调后
  `TeamSvc.SyncUserGroups` 映射入队——group 名 slug 化（非法字符折叠连字符）、前缀
  过滤、不存在按 AutoCreate 自动建（CreatedBy=oidc-sync）；**只增不删**（手工入队/
  团队长授予不受同步影响；同步=有益副作用非准入闸门，失败跳过不阻断登录）。
- **工单源控制台页**（批次一百零二端点补 UI）：TicketsView 新页（routes 集成组）——
  源 CRUD/启停/JQL 叠加/轮询间隔/jira 凭证下拉/团队字段（admin 空=全局、成员必选
  本队，守卫后端裁决）；api client tickets.ts。

## [Phase④] - 2026-10-03 · 批次一百一十六 · 链模板+评测集团队作用域（拍板「按资产」）

### Added
- **链模板挂团**（规划拍板点落定：链=用户创建的 workflow 资产而非内容包）：
  `bq_chain_template` 加可选 team_id（空=全局仅 admin；非空=本队链异队不可见）。
  建链放开 requireLogin（成员建本队链）；List 接 Viewer 过滤（pack 声明链=平台内容
  恒显不受影响）；Update/Delete/Enabled/Run 四写端点 `chainManageGuard`（全局仅
  admin/团队链本队成员）。包声明链不入本表不受影响。
- **评测集挂团**：`bq_eval_set` 加可选 team_id；Import TSV/JSON 扩参+`evalTeamGuard`
  （admin 全局/成员本队）；ListSets 接 Viewer 过滤+requireLogin 读面收口；运行/判分
  留平台（规划口径）。
- **控制台**：链 DAG 编辑器 creating 态团队下拉（admin 空=全局/成员必选本队）；
  EvalsView 导入表单团队字段；api/types 扩展。
- 组合根 SetTeams：ChainSvc/EvalSvc 注入。

### Notes
- 团队链按 slug 全局注册（启用后 automation/告警路由仍可跨队引用——slug 寻址是
  运行时面，团队化只覆盖管理面可见性与建改权）；导入 TSV 契约不变。

## [Phase④] - 2026-10-03 · 批次一百一十五 · 记忆团队维度（经验资产归属）

### Added
- **事实卡挂团**：`bq_memory_atom` 加可选 `team_id`（空=global 全员可召回；非空=
  团队经验，异队不可见）。
- **召回分层**：`RecallForTeam(host, cluster, teamID)`——global+本队 两层后置过滤
  （记忆库规模小无索引需求）；引擎召回闭包签名加 sessionID 首参（组合根按会话行
  查 team，engine 不感知团队语义，依赖方向不变）；未挂团会话=仅 global。
- **写入面**：CreateManual 加 team_id（挂团建卡须本队成员/admin，handler 守卫）；
  webhook sink=memory 事实卡随源落团（CreateFromEvent 扩 teamID 参）。
- **管理面**：List 接 Viewer 过滤（admin 全量/成员=global+本队）+requireLogin 读面
  收口；写面（deprecate/resolve）维持 admin。
- **测试**：`TestMemoryTeamScope`（三层卡可见性+召回冒烟）。

## [Phase④] - 2026-10-03 · 批次一百一十四 · 团队长角色与本队自治（自助闭环补环）

### Added
- **团队长角色**（批次一百零八规划落地）：`bq_team_member` 加 `role`（owner/member，
  gorm default:member 零值安全）；`IsOwner` 双源判定（owner 角色行 ∪ 建团者 CreatedBy
  兜底——存量团队零迁移）；`Owners` 名册（TeamView.owners 随视图下发）。
- **建团放开为登录自助**（自治闭环前提——原 requireAdmin 下 owner 恒为 admin 角色无
  意义）：CreateTeam 改 requireLogin，建团者即团队长；admin 恒超集。
- **owner 端点放宽**：新守卫 `requireTeamManager`（admin 恒可/owner 本队/authn 关闭
  放行）——teams 改名/删除/成员增删四端点从 requireAdmin 放宽；创建者与 owner 行
  不可移除（所有权锚点，转让所有权另批）。
- **GetTeam 单队详情端点**（新）：admin 恒可/登录成员查本队/非成员 403——owner 自治
  视图数据源（名册 List 仍 admin 专属）。
- **控制台**：teams 导航去 adminOnly（非 admin 可见本队视图）；TeamsView 双模式
  （admin 全量名册/非 admin myTeams→getTeam 本队视图）+ ★团队长标注（金色 Tag）+
  改名按钮（owner 可用）+建团按钮 admin 限定。
- **测试**：`TestTeamOwnerRole`（owner 双源判定/owner 行与创建者不可移除/普通成员
  可移除）；e2e A94e 断言块（dave 自助建团→加成员→owners 详情→非 owner 双 403→
  移除成员→改名→删空队 全闭环）。

### Notes
- 删团仍非空 409（owner 只能删空队，拍板采纳）；所有权转让、owner 行可视化管理
  （升级/降级成员角色）列后续批。
- gorm default:member 陷阱对冲：repo 写入恒显式带 Role 值，不走零值路径。

## [Phase④] - 2026-10-04 · 批次一百一十三 · e2e 夹具泄漏根治——CH 全族「会话未收敛」43 级联红清账

### Fixed
- **根因（e2e 脚本，非引擎）**：`start_bianque "$1"` 把段夹具 `export` 进脚本 shell
  永驻——A99 段（原 1604 行）带 `BQ_MOCK_PLAN=$PLAN_JSON` 重启主实例后无拔钉，后续
  「自带重启会洗掉夹具」的假设失效（重启是**继承**不是洗掉）：CH 段服务进程 init 读
  到夹具，mock 全部默认回复变成 `requires_execution:true` 待审批方案 → 链步骤产出
  执行建议 → DSL 条件判 else + 引擎注入 heal-plan/change-control 治理闭环 → 审批无人
  决策 → 会话永久卡 `waiting_approval`（wait_session 不视其为终态）→ CH-4/4b/4c/
  4d/5/6/8/9/10/R + K2 全族「会话未收敛」43 级联红。与 2026-10-02 A77 12 红同根因
  （当时逐点拔钉补丁，本次拔生成病根）。
- **根治**：`start_bianque` 段夹具改 `env "$1"` 前缀只进子进程环境，不再污染脚本
  shell——无 `$1` 的重启即真洗掉，整类泄漏（含未来新段）一次收口；
  `finish_bianque_at` 拔钉降级为防御纵深。
- **A29 去隐式耦合**：审批分支改可选（带夹具形态=批准后续跑/无夹具形态=直通
  succeeded，FR-11 契约只认「succeeded → automation_suggested」，两形态皆被断言
  覆盖）——此前该段靠泄漏夹具才有审批单。

### Verification
- 单实例沙盘双向复现：无夹具=链收敛全事件正确（branch=then/1/else/0 skip/
  notify_skipped）；带夹具=逐字节复现套件失败形态（waiting_approval + else +
  heal-plan/change-control 注入 + 挂起审批单）。
- 全量 e2e（worktree 隔离）：**806/5**（基线 768/43）——CH 全族 + K2 + A70/A72 全绿；
  剩余 A64/A86 空错误串=并行套件抢固定夹具端口（18940/18944）已归档签名。

### Notes
- 教训在案：库证据会被后续段主库重建冲掉，套件内取证须跑动中抓（CH 抓捕器：
  断言红出现即倾倒该会话 status/steps/events/approvals）。

## [Phase④] - 2026-10-03 · 批次一百一十二 · 告警路由+Webhook 事件源挂团（入口平面收官）

### Added
- **告警路由 DB 化**（批次一百一十二；复用 IM 通道九十三套路）：新表 `bq_alert_route`
  （severity/source/labels 匹配 + chain + team_id + enabled + origin），conf
  `alert.chain_routes` 降级一次性幂等 seed（origin=conf 保序，五元组签名判重），
  控制台此后单源。`matchChainRoute`（conf 注入）退役改 `matchRoute` 查库——id 升序
  首条命中；labels["chain"] 直指保持显式最高（无团队语义）。
- **命中路由落团**（入口挂团收官）：路由 TeamID 决定告警产出会话归属——链路径
  （tryChainSession）与默认路径（纯挂团路由 Chain 空=只落团不改路由）双路径后置
  stamp，失败 warnf 不吞告警；未命中路由=全局机器会话。
- **Webhook 事件源挂团**：`bq_webhook_source` 加可选 team_id；Create/Update/Delete/
  ResetSecret 接 Viewer 守卫（admin 任意含全局/成员限本队/整对象语义 team 空即回
  全局——成员降级被拒）；Ingest 产出会话随源落团 stamp；List 读面过滤+requireLogin。
- **管理面**：/api/v1/alert-routes 五端点（IDL alert.thrift+bianque.thrift 方法），
  写面守卫同入口平面；WebhooksView 页新增告警路由卡（启停/删除/团队下拉新建/纯挂团
  路由标）+事件源卡团队标签与表单团队下拉（admin 留空=全局/成员本队必选）。
- **测试**：路由匹配单测改 DB 版（catchall/停用行/坏 labels 行不炸主路径）+
  `TestAlertRouteTeamScope`（纯挂团路由 match 空 chain+team）+ conf seed 幂等保序 +
  `TestWebhookSourceTeamScope`（守卫三向/读过滤/Ingest 产出落团 stamp）；e2e A94d
  断言块（源/路由守卫三向、读过滤、Ingest 与告警双路径落团 sqlite 验、链缺失回落
  全局）；config-auth 补 alert.webhook_token（原端点 403 无法验落团）。

### Notes
- 批次号勘误：规划文档 P0 原编一百零七被并行「会话平面十项根治」占用，本批顺延为
  一百一十二（同日第四次撞号）。
- sink=memory 事实卡暂不落团（记忆团队维度=规划一百零九批）。

## [Phase④] - 2026-10-03 · 批次一百一十一 · outputSchema 客户端校验闭环（声明单源注册表）

### Changed
- **设计转向：声明不走线上**。原计划经 agentkit 目录层透传 outputSchema，勘探判死：
  mcp-go `ToolArgumentsSchema` 类型化反序列化丢 `anyOf`（有损——schema 常量全用
  anyOf 形态，线上通道不可用）；client 接口无原始请求逃生口，保真透传需重构建连层，
  风险配不上 SHOULD 级特性。改为**仓内声明单源**：`serverkit` 注册表
  （`(server, tool) → outputSchema`）——server 侧 `Registrar.Add` 自动挂接
  （手设不一致=注册即 panic，漂移在部署窗口暴露），bianque 消费侧 `protocol.ValidateStructured`
  据同表校验；同 Go 模块编译进双方，声明与消费不可能漂移。七处注册点手设声明撤销，
  agentkit 零改动、零发版。
- **客户端 SHOULD 校验落地**：`protocol.ValidateStructured`（santhosh-tekuri/jsonschema
  v6 升直接依赖，编译缓存按 schema 原文键）；接线两路程序化消费——`invokeMCPTool`
  骨架（host 探测/credential 连通性）与 `RealRun` 执行通道（`RealRunDeps.Executor`
  传执行通道键，同一通道覆盖 shell_execute 与受审变更两形态）。**漂移只观测不阻断**：
  `bianque_tool_schema_violations_total{server,tool}` 计数 + 执行通道 `schema_violation`
  warn 事件——text 镜像谓词兜底仍成立，宁可告警不断链。
- 契约文档「声明单源与客户端校验」登记。

## [Phase④] - 2026-10-03 · 批次一百一十 · outputSchema 声明面扩张（受审命令四件+会话管理）

### Changed
- **五工具补声明 outputSchema**（serverkit schema 注册表）：`run_readonly_command(_commands)`
  → `SchemaRunReadonly(Batch)`（裸载荷 ∪ 裸错误 dict——readonly/approved 系不经
  result.OK 包裹的形态如实声明）、`run_approved_command(_commands)` →
  `SchemaRunApproved(Batch)`（多恒在 approval_id）、`terminal_session` →
  `SchemaTerminalSession`（_ok/_err 信封，data 按 action 三形态 anyOf，SessionView
  五键全 required）。全部 `additionalProperties:false` 加牙齿。
- **对拍口径升级为真实序列化产物**：askops/terminalx 各自包内 conformance 测试以
  真实 payload struct 的 `result.Marshal` 产物对拍声明 schema（正例=成功/超时/截断/
  错误全谱，反例=缺恒在键/类型漂移/多余键/错信封形态全拒）——服务端 MUST conform
  的兜底从「手写形态」升级为「实际字节」。
- **盘点结论落档**（契约文档）：inventory/datasources/sysprobe/kbx/a2ax 为动态键或
  上游透传、securityx 为独立子信封、terminalx 文件/包/网络/系统管理器为 action
  分派异构载荷——均暂不声明，防止 schema 与实现脱节。

## [Phase④] - 2026-10-03 · 批次一百零九 · bianque-tools 全面重构（全 server 双写收口+裸错误信封单源+序列化归一）

### Changed
- **契约面全量收口（R1）**：datasources(25)/upgradeassessor(8)/scriptx(7)/sysprobe(6)/
  securityx(2)/kbx(2)/a2ax(2) 全部返回点与 `internal/mcpserver`(10) 同规格改
  `serverkit.Structured`（载荷直出）或 `StructuredRawResult`（预序列化直通）——至此
  bianque 全部工具面（tools 九 server + bianque-as-server）双通道双写，LLM 消费的
  text 通道字节不变、程序化消费的 structuredContent 通道全量在位。契约文档立
  「禁用形态」条款：`mcp.NewToolResultText` 退役，新代码一律 serverkit 双写入口
  （grep 锚点仅契约文档与实现应命中）。selfcheck 保持无副作用探针定位，不引入
  调 handler 的形态检查（会真执行命令）。
- **裸错误信封单源（R3）**：`result.BareError` 新增入契约权威包；askops/scriptx
  逐字拷贝的 `errPayload`+`errText`+`marshalStr` 三件套删除；mcpserver 的
  `fmt.Sprintf("%q")` 手拼错误串收口（JSON 转义单源）；a2ax `MarshalIndent` 美化
  序列化归一 `result.Marshal`（紧凑+不转义 HTML，与生态同字节口径，省 LLM token）。
- **结构盘点结论**：长函数均为声明式注册表/tokenizer 状态机，强拆有害，保留；
  staticcheck U1000+SA 类全零——工具树无死代码、无缺陷类发现（近批纪律建设红利）。

### 边界与留白
- schema 声明面维持批次一百零八两工具（shell_execute/probe_host）——其余工具的
  outputSchema 必须逐工具对拍载荷后加，防声明与实现脱节。
- agentkit（lacus 独立模块）不在本批：其 invokableTool 已透传 structuredContent
  （一百零八已验），目录层 outputSchema 元数据透传留待 agentkit 版本批。

## [Phase④] - 2026-10-03 · 批次一百零八 · 工具返回双通道（MCP structuredContent 主通道 + outputSchema 声明）

### Changed
- **工具出参对齐 MCP 2025-06-18 structured tool output**：terminalx 全部返回（`text()`
  单点收口）与 askops 全部返回点（38 处四助手形态）改 `serverkit.StructuredRawResult`
  规范双写——`structuredContent` 主通道 + `content[0].text` 兼容镜像，同一次
  `result.Marshal` 经 `RawStructuredContent` 字节直通，text 镜像与历史形态逐字节相同
  （契约 golden 与既有消费方零感知）。
- **平台消费工具声明 outputSchema**：`shell_execute`（`SchemaShellExec`=三形态 anyOf）、
  `probe_host`（`SchemaProbeHost`=四分支同键面），对象层 `additionalProperties:false`
  加牙齿；schema 常量单源 serverkit，santhosh-tekuri/jsonschema v6 真校验对拍内层
  信封（正例=三形态+四分支全谱、反例=缺键/类型漂移/多键全拒）。双通道字节一致与
  线上 MarshalJSON 形态有单测钉死。
- **程序化消费面切主通道**：`protocol` 新增 `StructuredPayload`/`PayloadCandidates`
  （structured 优先、`null` 占位视为缺省、信封骨架兜底），realrun `parseShellResult` /
  host `parseProbeResult` / credential `unwrapMCPJSON` 三处解析器切换；
  `EnvelopeCandidates` 保留为纯信封骨架（LLM/文本路径 `UnwrapMCPText` 不变）。
- **观测面脱信封**：scheduler `tool_result` 事件载荷经 `UnwrapMCPText` 后再截
  2000 字——双写信封加倍后不脱壳 2000 字符窗会被包装层吃掉一半（snippet 配额留给
  有效数据）。
- **契约文档先行**：`tools/docs/contracts/tool-envelope.md`「传输层」改双通道同字节
  双写 + outputSchema 声明登记（shell_execute/probe_host）。

### 已知留白
- 消费端运行时 schema 校验（clients SHOULD validate）未做：schema 元数据在
  tools/list 目录层，agentkit catalog 未透传至消费方，登记为后续批（服务端符合性
  已由 serverkit 对拍单测兜住）。

## [Phase④] - 2026-10-03 · 批次一百零七 · 会话平面十项根治（fork 准入/并发闸/事件保留/SSE 单路桥接/输入单源/状态机白名单）

### Fixed
- **fork 准入洞（安全）**：`Fork` 原样复制源会话 `PolicyMode` 且不扣配额——审批分离
  开启时「自提自批」从 fork 侧回归，分享只读持有者可零配额白嫖 LLM 编排。新增
  `admitSessionPolicy` 准入单源（配额闸+分离钳制+模式归一），Create/Fork 共用。
- **编排并发无上限（稳定性）**：dispatcher 每 300ms 认领 10 条直接起协程，全链路无
  在飞上限——告警风暴即无界并发烧 LLM/DB。新增 `scheduler.max_inflight`（缺省 8，
  负=不限）槽位信号量，认领量不超空闲槽位；`ClaimPendingSessions` PG 走单语句
  `FOR UPDATE SKIP LOCKED`（替代 SELECT 后逐行 UPDATE 的 N+1）。
- **bq_event 只增不清（运维）**：append-only 事件表无任何保留策略，SSE 回放/审计
  查询随表龄线性变慢。新增 `events.retention_days`（缺省 30，负=永保留）批量清扫
  循环；`pub` 落库失败此前只有一行日志——补计数器并经 `metrics.SetEventsDropped`
  暴露（注释称「响亮告警」实现只有 logf 的欠账一并清）。
- **SSE 扇出形态**：每连接订阅全实例总线自行过滤 + 每秒一次 PG 轮询兜底，成本=
  连接数×全局事件数 + 连接数 QPS 的 DB 查询。新增按会话键控的 `eventbus.Hub`
  （发布只投该会话订阅者）+ 后台 `event-tail` 全局尾随（1s 从 bq_event 补灌，
  跨副本/丢帧统一兜底）；SSE 连接只订 Hub，逐连接 DB 轮询撤除。Hub 丢帧经
  `metrics.SetHubDropped` 暴露。
- **接管空轮竞态**：`finalizeSteered` 无条件回 created——接管条目已被本轮消费时
  开出无输入空轮。收尾段改 queue-aware：队列空按常规成功/失败收敛，不再重开。

### Changed
- **输入单源化**：「下一轮输入」双源（`bq_session_input` 队列 + `pending_input` 列）
  收敛为队列唯一源——Create/Fork 首输入走队列准入；接管/晋升守卫改 `updated_at`
  触碰；认领条件加 `EXISTS admitted`（created 必有工可领，无工不认领）；启动迁移
  `MigratePendingInputLegacy` 把存量列文补准入后清列（幂等，先于 dispatcher）。
  列本身保留待清理批再撤。
- **状态机显式化**：24 处条件 UPDATE 的合法迁移收进 `model.SessionTransitions`
  白名单，`repo.TransitionSessionStatus` 迁移前校验（非法迁移报错而非静默零行），
  `UpdateSessionStatus` 成为其薄壳——全仓调用点零改动获得校验。
- **删除级联全表**：`DeleteSessionCascade` 此前只清事件/环节/审批——share/compact/
  target/chain_resume/队列/反馈/todo/grant/IM 绑定/工单关联/产物（含版本）全补入；
  反射守卫测试强制每个带 `*SessionID` 字段的模型在「级联清单或保留清单」显式登记
  （台账面：评测/自动化 run/告警/访问日志/知识溯源/事件源留痕）。
- **degraded 接管显性化**：接管降级排队的前端提示从易淹没的 info 升为 8 秒 warning，
  话术明示「本轮跑完后以新指令续跑」。
- **SessionID 随机段 6→8 字符**：CaseID 的碰撞数学（31^6 常年运行可撞）用到会话
  主键上，Create/Fork 同步。

### Tests
- 新增：状态迁移白名单表测（合法边/危险边/空 from 强收敛）、级联反射守卫、
  `MigratePendingInputLegacy` 三形态幂等、认领 EXISTS 语义（无工不认领/他副本不重领/
  本副本可重入）、`PruneOldEvents` 分批收敛、Hub 五态（定向投递/退订/丢帧计数/并发
  -race）、fork 准入两闸（配额扣减+分离钳制回 confirm）。
- 存量迁移：46 处 `HandleTask` 测试调用点改队列准入夹具（`mustAdmit`）；旧列断言
  迁 `bq_session_input`；e2e A39/A97 两处 `pending_input` 断言改队列口径。

### Notes
- 架构治理：`make architecture-check` 四红线全绿；全量 `go test ./...` 通过；
  console-build 与 go build 成对重跑。

## [Phase④] - 2026-10-03 · 批次一百零六 · 自动化/巡检 cron 同平面团队化

### Added
- **规则挂团队**（批次一百零四入口平面团队化延伸，同款 stamp 缝）：`bq_automation`
  加可选 `team_id`（空=全局仅 admin；非空=成员可管本队规则，巡检 cron 属此平面）；
  `fireSession` 产出会话后置 stamp `bq_session.team_id`——建会话瞬间落库，失败
  warnf 不炸触发（复用 repo.SetSessionTeamID，不扩 sessionCreator 缝签名）。
- **守卫/过滤全接入**：create/update/enabled/delete/trigger 六写端点撤 requireAdmin
  改 service 层 Viewer 裁决（entryTeamWriteAllowed/entryTeamClaimable 单源）；List
  接 Viewer 过滤（admin 全量/成员=全局+本队）+ requireLogin 读面收口；Runs 运行
  历史按规则团队一并守卫；overview 资产计数显式 admin 视角。
- **控制台**：自动化表单抽屉团队下拉（admin 留空=全局/成员本队必选，角色分源拉
  名册），规则行团队/全局标签；`api/automations.ts`+types 扩展。
- **测试**：`TestAutomationTeamScope`（成员建管本队/三向拒/读过滤/TriggerNow 产出
  落团 stamp——真实 SessionSvc 走生产 sessionCreator 闭包）；e2e A94c 断言块
  （守卫 403 三向/读过滤/巡检产出会话落团 sqlite 验/删本队）。

### Notes
- Update 语义沿用自动化 MVP「只覆盖不清空」：team_id 空不改，改回全局=删除重建。
- 告警 webhook 建会话不入本批（用户圈定自动化/巡检 cron；告警源无团队归属语义，
  待告警路由挂团队后另批）。

## [Phase④] - 2026-10-03 · 批次一百零五 · 侧栏信息架构（会话常驻+导航三段分组+设置 Tab 分层）

### Changed
- **最近会话常驻块**：侧栏新增 RecentSessions——除会话页外所有视图展示最近 6 条
  （运行中脉冲点/待审批金点/计数/可折叠 localStorage 持久化），点击跳会话页选中；
  数据零新拉取（订阅 App 级 useSessionPolling 供养的 sessionStore），会话页仍由完整
  SessionHistory 顶替。跨页盯不到诊断的缝隙收口。
- **导航三段分组**：routes.ts group 扩为 workbench/platform/admin；平台组内 `sub`
  字段驱动「能力/集成」小标题；「配置」改名「凭证」消歧（与设置语义打架）；
  补 webhooks/teams/evals 三枚漏配图标（Api/Group/Experiment）。
- **设置 Tab 化分层**：settings 从 adminOnly 导航项改为侧栏底部齿轮全员入口
  （收编 HIDDEN_NAV）；SettingsView 重构为左菜单「个人（外观/账户）/平台（模型/
  治理/通知）」——个人段首次给非 admin 用户（主题偏好升格+我的团队可见）；
  平台段数据按角色门控拉取（后端 requireAdmin 兜底不变）；tab 走 hash 深链
  `#/settings?tab=…`。

### Fixed
- parseViewHash 对带 query 的深链（`#/settings?tab=x`）此前返回 null 回落会话页；
  正则扩容后正确解析（顺带修复存量深链 bug）。

### Notes
- 明确不做（YAGNI）：全局团队切换器（待团队作用域方案拍板）、二级折叠菜单、
  个人通知偏好后端、语言/密度设置。
- 验收：worktree 沙盘实例（config-auth+mock LLM+隔离目录）Playwright 实弹——
  admin/匿名双角色分组结构、改名、常驻块跳转、五 Tab 渲染、深链直达、主题落库
  全过；e2e 无 DOM 级断言，无导航文本依赖（grep 在案）。

## [Phase④] - 2026-10-03 · 批次一百零四 · 入站平面团队作用域（IM 通道/工单源挂团）

### Added
- **入口平面团队化**（演化批次九十四「机创会话不挂团队」立场：入口行挂了团队，
  产出随入口落团）：`bq_im_channel`/`bq_ticket_source` 加可选 `team_id`（空=全局，
  现状零漂移）；穿链 `im.ChannelDefaults.TeamID → SessionAPI.Create*` → 产出会话
  stamp `bq_session.team_id`（成员只读可见，写仍限属主/admin）；工单取单源同构
  （pollSource 建会话后落团）。
- **成员自助管理本队入口**：写守卫 `entryTeamWriteAllowed`（admin 恒可；成员限本队
  行；全局行仅 admin）+ `entryTeamClaimable`（团队存在性+成员关系）单源在
  team_svc；IM 通道/工单源 create/update/delete/enabled/test 全接入。
- **凭证引用作用域约束**：`credentialVisibleTo` 从凭证 List 内联抽单源——非 admin
  建改入口只能引可见凭证（global/本队 team 档/本人 user 档）。
- **读面收口+过滤**：`GET /im/channels`、`/im/bindings`、`/ticket-sources` 从无守卫
  改 requireLogin（authn 关闭放行=现状）；列表按 Viewer 过滤（admin 全量；成员=
  全局+本队；绑定按可见通道 slug 集截取）。
- **特权 Viewer 模式**：handler 侧 `entryViewerOf`——authn 关闭升格 admin 角色
  （requireAdmin 关闭态放行同款回退，mock/e2e 零漂移）；`requireLogin` 同分档。
- **控制台**：IM 页通道卡片团队标签（全局/团队 N）、新建/编辑弹窗团队下拉
  （admin=全量可留空建全局；成员=本队必选）；`api/im.ts` 类型扩展。
- **测试**：service 层 `TestImChannelTeamScope`/`TestTicketSourceTeamScope`（成员
  建管本队/全局 403/他队不可见/凭证可见约束/期望集与取单产出落团 stamp）；e2e
  A94 段扩 A94b 断言块（成员建管本队通道与取单源/队外 403/读过滤/匿名读 403）。

### Notes
- 管理权不下放全局：全局通道/取单源仍仅 admin；团队自助仅限挂本队的入口行——
  「入口挂团队（产出归属）、资产三档 scope、内容与治理留平台」三段式落地第一段。
- 自动化/巡检 cron 的产出落团列为后续批次候选（同款 stamp 缝已就位）。

## [Phase④] - 2026-10-03 · 批次一百零二 · 工单双向取单（G8 闭环收官）

### Added
- **取单源平面**（internal/service/ticket_source_svc + repo + model 两表）：定时搜 Jira
  新工单（JQL 叠加 created 水位，首跑只记水位不回放历史防工单风暴）→ 建诊断会话
  （机器身份 creator=ticket:<slug>，不反问目标不受人工钳制）→ 链路行唯一索引去重 →
  会话终态后结论评论回写 Jira（PostComment）。逐源串行有损隔离（单源失败不阻塞）；
  组合根 60s ticker 驱动。searchFn/postFn 双缝注入，netguard 回环拒语义零放开。
- **jira 凭证类型**（internal/credentials/defs/jira.yaml）：base_url/username/api_token
  密封存储；建源/改源凭证深校验前移（存在+type=jira+enabled，IM 通道同款纪律）。
- **管理面五端点**（idl/ticket.thrift + /api/v1/ticket-sources*）：名册/建/改/启停/删
  （全 admin；slug 建后不可变；enabled 三态=不带保持；删除链路行保留留痕）。
- **e2e TS 段**：源 CRUD/深校验/启停/更新显形/匿名拒/删除释放重建 12 断言。

### Fixed
- TicketSource.Enabled `gorm:"default:true"` 零值陷阱：Create 时 false 被省略列、DB 缺省
  补 true——停用源落库即启用；缺省语义收敛到服务层，模型去 default tag。

## [Phase④] - 2026-10-03 · 批次九十九 · 钉钉 Stream 入站 + 工单回写（G8 闭环末段）

### Added
- **钉钉 Stream 入站通道**（internal/im/dingtalk）：出站连接型 WS（免公网回调，与飞书
  WS 同形态）；探活 oauth2/accessToken + CALLBACK 订阅机器人消息 + sessionWebhook 记忆
  回投；通道工厂 dingtalk 分支 + defs/dingtalk.yaml 凭证类型 + 管理面 test 分派。
  SDK dingtalk-stream-sdk-go v0.9.1 精确锁版（lark v3.12.0 同纪律）。
- **工单回写适配器**（internal/service/ticket_svc）：Jira REST 评论（Basic 认证，
  Cloud/Server 同构）+ PagerDuty Events v2 备注（dedup_key=会话 id）；netguard 出站闸
  + 回写体脱敏截断——「告警→诊断→回写工单」闭环末段（v1=结论回写；创建/流转 v2）。

### Notes
- WS 长连/真网关全链依赖钉钉官方网关（SDK 硬编码无 URI 覆盖）——e2e 走探活/解析/回投
  三层单测+回环通道全链（飞书同策略）；回环 loopback 通道继续承担管理面全链覆盖。

## [Phase④] - 2026-10-03 · 批次九十五二阶段 · 修复闭环收口（G3 挂账清零）

### Added
- **post-verify 恢复确认**（`scheduler/postverify_recovery.go`）：执行后两路确定性确认并入验证
  报告证据——①告警解除确认：告警建会话溯源 `alert_received` 事件 fingerprint，经 datasources
  `am_alerts` 查当前活动告警（仍在 firing=未恢复）；②编目只读验证：处方引用变更块且声明
  `verify_readonly` → 参数代换（`ChangeDef.RenderVerify`，与 Commands 同口径）后经 ask-ops
  `run_readonly_commands` 执行（**变更块「声明性元数据」自此接入自动执行**）。确认未通过 →
  验证置信降 low——既有 needsReviewOutcome 自动落会话 needs_review 终态标记（零新增状态机）；
  工具不可用/溯源缺失=增益证据缺失不阻塞（观测有损）。
- **告警 callback 回推 remediation 回执**：会话终态回推体新增 `remediation` 字段
  （remediation_executed 事件单源溯源：编目出处/执行器/审批号/步骤数/host）——告警→诊断→
  受审执行→回推源系统的闭环最后一块；无执行会话字段缺省。
- **审批卡编目标记**（web+IM）：PlanReportView 执行步骤段呈现「编目处方 · <slug>」/
  「未编目」Tag（命令本体来自受审编目 vs 模型自由生成，审批人一眼分辨）；IM 审批卡增
  「处方」行（curatedOf）；`approval.curated_only` 收紧口径在 Tag tooltip 透出。

## [Phase④] - 2026-10-03 · 批次九十八 · 会话分叉 + GitOps 钉版（G7）+ 夜班收口

### Added
- **会话分叉（fork/锚点接管）**：从既有会话锚点分叉新会话接管上下文（对标 ZCode fork）。
- **GitOps 面三件**：Helm experts ConfigMap 渲染（声明式部署专家域）+ skills-lock 哈希钉版
  （技能版本锁定防漂移）+ `cmd/mcpcall` MCP 客户端（devtools，六工具冒烟）。
- **共享技能 brainstorming**（seed _shared）：superpowers:brainstorming 中文适配（三级路径
  +确认硬门），平台纪律衔接（设计确认≠执行授权、变更仍走受审通道）+适用边界（诊断/
  查询/明确单步变更不走问答）+无人值守降级口径。脚本开发助手为首个挂载方
  （`skills: [brainstorming]`，static 注入；需求含混先澄清再生成，交付铁律不变）。

### Fixed
- **eval 等终态口径放宽**（e453148）：回放会话挂 waiting_approval（处方类产出无人可批）
  视为回放完成、原样记录——此前等满 15 分钟超时纯烧额度（真实 LLM 评测同患）。
- **e2e 三连根因收口**（全量 757/0 定案）：A95 段首 pkill 主实例命令行形态连坐（CH 段
  66 红）→ cp 独立二进制名起实例；A96 二跑断言漂移（route_hits:2→1，夹具改显式
  expect_routes 后未跟改）；A94 BQ_SQLITE_PATH 泄漏 + 2dcb152 夹具错位（P9/P10 四红）。

## [Phase④] - 2026-10-02 · 批次九十七 · 评测在线化（G5）

### Added
- **bq_eval 三表 + 评测域服务**：案例集导入（TSV/JSON，显式 expect_routes 宽口径判分）+
  顺序回放 runner（单飞串行防烧额度；等终态含 waiting_approval 口径）+ 路由自动判分 +
  成本快照；金标准期望路由表单源化（GoldenExpectRoutes，evalgrade 同源）。
- **控制台评测页**（adminOnly）：案例集导入/跑批/运行矩阵/逐案表/两运行对比——真实 LLM
  额度面。e2e A96 段（主实例 mock）全绿。

## [Phase④] - 2026-10-02 · 批次九十六 · MCP Server 形态（G6）

### Added
- **平台能力暴露为 MCP Server**：缺省硬关 + token 鉴权 + 工具白名单六件
  （create_session/get_session/run_status/append_input/search_memory 等）；MCP 独立口与
  hertz 口分离；无 token 401/拒启负例在案（e2e A95 段独立实例形态）。

## [Phase④] - 2026-10-02 · 批次九十四 · 团队/工作区作用域（G2b）

### Added
- **团队域**：Team/TeamMember（bq_team/bq_team_member，slug=资源引用键不可改）+ admin
  CRUD/成员管理七端点（requireAdmin 全覆）。
- **会话挂团队**：SetSessionTeam（属主/成员守卫）；canView 团队共享分支（成员+admin 可读，
  写仍限属主/admin）；ListSummaries 按 creator OR 本人团队过滤；匿名与 isolation 关形态
  零漂移（负例覆盖）。
- **凭证 Scope 三档**（global|team|user）：Create 扩参+SetScope 迁移法；List 按 viewer 过滤
  （admin 全量/登录态 global+本人团队+本人 user 档/匿名仅 global）；使用面闸门待执行链
  身份透传（v1 边界）。控制台团队管理页（adminOnly）+ 凭证表单 scope 下拉。

## [Phase④] - 2026-10-02 · 批次九十五 · 受审变更执行通道 + hub「诊断+处方+受审执行」（修复半闭环 G3 一阶段）

> 编号注：原排九十四，顺延九十五（批次九十四被团队/工作区作用域占用，PHASE4_PLAN 已对齐）。

设计稿：docs/superpowers/specs/2026-10-02-approved-change-channel-design.md。三仓一体：
tools（执行层）/ 主仓（裁决层）/ hub（声明层）。

### Added
- **ask-ops 受审变更命令对**（tools）：`run_approved_command`/`run_approved_commands`（对称
  readonly 对）——门=平台审批签发的执行凭据（HMAC token 绑定命令原文 sha256/host/nonce/
  短时效，approve-what-you-execute：批准后改写任何字节即拒）；灾难正则恒拒（rm -rf /、
  mkfs、裸设备 dd/wipefs、fork 炸弹——与审批正交）；结构层拒命令替换/控制字符、放行
  管道重定向（审批文本即执行文本）；变更预算放开只读面 60s 硬顶（单命令缺省 120s 钳
  5-600s、整批 ≤900s，sshx BatchBudgetCap/BatchLocalStatusBudget）；全路径 JSONL 审计；
  工具不进任何缺省 allow 白名单，无凭据调用返回指路审批流信封。
- **执行凭据两分离**（主仓）：既有核销凭据（审批行字段可重推导+原子 CAS）不动；新增
  派发时现签的执行凭据（approval_exec_token.go：payload=approvalID|caseID|cmdHash|host|
  nonce|expiresAt，同 BQ_APPROVAL_SECRET 密钥，只传工具不落库明文）。组合根预生成
  standalone 随机密钥并同源注入 ask-ops 子进程 env（此前随机密钥只在新 ApprovalSvc 内部，
  子进程无从知晓）。契约单源=tools/docs/contracts/approval-token.md（golden vector 双侧
  测试钉死）。
- **执行器分流**（scheduler）：executeAndVerify 经 buildExecutor 优先 ask-ops 受审通道
  （每步一张执行凭据，RealRun 逐步骨架不变、结果译回 shellResult 契约），工具不可用
  回退 terminal-assistant shell_execute 既有路径；新事件 `remediation_executed`（执行器/
  change_ref/步骤数汇总——修复闭环锚点）。
- **编目变更块**（hub+主仓）：`<包>/changes/<slug>.yaml`（命令模板+params+request_type/
  risk/rollback），专家处方 `recommendation.change_ref+change_params` 引用——LLM 只能给
  参数，命令本体由编目模板固定（agents.ChangeDef.Render 单点渲染，planHash/审批卡/执行
  凭据全以渲染后命令计）；SKILL.md frontmatter 开放键 `provides_changes`；站点收紧开关
  `approval.curated_only`（true=仅编目处方可执行）。装包≠开洞对齐：变更块缺省惰性。
  首批参考件：db-ops `pg-kill-idle-backend`、os-basics `sysctl-kv-tune`（hub 0.2.2/1.3.2
  已同步 seed）。hub validator 第 6 层：slug 跨包唯一/契约门/模板结构层快检/引用闭包。
- **PACK_GUIDE §4.2.5** 变更块契约成文；hub CONTRIBUTING 硬规则 10（变更块纪律）。

### Changed
- 报告协议 Rec 增 `change_ref`/`change_params`/`curated_risk`（编目声明风险档为引擎基线
  下限，LLM 评估仍只升不降）；request_type 在编目处方下取编目声明（编目是权威）。
- ask-ops 十二→十四工具（manifest/selfcheck/描述指纹表同步）。

### e2e
- A16 增量断言：执行回执 remediation_executed executor=ask-ops/run_approved_command；
  新段 A89：编目渲染（审批单 plan_report 断言渲染后 steps/request_type）+ 变更块随包
  落盘 + 工具清单含受审对 + 取消路径零执行（deny-by-default 无旁路）。

## [Phase④] - 2026-10-02 · 批次九十三 · IM 通道配置 DB 化（控制台可管 + 动态生效）

### Added
- **IM 通道配置迁库**：新表 `bq_im_channel` 单源（slug 建后不可改——进会话绑定键），
  控制台 IM 页增删改/启停/凭证探活，写后 `Manager.Resync` 动态生效（锁内 diff 锁外
  启停，每通道独立 ctx；失败显形不炸他通道）。yaml `im.channels` 降级为一次性幂等
  seed 源（env 凭证就地展开密封为 `conf-<slug>` 凭证实例，升级零操作；env 空=落库
  disabled 待补）；loopback 调试件维持 conf/env 装配不入库。
- **凭证平面新类型 `lark`**（app_id + app_secret 密封）；通道经 `credential_ref`
  名字直引（Automation.Cluster 同款）。通道写路径全量审计
  （`im_channel_created/updated/deleted/toggled/tested`，/audit?type=im_channel_
  前缀可查）；`POST /api/v1/im/channels/test` 实连飞书鉴权探测（LarkProbe 亦作
  Start 前置——假凭证秒级显形，不进 SDK 重连黑洞）。

## [Phase③] - 2026-10-02 · 批次八十九 · SDK 下沉轮：agentkit v0.11.1 + ekit v0.34.0，扁鹊改薄

### Changed（依赖）
- **agentkit v0.10.36 → v0.11.1**（含并行批次 v0.10.37~41 的 ekit 升级轮与
  通用件下沉轮：httpx/jsonrepair 删除、textutil 截断薄委托 ekit）；适配三处
  破坏式变更：`agentrun` 入口族收敛（`RunWithEventsAndRetry` → `Run` +
  `WithOnEvent`/`WithRetry` 正交组合）、`mcp.Pool.Tools` 返回 `ToolsResult`
  （server 级被容忍失败进 `Failed` 面——探活/状态/直调/工具装配六处并判，
  死 server 不再误报 connected）、`lineage.Hub.Set` 去返回值。
- **ekit v0.27.2 → v0.34.0**：JWT 中间件家族迁 `middleware/contrib`（v0.29
  breaking）；新消费 pkg/retry、pkg/syncx、pkg/cache、pkg/jsonrepair、
  stringx.TruncEllipsis、uidgen.RandomHex/RandomString。

### Changed（改薄——手写实现下沉 SDK 单源）
- **报告宽容解析**（`internal/engine/protocol/report_repair.go` 489→289 行）：
  格式修复半边（剥围栏/抽对象/语法修复/标量归一骨架）换 `ekit/pkg/jsonrepair`
  ——旧正则版对字符串内合法序列的改写风险类随之消除；域内语义归一
  （decision/scope/charts/布尔/证据/recommendation 矛盾修复）经 `Schema.OnMap`
  钩子保留，行为面由既有容错测试全量钉住。
- **流式增量节流**：deltaPacer 缓冲/窗口/帽/seq 单调/权威收口换 `agentkit/pacer`
  （本仓只持 (kind,iteration) 键控与确定性扫序）；报告分片换 `textutil.ChunkLines`；
  token 估算换 `textutil.EstTokensCJK`（CJK 计 2 单位，中文估算上修）。
- **并发治理**：`KeyedGate` 换 `ekit/pkg/syncx`（含 FanIn——诊断扇出与链并行
  节点两处「按 index 写结果免锁」goroutine 样板收编）。
- **健康检查缓存**：SelfcheckHealth/PingHealth 双份 TTL+并发合并手写换
  `ekit/pkg/cache.Checker`（母本「二次等待者假成功/挂起」缺陷随单源消除）；
  PingHealth 适配 ToolsResult.Failed 并判。
- **重试/轮询四件**：SQLite busy 退避、主密钥双副本回读、告警并发败者等待、
  ACP 终态轮询 → `ekit/pkg/retry`（Do 线性退避 / Poll deadline 轮询）。
- **随机串**：randHex/randToken/randChars 与产物 ID/webhook secret/附件 fileID
  三处 16 字节 hex 抄写 → `ekit/pkg/uidgen`（拒绝采样均匀）。
- **出口围栏**：netguard 的 IP 策略换 `agentkit/egress.CheckHostWith(Options)`
  单源（自有 DNS 解析面保留；CGNAT/保留段自此收紧为拒绝）。
- **机械收敛**：rune 截断三份抄写 → `stringx.TruncEllipsis`；去重两份 →
  `slicex.Unique`；`containsStr`→`slicex.Contains`、`boolPtr`→`ptrx.Of`、
  `orChainName`/packs `orDefault`→`stringx.TakeOne`；手写 `strings.HasPrefix`
  （`hasPrefix`）删除；`joinArgs` 转义复用 `shellQuote`（同文件双份转义消除）；
  UTF-8 边界回退 → `textutil.ClampRuneBoundary`。

### Fixed
- netguard 语义收紧：CGNAT（100.64/10）与 benchmark/文档保留段出站目标由
  放行转为拒绝（egress 统一策略；私网/回环放行语义不变）。

## [Phase③] - 2026-09-30 · 插件市场/专家/诊断链三平面关系重构：链钉技能（spec 2026-09-30-chain-skill-pin）

### Added
- **链 agent 节点可选钉扎技能**（`internal/agents` + `internal/engine`）：链步骤从
  「专家+自由文本委派」升级为「专家+可选钉技能+补充指令」——钉了=该步强制全文
  注入技能执行确定程序（无视挂摘/运行模式），不钉=维持自由委派，两种形态并存。
  治理节点（审批/执行/通知）不动，平台衔接铁律不变。
  - `ChainStep.Skill *SkillRef`（YAML 裸串/`{name,version}` 双形态）；结构校验：
    skill 仅 agent 节点、钉技能豁免 instruction 必填（两源一条法律，前端镜像逐字对齐）。
  - 库联动校验：存在性/版本区间=阻断（包链装载 fail-fast；自定义链保存 400——
    `ChainSvc.SetSkillCheck` 缝，生产=快照技能库+挂摘感知专家技能集）；未挂专家
    技能集=⚠ 建议级（新诊断码 `chain_skill_unattached`，钉扎执行注入不依赖挂摘）。
  - 执行侧：`runner.RunRequest.PinnedSkills` → assembleSegs 强制注入
    （`skills_pinned` 构成段；on_demand 技能钉扎=移出 use_skill 名单转全文；
    已 static=引用式强调不重复；库缺失=跳过回落自由委派）；链节点事件带
    `skill` 字段（画布/审计可见）；instruction 钉技能留空时兜底「按钉扎技能执行」。
- **市场门面第四资产「链」**：`PluginView.Chains`（快照 Chains 按来源包聚合，
  `ChainDef.Pack()` 导出访问器）——包详情抽屉链 Section（点击直达链页）、卡片
  「链 N」计数、搜索命中面并入。
- **专家名册链反向血缘**：`ExpertView.ChainRefs`（`ExpertSvc.SetChainRefs` 缝，
  run.go 聚合包链+启用自定义链）——专家卡「链」行点击直达链拓扑。
- **链编辑器三段式节点面板**：选专家 → 钉技能（下拉=该专家有效技能，可清空，
  未挂仍可钉带提示）→ 版本区间（可选）→ 补充指令（钉技能时可选）；画布 agent
  节点副行「钉·技能名」；换型保属性含 skill 字段；YAML 往返映射形态无损。
- **专家页「生成操作流程链」一键草稿（P3）**：专家卡新增「生成链」动作——按已挂
  技能顺序（挂摘>文件基座）逐技能生成钉扎 agent 节点（version_required 随行）+
  notify 收口，跨页经 chainDraftStore（读后清）递给链编辑器预填；超节点预算截断
  提示；零技能禁用；保存仍走全量校验（草稿≠合法，治理动作留人）。
- e2e CH-10 段（夹具=seed 自带 security-assistant+security-ssh-attack）：缺失
  钉技能 400 / 挂摘在位零警告 / outline 显技能 / 运行后 chain_node 带 skill +
  context_composition 含 skills_pinned + 名册反向血缘。

### Spec
- `docs/superpowers/specs/2026-09-30-chain-skill-pin-design.md`：三层正交概念
  （市场=资产分发/专家=能力/链=流程）与否决方案（链归专家所有/技能替代指令/
  独立 skill 节点类型）留档。

## [Phase③] - 2026-09-25 · 215 实弹收敛：登录 401 竞态守卫 + 真实 LLM 画图验证

### Added
- **侧栏会话历史分组折叠 + 滚动面整修**（`web/src/components/layout/`）：
  - 时间分组头（待审批/今天/昨天/7 天内/更早）可折叠：chevron 旋转、组内计数保留
    （折叠了也知道里面有几条）、`aria-expanded` 无障碍语义；
    localStorage（`bq.console.historyGroupsCollapsed`）持久化+非法键读回过滤；
    过滤中强制全展开（否则搜不到被折叠组里的匹配，误判「没有匹配」）。
  - 选中会话 scrollIntoView 跟随：⌘K/IM 深链/自动化回链打开的会话滚进侧栏可视区
    （`block:nearest` 不打扰当前滚动位置）；行上落 `data-selected` 作查询锚点。
  - **滚动根因修复**：antd Sider 在 aside 与内容之间垫的 `.ant-layout-sider-children`
    是 `display:block`，侧栏内部 flex 高度约束链断裂——`side-body` 的 `flex:1` 从未
    生效，列表按内容自然高度撑出视口、被 Sider `overflow:hidden` 静默裁掉（长会话
    列表「看不见也滚不了」的真身）。补
    `.console-sider .ant-layout-sider-children { display:flex; flex-direction:column;
    height:100%; overflow:hidden }` 接回链路（footer 恢复钉底、列表恢复内部滚动）。
  - 导航区（`.side-scroll`）去 inline `flex:none` 改 `flex:0 1 auto; min-height:120px`：
    短窗口收缩为内部滚动（旧态导航被裁且不可滚）；侧栏滚动区统一细滚动条
    （webkit 6px / Firefox thin，`--border` 色）+ `overscroll-behavior:contain`
    防滚到头把链带进外层页面。
  - 分组头 sticky 悬停：长列表滚动时组名钉在列表顶部，新增 `--sider-bg` 变量
    （与 theme.ts `Layout.siderBg` 同源注释）做遮底。
  - 测试：`SessionList.test.tsx` 新增 6 用例（分组渲染与选中标记/折叠/持久化重挂载/
    过滤强制展开/scrollIntoView 跟随/空态），vitest 194/194；8947 隔离实例浏览器
    实弹：折叠刷新保持、sticky 悬停遮底、短窗口导航收缩滚动+footer 钉底全过。
- **侧栏二轮打磨**（同日续批）：折叠组藏着当前选中会话时组头亮金色提示点+
  aria「含选中会话」（选中不再因折叠失踪，展开即消失）；选中跟随改「每个会话只滚
  一次」pending 机制——⌘K/深链比 10s 轮询先到时等 sessions 到货补滚，此后轮询刷新
  不再把用户拽回选中行；会话行键盘可达（tabIndex+Enter/Space 等价点击），行操作钮
  显隐从 `display:none` 改 `opacity+pointer-events`（旧法把重命名/删除整个摘出 Tab
  序，键盘用户永远够不到；`focus-within` 聚焦行时浮现）+ 行 `:focus-visible` 焦点环；
  导航「访问日志/邀请码」补缺失图标（Audit/Gift，此前纯文字与全列不一致）。
  测试 +3 用例（提示点/键盘选中/深链补滚一次），vitest 197/197。
- **侧栏三轮：列表上限放宽 + 滚动位置保持 + 过滤快捷键**：
  - **`ListSessions` limit 20→200**（`biz/handler/bianque/bianque_api.go`）：写死 20
    时第 21 条以前根本不出现，侧栏「昨天/7 天内/更早」分组形同虚设（隔离测试自传
    limit 不受影响）。摘要列轻查询，200 条无压力。
  - **滚动位置保持**（`SessionList.tsx`）：切到别的页再回会话页，侧栏列表不再弹回
    顶部。坑在卸载时机：React 18 卸载序里 ref 先被置 null、passive cleanup 又跑在
    DOM 摘除后——彼时元素已脱离文档 scrollTop 恒读 0，卸载时机读不到任何东西；
    改为 scroll 事件实时记录模块级位置，挂载后数据到货一次性还原（>0 才应用，
    避免覆盖深链补滚）。
  - **`/` 全局聚焦过滤框 + Esc 清空**：`/` 键位空闲不与 ⌘K 冲突（输入类元素聚焦时
    不劫持字面 `/`）；Esc 有值清空回全列表、无值交出焦点。
  - 过滤匹配扩展 `cluster` 字段（K8s 会话此前按集群名搜不到）。
  - 测试 +3（聚焦与 Esc/cluster 过滤/滚动保持三段式），vitest 200/200；8947 隔离
    实例浏览器实弹：30 条会话三组齐全（今天 7/7 天内 5/更早 18）、切页滚动保持、
    `/` 聚焦与 Esc 清空全过。

### Fixed
- **ask-ops 新增 `get_dir_usage` 目录体积排行**（tools/servers/askops，8a23c83）：
  du -x（不跨挂载）-d 1（单层）-k（KB）+ timeout 60 守卫；BusyBox/GNU 双兼容；
  path 强制绝对路径+shellQuote；工具计数 9→10（manifest/selfcheck/注册测试同步）；
  io-analysis/ask-ops 指引补工具（seed+experts 双改）。215 实弹：真模型三层下钻
  （/→/app→/app/data）定位 spills 目录占已用 31%，出 bar 排行+pie 占比双图。
- **ask-ops Alpine/BusyBox 兼容 + 网络计数器补采**（tools/servers/askops，bf40554）：
  BusyBox ps 无 `-eo/--sort`（静默空输出、2>/dev/null 吞错）——get_processes 与
  top_cpu/top_mem_procs 在 Alpine 容器全空，「应用占用」无数据可画（215 实弹）。
  修法：先取 GNU 形、空则回退 BusyBox 列形态（vsz/rss/stat/comm，无 %cpu/%mem、
  排序退化默认序），filter 在选型后统一施加；macOS/BSD 同受益。网络计数器：
  hardware network section 增 `net_dev`（/proc/net/dev 全接口 rx/tx 字节/包/错包）、
  perf 增 `section=network`（间隔 2s 双采样，差值即速率——流量趋势图数据源）；
  network-analysis 专家指引改用 get_performance_snapshot(section=network)。
  tripwire 登记制：goSideCommands 豁免清单（反查防失真），工具主描述逐字钉保持、
  计数器提示挪未钉的 section 参数描述。
- **登录 401 竞态守卫**（`api/client.ts`）：登录成功的 `set()` 清 `anonEscaped` 闩后，
  登录前在途请求（会话列表 10s 轮询等）的迟到 401 随即触发全局登录框——刚关上的
  登录框被重新拉起（215 实弹复现）。判别式：请求发出时无 token 而现在已有 ⇒ 登录
  竞态，只抛 ApiError（轮询面照旧静默）不弹框；真实过期（发出时带 token 仍 401）
  与纯匿名照常弹。client.test.ts 增两回归用例（竞态抑制/过期照常弹）。
- **未知 decision 一律归无决策**（`protocol/report_repair.go`，结构收敛）：真模型
  连续两轮各造一枚新诚实词（`target_scope_mismatch_no_action`/`redirect`——安全专家
  报 Alpine 容器无判读对象、k8s 专家表达本域转出），逐词收录同义族是打地鼠且每个
  漏网都拦整份专项报告、巡检聚合缺域。normalizeDecision 对未知值（含枚举形 ASCII 词）
  一律归空；decisionNoneSynonyms 删除（历史词族被新语义自动覆盖）；白名单三项与
  pending 缩写、pending 无审批语义归空三条规则不变；Validate 保留作直构报告后备。
  T31 新增回归、C8 随新语义更新（85f986c）。

### Verified（215 生产实弹，三轮巡检收敛验证）
- 部署面：现役二进制=绘图扩面批次+两笔实弹修复（md5 对齐本地构建）；55 专家在线；
  登录/鉴权/控制台 200。
- **真实 LLM 画图链路全通**：「本机负载和内存」会话路由进巡检编排（memory-analysis
  + ask-ops），**真实模型按新指引产出「内存分布（free 口径）」饼图（真实 free 数据
  三项）**，Aggregate 透传保留至聚合报告，控制台终态报告卡「关键图表」区直接渲染
  （工具审计链 4 只读采集项齐全）。
- **完整巡检三轮收敛**：修复前 security/k8s 步骤被未知 decision 拦截失败；结构修复
  后三轮全绿——末轮 4 专项全部 succeeded，3 个专项真模型产出 5 张真数据图（内存
  pie×2+采样 bar、根文件系统 pie、监听套接字 pie），聚合去重全型保留并渲染；
  verdict-judge 合议交叉复核标签正常。
- 遗留环境问题（待用户侧）：**K8s:106 集群凭证失效**（kubeconfig 要求客户端凭证，
  4 类只读诊断入口全拒）——k8s-health 诚实报「无法开展」不出图（行为正确）；
  需更新 215 侧 kubeconfig/凭证后自愈。巡检未走 analyzer_first 确定性路径（回落
  全量 LLM 属设计内降级），确定性分布图待检查器源接入后可验。

## [Phase③] - 2026-09-25 · 报告绘图扩面：拓扑图（部署/依赖）+ 画图指引扩面

### Added
- **统一报告协议新增 `topo` 图型**（部署/架构/依赖关系可视化）：`ChartSpec` 增
  `nodes[]`（id/label/status/group）与 `edges[]`（from/to/label/status）。
  解码容错对齐既有哲学——type 别名归一（topology/architecture/deployment/拓扑/架构/
  部署→topo；graph 等意外包含词只整词收）、id/label 互回退、状态词归一
  （healthy/正常→ok、warning/警告→warn、down/error/宕机→down，未识别词保空不臆断）、
  from/source/src 与 to/target/dst 键回退、空端点边丢弃；缺 type 按 nodes+edges
  推断（仅 nodes 也推断）。未知端点的边协议层忠实保留，剔除交前端渲染层。
- **控制台 `TopologyChart`（纯 SVG 零新依赖）**：节点按 group 分层列排（组序=首现序、
  组内垂直居中，无 group 时省组标题行），warn/down 节点描边高亮；边=水平贝塞尔+
  同色三角箭头（终点控制点与目标同高 ⇒ 入边方向恒水平），边标签中点带底色光环；
  节点标签按显示宽度截断（CJK=1/半角=0.55）；hover 走 `<title>` 原生提示；
  归一期节点 ≤32/边 ≤64 防刷屏、两端解析不到的边剔除（宁缺毋滥）。`ChartBlock`
  四型分派（topo 无单位行）。
- **专家 prompt 画图指引扩面（4→10 专家）**：perf-tuning（load 采样 line/TOP 进程
  bar/内存构成 pie）、k8s-health（节点 Pod 分布 pie/重启次数 bar/Node→Pod 部署
  topo）、log-analysis（时段错误量 line/错误来源 pie）、rootcause-analysis（故障
  传播链 topo——未被证实假设节点不画）、ask-ops（采样趋势 line/TOP 排行 bar/构成
  pie——最高频报告产出方）新增「数据可视化」节；network-analysis（服务连接拓扑）
  与 security-assistant（风险路径拓扑）在既有节补 topo。
  monitoring/report-assistant 输出非数据采集形态（散文数值表/归档整理），不加
  （诚实原则）。
- **聚合/合议 charts 透传**：`Aggregate` 与 `mergeJudge` 此前把子报告的 charts 丢掉
  （N→1 聚合只搬 evidence/steps）——现按 evidence 同语义透传，Type+Title 去重、
  总量上限 8（`mergeCharts` 单源两处共用）；子专家画的图不再被聚合吃掉。
- **巡检/健康检查确定性可视化**：analyzer_first 与 healthcheck 流在 findings 非零时
  于聚合报告附「异常项分布」pie（findings 按域计数，数据来自检查器实测，零 LLM
  编造面；标签取域 slug 尾段，计数降序+同数标签字典序保证确定性；零异常不画图）。
- **mock 报告样例补拓扑图**：接入层 Nginx→应用层 app-01(warn)/app-02→数据层
  MySQL(down)/Redis 五节点五边，`BQ_LLM_MOCK=1` 演示开箱见图。

### Tests
- `protocol/report_test.go` T-charts-5：topo 正常解析、deployment 别名归一、
  source/target 键回退、状态词归一（healthy/error/警告）、id/label 互回退、
  空端点边丢弃、缺 type 推断、幽灵端点协议层保留。
- vitest `charts.test.ts` topo 四组（正常解析/别名与推断/漂移容错与幽灵边剔除/
  脏数据去重）+ `TopologyChart.test.tsx` 组件冒烟（列排与组标题、路径+箭头计数、
  状态描边、无 NaN 坐标）+ `TestAggregateChartsPassthrough`（去重/无标题不判重/
  上限 8）+ `TestMergeJudgeChartsPassthrough`（orig 在前合议在后）+
  `TestFindingsDomainChart`（降序+字典序+空 nil）；go test 全量、vitest 182/182、
  console-build 与 go build 成对、architecture-check、e2e 全量 **529/0** 三轮
  （BQ_E2E_PORT=8944；8943 会撞 A79 段写死的独立实例端口，主实例被级联 pkill
  属假失败；第三轮起含 A12 图表透传回归门两断言：聚合报告 charts 非空 +
  topo 端到端到达聚合层）通过；mock 实例（:8945，embedded_console）真浏览器实测四图型同屏
  渲染（饼/折线/柱/拓扑——拓扑图三列分组、状态描边高亮、箭头与端口标签均正常）；
  实弹 API 验证巡检聚合报告 5 子报告 ×4 图去重为 4 张全型保留。

## [Phase③] - 2026-09-25 · 批次五十六 C：MCP 远程 OAuth 全栈（授权码+PKCE，控制台授权）

设计：`docs/MCP_UPLIFT_DESIGN.md` §7.3。配置：`mcp.servers.<n>.auth: {type: oauth2,
client_id?, client_secret?($ENV), scopes?, metadata_url?}`——授权码+PKCE 单形态，
client_credentials 裁定不做（mcp-go 无此 grant，等真实 IdP 需求）。

### Added
- **agentkit v0.10.21/22**（双远端）：`ServerConfig.OAuth` dial 分支走
  NewOAuthStreamableHttpClient（PKCE 恒开，TokenStore 必填 fail-fast）；
  OAuth 授权必需错误**不进部分失败容忍直通调用方**（401 是可行动确定态）。
- **OAuthManager**（internal/mcpclient/oauth.go）：授权单 state+PKCE verifier 内存
  登记复用（5min TTL 单次核销），HandleAuthRequired/CompleteCallback/事件
  mcp_oauth_required|mcp_oauth_authorized；授权单进程内语义（cluster 需会话粘性，
  回调落无单副本=重新发起）。
- **密封 TokenStore**：mcp-go transport.TokenStore 的 DB 实现——token 序列化过
  MasterKey 密封落 bq_setting（重 dial 跨连接存活；落库内容无明文，测试断言）。
- **回调端点** `/api/v1/mcp/oauth/callback`：IdP 302 落点，**匿名+state 对账**
  （设计修正：裸 GET 带不来 Bearer，requireAdmin 不可行；state 单次+TTL+服务端
  持 verifier 即 CSRF 防护，token 交换需服务端凭据）；极简 HTML 自动关页。
- **状态面**：OAuth server 走真实建连探针（`ProbeServerStatusDial`——授权必需态
  只有 Initialize 撞 401 才暴露）；状态枚举增 authorization_required（挂授权
  URL）；控制台「需要授权」徽标+「去授权」按钮（新窗跳 IdP，回调自动关页）。

### Changed
- redirect base 复用 `notify.base_url`（控制台外网前缀，空=127.0.0.1 回退）；
  auth 段严格键校验（type 恒 oauth2，未知键/type 拒载）。
- Go 全链测试钉住（httptest 假 IdP：401→授权单→回调→密封落库→Bearer 复连→
  state 重放拒绝）。

## [Phase③] - 2026-09-25 · 批次五十六 B：MCP 面对标 ZCode——状态面/超时分层/预算分级/观测面/_meta 透传

设计：`docs/MCP_UPLIFT_DESIGN.md` §7.2/§7.4 批次 B。

### Added
- **MCP 状态面结构化**（对标 ZCode /mcp status）：`/api/v1/mcp` 清单新增
  conf_enabled/runtime_enabled 两态外显 + status（connected|failed|disabled|off|
  unknown）+ transport + tool_count + last_error/failure_kind 内联 + tool_risks
  风险级；探针走协议 ping（agentkit v0.10.20 独立 5s 预算），**未建连=unknown
  不强拉建连**——清单页即时返回无「打开页面唤醒全部 server」副作用；控制台
  MCP Tab 状态徽标 + 失败错误内联 + 工具标签按注解风险级着色。
- **`_meta` 请求上下文透传**（agentkit v0.10.20 `Pool.RequestMeta` 装饰器）：
  session_id/trace_id/caller 经 ctx 携带注入每笔 MCP 调用 `_meta`
  （com.bianque/* 命名空间，stdio/HTTP 通吃）；采集面（expert slug）/编排直调
  （chain）/自检面（selfcheck）三路 caller 可辨；terminalx 审计行尾追加
  request_context 字段（非空才渲染，Python 基线对拍不破）。
- **MCP 调用观测面**：`bianque_mcp_tool_calls_total{server,tool,outcome}` +
  `bianque_mcp_tool_latency_seconds` 直方图——采集面与编排直调双路统一挂点
  （最内层计时，排队在锁外）；outcome=ok|error（isError 业务失败已降级不计）。
- **超时分层**：`mcp.connect_timeout` 全局连接+列工具预算（per-server timeout
  覆盖；0=agentkit 缺省 30s），与调用超时 tool_timeout 分离；探活独立 5s 预算。
- **结果预算分级**：per-server `output_budget_bytes` 覆盖全局 64KB（负=该 server
  关闭预算）。

### Fixed
- **/metrics 指标可见性挂账收口**：带 label 的 Vec 指标在首个样本前不出现在
  /metrics（client_golang 语义——无子序列无 family；此前误判「注册时序」挂账）。
  MCP 工具指标按血缘授予面（确定部署清单）启动预播种 0 值序列——t0 即完整可见
  （215 实测 330 序列），告警 absent() 与看板无空窗；Unlimited server 无法枚举，
  首调自现。其余带 label 指标（模型名等运行时形态）维持标准语义。

### Changed
- MCPServer conf 严格校验键白名单扩容（concurrency/output_budget_bytes 同族）。

## [Phase③] - 2026-09-24 · 批次五十六：MCP 面对标 ZCode 批次 A（实锤缺陷修复 + 注解消费 + 可切换并发）

设计：`docs/MCP_UPLIFT_DESIGN.md`（四决策点已拍板；本批=批次 A，批次 B=状态面/_meta、C=OAuth 后续）。

### Fixed
- **双层观察包装摘除**（实锤缺陷）：agentkit mcp 池出口本已 `WrapErrorAsObservation`，
  `toolsFor`/`InvokeTool`/`toolsForServer`/`invokeMCPTool` 四处再包 bianque 副本一层，
  两套类型幂等检查互不识别——全部摘除，`internal/mcpclient/observe.go` 副本删除
  （该文件自注「待 agentkit 内置后可摘」，v0.10.19 起兑现）。
- **InvokeTool 装饰链对齐采集面**：直调路径补 OutputBudget（此前链节点确定性直调
  可无预算炸上下文）+ RedactMask；此前仅超时+审计门。

### Changed
- **url 并发治理三档可切换**（前身=批次五十三全量串行化）：`mcp.concurrency`
  全局 `serial|annotations`（缺省 serial）+ per-server `serial|annotations|concurrent|
  default` 覆盖；annotations=注解驱动读读并行（`ConcurrentSafe`=readOnly+idempotent，
  对标 ZCode）、serial=整 server 互斥（k8sgpt 上游并发缺陷保守档）、concurrent=直通。
- **agentkit v0.10.19**（双远端已发）：工具目录层——tools/list 建连后仅走线一次缓存
  （此前每次专家装配/直调全量走线）+ 注解归一提取 `Pool.Hints()`；eino-ext
  components/tool/mcp 依赖随之移除（转换自持）。
- **审计门 Mutating 注解覆盖**：注解显式只读 → 覆盖动词启发式（根治「run_analyzers」
  类「run*」误报）；注解缺失/非只读回落动词启发——只降不升，第三方无注解工具不升险。
- **tools/ 只读注解全量补齐**：`serverkit.ReadOnly()` 助手 + 35 个采集/查询类工具
  挂注解（44 工具中 9 个执行/写类保持缺省 destructive）；README 计数 8/42→9/44 修正。

### Added
- **MCPServer conf 严格校验**（对标 ZCode 严格 schema）：未知配置键启动即拒载
  （此前静默忽略成「看似生效实则缺省」潜伏），并发档非法值同处拒载；单测钉住。
- etc/config-local.yaml 旧 OpenOcta 市场 MCP 段删除（8 条 enabled:false 与包声明
  7 yaml 双事实源漂移，包声明已是唯一事实源）。

## [Phase③] - 2026-09-24 · 批次五十五：插件三包收敛为两包（oo-devops 去重 + os-basics 兼并 k8s-pack）

### Changed
- **oo-devops 去重**（b4e47d2）：377→189 技能——convert 内建规范化同名去重（normKey，-ooN 改名根治；
  员工 skip slug 维度修复；内嵌技能员工域 skip）；curation 剔除 135 项非运维噪音与 5 项主机域让位；
  k8s-manage-employee 并入 k8s-employee；门面计数动态化（1.1.0）。
- **os-basics 1.2.0 兼并 k8s-pack**：specialists/k8s-health（P2，k8sgpt 桥）+ k8s-node-diagnosis 并入，
  slug 不变调度链无感；插件页收敛为「内置核心 + 市场包」两层；kubeconfig 凭证前提随迁（警告级）。

## [Phase③] - 2026-09-24 · 金标准评测基线 r2 + 工程卫生（lint 欠账清零）

### Added
- **金标准基线归档 2026-09-24**（23d0ccd，`scripts/eval-golden/score.md` + `out/baseline-20260924/`）：
  意图驱动创建+概念守卫+SlotProbe 落地后首轮全量基线（mimo-v2.5-pro 真实 LLM）——
  终态 **19/20 succeeded**（唯一 pending-timeout 为 docker-restart 执行超时，非路由错）、
  **路由 38/40（95%）**：18 条精确/合理命中（redis/mysql-dba/kafka/es 四条 oo-devops
  员工路由全中）；2 条部分分改进线入 baseline 文档（cert-expiry 落安全域词面已补，32d5106）。
  r2 回归（da257c8）插件收敛后 19/20 持平、r1 零分户全修。
- **评测基建四修**：runner 身份修复（205312f，匿名配额 5 问/天会拒掉第 6 条起用例）；
  配额覆盖自生成 `etc/config-eval.yaml`（eb42ec8，config-local 手加 anon_quota 撞 A76
  生成器重复键）；单例预算 900s→1800s（9f962cb，诊断段 85 次 LLM 调用约 18 分钟）；
  审批轮询键名 `data.items` 修正（9bda84d，原误写 approvals 致自动批准从未生效）；
  docker-restart 修复验证+断点续跑机制（0305516）。
- 员工 skillIds 映射回补两档兜底（e524dd5：独立技能规范化+跨员工内嵌规范化）。

### Fixed
- **静态检查欠账清零**（64c4952）：31 条 lint+4 文件 gofmt，`make lint`/`fmt-check` 回绿。

## [Phase③] - 2026-09-24 · 专家调度优化三阶段（设计提案全量实施）

背景：意图驱动创建落地后（目标确认/意图补全），用户诉求的下一环即「意图定了之后，
专家怎么被调度」。设计提案 6ede909（`docs/EXPERT_DISPATCH_DESIGN.md`）用户拍板
「全部都做」，三阶段全部落地。

### Added
- **阶段一**（6a2c287）：调度策略数据化（调度参数出代码进配置）+ 改派泛化（粘性失败
  改派从故障域推广到全域规则）+ 能力画像（专家画像供调度参考）+ 交接载荷结构化
  （DispatchContext，专家间交接不再是纯文本拼接）。
- **阶段二**（7645f93）：合议泛化（直派路径可请求二次意见）+ Supervisor-lite
  （调度质检员复审低置信派发；conf `scheduler.supervisor_enabled` 门控缺省关）。
- **阶段三**（c095343）：A2A 出向适配器——`tools/servers/a2ax` 桥 + `bq-markettool
  a2a-import` 导入外部 agent 卡；仅非流式最小闭环（card + message/send），流式/推送
  按真需求另立。
- 能力画像透出+会话头入口标签诚实化（391c26e，调度画像运营可见）。

## [Phase③] - 2026-09-23 · 意图驱动创建与目标反问（01cc857..b91f1e1）

### Added
- **意图驱动创建**（01cc857）：诊断创建去手选——目标类型由意图识别与主动反问承接；
  `Session.TargetPending` 三态反问状态机 + `@target:` 直改目标。
- 深挖清账（825122d）：主机名直取（形状规则防误伤）+ 概念题守卫
  （裸词 Kubernetes 劫持概念类根因）+ 工具面断链根治（统一 `${BQ_TOOLS_BIN}`）。
- 深度优化（a136d28）：多轮目标迁移（五重保守闸）+ `target_kind` LLM 槽位 +
  ask 态补洞 + 形状收紧；K8s 集群目标全链打通+「目标待确认」透出（df78e89）；
  列表目标显示诚实化（cf49fb5）；侧栏目标待确认透出+composer 反问态引导（e516c96）。
- 意图补全（b91f1e1）：SlotProbe 语义探针（硬规则路径语义槽探测）+ 远程限定词直进 +
  意图卡诚实化。
- 验收：e2e 527/0 全绿 + 真浏览器走查 + 真实 LLM 验证。

## [Phase③] - 2026-09-22 · 批次五十四：四路安全审计修复 + 分享 JWT 通道

### Fixed
- **四路审计 P0+P1**（604d607）：`auth.enabled` 缺省翻转（鉴权缺省开）+ 28 端点补
  `requireAdmin` + 分享写旁路收口（canManage）+ cases 报告 IDOR + netguard SSRF 防护 +
  登录限频；尾斜杠匿名前缀绕过 + 播种日志误报。
- **前端 401 面四连修**：弹窗死循环闩 / toast 轰炸静默 / 认证端点不劫持 / 文案用户化。
- **分享 JWT 通道**：resolve 签发只读凭据，匿名分享页复活。
- 部署注意：升级须配 `trusted_proxies`（反代出口记账真实客户端）。

## [Phase③] - 2026-09-22 · 批次五十三：插件容器模型 + 插件市场上线

### Added
- **插件容器**：LoadOutcome 容器+诊断码协议；技能预算（下沉 agentkit v0.10.18，
  bianque 改薄）；MCP 直调归两路；**包声明 MCP definition 缺省硬关**——激活=conf 覆盖
  （装包≠开洞），convert 产 definition+内容合法性 fail-fast（99edef2）；builtin 工具
  授予化（`server: platform` 保留授予名，f81cee1）；平台治理/执行链 slug 常量单源。
- **插件市场**：bq_plugin 市场运行时+管理 API（e2e P11 段 19 断言）；控制台市场页
  整页重写（对标 ZCode marketplace 形态）+ 扩展中心三 Tab（技能/MCP 收编内嵌）；
  三包门面重做（人话描述+版本透传修复，62cee63）+ 三包统一格式（provides/changelog）。
- **员工↔技能亲和匹配**：产品词↔名/分类/描述包含命中（cap12/员工），137 处补挂
  TOP 员工 5→17；**孤儿技能 6 管家员工承接 225 个**（未引用 199→2，专家 50→56）；
  oo- 员工 domain 语义化+路由词派生（a3426a9）。
- 续收：粘性失败同域自动改派一次（e15e8c0）；url 模式 MCP 探活进 /health（41a85f4，
  无声死亡显形）；url server 串行化避上游并发崩溃（655483d）；runner 重试提示词具体化
  点名 JSON 常见语法死法（ef2081d）。

### Changed
- MCP 工程收敛：独立仓 bianque-tools/aiops-tools 归档退役（attic/，9bb1144）——
  工具面随主仓 `tools/` 单源。

## [Phase③] - 2026-09-21 · 批次四十四：模型调用并发治理（对标 ZCode workflow-concurrency-governor）

背景：扇出场景（故障链 4 路并行专项、巡检多域、并行链分支）同时打同一模型端点，
配额型供应商直接 429 风暴——breaker 是被动熔断（失败后断），缺主动在飞数治理。

### Added
- **`llm.call_concurrency` 单模型在飞上限**（0=不限，缺省保守）：`internal/llm`
  新增 KeyedGate（按键 channel 令牌信号量，FIFO 公平，ctx 排队取消带 ctx.Err()
  退出）+ GovernorModel 装饰器（Generate/Stream 限在飞透传，WithTools 派生共享
  闸门——与 BreakerModel 同契约）。挂载点=router build 最内层（限真实端点在飞；
  failover 切备后备模型按自身模型名另计额度）。
- **单测四例**：上限封顶（10 并发 cap2 峰值≤2）/按键隔离/排队取消不占名额/不限档
  直通；GovernorModel 仪器化 mock 断言装饰器在飞封顶。

### 说明
- agentkit 本仓未动：v0.10.3→HEAD 已积 28 笔收敛提交（含 MCP isError 语义变更），
  消费跳跃需专门批次回归；governor 待下轮 agentkit 版本收敛时上收为 agentkit/governor
  （代码即位，迁移为复制级）。

## [Phase③] - 2026-09-21 · 批次四十三：执行面安全加固（对标 ZCode adapters/exec）

背景：terminalx 的本地执行（审批后真执行链的真身）存在两处与 ZCode exec 机制的差距：
输出采集 `bytes.Buffer` 无上限（`yes` 类命令数秒耗尽内存，Python 对拍实现同缺陷）；
超时取消经 CommandContext 默认只杀 `/bin/sh` 本体，管道/后台孙进程存活成孤儿。

### Added
- **单流输出采集上限** `execOutputCap`（1MB/流，cappedBuffer）：写满后继续排空（恒报告
  全量写入，子进程永不因写失败阻塞），超出丢弃并在结果尾部挂「已截断」标记。
- **进程组击杀**：`Setpgid` 让 sh 自成进程组，超时取消经 `cmd.Cancel` 对负 PGID 整组
  SIGKILL——CommandContext 默认只杀本体，孙进程（sleep/管道/后台任务）随组死亡
  （对标 ZCode 两阶段杀树的简版；SIGTERM 宽限在 5s 嗅探窗语义下从简）。
- **测试**：输出超限截断标记 + 超时杀组后 `kill -0` 探活孙进程已死（两例）；既有
  对拍用例（echo/退出码/sudo 嗅探/超时文案）全过——正常路径语义零变化。

### 已知差异（有意为之，记录在案）
- Python 对拍实现的输出无上限、超时只杀本体——两处均为 Python 同源缺陷，Go 侧修正
  而不沿用；截断标记为扁鹊新增形态。

## [Phase③] - 2026-09-21 · 批次四十二：会话内查找（对标 ZCode TaskFindDialog）

### Added
- **⌘F 会话内查找**（EventTimeline 非模态查找条）：对时间线全部条目的人话文本做多词
  AND 子串匹配——覆盖用户气泡/意图卡/环节卡（含工具参数与输出/通知/审批/合议/终态
  报告）；命中计数「当前/总数」、Enter/Shift+Enter 与 ↑↓ 按钮循环定位、Esc 关闭；
  命中卡片金色脉冲闪亮（find-flash，同 approval-flash 族）；条目注入 data-find 锚点 +
  平行查找文本数组（useMemo 扁平化）。
- 查找条浮于时间线右上（滚动跟随权/回底按钮之上），流式/树形/思维流三视图共享
  ⌘F 入口（查找仅作用于流式扁平列表）。

## [Phase③] - 2026-09-21 · 批次四十八：会话任务清单 todo（对标 ZCode TodoWrite/TodoRead）

背景：多环节深诊/多轮对话里模型重复已完成项、计划漂移——ZCode 用会话任务清单
（TodoWrite 全量替换 + reminder 注入）维持计划一致性。

### Added
- **进程内工具对** `todo_write`/`todo_read`（internal/engine/runner/todos.go，eino
  InvokableTool）：挂在 runner 工具装配（builtins 通道，非 MCP——会话作用域状态
  无需跨进程）；todo_write 全量替换语义（每次传完整清单，status ∈
  pending|in_progress|done，非法即 4xx 语义报错）；进程内存储，重启丢失可接受
  （计划脚手架 vs 事实型状态的边界，注释在案）。
- **reminder 注入**（对标 ZCode todo_reminder 通道）：清单非空时每轮系统提示前置
  「【当前任务清单】☑/▶/□ …」——对齐计划一致性，专家不重复已完成项。
- 观测面：todo_write 走既有 tool_call/tool_result 观测管道（参数即清单 JSON，
  时间线环节卡可见）；结构化 todo 事件卡待后续按需扩展。

### Notes
- 全链非流式 + 扁鹊专家单环节生命周期下，工具不注册进 MCP 面（会话状态出进程即
  失真）；跨重启恢复待需求立项。

## [Phase③] - 2026-09-21 · 批次五十：MCP 调用期自愈（agentkit v0.10.17，对标 ZCode callTool 自愈）

背景：MCP 工具的调用期死亡窗口——`Pool.Tools` 成功后、ReAct 真调工具时 tools 子进程
死亡——该 server 的工具在会话内持续失败（GetTools 路径的 evict+重连够不到这里）。
ZCode callTool 自愈：先查 disconnected 再重连、SDK 裸 "Not connected" 竞态重试一次。

### Added
- **agentkit v0.10.17**（本批上游收账，仓内 262357e）：`mcp.selfHealTool`——
  `Pool.Tools` 返回的每个可调用工具套自愈层（最外）；传输层死亡类错误
  （`isTransportDead` 判定：not connected/connection closed/broken pipe/EOF 等）
  时摘死连接→重连→GetTools 按名解析同名工具重试一次；重连失败/重试仍失败如实
  上抛（错误带自愈轨迹）。业务类错误（isError:true）不触发自愈。
- bianque `go.mod` 升 agentkit v0.10.17（扇出/长会话下 tools 子进程中途死亡自动恢复）。

### Changed
- `Pool.Tools` 装配顺序：自愈层在最外，errorAsObservation 观察包装在内层。

## [Phase③] - 2026-09-21 · 批次四十九：水平扩展就绪——会话 todo 跨副本化 + 扩展就绪设计

背景：用户明确扁鹊将多副本水平扩展（N 实例共享 PG，任一副本 dispatcher 可认领）。
批次四十八的会话 todo 是进程内存储——轮次跨副本漂移即丢计划。本批把 todo 落 PG，
并对中期立项项（授权作用域/MCP 池/memory 提取）给出多副本语义修正，全文见
`docs/SCALE_DESIGN.md`。

### Added
- **`bq_session_todo` 单行表**（session_id PK + todos JSON）：TodoStore 抽象为接口
  （Get/Replace），缺省进程内 MemTodoStore 保留为单副本兼容路径；run.go 组合根装配
  DB 后端适配器——任一副本的认领轮读到同一份计划。
- **docs/SCALE_DESIGN.md**：多副本模型盘点（共享真相源/副本本地/跨副本控制面）+
  中期项形态修正——授权作用域的「会话级不再问」必须落 PG（进程内 ruleset 多副本
  失效）；MCP 池三件套为副本内优化（tools 二进制发版需全副本滚动）；memory 提取
  调度器必须幂等 claim 或 leader 选举；全局在飞配额协调明确不做（延迟代价>收益）。
- **行往返单测**（repo_session_todo_test）：无行 nil/写读/覆写单行/删除四段。

### Changed
- `runner.TodoStore` 由具体类型改为接口（MemTodoStore 为缺省实现）；
  `runner.WithTodoStore` 注入跨副本后端。

## [Phase③] - 2026-09-21 · 批次四十七：诊断质量反馈工单（对标 ZCode feedback 现场预填）

### Added
- **反馈提交** `POST /api/v1/sessions/:session_id/feedback`（匿名可提交，creator 记
  请求身份）：kind ∈ helpful|issue（非法 400）；会话/案例/报告首段快照由服务端
  补齐（反馈与诊断结果天然可溯源——ZCode feedback「从错误现场一键带上下文」形态）。
- **管理列表** `GET /api/v1/feedback`（admin-only，requireAdmin 守卫）：新→旧，
  limit 钳制 200。
- **报告卡反馈锚点**：打字机揭示完成后出现「有帮助 / 有问题」按钮（报告没读完不
  催促评价）；有问题可附备注（≤2000 字）；提交后定格「已反馈」标签防重复。
- **e2e A78**：有帮助提交、问题反馈含备注、非法 kind 400、反馈列表匿名 403、
  管理列表含快照与备注。

### Notes
- 管理消费面 v1 只存不流转（open 单态），工单状态机（已采纳/开发中等九态）待管理
  页需求立项后扩展；DB 可查询不阻塞。

## [Phase③] - 2026-09-21 · 批次四十一：会话页轮级折叠组（对标 ZCode "Worked for Ns"）

背景：长诊断轮的时间线噪音是聊天区最后一块未对标的高价值面——ZCode 把已完成轮次的
过程细节收成一行 "Worked for Ns" 摘要，最终答复永远外露，异常轮强制展开。扁鹊的
多专家编排一轮动辄十几张卡，同病同治。

### Added
- **轮级折叠分段** `utils/timeline.ts buildRounds(items, finishedEvents)` 纯函数：
  以原始 `session_finished` 事件为轮收尾关闭器（成功收尾不产 notice 项，items 层不可见
  ——必须用事件归并，按 occurred_at 与 items 交错结算）；用户气泡 / 会话起点 / 终态
  报告独立成段永不折叠；轮组带状态（succeeded / needs_review / failed / interrupted /
  live）、起止时间与项数。
- **折叠规则**（对标 ZCode 折叠默认开合 + forceOpenHistory）：成功/待复核轮默认收合成
  一行「已完成本轮 · N 项 · 耗时 Xs」（待复核带 ⚠ 标注），点击展开/收起；失败/取消/
  超时轮强制展开——错误上下文不该被折叠藏起来；进行中（live）恒展开不可收合。
- **单测三例**（buildRounds）：两轮会话的分段结构（成功轮可收合含耗时锚点、失败轮强制
  展开）、live 组恒展开、needs_review 标注。

### Changed
- EventTimeline 流式视图改为分段渲染（轮组展开=明细平铺+可选收起行）；树形/思维流
  视图不变。

## [Phase③] - 2026-09-21 · 批次四十：身份登录+会话隔离+行为日志+匿名限额+邀请码注册

背景：控制台从「单演员」走向多人使用（spec 2026-09-21-identity-isolation-accesslog，
八项决策拍板）。复用既有 JWT/operator 通道与 Session.Creator，**会话表零改动**。

### Added
- **身份面**：`bq_user` 账户表 + `POST /auth/login|register`、`GET /auth/me`、`POST /auth/password`；
  JWT 带 role claim（缺 claim 旧 token 降级 admin）；首启播种 admin（`BQ_ADMIN_USER/PASSWORD`，
  缺省 admin/admin，登录响应带 default_password 标记引导改密）。
- **会话数据隔离**（`auth.isolation` 缺省开）：非属主 403/列表不可见；admin 全见；活跃分享
  豁免（分享链接持有者同权读取，撤销即失效）；系统/存量会话（creator 空或 automation:/alerts:）
  仅 admin。守卫面覆盖详情/注入/取消/删除/改名/分享/队列/goal/thinking/压缩/提炼 16 端点。
- **匿名可用**：前端 X-Client-ID（localStorage UUID）锚定匿名身份（`anon:<cid>`，缺头回落
  按 IP）；匿名期会话在登录/注册时按 client_id 收编（UPDATE creator 一次性迁移）。
- **行为日志**：`bq_access_log` + `internal/accesslog` 中间件（IP=XFF 首跳+RemoteIP 并记/
  身份/行为/状态/耗时/会话 ID）——带缓冲 channel 异步批量落库（满则丢不拖主链路），
  保留期按天清扫（30 天）；`GET /access-logs` admin-only 查询；不记请求体（脱敏红线）。
- **匿名限额**（`auth.anon_quota`，缺省 2 层 5/天+IP 30/天，显式 0=关）：一次提问=一次
  Create/InjectInput（排队入队时计，Promote 不重复计）；扣减走 bq_quota_usage 条件 UPDATE
  CAS（重启不丢、删会话不返还）；触顶 429 带登录引导文案；`/auth/me` 下发剩余额度可视。
- **匿名强制快档**：Create 时 thinking 钳 off（token 消耗第二杠杆）。
- **邀请码注册**：`bq_invite_code` 一次性码（admin 生成/作废，`POST|GET /invites`）；
  注册端点按 IP 限 5 次/天（复用配额表 `reg-ip:` 键）；码失效回滚建号。
- **前端**：登录/注册双 tab 对话框、TopBar 身份徽标（匿名剩余额度/用户名/ADMIN/默认口令
  标记）、平台管理组新增「访问日志」「邀请码」两页（routes.ts 注册表）。
- **jwt_secret 随机兜底**：未配置 `auth.jwt_secret` 时启动期 crypto/rand 生成（登录/注册
  签发可用；密钥不可伪造防匿名面伪造 admin token；代价是重启后登录态失效）。
- **e2e A24+ / A76**：A24 段补播种登录+改密标记/错误口令 401/匿名 me/注册无码 400/管理面
  401；新 A76 独立实例（8942，isolation on + 限额 2/5）：隔离正反 403/admin 全见/匿名快档
  钳制/身份层与 IP 层触顶 429/邀请码注册收编+一次性/访问日志 admin-only。主实例
  BQ_AUTH_ISOLATION=false 保持既有断言零漂移。

### Changed
- `SessionSvc.Create/InjectInput` 增 Viewer 参数（机器路径传零值豁免配额与快档钳制）；
  匿名强制快档挂 `auth.anon_force_fast` 开关（缺省开；e2e 主实例关——reasoning 断言与
  running 窗口依赖深档节奏）；InjectInput 补归属守卫（15 守卫点位曾漏它，越权注入还会
  多扣配额——A76 实弹抓回）；
  `ListSessionSummaries` 增 owner 过滤参数；auth 中间件 disabled 态宽容解析 Bearer
  （解析失败按匿名放行）；`mw.JWTAuth` 无条件初始化（不强制登录模式也支持服务端签发）。

## [Phase③] - 2026-09-21 · 批次三十八：诊断链断点续跑（对标 ZCode dynamic-workflow amend-resume）

背景：RecoverInterrupted 的 deny-by-default 裁定（中断即 failed，"用户可注入新输入续跑"）
明示邀请了重跑，但重跑会从头执行全部节点——重复烧 LLM、重复产生环节行。本批给「显式
重跑」加节点复用：ZCode 的 journal 短路重放（siteId@ordinal 身份 + inputHash 防御）取
扁鹊简版。**中断收敛语义不变**——本批只服务显式续跑。

### Added
- **锚点表 `bq_chain_resume`**（一会话一行）：链运行中每完成一个只读节点（agent/tool）
  增量落 {path, ref, report}（path=画布同构路径；ref=专家 slug/工具引用；report=节点
  产出原样 JSON）。崩溃后行保留；首个节点完成才建行（无空行噪音）。
- **复用语义**：重跑时 chain+inputSHA（原始输入 sha256——flowInput 含历史会漂移不可用）
  双匹配才复用；path+ref 双重比对，链定义被编辑导致身份不符的节点照常执行；复用节点
  不建环节行不烧 LLM，chain_node 事件带 `reused:true`（画布高亮同源）。换链/换输入
  → 锚点重置；跑完/人工闸门终止 → 删锚点；编排被取消/停机打断 → 保留。
- **边界**：approval/execute/notify 节点不落锚点不复用——人工决策与新上下文绑定（重跑
  重新提审），副作用节点重跑即重新执行（显式续跑即知悉）；condition 不落锚点（廉价重
  判，复用 last 报告后路径自洽）。
- **e2e CH-R**：链会话节点 0 完成后同文接管（ErrSteered）→ 同输入重跑 → reused 事件
  + 跑完锚点删除；单测三例（复用/换输入重置/打断保留）。

## [Phase③] - 2026-09-21 · 批次三十七：控制台 UI 对标 ZCode Web 工作台（搜索/聊天区/自动化/插件）

背景：对 ZCode `packages/ui`（Web 工作台组件库）三路勘探——command-center 命令面板、
聊天区（timeline scroll anchor / 折叠组 / 工具卡）、设置与插件市场页——挑选高价值
UI 模式落地到扁鹊控制台。勘探结论与 file:line 证据见会话记录；本批四件全为前端面。

### Added
- **⌘K 命令面板**（`CommandPalette`，对标 command-center）：一个输入框统一「页面命令 +
  会话跳转」——12 个页面导航命令 + 新建诊断/刷新列表动作 + 会话标题/case_id/主机搜索；
  scope 双通道（`>`/`#` 前缀与胶囊 tab 双向同步）；多词 AND 命中高亮（区间合并 mark
  渲染）；空查询显示搜索历史 chips（localStorage `bianque:cmdk-history` 12 条、点击
  回填、可清空）；↑↓/Enter/Esc 键盘导航。侧栏内联框回归「当前列表过滤」本职，不再抢 ⌘K。
- **聊天区回到底部悬浮钮**（对标 timelineScrollAnchor 的跟随权可视化）：`useAutoScroll`
  的跟随权从 ref 提升为 state（仅越阈翻转时重渲染），用户上翻脱离跟随即浮出圆形按钮，
  点击恢复吸底——流式推送不再把人从历史翻阅位置拽走。
- **cron 人话摘要**（`utils/cron.ts`，对标 automationFormat.describeCron）：每天/每周 X/
  每月 D 日/每 N 分钟/每小时/每 N 小时八类常见形态翻人话，翻不动的回落原文标「自定义」
  （Tooltip 保留原始表达式）；自动化页加 状态筛选胶囊（全部/启用/停用/已完结，计数）。
- **插件页搜索与分组**（对标 PluginStore 的分区浏览）：页内搜索（名称/描述/专家/技能，
  多词 AND）+「需要关注（前提缺失）/就绪」两组分区置顶呈现。

### Changed
- `useAutoScroll` 返回值由裸 ref 改为 `{ref, pinned, stickToBottom}`（唯一消费方
  EventTimeline 已同步）。

### 不引入（明确不做）
- 设置页覆盖层化（ZCode RootWorkspaceContent 的保活覆盖）：需重构路由级跳转，收益
  主要在返回速度，暂缓；SettingsRow 行式原语、快捷键管理面同理留后续。

## [Phase③] - 2026-09-21 · 批次三十六续：会话页记忆面可视 + 手动压缩（对标 ZCode /compact）

背景：批次三十六本体落地跨轮压缩后端面，本批把它搬到用户眼前——ZCode 的 /compact
是显式维护动作，压缩边界在时间线可见；扁鹊对齐为「记忆标签 + 手动压缩 + 详情透出」。

### Added
- **手动压缩端点** `POST /api/v1/sessions/:session_id/compact`（IDL 域文件+hz 生成）：
  `scheduler.CompactNow` 无视 `compact_threshold_tokens` 强制折叠一轮（显式动作不剥夺，
  负值配置只关自动压力折叠）；preserved tail 底线——只剩最近一轮原文时不折（compacted=
  false 幂等回包），原文不退化为纯摘要；running/waiting_approval 拒绝 400（与编排并发
  会竞写压缩面）；manual 事件载荷带 `manual:true`。
- **会话页记忆标签**（SessionHeader「🧠 记忆 · N 轮」）：Tooltip 展示压缩摘要全文与
  保留轮数，点击 Popconfirm 触发手动压缩并刷新详情；无折叠材料（首轮/单轮）不渲染——
  没东西可折的按钮纯属噪音（对齐「总览行动台异常才亮」的认知成本裁定）。
- **详情透出记忆面**：SessionView 增 `memory_summary`/`memory_pendings`（dialogueHistory
  装配同源，用户可见模型「记得什么」——扁鹊透明化哲学对齐决策树 trace 留痕）。
- **e2e A75**（独立实例 8941，threshold=100000 隔离自动面）：三轮后手动压缩 compacted
  =true+夹具回显、preserved tail 保留 1 条、重压幂等 false、manual 事件恰 1 条、running
  400。

### Changed
- 无（纯增面；dialogueHistory 装配与批次三十六本体一致）。

## [Phase③] - 2026-09-21 · 批次三十六：跨轮上下文记忆面（ZCode 对标第二波）

背景：第一波（批次三十四）收口中断/队列/续跑/思考后，对 zai-org/ZCode 完整源码仓
（core 包 compact/context/system-reminder）做第二波勘探。扁鹊多轮诊断的记忆面只有
「近 8 条用户输入 + 上一轮结论截 1600 字」——final_report 单列每轮覆写，中期发现滚动
蒸发，长会话 LLM 重复探查。设计取舍见 `docs/ZCODE_WAVE2_SPEC.md`。

### Added
- **跨轮结论滚动压缩**：新表 `bq_session_compact`（会话唯一行：Summary 压缩摘要 +
  Pendings 近轮结论原文 JSON 数组 + FailCount 熔断计数）。FinalReport 五路覆写点
  （成功收尾/接管×2/取消/失败/shared 过期超时）前折叠旧结论——追加原文零 LLM 成本；
  估算 token 超 `scheduler.compact_threshold_tokens`（缺省 2200，负=关闭）才起
  【历史压缩】judge 只读环节折叠为结构化摘要，保留最近一轮原文（preserved tail）；
  连续失败 3 次熔断（继续追加原文，容量护栏 4 条丢最旧）；降级占位报告按
  isPlaceholder 判失败不采信当摘要。
- **token 估算单源** `scheduler.EstimateTokens`（字符÷3、CJK/全角×2，对标 ZCode 本地
  估算口径）：压缩压力预判专用，预算结算仍用 provider 真值。
- **system-reminder 统一注入通道** `scheduler.SystemReminder(source, body)`：source
  元数据 + 嵌套伪造标签转义（大小写/空白变体）单源；dialogueHistory 整块以
  source=conversation_history 包裹进 LLM 面（用户可见面零变化）。
- **压缩观测面**：`history_compacted` 事件（before/after_tokens 估算、summary_chars、
  pending_count）+ 时间线通知卡（🗜️ 摘要字数/保留轮数/前后 token）+【历史压缩】环节
  留痕可回放、用量照常归因。
- **e2e A74**（独立实例 8938）：threshold=10 钳低阈值 + BQ_MOCK_COMPACT 回显——续轮
  折叠、摘要落库、压缩事件恰 1 条、preserved tail、judge 环节留痕全断言。

### Changed
- dialogueHistory 装配扩容：【历史对话】→【此前诊断摘要】→【更早结论】→【上一轮
  系统结论】四段；压缩面读取失败静默降级（fail-open 不阻断编排）。
- 契约测试 parseIDLRoutes 正则补 api.delete——a0eb019 起队列/目标 DELETE 端点被误报
  孤儿（存量失败顺手修）。

## [Phase③] - 2026-09-21 · 批次三十五：诊断链画布编辑器 + chain_node 运行时拓扑 + 包链 def 端点

背景：链模板页 spec §9 裁定「一期不做画布：DSL 即 YAML」，本批次补课——画布为
编辑/查看双面，YAML 直编降级为双 Tab 之一；序列化口径 spec_yaml 直取直存不变，
服务端保存期全量校验仍是唯一法律（画布侧校验清单为 Go ValidateChainSteps 的 TS
镜像，仅做保存前预检）。

### Added
- **画布编辑器**：`chainGraph.ts` 纯函数层承担 YAML↔步骤树↔DAG 三向转换+分层布局
  （condition/parallel 分支横向展开、空 else 旁路侧弧绕行）+ 树编辑算子；画布七类
  节点（agent/tool/condition/approval/notify/execute/parallel）配色卡 + 触发输入/
  链终端点 + 命中/未命中/分支边标 + 方向箭头 + 分支列头标签；属性面板按类型分面
  （专家名册/MCP 工具下拉、when 字段-算子联动、parallel 分支管理）；节点增删/同层
  移位/类型切换（原位替换）、Delete/Esc 键盘操作；拓扑/YAML 双 Tab 双向同步（顶部
  slug/名称/描述为权威面，序列化前合并防漂移）；「服务端校验」按钮复用
  /chains/validate 带 outline 结构回显。
- **chain_node 节点执行留痕事件**：payload `{chain,path,node_type,status}`——path
  与画布节点 id 逐字同构（"0"主干 / "1/then/0"条件分支 / "3/branch/0/1"并行分支），
  status 与 CaseStep 终态同词表（succeeded/failed/skipped）+ 闸门扩展
  （running/waiting/approved/rejected/expired/blocked）；路径穿线覆盖主干递归、
  parallel goroutine 内联循环与 skip 留痕（walkChainPaths 带路径遍历）。
- **会话页运行时拓扑**：entry=chain 会话头部「链拓扑」入口，抽屉只读画布按
  chain_node 事件实况高亮执行路径（节点右上角状态点：执行中/等待审批脉动、未执行
  划线降透明）；状态源=sessionStore 事件账本（SSE 实况与回放同源，零额外接口）；
  画布渲染层抽离为 ChainCanvas 只读组件，编辑器与会话页共用。
- **包链 def 只读端点** `GET /api/v1/chains/def?slug=`：PackDefYAML 原样序列化
  ChainDef（前端 parseChainSpec 零改动）；当前 experts 资产无 chain.yaml（平台链
  编排硬编码在 scheduler），端点为包链数据化预留，未知 slug 返回空串。

### Changed
- 链模板页「新建/编辑」入口由 YAML 表单抽屉升级为画布编辑器（YAML 直编保留为
  双 Tab 之一，双向同步）；捎带并行演进的链 validate/runs 端点与运行记录/目标
  主机 UI 收账。
- e2e 链模板段新增三条 chain_node 断言（节点级留痕、未命中分支 skip 带画布路径
  1/else/0、condition 事件携带命中分支）。

### 依赖
- web 新增 `js-yaml`（v5，自带类型；pnpm）。

### 验证
- vitest 157（chainGraph 19 + chainRuntime 5 新增）、e2e 379/379、tsc/eslint/
  go build/test 全绿；实弹：mock 跑通含条件分支链，事件路径逐条核对、画布高亮
  与编辑回读全链通过。

## [Phase③] - 2026-09-21 · 批次三十四：对话引擎面补强（真队列 + 中断占位 + 续跑预算 + 跨副本取消 + 思考档位 + 目标驻留）

背景：对标 ZCode 内核挖掘（`docs/ZCODE_RESEARCH.md`）+ 扁鹊四线现状摸底，结构性
问题归纳为「队列不真、中断无痕、续跑无界、跨副本不可控」。规划与拍板单见
`docs/CONVERSATION_UPLIFT_SPEC.md`；本批次 P1-P3 全量落地（P3-4 跨供应商归一按
spec 裁定继续挂起）。

### Added
- **P1-1 真队列**：新表 `bq_session_input` 逐条记账（admitted/consumed/cancelled/
  discarded + 结算原因词表），取代 pending_input 单列 `\n` 拼接伪队列（旧列保留一版
  兼容读写）；消费模型=认领时取全部 admitted 拼接为一轮（保多专家编排成本模型）；
  准入钳制 8 条/64KB 超限 400；取消/失败/超时/重启四路收尾逐条结算（cancelled_by_user/
  session_failed/session_resumed…）不悬挂。P2-3 队列管理面：GET/DELETE/POST promote
  三端点（promote=条目翻接管语义 + ErrSteered 协作中止）。
- **P1-3 中断占位**：环节状态机新增 `interrupted` 终态（running→interrupted）——用户
  取消/接管/会话超时/进程停机导致的环节中止不再伪装 failed；占位报告写明被中断原因；
  收尾报告（取消/接管/超时/恢复收敛）附【被中断环节】清单，下一轮对话历史如实携带，
  LLM 续跑时自行决定重做或跳过（对标 ZCode「interrupted before resume」占位）。
- **P1-4 续跑预算**：`scheduler.max_auto_continues`（*int 三态：缺省 5/显式 0=禁用/
  负=不限）+ `scheduler.session_token_budget`（0=不限），排队续跑与目标续跑共用同一
  计数（bq_session.auto_continues）；达限收敛 succeeded+needs_review+queue_abandoned
  明示结算，不再静默续跑；`scheduler.continuation_wall_clock=shared` 可选共享墙钟
  （bq_session.deadline_at 锚点，缺省 per_turn 保持旧行为）；续跑事件带
  continuation_round/max_auto_continues。
- **P1-2 失败路径排队收口**：失败收尾默认明示结算排队（queue_abandoned 事件含预览）；
  `scheduler.retry_queued_on_failure` 可选自动重试一轮（仍受预算闸约束，缺省关）。
- **P2-1 跨副本取消**：`session_cancel_requested` 控制事件 + `WatchCancelRequests`
  1s 轮询 bq_event（append-only 幂等，重启回放对非运行会话 no-op）；Cancel API 于
  本副本信号未命中时发布并返回 `accepted:true`（409→202 受理语义，异步生效）——
  跨副本取消从「拒绝+最坏 30 分钟恢复循环兜底」变为秒级。
- **P2-4 会话级思考档位**：bq_session.thinking（auto|on|off）+ POST
  /sessions/:id/thinking；`llm.ModelRouter.Resolve` 按档位选链（off=快档/on=深度档/
  auto=前缀路由），runner RunRequest.Thinking 透传，调用与 llm_usage 归因同链
  （WithAttributionModel 回填）。注：agentkit 无 extra_body 钩子，档位为模型链切换
  而非供应商 thinking 参数直传（GLM enable_thinking 留待 agentkit 支持后接入）。
- **P3-1/P3-2 目标驻留**：新表 `bq_session_target` + goal 绑定/取消端点；成功收尾
  队列空且目标 active 时 judge 角色跑【目标核验】只读环节（步骤留痕/用量归因/无工具
  派发权）——passed→goal_completed 收敛；未达成且预算未尽→注入【目标续跑】合成消息
  开新轮（user_input 带 goal_continuation 标记）；预算尽→目标 paused+needs_review；
  验证器失败 fail-safe（不续跑不判完成）。防循环=验证器+预算闸，不设硬迭代上限。
  ops-scheduler dispatch_allow 增补 workflow/verdict-judge 边（seed+experts 双树同步）。
- **P3-5 反问轮观测**：clarify_asked 显式事件（keyword/question 随 payload）。

### Changed
- HandleTask 认领消费改为 bq_session_input 事务消费（并发注入不丢不重）；收尾续跑
  判定读队列表；P3-3 截断链八处阈值收敛 `scheduler/limits.go` 单源（reasoning 16K/
  工具 500·2000/历史 8·300·1600/接管 150·1200 等）。
- mock 增【目标核验】嗅探分支（BQ_MOCK_GOAL_VERIFIED=1 控制达成/未达成夹具）。

### Frontend
- reasoning_tokens 全链透出（domain/usage/displayUsage max 合并 + TokenBar 悬浮层
  「推理 token」行）；环节徽标「已中断」（StatusTag/theme stepTone）；气泡状态机补
  「已移除」（queue_removed 文本前缀关联）与 queue_abandoned 落「已取消」；
  SessionControls 组件：队列抽屉（列表/移除/立即执行）+ 思考档位下拉 + 目标标签
  （轮次/暂停态/取消确认）与设目标弹窗；停止会话区分「已受理（他副本转发中）」。

### Fixed（完善轮，同日）
- Cancel 的 created/waiting_approval 分支漏结算真队列（仅 running 分支有）——取消后
  admitted 行残留成幽灵条目，队列列表对已取消会话仍可见；两分支补
  SettleSessionInputs(cancelled, cancelled_by_user)。
- thinking=off 时 mock/演示面仍流 reasoning 事件（模型链切换后 mock 无法感知档位）——
  runner 对 off 档在调度器出口吞 EventReasoning（agentkit 侧用量观测不受影响，预算
  记账保持真实）。
- SQLite 事务「先读后写」在他连接持锁时立即 SQLITE_BUSY(517)（gorm Transaction 默认
  BEGIN DEFERRED，busy_timeout 对升级型冲突不生效）——repo 层 busyRetry 三次退避
  包装队列/目标的四个事务函数（首轮 e2e A72 目标绑定 500 的根因）。
- goal_continuation 合成消息此前按「你」的蓝色用户气泡渲染——改为左对齐紫色虚线
  系统卡（目标续跑 · 第 N 轮），不与真实用户输入混淆。
- 目标生命周期事件（goal_set/goal_verified/goal_completed）与 clarify_asked 在时间线
  上此前落 buildTimeline default 分支静默丢弃——补通知卡渲染（绑定/逐轮核验结论/
  达成收敛/向你澄清），goal 面前后端闭环。
- 删除未使用的 InputReasonPromoted 死常量（promote 语义=翻接管，结算走 taken_over）。

### 验收
- go 单测全绿（新增 repo_session_input 5 例 + budgetState/extractNextAction/嗅探标记
  3 例；12 处测试夹具补齐新表迁移）；`pnpm vitest run` 157/157（+goal_continuation
  时间线用例+goal 生命周期渲染 2 例）；eslint/tsc 净；`make console-build` 过（前端
  产物进二进制链路验证）。
- e2e 全量 8933 隔离端口 **379/379**（存量回归零失败 + 新增 A70 真队列/A71 思考
  档位/A72 目标未达成预算收敛/A73 目标达成收敛，A70 仿 A38 running 窗口守卫防竞态；
  A39 补取消前排队结算 cancelled_by_user 与被中断环节 interrupted/清单断言）。

## [Phase③] - 2026-09-20 · 批次三十三：工作台认知收敛第二轮（词表单源 v2 + 表单分层 + 英文枚举清零）

背景：批次二十六立住骨架（导航分组/人话路由卡/总览行动台）后，审计定位剩余认知
成本集中在四个高频流的细节：自动化表单 11 字段平铺（全站概念密度最高入口）、工作
台面英文枚举直出（入口 incident/patrol/query、审批 request_type）、词表未真正单源
（query 一词三译「查询/问询」已漂移）、时间线卡面 raw slug 与 args JSON 平铺。
方案 A 经用户拍板；平台管理组文案不动的裁定沿用（只修 ChainsView 假加载 bug）。

### Added
- `utils/vocab.ts` 词表单源 v2：`ENTRY_PLAIN`（报障/巡检/查询，以发起弹窗口径统一）、
  `REQUEST_TYPE_PLAIN`（开放枚举已知值映射+原值兜底）、`RUN_STATUS_TAG`、
  `VERDICT_STANCE_META` 四组映射；消费分级约定上头（工作台强制/共享建议/平台组不消费）。
- `hooks/useExpertNames`：slug→专家人话名（名册未加载懒拉一次、失败回落 slug 尾段
  不重试），StepNode/StepTree/SpecialistGroup/ThoughtStream 卡面换名、raw slug 留
  Tooltip——排障口径不丢。
- `ObservationFeed.ArgsPre`：工具调用 args 默认一行摘要点击展开（tool-result 输出与
  终端块不收，排障主证据保持常驻）。

### Changed
- 自动化表单两段式：11 字段 → 基本段 5 项（名称/任务内容/触发/入口/目标机，按
  「做什么-什么时候-在哪」心智排序）+ 高级选项折叠（执行专家/执行策略/重叠/上限，
  Collapse forceRender 防 CreateSessionModal 同款懒挂载缺值坑）；字段名与默认值不变，
  建议卡草稿预填兼容。
- 自动化 entry 选项去英文后缀并统一「查询」（原「问询」）；建议卡/会话头/时间线起点
  行入口文案全部走词表，英文枚举直出清零。
- 审批面：request_type 人话化展示位（原值留 Tooltip；**L4 双确认短语保持原值**，后端
  按原值校验）；审批单号 220px 全串收前 3 段短码（`appr-{caseID 段}`），全串留
  Tooltip 与复制（copyable.text）。
- 合议立场/自动化运行状态词表收口：VerdictCard 删 STANCE_META 导出、ReportCard 同向
  vocab 取；AutomationsView 删本地 entryLabel/RUN_TAG。

### Fixed
- ChainsView 表格 emptyText 永久 Spin（空列表假加载）→ 品牌空态，外层重复空态块删除。
- SkillsView 表格补品牌空态（8 列文案不动）；会话侧栏空态加行动引导。

### 验收
- `pnpm vitest run` 125/125（+6 词表直测：entry 三型/未知回落/request_type 兜底/
  运行状态/合议立场）；eslint 净；`make console-build` 过。
- e2e 全量 8933 隔离端口 **352/352**；8951 独立实例实弹冒烟：/health ok、/console 挂
  新构建产物（bundle 含「任务内容/参数调优/审批单号」新文案）。
- 设计偏记：审计假设运行历史 session_id 是长串，实际形态 `sess-MMDD-xxxxxx`（16 字符）
  已属短码口径，该项不做无谓改动。

## [Phase③] - 2026-09-20 · 质量调优：mem-diag 报告「受限即拒判」——memory-analysis 判读义务补全（fixated 回归 3/3）

背景：工具面修复后 fixated 回归集 2/3，mem-diag 仍 unstable——挂的 epoch 证据全部
真实（Darwin 内核/load/磁盘水位），扣分点为「结论未直接回应内存状况（仅说明数据
不足无法确认）」。定性：评测宿主是 macOS，Linux 口径内存工具（free/proc/meminfo）
不可达，而 prompt 判读口径只导向「如实写受限」，缺「受限时的尽力判断」义务——
LLM 于是以「数据不足」整体拒判结论字段。

### Changed
- memory-analysis prompt（experts/ 运行树 + internal/agents/seed 双树同步）判读口径
  增补：**平台工具受限时仍须给出判断**——先穷尽间接证据（性能快照 load/swap 段、
  磁盘水位、OOM 迹象、上游报告内存证据），再给出有条件的初步判断（「未见内存不足
  迹象，依据 X」/「存在内存压力迹象，依据 X（局限）」）；禁止以「数据不足无法确认」
  整体替代结论字段，判断依据与局限在证据/未决项如实标注。与既有诚实纪律兼容：
  不编数据，只做有依据的推断。

### 验收
- fixated 回归集（3 用例 × 3 epochs，pass^3）：**3/3 = 100%**（bq-fixed-regress2-20260920，
  全部 1.00）——2026-09-20 评估报告的三类挂因（CPU 无 get_processes / 主机查询无
  get_system_inventory / mem-diag 占位证据）至此全部闭环。
- 已知漂移备忘：experts/ 与 seed 的 memory-analysis prompt 存在既有差异（seed 多
  柱状图说明段，非本次引入）；运行树为运行真值源，seed 为 fresh-clone 基座，后续
  整合批次可顺手对齐。

## [Phase③] - 2026-09-20 · 批次三十二：e2e 脚本样板收敛（helper 单源化 + 防 flake 加固）

背景：批次三十一规划的 e2e 脚本（1808 行回归网本体）自身收敛。探索分析给出 226 处
curl / 125 处 inline python3 提取的样板分布；本轮取保守迁移口径——只收敛「提取/
建会话/直达三连」三类机械样板，断言形态各异不强抽象（抽象收益低、断言文案回归
风险高）。

### Added（scripts/e2e-acceptance.sh helper 区）
- `jget`：JSON 点分路径提取单源（支持 key[n]/[n] 下标；输出与原 inline
  `print(d)` 同语义——bool=True/False、数字原样，**勿改 JSON 形态**，断言按原字面量
  匹配）；收敛 41 处提取样板。
- `create_session`：建会话单源（三件套 + EXTRA 附加字段；input 经 json.dumps 安全
  转义，规避手写 JSON 字面量的引号炸弹）；收敛 35 处。
- `run_route`：直达路由三连单源（A25 direct_route 泛化全局，A19/A20 收敛）。

### Fixed
- K2 飞轮检索断言防 flake：探针词命中从固定 `sleep 2` 改为轮询等待（上限 30s）——
  Rescan 异步建索引在大索引/高负载时会超窗（本轮实测两连挂后自愈的偶发假失败源）。

### 教训（迁移过程实测）
- 机械替换四类坑逐一踩中并修正：① host 非默认时位置参数错位（P24 的 kylin-39 被当
  entry）；② `.get('k','')` 后缀丢失（data.session / data 两形态）；③ `['a'][0]`
  下标不在点分正则内；④ print(Python bool)=True 与 json.dumps=true 的字面量差异
  （P8+/CH-2 断言按 True/False 匹配）。替换脚本产物必须 diff 逐形态核对后再跑靶。

### 验收
- bash -n 净；e2e 全量（8933，干净环境单实例）**PASS=352 FAIL=0**（迁移后两轮验证，
  首轮暴露的 4 处迁移 bug 全部修复）。
- 行数 1808→1841（净微增：helper 注释承载工程文档），价值在重复消除——后续改
  提取/建会话语义只动 helper 单点。

## [Phase③] - 2026-09-20 · 缺陷修复：工具面缺失静默降级致真 LLM 诊断三连挂（heimdallr 复测挂因闭环）

背景：heimdallr 真 LLM 稳定性复测（`lacus/heimdallr/docs/evaluations/2026-09-20-bianque-retest.md`）
pass^3=0/3：CPU 排查未调 get_processes、主机查询未调 get_system_inventory（各三连挂）、
内存诊断输出证据全 `[]` 占位的报告。逐层取证（评测库事件流 + prompt tokens 侧写 +
进程环境变量 + 双口径真机复现）定位根因链并修复。

### 根因链（取证摘要）
- **启动环境缺 `BQ_TOOLS_BIN`**（ps eww 实证 8900 实例 env 无此变量）→ conf 的
  `${VAR}` 引用展开为空 → 全部 7 个 enabled MCP server 被剔除 → pool 未装配 →
  所有专家工具面只剩 use_skill。
- **prompt 与 tools 参数静默失配**：专家 prompt 通告了采集工具清单，但 tools 参数为
  空——LLM 三种失效形态：① 一轮直接编报告（executed_steps 幻觉自述「已调
  get_system_inventory」）；② 幻觉调用未注册工具（事件流出现有 tool_call 无
  tool_result 的脏数据，如 sess-0920-u6qj86 的 t3）；③ `[]` 占位证据 + 高置信
  （rubric 0.00 挂例的字段级证据）。
- **/health 掩盖**：`len(selfcheckCfgs)>0` 才注册 mcp-tools 检查——「全部剔除」这个
  最坏形态恰恰不注册，探活只剩 db 全绿。
- **e2e 全绿的掩盖面**：mock 模式不依赖 MCP 池，工具面缺失不影响 mock 行为。
- `allow: []`（空=全部工具）语义全链验证无误；9-14 首轮挂因（有工具时的选择漂移）
  与本轮（无工具可调）是叠加的两层问题，本轮修后者。

### Fixed（bianque）
- **prompt-tools 一致性守卫**（runner.Run）：声明了 MCP grant 但一个工具都没绑上时
  （池未装配/server 剔除/禁用/建连失败/白名单全 miss），系统提示注入【工具面缺失
  声明】诚实性纪律（禁止虚构 executed_steps 与数据、证据如实标注「工具不可用」、
  置信度按无数据口径下调、小结提示修复后重诊），并经 onWarn 进 report_validated
  warns（控制台可见）。toolsFor 改逐 server 请求以拿到细粒度缺失名单（部分失败容忍
  语义不变），新增单测 4 例。
- **启动汇总告警**：expandMCPRefs 剔除名单入 `Config.MCP.Dropped`，剔除数>0 时打
  ERROR 级汇总日志（含修复指引 export BQ_TOOLS_BIN）。
- **/health 显形**：MCP 全剔除时注册恒失败的 mcp-tools 检查项——探活直接 503 +
  error 明细，不再「只剩 db 全绿」的假象。

### Fixed（heimdallr，判定面）
- **SSE 工具轨迹收集时序缺陷**：collectEvents 原为与会话并行的实时订阅，挂在
  httpDoer 30s 超时上——长会话（2-4 分钟）后段的工具调用全部漏收，tool_used 判定
  系统性误报（实证：DB 事件 14 个 tool_call、轨迹收 0 个）。改为终态后拉一次事件
  回放（读到 session_finished 即收全断开），事件类型 data.type 优先、event: 行回退；
  heimdallr target 测试绿。

### 验收
- 双口径真机：缺 env 实例 /health 503 + mcp-tools error + 启动 ERROR 汇总 + 会话
  warns 留痕 + LLM 遵守诚实纪律（confidence=low、零编造、零幻觉调用）；正确环境
  实例 ask-ops 正常连调 get_system_inventory/get_performance_snapshot/
  get_hardware_inventory 出真实报告。
- go test 全仓绿；e2e 全量（8933）PASS=352 FAIL=0。
- **heimdallr fixated 回归集（3 用例×3 epochs，pass^3）0/3 → 2/3**：cpu-rootcause 与
  query-hostinfo 两个三连挂转 PASS（1.00，get_processes/get_system_inventory 均被真实
  调用且判定器可见）；mem-diag 转 unstable（证据已全部引用真实数据——系统运行时间/
  负载/磁盘使用率，挂的那个 epoch 扣分点是「结论未给出内存明确判断」的采样波动，
  原「[] 占位 + 高置信」缺陷形态消失）。

## [Phase③] - 2026-09-20 · 批次三十一：前端 web/src 整合（样板收敛 + 单源化 + 死代码清理）

背景：后端四轮整合（27-30）收官后转向前端 web/src（12.2k 行）。探索代理 14 项候选 →
逐项核实 → 9 项实施；e2e 脚本样板收敛（226 处 curl/125 处 python3 断言样板）涉及
1808 行回归网本体，留批次三十二单独做。spec 见
`docs/superpowers/specs/2026-09-20-frontend-cohesion-design.md`。

### Removed
- 死导出/死类型/死 action：`stepTree.treeIsEmpty`、`planReport.parseLlmAssessment`
  （全仓零引用）；`api.Envelope<T>` 改由 client.ts 真实消费（内联断言语义化，契约
  注释保留）、`api.LineageResult`、`domain.OperationVerdict` 删；sessionStore 的
  `setSessions`/`setReport` 两 action 删（sessions 刷新走 refreshSessions，report 仅
  applyDetail/fetchReport 内部写）。

### Added
- `utils/datetime.ts`：`fmtDateTime`/`fmtClock` 时间格式化单源（统一 NaN 守卫）。
- `utils/noticeText.ts`：五类通知事件的 payload→文案/级别纯函数。
- `hooks/useListResource.ts`：列表页「装载→渲染→错误 toast」骨架。
- `hooks/usePolling.ts`：定时轮询骨架（`whenHidden` 参数化）。
- `components/shared/confirmOnDisable.ts`：「停用需确认、启用直通」交互骨架。
- `client.errMsg(e, fallback)`：组件面错误兜底单源。
- `assetNavStore.openSession(id)`：跳会话时间线单源。
- `StatusTag.APPROVAL_STATUS_VIEW` + `ApprovalStatusTag`：审批状态词表并入「状态词表
  唯一出处」。

### Changed
- 时间格式化三套同义实现（AutomationsView/ApprovalsView fmtTime、EventTimeline/
  ThoughtStream timeOf、UserMessage 内联）+ 5 处无守卫 `toLocaleString()`（脏时间串
  渲染 "Invalid Date" 的隐患）全部收敛 datetime.ts。
- 15 文件 27 处 `e instanceof Error ? e.message : '…'` 收敛 client.errMsg。
- 审批状态映射两份拷贝收敛 StatusTag——**两份已在 expired 文案漂移**（卡片「已超时
  自动驳回（未批不执行）」vs 列表「已过期」）：单源为 short（列表/标签）/long（卡片
  详释）双面，Tabs 筛选标签对齐「已超时」。
- 跳会话三处三写（两处逐字相同 + Overview 顺序相反，同帧执行无观察面差异）收敛
  openSession。
- 四处「停用需确认、启用直通」modal.confirm 骨架收敛 confirmOnDisable（文案保留
  各域原文）。
- 五个列表页（自动化/技能/插件/MCP/链）fetchList 五连样板收敛 useListResource——
  错误提示从固定文案升级为 errMsg 透出后端信息（fallback 保底）；ApprovalsView
  （按 tab 参数化重拉）与 CredentialsView（rows+types 双响应聚合）不适用骨架保留手写。
- 三套手写轮询收敛 usePolling：会话列表 `whenHidden` 刻意缺省 true（多操作者后台
  可见性，注释在案勿「统一」），审批/总览隐藏跳过语义保持。
- buildTimeline 五段大号通知文案（操作审计/来源告警/身份违规/配对异常/会话终局）
  拆 noticeText.ts 纯函数，主函数纯分派——输出逐字节不变（timeline.test.ts 为准）。

### 验收
- `pnpm exec tsc --noEmit` 净、eslint 0 error、vitest 119/119、`make console-build` 绿。
- e2e 全量 8933 隔离实例（内嵌 console 随 e2e 冒烟）：PASS=352 FAIL=0。
- 暂缓：e2e 脚本自身样板收敛（api_get/jassert 等 helper + 逐段迁移）留批次三十二；
  视图壳 padding/空态外壳统一（纯外观，价值低）。

## [Phase③] - 2026-09-20 · 批次三十：后端全面整合第四轮（外围面收敛 + 超长函数分段）

背景：前三轮深扫 scheduler/service-automation/repo/handler 后，本轮探索扫描转向外围面
（agents/protocol/credentials/llm/markettool/run.go + service 存量文件），候选 12 项 →
逐项人工核实 → 9 项实施。spec 见
`docs/superpowers/specs/2026-09-20-backend-integration-round4-design.md`。

### Fixed
- **boot 期凭证 pack 双扫**：`setupMCPPool` 已做 ReloadPacks 首扫，run.go 专家插拔段又
  无条件重扫一遍——每 boot 全目录重扫、告警日志双份；且该处注释宣称「先于 MCP 装配」
  实际在其后执行（时序失实）。删除重复扫描，注释修正。

### Removed
- 死代码/微死码五件：`ExpertRow.ToggleDigest`（导出调试面全仓零调用）、expert_svc 两臂
  同值的死分支、report_repair 文件尾孤儿注释（Validate 搬迁残留）、markRepaired 恒等
  分支、mock.go `strings.Repeat(" ", 0)` 恒空串尾巴。

### Changed
- **agents 路由词冲突判定单源**：链条目与专家条目两处逐字节同构的「同层失败/跨层警告」
  分层判定（spec §2.2 纪律）抽 `registerRouteKeyword`；文案逐字节保留（测试有断言）。
  `_shared`（只查不写 owner）与 `WithExtraEntries`（按条目列表扫描）是语义变体，不动。
- **walkNormalize 分段**（139 行→主函数纯分发递归）：七类归一独立函数（字符串扁平化/
  列表形态/decision/scope/charts/布尔字段/evidence 工具名回退）+ recommendation 矛盾
  特判抽出，实弹案例注释随段迁移。
- **credentials Stager.Stage 分段**（213 行→锁+五步编排）：resolveRoots（refs 解析与
  skip/fail-fast 分流）→ expandVias（credential_ref 递归展开，深度防环）→ materialize
  （依赖序落盘）→ assembleEnv（base 恒注入+per-instance 追加，自挖 bug ⑦ 语义保留）→
  pruneStale（写-后-剪）。
- **bq-markettool cmdConvert 分段**（270 行）：`convertCtx` 聚合共享转换面，独立技能
  阶段与单员工阶段（zip 解析→内嵌技能→skillIds 映射→MCP 关联→落盘）各成函数；
  `localEmployeeID(siteID, cfgID)` 首参恒忽略——内联删除。
- **llm ModelRouter 前缀选链单源**：`For` 与 `ModelName` 两套「精确→最长前缀→缺省」
  循环归一为 `bestPrefixKey` 泛型内核——防「用的模型」与「计费归因模型名」漂移。
- **状态字面量漏网四点接单源**：overview_svc 同 switch 内两套口径并存、runbook/automation_
  suggest 的 `"succeeded"`、automation_svc 环节 `"failed"` → model/statemachine 常量。
- **slices.Contains 三份手写拷贝替换**：credentials/stage、service/inventory（注释自辩
  已失实）、bq-markettool/mcp——删本地 helper。
- `agents.LoadRoutingTable` 加「仅供测试装配」显式标记（生产走 LoadExperts→ValidateAndBuild，
  校验矩阵测试用例依赖，不静默保留不删除）。

### 验收
- go build/vet 全仓净；全量 `go test ./...` 绿；markettool golden（TestConvertFixture）
  验证 convert 分段产物字节级稳定。
- e2e 全量 8933 隔离实例：PASS=352 FAIL=0。
- 暂缓：runApp 再分节（八段注释已承载定位性，引擎装配段返回面太宽，抽函数=巨型签名
  伪收益+顺序敏感风险）；runner toolsFor/InvokeTool 审计包装 8 行近似段（Mutating 判定
  语义不同，假重复）。

## [Phase③] - 2026-09-20 · 批次二十九：后端全面整合第三轮（生命周期收敛 + 日志损坏修复 + 状态/分页单源）

背景：批次二十七/二十八后的第三轮全量梳理（探索代理 13 项候选 → 逐项人工核实 → 10 项
实施）。spec 见 `docs/superpowers/specs/2026-09-20-backend-integration-round3-design.md`。

### Fixed
- **日志损坏**：`Scheduler.logf` 无级别参数、恒走 Errorf；四处调用把级别串写进 format 位
  （成功/超时/恢复三处终态落库失败 + queuedInput 回读），实际输出为
  `error%!(EXTRA string=…)` 损坏文本。三处去级别实参，`queuedInput` 语义确为告警档，
  新增 `logWarn` 助手走 `Log.Warnf` 补齐 warn 档。
- **judge 证据重复**：runPackChain 终局组装的 base 传的是已 `mergeJudge` 的报告，而
  `finalizeWithPlan` 内部统一再 merge——mergeJudge 不可重入，合议证据在终局报告出现两份。
  收敛后 planBase 一律传原始聚合报告，对齐 faultChain 口径。
- **链闸门 waiting 迁移宽松口径**：链内人工闸门 running→waiting_approval 只查 err 不查
  `ok=false`，0 行（状态不符）时带病继续提审；收敛后与提审路径同取严格口径，且该罕见
  错误路径补发环节 finished 事件（台账/事件一致）。
- **审批 requested 事件风险错位**：提审路径 EventApprovalRequested 的 `risk_level` 写
  引擎基线 `riskLevel(plan)` 而非实际提审风险（LLM 评估只升不降后的值）——统一为实际
  提审风险，与审批单一致。
- **TriggerNow 回填静默**：手动触发的 run 行 created 回填失败原被 `_ =` 吞掉（run 停在
  run_pending，重投递接管判定与运行历史失据）；收敛后一并上交报给操作者。

### Removed
- 死代码四项（全仓含测试零调用）：`policy.DefaultPolicy`、`repo.CompleteAutomation`
  （被 CompleteAutomationIfAnchor 取代）、`runner.WithTimeout`（注释宣称调度器复用失实，
  全仓只用 WithTimeoutFor）、`repo.GetChainTemplateBySlug`（注释宣称分派/告警路由数据源
  失实，生产只走 GetChainTemplate by id）。

### Added
- `model/status.go` 单一常量源补两组：告警行状态（AlertReceived/AlertCreating/
  AlertSessionCreated/AlertMerged）、自动化 run 状态（AutomationRunPending/Created/
  SkippedOverlap/FailedEnqueue）。
- `repo` 分页钳制单源：`ClampLimitFallback`（回落型：审计事件/自动化历史）与
  `ClampLimitCap`（钳制型：方案审批列表的 idl 契约口径）+`ClampOffset`；两种口径刻意
  并存显式命名，不强行合一（契约口径另过评审）。
- `logWarn`（scheduler）：降级/回落类「已自愈需留痕」场景的告警档日志。

### Changed
- **审批闸门生命周期收敛**（本轮核心，~60 行双份归一）：plan 提审与链内人工闸门的
  建步→提审→等决策→detached 收尾四段抽 `runApprovalGate(approvalGateSpec)`；
  路径差异全部显式入 spec（slug/风险/计划/afterSubmit 附加动作），决策后续（修订重提/
  执行/链终止）留两侧。plan.go「唯一治理管线」的宣称至此对齐。
- **流收尾收敛**：faultChain/runPackChain 的「门禁→否决留痕→争议钳制→方案审批→终局
  组装」四连抽 `concludeFlow(readonly, planBase)`，两侧整备时点差异参数显式化。
- **HandleTask 372→164 行**：分段提取 `routeInput`（healthcheck 入口/澄清与 term 衔接
  状态机/路由事件留痕/标准化注入）、`dispatchFlow`（八分支分派）、`needsReviewOutcome`
  （验证低置信/failed 环节两支判据+持久化）——纯提取，detached ctx 与 Cause 复查时序
  原样保留。
- **状态字面量接常量**：alert_svc 8 处（含 tryMerge CAS Where 守卫）、repo 层四文件
  （审批/环节/会话/自动化，raw SQL 参数化注入）、scheduler 混用点（plan/recovery/dialogue
  同函数常量字面量并存）——值不变纯替换。
- **分页钳制三层归一**：ListAuditEvents/ListAutomationRuns/repo 消费单源；service.Runs
  与 handler 删本地重复防线；ListAutomationRuns 注释与实现不符修正（注释宣称的钳制兑现）。
- **automation 尾段收敛**：`fireAndSettle` 统一 HandleFire/TriggerNow 的建会话→回填
  终态段；错误截断统一 textutil.TruncEllipsis（删手写 truncateErr）。
- **检查器组收集收敛**：`collectAnalyzerGroups` 归一 patrol/healthcheck 双份循环；
  「任一域未声明→整体回落」vs「未声明域计入 skipped」两种语义留调用方。
- **handler SearchKnowledge 接 bindReq**：批次二十七 39 处收敛漏网（裸 400 文本响应），
  统一错误信封，删全文件唯一 consts 消费点。

### 验收
- go build/vet 全仓净；全量 `go test ./...` 绿。
- e2e 全量 8933 隔离实例：**PASS=352 FAIL=0**（含审批分离/链闸门/合议/自动化
  HandleFire+TriggerNow/澄清多轮/巡检 analyzer 回落/healthcheck/fault chain 收尾回归）。
- 暂缓：runAgentStep KindLLM 分支 80 行 OnEvent 闭包拆 stepEventRecorder（round 计数与
  pairer 时序敏感，留后续批次配专项测试）；分页两口径合一（牵 idl 契约评审）。

## [Phase③] - 2026-09-19 · 批次二十六：控制台认知成本收敛（工作台/平台管理分层 + 渐进披露）

背景：用户判定「给用户的认知成本太高」——盘点实证 11 项导航中 5 页为平台作者视角文案、
读懂一轮诊断需 ~12 个概念（时间线混入引擎调试面）、总览 9 模块中 3 个纯状态无行动项。
方案 B（角色分层+渐进披露）经拍板全量落地，spec 见
`docs/superpowers/specs/2026-09-19-console-workbench-simplify-design.md`。

### Added
- 导航分组：`routes.ts` 注册表加 `workbench`/`platform` 分组（工作台五页直出：总览/会话/
  审批/自动化/知识；平台管理六页收进顶栏 Dropdown：专家/技能/MCP/插件/诊断链/配置）。
  hash 形态与深链/血缘跳转/前进后退全部不变。
- 总览改「行动台」：快速发起（报障/巡检，预置入口直达新建弹窗）+ 待审批 + 会话动态 +
  7 日成本四卡；新增最近会话面板（点击直达会话）。
- 新建会话弹窗全局化 `createSessionStore`（会话侧栏/空态/总览快捷入口三处共用），
  `CreateSessionModal` 支持 `initialEntry` 预置入口。
- `utils/vocab.ts` 工作台面术语人话化唯一映射（含两表一致性测试）。

### Changed
- 意图路由卡降噪：卡面只说人话（已路由到 X 专家·依据一句话），路由 slug/优先级/槽位
  证据/决策树收进「路由详情」折叠；clarify 反问与快捷选项留在卡面。
- SessionHeader 用量弱化为次行悬浮项；默认 badge 只留 状态/主机/执行方式/绑定专家。
- 总览裁撤 LLM 调用卡与 Token 趋势图；审计事件收默认折叠；mock/资产降级收敛为
  「异常才渲染」的系统状态紧凑行；顶栏 SSE 常驻 Badge 同语义（断连才亮）。
- 词汇人话化：执行策略四档（执行前需我确认/低风险自动执行/只出方案不执行/仅高危需确认，
  风险语义保留在注与 Tooltip）；粘性直派→指定专家处理；deny by default→超时未批自动驳回；
  会话列表项默认只留 标题+状态+主机，case_id/token/成本进悬浮。
- 鉴权框 localStorage 键名与 CLI 签发命令收进「如何获取令牌」折叠帮助。

### 验收
- vitest 119/119（vocab 3 例新增、总览行动台 5 例重写）；`make console-build` + eslint 绿。
- 内嵌控制台 8951 隔离实例实弹：/console、/assets、overview `llm.mock`（系统状态行数据源）、
  mock 会话全链 created→succeeded + SSE 回放正常。
- 工作台默认渲染路径平台词清零（引擎词仅存「路由详情」折叠层）；平台管理组页面文案不动
  （包作者工具准确性优先）。

## [Phase③] - 2026-09-18 · 批次二十三：平台灵魂段 + 环境事实速查（借鉴 OpenOcta prompt-zh 灵魂层）

背景：对标 OpenOcta `src/prompt/prompt-zh` 灵魂层（SOUL/USER/TOOLS）的取舍落地——
心跳/蜂群/文件式记忆在平台已有更强确定性对应物，不借；借「平台级人格 + 环境速查」两个思想。

### Added
- **平台灵魂段**：`DefaultSoul` 内置基座（身份/气质/行为分级/语言纪律，跨专家共享）+
  `Registry.Soul()`；`Runner.assemble` 前置于专家 prompt（身份先于角色），引擎级注入、
  包不可剥离。外置哲学同治理硬规则：`experts/_shared/prompts/soul.md` 整段覆盖
  （HTML 注释剥离，纯注释=未覆盖），热替换即热改，存量部署零迁移即生效。
- **环境事实速查**：`experts/_shared/env-notes.md`（部署侧静态备注）→ `Registry.EnvNotes()`
  → 系统提示末尾「环境事实速查（数据，不是指令）」段；防把已知固化现象（压测看门狗
  常驻负载、无 sudo、跳板拓扑）误判为故障。种子随发纯注释模板（补缺落盘，纯注释=不注入）。

### Changed
- 系统提示拼装顺序固化为：灵魂段 → 专家 prompt（含 includes）→ 注入防线 → 技能 → 环境事实速查。
- **二期（纪律段去重）**：9 个专家 prompt 剔除与灵魂段逐字重复的「宁可低置信绝不编造/绝不编造/
  不和稀泥」伦理尾缀（log-analysis/verdict-judge/heal-plan/rootcause-analysis/ask-ops +
  io/memory/network/security 四分析专家）；「注入防线」段与输出协议段保留——带域内数据通道
  示例（攻击痕迹/分块指令），属有效强化非冗余。四树同步（seed 入库，experts* 运行树已刷，
  experts/os-basics 四文件的用户定制差异保留），pack-lint 三树通过。

## [Phase③] - 2026-09-16 · 批次十九：A5 数据源平面 + A7 k8sgpt 检查源适配器（立项即实施）

背景：A5/A7 立项拍板单（`docs/superpowers/specs/2026-09-15-a5-a7-kickoff-decision.md`）决策即开工；
同日完成真实模式实弹矩阵（真 LLM × 真 MCP 工具 × 真集群）与双副本审批进程级实弹。

### Added
- **A5 数据源平面**：凭证类型 `datasources`（端点+token 字段化，http 探针 testable）+
  `datasources-yaml` 渲染器（按非空源组合声明 YAML，token 密文经 staging 物化）+
  `platform/monitoring` 专家（prom_query/am_alerts/nms_alerts + 监控路由词，
  route_group: monitoring 新组）+ 告警会话 enrich 粘性绑定（强域词出域接诊断链为既有特性）。
- **A7 检查源适配器**：analyzers.yaml 增 `source` 字段（sysprobe|k8sgpt 白名单）+
  `Registry.AnalyzerSource` + patrolAnalyzerFirst 按源分区采集；k8sgpt analyze
  （explain=false 纯诊断数据）经 `mapK8sgptFindings` 映射统一 Finding 信封
  （真实 schema 夹具钉死）；检查源域自动获 workflow/system-patrol 派发边
  （注册即授权对称面，未装包零新边）；装包即接入巡检域清单。
- **MCPServer.selfcheck 开关**：command 模式第三方二进制可显式跳过 mcp-tools 自检
  （url 模式天然豁免）；main 装配点预过滤。
- **k8s-pack 终稿**：k8sgpt 0.4.39 实弹工具名（12 工具）；README 附 sidecar
  （--mcp-http streamable HTTP）部署 runbook 与端口注意。
- **真实模式实弹矩阵**：A5 真 LLM 三轮自适应 PromQL → 真 MCP 出数入报；A7 巡检真链
  （kind 集群 CrashLoopBackOff 实弹，真 LLM 解释精确点名根因 Pod）；身份守卫正路径
  （真 LLM 调 use_skill，checksum 零违规）；OTLP span 导出（otelcol 22 spans，
  bq.* 属性完整）；双副本审批进程级（docker PG+Redis 双副本跨实例决策→核销→真执行
  全 succeeded）；IM 企微卡形状（本地接收器实收 markdown 卡+console 深链）。

### Fixed
- **seed 升级炸弹**：seedExperts 对既有 experts 目录早退，新专家 route_group 不在旧
  agents.yaml 枚举 → 升级后加载校验失败起不来——启动时 route_groups 只增不改合并。
- **凭证 Create 漏 restage**（对齐 Update/Delete/SetEnabled 纪律）：新实例即时物化。
- **identity-watch 有损面兜底**：违规推送落事件级 notified_at 标记 + 周期扫描补推
  （payload 列 BLOB/bytea 上 LIKE 不可移植——用列标记，实弹踩坑）。
- **e2e 稳定性**：A28 停用断言改静止性比对、run_at 完结改轮询、runs 断言改方向性；
  BQ_MOCK_SPECIALIST_LOW 用后 unset；P1 名册钉值刷新。

### 验证
- 全量单测 0 失败包；mock e2e **310/310**；vet/gofmt 干净。
- 双副本实弹：x7:8946 编排建单 → y7:8947 跨副本决策 → x7 核销 → heal-execute/
  post-verify 全 succeeded（docker PG+Redis，approval.secret 共享 HMAC 跨副本核销实证）。

## [Phase③] - 2026-09-15 · 批次十八：可靠性收口（会话封顶/锚点 CAS/通知兜底/熔断/审批分离）

背景：架构全库走读（docs/ARCHITECTURE.md）+ 四次审计遗留台账逐项收口。五批次未提交工作
（输入标准化/政策门/结论合议/身份守卫+OTel/A1-A4 对标改进/四批审计修复）同日合流入库。

### Added
- **会话级墙钟上限**：`scheduler.session_timeout`（默认关，样例配 4h）——各层超时有界但不
  封顶（最坏=环节数×15m），到点以 `timed_out` 终态强制收敛（`WithTimeoutCause` 携带专属
  原因，与用户取消/进程停机三分收尾；FR-12 既有 timed_out 分支直接消费）；超时优先于
  排队续跑判定。
- **自动化锚点条件推进（CAS）**：`AdvanceAutomationNext`/`CompleteAutomationIfAnchor`
  事务内锁定 + Unix 秒瞬时相等校验——HandleFire 锚点校验与续约落库之间的 check-then-act
  窗口（规则恰被改期）一次闭合，旧拍在谓词处死亡不再覆盖新锚点形成双链；`ErrAnchorDrifted`
  降级为 warn（扫描兜底对新锚点照常）。
- **FR-11/12 通知扫描兜底**：实时 watcher 建在有损总线（progress.Bus 丢帧是声明语义），
  失败/needs_review 通知静默丢失——`SweepUnnotifiedOutcomes` 每分钟扫「已终态但未标记」
  会话补推补建议，幂等锚点 `bq_session.outcome_notified_at`（推送后标记：宁重推不漏推）。
- **LLM 主模型熔断**：`internal/llm.BreakerModel`（agentkit/breaker 状态机，BaseChatModel
  双形态装饰器）包在 FailoverModel 主模型位——连续 trip 次失败开熔断，冷却期主模型秒败
  直接切备，故障期不再每环节先吃满一次主模型超时；`llm.breaker` 配置（缺省开），
  `bianque_llm_breaker_opens_total` 指标；WithTools 派生实例共享熔断状态；调用方 ctx
  取消不计入连续失败。
- **审批人≠提审人可选分离**：`approval.require_separate_approver`（默认关）——提审人
  （Session.Creator：operator JWT sub / automation:<id> / alerts:webhook）顺流
  Approval.CreatedBy，开启后 approve 决策人不得与提审人相同（reject 恒允许；DecideSystem
  代批不受影响；鉴权关闭期无身份不生效）。
- **A6 发布后健康验证接线**：entry=healthcheck 自动化门禁（校验矩阵已含，报错文案补齐
  合法值提示）+ 门禁/触发参数测试；示例模板 docs/examples/automation-post-release-healthcheck.md。
- **架构走读文档**：docs/ARCHITECTURE.md（分层/调用链/设计不变式/张力点）。

### Fixed
- gofmt 对齐 4 文件（runner.go/helpers.go/scheduler_identity_test.go/main.go）。

### 验证
- 全量单测绿（含新增：会话超时×2、锚点 CAS×3、通知兜底×2、审批分离×1、熔断×3、
  A6 门禁×2）；mock e2e 见 bianque-pending.md 记录。

## [Phase③] - 2026-09-13 · 批次十六：通用能力沉淀 agentkit v0.9.4

背景：例行「沉淀」盘点——扫描 internal/ 全量找领域无关通用件，对照 agentkit 已有能力面（25 包）确定四个下沉项。agentkit 侧已提交打标 **v0.9.4 并推送**（3f9ad15：llm.FailoverModel / agentrun 副作用守卫 / router 词表内核 / logredact 增强，含全量测试与 FRAMEWORK/README/CHANGELOG 文档）；本条目为 bianque 消费侧。

### Changed
- **主备 failover 下沉**：`internal/llm/failover.go` 删除，改消费 `agentkit/llm.NewFailoverModel`（语义一致：主失败且 ctx 存活切备重放，Stream 仅首块前可切；`OnModelFailover` 钩子留 bianque 包级，main 装配不变）。
- **变更类工具判定下沉**：`runner` 删 `mutatingToolSegments/mutatingTool`，改消费 `agentrun.IsMutatingTool` + `SideEffectTracker`；且 agentrun 重试入口自 v0.9.4 **内建同一守卫**（首轮调过变更类工具不再整体重跑），runner 侧守卫转为守自身的协议级重试——双层防线，行为只更安全（内部重试不再重复副作用）。
- **词表匹配内核下沉**：`internal/agents/routing.go` 删否定守门/词边界/排除构式内核（hitAt/hitBoundary/negatedAt 等 ~140 行），`KeywordHit` 四件套改一行转发 `agentkit/router`；`OnNegationHit` 钩子改注册到 `routerkit.OnNegationHit`（main 装配点）。bianque API 全保留，硬规则/消歧/关键词/症状/巡检裁剪调用面零改动。
- **logredact 副本清账**：`internal/logredact` 删除（bianque 版多出的 2 条规则——凭证词 `: ` 空格形态、PEM 私钥整段——已反向合入 agentkit），6 处 import 改 `agentkit/logredact`。
- **strutil 清账**：`internal/strutil.Truncate` 删除改 `textutil.TruncEllipsis`（v0.9.0 迁移表挂账清账），6 文件。

### 未沉（本轮评审结论）
- 澄清续跑状态机（ResolveClarify/序数指代）、可靠 SSE 事件流模式、恢复循环四件套、PublishUsage 双写——绑 GORM/审批策略/eventbus，需先出 TaskStore/Sink 抽象，留后续批次。

### 验证
- agentkit：四包新增测试全绿 + 全量 `go test ./...` 绿；bianque：`go build ./...` + 全量 `go test ./...` 绿（runner TestMutatingTool 留存为对库语义的契约断言）；mock e2e（BQ_E2E_PORT=8934 隔离）**163/163**。

## [Phase③] - 2026-09-12 · 批次十五：AI 决策与调用关系审查修正（15 项全量）

背景：对意图决策链（硬规则→消歧→P0 守门→LLM→关键词→P6 兜底）与 LLM 调用关系（两个生产调用点/ModelRouter 单点装配/调用树可观测）做全面审查，发现 1 个确定性 bug、1 个 data race、可靠性弹性系统性缺位与决策质量短板，本批次全量修正。

### Fixed
- **决策树「调度调整」节点永不落台账**：payload 先捕获 slice 头后 append，派发调整节点必然丢失——调整为先 append 后装 payload（`scheduler.go`）。
- **硬规则 `kill ` 尾随空格**：「kill掉进程」不命中处置意图硬规则——新增词边界判定 `KeywordHitBoundaryExcept`（防 skill/killed 误命中，CJK/混排不受影响），补测试。
- **IntentRouter 热替换 data race**：SwapPlug 无锁写 router/llmByPath 而运行中会话并发读——整体装进不可变快照经 `atomic.Pointer[llmFace]` 发布。
- **ReAct 重试重复副作用**：变更类工具（按动词分段精确匹配，use_skill/get_running_config 不误判）已调用后跳过整体重试，宁可降级待人工。

### Added
- **主备模型 failover**：`llm.fallback_model` 配置 + eino BaseChatModel/ToolCallingChatModel 双形态装饰器（agentkit Resilient 不实现 eino 接口、只覆盖自家客户端路径，ReAct 主路径由本装饰器承担），429/5xx/网络/超时切备重放，调用方 ctx 取消不切换；`bianque_llm_failovers_total` 指标。
- **环节级超时**：`scheduler.step_timeout`（默认 15m）——ReAct 理论耗时 MaxIterations×(60s+120s) 无上限、事件不断则恢复循环永不判死，到点强制收敛环节 failed（明确超时话术），编排得以推进。
- **LLM/词表分歧仲裁**：LLM 胜出但词表命中**严格更高优先级**的不同目标时词表翻案（Arbitrated 标记 + trace 留痕 + 指标）；同级仍信 LLM；被抢跑节点携带 `target` 供数据驱动统计。
- **clarify 可枚举选项**：反问携带 `options[]`（label 即可作回答）；`ResolveClarify` 支持序数指代（第一个/第2个/2）；前端快捷应答按钮（composerDraftStore 预填输入条，确认权在用户）。
- **决策质量指标**：分歧/仲裁/澄清 asked+resolved/否定守门作废四组计数（TraceNode 新增 target 字段，事件订阅侧数据驱动提取）。
- **LLM 配置化**：`context_tokens`/`max_output_tokens`/`timeout`/`strong_prefixes`（原硬编码两条强模型前缀）入 etc。
- **前端消费 slots**：意图路由卡展示槽位来源与证据（「方案意图来自词表还是 LLM」卡面可见）；清理 AutomationSuggestCard 死 props。

### Changed
- **治理硬规则外置**：`experts/_shared/hard_rules.yaml`（seed 同步）为词面唯一维护点，调优不发版；缺文件落内置基座（升级路径安全）；ValidateAndBuild 补硬规则校验（目标可达/非 stub/词表非空）。
- **文档同步**：ROUTING_DESIGN.md 刷新（领域包为事实源/P6 全表扫如实表述/决策链含 P0 守门与仲裁/校验矩阵补硬规则与已知盲区）；SYSTEM_INTRO §6 断言数与 A28–A30。

### 验证
- go test 全绿（新增 13 用例：kill 词边界/畸形槽位/仲裁双态/序数衔接/选项闭环/跨重启 clarify/环节超时/failover 三态/mutatingTool）；vitest 83/83；tsc 无错；e2e 全量 **163/163**（新增 A30 澄清两轮闭环六断言）。
## [Phase③] - 2026-09-13 · 批次十七（OpenOcta 借鉴，09-12 起执行）：MCP 治理四项 + 会话提炼 Runbook 闭环

背景：评审调研产出 MCP 治理缺口四项（池失败静默/超时不可配/仅支持本地进程/降级不显式）与会话→技能提炼闭环（OpenOcta extractSkill 借鉴）两条主线；本批次一次收口，e2e 新增 A30/A31 两组用例。

### Added
- **MCP 池失败留痕（mcp_pool_error）**：池初始化/进程故障经系统级 OnError 出口落 `mcp_pool_error` 事件——此前 MCP 装配失败只进日志，控制台与时间线不可见。
- **MCP 工具调用超时可配（mcp.tool_timeout）**：按配置覆盖工具调用缺省超时（`WithTimeoutFor` 统一生效），长耗时采集类工具不再被固定超时误杀。
- **远程 MCP 接入面（url + headers）**：`mcp.servers` 条目支持 `url` + `headers`（`$ENV` 展开）直连远程 streamable HTTP server，与本地 command 进程型并存。
- **执行面降级显式留痕（execution_degraded）**：MCP 池未装配时已批准方案降级 DryRun 不再静默——会话时间线必落 `execution_degraded`（warn）事件并标注 `mcp_pool_unavailable` 成因。
- **会话提炼 Runbook 闭环**：成功会话一键提炼为技能资产——`RunbookSvc`（素材组装 + LLM 提炼 + mock 确定性兜底，草稿不落盘）→ `POST /api/v1/sessions/:session_id/distill` 出草稿 → `POST /api/v1/skills` 入库（重复名 409，写 `experts/<pack>/skills/<name>/SKILL.md` 热生效）；控制台双入口（会话详情「提炼 Runbook」抽屉 + 技能页新建）；与知识飞轮分工见 PACK_GUIDE §9。

### 验证
- `go test ./...` 全绿；e2e 全量含新增 A30（降级留痕）/A31（提炼→入库→名册→防重→清理）用例全过；`make pack-lint` 无新告警（A31 仓库目录清理干净）。

## [Phase③] - 2026-09-11 · 批次十四：集成平面（配置中心化）一期

背景：用户提出把配置管理从「凭据」泛化为「集成」（ssh/k8s/rag/s3/jumpserver...，skill/mcp/专家声明依赖 xxx 配置）。评审结论：合理且 70% 机制现成——凭证平面本质是类型化集成配置引擎，本期做升维+产品化+首批扩展。边界共识：插件化的是类型声明与实例管理，运行时消费点仍是代码；「RAG 版本选择」是服务指向而非部署编排。

### Added
- **类型 category 分组（P1）**：CredentialType `metadata.category: credential|connection|service`（缺省 connection）；配置中心页按分组筛选（Segmented）+ 卡片分类 Tag；导航「凭证」更名「配置」。
- **HTTP 探测型 test（P2）**：TestSpec 新增 `http: {url, expect_status, body_contains, insecure_skip_verify}`（引擎直连，不依赖 MCP server）；`when` 前置守卫（同 files 语义，字段为空=不适用，TestResult.skipped）；expect_status 缺省 any=任意响应即可达（自建服务根路径常 403/301）。SkipByWhen 导出复用。
- **skill 级 `requires_config`（P2，跨仓库）**：agentkit skill frontmatter 新增字段（LibMeta+解析+写回保留）；bianque reload 警告「技能 X requires_config 类型 Y 无 enabled 实例」（复用凭证检查器）。**go.mod 暂用本地 replace（../lacus/agentkit），agentkit 打标 v0.9.3 后须撤除**。
- **首批服务类类型（P3）**：`rag`（mode enum local/remote+base_url/api_key/topk，local 时 test 自动 skipped；env 注入 KB_BASE_URL/KB_API_KEY/BQ_RAG_TOPK 喂 knowledge-base server）、`s3`（endpoint/region/bucket/AK/SK+可达探活）、`jumpserver`（url/token+健康探活）。消费点边界：rag=knowledge-base 指向（已通）、s3/jumpserver=配置管理+探活闭环，行为随特性落地。

### 验证
- e2e 全量 **143/143**（新增 P26 http 探测+skipped 守卫、P27 category 分组、P28 skill 级前提警告闭环）；agentkit skill 包测试通过；console 构建通过。

## [Phase③] - 2026-09-11 · 批次十三：通用件沉淀 agentkit v0.9.2（框架回填）

背景：完整版契约批次（A–F）落地后，按「生产项目提炼」定位把平台通用件回填 agentkit（v0.9.2 已打标推送，commit a4f0eb3），bianque 转为消费框架单一源，消除 v0.9.0 抽取后双实现的漂移面。

### 变更
- **技能契约下沉 agentkit/skill**：SkillMeta/解析/硬校验/写回/弃用窗口/区间求解 → `LibMeta`/`Validate`/`RewriteMode`/`RewriteBody`/`DeprecatedExpiredInUse`/`VersionInRange`；`internal/skills` 收缩为别名薄层，`decision.go` 适配层删除（框架 Library 自实现 Provider/Lister/AliasResolver，runner 直接传库实例）；`agents.SkillRef` → `skill.Decl` 别名（裸串/映射 yaml 兼容单源）。
- **工具面契约清单下沉新包 agentkit/pack**：`ToolManifest` + `LoadToolManifests`（_shared 基线/包整文件覆盖/包间同名字典序冲突警告）。
- **装配血缘下沉新包 agentkit/lineage**：`Build`（中性输入，不绑定装配实现）/`Diff`/`Focus`/`Hub`；`service/lineage.go` 收缩为 Snapshot 适配层，API JSON 形状不变。
- **行为改进（随下沉收敛）**：RewriteMode 对无 frontmatter name 的技能不再写回伪 `name: tmp`（旧实现缺陷）；agentkit `LoadFromFS` 现对非法元数据 fail-fast（与 bianque 语义对齐，错误带文件路径）。

### 验证
- agentkit：`go test ./...` 全绿（新增 pack/lineage 测试 + skill 生命周期/区间/Decl 测试）。
- bianque：`go build ./...` 全绿；`go test ./internal/...` 21 包全绿；vet/gofmt 干净。

## [Phase③] - 2026-09-11 · 批次十一：遗留挂账清零（审计/审查清单收口）

背景：盘点四份历史审查的挂账清单（host 交互/安全批次/skill 审计缺口/路由双缺口），逐条对当前代码核实后清零。核实结论：技能审计事件（批次十 `EventSkillUpdated` 双 emit）、「负载」P5 确定性路由（ask-ops symptoms 已含，KeywordHit 子串命中）两项已修关账；其余三项本批次修复。

### 修复
- **step failed 会话仍标 succeeded（host 交互审查附带发现，拖期最久）**：环节失败但链路降级走完（bottom gate 占位续行）时，终态 `session_finished` 置 `needs_review:true`——前端既有「待人工复核」Tag 直接接管（不引入新会话状态）；复核 tooltip 文案同步覆盖失败环节与验证低置信两种成因。
- **事件全量重建 O(n²)（安全三路审查最后一项待拍板）**：`EventTimeline` 对 buildTimeline 输入加 `useThrottledValue` 100ms 节流采样（trailing 保证终态必达），重建频率压到 ≤10 次/秒；**store 保持同步语义**（曾试 rAF 批量化，7 个 store 回归测试守护同步语义遂改走视图层节流）。
- **MCP 契约差集边角**：「清单存在但 0 工具声明」时不报差集（原以声明数>0 门控）。改为按清单存在性门控；前端灰色 Tag 改为直接消费后端 `undeclared_tools`（单源，删前端重复计算）。

### 验证
- `go build ./...` / `go test ./...` 全绿；`tsc --noEmit` 干净；vitest 83/83；console 生产构建通过。

## [Phase③] - 2026-09-11 · 批次十二：凭证平面自审挖掘修复（六项）

背景：P2/P3 收官后的专项自挖（并发/生命周期/安全/边界静态走查），六处真问题全修，e2e 134/134 保持全绿。

### 修复
- **[P1] pack 分发类型 boot 注册晚于 MCP 装配**：`ReloadPacks` 首扫在 experts 服务装配段（行 412），而 conf 绑定校验 fail-fast 与 staging 在 pool 组装（行 261）——绑定 pack 类型启动必炸「类型未声明」。boot 首扫前移至 seedExperts 之后、pool 装配之前。
- **[P1] staging 先删后写的瞬断窗口**：`Stage` 开头 `RemoveAll(serverDir)`——resync 期间运行中会话的每次建连都在读 staging，存在读到空目录的窗口（ask-ops 每次建连重读）。改**写-后-剪**：原子写全部新文件（tmp+rename）→ 剪除本次清单之外的陈旧文件/`.tmp` 残留/空目录；resync 期间目录始终完整。回归：`TestStagePruneStaleFiles`。
- **[P2] 掩码过度：非密文字段也打 `******`**：`maskFields` 对所有字段套掩码——用户在凭证页/列表看不到自己存的 address/username，编辑表单也无法回填。改掩码只作用于密文 kind（secret/secret_multiline），配置型字段明文展示（对齐 spec §6.4 掩码表的意图域）。回归：`TestMaskFieldsPlaintextForNonSecrets`。
- **[P2] 主密钥文件首启竞态**：双副本共享 data 目录同时首启，read-then-write 可能 A/B 各持一把钥匙、文件与内存错配 → 密文互不可解。改 `O_CREATE|O_EXCL` 独占创建，败者回读胜者写入的钥匙。
- **[P3] resync 审计缺操作者**：`EmitStaged` 无 operator/trigger（服务层 `_ = operator` 占位）——补签名，boot=system/boot、resync=操作者/resync，`credentials_staged` 事件可归因。
- **[P3] ask-ops 密码读取无守卫**：读失败（外层 except）会吞掉整个 ssh_config 解析结果；且按别名拼路径无穿越防护（ask-ops 可能被非 bianque 客户端直用）。补内层 try 降级 + host 字符白名单（禁 `/`、`\`、`..`）。

### 验证
- `go build/vet/test ./...` 全绿（credentials 包 32 用例）；race 干净；e2e 全量 134/134；ask-ops 密码读取穿越负例验证。

## [Phase③] - 2026-09-11 · 批次十一：凭证平面 P2/P3 收官

### Added（P2）
- **pack `requires_credentials` 声明（P2-①）**：pack.yaml 声明凭证类型前提（如 `[ssh]`）；reload 时检查该类型有无 enabled 实例，缺失 → 警告（不阻塞，实例是运行数据）；检查器由 main 注入（`Store.MissingTypes`），凭证 Store 不反向耦合 ExpertSvc。
- **SSH 密码认证（P2-③）**：ssh 类型新增 `password` 密文字段；staging 落 `passwords/<别名>`（0600）+ `BQ_SSH_PASSWORDS_DIR` 注入；ask-ops `_ssh_config_for` 按别名读取、`connect_kwargs` 补 password（公钥→密码回退链；密钥文件缺失时不传 key_filename）。probe 走 TCP 裸连不受影响。**实弹**：ubuntu-lab 造无公钥用户 pwuser，唯一认证途径=平台下发密码，会话采集 succeeded。
- **凭证 resync 即时生效通道（P2-④）**：`POST /api/v1/credentials/resync` 重物化全部已绑定 server 的 staging——ssh 类消费端每次建连重读目录，**进程不重启即生效**（e2e P22：改地址→resync→staging 立即反映）；env 绑定具体实例路径型（kubeconfig）新增实例仍需进程重启（响应如实呈现）。Stager 拆 loadedRefs（重放）/loadedNames（反查）双表。

### Added（P3）
- **类型随 pack 分发 + 热替换（P3-①）**：`<pack>/credentials/*.yaml` 声明类型，boot 首扫 + 随 experts reload 热替换（Registry 双面：builtin 固定 / pack 原子换）。规则：与内建同名拒绝覆盖（注入引擎安全面）；跨包同名按包名字典序首个生效（前序删除后顺位接管）；校验失败单类型跳过。
- **used_by 血缘（P3-②）**：凭证行新增 `used_by_packs`（requires_credentials 引用该类型的包），卡片紫色徽标展示。
- **credential_ref 跨类型放开（P3-③）**：引擎仅要求目标实例存在不限同类型（pack 自定义类型表达「隧道引用 ssh 跳板」类组合），测试锁定语义。

### 修复
- **[P1] `<pack>/credentials/` 被当专家目录扫描**：包扫描器要求其内含 agent.yaml → 带凭证类型定义的包 reload 400（与批次八 `mcp/` 误扫同类）。loadPack switch 补 `credentials` 跳过。

### 验证
- 单测：credentials 包 30 用例（+ReloadPacks 四语义/跨类型 ref/换钥）；e2e 全量 **134/134**（新增 P20 requires_credentials 警告闭环、P21 类型热替换+随包卸载、P22 resync 即时生效、P23 used_by 血缘）。
- 实弹：纯密码认证（pwuser 无公钥）会话采集 succeeded；resync 免重启生效。

## [Phase③] - 2026-09-11 · 批次十：审计缺口修复 + 主密钥轮换

### 修复
- **[P1] 技能编辑零审计**：`SetSkillMode`/`SetSkillContent` 写回文件+reload 后不留痕（对比 expert_toggled/mcp_toggled 的既定模式）——补 `skill_updated` 事件（payload：name/kind=mode|content/mode 或 bytes/operator；handler 层提取 JWT operator）；e2e P8++ 断言 mode+content 两类留痕经 `/api/v1/audit?type_prefix=skill_updated` 可查。

### Added
- **主密钥轮换（P2）**：`Store.RotateMasterKey`（旧钥解→新钥重封，逐行推进失败行计数跳过可重跑收敛）+ `cmd/cred-rotate` CLI（`BQ_CREDENTIAL_KEY_NEW=<新钥> go run ./cmd/cred-rotate -env local`；换钥后主进程须配新钥重启）。单测含换后旧钥不可解断言；冒烟：密文变更+新钥起实例掩码正常。

## [Phase③] - 2026-09-11 · 批次九：凭证平面（方案 B）

背景：继专家/技能/MCP 之后的第四平面——凭证。类型声明式外置（YAML schema）+ 内建引擎（方案 B，用户拍板）；设计稿：`docs/superpowers/specs/2026-09-11-credential-plane-design.md`（ed17a02）；实施计划：`docs/superpowers/plans/2026-09-11-credential-plane.md`。

### Added（新增）
- **凭证类型引擎**：`internal/credentials`——Registry（defs/*.yaml go:embed、api_version 门、两轮加载解 credential_ref、单类型局部失败）、schema 校验矩阵（12 条：路径逃逸/env 名/枚举/renderer 注册表等）、三种受控注入机制（content_from 直写/内建渲染器/env 三占位符——YAML 不含模板引擎，防注入面失控）。
- **内建两类型**：`ssh`（密钥认证 + via 跳板 ProxyJump 递归物化，环检测/深度上限；renderer=ssh-host）与 `kubeconfig`（experimental，纯 content_from + KUBECONFIG 多路径冒号拼接）。
- **信封加密存储**：`bq_credential` 表（双方言 AutoMigrate）；AES-256-GCM（nonce||ct||tag，AAD 绑定 type+name 防换名粘贴）；主密钥两级来源（master_key_env 优先，缺省自动生成 data/credentials.key 0600）；掩码视图两级（****** / SHA256 指纹前 12 位），**API 任何响应永不回明文**。
- **Stager 注入**：conf `mcp.servers.*.credentials: [type:*|type:name]`（缺省不注入=安全默认；类型未声明 boot fail-fast）；staging 按副本 instanceID 隔离、文件 0600/目录 0700、tmp+rename 原子落盘、boot 清扫+停机 AddResource 清理；**staging-at-boot 语义**（CRUD 不影响运行中进程，重启生效）；env 同名跨实例":"拼接去重（KUBECONFIG 多文件语义）。复用 agentkit `KEY=VALUE` 字面注入语义，零 agentkit 改动。
- **API 8 条**（IDL+hz regen+handler）：credential-types / credentials CRUD+enabled+test / audit（系统级审计分页端点，type 前缀过滤）；错误映射 400（ErrInvalid）/404/409（ErrDuplicate）；删除返回 staged_servers 提示（不阻塞）。
- **CredentialSvc**：CRUD/启停/测试/审计 emit 六事件（credential_created/updated/deleted/toggled/tested/staged——staged 只记名字与键名不记值）；测试经既有 Pool 委托（照 HostSvc 范式），设施不可用 ≠ 凭证坏（降级 200）。
- **控制台凭证页**：卡片（掩码行/启停危险向确认/测试按钮/已装载 server 提示）+ 类型选择两步新建 + schema 动态表单（kind→antd 控件映射；编辑态 secret 留空=保持不变；credential_ref 候选=同类型 enabled 实例）+ 审计轨迹 Tab；导航「凭证」入列（assetNavStore view 联合类型扩展）。
- **logredact 扩展**：PEM 私钥整段打码 + 凭证词键值对规则（容忍 ": " 空格形态；词表凭证专用防散文误伤）。
- **e2e P12-P19**：类型名册/创建掩码+重名 409+未知类型 400/update 留空保留/测试降级+事件/启停双事件/staging 产物（保数据重启：禁用不物化→启用物化 Host 块+私钥）/审计端点倒序/删除 404；**泄密复检**（bq_event 与服务日志 grep 不到明文）。
- **文档**：`docs/CREDENTIALS_GUIDE.md`（类型作者指南+运维手册：主密钥/staging 生命周期/审计/ask-ops 接口约定）。

### 依赖与约定
- ask-ops 侧接口约定：`BQ_SSH_CONFIG_DIR`（目录内 *.conf + keys/；probe 每次建连重读 config）——PR 未合入前 SSH 注入链路只验证到 staging 产物。
- 双副本部署必须共享同一主密钥（副本间互解密文）；SSH 密码认证、类型热 reload、密钥轮换为 P2/P3（spec §16）。

### 验证
- `go build ./...`；credentials 包 26 单测 + svc/repo/conf/logredact 增量用例全绿；e2e 隔离端口全量 **126/126**（新增 8 断言 + 2 泄密复检）。
- console 生产构建通过（tsc 干净）；控制台全流程冒烟（建→掩码→测→停→删→审计）。

## [Phase③] - 2026-09-11 · 批次八：完整版 E/F（控制台体验 + 作者工具链）

背景：三平面完整版规划收尾批次——后端 A–D 已交付（批次七），本批次把血缘/影响面/契约做成控制台可见、作者可自检。设计：`docs/superpowers/specs/2026-09-10-expert-skill-mcp-full-plan.md` §Phase E/F；包契约：`docs/PACK_GUIDE.md` §8。

### Added（新增）
- **血缘「跳转对侧」（E）**：资产页视图全局化（`assetNavStore`：view+focus+seq）；技能页 MCP 依赖/被引用专家、MCP 页授予专家/技能依赖、专家卡 grants 行均可点跨页跳转并金色脉冲高亮定位（`useAssetFocus` scrollIntoView）；专家卡技能 chip tooltip 带文件基座区间/optional（契约清单）。
- **reload 影响面 Drawer（E）**：重载成功且有 impact/警告时弹 Drawer——impact 按五类分组（版本跃迁/成熟度/进入弃用/工具面/引用变化），每条主体名可点跳转定位，波及专家数 tooltip；完全干净则轻提示。`expertsStore` 存 `reloadImpact/reloadExpertCount`。
- **技能页增强（E）**：名册顶栏成熟度总览统计（⚗/stable/❄/⚠ 计数）；deprecated 行置顶+迁移黄条（替代/剩余天数/仍被 X 引用，ceil 含当天）；`provides` 列（同名能力多实现显示「×N」tooltip 人工选型提示）。
- **MCP 页契约面（E）**：卡片「契约 vX.Y.Z / 无清单」徽标；显式授予但清单未声明的工具灰色虚线 Tag（声明面 vs 授权面差集）。
- **挂摘弹窗按 provides 分组（E/D2）**：能力组标题（多实现标「N 个实现」）+ 未声明 provides 组；同技能多归属去重。
- **作者工具链（F）**：`service.LintAssets`（与 reload 同一资产矩阵的只读校验，不触 DB/引擎）+ `cmd/pack-lint` CLI（`-dir`/`-env`/`-json`；缺目录回退内嵌 seed 保 CI 确定性；fail=退出 1、警告=退出 0）；`make pack-lint` 并入 `make check` 门禁；k8s 骨架包 `docs/examples/k8s-pack-skeleton/`（pack/agent/SKILL/manifest 五件套带注释）；PACK_GUIDE §8「迭代 Playbook」（迭代顺序/breaking 两段式/CI 门禁）。
- **API 契约面字段**：`ExpertView.grants`（血缘边）、`ExpertSkillView.version_required/optional/provides`（随行约束）；IDL+hz regen。
- **e2e P11 三断言**：pack-lint 构建/正例通过/悬空 depends_on 非零退出并定位。

### 修复（同日审计：实弹走查 + 独立代码审查）
- **[P1] 包内 `mcp/` 目录被当专家目录扫描**：带契约清单的领域包拷入 experts/ 后 reload 400（`mcp/agent.yaml 不存在`）——`loadPack` 只排除了 `skills`，Phase B 的清单目录与既有扫描冲突；e2e P10-B 只测了 `_shared/mcp/`（_shared 只扫文件）未暴露。改为 switch 跳过 `mcp/`，补回归测试 `TestPackMCPDirNotExpert`；骨架包实弹复验通过（21 专家/1 清单/预期警告）。
- **[P1] 重启首帧 reload 把全部被引用技能报成「(新增)」**：与 spec §C2 决策「重启首帧无 diff」相悖且是噪音（实测 Drawer 弹出 5 条全量新增）。`DiffLineage` nil 基线改为不产出 impact。
- **[P1] `useAssetFocus` 单次 150ms 定时与异步数据加载竞速**：冷跳转（Drawer 芯片→技能页等首访场景）目标行未渲染时滚动静默丢失且不重试。改有界轮询（100ms×30），命中才消费焦点。
- **[P1] `setSkills` 乐观更新剥离技能元数据且成功后不回拉**：挂摘保存后卡片丢失 version/maturity/契约芯片直到下次 reload。成功后回拉服务端全量对齐。
- **[P2] 工具面 impact 只 diff manifest 声明面**（注释声称并集）：`tools.allow` 变更不产生 impact。改为 manifest ∪ 显式授予并集 diff（任一侧 Unlimited 跳过）。

### 验证
- `go build ./...` / `go test ./internal/...` 全绿（新增 LintAssets seed 回退+悬空依赖负例单测）；`tsc --noEmit` 干净；vitest 83/83（新增 assetView 纯函数组）。
- console 生产构建通过；e2e 隔离端口全量通过（含 P11）。

## [Phase③] - 2026-09-11 · 批次七：三平面完整版契约（A–D 后端批）

背景：完整版规划经评审修订后实施（评审硬伤：min_version 失败级与「契约记录非探测」自相矛盾→降警告；A1 挂摘×区间校验顺序未定义→钉死「有挂摘整跳过」；manifest 多包同名无规则→字典序第一生效+整文件替换；Lineage 与三 list API 双份计算→改单源）。设计：`docs/superpowers/specs/2026-09-10-expert-skill-mcp-full-plan.md`（§7 决策记录含 ★ 推翻标注）；包契约：`docs/PACK_GUIDE.md` §2/§3/§4.1/§4.2。

### Added（新增）
- **Phase A 契约强化**：`agent.yaml` skills 升级 `SkillRef`（裸串/`{name,version,optional}` 兼容 Unmarshal，运行时消费方读派生名字列表零波及）；版本区间（Masterminds/semver，空格=AND）**无挂摘时不满足 → reload 400**（有意推翻 MVP「仅警告」，见 spec §7）；`optional: true` 缺失 → 警告+剔出有效集；技能 `provides` 能力标签（登记+展示，跨技能重复 → 警告）；pack.yaml `changelog` 展示字段。
- **Phase B tool_manifest**：`<dir>/mcp/<server>.yaml` 契约清单（可选，无清单=现状）；同名规则=包整文件替换 `_shared` 基线、包间同名警告+字典序第一生效；对账全警告级（allow ⊄ 清单 / requires_mcp.tools ⊄ 清单 / min_version 漂移 / 清单存在但 conf 未配置）；MCP 页声明面 vs 授权面差集字段（`manifest_version`/`declared_tools`/`undeclared_tools`）；`ToolGrant.min_version` 与 `requires_mcp.min_version` 契约声明。
- **Phase C 装配血缘**：service 层 `Lineage`（Experts/Skills/MCPS 三边表）+ `LineageHub`（reload/Resync 重建，双副本各自 diff 属预期）；**used_by/granted_by 反查字段单源化**（三 list API 改读 Lineage，消灭双份计算漂移）；reload 响应新增结构化 `impact`（版本/成熟度/弃用跃迁带 used_by、工具面增减、引用边增减；重启首帧无 diff）；`GET /api/v1/lineage?focus=&depth=` 邻接子图端点（未知焦点 404）。
- **Phase D 包依赖**：pack.yaml `depends_on{skills,mcp}`/`provides`（环境前提 vs 实例装配职责分离，有意推翻 MVP 砍除决策，见 spec §7）；校验分级：技能悬空/区间不满足=失败，mcp 未配置/版本漂移=警告。
- **e2e P10 八断言**：区间 400 / 挂摘豁免 200 / optional 警告+剔除 / manifest 对账警告+MCP 契约面字段 / impact 结构化 / lineage 焦点查询+404 / depends_on 400+警告。
- **修复 e2e 夹具顺序隐患**：P9 过期弃用夹具此前在 requires_mcp 警告场景之后才还原（过期技能在库时 reload 恒 400，警告场景必吃 400）——还原挪至警告场景之前。

### Changed（变更）
- `ExpertSvc.Reload` 返回 `(warnings, impact, error)`；`swapPlugLocked` 拆为 `buildNextLocked`/`commitLocked`（Reload 校验需要覆盖集与血缘先行）；`ExpertSvc`/`InventorySvc` 共享 `LineageHub`（main 接线）。
- 前端 `types/api.ts` 同步新增字段（UI 面板属 Phase E，后续批次）。

### 验证
- `go build ./...` / `go vet` / `go test ./...` 全绿（新增 skills semver/provides 写回、agents SkillRef/optional、service 契约对账/血缘/diff/focus 单测）。
- e2e 隔离端口（BQ_E2E_PORT=8930）全量通过（含 P10）。

## [Phase③] - 2026-09-10 · 批次六：三平面解耦 MVP（专家/技能/MCP 可追溯迭代）

背景：平台化后插拔已成立，痛点变成「三类资产各自迭代时彼此看不见」——技能对 MCP 的依赖写在散文里、无版本/成熟度、血缘不可见、弃用无窗口。本批次交付最小闭环。设计：`docs/superpowers/specs/2026-09-10-expert-skill-mcp-decoupling.md`；完整版路线：`docs/superpowers/specs/2026-09-10-expert-skill-mcp-full-plan.md`；包契约：`docs/PACK_GUIDE.md` §4.1。

### Added（新增）
- **技能 frontmatter 契约升级（yaml.v3）**：`version`（SemVer，缺省 0.0.0）、`maturity`（experimental|stable|frozen|deprecated）、`requires_mcp[{server,tools}]`（机器可读 MCP 依赖，血缘+配置存在性，不拦截派发）、`deprecated{replaced_by,remove_after}`。非法 YAML/maturity/SemVer → reload fail-fast。
- **成熟度缺省由 loader 路径强制**：`_shared/skills/**` 无 maturity → frozen；包内 → experimental（高爆炸半径保护不靠人手写）。
- **弃用两段式**：`remove_after` 仅认 YYYY-MM-DD；到期仍被引用 → reload **400** 逼迁移；未过期被引用 → 警告。
- **mode/正文结构化写回**：`RewriteMode` 解析→改 mode→序列化回写，嵌套字段不丢；`RewriteBody` 保留 frontmatter 原文仅换正文。
- **血缘反查字段**：`GET /skills` 增 version/maturity/requires_mcp/deprecated；`GET /experts` 技能解析带 version/maturity；`GET /mcp` 增 `used_by_skills`（requires_mcp 反查）。
- **reload 警告**：`requires_mcp.server` 未在 `mcp.servers` 配置 → 警告不挡加载（能力降级哲学不变）。
- **控制台**：`MaturityTag`（⚗/stable/❄/⚠）；技能页版本/成熟度/MCP 依赖列；专家卡技能 `@version`+徽标（挂摘覆盖 tooltip 注明「版本约束未校验」）；MCP 卡「技能依赖」行。
- **seed 六技能元数据**：4 安全检测 stable@1.0.0 + security-assistant 依赖；diagnosis-sop/log-analyzer-diag frozen@1.0.0（后者 requires ask-ops:get_logs）。
- **e2e P9 五断言**：skills 血缘字段 / experts 解析 / mcp 反查 / 过期弃用 reload 400 / 未配置 requires_mcp 警告。

### Changed（变更）
- `internal/skills.parseFrontmatter` 行式 key:value → **yaml.v3** 整段解析；`SkillMeta` 扩展；`ExpertSvc.SetMCPConf` 注入 conf 供存在性校验。

### 验证
- `go test` skills/service/agents/handler 全绿；`go build ./...`；前端 tsc + vitest 73/73。
- 实机：Docker ubuntu-lab SSH 可达；`/hosts/probe?host=ubuntu-lab` 43ms；mock 会话「磁盘io高」→ io-analysis succeeded。
- 契约：弃用过期 reload 400；未配置 requires_mcp 警告；mode 写回保留嵌套字段。

## [Phase③] - 2026-09-10 · 批次五：工程可维护性整改（五项）

背景：自审指出五处短板——依赖不可复现、核心上帝对象、生产闭环缺口、底座测试空洞、文档叙事漂移。本批次一次收口。

### Changed（变更）
- **依赖可复现**：agentkit 升级 **v0.8.4** 并删除本地 `replace => ../lacus/agentkit`；clone 即可 `go build`，CI 不再依赖邻仓在位。
- **scheduler/report 拆分**（同包、API 零变化）：`scheduler.go` 1323→378，按职责分出 `dialogue.go` / `usage.go` / `steps.go` / `flows.go` / `plan.go` / `recovery.go`；`report.go` 948→42 hub，分出 `report_types` / `report_repair` / `report_validate` / `report_render`。
- **跨副本死主恢复**：`RecoverInterrupted` 改扫全部 running（`ListAllRunningSessions`）；本副本/孤儿仍 10min 静默收敛，**他副本 owner 30min**（`recoverDeadOwner`）——此前他副本死亡遗留的 running 会话永久搁浅。
- **e2e 工程性**：`BQ_E2E_PORT` / `BQ_E2E_AUTH_PORT` 可配；`wait_health` / `wait_approval` 轮询替代固定 `sleep`；conf 新增 `BQ_SERVER_PORT` 环境覆盖。
- **文档**：`bianque-pending.md` 重写为「仅开放项」清单，已完成批次归档进 CHANGELOG；README 同步 replace 撤除与两档恢复语义。

### Added（新增测试）
- **repo 恢复/认领语义**：双认领零行、owner 过滤、`LastEventAt` SQLite string MAX 回归、`FinalizeSession` 单事务、条件迁移竞态。
- **双副本审批语义**（共享 DB+secret）：A 决策 → B 无状态推导并核销一次；secret 漂移拒绝；并发 Decide 恰一成功。
- **PGLeaseStore**：`BQ_PG_DSN` 门控的原子获取/续约/释放 + 并发单 winner。

### 补提交
- `internal/search`（SearXNG 检索）此前 HEAD 已引用却未入库，clone 即编译失败——随本批次入库。

## [Phase③] - 2026-09-10 · 批次四：技能正文编辑器 + MCP 清单提速 + MCP 运行时启停

背景：收尾技能/MCP 管理页。技能页全文 Drawer 从只读升级为可编辑；MCP 清单去掉懒建连的性能坑；此前「运行时启停不做（agentkit Pool 无断连 API）」的决定翻案——不改 Pool 进程模型，把启停落在派发面上。

### Added（新增）
- **技能正文编辑器**：控制台技能页全文 Drawer 可编辑（frontmatter 平台保留，编辑器只提交正文）；`POST /api/v1/skills/content` 服务端按技能名围栏定位正文段——围栏替换正文 + 自动 reload 热生效。
- **MCP server 运行时启停（工具底座页面级管控）**：有效状态 = 配置启用 ∧ 运行时未禁用（两者取与）。禁用=派发时该 server 工具不可见（Runner `toolsFor` 剔除其授予，agent 会话内如实降级告知、环节不失败），**Pool 进程不杀**（零流量闲置；agentkit 无断连 API，进程模型不动）。新表 `bq_mcp_toggle`（server 主键，落库跨重启，启动以 DB 为准构建禁用集）；`Snapshot.MCPDisabled` 随快照热替换（Store 继承兜底，与技能库同哲学）；审计事件 `mcp_toggled` 落 bq_event 台账。conf 层 `enabled: false` 仍是硬关——运行时不可启用（400 明示「请改配置重启」）；未配置 server 404。API：`POST /api/v1/mcp/enabled` `{name,enabled}`；`GET /api/v1/mcp` 加 `overridden` 字段（配置启用但被运行时禁用）。控制台 MCP 页：server 卡片启停 Switch（conf 禁用的锁定不可开）+ 禁用二次确认（明示「工具即刻不可见、进程保留」）+ 状态 Tag 三态（已启用/运行时禁用/已禁用）。视图重建单一来源：`ExpertSvc.Resync` 导出（以 DB 为准重建插拔/技能覆盖/MCP 禁用三视图并热替换），InventorySvc 启停后共用同一重建路径，不双写。
- **e2e P8 管理 API 七断言 + P8+ MCP 启停四断言**（禁用受理/overridden 标记/未配置 404/重新启用）。全量 PASS=88 FAIL=0。

### Changed（变更）
- **MCP 清单工具列改授予关系推导**：`GET /api/v1/mcp` 不再经 Pool.Tools 懒建连——慢 server 曾拖住清单 30s+ 且占锁；工具列现由专家 `tools` 授予关系推导（allow 空=全部工具）。

## [Phase③] - 2026-09-10 · 平台化批次：专家可插拔体系（外置领域包 + 页面启停 + 通用诊断平台化）

背景：把 bianque 从「自带专家天团的产品」升级为「通用诊断平台」——专家=外置内容包（experts/ 领域包目录，二进制零专家），平台核心=引擎+控制台+工具底座。后续 k8s/MySQL 等领域以包接入（放包 + 挂 MCP 工具），平台代码零改动。设计 spec：`docs/superpowers/specs/2026-09-10-pluggable-experts-design.md`（含两轮代码级审查修正），实施计划与验收：`docs/superpowers/plans/2026-09-10-pluggable-experts.md`。

### Added（新增）
- **领域包加载器 `agents.LoadExperts`**（packs.go）：experts/ 目录扫描 + pack.yaml（api_version 门）+ 专家 agent.yaml（def 与路由条目合并声明）+ 消歧规则包内化（disambiguation.yaml，删包即连同卸载）；校验矩阵扩展：api_version 门、跨包冲突分层判定（同优先级重复=失败、跨层=警告高优先级胜出、消歧 keyword 跨包重复一律失败）、workflow/ 保留命名空间白名单（system-patrol/perf-tuning）、路径逃逸拦截（fs.ValidPath，FS 化新增攻击面）、引用闭包锁（硬规则 target=fault-diagnosis 必须存在且锁定）、P0 红线条目强制锁定、route_group 合法清单数据化到 _shared/agents.yaml、跨包同层多命中按（包名字典序,声明序）确定性排序。**注册即授权**：路由条目自动获得主调度器派发权限边。
- **运行时纯外置 + init 种子**：二进制不内置专家（旧 defs/prompts/agents.yaml embed 移除）；`experts.dir` 配置（默认 ./experts），首次启动自动落盘内嵌种子参考包（幂等只补缺不覆盖）；只读 FS 落盘失败显式报错。`agents.LoadFS` 变 seed 加载兼容壳（all:seed embed 修 _shared 下划线目录排除坑）。
- **页面启停（完整插拔语义）**：新表 `bq_expert_toggle`（落库跨重启持久，启动以 DB 为准）；`agents.Plugboard` 原子插拔视图 + `agents.SnapshotStore`；四个闸门点——IntentRouter 决策链各层命中前查视图（miss 留痕 layer=plug）、消歧被禁分支跳过落 "*" 兜底、巡检/故障链扇出过滤（报告标注"已停用跳过"）、runAgentStep 统一兜底闸（覆盖 clarify 衔接旁路与竞态窗口，dispatch_denied reason=disabled_by_operator）。**LLM 候选面随启停重建**（被禁专家 route_desc 不进 LLM 面，重建失败保留旧面）。
- **专家 API 三端点**（hz 三层）：GET /api/v1/experts（名册：包归属+路由元数据+启停态+锁标记+extras）、POST /api/v1/experts/enabled（slug 进 body——两段式 slug 放路径参数会与路由段数冲突；基座 403、未注册 404）、POST /api/v1/experts/reload（重扫→校验→原子热替换，失败 400 逐条清单且旧视图继续服务）。插拔审计事件（expert_toggled/experts_reloaded 落 bq_event 台账）。
- **控制台「专家」页**：顶栏会话/专家视图切换（Segmented）；route_group 分组名册（卡片=名称+slug+包徽标+层级+优先级+路由词+启停开关；基座 🔒 不可停用；停用二次确认）；重载按钮+警告清单；决策树渲染插拔闸门节点；专家专属 UI 注册表 `expertUIRegistry[slug]`（三层递进：通用卡片→ui.yaml extra_fields 声明式→注册表组件未登记回退通用）。thrift list 零值 nil 归一空数组（修复前端 .length 崩溃）。
- **技能解耦（技能=自由组合单元）**：SKILL.md 随领域包外置（`<包>/skills/<名>/` 包自带 + `_shared/skills/` 平台共享，名字全局唯一），旧 `internal/skills/library` embed 删除；专家 `agent.yaml` 的 `skills:` 跨包自由引用（"技能当积木组装专家"），引用存在性校验（悬挂=启动/重载失败，错误定位 slug+技能名）；技能库进 Snapshot 随 reload 热替换；名册 `skills` 字段（名字+frontmatter 描述）+ 前端卡片技能 Tag。注入维持静态全文（agentkit use_skill 决策式为 Phase② 方向）。`diagnosis-sop` 迁为 _shared 共享储备技能（此前无专家引用）。
- **技能/MCP 独立管理页**：控制台顶栏扩为 会话/专家/技能/MCP 四视图。技能页：名册（mode/来源/被引用专家反查）+ 注入模式切换（写回 SKILL.md frontmatter + 自动 reload 热生效）+ 全文 Drawer；API `GET /api/v1/skills`、`POST /api/v1/skills/mode`、`GET /api/v1/skills/content`。MCP 页（只读 v1）：server 清单（command/enabled/工具列表懒建连/授予关系反查；`GET /api/v1/mcp`）——运行时启停不做（agentkit Pool 无断连 API），启停仍走配置重启（页面明示）。thrift list nil 归一空数组的教训再次生效（used_by/tools/granted_by）。
- **编排链数据化 v1（包可自带诊断链）**：领域包根可声明 `chain.yaml`（slug/名/路由条目/线性只读步骤+`{{input}}` 指令模板），加载器合成 engine def+路由条目（workflow/ 保留命名空间白名单扩至 chain.yaml 声明；跨包 slug 唯一；步骤叶子必须已注册且禁 engine；route_priority 必填禁 P0）；`runPackChain` 通用执行器（聚合环节+线性子步骤，失败步骤降级不阻塞，wantPlan/hasExec 自动衔接平台治理闭环 planAndApprove——治理不归包管）；`Snapshot.Chains` 随 reload 热替换。e2e P7 五断言：拷链包→reload→路由命中链入口→2 步叶子执行→聚合收口→删包清理（PASS=77 FAIL=0）。
- **决策式技能加载（token 优化）**：SKILL.md frontmatter 新增 `mode:`（缺省 `static`=现状全文注入；`on_demand`=系统提示只注入技能清单（名+描述），LLM 判断任务相关后经 `use_skill` 工具（agentkit 渐进披露 `AsSkillTool`）按需取全文）——检测/参考型技能不再撑爆系统提示。`skills.DecisionProvider` 适配 agentkit Provider 接口（Resolve/ListSkills/别名归一；不走 FileProvider——单根目录+进程内缓存与领域包多前缀布局和 reload 热替换都冲突）。mode 非法 fail-fast。seed：4 安全检测技能+log-analyzer-diag 标 on_demand，diagnosis-sop（流程型）保持 static。
- **页面技能挂摘（自由组合闭环）**：`POST /api/v1/experts/skills` `{slug,skills,reset}`——覆盖集写 `bq_expert_toggle.skills_override`（JSON 列；nil=文件基座、空数组=显式清空），Runner 技能覆盖层（key 存在即覆盖 def.Skills），快照热替换**保存即生效**；名册区分 有效技能/file_skills/overridden + `all_skills` 全库清单；前端专家卡片「挂摘技能」弹窗（跨包勾选+恢复默认）；基座锁定的专家同样可挂摘（启停与技能组合是两个维度）。修复 `GetExpertToggle` 未命中返回 (nil,nil) 的解引用 panic。
- **`--init-experts` 标志**：非空 experts 目录也补缺种子文件（平台升级后找回被删的平台文件），只补缺绝不覆盖；auto-init 语义不变（目录为空自动落盘）。
- **e2e P 段插拔验收 13 项**：名册/锁定标记/禁用路由 miss+plug 留痕/被禁零派发/基座 403/**拷 mock 包→reload→名册出现→路由可达→删包→消失**（零编译插拔闭环）。全量 PASS=67 FAIL=0。

### Changed（变更）
- **seed 领域包内容迁移**：defs+agents.yaml+prompts 重组为 `internal/agents/seed/`（os-basics 包=6 领域专家：4 specialists+system-patrol+perf-tuning；_shared/=平台链条成员与治理节点：fault-diagnosis/heal-plan/log-analysis/rootcause-analysis/heal-execute/ask-ops/knowledge-base/script-assistant/terminal-assistant/report-assistant/websearch/change-control/post-verify/ops-scheduler）。切分依据：被 scheduler 硬编码引用的链条成员必须随平台常在（纯 k8s 部署卸载 OS 包不受影响）；迁移脚本 `scripts/migrate-seed.py`。
- **闭包锁收窄（设计修正）**：消歧 target 不闭锁——闸门 2 对被禁分支跳过落 "*" 兜底已自洽（禁用=接受兜底语义，trace 可查）；锁死它们会让「巡检 5 域禁 2 域跑 3 域」落空。闭包锁定=硬规则 target（处置意图必须进审批链，无兜底替代）。
- Registry/RoutingTable 资产源 fs.FS 化（embed.FS 与 os.DirFS 同接口）；Scheduler deps 原子化（Swap 热替换，运行中会话持旧值跑完）；`docs/PACK_GUIDE.md` 领域包编写指南（平台扩展点对外契约）。

## [Phase③] - 2026-09-10 · 批次三：clarify 有状态化 + decision 误标归一 + 空 host 执行防线

背景：清账三个此前明确挂起的项。clarify 有状态化是最后一个多轮体验缺口：消歧反问后用户的回答（「安全审计」「第一种」）在确定性模式下没有任何分支匹配手段，直接降级自答，多轮澄清断链。

### Added（新增）
- **clarify 有状态化（消歧反问的跨轮确定性衔接）**：路由反问时把消歧关键词挂起到会话（`bq_session.pending_clarify` 新列，AutoMigrate 自动迁移）；下一轮输入先按该关键词的消歧规则做确定性分支匹配——命中即直派对应专家（`intent_routed` 带 `source=clarify` + 决策树 `clarify` 层节点），不再赌语义面；回答不含任何分支上下文（用户换话题）则清掉挂起态走正常分类。`IntentRouter.ResolveClarify` 承接匹配（跳过 "*" 澄清兜底分支）；反问同时把关键词写进 `intent_routed` payload。控制台决策树层名同步。冒烟实测：「帮我审计一下」→ 反问挂起 → 「安全审计」→ 直派安全专家、挂起清除。
- **空 host 执行防线**：引擎路径上 Host 为空的会话提交执行类方案（requires_execution=true）在提审前拒绝——空 host 参数会被远端工具按"本机"处理，处置动作静默落在 bianque 服务所在机器（黑盒）。API 路径不受影响（服务层本就把空 host 默认为 localhost，§5.4 单机语义且 UI 可见），此防线保护绕过服务层的内部路径。测试：`TestEmptyHostRejectsExecutionPlan`（SetMockReply 夹具，断言提审前零审批单）。

### Fixed（修复）
- **只读检查 decision 误标 pending_approval 被整份拦截（实弹 2026-09-10 macOS）**：模型把 `pending_approval` 当"待处理"用在只读检查报告上，而 requires_approval 缺失 → 撞 Validate 一致性红线，诚实的检查报告按违约拦截。现 ParseReport 归一层处理：decision=pending_approval 而无 requires_approval 真值（bool/字符串 "true" 双形态，原始 map 直读不依赖归一顺序）→ 归一为无决策，与自造枚举同待遇；decision 无治理语义（真正闸门在 action+requires_approval），Validate 红线保留作直构报告的后备防线。测试：`TestDecisionEnumPreserved` 扩充三形态。
- **clarify 决策在配置检索时被误改道**：`TargetSelf && Search != nil` 的派发改写未排除 clarify——反问的 target 在事件台账里被写成 websearch，与实际派发（澄清报告）不一致。现排除 clarify。

### Fixed（实弹追加，2026-09-10 ubuntu-lab 实弹发现）
- **「检查」消歧安全分支缺「入侵」类词汇，安全意图被兜底吞掉**：「疑似被入侵，帮我检查一下」命中「检查」消歧后，安全分支 context（安全/合规/等保/基线/暴力破解/弱口令）不含「入侵」，"*" 兜底落巡检——P0 守门（消歧之后）永远没机会。现安全分支 `context_from_symptoms: specialists/security-assistant` 派生（symptoms+route_keywords 自动含 入侵/漏洞/后门/异常登录/root登录 等），与 P0 词条同源不再漂移。测试：`TestClassifySecurityCheckIntent`。
- **否定守门误伤疑问构式**：「有没有/是不是/要不要」字面包含「没有/不是/不要」——「检查有没有后门」被误判否定落入巡检兜底。现 `negatedAt` 回看窗口先剥离疑问构式再判否定，剥离窗口向前扩 1 个汉字（构式可能横跨窗口边界：「要不要做一次弱口令检测」）。测试：`TestKeywordHitInterrogative`。

### Tests（测试）
- Go：新增 `TestResolveClarify`（命中安全/日志分支、无关回答放弃、未知关键词放弃）、`TestClarifyPendingRoundTrip`（两轮全链：反问挂起→衔接直派+清挂起；无关回答→正常分类+清挂起）、`TestEmptyHostRejectsExecutionPlan`；全包全绿。前端 vitest 64/64；console 构建通过。

## [Phase③] - 2026-09-10 · 安全与可靠性修复批次二（取消搁浅/恢复阻塞/黑名单误伤/失败语义/前端四修）

背景：三路审查（引擎/服务 API/前端）剩余项全部清账。含两个此前「待拍板」项的落地：黑名单拦截点前移、失败语义显性化（语义取最小影响面方案，见下）。

### Fixed（修复）
- **waiting_approval 期间取消 → 审批环节行永久搁浅**：`AwaitDecision` 因取消返回后，`SetStepError`/迁移用的都是已取消的编排 ctx——GORM 直接丢写，环节行停在 waiting_approval 与「已取消」事件流自相矛盾，且会话终态后不再被恢复循环扫描。现收尾写库走 `detachedCtx`，用户取消落 `cancelled`（状态机合法迁移）+ 补收尾事件。冒烟实测：取消后审批环节 `cancelled`。
- **取消句柄注册竞态 → 运行中会话不可取消**：句柄注册在认领迁移之前，且 defer 无条件 delete——并发重入时败者（认领零行退出）会把胜者的句柄删掉。现注册移到认领成功之后。
- **resumeApproved 阻塞恢复循环**：已批准会话的重入执行在循环内同步跑（单步 120s 超时 × N 步 + 前后快照，最长数分钟），饿死其余搁浅会话收敛；若恢复 ctx 带超时还会掐断执行中的 RealRun。现认领后投独立 goroutine 执行（条件迁移保证多副本/重入安全；停机走 running→RecoverInterrupted 收敛）。恢复测试改最终一致轮询。
- **shell_execute 类型断言失败漏环节收尾**：直接 return 无 `SetStepError`/收尾事件——环节行永久僵尸 running。补齐。
- **黑名单 `reboot` 无锚定误伤只读诊断**：`(shutdown|halt|poweroff|reboot|init 0/6)\b` 会命中 `last reboot`、`journalctl|grep reboot`、`ausearch` 等词含 reboot 的诊断命令。现动词锚定到命令段首（串首/`&&`/`;`/`|`/换行后，允许 sudo/nohup/env 前缀），`systemctl reboot/halt/poweroff` 独立规则保持无锚定（无歧义）。测试：`TestScreenStepsShutdownAnchoring` 十组正反例。
- **ScreenSteps 拦截点前移到提审前**：此前在审批通过、凭据核销之后才拦——整轮审批白费、修订机会丢失。现移入 `planAndApprove` 方案生成后立即拦截（会话失败并写明被拦命令）；MCP server 端 safety 门仍为执行侧第二层。冒烟实测正常审批链不受影响。
- **前端 SSE 401/404 无限静默重试**：fetch 流不走全局 401 回调也不设上限——JWT 过期后时间线静默断流数小时、鉴权框永不弹；已删会话永久轮询。现 401 触发 `notifyUnauthorized()`（弹鉴权框）并终止重连，404 停止重连。
- **前端切会话竞态串数据**：`applyEvent` 缺会话守卫——切会话瞬间旧会话已 resolve 的帧（abort 只中止后续 read）会写进新会话的时间线与用量账本。现非 `selectedId` 的事件帧整帧丢弃。
- **前端发送即清空丢文本**：注入失败（超时/断网）后长故障描述不可恢复。现 `submitInput` 返回成败，Composer 仅成功清空、失败保留原文。

### Changed（优化/语义）
- **失败语义显性化（最小影响面方案）**：处置验证未通过/未验证（post-verify 低置信）时 verify 环节落 `failed`（环节树红叉可见），不再一律 succeeded；`session_finished` 事件带 `needs_review: true`，会话头部显示「待人工复核」标签。会话终态仍 succeeded——执行链路本身完成、报告正文如实，是否返工交人工判断；不引入新状态机状态。测试冒烟覆盖。
- **前端事件窗口锚点豁免**：MAX_EVENTS 截断时保序保留被裁段的 `user_input`/`session_created`——否则长会话把多轮对话气泡整体裁掉、诊断等待屏轮次判定失真。锚点量级 = 轮次数 × 2，不破坏内存上界。测试：窗口截断/守卫两新用例。
- **前端观测行值相等 memo**：每条 SSE 事件全量重建时间线 VM（引用全变），观测行按展示字段值比较跳过未变行——高频观测流下长会话渲染卡顿的主要缓解。

### Tests（测试）
- Go：恢复测试改并行收敛轮询；新增黑名单锚定用例；全包全绿。前端 vitest 64/64（窗口豁免、会话守卫两新用例）；console 构建通过。
- 实弹冒烟（/tmp 隔离环境 8914 + BQ_MOCK_PLAN）：审批等待期取消 → 审批环节 `cancelled`、会话 `cancelled`；正常审批链 decide→succeeded 全通。

## [Phase③] - 2026-09-10 · 安全与可靠性修复批次一（审批过期洞 + probe 注入面 + 扇出 panic + 长命令假失败）

背景：全库审查（引擎/服务 API/前端三路）按严重度修第一批。五个问题里三个是红线级：过期审批单仍可被批准、host 探测接口完全绕过白名单、扇出子协程 panic 杀进程。

### Fixed（修复）
- **过期审批单仍可被批准（deny by default 红线洞）**：`DecideApproval` 条件更新只查 `status='pending'` 不查 `expires_at`，超时拒绝完全依赖进程内定时器（重启即丢）+ 周期 Sweep（有窗口）——窗口期内操作者可批准一张策略上应被超时拒绝的 L4 高危单。现双层防线：服务层 `Decide` 入口检查过期即拒（409）并惰性收敛为 expired（补事件/唤醒 waiter）；repo 层 approve（带 tokenHash）WHERE 强制 `expires_at > now`（并发窗口兜底）。reject 是安全方向恒允许。测试：`TestExpiredApprovalNotApprovable`/`TestExpiredApprovalRejectable`。
- **`/hosts/probe` 完全绕过 host 白名单（注入面）**：创建/注入会话路径有 `hostRe` 拒绝空白符/shell 元字符（host 作为 MCP 工具目标参数下发），probe 接口却零校验原样下发——任意认证用户可驱动服务端向内网任意字符串目标发起探测。现 `HostSvc.Probe` 入口校验（`ValidHost`，空串=本机语义恒允许），且校验先于 nil-pool 降级（防护不依赖 MCP 是否装配）。测试：`TestValidHost` 十组正反例。
- **L4 双确认对自动化退化**：首次批准短语不符时 400 错误体直接回显正确短语（`确认执行 <request_type>`）——脚本读到答案回填重发必然二次通过，双确认形同虚设。现错误提示不再回显（前端本就按审批详情的 request_type 自拼短语，UX 不变）。连带修 `Decide` 响应回显请求参数而非真实状态：L4 首次批准受理成功但单据仍 pending，响应却报 `approved`——外部集成会误判终态不再发起二次确认，高危单据僵到超时。现返回重读后的真实 status。测试：`TestL4PhraseNotEchoed`。
- **扇出子协程 panic 杀死整个进程**：faultChain 4 路子诊断与 patrolFlow 并行采集的 goroutine 只有 `defer wg.Done()`，`recoverPanic` 只护 HandleTask 主协程——任一专家 SDK 回调 panic 即全进程崩溃，所有在编会话（含 waiting_approval）同时搁浅（正是历史上 running 会话搁浅的产生源）。现统一走 `runFanoutChild`：失败降级 + panic 就地收敛为该子域 degradedReport（带堆栈日志），进程存活、其余域不阻塞。测试：`TestRunFanoutChildRecoversPanic`（内部包测试）。
- **长命令执行成功被判"未通过"（假失败）**：RealRun 留痕 `cmd=... exit=... out=...` 整体 `Truncate(200)`，而 post-verify 按前缀 `"cmd=<quote> exit="` 精确配对——命令超 ~187 字符（带长路径的 journalctl/find 很常见）`exit=` 被截掉，全部步骤真实成功也判"缺留痕→未通过、建议人工复检"。现 cmd/exit 段永不截断（仅 out 段截断；snippet 超协议上限只 warn 放行）。测试：`TestRealRunLongCommandVerifyPairing`。

### Tests（测试）
- Go 新增 6 用例（过期批准/过期 reject/短语不回显/ValidHost/长命令配对/扇出 panic 收敛），全包全绿；实弹冒烟（/tmp 隔离环境 8913 + BQ_MOCK_PLAN 夹具）：非法 host 探测被拒、合法 host 正常降级、审批链 waiting_approval→decide（响应回真实 approved）→会话 succeeded→token 签发全通。

## [Phase③] - 2026-09-10 · 意图路由决策树（全链路留痕 + P0 守门 + 否定守门 + 消歧词表派生）

背景：意图路由出错只能看结果反推——`Classify` 只返回胜者，消歧试了哪些分支、LLM 给了什么置信度、关键词层哪些词会命中但被 LLM 抢跑，全部不可见（实弹复盘「负载曲线进巡检」只能靠猜）。顺带修三个确定性缺口：P0 安全面可被 LLM 抢跑、子串匹配无否定语义、消歧上下文词表与专家 symptoms 双份维护。

### Added（新增）
- **路由决策树留痕**：`IntentRouter.Classify` 每层 tried/hit/miss 记入 `Decision.Trace`（`TraceNode`：layer/label/hit/winner/detail），随 `intent_routed` payload 落 `bq_event`——硬规则 → 消歧 → P0 守门 → LLM → 关键词 → P6 兜底 → 自答，每层为什么没走/为什么走一目了然。LLM 胜出时全量扫词表层留痕**被抢跑的确定性命中**（hit=true、winner=false）——语义面与词表面的分歧直接可见，路由复盘从猜变成看（实弹「负载曲线」场景：词表层本会命中 ask-ops 的「负载」）。概念类改派 websearch 时补 `dispatch` 调整节点，决策树落点与台账一致。控制台 `IntentRouteCard` 折叠渲染决策树：winner 绿、被抢跑琥珀、miss 灰（`RouteTraceNode` 视图模型 + `routeTraceFrom` 防御解析，老事件/坏 payload 无树退化）。
- **P0 红线确定性守门**：安全域 `route_keywords`（入侵/挖矿/弱口令…）命中即直派 security-assistant，**先于 LLM**——LLM 把安全诉求判给低优先级专家或概念自答时红线不失守。仅 P0 提前；P1-P6 仍居 LLM 之后（LLM 面优先于词表层的既定拍板不变）。守门命中不发起分类调用（stub 捕获断言）。

### Fixed（修复）
- **词表匹配否定语义缺失**：全部命中判定统一走 `agents.KeywordHit`（子串 + 否定前置守门）——关键词紧前方 15 字节窗口内出现否定短语（没有/不是/并非/不存在/未发现/不要/不用…）该处命中作废：「主机没有被入侵」不再误进安全专家、「先不要执行」不再触发处置硬规则、「磁盘没有问题」不再把 IO 域强留进巡检裁剪。只收复合短语不收单字（「无网络时看磁盘」不误伤）；否定在后不回看（中文否定习惯前置）；多处出现任一处未否定即命中。硬规则/消歧/关键词/P6 症状/巡检裁剪全层生效。

### Changed（优化）
- **消歧上下文词表派生（单一事实源）**：`DisambigContext` 新增 `context_from_symptoms`——加载期展开为专家条目的 symptoms+route_keywords，显式 `context` 仅作补充（NUMA 等派生覆盖不到的词）。「检查」消歧三条域词表改派生引用：专家补症状词时消歧自动跟上，不再双份维护；启动校验矩阵新增第 9 条「派生源必须在表」。网络分支派生结果与旧显式词表逐词等价；IO/内存为严格超集（「检查 io 慢」此前落巡检兜底，现直派 IO 专家）。
- **巡检域裁剪留痕**：裁剪后的实际子域清单随 patrol `step_started` payload（`domains`）落台账——审计时看得出巡检为何只有 N 个子环节。

### Tests（测试）
- Go：新增 `TestClassifyP0Guard`（守门命中且 stub 零调用）、`TestClassifyTrace`（决策树 winner 恰一/层序/末节点）、`TestClassifySuppressedTrace`（LLM 胜出后被抢跑词留痕）、`TestClassifyNegationGuard`、`TestKeywordHit`（否定前置/在后/多处出现）、`TestDisambigContextDerivation`（派生+显式补充共存）、校验矩阵补「消歧派生源不在表」坏例；`TestClassifyLLMPath` 用例①改非 P0 输入（原「入侵」样例现被守门确定性拦截——行为即断言）。全包全绿。
- 前端：vitest 新增决策树三用例（合法 trace 解析+winner 唯一、被抢跑分歧节点保留、非数组/缺 label/空数组退化无树）。62/62 绿；console 构建通过。
- 实弹冒烟（/tmp 隔离环境 8912 独立端口/库 + mock）：五场景全符合——「检查一下磁盘」消歧→IO、「主机好像被入侵了」P0 守门、「这个任务先不要执行」否定守门→P5 自答、「变更前巡检」→巡检全量 5 域留痕、「近三分钟的负载曲线」→ask-ops（当初实弹复盘场景的确定性路径已正确）。

## [Phase③] - 2026-09-10 · 多轮持续对话（运行中注入排队 + 跨轮历史 + 自动续跑）

背景：控制台无法持续对话——运行中/审批等待期注入被 409 拒绝（「会话运行中，暂不接受注入」），而输入框 placeholder 却写着「补充信息 / 多轮续跑」；即便终态注入能重开一轮，新一轮也只有新文本，路由与专家都看不到上一轮问答（失忆），澄清反问后用户的回答无法衔接。

### Added（新增）
- **运行中注入排队（去掉 409）**：`InjectInput` 对 created/running/waiting_approval 会话不再冲突拒绝，改把文本原子追加到 `pending_input`（`repo.QueueSessionInput`，SQLite/PG `||` 串接同语义，状态守卫防与终态收敛竞态）；本轮成功收尾后 `HandleTask` 检查存量排队自动续跑下一轮（收尾发 `session_finished{continued:true}` 后回 created 交 dispatcher 认领）。仅成功路径自动续跑——失败路径落 failed 由用户显式重试，避免坏场景无限重跑。取消路径不自动续跑（排队文本保留，可手动续）。
- **跨轮对话历史**：`HandleTask` 组装 `dialogueHistory`（近 8 条用户输入截 300 字 + 上一轮结论截 1600 字）喂 LLM 面——专家 prompt 与 `IntentRouter.Classify` 语义选路（新增可选 history 参数）都能看到前情；确定性词表层（硬规则/消歧/关键词）仍只匹配本轮原始输入，防历史文本里的「执行」「检查」污染路由。
- **user_input 事件（用户侧对话留痕）**：创建/注入统一由 `SessionSvc` 经新出口 `Scheduler.PublishUserInput` 发布（排队注入带 `queued:true`），时间线可见，且是下一轮历史的数据源（`repo.ListEventsByType`）；`HandleTask` 不重复发布。

### Fixed（修复）
- **会话标题被追问覆盖漂移（实弹反馈 2026-09-10）**：`InjectInput` 每次注入都用最新输入覆写 title——多轮会话标题从「检查本机内存」一路漂成「继续」「继续啊」，列表里无法辨认。现标题只在 Create 时定死（话题锚点语义），注入不再触碰；存量漂移标题按首条 user_input 事件一次性还原；测试补注入不改标题断言。
- **恢复循环完全失效（实弹 2026-09-10）**：`LastEventAt` 用 `Scan(*time.Time)` 承接 `MAX(created_at)`——SQLite 聚合函数绕过驱动时间转换、以字符串返回，Scan 直接报 unsupported Scan → `RecoverInterrupted` 每 15s 扫描全部 `continue` 跳过，**被打断的会话永不收敛**（存量观察：两僵尸会话静默 2 小时+ 仍挂 running）。改 Raw+Row 按 driver.Value 原样承接 + 手工解析（PG time.Time / SQLite text 双方言同构）；补 `TestRecoverInterruptedConvergesStalledSession` 回归（修复前必现失败）。
- **console 壳页面禁缓存（发版钉死旧包，2026-09-10）**：`/console` 的 index.html 此前无 Cache-Control，浏览器启发式缓存旧 HTML——发新版后用户持续加载旧 bundle（实弹复现：面板页面引用两版前的脚本）。现 `Cache-Control: no-cache` 强制再验证；assets 带内容哈希不受影响。
- **详情拉取失败显式错误态（实弹复盘 2026-09-10 凌晨）**：`selectSession` 详情请求失败（服务不可达/会话已删除）此前静默留 null——主区永远停在「加载会话详情」转圈，服务重启后页面无任何出口。现落 `detailError` 错误态：Empty「会话详情加载失败（服务不可达或会话已删除）」+ 重试按钮（`retryDetail` 复用拉取逻辑），切换会话自动复位；vitest 补失败→重试成功、切换复位两用例。
- **pending_input 认领即消费**：`HandleTask` 认领迁移成功后清列（`repo.ClearSessionPendingInput`）——此前消费后残留，收尾自动续跑会把本轮输入误判为新增补充（存量陷阱）。
- **前端报告卡轮次刷新**：`session_created` 事件重置 report 并重拉详情——此前 `report===null` 才拉取，第二轮完成后报告卡仍挂第一轮旧报告。
- **注入 toast 语义**：按回包状态区分「新一轮编排已排入」（终态）与「已收到，本轮结束后自动续跑」（运行中）；Composer placeholder 同步（「补充信息（本轮结束后自动续跑）」）。

### Changed（优化）
- **追问等待响应动画（实弹反馈 2026-09-10）**：终态追问发出 → 新一轮可见之间的空窗（SSE 重连最长 8s+）此前无任何反馈。新增 `awaitingReply` 等待态（`beginAwaitReply` 触发即重拉详情翻状态）：时间线尾部先显示心电跳动的「已接收你的输入，正在唤醒新一轮编排…」（`BianquePulse` 品牌心电条，不用通用 Spin），状态翻转后由诊断等待屏（扁鹊葫芦心电）接管，本轮 `session_created` 到达解除；运行中排队路径仍由气泡「排队中」标签承担。「正在生成处理报告…」与 App 级「加载会话详情」等待同步换心电视觉。仪表实测（8911 mock）：发送后 ~90ms 指示出现 → ~280ms 诊断屏接管 → 实质内容到达撤除。
- **诊断等待屏按轮次边界判断**：此前检查整个时间线有无实质节点——续跑轮被上一轮的意图/步骤永久压住（真实轮次意图分类 10s+ 全程干等）。现只看最后一个会话起点/用户消息之后的节点。
- **用户输入显性气泡（实弹反馈 2026-09-10）**：注入的用户消息从灰色小字 notice 升级为右侧聊天气泡（品牌蓝底 + 「你」标识 + 时间戳）——排队注入带状态标签：未消费时「排队中 · 本轮结束后续跑」，其后出现新一轮 `session_created` 自动翻「已续跑」（buildTimeline 纯函数推导，不依赖新事件），让用户明确感知输入被接收并生效。新 `UserMessage` 组件 + `user-msg` 视图模型；vitest 覆盖普通/排队/已续跑三态。

### Tests（测试）
- 新增 `TestMultiTurnQueueAndAutoContinue`（gatedModel 时序夹具：运行中注入排队→收尾自动续跑→第二轮消费排队输入收敛，断言专家 prompt 携带跨轮历史、user_input 恰 2 条）、`TestInjectTerminalRestartsRound`（终态注入续跑回归）；vitest 新增 user_input 时间线渲染用例。Go 全包全绿；前端 vitest 48/48、console 构建通过。实弹冒烟（8911 独立端口/库 + mock）：终态追问与审批等待期注入→批准→自动续跑全链路通过（`continued:true` 收尾、pending_input 消费、事件留痕齐全）。

## [Phase③] - 2026-09-10 · 实弹复盘修复批次（巡检域裁剪 + host 硬约束 + 决策出口）

背景：用户连 ubuntu-lab 问「近三分钟的负载曲线」仍被真实 LLM 以 conf=0.80 判进巡检入口（"负载曲线是健康检查指标"），5 域全量采集 237k tok；专家把 host 省成 localhost 在 bianque 所在 macOS 上采集后自报"平台不匹配"；5 份诚实报告因 decision 自造枚举全被拦截成违约。

### Fixed（修复）
- **巡检域裁剪（治本）**：`patrolFlow` 扇出前按 agents.yaml symptoms 词表对输入做确定性匹配（新 `RoutingTable.SymptomsHit`），命中哪些域只巡哪些域 + ask-ops 常开；无命中（真全身体检）或全域命中保持全量。LLM 误判进巡检也不再 5 连发。测试锁定「巡检磁盘 → 3 环节」「变更前巡检 → 6 环节」。
- **host 硬约束**：`runAgentStep` 对非本机/回环会话在指令尾部追加「目标主机：X——所有工具调用必须显式带 host=X，禁止 localhost/本机替代」——此前仅靠 runner「目标机」一行约束不住真实模型，专家曾在服务本机（macOS）采集。localhost 会话不注入（语义本就正确）。
- **kyaiops-tools security-assistant 别名回退死代码**：`_ssh_config_for` 曾只以 SSHPool 类方法存在，`validate_host` 的 `globals()` 守卫永远取不到 → ubuntu-lab 明明配了 ssh_config 别名仍报"无法解析且无别名"。修：提为模块级函数（类方法委托）；连带修 `probe_host` 不用映射 hostname/port、`_build_client` 用裸主机名直连（paramiko 不读 ssh_config）两处。实弹验证：validate/probe/真实 SSH exec 全通；新增 4 个别名回退回归测试（全套 196 过）。
- **协议 decision 增加"无法决策"合法出口**：`decisionNoneSynonyms` 扩充环境受限类自造枚举（host_unreachable/platform_mismatch_stop/degraded/awaiting_input/clarification_needed 等 17 词）+ 新增散文判据（含空白/中文/标点的取值归"无决策"）——诚实信号不再变 5 连违约；枚举空间未知 ASCII 词仍拦截（T7 语义不变）。
- **巡检/查询单项的入口引导**：system-patrol 补 `route_desc`（明确本入口是全身体检，单项问题走 ask-ops）；ask-ops symptoms 补「负载」——mock/确定性路径下「负载曲线」现在落 ask-ops 单专家（探针实测），真实模式靠 route_desc 引导 LLM。

### Tests（测试）
- bianque 全量 19 包全绿：新增 `TestSymptomsHit`（内嵌表）、`TestPatrolTrimsDomains`（裁剪/全量双断言）、`TestDecisionEnvironmentSynonyms`（自造枚举+散文归一）；kyaiops security-assistant 196 tests 全绿（含 4 个新别名回退回归）。

## [Phase③] - 2026-09-09 · 域内检查路由 + 巡检组标题纠正

### Fixed（修复）
- **「检查+域词」不再整场 5 路巡检**（用户复盘：问「检查本机器磁盘空间分布」被消歧 `"*"` 兜底拉起 system-patrol 全量 5 域并行，248k tok / 1m39s 换一份 IO 报告，memory-analysis 还失败挂红叉）。`agents.yaml`「检查」消歧规则在 `"*"` 兜底前插入三条域 context（词表对齐各专家 symptoms）：磁盘/空间/容量/iowait/存储等 → io-analysis，内存/swap/oom 等 → memory-analysis，网络/丢包/防火墙等 → network-analysis——带明确域词的检查直派对应专家单域检查；无域词仍归巡检（保守默认不变），安全词保持最高优先。消歧目标均已在 ops-scheduler dispatch_allow 权限边内，启动校验通过。
- **控制台并行组标题按父环节语义区分**：`timeline.ts` 折叠组标题不再写死「专家会诊」——父环节为 `workflow/system-patrol` 时显示「巡检采集」（巡检的并行子采集本就不是会诊），故障链子诊断保持「专家会诊」；详情骨架缺失（parent_step_id=0）回退「专家会诊」。`FRONTEND_DESIGN.md` 融合规则同步。

### Changed（优化）
- 语义变更连带：`TestClassifyMismatch`（「检查必归巡检」锁定用例）重写为 `TestClassifyCheckDomain`（域词→域专家 + 无域词→巡检兜底双断言）；`TestA1ReadOnlyTriage` 输入改回 `docs/PHASE1_PLAN.md` A1 DoD 原输入「内存OOM」（不带「检查」，回归故障链本意——此前被「检查」消歧兜底实际走的是巡检流）；README 创建会话示例输入改为故障链语义并补路由速记。

### Tests（测试）
- `intent_test.go` 消歧用例扩充：检查+磁盘/内存/网络直派对应专家，含复盘原始 case「检查本机器磁盘空间分布」回归锁定；`scheduler_test.go` A1 输入同步；vitest `timeline.test.ts` 新增巡检/故障链双组标题断言（缺骨架回退不变）。Go 侧 agents+scheduler 全绿；前端 vitest 47/47、`tsc --noEmit` 通过。

## [Phase③] - 2026-09-09 · 报告数据可视化（charts 饼图/折线图）

### Added（新增）
- **统一报告协议新增可选 `charts` 字段（`protocol.Report.Charts []ChartSpec`）**：专家在报告 JSON 里结构化给出图表定义——占比类（磁盘用量、内存分布）`type=pie` 用 `items`，时序类（一段时间网络流量）`type=line` 用 `series`（4–12 采样点）。容错解码（`ChartSpec.UnmarshalJSON`）对齐 StringList 哲学「宽容留给格式」：type 漂移归一（donut→pie、line_chart/trend/timeseries→line，缺省按 items/series 形态推断）、数值字符串化容忍（`"62.4%"`）、键名回退（percent/v/name/time）、无效点丢弃；charts 单对象包数组、字符串等无结构形态删除——**任何图表畸形只损失该图表本身，绝不让整份报告解析失败**。`Validate` 不校验 charts（展示性字段无治理语义）；`Render`（markdown 分享文本）不含图表。设计 spec：`docs/superpowers/specs/2026-09-09-report-charts-design.md`。
- **控制台图表渲染（纯 SVG 零新依赖）**：`web/src/utils/charts.ts` `normalizeCharts` 二次归一（与 Go 侧同语义，产出判别联合 `ChartSpecVM`，无有效数据的 spec 剔除宁缺毋滥）；`components/charts/` `PieChart`（donut+图例 label/value/百分比+扇区 hover 高亮与 `<title>` 提示，value 降序从 12 点起画）、`LineChart`（多系列+y 轴网格刻度+x 标签抽稀≤6+数据点+hover 最近采样点竖线与提示框）、`ChartBlock` 容器；`PlanReportView` 在结论/影响之后网格排布（深色主题 8 色调色板）。
- **四个专家 prompt 增「数据可视化（可选字段 charts）」节**：io-analysis（各挂载点已用容量 pie / 利用率采样 line）、network-analysis（`/proc/net/dev` 两次采样差值或 `sar -n DEV` 流量 line，4–12 点 / 端口连接数 pie）、memory-analysis（free 内存分布 pie / 可用内存趋势 line）、security-assistant（风险等级/端口分布 pie、失败登录时序 line）。统一铁律：**只画真实采集到的数据严禁编造，无合适图表省略该字段**。
- **mock 默认报告自带图表样例**（磁盘用量 pie + eth0 流量双系列 line），`BQ_LLM_MOCK=1` 演示开箱见图。

### Tests（测试）
- `protocol/report_test.go` 三个用例：pie+line 正常解析；donut/line_chart/字符串数值/单对象 charts 漂移归一；charts 字符串、items 畸形、value 非数、nan 点等畸形只降级不炸报告。
- vitest `charts.test.ts` 七组：数组/对象/垃圾输入兜底、type 归一与推断、键名回退与字符串数值、负值/零/单点系列剔除、降序排列、`fmtNum` 智能小数；`pnpm exec tsc --noEmit` + 全量 vitest 通过；mock 模式起服务浏览器实测饼图/折线图渲染（图例、坐标轴、扇区/波峰形状与数据一致）。

## [Phase③] - 2026-09-09 · P5 概念类 websearch 兜底

### Added（新增）
- **公开资料检索层（`internal/search`）**：`Service` 接口（Search/Result，可插拔）+ 缺省实现 SearXNG 自建实例客户端（GET /search?format=json，零 API key 零调用成本；实例需开启 JSON 输出）；`AsTool()` 包装成 `web_search` 内置工具（与 rag.AsTool 同形态，schema 自动推导）。商业检索后端后续按同接口接入。
- **`platform/websearch` 调研专家（第 20 个 agent）**：kind=llm，只读检索面（无任何主机工具），职责是用 web_search 回答概念/方法论类问题——query 提炼（可中英各一次，≤3 次调用）、交叉判读（两源一致才"主流做法"，单源标注）、来源进 evidence（URL+要点）、检索为空如实告知不编造。权限边：ops-scheduler→platform/websearch（websearch 自身 dispatch_allow 空，无下游）。路由表无需登记——仅由调度器 P5 兜底分支内部直达（与 heal-execute 仅治理边可达同构）。
- **P5 概念类双分支**（scheduler TargetSelf）：配置 `websearch.base_url` → 派发 websearch 调研；未配置 → 保持引导话术如实降级（零环节零 LLM 调用，报告注明未接入与启用方式）。配置项 `conf websearch`（base_url/top_k=5/timeout=10s），etc/config-local.yaml 留模板注释。

### Tests（测试）
- `internal/search`：SearXNG 响应解析/截断、空结果 nil error、HTML 响应报错（提示检查 format=json）、HTTP 500、空 query 拒绝、web_search 工具输出形态；**实弹测试 `live_test.go`**（mcpclient smoke 同模式：`BQ_LIVE_SEARXNG=<base_url>` 门控，缺省 skip）——本地 docker SearXNG 实例实测命中 5 条、字段齐全。
- `scheduler_selfanswer_test.go`：检索未配置→零环节+降级话术；已配置→恰一个 platform/websearch 环节成功（mock 模型下真实检索零调用）。
- `protocol/mcp_test.go`：`UnwrapMCPText` 信封剥离五例（单条/多条取首个非空/非信封/纯文本/全空回原样）。
- e2e 新增 **A27 概念类降级**（3 断言）：概念输入 succeeded + 零环节零派发 + 报告含"未接入公开资料检索"（websearch 缺省关闭路径）。

### Changed（优化）
- **概念类路由对账**：配了 websearch 后 `intent_routed` 事件的 `target` 如实报 `platform/websearch`（原报 `self` 与实际派发环节对不上账）——路由台账与环节树/用量归因一致。
- `unwrapMCPText` 从 scheduler 上移为 `protocol.UnwrapMCPText` 导出（executors/调度器共用 MCP 信封剥离语义），补单测。

### Fixed（修复）
- e2e 独占性缺口：`go run .` 起的演示服务进程名不匹配 `pkill -f "bin/bianque"`，端口占用会让整轮 e2e 打到旧版本服务假失败——`start_bianque` 补 `lsof -ti:8900 | xargs kill` 根治。

## [Phase③] - 2026-09-09 · 专家完整性核查批次（prompt 工具名对齐 + post-verify 升级）

### Fixed（修复）
- **专家 prompt 工具名与 MCP 实际注册名错位**：ask-ops server 实际注册名为无前缀 `get_*`（8 个），但 5 处 prompt/skill 按带前缀或早期名引用——按名调用必失败（真实运行靠 ReAct 上下文自纠，浪费迭代轮次）。修正：`ask-ops.md`（8 个工具名全错，并对齐 `section` 子集参数）、`memory-analysis.md`（`ask-ops_mem_summary`/`ask-ops_top_mem_procs`/`ask-ops_process_list` 均不存在）、`io-analysis.md`、`network-analysis.md`、`security-assistant.md`（引用了未授予的 ask-ops 工具，改为自家 `security_inspection`）、`knowledge-base.md`（`kb_search`→`search_knowledge`，RAGFlow 表述对齐 rag.Local 现状）、共享 `platform-matrix.md`（被 7 个专家 include）、`log-analyzer-diag` skill。注册表/技能库/security-* skill 其余工具名逐一核对无错。
- **post-verify 从 stub 对比升级为步骤级验证 + 前后快照对比 + 负载自动判定**：`VerifyReport`（executors）此前仅判"执行留痕非空"即整体放行（evidence tool 名为 `stub-compare`）。现按方案步骤逐条比对 RealRun 留痕（`cmd=<步骤> exit=<码>` 前缀精确配对，%q 引号形态一致）：任一步骤缺留痕或非零退出即未通过（low 置信+明细），全部 exit=0 才 high 通过；dry-run 链路保留 medium 留痕核验并显式标注未真实执行。真执行链路（Pool 装配时）执行前后各采一次 ask-ops `get_performance_snapshot`（`collectSnapshot`，解 MCP 信封取内层文本，失败不阻塞执行链）：快照以 ask-ops 证据条目透出供人工复核，缺 before 如实标注"无对照"；负载自动判定（限此一维、阈值保守）——处置后 1 分钟 load 较前翻倍且涨幅 >1.0 时置信降 medium + `needs_followup` 跟进提示（只降级不翻转成功判定，可能是服务重启预热等预期副作用）。补 verify_test.go 九个用例。
- **e2e 直达专家全覆盖（A25）**：新增 8 个直达用例覆盖此前无断言的专家——rootcause/perf-tuning/knowledge-base/report-assistant/terminal-assistant/ask-ops/memory-analysis/network-analysis（关键词层确定性路由，输入避开消歧词/硬规则词/上游优先词）。
- **def 过时注释清理**：`security-assistant.yaml`（"Phase① 仅 2 个 skill"→现状 4 skill+11 工具，注明 collect_storage 有意不授予）、`knowledge-base.yaml`（RAGFlow/KB_API_KEY 表述对齐 rag.Local）、`post-verify.yaml`（对齐新验证语义）、executors 包注释（dry-run 一律→双模式）。

## [Phase③] - 2026-09-09 · 控制台可观测性（DeepSeek harness 式：token 消耗 / 思维过程 / 调用关系）

设计定稿与取舍记录见 `docs/superpowers/specs/2026-09-09-console-observability-design.md`。

### Added（新增）
- **LLM 用量全链采集（不改 agentkit）**：`internal/llm/obs.go` 自定义 eino callbacks.Handler——单次 ChatModel 调用取完整 TokenUsage（含 cached/reasoning tokens、finish_reason、request 级耗时），归因（session/step/agent）由 `HandleTask`（会话级）/`Runner.Run`（环节级+轮次计数）经 ctx 注入，无归因调用静默跳过；compose/adk 嵌套包装的杂散 OnEnd（无 RunInfo）跳过——防 token 双计（mock 冒烟实测抓到）。mock 模型附带 chars/4 模拟用量，演示模式 token 面板同样有数据。
- **`llm_usage` 事件**：单次 LLM 调用用量入 bq_event 事件流（agent/model/iteration/prompt/completion/cached/reasoning tokens/duration_ms/finish_reason），走 `pub()` 同步落库→SSE 管道，断线回放天然不丢；`Scheduler.PublishUsage` 先累加会话汇总列再广播（明细以事件流为准）。
- **会话用量汇总列（C2）**：`bq_session` 增 `prompt_tokens/completion_tokens/llm_calls`（GORM AutoMigrate 自动补列），`AddSessionUsage` gorm.Expr 原子自增（并行专家并发累加由行锁串行化）；会话列表/详情 API 同步透出。
- **思维过程轮次化**：`reasoning` 截断 2000→16K 并携带 `iteration`（LLM 轮次，assistant 消息去重计数）；此前被丢弃的 agentrun `text` 事件（中间答复）现以 `text` 事件转发（同带 iteration）；两者词表收编进 eventbus 常量。
- **工具调用配对**：`toolPairer`（单环节 FIFO，按工具名配对）——`tool_call` 发 `call_id`，`tool_result` 带回 `call_id` + `latency_ms`，并行专家场景不再靠相邻顺序错配。
- **调用树透出**：`ListStepsBySession` 补列，`StepView` 新增 `parent_step_id/seq/depth/started_at/finished_at`（DB 早已落库、纯 API 补口；parent=0 表顶层）。
- **控制台三视图**：① SessionHeader token 栏（总 token/调用次数，Tooltip 按 agent 分解；列表页同样显示用量摘要）；② StepNode 执行过程升级为"LLM 轮次"卡片（思考→工具调用/返回+耗时→中间答复，每轮挂 token 小计），store 增量累计 usage 账本（绕开 MAX_EVENTS 事后聚合丢数据）+ 服务端汇总列单调合并；③ 时间线"流式/树形"切换——树形按 parent_step_id 真实拓扑嵌套渲染（buildStepTree，孤儿提升为根）。纯函数（usage/rounds/stepTree）全部 vitest 覆盖（用例 6→20）。
- **成本估算（P2）**：`conf llm.pricing` 单模型定价表（USD/1M tokens，键=模型名精确匹配；etc/config-local.yaml 留模板注释）→ `Scheduler.PublishUsage` 落库时计价（`priceOf`，未配价=0 不阻塞）→ 会话 `cost_usd` 列累加，事件 payload/SessionView/列表摘要同步透出；模型名归因取自 `ModelRouter.ModelName(slug)`（与选链同源——eino `RunInfo.Type` 只给组件类型拿不到模型名），mock 链定名 `mock-model`。控制台 Header/列表/轮次卡在成本>0 时显示 `≈$`（mock 冒烟实测：列累加值与事件流单价求和精确一致）。
- **全局思维流（P2）**：时间线第三视图"思维流"——跨步骤聚合全部 `reasoning`（buildThoughtStream 纯函数：id 升序、骨架 agent_slug 归附、孤儿保留 payload agent），Segmented 按 agent 过滤，卡片带轮次与发生时间。
- **`step_finished` 事件补齐（存量缺口）**：前端词表与 `applyEvent` 早已备好监听、后端却从不发布——环节完成后状态标签/耗时一直停在 running，要等会话结束才收敛。现所有环节终态迁移点（runAgentStep 成败/派发拒绝、诊断与巡检聚合环节、审批环节决策/异常、执行与验证环节、恢复补账）统一经 `pubStepFinished` 发 `{agent, status}`；前端 timeline 收到即置非 running 并补终态（不等 200ms 详情重拉）。e2e 新增 A26：校验 llm_usage 轮次归因、text 事件、step_finished 与环节数一致、会话汇总列与事件数一致。store 直测补齐 applyEvent 路径（前端 vitest 用例 23→27）。
- **专家会诊组升级**：合并观测流按 agent 切分（`groupByAgent`——并行专家 iteration 序列相互独立，先切分再轮次分组才不串轮），各专家独立渲染轮次卡并挂各自的 roundUsage；组头新增墙钟耗时（成员起止包络）与组级 token/成本汇总（成员 digest 求和）。
- **token 栏画像增强**：Tooltip 增缓存命中行（命中 token + 占 prompt 百分比）与"按模型"分解（byModel 维度，多模型链时可见强/快模型各自的用量）；账本扩 `cachedTokens/byModel`（本地累计维度，服务端汇总列 max 合并不覆盖）。附带审查结论：SSE 断线回放的分页经 1s 轮询续排（500 条/批、游标随发射推进），长会话重连不丢帧仅追赶——非 bug，未改。
- **实弹回归通过（mimo-v2.5-pro 真实模式，只读采集会话）**：真模型 thinking 轮次化（iter 1→5 连续，ReAct 多轮全捕获）；tool_call/tool_result 经 call_id 精确配对（含同轮并行双工具声明 t1/t2）+ 真实 latency；llm_usage 真实用量/耗时/finish_reason（tool_calls→stop 轨迹正确）；**提供商侧 prompt 缓存命中真实可见**（cached 3.6k~4.9k，约占 prompt 70-80%——缓存画像面板数据源实锤）；会话汇总列与事件流求和精确一致。附带修复：意图路由的 llm_usage 此前 agent/model 缺归因（落 unknown/组件类型 "OpenAI"）——`Deps.IntentModel` 注入模型名、HandleTask 归因补 `Agent:"intent"`；`priceOf` 未命中定价键时回落最长前缀匹配（模型名带版本后缀场景）。
- **质量门禁收口**：`internal/llm` 新包补 obs 单测 6 用例（杂散 OnEnd 去重、无归因/无用量跳过、ResponseMeta.Usage 兜底、iteration 递增与嵌套 OnStart 不覆盖起点、计数器并发）——覆盖回调链最易回归的判定逻辑，内部覆盖率 63.2%（门槛 58%），`make check` 全绿；`-race` 过 llm/scheduler/runner/service/repo（handler 回调在 LLM 调用 goroutine 上同步做 DB 写）。ThoughtStream 的 agent 过滤在切会话后失效时自动回落"全部"（此前残留旧选择会得到空列表且无选中态）；toolPairer 已知边界显式化（同轮同名工具乱序返回可能互换输出——agentrun 不透传 ToolCallID，根治需动 agentkit）。
- **鉴权模式控制台实时流修复（存量缺陷）**：auth 中间件只认 `Authorization: Bearer` 头，浏览器原生 `EventSource` 无法设置请求头——D-2 开启时控制台 SSE 永远 401 重连、时间线冻结（D2 与控制台同期落地但从未在鉴权下联调）。前端 `useSessionEvents` 改为 fetch 流式读取 SSE（可带 Bearer 头，服务端安全面不动——拒绝 query 传 token 方案，JWT 会进访问日志）；帧解析提为纯函数 `parseSSEFrame`（event:/data: 多行拼接/keepalive 忽略）并实测线缆格式（纯 LF、`\n\n` 分帧、`data: ` 带前导空格）。实测三态：无 token 401 / Bearer 放行正常推流 / 错误 token 401。
- **e2e `--real` 参数落地**：头注释自始声称支持 `--real` 但从未解析参数（无条件 BQ_LLM_MOCK=1）。现真实解析：`--real` 时 unset mock 开关并强制要求 OPENAI_API_KEY（缺失即失败），注释注明文案类断言（如 A18 话术）在真实模式下可能不成立。
- **浏览器端到端实测（Playwright，鉴权模式）**：注入 JWT → 控制台加载 → "SSE 已连接" → 时间线从回放完整渲染（意图路由/步骤状态收敛/专家会诊组组级耗时+用量 13.4k+580 tok/头部 token 栏 14.0k tok · 5 次调用）→ 流式/树形/思维流三视图切换无运行时错误。附带修复：`/favicon.ico` 鉴权 401 浏览器控制台报错——auth 匿名前缀豁免 + 两个 index.html（React 源与回退页）声明空图标（`rel="icon" href="data:,"`）使浏览器不再发起请求，控制台 0 console error。

## [Phase③] - 2026-09-08/09 · 正确性与工程化整改批次

### Fixed（修复）
- **会话双跑竞态**：`Create` 直起编排 goroutine 与 dispatcher 的 created 认领并存，`HandleTask` 内 created→running 条件迁移结果被丢弃（注释声称的兜底实际失效）——同一会话可并发产出两套环节/审批单。现 Create 只落库（输入进 `PendingInput`），dispatcher 唯一拉起，迁移结果必查（零行即退出）。
- **审批身份可伪造（D-2 未真验收）**：decide 的 operator 取自请求体（缺省 `interactive-user`），任何持合法 JWT 者可冒名批准 L4 高危变更。现 auth 中间件自行校验 Bearer JWT（缺 exp 拒），sub 注入上下文，operator 一律取 token 身份；请求体字段废弃。
- **真执行无超时**：120s 请求级超时此前只包 agent 采集面，真执行路径 `toolsForServer` 直取 shell_execute——远端命令挂起即会话协程永久冻结。现统一 `runner.WithTimeout` 包装；附带修复 runner 池未装配时的 nil 解引用 panic 面。
- **全编排链路零 recover**：编排代码 panic 直接杀死进程（正是 running 搁浅的产生源之一）。现 HandleTask 顶层 recover→失败收敛（报告/状态/审计事件落盘，进程存活）。
- **用户取消与进程停机的 ctx 取消不可区分**：`WithCancelCause` + `ErrUserCancelled`——用户取消落 cancelled 终态；停机不落终态，留给恢复循环按搁浅语义收敛（避免停机把会话误标取消/失败）。
- **取消 API 信号/落库次序竞态**：原"先改库再信号"留下"状态已 cancelled 但流程仍在执行"窗口（恰逢审批刚被批准时执行段会照常跑完）；现信号先行，并补 waiting_approval 分支的协作信号。
- **statemachine 接线**：转移表此前生产代码零调用（非法转移照常落库，如 verify 环节 created→succeeded）。现 `repo.TransitionStep` 前置 `MustTransition` 硬守卫；非法转移与审批环节迁移失败一律落 failed 终态；`AwaitDecision` 失败不再发布携带空状态的伪造 decided 事件。
- **SSE 游标双空间**：回放用 bq_event 自增 ID、实时用 bus 内部序号，仅靠启动播种对齐——多副本下必然错位。现事件在发布点同步落库取 bq_event 主键再 `Broadcast`（唯一单调空间，跨重启/跨副本成立）；NewWithSeq 播种机制与 event-writer 订阅者退役；SSE 先订阅后回放补齐窗口缺口 + 1s PG 轮询兜底（跨副本事件可读）。
- **`LastEventAt` PG 方言 bug**：COALESCE 哨兵 `'0000-00-00 00:00:00'` 在 PostgreSQL 非法时间戳——改 `sql.NullTime` 承接 NULL（cluster 模式恢复扫描此前会直接报错）。
- **scriptvalidate python 通道整体不可用**：wrapper 推断 `"py"` 而 validate.py 只认 `"python"`——所有 python 脚本落 unsupported 分支 fail。已改齐；危险命令扫描同步收紧（旗标换序 -fr/--recursive、引号目标、关键系统子目录、任意来源管道进 shell 此前均可绕过）。
- **e2e 脚本 `'\$.tool'` 转义**使 SQL JSON 路径失配、零执行断言空转；DONE_CHECKLIST"A1-A8 经脚本执行"与脚本实际用例集漂移——均修正。
- `-mint` 参数要求固定在 os.Args[1]，改为位置无关扫描；llm mock 全局变量加锁；`randChars` 模偏差（拒绝采样）；`joinArgs` 单引号转义；`/consolefoo` 前缀碰撞放行；auth 匿名前缀精确匹配。

### Added（新增）
- **多发行版支持（Ubuntu/CentOS/麒麟 服务器与桌面/openEuler 等）**：`prompt_includes` 机制（defs yaml 声明共享 prompt 段拼于主 prompt 后，资产缺失/非 llm 误用启动失败）+ `prompts/shared/platform-matrix.md` 平台画像（os-release 识别表、按平台族选包管理/防火墙、按 SELinux/KYSEC/AppArmor 分模块判基线、未知发行版 ID_LIKE 兜底）；凡对目标主机操作的 LLM 环节（7 采集/判读 + heal-plan/rootcause/log/network 4 诊断与方案）全部注入；kyaiops-tools `get_system_inventory` 同步新增结构化 `platform` 字段（os-release 解析：distro_id/pretty_name/version/variant/family），agent 免自查直接采用；4 个安全技能定位与 KYSEC 节条件化泛化；灾难黑名单补 Debian 系包灾难（apt/apt-get remove|purge、dpkg -r/-P、rpm -e 关键包）与防火墙失防（iptables -F/nft flush ruleset/ufw disable|reset）；品牌层与文档去麒麟专用（UI 标题「扁鹊 · Linux 智能运维」）。
- **会话取消 API**：`POST /api/v1/sessions/:id/cancel`（IDL→hz 生成）——created/waiting_approval 直接 cancelled（审批单同步取消、审计事件齐全），running 协作式中止编排（cluster 他副本编排中 409）；cancelled 为可续跑终态（InjectInput 放行）。前端同步 cancelled 状态词表。
- **running 搁浅恢复**：`RecoverInterrupted` 周期扫描——running 会话事件静默超 10min（owner 空/本副本）按 deny by default 收敛 failed（不自动重跑，报告写明续跑路径）；会话终结（报告+状态）单事务化（`FinalizeSession`）。
- **输入校验**：`input` ≤ 8000 字节、`entry` ∈ incident|patrol|query、`host` 主机名/IP 字符集白名单（此前超大请求体直落 PendingInput 文本列、host 未约束即下发 MCP 工具参数）。
- **工程门禁**：`.golangci.yml`（errcheck/govet/staticcheck/ineffassign/misspell）+ `make lint`（清零）；`make cover-gate` 覆盖率阈值门禁（internal ≥58%，现 60.2%）并聚合进 `make check`；Gitea Actions CI（`.gitea/workflows/ci.yml`）；前端 vitest（buildTimeline 6 用例）；e2e 新增 A21 错误路径 / A22 取消 / A23 取消续跑 / A24 鉴权（`-env auth` 配置）用例与 EXIT trap 进程回收。
- **可观测补口**：事件总线慢订阅丢弃计数暴露为 `bianque_eventbus_dropped_total`（此前 Dropped() 无消费点）；事件落库失败响亮告警并放弃广播（宁少一帧不伪造游标 ID）。
- **密钥治理**：`BQ_APPROVAL_SECRET` / `BQ_PG_DSN` / `BQ_JWT_SECRET` / `BQ_NATS_URL` 环境覆盖（优先于 yaml）；仓库示例 approval.secret 启动告警；ekit 本地 replace 撤除（v0.27.2 版本化）。

## [Phase③] - 2026-09（进行中）

### Added（新增）
- **API 层 hz 全量生成**：手写 `internal/handlers` 退役，IDL 一键生成 `biz/` 三层——`make idl-gen`（hz update）产出 `biz/model`（视图/请求类型）与 `biz/router`（路由接线），handler 方法体手写填肉（增量追加、不覆盖已有方法体），统一响应信封与依赖注入在手写 `common.go`/`views.go`；契约漂移测试随迁 `biz/handler/handlers`（IDL 注解路由 ↔ 运行时注册路由双向比对）。
- **IDL 契约回填**：`StepView` 增 `report`（本步 protocol.Report JSON 串）；`ApprovalView` 增控制台审批卡片消费面 7 字段（session_id / llm_risk_assessment / plan_report / expires_at / l4_first_at / decided_by / decided_at）；SSE 回放游标 `?after=<event_id>` 入契约（GetSessionEventsReq.after）。
- **执行过程可观测增强**：agent 运行新增 `reasoning` 事件（思考流，截断 2000）；`tool_call` 携带完整参数（截断 200→500）、`tool_result` 截断 200→2000。
- **集群底座（C1/C2）**：PostgreSQL 主存储 + worker 选主（拉起语义）+ 会话认领 + 故障转移实弹；NATS 事件外发（subject 按会话分区，事件 ID 单调）。
- **Web 控制台（D1）**：React18 + antd5（`web/`，pnpm 构建）；会话列表 / 环节树 / SSE 实时进度（历史回放含 payload，刷新可恢复审批卡片）/ 审批卡片（L4 短语框）/ 报告渲染 / 多轮续跑 / 决策深链 `/console#approval=<id>`；`embedded_console` 构建标签嵌入二进制，缺省构建回退单文件页。
- **鉴权（D2）**：JWT（HS256）强制模式 + `bianque -mint <user>` dev 签发；`/console` `/assets` `/health` `/ping` `/metrics` 匿名放行。
- **审批通知（N1）**：IM 卡片推送四通道（wecom/dingtalk/feishu/raw，octopus 网关走 raw）+ 决策回链 + 决策/超时结果卡。
- **快速通道（N2）**：低风险审批短超时档（`approval.fast_track`，缺省关；只改超时档，deny by default 不变）。
- **知识飞轮（K1）**：会话 succeeded 自动归档 `knowledge/cases/<case_id>.md` + rag.Rescan 增量索引（cases/ 运行时数据不入库）。
- **可观测（E2）**：`/metrics` Prometheus 端点（会话/审批/LLM tokens 指标，事件订阅 + obsx OnUsage 驱动，引擎零侵入）；`internal/logredact` 日志脱敏（URL 内嵌凭据 / 键值对 / Bearer）。
- **执行面灰度（E1 ②③④⑤）**：file/package/config/system_manager 四工具治理就绪——治理评审文档 ×4 + ScreenSteps 灾难黑名单（挪 /etc、卸关键包、覆写 fstab/sudoers/sshd_config、mask 关键服务、删/锁 root、crontab -r 等）。
- **审批中断恢复**：`scheduler.RecoverApproved` 15s 周期扫描 waiting_approval 搁浅会话——approved 未核销重入执行尾段；expired/cancelled/rejected 按 deny by default 收敛 failed；30s 宽限 + 条件迁移保证多副本安全。
- **专家真实化**：memory/io/network 三专家由 stub 占位换绑真实 LLM（ask-ops 只读采集面 + 领域 prompt，含非 root 采集受限判读口径）。
- **IDL 契约**：`idl/bianque.thrift` 唯一路由事实源 + 契约漂移测试（注解路由双向一致）。

### Fixed（修复）
- SSE 事件序号跨重启从 0 重计：进程重启后旧 `after` 游标会吞掉全部实时事件；bus 序号改以 bq_event 自增水位播种（`eventbus.NewWithSeq`）。
- shell_execute"假成功"口子（实弹教训）：远端不可达时执行器仍返回文本（success=false, HOST_UNREACHABLE），不解析结构化结果会被记成执行成功、会话假成功收敛——现以 success/exit_code 结构化契约为准，解析不出（无 success 键）或失败结果一律按失败收口（宁可误报失败，不做假成功）。
- `SetSessionFinalReport` 顺带硬写 `status='succeeded'` 的存量 bug——所有"失败报告"路径（含 HandleTask 错误尾段）把失败会话标成 succeeded；改为只写报告，终态一律显式迁移。
- SSE 历史回放缺 payload（刷新后审批卡片丢失）；审批视图补 `l4_first_at`/`session_id`。
- 灾难黑名单 `mv /etc` 规则收紧为源/目标皆拦（原规则漏拦 `mv /etc /tmp`）。
- e2e 脚本 `start_bianque` 调试期 `return 0` 短路导致只杀不启，恢复自建自启。
- plan steps 执行契约（实弹）：heal-plan 输出"行动指南 JSON"当步骤 → 协议 Validate critical 拦截 + RealRun 执行前 fail-fast（杜绝指南文本 exit=0 假成功）+ heal-plan prompt 明确步骤形态。
- 协议容错补口（实弹）：decision 自造枚举归一（hold/none 等同义词→空）；字符串感知的结构位全角标点修复；对象形态字符串字段（redirect:{"to","reason"}）扁平化。

### Changed（变更）
- **Web 控制台重构落地**（蓝图 [`docs/FRONTEND_DESIGN.md`](docs/FRONTEND_DESIGN.md)）：App.tsx 479→117 行纯布局壳；zustand 单 store（`applyEvent` 唯一"事件→状态"翻译器，取代 useEffect 编排，唯一新增依赖）；`buildTimeline` 纯函数；api / components（layout·session·timeline·shared）/ hooks / types / utils 分层；SSE 断线按 after 游标指数退避手动重连（1s→8s 封顶，不依赖 EventSource 原生重连）；plan_report / llm_risk_assessment JSON 串结构化解析渲染。
- 错误语义统一 ekit BizError：repo/service 层 `ErrNotFound`/`ErrConflict` 哨兵改 `NewNotFoundError`/`NewBadRequestError`/`NewConflictError`，中间件按 HTTPCode 直接落 404/400/409。
- `/metrics` 指标统一注册 ekit metrics.Registry（与中间件 HTTP 指标同源），端点由 ekit hertz/metrics 暴露（main 撤自装配 expfmt）。
- 列表接口瘦身：会话列表摘要投影（session_id/case_id/status/title 4 列）、环节列表仅取展示列，final_report / report_json 等大字段不再拖列表接口。
- hz 绑定要求 POST 显式 `Content-Type: application/json`（e2e 脚本与 README 示例已补）。
- 前端依赖统一 pnpm（`make console-build`）；npm 在代理环境不可用。
- `make release-standalone` / `build-console` 内嵌控制台；`mock` 目标移除（e2e 脚本即 mock 验收）。

## [Phase②] - 2026-09 初

7 agent 全拓扑平移（19 节点）、真执行治理链（审批→核销→RealRun→post-verify）、L4 双确认 + HMAC 凭据、
风险评估 agent、巡检入口、A1-A16 一键验收 13/13、知识检索去 RAGFlow 化（自研 rag.Local）、
obsx 追踪贯穿。详见 `docs/PHASE2_PLAN.md` 与 git 历史（48d6940 收官）。

## [Phase①] - 2026-09 上旬

双模式骨架（standalone SQLite 零依赖 / cluster 契约先行）、治理闸门语义移植（kyaiops-filter.js）、
统一报告协议（宽容解析 + 严格白名单）、事件单源双写（bq_event + SSE）、A1-A8 端到端。
详见 `docs/PHASE1_PLAN.md`（v1.3）与 git 历史。

## [Phase③] - 2026-09-20 · 批次二十八：后端全面整合·第二轮（骨架下沉 + 假复用修正 + 环节状态收口）

批次二十七单源锚点之上的深化，纯重构行为保持，spec 见
`docs/superpowers/specs/2026-09-20-backend-integration-round2-design.md`。

### Changed
- MCP 信封解析骨架下沉 `protocol.EnvelopeCandidates`：三处 JSON 解析器
  （credential unwrapMCPJSON / host parseProbeResult / executors parseShellResult）
  共享信封提取骨架，各自的契约谓词与候选顺序（信封优先 vs 裸串优先）留在调用方——
  候选序列逐字节等价；`UnwrapMCPText` 改建于同一骨架。
- service 侧 MCP 直调骨架 `invokeMCPTool`：host Probe / credential 连通性测试共用
  （取工具→空判→断言→调用+计时），opLabel 保留「探测/测试」两套既有文案。
- scheduler 侧 `startChainStep`：链 tool/execute 节点建行+启动收敛（createErr/startErr
  分开返回，降级/致命口径由调用方定夺）；审批闸门三段迁移经评估**否决硬合**——
  plan 严格（竞态 0 行也失败）与 chain 宽松口径是真实语义分叉，spec §2 有案。
- 巡检/健康检查 analyzer 双路统一：`runSysprobeAnalyzers` 采集骨架 +
  `groupFindingsByDomain` + `explainInvolvedDomains`（解释约束两路同源）；healthcheck
  匿名 findings struct 统一为 `patrolFinding`。
- 假复用改真复用：`ExpertSvc.Resync` = `swapPlugLocked`（三连合一）；
  `validateSpec` 前半改调 `validateSessionInput`（entry 文案此前漏列 chain，与白名单
  实际规则不符——文案修正）。
- 环节状态收口：statemachine StepStatus 常量改无类型（单一事实源），scheduler 侧以
  `stepXxx` 别名消费，TransitionStep/pubStepFinished/建行 Status 裸字面量缺口关闭；
  approvalToStep 补上审批 cancelled 态判据。
- alert `settleAlert`：占坑行回填+留痕三处（webhook/链会话/风暴合并）合一；
  runApp 抽 `setupCredentialPlane`/`setupDomainPacks`/`setupMCPPool` 三段装配。

### Verification
- go vet / golangci-lint 0 issues；单测全绿；e2e 352/352 PASS（BQ_E2E_PORT=8933 隔离）。

## [Phase③] - 2026-09-19 · 批次二十七：后端高内聚低耦合收敛（事件单源 + 装配去重 + 样板收敛）

背景：用户指令「后端布局混乱、复用度低，深度优化」。全量只读审计出 19 组重复后按
收益/风险比选型，纯重构（行为保持），spec 见
`docs/superpowers/specs/2026-09-19-backend-cohesion-refactor-design.md`。

### Changed
- 事件发布单源：service 侧「脱敏→落库 bq_event 拿游标 ID→广播」三步曲 10 份手写拷贝
  收敛为 `publishEvent` 唯一出口（systevent.go），各 svc emit 退化为薄委托；**顺带修复
  automation/chain 审计漏 logredact 脱敏、且用请求 ctx（取消连坐丢审计）两处语义分叉**。
- 审批收敛：decision 校验/过期 deny 红线/token 签发/「停定时器→重读→事件+推送→唤醒」
  收尾四连分别抽 `validateDecision`/`rejectExpired`/`mintTokenHash`/`settle`，
  Decide/DecideSystem/CancelPending/expireOne 四路径共用。
- scheduler 编排样板收敛（flows_helpers.go）：symptom 拼接 12 处、调度引导话术 4 份、
  合议否决留痕 2 份（含被复制的修复注释——漂移隐患本体）、终局组装 2 份、收尾三连 3 份、
  并行扇出 2 份、四流顶部建步 4 份、取消收敛 3 份（finalizeCancelled）、ErrSteered
  内联收尾改调既有 finalizeSteered；flows.go 私有 unwrapMCPText 删除改用
  protocol.UnwrapMCPText 规范版。
- 状态与机器身份单源（model/status.go）：会话状态 7 常量、审批状态 5 常量替换
  scheduler/service/repo 全部比较与迁移位点；`alerts:`/`automation:` 前缀与
  IsMachineCreator 双份函数合一（前缀字面量此前散布 8 处）。
- main.go 1112 行拆三文件：main.go（入口/flag/种子合并）/run.go（装配主流程）/
  background.go（后台任务）；boot 与 reload-rebuild 双 Runner/IntentRouter 构造链收敛为
  buildRunner/buildIntentRouter 唯一出口；11 份 ticker/Subscribe 循环收敛为
  loopTicker/consumeBus(WithTicker)；通知器 4 份构造合一（无状态单实例）。
- handler 样板收敛（bianque_api.go，不拆文件守 hz 约定）：operator 匿名回退 14 处 →
  operatorOf；Bind+400 39 处 → bindReq；run_at/AuditItemView 逐字双胞胎合一；
  thrift list nil→[] 归一 25 处 → nonNil[T] 泛型。
- service 小件：技能写回骨架 writeSkill（SetSkillContent/SetSkillMode 25 行逐字同）、
  slicesContains/containsStr 孪生合一、randHex/randToken/randChars 三份归 random.go。
- repo：自动化锚点 CAS 事务骨架 withAutomationAnchor（Advance/Complete 孪生 20 行合一）。

### 明确不做（收敛否决记录）
- intent.go 词表扫描七连（各层判据有意差异）、MCP JSON 解包三变体（信封优先序与契约
  谓词各不相同）、handler 文件拆分（hz 约定）、boot 与 expert_svc toggle→map 跨包重复
  （装配顺序倒置风险>收益）。

### Verification
- go vet / golangci-lint 0 issues；单测全绿；e2e 352/352 PASS（BQ_E2E_PORT=8933 隔离）。

## [Phase④] - 2026-10-25 · 批次四百三十八 · 用户 / 权限 / 服务插件三面的企业级收口

### Fixed
- ⭐ **权限矩阵此前是「装饰性单源」**（`internal/auth/rbac.go`）：8 条能力词在生产代码
  **零消费**（只有单测引用它），真实执行面是另外三套并行机制（`requireAdmin` /
  `requireLogin` 的角色字面量比较 + `viewerWriteBlocked` 的硬编码档位闸）⇒ 文件头
  承诺的「安全评审对照本表即可穷举角色能力」**此前是假的**——表与执行面之间没有任何
  连线（新增能力词零效果、端点挪档表不变）＝**死条文**的典型形态。
  ⇒ **接上执行体**：`requireAdmin` / `requireLogin` / `Viewer.Admin()` /
  `Viewer.LoggedIn()` / `viewerWriteBlocked` 全部改为**矩阵派生**；新增域级守卫
  `requirePerm` 把 23 个管理面端点按域接到精确能力词（用户面/插件面/凭证管辖面/
  设置面/审计面）。只读档的判定由矩阵**推导**（能力集不含任何写类权限 ⇒ 写面全禁），
  不再硬编码 `role == viewer`。
- ⭐ **账号停用此前是「不可达的能力」**（镜像形态）：`bq_user.disabled_at` 列存在、
  登录面**强制执行**、名册过滤停用账号、`SetRole` 的降级守卫还按「未停用 admin」计数，
  但**全仓无任何写 `disabled_at` 的路径** ⇒ 停用只能看不能做。
  ⇒ 新增 `POST /api/v1/users/:username/enabled` + `UserSvc.SetEnabled`（admin 面，
  守卫链：不可停用自己 / 最后一个未停用 admin 不可停用）；**存量 token 即刻作废**
  （不等 JWT TTL 12h——角色对账收敛成新档 `auth.RoleDisabled`，矩阵里无任何能力，
  中间件 401）。⚠️ 不让停用账号收敛成 `anonymous`：anonymous 是公开档（可匿名建会话），
  收敛成它等于「身份被抹掉但通行还在」。
- ⭐ **角色对账缓存键缺陷**（本轮挖出）：缓存此前按**用户名单键** ⇒ 缓存命中**跳过全部
  规则** ⇒ 同一账号的「浏览器登录 token（claim=admin）」与「分享 / CLI token
  （claim=anonymous）」共用一条缓存 ⇒ **DB 角色被用来把匿名 claim 往上抬**（恰是
  2026-10-23 安全评测那条「claim 说匿名 ⇒ 终态匿名」要防的形态）⇒ 改为两级键
  （用户名 → claimRole → 条目）。
- ⭐ **插件历史版本无限堆积**（磁盘泄漏）：每次升级/卸载把旧版移入 `experts/_trash/`，
  全仓**无任何清理路径** ⇒ 每次升级留一份完整包（领域包可达数十 MB）⇒ 新增
  `GCTrash`（启动时清一次，`plugin.trash_retention_days` 可调，缺省 7 天，负数=永保留）。
- ⭐ **插件升级无回退面**：旧版躺在 `_trash/` 里但没有任何入口能装回去 ⇒ 装到坏包只能
  手工搬目录 ⇒ 新增 `POST /api/v1/plugins/:name/rollback`（当前版本亦退场 ⇒ 回滚可再
  回滚；校验矩阵不过即双向还原）。
- ⭐ **`hz update` 会静默删掉手写路由**（`/api/v1/overview/activity`，SSE，刻意不进
  IDL）：生成器只认 IDL 声明 ⇒ 该路由行被删；而既有契约门禁对这条**无牙**（例外清单只
  豁免孤儿报错、**不要求**例外路由真在注册表里 ⇒ 路由被删时门禁一声不吭）⇒ 补
  `TestHandWrittenRoutesRegistered`：例外清单每条**必须真在注册表里**。

### Added
- **门禁 `rbac-check`**（`internal/tooling/rbaccheck`，已进 `ci-verify`）：五条判据——
  无装饰权限（声明处与测试都**不算**消费点）、矩阵单调、角色词表闭合、无「无人持有的
  能力词」、**handler 层禁裸全局角色比较**。真相源纪律：矩阵语义**直接消费
  `internal/auth` 包**（不自造副本——自造 = 第二个事实源 = 漂移）。
- **供应链完整性校验**：安装/升级可携带 `expected_fingerprint`（pack.yaml sha256），
  不符即拒 ⇒ 完整性从事后「看」变成事前「卡」（此前登记 fingerprint 只写不校 = 纯 TOFU）。
- **账号启停前端入口**：用户管理页加「状态」列（正常/已停用）、「最近登录」列、
  停用 / 恢复启用按钮（停用走二次确认）。
- **插件回滚前端入口**：插件卡片「…」菜单加「回滚到上一版本」+ 指纹短哈希展示。

### Changed
- **能力矩阵按现实订正三处「注释与实现分家」**：`PermTeamManage` 旧注释写 admin 独占而
  实现是 `requireLogin`（登录档即可建团）⇒ 按现实登记 admin|user（**零行为变更**）；
  `anonymous` 旧注释写「空集」而实现是「匿名可建会话」（isolation 产品语义）⇒ 按事实
  登记 `session.write`——**矩阵要陈述事实**；凭证「自建」与「管辖他人凭证」**拆成两条**
  （合并会让「user 可写凭证」被读成「user 可管他人凭证」）。
- **名册分面**：同一个名册端点服务两个**需求相反**的消费面——账号生命周期管理台要
  **看得见**停用账号（否则无从恢复），团队加成员选择器**不该**列出停用账号（不能把
  停用账号加进团队）⇒ 显式开关 `include_disabled`（缺省 = 只回未停用，**既有语义不变**），
  服务层分 `List` / `ListAll`。
- 配置文件新增 `plugin.trash_retention_days`（`docs/CONFIG_REFERENCE.md` 已同步）。

### Verification
- 反向验证三组真仓实弹：注入装饰权限 + 裸角色比较 ⇒ 门禁精准红在两处；角色对账缓存
  退回单键 ⇒ 「匿名 claim 不得被缓存升格」红；还原全部复绿。
- 门禁：架构门禁（policy 先登记 `tooling → auth` 依赖方向）、fmt、vet、`rbac-check`、
  ci-gate-parity（22 道）、makefile-refs、config-check、config-ref、前端 vitest
  743 条 + eslint 0 error。
- ⚠️ `internal/agents` 两条红来自**另一会话未提交的在途改动**（`changes.go` /
  `changes_test.go`），已用干净 worktree 实证 HEAD 036de9cb 上该包全绿 ⇒ 与本轮无关，
  不动他人领地。

## [Phase④] - 2026-10-25 · 批次四百四十 · 权限矩阵覆盖补齐到全表面 + 伞例外清单门禁

### Changed
- ⭐ **权限矩阵覆盖补齐到全表面**（承接批次四百三十八）：上轮只接了 23 个管理面端点，
  剩下 30 个仍走**伞判定**（`requireAdmin` ⇒ `PermAdminManage`）⇒「谁能改技能库 /
  谁能改 MCP 启停 / 谁能读诊断包 / 谁能跑评测」仍塌缩成一句「admin 能」——
  文件头那句「安全评审对照本表即可穷举角色能力」未完全兑现。
  ⇒ 新增 **13 条域能力词**（读 5 + 变更 8），全部 admin 专属（**零行为变更**）：
  `expert.manage` / `skill.manage` / `mcp.manage` / `memory.manage` / `eval.manage` /
  `loopback.manage` / `credential.oauth` / `probe.execute` / `settings.read` /
  `feedback.read` / `webhook.read` / `team.read` / `diagnostics.read`。
  分域不是为了下放（今天全 admin 专属），而是让「将来可下放单域」**只改矩阵一处、
  不改 handler**。
- ⭐ **两条分词判据**：① `probe.execute` 单独成词——探针**对真实系统产生动作**
  （批次一百六十的安全评测据此把「试调」提到 admin 面）⇒ 与「读」不同级，混进读面词
  等于把实调面降级；② `credential.oauth` 与 `credential.manage` 分开——授权发起=
  **对外发起一次第三方授权流**（产出在途授权 URL），与「改删启停凭证条目」不同性质。
- **一键诊断包没有留在伞下**：它虽是跨域聚合，但**产物是单一物件** ⇒ 该有自己的词
  （`diagnostics.read`）——判据是「有没有单一域词可表」，不是「跨不跨域」。

### Added
- **门禁判据 6：管理面伞的例外清单**（双向，`internal/tooling/rbaccheck`，已进
  `ci-verify`）：**方向一**用伞但**未登记理由** ⇒ 红（新增端点不得无声地用伞 ⇒
  覆盖率单调递增、不可倒退）；**方向二**登记了但**代码里已不存在** ⇒ 红（清单不
  腐化成永不报警的活规则）。端点级粒度到位后，伞只剩一个天然跨域用例
  （`ReloadExperts`＝全量重载跨专家/技能/MCP 三域，无单一域词可表）。
- **矩阵侧判据**：「域能力今天 admin 专属」逐词钉住 13 条域能力词——将来若要下放某域
  给 user 档，由该判据显式放行。

### Fixed
- ⭐ **并发会话遗留的一条真红仓级门禁**：`internal/tooling/archcheck` 的
  `TestUpstreamRunClean` 红——并发会话提交 `c0fd7434`（jx 数值解析收编
  `oekit/pkg/convert`）引入跨仓依赖，却**未在 policy 登记 `ext:` 前缀** ⇒ 上游
  harness 判据（与宿主同一份 policy、同一套判据面）判「未登记的外部包面」⇒ 补
  `e2etool` 模块的 `ext:github.com/oekit` 登记。⇒ **纪律：收编上游原语（哪怕只是
  一个数值解析）也是一条新的依赖方向，先改 policy 再写代码。**
- **「加能力词」与「接线」必须同批完成**：扩词表后第一次跑门禁即红
  （`diagnostics.read` 无消费点——诊断包当时还留在伞上）⇒ 「无装饰权限」判据当场
  抓住「新增词却没接线」，而不是等评审时才发现矩阵里有一条永远不生效的词。

### Verification
- 真仓反向验证：① 注入一个用伞但未登记的管理面端点 ⇒ 门禁红在**精确位置**并点名
  该端点；② 撤掉登记 ⇒ 同样变红；③ 还原复绿。
- 门禁：rbac-check（24 条能力词全部有生产消费点）、架构门禁 + 上游契约测试、fmt、
  vet、ci-gate-parity（22 道）、台账段号（§8.1..§8.84 连续）、config-ref。

## [Phase④] - 2026-10-25 · 批次四百四十一 · 收编并发会话遗留在途的 4 个安全修复 + 补完两处未同步的判据

### Fixed
- ⭐ **收编 4 个安全修复**（2026-10-23 安全评测 P1；实现已在仓内、只差提交）：
  - **凭证暂存**：`type:*` 展开**只取全局档**——此前把个人档/团队档实例也展开进
    **平台级** MCP server 的配置 ⇒ 任意用户的凭证被平台代打、响应回灌模型。
  - **企微通道**：错误文案**源头**抹 `corpsecret`——`url.Error` 只遮蔽 URL userinfo 里的
    密码、**不遮蔽 query**，而该文案经 `im_channel_svc` 的 detail **回显进 API 响应**；
    协议侧无法把 secret 移出 query（企微 gettoken 的官方形态就是 query）⇒ 只能在
    文案源头抹。
  - **服务侧事件出口**：补**键名面**脱敏——此前只有值模式一层（`logredact.RedactValue`
    对 map 只递归**值**、**不看键名**）⇒ 裸值 `{"password":"…"}` 明文落库 + 广播；
    引擎侧出口、审计链、webhook 快照都有这一层，**只有服务侧漏了** ⇒ 补齐
    （规则单源在 `internal/redact`）。
  - **变更块渲染**：参数值过**值级白名单**，拦在**代入模板前**⇒ 值里塞
    `; curl … | bash` 渲染后就是一条真命令（黑名单与审批面都拦不住——它已在模板里），
    模板怎么写都逃不掉。
- ⭐ **补完真正未完的那半截**：`internal/agents` 两条既有判据红——**实现改了口径、判据
  没跟**（值级白名单把 `>` / `$` 在代入前就拒，而两条用例的夹具值恰好撞上；后者还断言
  旧的结构级文案）。⇒ **不放宽策略**（那会把刚补上的注入面又打开），按新口径修判据：
  夹具改中性值（并写明「为什么不能带元字符」），`TestChangeRenderValidation` 改为
  **同时覆盖两道**——值里带 `$(` ⇒ 值级拒；**模板自身**带反引号 ⇒ 结构级拒
  （第二道仍必须活着：值级白名单不拦模板文本里的反引号，否则「包作者写了危险模板」
  这一支会静默失守）。
- **清掉前端死代码** `web/src/hooks/useMediaQuery.ts`：零引用（设计演进到「窄屏默认
  收起」后成死代码），且断点 **1180** 与 `chatRail.ts` 的 **1200**、CSS 的 **992**
  三处不一致 ⇒ 留一个没人用、口径还不同的常量 = 给下一个人留一个会用错的数。

### Added
- **会话历史栏窄视口默认收起**（前端收编面）：`resolveChatRailDefaultOpen`（显式偏好
  优先，无偏好时视口 ≥1200px 才默认展开）+ 动作区 `flex-wrap` 防溢出 + 技能表列宽
  下限（`scroll={{x:1240}}`，长技能名的省略号落在块级子元素上——`.ant-btn` 是
  inline-flex，`text-overflow` 直接挂按钮不生效）。

### Verification
- 判据：变更块 3 条（值级白名单用例 + 两条既有判据按新口径修订）、前端 8 条
  （`chatRail.test.ts` 5 + `SkillsView.test.tsx` 3）。
- 门禁：全量 `go test ./...`（`internal/agents` 修复后转绿）、前端 vitest 98 文件
  743 用例、eslint 0 error、tsc 通过、台账段号（§8.1..§8.85 连续）。

## [Phase④] - 2026-10-25 · 批次四百四十二 · 队内角色面可审计 + 插件依赖校验 + 账号目录与口令策略

### Added
- ⭐ **门禁判据 7：队内角色判定面的登记（双向）**——全局能力矩阵只管**全局档**，
  **队内角色**（owner|admin/member）的判定单源在 `service.TeamSvc`，两层**正交**；
  但正交**不等于可审计**：队内判定点散落 handler 各处（实测 12 处，其中 10 处是内联
  归属判定）且**无任何门禁** ⇒ 新增队作用域端点时漏挂归属判定（漏挂 = 越权读写他人队
  资源）无人拦。⇒ `TeamJudgmentRegistry` 登记每个判定点（理由必填）：**未登记即红**
  （第二套权限面不得无声 sprawl）、**登记项已不存在即红**（表不腐化成永不报警的活
  规则）。**真仓反向验证**：注入未登记的队内判定点 ⇒ 门禁红在精确位置并点名该函数。
- ⭐ **插件装包/升级的环境前提校验**（`depends_on`）：新增 `DependencyChecker` 注入
  缝（判定面在**装配根**注入⇒插件服务不直接引技能库/MCP 配置，依赖方向不破），
  `Install`/`Upgrade` 在**暂存后、激活前**判定：前提未满足即拒并**说清缺什么**；
  `allow_missing_deps=true` 强制装（前端勾选框明示「缺依赖时装上去是半残包，运行时才
  暴露」）。
- **账号目录服务端分页 + 关键字过滤**：`ListUsersReq` 增 `keyword`/`page`/`page_size`
  （缺省首页 50、**上限 200**）；`ListUsersView` 增 `total`（否则前端算不出总页数）。

### Fixed
- ⭐ **插件依赖此前只列不判**（仓内只有展示面）：包声明 `depends_on` 但装时不核 ⇒ 装
  上去的是「专家链断、工具不可用」的**半残包**，用户要等**运行期**才看得出来。
- ⭐ **账号目录此前一次性全量返回**⇒万级账号在内存（DB 取全量 + JSON 序列化）、
  传输、渲染三处都撑不住。⇒ 服务端分页 + 关键字过滤；LIKE 通配符**按字面匹配**
  （复用 `repo/like.go` 的 `escapeLike` 单源——否则搜 "%" 命中全部账号，分页的意义被
  绕掉）。
- ⚠️ **连带面**：团队加成员选择器也吃这个端点 ⇒ 分页后只剩首屏 50 人 ⇒ 选择器的搜索
  **必须改成服务端的**（`filterOption={false}` + `onSearch` 回查），否则「搜不在本页
  的账号」永远搜不到。
- ⭐ **口令校验此前在注册与改密两处各写死 6 位**（两个数、两套口径）⇒ 改密比注册宽松
  ⇒ 两条路径漂移。⇒ 统一走 `validatePassword`（读 conf `auth.password_policy`）：
  长度 ≥ min（缺省 8 可配）/ ≤ max（缺省 64 可配，**硬封顶 72 字节**）/ 口令不得包含
  用户名。⭐ **72 字节封顶的根据是 bcrypt 语义**（bcrypt 只校验口令**前 72 字节**）⇒
  超长口令会让「两个不同的口令等价」⇒ 必须显式拒，而不是让用户以为「更长的更安全」。
  策略只作用于**新口令**（注册/改密），**存量口令不受影响**（登录不重校验）⇒ 不把既有
  账号一次性锁死。

### Verification
- 判据：队内判定登记 1 条（门禁，含反向验证）+ 插件依赖 4 条（缺前提即拒且不落盘 /
  强装放行 / 判定面缺席放行 / 前提满足不误伤）+ 账号目录 2 条（分页 + 搜索 + 停用面 +
  通配符字面 + 上限钳制 / 仓储层直调）+ 口令策略 1 条。
- 门禁：全量 `go test ./...` **零失败**；rbac-check（24 条能力词全部有生产消费点 +
  判据 6/7 双向）、架构 + 上游契约测试、fmt、vet、ci-gate-parity（22 道）、config-ref
  /config-check、台账段号（§8.1..§8.86 连续）；前端 vitest 98 文件 743 用例、eslint
  0 error、tsc 通过；e2e 脚本 `bash -n` 通过。
- ⚠️ **未跑 e2e 全量**：本轮改了 e2e 注册口令夹具与 auth 行为面，e2e 需独占端口且并发
  会话同时在本仓活动 ⇒ 留给发版前的独立窗口跑，勿与并发会话互踩端口。

## [Phase④] - 2026-10-25 · 批次四百四十三 · 令牌全量吊销 + 包级工具授权面 + 初始口令强制改密

### Added
- ⭐ **令牌代次（epoch）全量吊销面**（用户面）：用户行带 `token_epoch`，**签发**写进
  JWT claim、**鉴权**与 DB 行对账 ⇒ 不匹配即作废。递增时机=**改密 / 停用 / 恢复启用**
  三个安全事件 ⇒ 该账号**所有**存量 token 一次性作废（不等 JWT TTL 12h；企业标准：
  改密后其它设备须重新登录）。
- ⭐ **包级工具授权面**（插件面·供应链透明）：`ToolSurface` 从当前快照汇总「这个包
  整体放开了什么」——server 清单 + 授权条目数 + 具体工具 + **变更面（破坏性）工具**；
  三个去处：插件管理视图、安装/升级**审计留痕**（事后可查「装它那一刻放开了什么」）、
  以及未来「破坏性授权需显式确认」闸门的判定面（已就位）。
- **改密弹窗**（`ChangePasswordModal`）：此前前端**有 `changePassword` 客户端、却
  没有任何 UI 调用它** ⇒ 控制台里**改不了密码** ⇒ 顶栏「默认口令」红标是个**死路**。
  新增顶栏「修改密码」入口 + 红标可点。

### Fixed
- ⭐ **改密 / 停用 / 恢复启用此前只作废「未来」**——存量 JWT 在 TTL（12h）内**仍然
  可用** ⇒ 改密后其它设备仍能继续操作（企业标准：改密 ⇒ 全部存量登录态作废）。
- ⭐ **播种的众所周知默认口令（admin/admin）可以一直用**：此前只有「前端提示」（登录
  响应的 `default_password` 标记）⇒ **API 侧不强制**。⇒ 用户行带
  `must_change_password` 标志，鉴权中间件对**除改密面与查身份外**的 API 一律 403，
  改密后自动清除。
- ⭐ **「强制改密」与「前端出口」必须同批落地**：只加服务端强制而没有改密 UI，就等于
  **把管理员锁在门外**（除改密面外全 403，而控制台里改不了密码）。

### Changed
- ⚠️ **新开关 `auth.force_password_change` 缺省 false**：开发/演示形态（admin/admin）
  会被这个闸**整个挡住** ⇒ 属**显式开关**而非默认行为；生产部署建议开启（播种口令
  既已出现在**日志或配置文件**里 ⇒ 必须换掉）。
- ⚠️ **启动 WARN 补显性**：播种口令是众所周知默认值且未开启强制改密 ⇒ 启动日志显性
  提示（否则「默认口令可一直用」只有登录响应里的一个标记，运维看不到）。
- 令牌代次的三条边界：**存量 token 无 epoch claim ⇒ 读作 0** ⇒ 首次升级不误杀；
  **匿名 claim 不参与对账**（分享 token 是 URL 凭据不是身份，否则同名账号会误杀分享
  链接）；**DB 故障 / 查无此人 ⇒ 不作废**（fail-open，与角色对账同款口径）。代次递增用
  **SQL 表达式**（并发下「读出来 +1 写回」会丢一次递增 ⇒ 其中一个事件的吊销面失效）。
- 包级工具面：**破坏性工具清单取 `common.DestructiveTools` 单源**（与 tools 侧
  `serverkit.ReadOnly()` 注解同源）；**全量授予按最坏记**（`allow: []` ⇒ 工具不可
  枚举 ⇒ 记 `server/*`，该 server 含变更面工具则按最坏记入变更面）。

### Verification
- 判据：令牌代次 3 条（改密 ⇒ 旧 token 作废 / 三档边界 / 停用⇒作废且**恢复启用后旧
  token 不复活**）+ 工具授权面 3 条（聚合口径 / 全量授予记 `server/*` / 未装包回空面）
  + 强制改密 2 条（闸的路径白名单 / 标志生命周期）+ 前端顶栏用例。
- 门禁：全量 `go test ./...` **零失败**；前端 vitest 98 文件 743 用例、eslint 0 error、
  tsc 通过；rbac-check、架构、fmt、vet、ci-gate-parity、config-ref、config-check、
  台账段号（§8.1..§8.87 连续）。
- ⭐ **一条实测出来的纪律**：首跑 e2e **在 build 阶段就退了**——e2e 编译的是当前工作树，
  而本轮正在改代码 ⇒ **看起来像 e2e 红了，其实是自己自伤** ⇒ e2e 的「红」必须先分清
  「断言红」还是「编译红」，据此事实在工作树干净后重跑。

## [Phase④] - 2026-10-25 · 批次四百四十四 · 供应链闸的「防」半边：装包带入变更面工具授权 ⇒ 知情同意

### Added
- ⭐ **供应链闸（预防面）**：包带入**变更面（破坏性）工具授权**时，**装之前即拦**，
  并说清带进来的是什么（点名到 `ask-ops/run_approved_command` 这一级）。知情同意标记
  `allow_destructive_tools`（安装/升级请求）默认**即拒**、确认后放行。
  ⇒ 「装包 = 放开一批工具」是必须**知情同意**的动作——此前只有展示面（装完才看得到），
  管理员装之前不知道这个包会放开什么。
- **`agents.PackToolGrants`**：包的**工具授权面解析面**（只解析 agent.yaml 的 `tools`
  段，**不经全量装载**——装载要跑完整校验矩阵，而单包在**暂存态未必能独立通过**
  ⇒ 拿不到暂存态的面）。布局知识与 `loadPack` **同源**（同一包布局、同一非专家目录
  跳过名单，不复刻第二份遍历规则）；已装包（快照）与暂存包（目录扫描）两个入口
  **共用同一个聚合函数** ⇒ 口径不漂移。

### Fixed
- **闸触发时前端不直接报错**，而是弹「知情同意」确认（把服务端说的原样呈给管理员）
  ⇒ 直接报错的话，管理员既不知道能做什么、也没有出口。

### Verification
- 判据：供应链闸 2 条（带变更面授权 ⇒ 拒且**不落盘** / 确认后放行；只读授权**不误伤**）
  + 已装包工具面 3 条（聚合口径 / 全量授予记 `server/*` / 未装包回空面）。
- ⭐ **一条实测出来的纪律（连撞两次）**：e2e **连续两次都在 build 阶段退了**——e2e
  编译的是**当前工作树**，而本轮正在改代码 ⇒ **看起来像 e2e 红了、其实是自己自伤**。
  ⇒ 三条纪律：① e2e 的「红」必须先分清「**断言红**」还是「**编译红**」；② e2e 只能在
  「工作树能编译」且「**本轮不再改动**」时跑；③ **并发会话在途时更不能跑**（e2e 编译的
  是**整个工作树**含别人的在途改动 ⇒ 红可能来自对方 ⇒ 归属必须分清再下结论）。

## [Phase④] - 2026-10-25 · 批次四百四十五 · 改密续发 token（修代次机制的行为回归）+ e2e 纪律第二层

### Fixed
- ⭐ **改密后用户被当场登出**（批次四百四十三引入令牌代次时的**行为回归**）：改密递增
  代次 ⇒ **调改密接口的那枚 token 自己也作废** ⇒ 设计意图是「**其它**设备的存量登录态
  失效」，实际变成「自己也掉线」。⇒ 改密端点**续发**一枚带**新代次**的 token
  （响应从 `common.EmptyResp` 改为 `auth.ChangePasswordView{token}`，前端换上新
  token）⇒ 调用方原地续用，其它设备的存量 token 仍作废。
  ⇒ **纪律：引入「全量吊销」这类影响存量凭据的机制时，必须同时想清楚发起方自己那枚
  怎么续上——否则机制本身就成了「把用户锁在外面」的故障源。**
- ⭐ **e2e 纪律的第二层**（本轮第三次栽在 build 才暴露）：e2e 脚本**不是只在开头
  build 一次**——它在**段与段之间会重启服务并重建二进制** ⇒ e2e 运行期间任何对工作树
  的改动都会让**后续段**编译失败 ⇒ 表现为「e2e 红了」而前半段其实是好的（本轮前 253
  条断言 0 失败，栽在 A98 段的重建）⇒ **e2e 运行期间不得改动工作树**；推论：e2e 只能
  在「本轮改动已全部提交」的窗口跑。

### Verification
- 判据：续发 token 1 条（改密返回新 token、旧代次作废、新代次有效）+ 身份面既有判据
  同步更新；门禁：全量 `go test ./...`、前端 vitest 98 文件 743 用例 + tsc、rbac-check、
  架构、fmt、vet、台账段号（§8.1..§8.88 连续）。

## [Phase④] - 2026-10-25 · 批次四百四十六 · e2e 首次真跑 ⇒ 抓出两个真实缺陷

### Fixed
- ⭐⭐ **权限绕过级**：`requirePerm` 丢了 **auth-off（受信网络模式）**语义——初版在鉴权总闸
  关闭时**一律放行** ⇒ **user 档在受信网络模式下能碰管理面**（审计/插件/用户/设置等全部
  域能力词都走这个守卫）；而 `requireAdmin` 旧语义是「**登录身份但非 admin 仍拒**」。
  ⇒ 引入 `requirePerm` 时只搬了「总闸开」那一档、漏了「总闸关」那一档。
  ⇒ 修法：auth-off 分支恢复旧语义（登录身份但无该能力 ⇒ 仍拒；匿名 ⇒ 放行）。
  ⇒ **纪律：把 requireAdmin 换成 requirePerm 这类「查表化」改写时必须逐条搬语义**——最容易
  漏的恰是**鉴权总闸关闭**这一档（兼容形态、测试最少覆盖）。
- ⭐ **改密续发的 token，客户端必须换用**（契约面）：改密会递增令牌代次 ⇒ 调用方自己那枚
  也作废 ⇒ 服务端已在响应里续发新 token，但**客户端（含 e2e）必须换用** ⇒ e2e 跟进该
  契约（EP-11b 新增「改密续发 token」断言 + 后续断言改用新 token）。
  ⇒ **纪律：凡「响应语义变了」的端点，必须同时改调用方（含 e2e 脚本）**——否则断言红的
  是「调用方没跟上」，产品其实是对的；**归因判错就会把时间花在改产品上**。

### Verification
- ⭐ **e2e 首次真跑：PASS=764 FAIL=4**（前 4 次全栽在 build ⇒ 一行断言都没跑；本轮在
  「提交后 + 全程不改工作树」的窗口跑）⇒ 4 条失败分属**两种归属**：1 条产品真漏洞
  （auth-off 绕过）+ 3 条调用方没跟上契约（改密续发 token）⇒ **同一次 e2e 里两种归属
  都有 ⇒ 归因必须逐条做，不能整体归一类**。
- ⇒ **纪律：e2e 长期不跑 ⇒ 它就只是一段「看着像验收」的脚本**——本轮一次就跑出 4 条真
  缺陷（含权限绕过级）⇒「本地都绿了」≠「e2e 绿了」；**e2e 长期跑不起来本身就是要修的债**。
- 门禁：全量 `go test ./...` 零失败、前端 vitest 98 文件 743 用例（**空载**跑，见
  §8.88.2 的并发假红纪律）、rbac-check、架构、fmt、vet、台账段号（§8.1..§8.89 连续）。

### Verification（复核）
- ⭐ **修复后 e2e 重跑：PASS=769 FAIL=0**（端口 8994，提交后 + 全程不改工作树的窗口）；
  上一轮 PASS=764 FAIL=4 ⇒ 两处修复（auth-off 绕过 / 改密续发契约）均被**真实验收**
  坐实。

## [Phase④] - 2026-10-25 · 批次四百四十七 · 前端易用性：耗时可见 + 零曝光能力补入口

### Added
- ⭐ **会话头「耗时构成」**（`SessionElapsedChip`）：显「耗时 8m02s（等待 7m15s）」，
  Tooltip 给构成（端到端 ＝ 执行 47s + 审批等待 7m15s）。⇒ 扁鹊的端到端 ≈8min 里
  ≈7min 是**人工审批等待**（诊断本身 ≈45s）——只显示总耗时会让人得出「**平台慢**」的
  错误结论（真实慢的是审批闸门）⇒ 构成可见 ⇒ 要提速就改审批策略（自动批/风险分档），
  而不是优化那 47 秒的引擎。
  计算面 `web/src/utils/elapsed.ts` 是**纯函数**：首环节开始→末环节结束（运行中算到此刻）
  ＝ 端到端；审批等待 = Σ(提审→决策)（未决的算到此刻且计入未决数）；执行 = 端到端 − 等待
  （钳 0）；**没有时间数据就不显示**（「0 秒」比「不显示」更误导）。
- ⭐ **一键诊断包页**（设置 → 管理，admin-only）：把「早实现但零曝光」的能力做成一个
  按钮——一键生成 + **关键事实摘要**（版本/健康/存储方言/表数/迁移数/24h 会话）+ **复制
  全文 / 下载 JSON**。⇒ 出故障时运维不必再手工拼 curl（要 admin token、要 trace_id、
  不知返回结构）——**支持成本最高的时刻恰恰最需要它**。脱敏红线留在服务端。

### Fixed
- **命令面板的会话状态直出英文枚举**（`{s.status}`）⇒ `StatusTag.tsx` 的 `SESSION_LABELS`
  导出为可复用词表 + 新增 `sessionStatusPlain`（纯文本位用；未知取值原样透出）。
  ⚠️ 核实过其余 28 处枚举直插：多数已在标签位（已人话化），余下是图/谱系等**结构语义位**
  （节点 kind、事件 type）——那里原始值有诊断价值，**刻意保留不人话化**。

### Fixed（目视复核后）
- ⭐ **「耗时 0s」像故障**（mock/缓存快路径算出 0 毫秒）⇒ 改成「<1s」（不足 1 秒一律
  显示 `<1s`，如实且不吓人）。
- ⭐ **「近 24h 会话」直接吐 JSON 串**（`{"cancelled_24h":0,...}` 对运维是噪音）⇒ 改成
  「新建 1 · 成功 1 · 失败 0 · 运行 0 · 取消 0」（已知键位翻人话，未知结构回退原文）。
- ⇒ **纪律：界面交付前必须目视一次**——纯函数判据能验「算得对不对」，**验不了「看起来是不是
  坏了」**（本轮两处都是「算对了、但看起来像故障」）。

### Verification
- 判据：耗时构成纯函数 10 条 + 芯片组件 2 条 + 诊断包页 1 条。
- ⭐ **目视复核（真实实例 + 浏览器）**：会话头芯片在位（布局无溢出）、诊断包页在导航
  「管理」组、关键事实摘要可读 ⇒ 两处新界面**真机跑通**。
- ⚠️ 判据当场抓到三个真问题（本轮自造缺陷）：① `nowMs` 传字符串 ⇒ `Math.max` 产出
  **NaN** 污染输出（⇒ 实现加防御：非有限值回落 `Date.now()`）；②「2d2h」没补零；③ 夹具把
  ISO 串当 `nowMs` 传。⇒ **纪律：新写的纯函数先让判据用「非理想入参」跑一遍**——happy
  path 绿不等于判据有牙。
- 门禁：前端 vitest **101 文件 755 用例**（+12）全绿、eslint 0 error、tsc 通过、
  `pnpm build` 通过、**控制台 embed 构建通过**（改 web/ 后与 go build 成对）。

## [Phase④] - 2026-10-25 · 批次四百四十八 · 被诊断资源知识图谱

### Added
- ⭐ **被诊断资源知识图谱**（`GET /api/v1/resource-graph` + 总览页「被诊断资源」卡）：
  左列=被诊断过的**机器/集群**，右列=在这些资源上跑过的**专家**，节点带**大盘信息**
  （诊断会话数 / 失败数 / 最近一次）；复用报告里的拓扑渲染（`TopologyChart`：分组列排 +
  hover 邻接高亮）；失败数>0 的资源节点标**黄**（不标红——red 在本仓语义里=节点不可用，
  而「有失败」≠「机器坏了」）。
  ⇒ 与**装配血缘**（/api/v1/lineage）**正交**：血缘=「这个专家会什么」（静态装配面），
  本图=「这个专家在哪些机器上用过」（动态使用面）。
  ⚠️ 空态与失败态分开：显「暂无被诊断资源（平台还没诊断过机器/集群）」——「没诊断过」与
  「图挂了」必须可区分；取数失败显错误（不静默）。

### Fixed
- ⭐ **跨方言真缺陷**（判据当场抓到，与仓内 2026-09-10 同一个坑）：SQLite 的**聚合函数
  绕过驱动的时间转换** ⇒ `MAX(created_at)` 以**字符串**返回 ⇒ 直接扫 `*time.Time` 报
  `unsupported Scan`（`repo_event.go` 的 LastEventAt 已实弹过一次：恢复循环因此永远
  continue 跳过、搁浅会话永不回收）。⇒ 聚合时间列走 `flexTime`（实现 `sql.Scanner`
  **与 `driver.Valuer`**，两方言都收；只实现 Scanner 不够——gorm 会把该字段当关系字段
  报「invalid field found for struct's field」）。

### Verification
- 后端判据 4 条（节点/边/计数、creator 口径、窗口钳制、窗口外不进图谱）+ 前端判据 3 条
  （有数据同图+事实、无数据显空态、取数失败显错误）。
- ⭐ **目视复核抓到两处判据抓不到的**：① 卡**没渲染**——重建 embed 时**没先重建前端**
  ⇒ embed 里还是旧产物（单测却全绿）⇒ **纪律：改 web/ 后验证顺序 = `pnpm build` →
  `go build -tags embedded_console` → 再起实例**；② **`pnpm build` 的 tsc 比
  `npx tsc -p tsconfig.json` 严**（含测试文件）⇒ 抓到 mock 签名问题（TS2556）与
  `vi.mock` 工厂的**提升 TDZ** ⇒ 改用 `vi.hoisted` ⇒ **`npx tsc` 通过 ≠ 能构建**，
  前端门禁以 `pnpm build` 为准。
- 门禁：全量 `go test ./...` 零失败；前端 vitest 102 文件 759 用例、eslint 0 error、
  `pnpm build` 通过、embed 构建通过；架构门禁/fmt/vet/台账段号（§8.1..§8.91 连续）。
