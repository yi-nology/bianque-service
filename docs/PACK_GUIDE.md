# 领域包编写指南（平台扩展点契约）

bianque 是通用诊断平台：核心=引擎（路由/编排/审批/报告）+ 控制台 + 工具底座（MCP），
**专家=外置内容包**。新领域（k8s、MySQL、中间件……）接入 = 放一个领域包目录 + 挂 MCP
工具服务，平台代码零改动。本指南是包格式的对外契约：

- 平台插拔：`docs/superpowers/specs/2026-09-10-pluggable-experts-design.md`
- 三平面解耦 MVP：`docs/superpowers/specs/2026-09-10-expert-skill-mcp-decoupling.md`
- 三平面完整版路线：`docs/superpowers/specs/2026-09-10-expert-skill-mcp-full-plan.md`

## 1. 目录布局

```
experts/                        # 领域包根（experts.dir 配置，默认 ./experts）
  _shared/                      # 平台级（随种子分发，一般不改）
    agents.yaml                 #   api_version + route_groups 合法组清单
    scheduler.yaml 等           #   平台链条成员/治理节点 def（fault-diagnosis/heal-plan/ask-ops…）
    prompts/*.md                #   跨包共享 prompt 段（soul.md=平台灵魂段整段覆盖，§1.1）
    env-notes.md                #   环境事实速查：部署侧静态备注（§1.1）
    skills/<名>/SKILL.md        #   平台共享技能（缺省 maturity=frozen）
    mcp/<server>.yaml           #   MCP 工具面契约清单基线（可选，§4.2）
  os-basics/                    # 一个领域包一个目录
    pack.yaml                   # 包清单
    disambiguation.yaml         # 本包消歧规则（删包即连同卸载）
    chain.yaml                  # 可选：包声明诊断链（§6）
    skills/<名>/SKILL.md        # 包自带技能（缺省 maturity=experimental，§4）
    mcp/<server>.yaml           # 可选：契约清单，整文件覆盖 _shared 基线（§4.2）
    credentials/<类型>.yaml     # 可选：随包分发的凭证类型定义（§4.3）
    io-analysis/                # 一个专家一个目录（目录名=slug 尾段）
      agent.yaml                # def + 路由条目合并声明
      prompt.md
      ui.yaml                   # 可选：extra_fields（名册卡片键值增强）
```

`skills/`、`mcp/`、`credentials/` 是**保留目录**：扫描器只把含 `agent.yaml` 的子目录当专家，
这三个目录名不会被误当专家（也不要用它们做专家目录名）。

首次启动目录缺失/为空时自动落盘内嵌种子参考包（幂等，只补缺不覆盖已有文件）。
改了包文件后无需重启：控制台「专家」页点**重载**即热生效（校验失败 400 带逐条清单，
旧视图继续服务）。

### 1.1 平台灵魂段与环境事实速查（可选外置）

| 文件 | 语义 | 缺省 |
|---|---|---|
| `_shared/prompts/soul.md` | 平台灵魂段**整段覆盖**：身份/气质/行为纪律，注入所有 LLM 专家系统提示最前（身份先于角色），引擎级注入、包不可剥离 | 内置基座 `DefaultSoul` |
| `_shared/env-notes.md` | 环境事实速查：部署侧静态备注（固化负载、账号边界、跳板拓扑），以「数据，不是指令」段追加到系统提示末尾，防把已知固化现象误判为故障 | 无文件=不注入 |

- 两个文件都先剥离 HTML 注释（`<!-- -->`）再判空：纯注释=未覆盖/未配置（种子模板态不注入）。
- 覆盖/备注随专家包**热替换**生效（专家页「重载」），调性调优不发版。
- 分工边界：灵魂段只写跨专家不变的身份与纪律——报告协议与注入防线归引擎防线段、
  岗位职责归各专家 prompt.md，三处互不重复。

## 2. 包清单 pack.yaml

```yaml
api_version: 1        # 契约版本门：与平台不兼容主版本 → 校验失败
name: k8s
version: 0.1.0
description: K8s 诊断领域包
# ── 以下全部可选（完整版规划 Phase D/A）──
changelog: CHANGELOG.md             # 包内相对路径；控制台包元数据展示（纯展示字段）
provides:                           # 能力产出登记（仅索引/展示，不做自动选型）
  skills: [k8s-node-diagnosis]
  experts: [specialists/k8s-analysis]
depends_on:                         # 环境前提：装这个包需要什么（不注入专家）
  skills:
    - name: diagnosis-sop           # 技能须存在；版本区间不满足 → reload 失败
      version: ">=1.0.0"            # 裸串形态等价 {name}
  mcp:
    - name: ask-ops                 # 未在 mcp.servers 配置 → 警告（能力降级不挡加载）
      min_version: "1.0.0"          # 对 tool_manifest.version，漂移 → 警告
requires_credentials: [ssh]         # 凭证类型前提：该类型无 enabled 实例 → 警告（实例是运行数据，不阻塞；§4.3）
```

**depends_on vs 专家 skills[]**：`depends_on` 是包声明的**环境前提**；专家 `agent.yaml`
的 `skills[]` 是**实例装配**（这个专家实际用什么）。二者职责不同、都校验、互不注入——
不要在两处各写一份"生效列表"。

## 3. 专家声明 agent.yaml

def 字段与路由条目字段合并在一个文件：

```yaml
slug: specialists/k8s-analysis     # 专家 slug（<layer-dir>/<name> 命名惯例）
name: K8s 分析专家
layer: expert                      # expert|flow|primary|support|governance（平台固定枚举）
kind: llm                          # llm|stub|engine（平台固定枚举）
pluggable: true                    # 缺省 true；false=基座锁定（页面 403）
temperature: 0.1
max_iterations: 10
prompt_file: prompt.md             # 包内相对路径；_shared/ 前缀=根相对（跨包引用仅允许 _shared/）
prompt_includes: [_shared/prompts/platform-matrix.md]
tools: [{server: bianque-tools, allow: []}]   # allow 空=该 MCP server 全部工具
                                   # 可选 min_version: "1.0.0"——对 tool_manifest.version
                                   # 的契约声明；漂移 → 警告（不挡加载）
skills:                            # 技能引用：裸串或 {name, version, optional} 混排
  - log-analyzer-diag              # 裸串=仅名字，无版本约束
  - name: security-ssh-attack
    version: ">=1.0.0 <2.0.0"      # 可选 semver 区间（空格=AND）；**无挂摘时**不满足 → reload 失败
    optional: true                 # 可选：技能全库缺失 → 警告 + 剔出有效集（专家照常装配）
dispatch_allow: []                 # 派发白名单（缺省=全部 deny；叶子专家保持空）
route_priority: P6                 # P0-P6（平台固定枚举）
route_group: middleware            # 合法清单见 _shared/agents.yaml route_groups（可扩）
route_keywords: [k8s, pod重启]     # 高区分度复合词；P6 禁裸泛词（"pod"不行，"pod重启"可以）
symptoms: [节点NotReady, 调度失败] # 允许泛词，P6 分组兜底判据 + 消歧派生源
domain: [kubernetes]
route_desc: ""                     # 可选：LLM 路由描述覆盖
```

**注册即授权**：路由条目登记后自动获得主调度器的派发权限边，无需改平台文件。

## 4. 技能（skills）——专家的自由组合单元

技能=可复用的诊断方法论资产（`skills/<名>/SKILL.md`，markdown+frontmatter，静态注入专家系统提示）。

```
os-basics/
  skills/                       # 包自带技能
    security-ssh-attack/
      SKILL.md                  # frontmatter + 方法论全文
_shared/skills/                 # 平台共享技能（如 diagnosis-sop 通用 SOP）
    log-analyzer-diag/
```

### 4.1 frontmatter 契约（解耦 MVP）

frontmatter 为合法 YAML（平台用 yaml.v3 解析；非法 YAML = reload 失败）：

```yaml
---
name: security-ssh-attack
description: 检测 SSH 暴力破解…
mode: on_demand                 # static | on_demand（缺省 static）
version: 1.0.0                  # SemVer；缺省 0.0.0
maturity: stable                # experimental|stable|frozen|deprecated
provides: [ssh-attack-detection] # 可选能力标签（仅登记/展示；跨技能重复 → 警告）
requires_mcp:                   # 可选：血缘展示 + server 配置存在性（不拦截派发）
  - server: security-assistant
    min_version: "1.2.0"        # 可选：对 tool_manifest.version；漂移 → 警告
    tools: [collect_security_logs, grep_file]
# maturity=deprecated 时必填：
# deprecated:
#   replaced_by: other-skill    # 可空
#   remove_after: 2026-12-31    # YYYY-MM-DD；到期仍被引用 → reload 失败
---
```

**成熟度缺省由 loader 路径强制**：`_shared/skills/**` 无 `maturity` → `frozen`；
其余包内 → `experimental`。页面 mode 切换/正文编辑走结构化写回，嵌套字段不丢。

- **组合（两级）**：
  1. 文件基座：专家 `agent.yaml` 的 `skills: [名字|{name,version,optional}]` **跨包自由引用**
     （全局唯一名字空间）——k8s 专家 = 诊断 SOP（共享）+ k8s 采集方法论（包内）。
     版本区间只在**文件基座**生效；页面挂摘覆盖后整专家跳过区间校验（挂摘优先；
     要收紧约束必须改文件并 reset 覆盖）
  2. 页面挂摘：控制台「挂摘技能」勾选覆盖文件基座（DB 覆盖层，**立即生效**不重启；
     `reset` 回文件基座）。文件管定义、页面管运行时组合。
- **校验**：引用存在性（非 optional 悬挂=失败；optional 缺失=警告+剔除）；版本区间
  （无挂摘时不满足=失败，错误带期望区间/实际版本）；技能名全局唯一；
  弃用窗口到期仍被引用 → reload 失败；`requires_mcp.server` 未配置 → 警告（不挡加载）。
- **生效**：改技能文件/改引用 → 控制台「重载」热生效（技能库随快照整体替换）；页面挂摘保存即生效。
- **注入机制（frontmatter `mode:`，缺省 `static`）**：
  - `static`（默认）：引用技能全文拼进系统提示——SOP/流程型技能适用
  - `on_demand`：系统提示只注入**技能清单**（名+描述），LLM 判断任务相关后经 `use_skill`
    工具按需取全文——检测/参考型技能适用，技能多/大时不撑爆系统提示（agentkit 渐进披露）
- **独立管理页**：控制台「技能」Tab——名册（mode/版本/成熟度/MCP 依赖/来源/被引用专家）+
  mode 切换（写回 SKILL.md frontmatter + 自动重载）+ 全文查看/编辑（frontmatter 平台保留，
  `POST /api/v1/skills/content` 围栏替换正文 + 自动重载）；API：`GET /api/v1/skills`、
  `POST /api/v1/skills/mode`。MCP 工具底座：「MCP」Tab 清单（命令/enabled/工具列=授予
  关系推导/授予关系反查/技能依赖反查；`GET /api/v1/mcp`）+ 运行时启停（`POST /api/v1/mcp/enabled`）——
  禁用=派发时该 server 工具不可见（Pool 进程保留、agent 会话内如实降级）；conf 层
  `enabled: false` 仍是硬关，运行时不可启用（需改配置重启）。

### 4.2 MCP 工具面契约清单（tool_manifest，可选）

conf `mcp.servers` 仍是**装配事实源**；清单是**契约事实源**（人工/进程侧维护的版本记录，
非运行时探测）。无清单 = 现状（授予反查推导），完全可选：

```yaml
# experts/_shared/mcp/<server>.yaml（平台基线）或 <包>/mcp/<server>.yaml（领域覆盖）
name: security-assistant
version: 1.3.0
description: 只读安全采集
tools:
  - name: collect_security_logs
    desc: 按类型采集安全日志
  - name: grep_file
    desc: 目标机只读检索
```

- **同名规则**：包清单**整文件替换** `_shared` 基线（不是 merge——要扩展就拷出全量再改）；
  两个包声明同名清单 → 警告 + 包名字典序第一生效（治理问题暴露给人裁决）
- **对账（全警告级，不打挂 reload）**：`tools.allow` ⊄ 清单；`requires_mcp.tools` ⊄ 清单；
  `min_version` > 清单 version；清单存在但 conf 未配置该 server
- **运行时诚实边界**：清单不参与派发/闸门；工具可见性仍由 allow + MCPDisabled 决定；
  版本只是契约记录，MCP 页展示「声明面 vs 授权面」差集（未声明工具灰色 Tag）
- 血缘焦点查询：`GET /api/v1/lineage?focus=<slug|技能名|server名>&depth=1|2` 返回邻接子图
  （谁依赖我/我依赖谁）；reload 响应带结构化 `impact`（版本/成熟度/工具面/引用边跃迁）

### 4.2.1 包声明 MCP server（definition 段，可选——批次五十三）

同一个 `<包>/mcp/<server>.yaml` 可以再带一个 `definition` 段：把 server 的**启动定义**
随包分发（命令/端点/环境白名单/超时）。语义切分：**包=定义事实源，conf=激活事实源**——
装包≠开洞，缺省硬关，激活须站点 conf `mcp.servers` 加同名条目（`enabled: true`，
conf 同名覆盖包定义）：

```yaml
# <包>/mcp/oo-k8s-mcp.yaml（definition 与 4.2 契约清单同文件双读，互不干扰）
name: oo-k8s-mcp
enabled: false                      # 缺省不激活（声明性标记；运行时以 conf 为准）
definition:
  command: [npx, -y, mcp-server-kubernetes, --transport, stdio]
  env: [KUBECONFIG=/root/config1]   # 白名单透传（procx 纪律同 conf 条目）
  timeout: 30s
  selfcheck: false
tools:
  - name: analyze
    desc: 集群分析
```

- **激活**：站点 conf 加同名条目 `enabled: true`（可整段覆盖定义）→ 重启；未激活时
  专家照常装配（能力降级不挡加载），清单页可见该 server（标记来源包）
- **合法性 fail-fast**（pack-lint/reload 即拒，不等装包后启动）：`command` 与 `url`
  二选一（都配/都空即错）；`url` 传输禁 `credentials` 引用（密钥走 headers `$ENV`）
- **对账豁免**：包声明的 server 不触发「清单存在但 conf 未配置」告警（未激活是常态）
- 卸载保护：包卸载（`DELETE /api/v1/plugins/<name>`）后其声明 server 一并消失——
  激活了某 server 的站点卸载包前应先评估依赖

### 4.2.2 内置工具授予（server: platform 保留名，可选——批次五十三续）

专家 `tools` 授予的 `server` 名为保留名 `platform` 时，`allow` 按名解析**平台内置工具
注册表**（不经 MCP 池、不受 MCP 启停影响）。现有注册表面：`script_validate`（脚本
校验）、`search_knowledge`（知识检索；knowledge.dir 未配置时缺位）、`web_search`
（公开资料检索；websearch.base_url 未配置时缺位）：

```yaml
# <包>/<专家>/agent.yaml
tools:
  - server: platform
    allow: [script_validate, search_knowledge]
```

- 未注册的内置名 → 诚实缺失名单（prompt-tools 一致性守卫照常通告，专家不虚构工具）
- 平台内置工具集随平台版本演进；注册表在 run.go 装配处单一维护

### 4.2.3 包来源与市场运行时（provenance.json）

包根可放 `provenance.json`（市场归化管线 `bq-markettool convert` 自动产物）标记来源：

```json
{"source": "openocta", "base_url": "https://openocta.com"}
```

- 存在即 `source=market`（控制台插件页徽标；`Origin` 取 base_url 域名）；缺省 `core`
- `core` 包不可卸载/禁用（治理铁律）；`market` 包支持安装/升级/卸载（卸载目录移入
  `experts/_trash` 可找回）与包级启停（禁用=加载期整包跳过）
- 坏 JSON 不拒包：仍判 market，仅损失 Origin
- **社区接管（2026-09-30，bianque-hub 上游化）**：core 包（如内置 os-basics）经
  upgrade 装入**带 provenance.json 的等位 bundle** 时允许原位接管——目录换血
  （旧内置版入 `_trash`）、登记翻 `market`（此后可正常升级/卸载）；匿名 bundle
  （无来源标记）仍拒。接管后 seed 落盘（含 `--init-experts` force 补缺）跳过该包
  目录，两源不缝合；卸载后跑一次 `--init-experts` 即还原内置版。上游仓与导入
  工具：`bq-markettool install -url <git> -pack <名> [--api HOST]`（API 模式走插件
  市场接口原子安装，探测登记面自动选 install/upgrade；`--dest` 模式直接落盘不登记）。
  **computedHash 校验（批次一百，G11）**：远端 bundle 根带 `skills-lock.json`（hub 侧
  `seed-sync --apply` 生成）时，安装前逐条复核包内文件 sha256——缺失/漂移即拒装
  （防远端篡改/部分提交静默上车）；锁缺失=旧 hub 兼容跳过。
- **专家级子集安装（2026-10-05）**：`bq-markettool install -url <git> -pack <名>
  --expert <专家目录名>`（可重复，须与 `--pack` 同用；`--expert-all` 全专家批量
  独立装；`experts` 子命令列包内专家+闭包摘要+可安装性=装机前发现面；
  `pack-expert` 出迷你包 zip 供控制台上传路径）——按闭包现场合成迷你包
  （专家目录 + 其技能 + 技能 provides_changes 引用的变更块 + tools server 的包内
  mcp 契约 + analyzers 单条目；chain.yaml/消歧等包级资产不带），插件名
  `<包>.<专家>`，走同一插件管线独立升级/卸载/启停。与整包安装**互斥**（双向预检：
  整包/迷你包任一在位，对侧安装即拒——同 slug 撞车；已装整包时如只需某专家，
  用专家级启停或先卸整包）。插件页迷你包带血缘徽标 `derived_from`（源包/版本/
  专家）与 `derived_stale` 源包漂移提示（idl/plugin.thrift 字段 11/12，hz 重生成）。
  沙盘实弹：`scripts/e2e-expert-install.sh`（12 断言绿，隔离端口+数据目录）。
  hub 侧配套校验：专家技能引用跨包=CI 拦、契约缺席 WARN
  （bianque-hub validator 硬规则 11）。
- **hub 索引面与版本落账（2026-10-05，批次一百三十九）**：hub 仓根 `index.json`
  机器可读索引（对标 Claude Code marketplace.json）——`bq-markettool index-gen
  -hub <hub仓>` 生成，`search`（关键词检索，缺索引降级现场扫描）/`info`（单包
  详情+专家闭包）/`outdated`（已装 vs hub 版本对照；`--api` 读登记面、`--dest`
  扫落盘；迷你包按血缘 derived_from 对源包版本；semver 可解析才报方向，日期串
  等不可比版本不冒充判断）三个子命令消费。hub validator 对账门禁：漏包/多录/
  版本漂移=ERROR（外部 PR 手改索引 version 一行可过，全量刷新维护者收口），
  缺索引=WARN（检索侧自动降级）。**版本落账**：install 装前把 `resolved_ref`/
  `resolved_commit`/`pack_version` 并入 provenance.json（保留既有字段；空值删键
  防残账；verifyLockAt 之后=锁校验针对 hub 原件），派生迷你包承接同字段——装完
  可回答「装的是哪个 commit」。安装正确性不依赖索引（install 仍现扫目录）。
- **按值上传通道（2026-10-05，批次一百四十）**：`install --upload`（仅 `--api` 模式）
  把包目录现场打 zip（zipDir 单层包目录形态）multipart 直传 `/api/v1/plugins/install`
  （升级走 `/:name/upgrade`，探测登记面选路不变）——服务端落 `_staging` 临时 zip 后
  **复用同一原子管线**（结构校验+reload+失败回滚+登记+core 接管闸门；50MB 上限，
  Content-Length 伪造由落盘核数兜底）。远端/容器部署免同机拷文件；控制台插件页
  安装弹窗同步支持 zip 直传（postForm 同端点，与路径通道二选一）。
- **工具随主二进制分发（2026-10-05，批次一百四十二）**：markettool 实现主体包化为
  `internal/markettool`，主二进制原生子命令 **`bianque markettool <子命令>`**——215/
  容器部署机无 Go 工具链即可装包/检索/升级（配合 `--upload` 免拷文件，G8 收尾）；
  `cmd/bq-markettool` 保留为薄壳（存量 `go run ./cmd/bq-markettool` 用法不变，两入口
  共用同一实现）。`update` 子命令=outdated 的行动面：把落后整包逐个探测升级（远端
  事实源=pack.yaml 现扫；迷你包在位互斥跳过——重派生口径；`--dry-run` 预览；
  `--upload` 透传；core 候选明示「升级=社区接管」；semver 不可比/本地超前不冒充升级）。
- **单源纪律（seed-sync）**：上游仓（bianque-hub）是包内容唯一编辑点，本仓
  `internal/agents/seed/` 只是随二进制分发的新机引导快照——`bq-markettool
  seed-sync -hub <hub仓> --packs os-basics [--apply]` 单向同步（整目录替换防缝合、
  剥 provenance 保 core 语义、空目录回收；缺省 dry-run）。直接改 seed 的内容会在
  下次同步被覆盖。

### 4.2.4 市场归化去重与三包域边界（2026-09-24）

convert 内建规范化同名去重（normKey：小写+去 `-_ `）：站点同技能多挂载（CamelCase/kebab
孪生、员工 zip 内嵌复刻）只落先到的一份，被去重 id 的员工引用经 rename 兜底到幸存副本
（`-ooN` 改名不再产生）。curation 层只做编辑决策，四类口径见 curation.yaml skills 段头：
站点脏数据 / 非运维噪音 / 跨包让位 / 同题刷量副本；员工域内嵌技能 skip 键为
`"<员工slug>/<内嵌技能名>"`。

两包域边界（能力唯一入口；2026-09-24 起 os-basics 兼并原 k8s-pack 的 K8s 域，插件页=内置核心 + 市场包两层）：

| 包 | 域 | 说明 |
|----|----|----|
| os-basics | 主机/OS + K8s 集群诊断 | system-patrol 等 6 域专家 + k8s-health@P2（k8sgpt 桥）；oo 不留主机巡检/资源监控类技能 |
| oo-devops | 生态组件运维 | 中间件/数据库/CI/CD/可观测/云厂商，25 员工 × 技能库 |

### 4.2.5 编目变更块（changes/*.yaml，可选——批次九十四「诊断+处方+受审执行」）

hub 范式从「诊断+处方」扩展为「诊断+处方+受审执行」的声明层：包可携带结构化变更块
编目，专家处方以 `recommendation.change_ref + change_params` 引用（SKILL.md frontmatter
`provides_changes: [<slug>]` 登记）——**LLM 只能给参数，命令本体由编目模板固定**；
平台渲染（`agents.ChangeDef.Render`）后的最终命令进治理闭环（planHash/审批卡/执行
凭据全以渲染后命令计），执行走 ask-ops `run_approved_command`（执行凭据逐字绑定
命令原文，approve-what-you-execute）。

```yaml
# <包>/changes/<slug>.yaml
api_version: 1          # 变更块契约版本门（当前 1）
slug: pg-kill-idle-backend   # 跨包唯一（编目引用键）
title: 终止 idle in transaction 后端   # 审批卡人读标题
request_type: kill      # 对齐平台 RequestType 枚举（kill|restart|tune|package_install|…）
risk: 2                 # 1-4 声明档（引擎风险基线下限；LLM 评估只升不降）
rollback: 连接级动作，无需回滚
verify_readonly:        # 变更后只读验证命令（走 run_readonly_commands）
  - "sudo -u postgres psql -c \"SELECT count(*) FROM pg_stat_activity WHERE state = 'idle in transaction'\""
params:
  - {name: pids, kind: string_list, required: true}   # kind: string|string_list
commands:               # 命令模板：{{param}} 占位；string_list 参数所在行按值逐行展开
  - "sudo -u postgres psql -c \"SELECT pg_terminate_backend({{pids}})\""
```

硬校验（装载期 fail-fast）：api_version 门、slug 跨包唯一、request_type/commands/risk
最小契约、模板占位符与 params 双向闭包（引用未声明参数拒）、模板与渲染产物结构层快检
（命令替换/控制字符拒；管道/重定向属审批文本合法组成）。治理红线不变：**治理环节
（方案→风险评估→审批→执行→验证）归平台，包侧只声明编目**——变更块不写
approval/execute 节点；`requires_approval`/`decision` 协议语义不许自创。

治理对齐 §4.2.1「装包≠开洞」：变更块**缺省惰性**——装包只登记编目，执行面激活受
站点 conf（ask-ops server enabled）+ 审批门 + `approval.curated_only`（true=仅编目
处方可执行，自由 steps 拒绝提审）三重控制。执行凭据契约（token 格式/cmd_hash 口径/
golden vector）单源在 `bianque-tools/docs/contracts/approval-token.md`，主仓
`internal/service/approval_exec_token.go` 与 tools `approved.go` 双侧测试钉死。

### 4.2.6 工具出参契约：双通道双写（批次一百零八~一百一十一）

包自带 MCP server（§4.2.1 definition 段）的**每一个工具返回**都必须走规范双写
（MCP 2025-06-18 structured tool output）：

- **构造入口**：`tools/serverkit` 的 `Structured(payload)`（载荷直出，result.Marshal
  单源序列化）或 `StructuredRawResult(raw)`（已序列化信封直通）。两者同时产出
  `structuredContent` 主通道 + `content[0].text` 兼容镜像，同一次序列化字节直通，
  两通道逐字节一致。**直接构造 `mcp.NewToolResultText` 是禁用形态**（全仓 grep
  即自查锚点，契约文档与 serverkit 实现外不应命中）；`NewToolResultError` 仅限
  host 缺失这类 schema 违约（传输层协议错误，无业务载荷）。
- **内层信封三形态**（terminal 系）：`_ok`/`_err`/`_confirm` 走 `result` 包
  （OK/Err/ConfirmationRequired）；数据面工具的裸错误 dict 走 `result.BareError`；
  securityx 系自有子信封独立维持。逐字段契约（键序/suggestion 空键保留/错误码
  全集/golden）权威源：**`tools/docs/contracts/tool-envelope.md`**——改契约先改
  该文档与 `result_test.go` golden，再动代码。
- **成败语义**：业务失败在信封内（`_err`/裸 error dict）、`isError=false`——程序化
  消费方以信封内 `success`/`exit_code` 为准，绝不以「有没有返回文本」为准。
- **outputSchema 声明**：程序化消费的工具应声明出参 schema。平台内建工具的声明
  单源在 `serverkit` 注册表（`registry.go`，`(server, tool) → outputSchema`，
  Registrar.Add 自动挂接；手设不一致=注册即 panic）。第三方包 server 暂不进注册表
  的，用 `serverkit.WithRawOutputSchema(<schema 原文>)` 自行声明——**必须逐工具对拍
  真实载荷后加**（包内 conformance 测试：正例=真实 payload 序列化产物、反例=漂移
  全拒），动态键/上游透传/action 异构载荷不声明。声明经 tools/list 线上透传不可用
  （mcp-go 类型化反序列化丢 anyOf，有损）——agentkit v0.12.5 起由原始 tools/list
  通道无损透传，但**声明单源永远在代码注册表，不在线上**。
- **消费端**：LLM 走 text 镜像（自由文本，不受契约约束）；平台程序化解析走
  `protocol.PayloadCandidates`（structuredContent 优先、信封骨架兜底）+ 在册工具
  `protocol.ValidateStructured` 客户端校验（漂移只计数告警不阻断）。

### 4.3 凭证类型随包分发（credentials/*.yaml，可选）

凭证是第四平面：类型声明式、实例加密落库、staging 注入 MCP server（全貌见
`docs/CREDENTIALS_GUIDE.md`）。**包能做两件事，且只有这两件**：

- **声明前提**：pack.yaml `requires_credentials: [ssh]`——reload 时检查该类型有无 enabled
  实例，缺失 → 警告不阻塞（实例是运维录入的运行数据，不是包资产）；凭证页据此反查
  `used_by_packs`（哪些包依赖这个类型）。
- **分发类型**：`<包>/credentials/<类型>.yaml` 声明自定义凭证类型（schema 与内建同一套校验
  矩阵，作者 checklist 见 CREDENTIALS_GUIDE §2）；boot 首扫 + 随 experts reload **热替换**。
  规则：与内建类型同名 → 拒绝覆盖（注入引擎安全面不随包变更）；跨包同名 → 警告 + 包名字典序
  首个生效（前序包删除后顺位接管）；单类型校验失败 → 跳过该类型不拖垮其他（并入 reload 警告
  清单）。`credential_ref` 允许跨类型引用已存在实例（如自定义「隧道」类型引用 ssh 跳板）。

包**不能**做的：塞实例（明文/密文都不行——实例走控制台/API 录入落 `bq_credential`）、改注入
方式（三种受控机制固定在类型 schema 里）、决定哪个 server 注入什么（那是 conf
`mcp.servers.<name>.credentials` 的事，缺省不注入）。

## 4.4 包内知识资产（knowledge/，可选——P1）

包可以携带 `knowledge/` 目录，安装/升级/启用时物化到全局知识库目录，卸载/禁用时清理：

```
<包>/knowledge/
  manifest.yaml
  upstream/*.md      # 上游导出的知识子集（可选）
  bianque/*.md       # 包作者手写的知识（可选）
```

`knowledge/manifest.yaml`：

```yaml
api_version: 1
pack: <包名>
docs:
  - { path: upstream/a.md, layer: upstream }
  - { path: bianque/b.md, layer: bianque }
```

每篇文档必须有 YAML frontmatter：`title` 必填；`layer` 可由 frontmatter 或 manifest
`docs.layer` 提供；`scope` 本期只允许 `global`（缺省）；`tags` 可选。

- **物化**：安装/升级/启用 → `knowledge.dir/packs/<包>/`（原子替换）；卸载/禁用 → 删除
  缓存目录并按文件路径清理向量索引，然后 `Rescan`。
- **可见性**：位于 `knowledge.dir` 根下，全局可检索；`ListDocs` 标 `Source=pack`、
  `Pack=<包名>`，不参与案例组键/折叠。
- **失败语义**：知识同步失败只告警，不回滚包安装/启停；reload/重装时重试。
- **校验**：manifest `api_version`/`docs` 非空、路径存在、frontmatter `title`/`layer`、
  `scope=global`；非法即 reload 失败。目录存在但缺 manifest = 失败（不留空壳）。

## 4.5 包内图表规则（render/charts.yaml，可选——P1）

包可以声明「工具结果 → 扁鹊 Report.ChartSpec」的确定性映射：

```yaml
api_version: 1
rules:
  - id: metrics-line
    match: { tool: insights_query_metrics }
    foreach: "$.results[*].charts[*]"
    chart:
      type: line
      title: "$.title"
      unit: "$.unit"
      series: "$.series"
      pointFormat: unix_ms
```

- `match.tool`：MCP 裸工具名；`foreach` 可选，受限路径只支持 `$`、`.field`、`[n]`、`[*]`。
- `chart.type`：`pie|bar|line|topo|timeline`；`title` 必填；`items`（pie/bar）、
  `series`（line/bar）、`nodes/edges`（topo）、`events`（timeline）。
- 值可以是字面量或受限路径；`seriesLabel` 用于 map 形态标签（缺省拼接 `k=v`）；
  `pointFormat`：`raw|unix_ms|unix_s`；`barValue`：`last|avg|max|min`。
- **结构化通道**：扁鹊 MCP 池开 `TextResult`，宿主只拿文本；工具服务在请求头
  `X-Kylin-Render: 1` 时于文本尾部附加 `bq-structured` JSON 块，runner 剥离后求值。
- **上限**：单报告 6 图、单图 6 系列、单系列 300 点；运行时未命中只跳过，装载期非法
  → reload 失败。

## 4.6 写工具声明（mcp/*.yaml 的 write_tools，可选——P2）

```yaml
name: kylin-insight
write_tools: [insights_pcap_start, insights_kb_add_case]
```

- `write_tools` 是治理元数据：这些工具**不得**出现在任何 `agent.yaml` 的 `tools.allow`
  （装载期 fail-fast）；写操作只走 `changes kind=mcp_tool` + 审批。
- 写工具必须同时出现在同文件 `tools` 清单；否则校验失败。
- `changes/*.yaml` 的 `kind: mcp_tool` 扩展（P2）：声明 `server/tool/params/fixed_args/
  verify_readonly_tools`；平台渲染为单行 `mcp:<server>/<tool> <json>`（固定参数 + LLM
  参数，JSON 键排序），审批后由平台代调，执行器逐字比对审批步骤原文。`verify_readonly_tools`
  只能引用同 server 的只读工具（不得在 `write_tools` 内）。
- 默认只读；`KYLIN_INSIGHTS_READONLY` 等上游开关仍可进一步收紧。

## 5. 硬性校验（配错 = 启动/重载失败，错误清单逐条定位）

| 规则 | 说明 |
|---|---|
| api_version 门 | 主版本不匹配失败 |
| 同层冲突 | route_keywords/symptoms 与其他包**同优先级**重复 → 失败 |
| 跨层警告 | 跨优先级重复 → 警告，高优先级胜出（决策链本就分层） |
| 消歧 keyword | 跨包重复一律失败（无优先级可仲裁） |
| workflow/ 保留 | 包内仅允许白名单 `workflow/system-patrol`、`workflow/perf-tuning`；编排链是平台内置，包只挂叶子专家 |
| 路径安全 | prompt_file/includes/ui.yaml 禁 `..`/绝对路径；交叉引用仅 `_shared/` 前缀 |
| 闭包锁 | `workflow/fault-diagnosis`（硬规则处置链入口）必须存在且锁定 |
| P0 锁定 | P0 红线条目必须显式 `pluggable: false`（安全红线不插拔） |
| 每级覆盖 | P0-P4 每级至少一个路由条目（全量包合并计算） |

## 6. 诊断链（chain.yaml）——包可自带编排流水线

一个领域包可以声明**一条诊断链**（`<包>/chain.yaml`）：线性只读诊断步骤 + 聚合报告；
`want_plan` 或聚合建议执行时，平台**自动衔接治理闭环**（方案→风险评估→审批→执行→验证，
复用 fault 链同一套 planAndApprove）——治理环节不归包管，审批铁律不变。

```yaml
# <包>/chain.yaml
slug: workflow/k8s-diagnosis      # workflow/ 前缀（chain.yaml 声明即白名单，跨包唯一）
name: K8s诊断链
route_priority: P1                # 链入口须可路由（禁 P0——红线是专家域）
route_group: container
route_keywords: [k8s诊断]
steps:
  - agent: specialists/k8s-collect     # 叶子专家（llm/stub；跨包引用合法；禁 engine）
    instruction: "采集集群事实：{{input}}"   # {{input}} 占位用户输入
  - agent: specialists/k8s-analysis
    instruction: "基于采集分析：{{input}}"
```

- 步骤失败/被禁 → 降级占位不阻塞（bottom gate 留痕）；链被禁 → 入口 miss 落兜底
- 校验：slug 跨包唯一、步骤叶子必须已注册、route_priority 必填且禁 P0

**包作者须知（结论合议层）**：平台带一个结论合议 Agent（`workflow/verdict-judge`）——多份专家报告
聚合后命中确定性触发门（建议互斥/置信度分裂/任一 low）时，它会逐份裁决（adopt/dispute/reject）、
校准综合置信度并输出面向用户的综合总结。**链顶 slug 在装载期被平台自动授予指向
`workflow/verdict-judge` 的派发边**——无需在 chain.yaml/agent.yaml 里声明（`workflow/`
命名空间保留，包侧也声明不了）；你包链的步骤报告与平台链一样参与合议。包作者**无需任何改动**：
不改 pack.yaml、不加路由词、不加配置——合议与治理一样归平台管（合议无执行权限，reject 仅在
wantPlan 路径阻塞自动进方案；门不命中/合议失败 fail-open 原样输出，包链行为不变）。

## 7. 能力边界（v1）

- 链=线性只读诊断流水线（v1）；扇出并行步骤、链嵌套暂不支持（后续按需扩展）。
- 巡检扇出成员列表仍为平台内置（scheduler 代码），包专家以独立意图入口/链步骤形态工作。
- 页面管**启停+重载**，文件管**定义**：禁用落库跨重启持久；重装同名包=重置启用；
  禁用立即生效（路由 miss 留痕、扇出剔除、链内兜底拦截），已运行会话不中断。
- 工具接入：在 `etc/config-*.yaml` 的 `mcp.servers` 挂新 MCP 服务（command/args 任意进程），
  专家 `tools.server` 引用即可。
- 凭证：包只声明类型前提与分发类型定义（§4.3）；实例录入、启停、测试、绑定到哪个 server
  全在平台侧（控制台「凭证」页 + conf `mcp.servers.<name>.credentials`）。

## 8. 迭代 Playbook（完整版规划 Phase F）

> 起跑模板：`docs/examples/k8s-pack-skeleton/`——拷进 `experts/` 改注释处即可；
> 每步跑 `make pack-lint`（与 reload 同一校验矩阵，本地/CI 可跑）。

### 8.1 常规迭代顺序（依赖方向决定）

```
MCP server 授予（tools.server）
  → 技能方法论（SKILL.md：version/provides/requires_mcp）
    → 专家装配（agent.yaml：skills[] 引用 + tools 授予 + 路由词）
      → 包前提（pack.yaml：depends_on/provides）
        → reload 热生效（控制台「重载专家包」，看影响面 Drawer）
```

- 改 **MCP 工具面**：若已装 tool_manifest，同步更新清单（tools/version），reload 时
  「声明面 vs 授权面」差集与 min_version 漂移会以警告暴露；
- 改 **技能**：升 version（breaking 先过 deprecated 两段式，见 8.2）；引用方影响在
  reload 响应 impact 里精确到专家（used_by）；
- 改 **agent.yaml 引用**：`{name, version}` 区间是**硬约束**（无挂摘时不满足=reload 400）；
  临时绕过用页面挂摘（整专家跳过区间校验），根治必须改文件并 reset 覆盖；
- 跨包冲突：同优先级路由词/技能重名=失败；跨层=警告；消歧 keyword 重复=失败。

### 8.2 breaking 变更与弃用两段式

1. **标记弃用**：SKILL.md `maturity: deprecated` + `deprecated.replaced_by` +
   `remove_after: YYYY-MM-DD`（窗口期被引用 → 仅警告，迁移不阻塞）；
2. **窗口到期**：仍被引用 → **reload 失败**（逼迁移）；无引用 → 允许删除文件。
   `provides` 多实现（技能卡「×N」）是选型提示，迁移时把引用方换到新实现后 reset。

### 8.3 CI 门禁（Makefile）

```make
make pack-lint   # 资产静态校验：./experts 优先，缺目录回退内嵌 seed（-json 供 CI 消费）
make check       # 完成度门禁聚合（fmt/vet/lint/race/cover）
make test && make web-test && make e2e   # 全量
```

PR 改 `internal/agents/seed/` 或 `experts/` 时至少跑 `pack-lint + go test ./...`。

## 9. 从会话提炼技能（Runbook 闭环）

成功的诊断会话可以直接沉淀为技能资产：会话详情页（状态=succeeded）点「提炼 Runbook」→
平台读取该会话的输入/环节报告/最终报告，LLM 生成 SKILL.md 草稿（mock 模式为确定性占位稿）→
人工确认名称/归属包/正文后入库 `experts/<pack>/skills/<name>/SKILL.md`，自动 reload 热生效。

与知识飞轮（`knowledge/cases/`）的分工：飞轮归档原始报告作案例语料（RAG 检索面）；
提炼产物进技能库（专家 `use_skill` 按需引用面）。入库技能默认 `maturity: experimental`、
`mode: on_demand`，请人工审校后再转 stable。

API：`POST /api/v1/sessions/:session_id/distill`（出草稿）、`POST /api/v1/skills`（入库，重复名 409）。
