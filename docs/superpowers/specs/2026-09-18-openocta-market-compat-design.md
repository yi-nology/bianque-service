# OpenOcta 三注册表本地复刻与离线归化设计（skills / mcps / employees）

> 2026-09-18，v2。**状态：已实施并实弹验收（同日两轮）**——`cmd/bq-markettool`（harvest/convert/
> conf-merge 三子命令 + 单元/fixture 测试）+ `market/curation/` 增强层（26 员工路由关键词/分组、
> 6 条站点脏数据剔除、逐技能覆写）+ `market/README.md`。验收链：pack-lint 全绿（2 包/49 专家/
> 384 技能/0 警告）；**隔离端口真机启动** health=200、名册 26 个 imports/* 专家+384 技能在线、
> curation 覆写（mode=static）真机生效；conf-merge 已并入 config-local（8 server，enabled:false，
> 2 空格编码压噪+自动备份）；重收割增量 diff「指纹全同」；golden 修复（provenance 去
> harvested_at 时间戳，跨收割重生成字节稳定）。实施实弹沉淀：技能唯一性 casefold 判定
> （`Zabbix` vs `zabbix` 大小写不敏感 FS 冲突）、员工 skillIds 规范化键匹配（kebab vs CamelCase）、
> yaml.Node 回写须 SetIndent(2) 压 conf diff 噪音。
>
> v1（运行时市场代理导入）降级为可选后续；本版主线为用户拍板方向：
> **把 OpenOcta 三个注册表在本地复刻一套镜像，全量下载内容资产，离线批量归化为扁鹊原生
> 领域包，并针对扁鹊特点做内容级改造**。全部格式与规模数据经源码核实 + 官网 API 实测
> （2026-09-18 实拉：749 skills / 3704 mcps / 26 employees，无分页无截断，status 全 open，
> 抽样下载 24/24 成功、无付费墙）。

## 0. 方案对比与结论

| 维度 | v1 运行时市场代理 | **v2 本地镜像+离线归化（本版主线）** |
|---|---|---|
| 扁鹊侧平台改动 | market client + 4 组 API + 市场 Tab + 审计 | **运行时零强制改动**（产物就是今天的领域包） |
| 外联/供应链面 | 每次安装在用户环境发起外联、装进生产 | 收割只发生在开发侧 CI，产物经人工 curation 再进仓 |
| 质量 | 机械缺省（P6/on_demand 兜底） | 批量转换 + **人工增强层**（路由/模式/工具名/凭证逐条改造） |
| 部署形态 | 依赖 openocta.com 可达 | 内网/信创/离线环境无感（包随仓分发） |
| 新鲜度 | 安装时即最新 | 需周期重收割（fingerprint diff 报告缓解） |

结论：v2 与扁鹊「领域包=外置内容、平台零改动」哲学完全同构，是正确主线。v1 的 registry
client/适配器代码资产不浪费——三只适配器原样复用为 v2 转换管线的核心；市场 Tab/API 若将来
要「产品内自助装技能」再独立立项。

## 1. 实测事实（收割器设计输入）

- **API 面无鉴权无分页**：`GET /api/v1/{skills|mcps|employees}` 一次回全量；详情 `/{kind}/{id}`；
  下载 `/{kind}/{id}/download`（zip；skill zip 的 SKILL.md 在根或一级子目录两种都存在）；
  分类树 `/api/v1/categories?scope=skill|employee|tool|mcp`。
- **`?category=` 参数是分类中文名**（`DevOps` 192 条；传 id 无效）。
- **employee 列表 category 字段脏**（大量标成 tool 域分类），按它过滤得 0——员工全量拉回本地过滤。
- **规模**：skills 749（DevOps 子树 192，子树=中间件/基础设施/容器与编排/监控与可观测性/网络与安全/
  配置管理/CI/CD/Helm/Kubernetes/ArgoCD/Jenkins…）；mcps 3704 但**运维向很薄**——监控类 0 个
  （OO 接 Prometheus 走 `service` 预设不上架），运维向≈关系型数据库 154 + NoSQL 19 + 缓存 13 +
  数据迁移 23 + 数据库与数据 10 ≈ **219 个，偏数据库面**；employees 26 个几乎全运维向
  （zabbix/sre/prometheus/mysql-dba/k8s/jenkins/harbor/gitlab/es/kafka/nginx/redis…）。
- **skill frontmatter** 扁平 key:value（name/displayName/description/emoji/skillKey/requires/install…），
  OO 自己的元数据解析是 TODO 桩——除 name/description 外基本无语义，可放心重写。
- **employee zip 三件套**：config.json{id,name,description,prompt,enabled,skillIds[],mcpServers} +
  README.md + skill.zip（嵌套每技能一 zip）。**mcp zip**：config.json `{serverKey:{enabled,command,args,env}}`
  （全 stdio 形态）。
- 详情带 `fingerprint_md5` → 增量重收割的变更检测键。

## 2. 架构：四层管线（一条铁律）

**铁律：mirror 是唯一事实源，curation 是唯一人工层，`experts/` 产物是纯构建产物——任何人不得手改
生成包**（手改会在下次重生成时丢失；发现转换缺陷→改适配器或 curation，不改产物）。

```
market/                                   # 主仓新目录（开发侧资产）
  cmd: cmd/bq-markettool                  # Go 单二进制两子命令（依赖主仓 yaml.v3 既有栈）
  market/mirror/                          # ① 收割产物（gitignore zip 本体；入库 index.json + 指纹）
    index.json        # 全量条目+指纹+分类+来源 URL（收割快照）
    zips/skills/…     # 原始 zip（本地/CI 缓存，不入库）
  market/curation/                        # ② 人工增强层（入库，真正的「针对扁鹊改造」）
    skills.yaml       # 每条目：skip?/route/mode/maturity/工具名映射/patch 引用
    employees.yaml    # 每条目：route_keywords/symptoms/route_group/prompt 增强引用
    mcps.yaml         # 每条目：凭证化改造/对齐 datasources/skip
    patches/<id>/…    # 内容级补丁（正文替换段；OO 专有工具段→扁鹊等价段）
  market/gen/                             # ③ 生成物输出（gitignore；审查后 cp 入 experts/）
  experts/oo-<域>/                        # ④ 最终领域包（入库=发布；pack.yaml+SKILL.md+agent.yaml）
```

### 2.1 P0 收割器（`bq-markettool harvest`）

- 全量拉三类列表 + 详情 + zip；写 index.json（含 fingerprint_md5、category、logo/readme 路径、
  来源 URL、harvest_at）；zip 落 mirror 缓存；逐条校验 zip 魔数/上限（50MB 包/1MB 单文件/zip-slip
  清洗）。范围开关：`--scope devops`（缺省：skills=DevOps 子树 192、employees=全 26、mcps=数据库/
  缓存向 ~219）与 `--scope all`。
- 重跑即增量：指纹比对输出 diff 报告（新增/变更/下架三栏），变更项自动标 `needs_review` 进 curation。

### 2.2 P1 转换管线（`bq-markettool convert`）

批量跑三只适配器（v1 spec §2 映射表原样复用，此处不重复），叠加 curation overlay 后写 gen/：

- **skill**：映射（name 冲突→`oo-` 前缀；description 折叠换行防键注入；缺省 mode/maturity）+ overlay
  覆写（mode/maturity/requires_mcp）+ patches 正文改造。`requires.bins` 类 OO 字段转成
  reload 警告清单（提示该技能依赖本机二进制，如 wireshark/k6）。
- **employee**：config.json+skill.zip → 包内 agent.yaml+prompt.md+skills/；route_priority P6 缺省、
  route_desc=description、route_group 按 OO 分类映射（监控→monitoring/容器→kubernetes/中间件→
  middleware/基础设施→infra/安全→security/CI-CD→tooling，兜底 infra）；overlay 补人工
  route_keywords/symptoms（OO 无关键词语义，这是入库前必须人工补的一层，否则导入专家在决策树
  里几乎是哑的）；mcpServers→tools 授予 + MCP 片段存 curation 待人工落 conf。
- **mcp**：只出「归化报告」不自动产出——每条给出扁鹊式 conf 片段（argv 拼接/selfcheck:false/
  enabled:false）+ 密钥嫌疑 env → 凭证平面 credential_ref 改造建议 + service 预设 → datasources
  映射建议；人工裁决哪些进 etc/config-*.yaml。**数据库向 219 条按需挑**，不批量上。
- 幂等 + golden 测试：同 mirror+curation 输入 → 输出字节级可重现（契约文化，snapshot 测试进 CI）。

### 2.3 P2 内容级改造清单（真正的价值层，随 curation 逐条做）

1. **工具名映射**：OO 正文引用 `local_agent`/浏览器自动化等 OO 专有工具 → 映射到扁鹊
   bianque-tools/ask-ops 真名（requires_mcp 对齐 tool_manifest）；映射不了的段落 patch 删除并在
   description 标注能力边界。
2. **员工 prompt 增强**：并入扁鹊报告惯例（结构化报告/charts/输出预算/needs_review 语义），
   补「禁写操作走审批」红线措辞（OO 员工没有审批概念，直接导会有越权话术）。
3. **技能 mode 人工定级**：SOP/流程型→static；检测/参考型→on_demand（缺省）。
4. **凭证化**：env 里的 token/password → 扁鹊凭证平面类型声明 + credential_ref。
5. **消歧登记**：导入专家的 route_keywords/symptoms 过 disambiguation 校验（跨包重复=失败，
   既有矩阵自动把关）。

## 3. 扁鹊侧平台改动（重新评估后）

- **必须项：无**。gen/ 产物就是标准领域包，今天的 loader/pack-lint/reload/专家页/技能页全量消化。
- 已做（第二轮）：员工 MCP 片段 enriched（逐 server 引用员工+占位符/密钥旗标注释）；Makefile
  market/market-harvest/market-convert/market-test 目标；curation 内置市场 MCP 人工初筛候选清单。
- 明确延后：包名册 provenance 徽标——需要新增 /api/v1/packs 端点（当前无此路由）+ IDL/hz 重建
  + 控制台改造，违背「平台侧零改动」主线；溯源事实已由 `provenance.json`（包根，人可读）承载，
  产品化展示等有第二个消费场景再立项。幻影工具 lint 不做平台级规则——384 条导入技能正文合法
  提及 kubectl/redis-cli 等词会产生海量噪音，OO 专有词扫描留在 convert 报告侧（词表可控）。
- v1 的运行时 market API/市场 Tab/审计事件：**整体延后**，仅当产品要做「用户自助安装」再立项。

## 4. 法律与合规（一段说清，不绕）

OpenOcta 平台代码 Apache-2.0，但**市场内容无逐条 license 声明**，官网明确走商业化（内容资产
服务端闭源）。批量镜像再以扁鹊名义分发存在版权/竞争风险。缓解：①mirror 与 index 保留来源
URL/作者/指纹，所有归化产物侧车携带 provenance——「衍生改造」可追溯、可下架；②优先收割
上游本身开源的条目（大量 devops skill 源自 GitHub 开源仓库，可回溯上游直接取权）；③形态上
做「改造吸收」而非「目录级复刻上架」——curation 后的扁鹊包与原条目是改编关系而非镜像分发；
④对外分发前过一道法务。内部研发/自用先行无碍。

## 5. 分期与工作量

| 期 | 内容 | 量 |
|---|---|---|
| P0 | harvest 子命令 + index/golden + `--scope devops` 全量实跑一遍出报告 | 1~1.5 天 |
| P1 | convert 三适配器（复用 v1 映射）+ curation schema + golden | 2~2.5 天 |
| P2 | curation 人工层首轮（192 skills 过一遍 skip/patch，26 员工补路由，mcp 挑 10~20 条） | 2~3 天（人工为主） |
| P3 | 侧车徽标 + lint 幻影工具规则（可选） | 1~2 天 |

e2e：管线本身是开发侧工具，go test 单测+golden 覆盖；扁鹊运行时无新端点，既有 310 用例不增不改
（可选：加一条「oo- 包在位时 reload/名册/技能页正常」的夹具用例）。

## 6. 拍板项（更新）

1. **合规形态确认**：按 §4「改造吸收+provenance」路线走是否认可？对外分发前是否过法务？
2. **收割范围**：缺省 devops（skills 192+employees 26+mcps 数据库面 219 只出报告）还是先只做
   skills+employees 两种（mcp 面扁鹊已有 datasources/bianque-tools，219 条数据库 MCP 边际价值存疑）？
3. **导入包组织**：单包 `oo-devops` vs 按域多包（oo-monitoring/oo-middleware/…，利于按域禁用）。
4. employees 的 MCP 关联面：OO 员工自带的 mcpServers 多为其生态 stdio server——首批建议**一律不接**，
   专家先以「方法论+扁鹊自有工具面」入库，MCP 关联人工逐条裁决（避免 26 个专家背 26 个未知进程）。

## 7. 明确不做

- 不引入 OO 扁平 frontmatter 作为存储格式（转换是单向归化，扁鹊契约不动）。
- 不做运行时市场代理/自助安装（v1 资产封存，见 §0）。
- 不做 MCP 批量自动接入 conf（人工裁决制）。
- 不镜像全量 3704 MCP（与运维场景无关占 94%，法律暴露面无谓扩大）。
