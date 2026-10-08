# CHANGELOG — zentao-mini

## 0.1.2（2026-10-08）

- 专家 prompt 增**呈现规范**节（人类可读性/结构化展示）：报告按统一报告 schema 的
  结构化字段出图出表——Bug severity/status 分布→pie、按负责人或执行 top N 与工时
  三件对比→bar、逐日趋势→line（数据一律来自真实采集，分页未取全 title 注明
  「样本=当前页 N 条」）；超期/高严重度 Bug 短清单进 impact_scopes、关键计数进
  evidence[]，conclusion 只留结论先行 1-3 句；severity 报告级必评（阻塞级即 high 起）。

## 0.1.1（2026-10-07）

- **协议兼容性结论反转（实测纠正）**：0.1.0 判「扁鹊现行客户端握手即败」系假阳性——
  裸 JSON-RPC 手搓探测拿 2024-11-05 旧版本号打 initialize 才撞 -32022；真实客户端链
  （agentkit v0.14.0 → mcp-go v1.1.1）Initialize 默认先走 stateless 现代协商
  （server/discover 免握手），Pool 实测 tools/list 11 工具全装配、调用面 _meta 自动
  注入——**零适配直连可用**。pack 描述/契约注释/README 全部改写，教训入 provenance：
  协议兼容判定必须用真实客户端库实测。
- 文案级 patch 升版（工具集零变化）。

## 0.1.0（2026-10-07）

- 首版：禅道（ZenTao）项目数据对接包（经 zentao-mini 网关，bianque-hub-inner 第二域）。
- 专家 `imports/zentao-pm-analyst`（禅道项目数据分析专家，P3/tooling）+ 两技能：
  `zentao-pm-query`（八类查询方法论：层级导航/分域选工具/分页与工时语义）、
  `zentao-bug-write`（Bug 处置写面：备注/状态流转参数契约+写前确认纪律）。
- `mcp/zentao-mini.yaml`：zentao-mini-mcp stdio 桥十一工具事实编目（9 读 + 2 写）+
  定义（credentials 引用 + env 直供禅道连接；缺省 enabled:false，装包≠开洞）。
  ⚠ 协议前置：无握手 MCP 2026-07-28，扁鹊现行客户端握手即败，启用须先落适配（挂账）。
- `credentials/zentao-mini.yaml`：禅道连接 server/account/password + MCP 写 token
  （inject.env ZENTAO_SERVER/ZENTAO_ACCOUNT/ZENTAO_PASSWORD/ZENTAO_MINI_MCP_TOKEN
  直供 stdio 子进程；无 HTTP 探测面——禅道鉴权无轻量探测，首查自证）。
