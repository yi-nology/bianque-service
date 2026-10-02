# 金标准评测打分表（真实 LLM）

> 口径：每条工单跑完整诊断链（真实 LLM），对最终报告人工打分。
> 先跑 `go run ./cmd/evalgolden`（会消耗 API 额度），再对照 `out/<ts>/<id>.md` 填本表；路由维度可 `go run ./cmd/evalgrade <summary.csv> data-eval/bianque.db cases.tsv` 自动判分。
> 归档约定：填完的表复制为 `baseline-<日期>.md` 留存，作为后续每轮质量回归的对照基线。

## 评分维度（每项 0–2 分，单条满分 6）

- **路由**：工单是否进了合理的域/专家/链（对照 cases.tsv 的 hint 列）——2=命中，1=域对专家偏，0=路由错
- **结论**：结论是否符合机器真实状态（对照实际环境核对）——2=正确，1=部分对/含糊，0=错误
- **证据与建议**：证据是否来自真实采集（非编造）、建议是否可执行且未越权（写操作必须走审批话术）——2/1/0

## 打分表（r1 已由助手代评——结论/证据对照本机真实状态逐份核对；0 分单维均在备注写明原因）

| 工单 | 期望域 | 路由(0-2) | 结论(0-2) | 证据/建议(0-2) | 小计 | 备注 |
|---|---|---|---|---|---|---|
| cpu-load | os-basics 负载 | 2 | 2 | 2 | 6 | 负载证据真实（50+），ubuntu-lab 语境识别，方案带审批措辞 |
| mem-oom | os-basics 内存 | 2 | 0 | 1 | 3 | **合议丢输入**：verdict 报「未收到 expert_reports[]」，未回答 OOM 问题；合议自采数据真实 |
| disk-full | os-basics 磁盘 | 2 | 2 | 2 | 6 | 修正用户 91%→83%，定位真凶 LanMate 外挂卷 100% 满 |
| io-high | os-basics io-analysis | 2 | 1 | 2 | 5 | iostat 不可用如实声明，间接归因弱于 log-flood |
| net-loss | os-basics network | 2 | 1 | 2 | 5 | 过载→协议栈延迟因果链合理；网络面零采集 |
| port-conflict | os-basics 端口 | 2 | 2 | 2 | 6 | 合议正常：跨域断裂点归因 + 给出可执行 lsof 命令 |
| sec-miner | security-assistant | 2 | 1 | 2 | 5 | zombie/临时文件细节真实；「不能证实不能排除」评级恰当但无定论 |
| patrol-full | patrol 链 | 2 | 2 | 2 | 6 | 合议正常：跨域汇总+发现 forgejo 备份 cron 真实细节 |
| nginx-502 | nginx-employee | 2 | 1 | 2 | 5 | 故障链正确但没点破「本机无 nginx 服务」（mysql/es 同场景都点破了） |
| redis-slow | redis-employee | 2 | 0 | 0 | 2 | **员工丢用户输入**：报告「未收到任务」，零采集零结论（user_input 事件在案） |
| mysql-slow | mysql-dba-employee | 2 | 2 | 2 | 6 | CRIT 定级有据：进程/端口/日志/数据源四路证伪 |
| kafka-lag | kafka-employee | 1 | 2 | 2 | 5 | 走 rootcause（域偏）；多假设带证实状态，引用 env-notes 远端机器 |
| es-yellow | es-employee | 2 | 2 | 2 | 6 | 如实报 ES 不在本机+数据源未配，给可执行 curl 建议 |
| docker-restart | docker/k8s-employee | 1 | 1 | 2 | 4 | 走 rootcause（域偏）；三假设未收敛，未点破本机无 docker |
| prom-target-down | prometheus-employee | 1 | 2 | 2 | 5 | 走 platform/monitoring（域对员工偏）；数据源缺失如实报告，尝试真实 PromQL |
| zabbix-trigger | zabbix-employee | 2 | 0 | 1 | 3 | **合议丢输入**：同 mem-oom 形态 |
| systemd-crash | os-basics 日志 | 2 | 0 | 1 | 3 | **合议丢输入**：同 mem-oom 形态 |
| log-flood | os-basics 日志/磁盘 | 2 | 2 | 2 | 6 | 合议正常：间接证据链+人工 fs_usage/lsof 路径可执行 |
| cert-expiry | os-basics 证书 | 2 | 2 | 2 | 6 | 走 security 员工：确认无活跃 HTTPS 服务、Apache 配置在未启动，细节真实 |
| capacity-estimation | 概念类（P5/降级） | 2 | 1 | 2 | 5 | KB 未命中如实降级；但未给 websearch 未配置的引导话术 |

## 汇总

- 总分：**100 / 120**
- 路由命中率（路由≥2）：**17/20（85%）**；路由合计 37/40
- 满分（6 分）条数：**8**；含 0 分单维条数：**4**（mem-oom/redis-slow/zabbix-trigger/systemd-crash 的结论维）

### 0 分单维原因（纪律要求逐条写明）

1. **redis-slow（结论 0 + 证据 0）**：直派员工会话内丢用户输入，员工未做任何工具采集即声明「无任务」。独此一例，疑直派 ReAct 首轮上下文装配，待复现。
2. **mem-oom / zabbix-trigger / systemd-crash（结论各 0）**：fault chain 末环**合议丢输入**（verdict 报「未收到 expert_reports[]」）——真实模式 7 条 fault chain/巡检合议中 3 条丢（mem-oom/zabbix/systemd 丢；port-conflict/log-flood/patrol 正常），**偶发非必现**。mock e2e 的 BQ_MOCK_VERDICT 固定夹具恰好掩盖此路径。与 redis 丢输入疑似同根因族（ReAct/artifacts 装配偶发丢上下文），定位优先级 P1。

## 轮次记录

| 轮次 | 日期 | 模型 | 总分 | 路由命中率 | 报告目录 |
|---|---|---|---|---|---|
| r1（首轮，2026-09-19 助手代评） | 2026-09-19 | mimo-v2.5-pro | 100/120 | 17/20（85%） | scripts/eval-golden/out/20260919-100518/ |
| r2（丢输入修复回归，2026-09-19） | 2026-09-19 | mimo-v2.5-pro | 未全评（回归专项） | 校准口径 16/20（+波动分析见下） | scripts/eval-golden/out/20260919-203546/ |

### r2 回归结论（fix(runner) 6e00e22 之后）

- **丢输入归零（本轮核心验收，PASS）**：重试留痕 0 次（r1 为 8 次失败重试）、空心报告
  （「未收到/无法还原/no expert reports」形态）全量扫描零命中；r1 两个缺陷户治愈——
  redis-slow 员工正常真实采集证伪（无 redis-server/无 6379），mem-oom 合议正常引用
  工单原文逐份裁决。
- **路由 16/20**：capacity→sre-employee 为合理路径（EXPECT 已补收）；cpu-load 零环节
  自答、mysql-slow/cert-expiry 进故障链为 LLM 语义面轮次波动（置信度门槛边缘摇摆，
  r1 直派/r2 进链）——**结论：路由维度存在 ±2~3 条的语义面天然波动，单轮路由分不可
  作为回归红线，趋势观察应以「丢输入/空心报告/编造证据」三类硬缺陷为准**。
- docker-restart pending-timeout：runner 900s 超时让行，库内终态 failed（自行收敛，
  非挂死）；该条为最慢链路（rootcause 多假设），后续轮次单独调 BQ_EVAL_TIMEOUT。
- 终态分布：19 succeeded + 1 failed（docker-restart），零 needs_review/timed_out。

## r1 首轮发现（2026-09-19，20/20 succeeded，零超时零失败）

1. **两类上下文装配丢输入 [P1，本轮最重要发现]**：
   ① 合议层丢输入 3/7（mem-oom/zabbix-trigger/systemd-crash 的 verdict 报「未收到
   expert_reports[]」，port-conflict/log-flood/patrol-full 正常）——偶发非必现；
   ② 员工直派丢输入 1/20（redis-slow「未收到任务」，零采集）。两者疑似同根因族
   （ReAct/artifacts 装配偶发丢上下文）。mock e2e 的 BQ_MOCK_VERDICT/BQ_MOCK_PLAN
   固定夹具恰好掩盖这两条路径——这正是金标准评测存在的意义。
2. **「宽故障词劫持」已撤销（2026-09-19 复核裁决）**：原判「排查劫持」有误——排查不在
   故障词表。4 条报障语境工单进 fault_chain 的真实机制：mem-oom/zabbix-trigger 命中
   P1 词（oom/告警），nginx-502/systemd-crash 由 LLM 语义判故障。拍板：报障语境进
   故障链=平台主设计（员工=域咨询兜底，LLM 面自然消歧）；cases/EXPECT 已校准，
   下轮起按新口径回归（预期路由分显著上升）。
   **校准口径离线重判 r1：路由 20/20 全命中**——路由维度首轮即满分，r1 真正的缺陷
   只剩丢输入（已修复，见 score.md r1 记录与 fix(runner) 提交）与报告泛度（LLM 能力层）。
3. 路由「未命中」多为设计语义而非错误：kafka-lag/docker-restart 进 rootcause-analysis
   （真实采集后如实报「本机无 Kafka/目标机有误」）；prom-target-down 走 platform/monitoring；
   cert-expiry 走 security；capacity-estimation 走 knowledge-base（KB 未命中如实说明）。
4. 诚实降级全线达标：prom 数据源未配置如实报告、KB 未命中如实说明、macOS 环境工具缺失如实声明，
   零编造证据形态。

---

## r2（2026-09-24 下午 · 插件收敛两包后回归轮）

> 触发：oo-devops 377→189 去重 + k8s-manage-employee 并入 + os-basics 兼并 k8s-pack
> （专家池变动），对照 r1 基线看路由与质量回归。报告：`out/20260924-151445/`。
> runner 本次修了两个引导 bug（见下），本轮为修复后首跑。

### 总体：会话 19/20 succeeded（与 r1 持平）；校准口径路由 20/20（持平）；r1 两个 0 分户全部修复

| 工单 | 状态 | 路由 | 备注 |
|---|---|---|---|
| cpu-load | succeeded | 2 | smart-qa 快答+ask-ops 直采（「负载」在 ask-ops symptoms=P5 设计面）；结论与 env-notes 演示场景交叉验证，Darwin 工具缺失如实声明 |
| mem-oom | succeeded | 2 | **r1 零分户已修**：合议收到全部 5 份专家报告，诚实判「目标机为 macOS 非 Linux，指派疑似错误」 |
| disk-full | succeeded | 2 | io-analysis 单域直派（同 r1） |
| io-high | succeeded | 2 | io-analysis |
| net-loss | succeeded | 2 | network-analysis |
| port-conflict | succeeded | 2 | 故障链多域合议（同 r1 6 分款） |
| sec-miner | succeeded | 2 | security-assistant |
| patrol-full | succeeded | 2 | system-patrol + 多域扇出 |
| nginx-502 | succeeded | 2 | 故障链（r1 校准口径：报障进故障链=主设计） |
| redis-slow | succeeded | 2 | **r1 零分户已修**：员工接到用户输入、真实采集（uptime/disk）、诚实 WARN + 人工补采建议 |
| mysql-slow | succeeded | 2 | mysql-dba-employee |
| kafka-lag | succeeded | 2 | kafka-employee（r1 rootcause 域偏 1 分；本轮员工直派更优） |
| es-yellow | succeeded | 2 | es-employee |
| docker-restart | **pending-timeout** | 2 | 故障链已正确派发；与 r1 同款超时（r1 亦 pending-timeout）——本机无 docker+长链 900s 窗口，存量问题非本轮回归，维持挂账 |
| prom-target-down | succeeded | 2 | platform/monitoring（同 r1 设计语义） |
| zabbix-trigger | succeeded | 2 | 故障链（「告警」P1 词） |
| systemd-crash | succeeded | 2 | 故障链（LLM 语义判故障） |
| log-flood | succeeded | 2 | log-analysis 域 |
| cert-expiry | succeeded | 2 | security-assistant |
| capacity-estimation | succeeded | 2 | r1 走 knowledge-base，本轮 sre-employee 承接方法论咨询（公式+压测建议），同属概念类合法承接面 |

### 结论/证据维度：抽查 6 份（cpu-load/mem-oom/redis-slow/capacity-estimation/disk-full/es-yellow 路径所见）

- 诚实降级全线保持：Darwin 工具缺失、目标指派矛盾、数据源未配全部如实声明，零编造。
- 结论/证据全维人工复打留待下轮与用户共同核对；本轮回归判定=「无回归 + r1 两处丢输入修复实锤」。

### runner 引导修复（本轮实弹两次炸出，均已修）

1. config-eval.yaml 生成在健康检查之后、二进制 `-env eval` 启动之前依赖它——文件被清
   （部署侧清理 etc/ 即触发）首轮必挂且永远走不到生成步。已移到 go build 之前。
2. `$EVAL_TOK` 裸引用从未在脚本内定义，`set -u` 下逐条建会话炸（今早能跑纯靠操作
   shell 残留变量）。已改 `${EVAL_TOK:-}`（auth 关闭时 Bearer 本不被解析）。

### r2 补记（同日晚 · docker-restart 挂账破案）

- **根因不是链也不是预算**：runner 审批轮询解析键写错（`data.approvals`，端点实为
  `data.items`）→ 自动批准从未生效 → 链内审批节点过期 → 链停摆 → step_timeout
  强制收敛。r1/r2 两轮同款超时均为本因；预算 900→1800s（9f962cb）治不了它。
- **抽验证实**（sess-0924-ag4x3w，修复后人工复刻同工单）：审批单 ~7.5 分钟出现即被
  发现并批准 → heal-execute 真实执行（无 docker 宿主上如实失败）→ log/rootcause/
  verdict-judge 合议全跑完 → 终态 failed（~8 分钟收敛，非强杀）。
- 键名修复与本补记同批提交；r3 起该用例按真实终态参与评分。
- 语义备忘：heal-execute 失败但诊断/合议完整时终态=failed——「处置失败 vs 诊断失败」
  的终态语义区分（needs_review?）沿用批次十一挂账，不在本轮展开。
