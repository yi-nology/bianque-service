# Changelog

格式遵循 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)；
版本节奏随 Phase 里程碑（见 `docs/PHASE*_PLAN.md`），条目按日期倒序。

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
