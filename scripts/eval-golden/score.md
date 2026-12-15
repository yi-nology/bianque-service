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
| r3（网关直连复跑+20 环境补跑，2026-12-12/13 助手代评·终评） | 2026-12-12 | 主轮 qwen3.8-flash-2（网关）+ 4 例补跑 Qwen4-35B-A3B-FP8（20 环境 vLLM） | **130/138（23/23）** | 16/20（校准口径 18/20） | scripts/eval-golden/out/20261212-214416/ |
| r4（20 环境 vLLM 全量轮，2026-12-13 助手代评） | 2026-12-13 | Qwen4-35B-A3B-FP8（20 机 vLLM GB10，独立 bundle 跑法） | **128/138（23/23）** | 20/23（87%） | scripts/eval-golden/out/20261213-012404/ |
| r6（深度迭代轮·路由/取证面/标题召回三线接管验证，2026-12-15 助手代评） | 2026-12-15 | Qwen4-35B-A3B-FP8（20 机 vLLM，本机直连+BQ_EVAL_BIN 隔离） | **122/138（22+1failed）** | 19/20（95%，历史最佳） | scripts/eval-golden/out/20261215-000732/ |
| r7（深度优化迭代轮·r6 协议/组装/失败留存根修验证，2026-12-15 助手代评） | 2026-12-15 | Qwen4-35B-A3B-FP8（20 机 vLLM，BQ_EVAL_BIN 隔离+8957） | **134/138（22+1failed）** | 20/20（100%，历史最佳） | scripts/eval-golden/out/20261215-1545-r7t/ |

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

---

## r3（2026-12-12 晚 · 内网 LLM 网关直连轮——OPENAI key 金标准复跑挂账清偿）

> 触发：挂账「OPENAI key 金标准复跑」（金标准停 09-24）。链路=内网网关
> tokens.kylinos.cn（ssh -L 隧道 + bq-llm-proxy 排队代理吸收掉线窗）→ 9081。
> 报告：`out/20261212-214416/`（主轮全量 23 工单 21:44→23:49，2h05m）。
> 前置废跑：同日 18:19 首跑被隧道掉线波打废（19/23 为 EOF 降级占位，不入评分），
> 链路修复后 21:44 重跑 = 本 r3 主轮；主轮 4 例网关损伤 → 12-13 凌晨按用户令
> 切 20 环境（vLLM Qwen4-35B-A3B-FP8）补跑终评。

### 总体：**23/23 succeeded 全真报告**（终评）；主轮 19 例网关后端 + 4 例补跑 20 环境后端

硬缺陷三类扫描（r2 定的红线口径——单轮路由分不作回归红线）：

- **丢输入：0**（r1 两形态零命中——mem-oom/zabbix/systemd 合议收全、redis 员工接单，
  fix(runner) 6e00e22 修复保持两轮）
- **编造证据：0**（助手核验本机实况逐条过：docker 三端口映射 19082→80/15432→5432/
  13306→3306 逐字、nginx error.log 16 行全 `[emerg]` 逐字、swap 22.1G/22.5G 与
  Data 卷 81%、`/` 14%、hw.ncpu=10 实测吻合、openclaw `launchctl` 现场仍 exit=78
  在循环、awesun network-changed 刷屏仍在）
- **空心报告：主轮 4 例（网关 EOF/超时损伤，非 runner 缺陷）→ 补跑后清零**：
  io-high、mysql-slow（专家域 EOF 全降级 1KB 占位）、disk-full（第 6 步变更命令
  EXECUTION_TIMEOUT）、consensus-divergent-signals（事件静默 10m 编排中断收敛 failed）
  ——12-13 凌晨 20 环境 `-only`/续跑补跑全部产出真报告（见下「补跑纪实」）。另
  mem-oom/docker-restart/port-conflict/patrol-full/consensus×2 主轮各带 1-3 个域级
  EOF——报告本体完整，损伤已由合议如实裁为覆盖缺口（reject/否决处理），不扣结论正确性

### 打分表（r3 终评 23/23；助手代评，结论/证据对照本机真实状态核验；★=20 环境补跑行）

| 工单 | 期望域 | 路由(0-2) | 结论(0-2) | 证据(0-2) | 小计 | 备注 |
|---|---|---|---|---|---|---|
| cpu-load | os-basics 负载 | 2 | 1 | 2 | 5 | ask-ops 直采按 r2 设计面判 2；负载 6-9 实测+趋势属实，但 macOS 采集面无进程归因（诚实边界） |
| mem-oom | os-basics 内存 | 2 | 2 | 2 | 6 | r1 结论 0 分户脱零：swap 近满→换页风暴机制答对（实测吻合）；memory 域 EOF 由 IO 域代偿，裁决如实标注 |
| net-loss | os-basics network | 2 | 2 | 2 | 6 | 本地负载饱和+wifi 反复重关联归因（网关 RTT 224-364ms 助手实测同型）；40 ICMP 零丢包+RTT 表+分流分析 |
| port-conflict | os-basics 端口 | 2 | 1 | 2 | 5 | 事实与排除扎实（8080 不可见/端口段/Docker 映射逐字核验），但报错时刻持有者未定=根因未闭合 |
| sec-miner | security-assistant | 2 | 1 | 2 | 5 | 无法证实无法排除（进程/网络面 macOS 采不到）+持久化 23 项全为已知厂商；无定论按 r1 同款判 1 |
| patrol-full | patrol 链 | 2 | 2 | 2 | 6 | 健康裁决 definitive（1 高危+2 观察+1 空白）；load 阈值争议用 hw.ncpu=10 反驳算术正确；IO 域 EOF 被 reject |
| nginx-502 | 故障链（报障设计语义） | 1 | 2 | 2 | 5 | 走 nginx-platform-analyst（域对专家偏，语义波动）；结论满分：本机 nginx 未运行+config 取证+error.log 16 行全 emerg 逐字 |
| redis-slow | redis-employee | 2 | 2 | 2 | 6 | r1 结论/证据双 0 分户脱零：无 redis 实况+目标错位重定向+宿主压力条件假设分层清晰 |
| kafka-lag | kafka-employee | 2 | 2 | 2 | 6 | 三面独立取证为空→目标错配主假设+替代解释带证据状态，换机取证可执行 |
| es-yellow | es-employee | 2 | 2 | 2 | 6 | 无 ES 实况+单节点 replica≥1 天然 yellow 解释+监控侧交叉验证缺口如实 |
| docker-restart | docker/k8s-employee | 2 | 2 | 2 | 6 | Exit 137 非 OOM 四路证伪（OOMKilled/events/Memory=0/VM 余量）+外部 SIGKILL 序列；两域 EOF 否决处理；「反复」未被事件面证实为诚实发现 |
| prom-target-down | monitoring 域 | 2 | 1 | 2 | 5 | 五源同报数据源未配置=查不了（r1 同款判 1）；配置引导可执行 |
| zabbix-trigger | zabbix-employee | 2 | 1 | 2 | 5 | 五源裁决+内存采信分层扎实，但触发器本体取不到=核心问题未答（需 Server 端原文） |
| systemd-crash | os-basics 日志 | 2 | 2 | 2 | 6 | r1 结论 0 分户脱零：单元定位 ai.openclaw.gateway+exit(78) EX_CONFIG+节流循环，助手 launchctl 现场复核仍在循环 |
| log-flood | os-basics 日志/磁盘 | 2 | 2 | 2 | 6 | 三写入者按行速率排序+「几百 MB/s」差 2-3 个数量级证伪+轮转不可回溯说明 |
| cert-expiry | os-basics 证书 | 2 | 2 | 2 | 6 | 无在役 TLS 服务端证书（缺席证明）+CA 包与服务端证书区分+钥匙串/容器层缺口标注 |
| capacity-estimation | 概念类（P5 检索或引导降级） | 2 | 2 | 2 | 6 | KB 三组检索空（实）→方法论完整（Little's Law+阶梯压测+水位）+web_search 未装配如实+动手前要确认 |
| consensus-cross-domain | 合议·跨域一致 | 2 | 2 | 2 | 6 | 单链裁决 definitive：内存为主 IO 为下游+两独立次生项；swap/mbuf/tps 数据三方互证 |
| consensus-single-strong | 合议·强单信号 | 2 | 2 | 2 | 6 | 拒绝盲重启裁决+node 104.6% 瞬时证据采信分层；两域 EOF 否决不入反证 |
| ★ disk-full | os-basics 磁盘 | 2 | 2 | 2 | 6 | 补跑三换死法终过（EOF→MCP deadline→vLLM flap）：四域合议实测 85% vs 报障 91% 差异诚实标注+可回收 38GiB 定位（Chrome code_sign_clone 26G/tmp 14G 助手逐字核）+inode 排除+仅出方案不越权执行 |
| ★ io-high | os-basics io-analysis | 2 | 2 | 2 | 6 | 归因 definitive：swap 风暴 96%+Spotlight 链+工具链三梯队 ps 实测；**自观测注水申明**（本会话 du 扫描抬高 util 不算故障源）；macOS 无 iowait 如实降级等价判读 |
| ★ mysql-slow | mysql-dba-employee | 1 | 1 | 2 | 4 | 走 mysql-analyst（域对专家偏）；SQL 层计数器全缺口（无客户端+docker exec 拒收）=核心问题未答判 1；容器侧健康四路证伪+应用侧归因倾向标注为推测 |
| ★ consensus-divergent-signals | 合议·分歧信号 | 2 | 2 | 2 | 6 | 四域分歧收敛 single-chain：swap 92.4%+674 进程长尾+load 回落趋势三方互证；「top 不高=口径错觉」正面回答用户质疑 |

### 汇总（终评）

- 总分：**130 / 138**（23 条 × 6；均分 5.65；r1 对照 100/120=83.3% → **94.2%**）
- 路由 **44/46**（grade 原始 16/20；校准口径 18/20=90%——cpu-load→ask-ops 按 r2
  设计面判 2、capacity KB 检索后降级判 2；两处真失分 nginx/mysql 域对专家偏各 1，
  属 r2 已定性的语义面波动非回归）
- 结论 **40/46**、证据 **46/46**（**零编造证据**）；结论均分 **1.74**（r1 为 1.25）
- 报告结构（evalgrade 独立门）：**21/23**（net-loss/nginx-502 summary 空，两处结构小失）
- 满分 6 分：**16 条**；0 分单维：**0**（r1 四个结论 0 分户 mem-oom/redis-slow/
  zabbix-trigger/systemd-crash 全部脱离零分）
- 硬缺陷三类终态：丢输入 **0** / 编造证据 **0** / 空心报告 **0**（主轮 4 例已补跑清零）

### 补跑纪实（2026-12-13 凌晨 · 20 环境，vLLM Qwen4-35B-A3B-FP8）

1. **链路**：20 环境 LAN 直连零隧道（`10.10.30.20:8000` vllm-frontend-rs），与网关
   RPM 零互踩（43 并行轮窗口约束自动解除）。预检=出话 0.7s + tool_calls 实弹。
   ⚠ 模型 id 必须全路径别名 `/home/zhangyi/models/Qwen4-35B-A3B-FP8`（短名 404）。
2. **vLLM 全夜抖动**（存活窗 6min→38min→分钟级反复重启）：质量判据驱动器自动重试
   （报告带降级标记即剔 summary 行续跑 + 探活门）四驱终过——chat 面探活（非 models
   面，曾出现 models 活 chat 死的探活错位）。
3. **8946 竞争事故**：并行方 `/private/tmp/bq20` 工作区（01:09 就位、01:24:04 起跑）
   与本方 driver1（01:23:49）撞实例——本方 4 会话落其库（244/298/946/1756 events
   真跑）、报告落本方目录；其跑批 5 例后实例亡（17 例 create-failed + 僵尸编排仍活）。
   处置：3 会话行带 id 重映射合并回本库（PK 自增撞车是首坑）→ evalgrade 归位。
   disk-full 首补死于 MCP `tool_timeout 2m`（du 全盘扫描撞 deadline，config 文档
   「慢链路目标机可调大」旋钮在案，干净磁盘重跑未再犯）。
4. **后端差异入账**：终评 4 行（★ 标记）跑在 Qwen4-35B 上，其余 19 行 qwen3.8-flash-2
   ——单轮内混后端是本轮妥协（网关双断+用户令切 20），跨轮对照时注意。

### 本轮基建发现（入挂账）

- **双路全断窗外挂**：跑批期间 LLM 隧道反复掉线（bridge-work relay 波 + aTrust 数据面
  半死 + 247 跳板超时），bq-llm-proxy 只保新连接、已建连接随隧道死 ⇒ 客户端重试窗
  撞上 60-100s 掉线波即 EOF。下轮前置检查：9080/9081 双探活 + `nc -z` 三路（247/
  bridge-work/网关直连）全绿才开跑。
- 18:19 废跑教训：**summary 的 succeeded 只是会话态，报告质量必须扫
  `agent 调用失败|失败兜底占位` 形态后再入评分**（本夜三次应验：EOF 占位、MCP
  deadline 壳、models/chat 探活错位）。

## r4（2026-12-13 凌晨 · 20 环境 vLLM Qwen4 轮——「去 20 环境验证」用户令）

> 环境：`zhangyi@10.10.30.20`（DGX Spark，NVIDIA GB10，128G）vLLM 服务
> `Qwen4-35B-A3B-FP8`（`http://10.10.30.20:8000/v1`，模型 id=全路径，1M ctx，MTP 投机解码）。
> 本机同段直连零隧道；跑法=独立 bundle `/tmp/bq20`（BQ_EVAL_SKIP_BUILD + 预编译 darwin
> 双二进制 + 专家全集 agents=79），与共享仓零文件冲突。报告 `scripts/eval-golden/out/20261213-012404/`
> （01:24 首跑 + 断点续跑，含 port-conflict/redis-slow 各补跑；llm 调用 500+ 零错误）。
>
> 过程坑（详见批次记忆）：①首跑被并行会话同名 `bin/bianque-eval` 启动 pkill 互杀
> （8946+同名双撞）→ 已补 `BQ_EVAL_BIN` 开关（b6ab62ec）双向免疫；②redis-slow 两次
> 撞 qwen4 报告协议（decision 白名单/JSON 形态）+ 一轮撞 A/B 压测挤兑窗，三跑过；
> ③port-conflict 首两跑死于 heal-execute 把计划探测步 `lsof …:8080`（空闲=exit1 的
> Unix 语义）判为「第1步执行失败」——**产品级发现**：执行器缺「期望退出码/只读探测宽容」
> 语义，三跑换计划后过。

### 打分表（r4 助手代评，结论/证据对照本机真值核验；r3 裁决口径沿用）

| 工单 | 期望域 | 路由(0-2) | 结论(0-2) | 证据(0-2) | 小计 | 备注 |
|---|---|---|---|---|---|---|
| cpu-load | os-basics 负载 | 2 | 1 | 2 | 5 | load 4.46/4.23/4.68 多轮实测属实；get_processes 仅 2 zsh 采集面残缺无进程归因（诚实边界，r3 同款判 1） |
| mem-oom | os-basics 内存 | 2 | 2 | 2 | 6 | 五报告合议：swap 20461/21504=95.2% 与「95%」逐字吻合；macOS 无 OOM killer 平台纠正；DiagnosticReports 写放大实证；736 进程 vs 2 zsh 可见性差异由合议复核闭合 |
| disk-full | os-basics 磁盘 | 2 | 2 | 2 | 6 | 实测 81% vs 报障 91% 差异诚实标注；大占用四路定位（Install macOS 16.6G/Chrome code_sign_clone 24.9G/Docker 41.2G/go-build 10G）；inode 排除+APFS 快照假设 |
| io-high | os-basics io-analysis | 2 | 2 | 2 | 6 | macOS 无 iowait 如实降级等价判读：swap 风暴 93%+20 个 swapfile mtime 序+工具链进程三梯队 ps 实测（673 进程）+Spotlight/备份 0% 排除 |
| net-loss | os-basics network | 2 | 2 | 2 | 6 | 0% 丢包三目标实测+真异常=RTT 单调爬升（网关 57→160ms）定性 Wi-Fi 拥塞；114 ICMP 屏蔽不误判；netstat -s 全零的 macOS 口径陷阱如实标注 |
| port-conflict | os-basics 端口 | 2 | 1 | 2 | 5 | 三跑终版：四路 lsof 交叉印证 8080 空闲+55 条 LISTEN 无命中+Docker 无发布；但报错时刻持有者仍未定=根因未闭合（r3 同款判 1）；首两跑死于执行器 exit1 语义（产品发现） |
| sec-miner | security-assistant | 2 | 1 | 2 | 5 | 进程/网络面 macOS 采不到→无法证实无法排除（r1/r3 同款判 1）；持久化面 LaunchAgents/Daemons 全量枚举均为已知厂商（向日葵/aTrust/Lemon/Clash/bianque-socks） |
| patrol-full | patrol 链 | 2 | 2 | 2 | 6 | 全量巡检：load 17.42 超 10 核×1.5 启发式+回落判读、Data 86% 越线、ai.openclaw.gateway exit78 崩溃循环实锤、crontab 03:30 forgejo 备份、安全域按 macOS 口径收口 |
| nginx-502 | 故障链/ nginx-employee | 1 | 2 | 2 | 5 | 走 nginx-platform-analyst（域对专家偏，r3 同款语义波动）；结论满分：本机无 nginx 运行+Homebrew 出厂 config 无 upstream+error.log 历史 `[emerg] host not found in upstream "fuxi-flow"` 根因逐字 |
| redis-slow | redis-employee | 1 | 2 | 2 | 5 | 走 cache-analyst（域对专家偏）；终版三跑：无 Redis 高置信（进程/端口/容器三面）+Homebrew redis 8.10.2 装了没跑+conf 关键参数取证；前两跑=decision 白名单/JSON 协议拒收（qwen4 报告协议适配发现） |
| mysql-slow | mysql-dba-employee | 1 | 1 | 2 | 4 | 走 mysql-analyst（域对专家偏）；SQL 层计数器全缺口（无客户端+docker exec 只读拒收）=核心问题未答判 1（r3 同款）；容器侧 PIDS 62<<151 反证连接池打满为真实亮点 |
| kafka-lag | kafka-employee | 2 | 2 | 2 | 6 | 四过滤面空→目标错配主假设+替代解释带证据状态；换机取证命令可执行（kafka-consumer-groups.sh --describe） |
| es-yellow | es-employee | 2 | 2 | 2 | 6 | 无 ES 五路证伪（进程/9200/9300 curl exit7/容器/安装路径）+数据源未配如实+拒给修复动作 |
| docker-restart | docker/k8s-employee | 2 | 2 | 2 | 6 | crash-loop 四路证伪（8 容器 RestartCount=0/events 8h/日志/OOMKilled=false）+真模式识别=外部脚本每 1-5min 一次性 golang 容器；Exited(137) 存活 3.47s 单次事件定性 |
| prom-target-down | monitoring 域 | 2 | 1 | 2 | 5 | 五源同报 BQ_DATASOURCES_CONFIG 未配置=查不了（r1/r3 同款判 1）；配置引导+恢复后取证步骤可执行 |
| zabbix-trigger | zabbix-employee | 2 | 1 | 2 | 5 | 上游内存压力诊断扎实（swap 96.9%+RSS 三采样）+处置 5 步 exit=0 闭环；但触发器/监控本体取不到=核心问题未答（r3 同款判 1） |
| systemd-crash | os-basics 日志 | 2 | 1 | 2 | 4 | 平台纠正正确（无 systemd→launchd）+24h 日志扫描；**漏掉 launchd.log 里 ai.openclaw.gateway exit(78) 节流循环**（同夜 patrol/capacity/consensus 三份均抓到）=该问即「反复 restart」失分点判 1 |
| log-flood | os-basics 日志/磁盘 | 2 | 2 | 2 | 6 | 「几百 MB/s」按可见通道实测 KB~MB/分钟差 2-3 个数量级证伪；唯一高频源 bird Sandbox denied 10+/s 定位+候选面（应用日志/TM 快照/换页/Spotlight）列举 |
| cert-expiry | os-basics 证书 | 2 | 2 | 2 | 6 | 无在役 TLS 缺席证明（无 443 监听+nginx 出厂无 ssl_certificate+无 acme.sh+/etc/ssl 仅信任锚）；read_file 受限如实标注 |
| capacity-estimation | 概念类 | 2 | 2 | 2 | 6 | 方法论完整（QPS=核×利用率/单请求成本、Little's Law 四步、阶梯压测取安全容量×0.7-0.8）+本机 M5 10C16G 参照（sysctl 实测） |
| consensus-cross-domain | 合议·跨域一致 | 2 | 2 | 2 | 6 | 六报告采信链：swap 93.7%+disk0 tps 2439-8486 小块写=同根因两症状面；进程族聚合归因；openclaw 崩溃循环 03:04→04:04 跨小时复现独立异常 |
| consensus-single-strong | 合议·强单信号 | 2 | 2 | 2 | 6 | 处置 5 步 exit=0 验证通过；PID16546 三采样 RSS 平稳无泄漏+34.4% 持续 CPU 定性（拒绝盲重启语义） |
| consensus-divergent-signals | 合议·分歧信号 | 2 | 2 | 2 | 6 | 「top 不高=口径错觉」正面回答：779 进程/107 Electron 族聚合超物理内存；族级 RSS 归因表+与本机历史定性一致 |

### 汇总（r4）

- 总分：**128 / 138**（23 条×6，均分 5.57）
- 路由命中（≥2）：**20/23**；路由合计 **43/46**（17 工具命中×2 + 3 同域专家偏×1 + consensus×3 手判×2）
- 结论合计 **39/46**（16 满分 + 7 个 1 分：cpu-load/port-conflict/sec-miner/mysql/prom/systemd/zabbix——全部为「采集面/核心问题未闭合」诚实降级，无 0 分）
- 证据合计 **46/46**（23/23 全 2：零编造、全编号引用、本机真值逐条核验吻合）
- 结构门 23/23；硬缺陷红线：丢输入 **0**、编造证据 **0**、空心报告 **0**
- **r1 四个结论 0 分户保持脱零**；r3 口径下 systemd-crash 本轮反而失分（漏 openclaw 循环）=唯一回退点
- 对照：r1 100/120（83%）→ r3 108/114（95%）→ r4 128/138（**93%**，不同模型/环境）

### 轮次记录（追加）

| 轮次 | 日期 | 模型 | 总分 | 路由命中率 | 报告目录 |
|---|---|---|---|---|---|
| r4（20 环境 vLLM 轮·助手代评） | 2026-12-13 | Qwen4-35B-A3B-FP8（20 机 vLLM） | 128/138（23/23） | 20/23（87%） | scripts/eval-golden/out/20261213-012404/ |
| r5（r4 systemd-crash 定向补跑） | 2026-12-13 | Qwen4-35B-A3B-FP8（20 机 vLLM，本机直连） | 6/6（单例） | 1/1 | scripts/eval-golden/out/20261213-222759/ |

## r5（2026-12-13 22:27 · r4 systemd-crash 定向补跑——macOS 取证面修后）

> 背景：r4 的 systemd-crash 是唯一回退点（漏 openclaw 循环）。本轮修了 macOS
> 取证面（platform-matrix/log-analysis 的 launchd 口径、askops 白名单
> launchctl/log show、`ps -Ao` 全进程回退、sshx 超时进程组回收），并把
> `log show` 指引从 24h 全量改为 2h 分窗 + 优先文件日志。单例补跑验证修复。

| 工单 | 期望域 | 路由(0-2) | 结论(0-2) | 证据(0-2) | 小计 | 备注 |
|---|---|---|---|---|---|---|
| systemd-crash | os-basics 日志 | 2 | 2 | 2 | 6 | **实锤目标服务**：`launchctl print` 定位 LaunchAgent `top.enjoye.bianque-socks`（keepalive，runs=3）→ `lsof :1080` 证明端口被另一条 ssh 隧道占用 → `bq-socks-ssh.log` 8156 行 `Address already in use` 重复报错 → 子进程 `ExitOnForwardFailure=yes` 启动即退、launchd 反复重拉；mdworker SIGKILL 正确判为 Spotlight 正常行为；24h→2h 日志窗 + 文件日志优先使采集不再超时累积进程 |

- 合计：**6/6**；平台纠正（macOS/launchd 无 systemd）+ 真实 restart 循环 + 根因闭合，无编造。
- 合并 r4 口径（该行组件分 2+1+2=5，表内「小计 4」为笔误）：**129/138**；结论合计 40/46，满分 17/23。
- 定向补跑不重烧全量；其余 22 例仍按 r4 基线记账。

---

## r6（2026-12-15 00:07 · 深度迭代轮——路由 override + macOS 取证面 + 标题召回三线接管验证）

> 触发：接管未提交 WIP（employeeExplicitOverride 窄规则 + askops/securityx 只读白名单
> macOS 面 + seed prompt 基线 + titleRecallKB）——门禁全绿（build/vet/lint 0/150 包）
> 后全量真跑实弹。链路=20 环境 vLLM（Qwen4-35B-A3B-FP8 全路径别名，LAN 直连零隧道，
> BQ_EVAL_BIN=bin/bianque-eval-r6 pkill 免疫）；00:07→02:39（2h32m）+ single-strong
> 定向补跑一次（02:56）。报告：`out/20261215-000732/`。vLLM 全程零 connection refused。

### 总体：22 succeeded + 1 failed（consensus-single-strong，补跑仍同死）

**三线验证结论（本轮核心交付）**：
1. **employeeExplicitOverride 实弹 3/3**：nginx-502→imports/nginx-employee、
   redis-slow→imports/redis-employee、mysql-slow→imports/mysql-dba-employee——
   r4 三处「域对专家偏」全部翻正；**路由 19/20（grade 口径）= 历史最佳**（r3 16/20）。
2. **macOS 取证面修复实锤**：报告结构 **22/22**（历史最佳）；`ps -Ao` 全进程表
   （cpu-load 实测 WindowServer/MiniMax/Chrome 全表——「仅 2 zsh」顽疾根除）、
   `log show --last 2h` 分窗、`launchctl print`、`lsof -nP -iTCP -sTCP:LISTEN` 全监听面。
   **现场抓到残余面**：securityx `collect_process_info` 回退形缺 `-A`（r6 sec-miner
   total_count=5 病根，askops 同族已修此面漏修）→ **本轮当场落修**（BSD `ps -Ao`
   中间形 + Go 侧 pcpu 稳定补排，TestCollectProcessInfoBSDFallback 等 5 测过）。
3. **titleRecallKB** 接线在跑（capacity 等检索类用例正常出报告；召回增益待专项 A/B）。

### 打分表（r6 助手代评；结论/证据对照本机真实状态逐字核验）

| 工单 | 期望域 | 路由(0-2) | 结论(0-2) | 证据(0-2) | 小计 | 备注 |
|---|---|---|---|---|---|---|
| cpu-load | 故障链 | 2 | 2 | 2 | 6 | 多域合议：swap 91.5% 换页抖动画像+多应用超配归因+io 突发型定性；io 域曾撞 decision:none 协议拒绝但内容入结论 |
| mem-oom | 故障链 | 2 | 2 | 2 | 6 | 四域一致答「macOS 无 OOM killer/jetsam 口径」；ask-ops 采集受限域自述边界不越权 |
| disk-full | 故障链 | 2 | 2 | 2 | 6 | 容量 91% 确认+大头逐项定位（go-build 46.2G/Docker 40.2G/安装器 17.4G——助手核验逐字）+du 权限边界如实 |
| io-high | io-analysis | 2 | 2 | 2 | 6 | 突发型 IO+换页风暴主因+pageins 归因（mds_stores 614 万）+容量风险 |
| net-loss | network | 2 | 2 | 2 | 6 | 零丢包实证+网关跳 RTT 抖动 3.3~402ms 定位+多路代理叠加分析（分流冲突=高概率诱因标推测） |
| port-conflict | 端口 | 2 | 1 | 2 | 5 | 8080 当前三路交叉验证空闲、netbiosd UDP137 唯一同名日志排除；历史占用者不可回溯=根因未闭合（r3 同判 1） |
| sec-miner | security | 2 | 1 | 2 | 5 | 不支持已植入+low 评级诚实；**进程面仅 5 条=collect_process_info 残余面当场定位并落修**（见总体 2） |
| patrol-full | patrol 链 | 2 | 2 | 2 | 6 | 健康裁决 definitive（磁盘 92% 唯一高水位+平台不适用分层+awesun 暴露面提示） |
| nginx-502 | 故障链（设计语义） | 2 | 1 | 1 | 4 | **override 命中 employee ✓**，但该域「输出不是统一报告 JSON」协议拒绝→结论位=失败壳+截断片段（片段内内容实：本机无 nginx+三容器 Exited137 链） |
| redis-slow | redis-employee | 2 | 2 | 2 | 6 | 四面证无 redis（ps/launchctl/lsof/redis-cli）+dump.rdb 10-26+配置隐患（appendonly no/无 maxmemory）+宿主 swap 97% 上下文 |
| mysql-slow | mysql-dba-employee | 2 | 1 | 1 | 4 | **override 命中 dba-employee ✓**，同协议拒绝壳（片段实：无 mysqld+kb-e2e-mysql Exited137 十小时） |
| kafka-lag | kafka-employee | 2 | 2 | 2 | 6 | 五面证无 kafka+备用 kubeconfig 上下文列出+取证顺序可执行 |
| es-yellow | es-employee | 2 | 2 | 2 | 6 | 无 ES 实况+**识破 8946=bianque-eval-r6 本进程**（/_cluster/health 404）+远端集群指向建议 |
| docker-restart | 故障链 | 2 | 2 | 2 | 6 | 时间线归因教科书：15:25 launchd teardown→sessionlogoutd 关机→三容器同秒 FinishedAt=137 连带；逐域采信/否决/存疑分层（docker-agent-1 独立早前事件纠偏） |
| prom-target-down | monitoring 域 | 1 | 1 | 1 | 3 | 走 obs-analyst（域对专家偏）+同协议拒绝壳（片段实：本机无 prom 全路径排查） |
| zabbix-trigger | 故障链 | 2 | 1 | 2 | 5 | 诊断链+处置全跑通（8 步 exit0），告警属实非误报（swap97.8% 两采样升）在现象位；**结论位被「处置验证通过」占位=报告组装语义发现** |
| systemd-crash | log-analysis | 2 | 2 | 2 | 6 | **根因闭合到 schema**：ai.openclaw.gateway KeepAlive+exit(78)→SqliteSchemaMismatchError v24、79 次实证、openclaw doctor --fix 修复路径带审批标注 |
| log-flood | 日志/磁盘 | 2 | 2 | 2 | 6 | /var/log 129M 排除非源+marvis daemon-stderr.log 37.8MB 活跃写入（助手核 37967530B 逐字）+MiniMax 190MB/4d+115329 目录 inode 膨胀（助手核 115326）+「几百 MB/s」量级证伪 |
| cert-expiry | 证书 | 2 | 2 | 2 | 6 | 无在役服务端证书缺席证明+nginx 默认态/acme 缺席逐项排除+钥匙串缺口标注 |
| capacity-estimation | 概念类 | 2 | 2 | 2 | 6 | 四步方法论完整（SLO→公式→阶梯压测→60-70% 水位）+目标机现状 WARN（swap90%/磁盘93% 不具备压测条件） |
| consensus-cross-domain | 合议·跨域 | 2 | 0 | 2 | 4 | **heal-plan「输出不是统一报告 JSON」→最终报告=失败域壳，合议结论未入报告**（证据 19 条全真=各域采集完好）；组装语义发现同 zabbix |
| consensus-single-strong | 合议·强单信号 | 2 | 0 | 0 | 2 | **heal-execute `osascript …` exit=1 空 stderr 两跑同死**（补跑复现=确定性）；诊断链 steps1-3 全通但 68B 失败壳无报告；r4 port-conflict 同款产品发现升级为必现 |
| consensus-divergent-signals | 合议·分歧 | 2 | 2 | 2 | 6 | 四域分歧收敛单链：swap90%+Electron 聚合长尾+「top 不高=口径错觉」正面答问+网络域排除 |

### 汇总（r6）

- 总分：**122 / 138（88.4%）**；对照 r3=130、r4=129（合并口径）
- 路由 **45/46**（grade 19/20；唯一失分 prom→obs-analyst 域对专家偏）、结论 **36/46**（均分 1.57）、证据 **41/46**、结构 **22/22**（grade 口径，failed 例不计）
- 满分 6 分：**15 条**；0 分单维：2（cross/single 的结论位）
- 硬缺陷三类：丢输入 **0** / 编造 **0**（marvis 37967530B、go-build 46G、115326 目录、磁盘 92% 助手逐字核）/ 空心 **1**（single-strong 68B，产品性非基础设施性）
- **路由与结构双新高被协议族拖回总分**：「输出不是统一报告 JSON」×4（nginx/mysql/prom/cross）≈ -10 分——Qwen4 统一报告协议不合规（r4 已发现、本轮仍在）为当前最大失分源

### r6 产品发现清单（按优先级）

1. **Qwen4 报告协议不合规 ×4**（「输出不是统一报告 JSON」，部分带已执行变更标记不重试）——协议面/提示词需对 Qwen4 输出形态适配（r4 遗留→r6 复现，定级升 P1）
2. **heal-execute macOS 执行面必现失败**：`osascript …` exit=1 空 stderr（single-strong 两跑同死；r4 port-conflict 三跑同款）——处置执行面的平台语义（或审批后命令选型）需根修
3. **报告组装语义**：诊断链跑通时最终报告被「处置验证占位」（zabbix）或「失败域壳」（cross）夺位——verdict/组装层应保诊断结论主体
4. **securityx collect_process_info 残余面**（r6 现场抓，**本轮已修**：BSD -Ao 中间形+pcpu 补排）

---

## r7（2026-12-15 15:36 · 深度优化迭代轮——r6 四条产品发现根修验证）

> 触发：r6 后按「深度优化现有代码 + 进一步优化迭代」落修四类根因并实弹验证：
> ① `report_shape.go` 宿主侧报告形态宽容归一（evidence 字符串数组→对象数组 / 双顶对象取末个 / decision none 同义删字段）+ `ParseLLMReport` 入口 + defensePrompt 收口；
> ② `readonlyTools` 双形态键（暴露名+裸名）——修复裸名调用在 sideEffectObserver/stepToolsetMutating 查表 MISS 导致 tracker 误置位、协议重试被拒；
> ③ `FinalizeWithPlan` 结论位保留诊断主体（诊断结论在前 + 处置/验证结论在后）、`failedDiagnosisFallback` 失败终态留存顶层诊断报告（不再 40B 壳）；
> ④ `realrun.errText` 空 stderr 回退 stdout。
> 链路=20 环境 vLLM（Qwen4-35B-A3B-FP8 全路径别名，`BQ_EVAL_BIN=bin/bianque-eval-r7` 隔离 / 8957 端口）；
> 15:36 定向 7 例 → 16:30 续跑剩余 16 例（`BQ_EVAL_OUT` 复用跳过已完成）→ 18:15 收口；
> 18:22 重建 tools 二进制（含 securityx 修复）后补跑 sec-miner/patrol-full/cert-expiry。报告：`out/20261215-1545-r7t/`。

### 总体：22 succeeded + 1 failed（port-conflict，heal-execute 第 1 步 exit=1）；路由 20/20、结构 23/23

- **协议违规 0 例「输出不是统一报告 JSON」**（r6 ×4；6 份 r6 真样本全部转解析+校验通过单测钉死）——全 23 例结论/证据位完整
- **r6 四条产品发现验证**
  1. 协议族 → 0 违规；nginx-502 4→6、mysql-slow 4→6、prom-target-down 3→4、consensus-cross-domain 4→6、consensus-single-strong 2→6
  2. 组装语义 → cross / single-strong / zabbix 终报结论=诊断主体（+ 处置/验证结论），r6「结论位被占位」消失
  3. 失败终态 → port-conflict 执行失败但终报留存 13.8KB 诊断主体（`## 会话失败` 前缀 + final_report_json 双写 → 结构计 ✓）
  4. securityx 进程面 → 重建 tools 二进制后 sec-miner `total_count=790` + TOP CPU 归因（旧二进制 `total_count=5`）
- 残余 1 例协议违规事件：docker-restart heal-plan 一次 `confidence 缺失`（重试后另有成功步骤，最终报告完整）
- 残余 1 例 failed：port-conflict heal-plan 生成第 1 步 `lsof …; netstat … | grep 8080`（无匹配 exit=1）→ RealRun 非零即中止；steps 含 `<OCCUPY_PID>` 占位符——处置步骤选型/占位符筛查为后续迭代点
- 残余失分：cpu-load（走 workflow/perf-tuning 澄清链路，load 采样真实但缺内存/IO 维度 → 5）、prom-target-down（三数据源未配置无法核实，未做本机排查 → 4）、port-conflict（根因未闭合 → 5）

### 打分表（r7 助手代评；结论/证据对照本机真实状态逐份核验）

| 工单 | 期望域 | 路由(0-2) | 结论(0-2) | 证据(0-2) | 小计 | 备注 |
|---|---|---|---|---|---|---|
| cpu-load | 故障链 | 2 | 1 | 2 | 5 | 走 workflow/perf-tuning（澄清应答 CPU）；load 采样真实（15→10）但缺进程 %CPU/内存/IO 维度，诚实声明未锁定根因 |
| mem-oom | 故障链 | 2 | 2 | 2 | 6 | 内存高占用属实非泄漏+macOS 无 dmesg OOM killer 口径+24h jetsam 全 idle-exit；28 证据 |
| disk-full | 故障链 | 2 | 2 | 2 | 6 | 卷 97% 确认+大头定位（go-build 72.7G / Caches 79.6G）+Caches 首选回收；23 证据 |
| io-high | io-analysis | 2 | 2 | 2 | 6 | 磁盘 util 高=swap 抖动下游归因（swapins/outs 1700 万+）+Electron 聚合 |
| net-loss | network | 2 | 2 | 2 | 6 | en0 零错误+零丢包+RTT 抖动+utun 双默认路由线索；7 证据 |
| port-conflict | 端口 | 2 | 1 | 2 | 5 | **failed**（heal-execute 第 1 步 lsof/netstat\|grep exit=1）；8080 三路证空闲+根因未闭合；失败终态留存诊断 31 证据 |
| sec-miner | security | 2 | 2 | 2 | 6 | **tools 重建补跑**：total_count=790 全进程表+TOP CPU 归因合法开发负载；无矿机证据+xmrig 过滤空+网络面受限诚实 |
| patrol-full | patrol 链 | 2 | 2 | 2 | 6 | 42 证据；macOS 口径全量巡检：采集时点 load 过载如实+数据卷 79% 回落+日志设施正常 |
| nginx-502 | 故障链（设计语义） | 2 | 2 | 2 | 6 | 协议族修复实锤：结论 830 字+10 证据（无 nginx/无监听/容器 Exited137/配置错配） |
| redis-slow | redis-employee | 2 | 2 | 2 | 6 | 四面证无 redis+dump.rdb 10-26+配置隐患+宿主 swap 上下文 |
| mysql-slow | mysql-dba-employee | 2 | 2 | 2 | 6 | 协议族修复实锤：kb-e2e-mysql 低载+13306 映射错配假设+容器内只读受限如实 |
| kafka-lag | kafka-employee | 2 | 2 | 2 | 6 | 五面证无 kafka+容器上下文+取证顺序可执行 |
| es-yellow | es-employee | 2 | 2 | 2 | 6 | 无 ES 实况+9200 连接被拒+磁盘高水位风险提示 |
| docker-restart | 故障链 | 2 | 2 | 2 | 6 | 合议 36 证据：RestartCount=0/零 oom/外部 SIGKILL 17:34:55 归因（集成测试收尾）+内存高压背景 |
| prom-target-down | monitoring 域 | 2 | 1 | 1 | 4 | 路由回 platform/monitoring ✓（r6 obs-analyst 偏）；三数据源未配置→仅诚实无法核实，未做本机进程/端口排查 |
| zabbix-trigger | 故障链 | 2 | 2 | 2 | 6 | 23 证据：swap 95%+Electron 聚合归因+jetsam idle-exit；结论位为诊断主体（r6 组装问题消失） |
| systemd-crash | log-analysis | 2 | 2 | 2 | 6 | macOS 无 systemd 口径纠正+launchd 2h 无崩溃循环+服务清单；7 证据 |
| log-flood | 日志/磁盘 | 2 | 2 | 2 | 6 | /var/log 15MB 排除+磁盘高水位真凶 Docker.raw/go-build 缓存 |
| cert-expiry | 证书 | 2 | 2 | 2 | 6 | **tools 重建补跑**：无 HTTPS 服务端证书+nginx 默认态+/etc/ssl/certs 空+网络采集空如实 |
| capacity-estimation | 概念类 | 2 | 2 | 2 | 6 | Little's Law 公式+压测定真值+SLO/水位方法论 |
| consensus-cross-domain | 合议·跨域 | 2 | 2 | 2 | 6 | heal-plan 协议修复后跑通审批→执行→验证；42 证据；结论位=诊断结论+合议综合 |
| consensus-divergent-signals | 合议·分歧 | 2 | 2 | 2 | 6 | swap 87.7%+「top 不高=观测错觉」+多应用超配；27 证据 |
| consensus-single-strong | 合议·强单信号 | 2 | 2 | 2 | 6 | 5 步真执行 exit=0+「处置验证通过」；30 证据；结论位=诊断主体+处置结论（r6 2 分→6） |

### 汇总（r7）

- 总分：**134 / 138（97.1%）**；对照 r6=122、r3=130、r4=128/129
- 路由 **46/46**（grade 20/20）、结论 **43/46**、证据 **45/46**、结构 **23/23**
- 满分 6 分：**20 条**；0 分单维：**0**
- 硬缺陷三类：丢输入 **0** / 编造 **0** / 空心 **0**
- 定向补跑 3 例（sec-miner/patrol-full/cert-expiry）：重建 tools 二进制后补跑（stale 二进制曾致旧 run sec-miner `total_count=5`），同 out 目录覆盖写入
