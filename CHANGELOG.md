# Changelog

格式遵循 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)；
版本节奏随 Phase 里程碑（见 `docs/PHASE*_PLAN.md`），条目按日期倒序。

## [Phase③] - 2026-09（进行中）

### Added（新增）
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
- `SetSessionFinalReport` 顺带硬写 `status='succeeded'` 的存量 bug——所有"失败报告"路径（含 HandleTask 错误尾段）把失败会话标成 succeeded；改为只写报告，终态一律显式迁移。
- SSE 历史回放缺 payload（刷新后审批卡片丢失）；审批视图补 `l4_first_at`/`session_id`。
- 灾难黑名单 `mv /etc` 规则收紧为源/目标皆拦（原规则漏拦 `mv /etc /tmp`）。
- e2e 脚本 `start_bianque` 调试期 `return 0` 短路导致只杀不启，恢复自建自启。
- plan steps 执行契约（实弹）：heal-plan 输出"行动指南 JSON"当步骤 → 协议 Validate critical 拦截 + RealRun 执行前 fail-fast（杜绝指南文本 exit=0 假成功）+ heal-plan prompt 明确步骤形态。
- 协议容错补口（实弹）：decision 自造枚举归一（hold/none 等同义词→空）；字符串感知的结构位全角标点修复；对象形态字符串字段（redirect:{"to","reason"}）扁平化。

### Changed（变更）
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
