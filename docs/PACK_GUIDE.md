# 领域包编写指南（平台扩展点契约）

bianque 是通用诊断平台：核心=引擎（路由/编排/审批/报告）+ 控制台 + 工具底座（MCP），
**专家=外置内容包**。新领域（k8s、MySQL、中间件……）接入 = 放一个领域包目录 + 挂 MCP
工具服务，平台代码零改动。本指南是包格式的对外契约（spec：`docs/superpowers/specs/2026-09-10-pluggable-experts-design.md`）。

## 1. 目录布局

```
experts/                        # 领域包根（experts.dir 配置，默认 ./experts）
  _shared/                      # 平台级（随种子分发，一般不改）
    agents.yaml                 #   api_version + route_groups 合法组清单
    scheduler.yaml 等           #   平台链条成员/治理节点 def（fault-diagnosis/heal-plan/ask-ops…）
    prompts/*.md                #   跨包共享 prompt 段
  os-basics/                    # 一个领域包一个目录
    pack.yaml                   # 包清单
    disambiguation.yaml         # 本包消歧规则（删包即连同卸载）
    io-analysis/                # 一个专家一个目录（目录名=slug 尾段）
      agent.yaml                # def + 路由条目合并声明
      prompt.md
      ui.yaml                   # 可选：extra_fields（名册卡片键值增强）
```

首次启动目录缺失/为空时自动落盘内嵌种子参考包（幂等，只补缺不覆盖已有文件）。
改了包文件后无需重启：控制台「专家」页点**重载**即热生效（校验失败 400 带逐条清单，
旧视图继续服务）。

## 2. 包清单 pack.yaml

```yaml
api_version: 1        # 契约版本门：与平台不兼容主版本 → 校验失败
name: k8s
version: 0.1.0
description: K8s 诊断领域包
```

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
tools: [{server: kyaiops-tools, allow: []}]   # allow 空=该 MCP server 全部工具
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
      SKILL.md                  # frontmatter(name/description) + 方法论全文
_shared/skills/                 # 平台共享技能（如 diagnosis-sop 通用 SOP）
    log-analyzer-diag/
```

- **组合（两级）**：
  1. 文件基座：专家 `agent.yaml` 的 `skills: [名字]` **跨包自由引用**（全局唯一名字空间）——
     k8s 专家 = 诊断 SOP（共享）+ k8s 采集方法论（包内）
  2. 页面挂摘：控制台「挂摘技能」勾选覆盖文件基座（DB 覆盖层，**立即生效**不重启；
     `reset` 回文件基座）。文件管定义、页面管运行时组合。
- **校验**：引用存在性（悬挂=启动/重载失败，错误定位到 slug+技能名）；技能名全局唯一。
- **生效**：改技能文件/改引用 → 控制台「重载」热生效（技能库随快照整体替换）；页面挂摘保存即生效。
- **注入机制（frontmatter `mode:`，缺省 `static`）**：
  - `static`（默认）：引用技能全文拼进系统提示——SOP/流程型技能适用
  - `on_demand`：系统提示只注入**技能清单**（名+描述），LLM 判断任务相关后经 `use_skill`
    工具按需取全文——检测/参考型技能适用，技能多/大时不撑爆系统提示（agentkit 渐进披露）
- **独立管理页**：控制台「技能」Tab——名册（mode/来源/被引用专家）+ mode 切换
  （写回 SKILL.md frontmatter + 自动重载）+ 全文查看/编辑（frontmatter 平台保留，
  `POST /api/v1/skills/content` 围栏替换正文 + 自动重载）；API：`GET /api/v1/skills`、
  `POST /api/v1/skills/mode`。MCP 工具底座：「MCP」Tab 清单（命令/enabled/工具列=授予
  关系推导/授予关系反查；`GET /api/v1/mcp`）+ 运行时启停（`POST /api/v1/mcp/enabled`）——
  禁用=派发时该 server 工具不可见（Pool 进程保留、agent 会话内如实降级）；conf 层
  `enabled: false` 仍是硬关，运行时不可启用（需改配置重启）。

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

## 7. 能力边界（v1）

- 链=线性只读诊断流水线（v1）；扇出并行步骤、链嵌套暂不支持（后续按需扩展）。
- 巡检扇出成员列表仍为平台内置（scheduler 代码），包专家以独立意图入口/链步骤形态工作。
- 页面管**启停+重载**，文件管**定义**：禁用落库跨重启持久；重装同名包=重置启用；
  禁用立即生效（路由 miss 留痕、扇出剔除、链内兜底拦截），已运行会话不中断。
- 工具接入：在 `etc/config-*.yaml` 的 `mcp.servers` 挂新 MCP 服务（command/args 任意进程），
  专家 `tools.server` 引用即可。
