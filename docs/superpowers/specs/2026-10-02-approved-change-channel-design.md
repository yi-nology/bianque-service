# 受审变更执行通道（ask-ops run_approved_command）+ hub 范式「诊断+处方+受审执行」设计

- 日期：2026-10-02
- 状态：**已实施**（同日批次九十四全量落地；拍板点按推荐项：工具对/编目缺省 ad-hoc+
  curated_only 可收紧/nonce 防重放/首批 db-ops+os-basics/IM 卡内批另立项。实施偏差见
  PHASE4_PLAN 批次九十四「进度」段：remediation 标记由 provides_changes 编目取代、
  auto_execute 未引入、post-verify 数据源查询与告警回写挂账二阶段）
- 对齐：docs/PHASE4_PLAN.md 批次九十四「修复半闭环 G3」（审批通过→受限自动执行→事后验证→回写）
- 落点三仓：主仓 bianque（裁决层）/ tools（执行层）/ hub（声明层）

## 0. 结论先行

1. **`run_approved_command` 今天不存在**——全仓 grep 零命中。本设计把它落为实名：ask-ops 新增
   `run_approved_command` / `run_approved_commands` 工具对（对称既有 `run_readonly_command(s)`），
   是**远程目标主机**的受审变更执行通道。
2. 设计锚点不是某个工具，而是平台既有 heal-plan 治理管线：
   `planAndApprove → submitForApproval → runApprovalGate（人工审批门）→ executeAndVerify（确定性执行+事后验证）`
   （internal/engine/scheduler/plan.go:24/82/180/239）。本设计把该管线的**执行段**分流：
   远端步骤走 ask-ops 受审通道，本地维持 terminal-assistant `shell_execute` 不变。
3. hub 侧「处方」已是半结构化体系（`recommendation.steps / requires_approval / decision /
   rollback_steps / request_type`，由专家 prompt 散文约束）；本设计升级为**编目变更块**
   （`changes/<slug>.yaml` + SKILL.md frontmatter `provides_changes`）：处方从散文变成
   可审计、参数化、平台可校验的资产——LLM 只能给参数，不能改命令本体。
4. 审批凭据基建**平台侧已在**（HMAC 一次性 token：approval_svc.go:114-117 signToken、
   repo_approval.go:103-109 原子核销、recovery.go:185 崩溃重推导）；**tools 侧全缺**
   （零 HMAC/签名代码）。核心新建件=工具侧执行凭据校验器+契约文档。

## 1. 现状盘点（勘探实证，file:line 为主仓相对路径）

### 平台侧

- 审批管线：plan.go:43-51 提审前三道前置（灾难黑名单 executors.ScreenSteps、
  RequiresExecution&&host 空拒、plan_hash 去重）→ plan.go:82 风险评估（change-control LLM
  与引擎基线取大，只升不降）→ plan.go:180 runApprovalGate（bq_approval 落行、
  EventApprovalRequested、阻塞 AwaitDecision、auto/full 模式 DecideSystem 代批、
  会话授权 consumeSessionGrant）→ plan.go:239 executeAndVerify（治理边断言→
  Gate.ConsumeToken 一次性核销→ 取 terminal-assistant shell_execute 包超时+审计门→
  executors.RealRun 确定性逐步执行不经 LLM→ 前后各采一次 ask-ops
  get_performance_snapshot→ post-verify）。
- 审批单模型：model.Approval（models.go:106-129）——Status pending|approved|rejected|
  expired|cancelled；RequestType kill|restart|package_install|fsck|delete|upgrade…；
  RiskLevel 1-4；L4 双确认短语；PlanHash 防原样重提；TokenUsedAt。
- token：HMAC-SHA256(cfg.Approval.Secret)，payload=approvalID|caseID|planHash|expiresAt，
  库存 sha256，核销原子 CAS（token_used_at IS NULL），重启后按行字段无状态重推导。
- 决策入口：HTTP `POST /api/v1/approvals/:id/decide`（biz/handler/bianque/bianque_api.go:316）；
  IM 只做推送+decisionLink 跳控制台（notifier.go:156-160），**无卡内决策回调**。
- 四模式 confirm|auto|plan|full（internal/engine/policy/policy.go:28-31）；审计门两插点
  （提审代批 plan.go:106-126；工具调用面 runner.go:752-764）。
- ask-ops 接线：stdio MCP 子进程（etc/config-analyzer.yaml:23-27）；凭证 staging 经
  BQ_SSH_CONFIG_DIR 注入（internal/credentials/stage.go:68）；引擎直取先例
  toolsForServer("ask-ops",["get_performance_snapshot"])（steps.go:419）。
- 处方协议：protocol.Report.Recommendation{Action(kill_and_restart|tune|none), Steps,
  RequiresExecution, RequiresApproval}+Rollback/RollbackSteps（report_types.go:107-112,422-443）。
- 事件：eventbus snake_case 完成态（approval_requested/decided/expired、
  operation_audited、execution_dryrun/degraded）。

### tools 侧（tools/ 相对路径）

- askops 12 工具全 ReadOnly() 注解；新增工具只动 Register 一条+handler 文件
  （askops.go:70-177）；catalog/manifest/selfcheck 自动生效。
- 只读守卫双层：结构层引号感知硬拒注入（readonly.go:179-232 splitPipeline/splitArgv/
  structuralReject）+ 语义层 argv[0] 白名单+逐二进制参数守卫（readonly.go:243-361）；
  **无变更类命令概念**；kubectlGuard 拒 secret 时文案已写 "approval path required"
  （readonly.go:739）——审批面被引用但未实现。
- 执行器成熟件：sshx.Dial（ProxyJump/密码链/known_hosts，dial.go:287-348）、
  Conn.BatchCap（随机定界符、超时部分输出、1MB 尾窗，batch.go:91-158）、
  buildReadonlyScript 组重定向+rc 标记（readonly.go:1131-1141）、tailCap 400 行/32KB。
- 参照件（terminalx）：AssessRisk low/medium/high（safety.go:162-184）、进程内一次性
  TokenStore TTL 300s tool/action/host 三绑定（safety.go:186-286）、外置规则 YAML、
  JSONL 审计（audit.go:57-102）、ConfirmEnvelope/CodeInvalidToken（result/result.go:53-60，
  tools↔主仓共用契约）。
- **缺失件**：HMAC/签名校验（零代码）、变更黑名单/分类、审批参数契约、askops 审计日志、
  非 ReadOnly 注解面。

### hub 侧（bianque-hub 相对路径）

- 8 包；专家=<slug>/agent.yaml+prompt.md，技能=skills/<n>/SKILL.md（frontmatter 仅
  name/description/mode/version/maturity/requires_mcp 六键，validator/main.go:123-130）。
- 处方现状：SKILL.md 正文散文（如 db-ops pg-triage SKILL.md:26-29 命令行内 code span）+
  prompt.md 输出铁律约束报告字段（perf-tuning/prompt.md:9 最全：action 枚举、
  requires_approval 恒 true、rollback_steps 与 steps 一一对应、confidence=low 禁入执行建议）。
- 治理红线（CONTRIBUTING.md）：治理环节归平台仓（:4-5、:109-110 包侧不写 approval/execute
  治理节点）；报告协议字段语义不许自创（:141）；「变更类动作一律进建议面，不处方化执行」（:80-82）。
- validator 五层校验+两个可复用机制：frontmatter 扩键（skillFront）、mountChecks 交叉核对
  （技能 requires_mcp 的 server 必须被挂载专家 tools 授权，main.go:163-176,585-609）；
  main.go:30 注释「改这里须同步扁鹊 PACK_GUIDE」。
- 开放键先例：requires_mcp 是「扁鹊扩展键，其他运行时可忽略」（README.md:49-51）。
- mcp/ 独立契约文件先例（k8s-ops/mcp/k8sgpt.yaml，含「变更面，包白名单不含」标注）。

## 2. 总体架构

```
hub（声明层）              平台（裁决层）                         tools（执行层）
changes/<slug>.yaml   ←seed-sync←  编目注册（packs 装配）
      │ 提供 change_ref+params 词表
      ▼
专家报告 change_ref+params ─→ planAndApprove（既有：黑名单/风险/planHash）
                              ▼
                        runApprovalGate（既有 bq_approval）
                        审批卡：编目出处+参数代入后命令全文+回滚+只读验证
                              ▼ 人批（console decide / IM 链接跳转）+ auto_execute
                        核销凭据 ConsumeToken（既有）+ 派发时现签执行凭据
                        （host+cmdHash+nonce 绑定，只传不存）
                              ▼ executeAndVerify 执行器分流
        远端步骤 ─────────────────────────────→ ask-ops run_approved_command
        本地步骤 → terminal-assistant shell_execute（不变）   token 校验+黑名单复查
                                                              +sshx 执行+JSONL 审计
                              ▼ post-verify（只读快照+Prometheus，批次九十四既定）
                        回写：CaseStep.ReportJSON / 告警关联核销 / bq_event
```

开放问题（实施前核实）：terminal-assistant 的部署形态决定现行 executeAndVerify 对远端
host 的实际执行位置——若其本就是远端形态，本设计的「分流」退化为「统一执行面+凭据强化」，
分流点逻辑不变。

## 3. 详细设计

### 3.1 批 A（tools 仓）：ask-ops run_approved_command

新文件 tools/servers/askops/approved.go（+audit.go）。工具对
`run_approved_command` / `run_approved_commands`（批量 ≤10 条，对称 readonly 对）。

入参 schema：host（必填）、commands（必填 string[]，逐条单命令）、approval_id（必填）、
token（必填）、timeout_s（可选，clamp 同 readonly）。

处理流水：

1. **解封执行凭据**：token = base64url(payload) + "." + base64url(HMAC-SHA256)；
   以 env `BQ_APPROVAL_SECRET` 复验 MAC。
2. **绑定校验**：expires_at 未过期；host == payload.host；
   canonical(commands) == payload.cmd_hash（口径见 §3.4）；nonce 进程内未见（防同进程重放）。
3. **变更黑名单复查**：terminalx safety.go 灾难正则集平移（rm -rf /、mkfs、dd of=/dev/*、
   fork 炸弹等）——平台 ScreenSteps 已挡一道，工具侧二道，双黑名单。
4. **执行**：复用 sshx Dial/BatchCap + 随机定界符 + 组重定向/rc 标记 + 超时部分输出 +
   tailCap；本地路径 BatchLocalStatusCap。结构层保留「引号感知词法+拒命令替换/控制字符/
   换行」保逐条单命令不变式；管道/重定向不再硬拒（审批文本即执行文本），但编目模板
   （§3.3）校验仍拒——保守起步。
5. **输出**：对齐 runReadonlyPayload 形态，附 approval_id 与逐条 rc。
6. **审计**：JSONL（平移 terminalx audit 模式）：approval_id/nonce/host/命令摘要/
   confirmed=true/逐条 rc/时间戳。

注册与暴露面：**不得用 serverkit.ReadOnly()**（保持缺省 destructive=true）；工具描述写明
「需平台审批执行凭据，Agent 不得直呼，无凭据时返回指路信封」。ask-ops seed 白名单
（_shared/ask-ops.yaml 钉死 10 工具）不含它→缺省所有专家/问答 Agent 不可见；引擎经
toolsForServer 直取（get_performance_snapshot 先例）。无 token/无效 token 返回
result.ConfirmEnvelope 风格错误（CodeInvalidToken 先例），文案指路「处方 requires_approval
→平台审批→获得执行凭据」——把 readonly.go:739 的 "approval path required" 文案变成真实出口。

### 3.2 批 B（主仓）：执行器分流+执行凭据+审批卡+auto_execute

1. **执行凭据与核销凭据两分离**：
   - 核销凭据（既有，不动）：ConsumeToken 原子 CAS，payload 由审批行字段可重推导，
     崩溃恢复（recovery.go:185）语义保留。
   - 执行凭据（新增）：派发时现签、只传给工具不落库明文——payload =
     approvalID|caseID|cmdHash|host|nonce|expiresAt，同 BQ_APPROVAL_SECRET 密钥。
     一次性由「平台先核销后派发」保证（现行顺序已如此，plan.go:247 在执行前）；
     nonce 为工具侧同进程防重放二道。
2. **执行器分流**：executeAndVerify 取 MCP 工具处（plan.go:284-295）按步骤 host 分流——
   远端组装 ask-ops run_approved_command 调用（带执行凭据），本地维持 shell_execute；
   RealRun 逐步确定性执行骨架不变（分流对 RealRun 透明：注入「步骤→执行器」解析函数）。
   依赖方向合规：分流逻辑落 scheduler/executors 既有位（engine 不依赖 service 红线不新增）。
3. **审批卡渲染增强**：change_ref（编目出处+版本）、参数代入后命令全文（批准即所见）、
   rollback_steps、verify_readonly、request_type/risk。decide 端点新增 `auto_execute`
   （PHASE4 九十四既定语义），与 policy auto 模式矩阵正交。
4. **事件**：复用 approval_requested/decided、execution_result/error；新增 eventbus 常量
   `remediation_executed`（snake_case 完成态）——回执 payload 含 change_ref/host/逐条
   exit 汇总/是否编目。
5. **conf/凭证**：approval 段新增 `curated_only`（缺省 false）；凭证 staging 契约
   （tools/docs/contracts/credential-staging.md + internal/credentials/stage.go）补
   BQ_APPROVAL_SECRET 注入——密钥不进 LLM 上下文（BQ_SSH_CONFIG_DIR 同例）。
6. **锁纪律**（AGENTS.md 共享锁教训）：decide 落库→派发 MCP 调用链不得持 approval 共享锁；
   现签执行凭据在锁外。
7. **编目注册**：报告 change_ref 解析——平台按已装包（agents packs 装配+seed）查编目、
   代入 params 渲染命令；planHash/审批卡均以**渲染后命令**计。查不到 change_ref 的自由
   steps 仍可提审（卡上标「未编目」）；`curated_only: true` 站点可拒未编目执行。
8. PACK_GUIDE 增 §4.2.5「变更块契约」（装包≠开洞条款对齐 §4.2.1）。

### 3.3 批 C（hub）：编目变更块资产+validator 第 6 层

新资产 `changes/<slug>.yaml`（mcp/ 契约文件先例）：

```yaml
api_version: 1
slug: pg-kill-idle-backend
title: 终止 idle in transaction 后端
request_type: kill            # 对齐平台 Approval.RequestType 枚举
risk: 3                        # 1-4 对齐 RiskLevel
rollback: 连接级动作，无需回滚
verify_readonly:               # 变更后只读验证（走 run_readonly_commands）
  - "sudo -u postgres psql -c \"SELECT count(*) FROM pg_stat_activity WHERE state = 'idle in transaction'\""
params:
  - { name: pids, kind: string_list, required: true }
commands:                      # 模板：{{pids}} 逐个展开；每条单命令、结构层合法、拒管道重定向
  - "sudo -u postgres psql -c \"SELECT pg_terminate_backend({{pid}})\""
```

- SKILL.md frontmatter 新键 `provides_changes: [<slug>]`（复刻 requires_mcp 开放键先例，
  其他运行时可忽略）；专家 prompt.md 输出铁律扩展：处方优先
  `recommendation.change_ref = <slug> + params`，自由 steps 仍允许（平台侧标「未编目」）。
- validator 第 6 层（mountChecks 模式扩展）：change slug 跨包唯一；commands 模板过结构层
  词法校验（管道/重定向/控制字符/命令替换拒）；params 引用完备（{{}} 引用的参数必须
  声明、required 参数无缺省）；request_type/risk 枚举对齐平台；挂载交叉核对——技能
  provides_changes 的执行面必须落在挂载专家 tools 授权内。
- 治理：变更块**缺省惰性**——装包只登记编目，装包≠开洞；执行面激活仍受站点 conf
  （ask-ops server enabled）+ 审批门 + curated_only 三重控制。
- CONTRIBUTING 增硬规则 10：变更块纪律（治理环节仍归平台、包侧只声明编目；报告协议
  字段语义不自创原则延伸到 change_ref）。
- 首批参考变更块：db-ops `pg-kill-idle-backend`（pg-triage 处方参照系最全）+ os-basics
  一个 tune 类（如 sysctl 调参）。
- 单源纪律：内容改动一律 hub→seed-sync→pack-lint→go build，主仓 seed 只是快照。

### 3.4 契约单源（两仓无法互相 import）

新契约文档 tools/docs/contracts/approval-token.md：token 封装格式、canonical 口径
（**cmdHash = sha256("\n".join(commands))**，commands 为平台渲染后逐条原文）、golden
vectors（平台 Go 测试与 tools Go 测试各嵌同一组向量字符串，CI 双侧校验保同源）；
PACK_GUIDE §4.2.5 与 validator main.go:30 同步铁律沿用。

## 4. 安全考量

- **approve-what-you-execute**：cmdHash 绑定渲染后命令全文；审批后无任何路径改写
  （编目模板进一步让 LLM 只能给参数）；审批卡展示的文本=执行文本。
- **防直呼**：工具不在任何缺省 allow 白名单（seed 钉死 10 工具不含它）+ 执行凭据校验
  双保险；无凭据明确信封指路审批流。
- **防重放**：expires_at 拒 + nonce 同进程去重 + 平台侧一次性 CAS 核销（先核销后派发）。
- **双黑名单**：平台 ScreenSteps（提审前）+ 工具侧灾难正则（执行前）。
- **密钥面**：BQ_APPROVAL_SECRET 经凭证 staging env 注入子进程，不进 LLM 上下文。
- **审计三层**：bq_event（approval_decided/remediation_executed）+ CaseStep.ReportJSON +
  工具进程 JSONL。
- **L4/审批人分离/L4 双确认/过期 deny-by-default**：全部复用既有审批平面语义，不另起炉灶。

## 5. 兼容与治理

- 存量 8 包零影响（新键全可选，validator 向后兼容）；纯诊断专家 action=none 语义不动。
- 批次编号：PHASE4 九十四=修复半闭环即本设计主体；九十三已撞（IM 通道实落），按
  「编号撞车顺延」协议处理，PHASE4_PLAN 文本随批 A 更新（实际占号落地时以 CHANGELOG 为准）。
- e2e：新增段（mock LLM：处方→审批→auto_execute→localhost 执行无害命令（如 touch
  /tmp 标记）→post-verify→remediation_executed 断言）；端口纪律按 AGENTS.md
  （外层 BQ_E2E_PORT 避开 8934-8942 沙盘段）。

## 6. 实施切分

| 批 | 仓 | 内容 |
|---|---|---|
| A | tools | approved.go+audit.go、执行凭据校验、变更黑名单、契约文档+golden 向量、表驱动+进程内冒烟测试 |
| B | 主仓 | 执行凭据现签、执行器分流、审批卡增强+auto_execute、remediation_executed 事件、conf/凭证注入、PACK_GUIDE §4.2.5、架构检查 |
| C | hub | changes/ 资产+frontmatter+validator 第 6 层+CONTRIBUTING 硬规则 10+首批两个参考变更块 |
| D | 主仓 | e2e 新段、CHANGELOG、PHASE4_PLAN 撞车更新 |

## 7. 拍板点

1. **工具对形态**：run_approved_command+批量形态（对称 readonly 对，推荐）/仅批量单工具。
2. **编目治理强度**：缺省 ad-hoc 允许+站点 curated_only 可收紧（推荐）/一律仅编目/
   不做编目（hub 范式扩展示减为纯平台批）。
3. **执行凭据深度**：nonce 同进程防重放二道（推荐，成本一段内存 LRU）/仅无状态校验。
4. **首批变更块落点**：db-ops+os-basics 各一（推荐）/仅 db-ops。
5. **IM 卡内一键批**（决策回调进 IM，高频受审执行下价值大）：本批维持「链接跳控制台」
   现状、另立项（推荐）/顺势纳入。
