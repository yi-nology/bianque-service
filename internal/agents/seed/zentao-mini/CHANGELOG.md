# CHANGELOG — zentao-mini

## 0.2.3（2026-10-09）

- 对齐上游网关 **v1.6.1**（yi-nology/zentao-mini 7210609，215 实弹 v1.6.0 首会话
  sess-1009-zsyb6euc 双缺陷收口）：+`get_bugs` **closedStartDate/closedEndDate** 关闭
  日期窗（第三日期域；closed 须搭配 status=closed 或含关闭数据——专家拍板点「736 条
  已关闭 Bug 无 closedDate 过滤」根治）；`get_bug_actions` **deny 形态显式报错**——
  pm.example.com 站点开启 ZenTao 安全开关后 api-getModel 返回 locate→user-deny-api-getmodel
  （data 为 JSON 字符串），v1.6.0 解析器静默吞成空表致「0 次流转」误报；v1.6.1 显式
  报错带修复路径（站点 config/my.php `$config->api->getModel='enable'`）。定向复测
  sess-1009-ad4pys5e 实证：专家如实转告「该面不可用非数据为空」+改状态字段近似口径。
  **拍板点**：站点放行 api-getModel 后流转查询即刻可用（零代码改动）。mcp 编目同步。

## 0.2.2（2026-10-08）

- 对齐上游 zentao-mini 网关 **v1.6.0**（yi-nology/zentao-mini 1f8c443）按日统计与
  流转审计扩面（扁鹊批次二百三十四挂账清偿，sess-1008-35amhsvk 实弹暴露）：
  +`get_bugs` 日期窗参数——`startDate`/`endDate`/`specificDate` 按 openedDate（创建）
  与 `resolvedStartDate`/`resolvedEndDate` 按 resolvedDate（解决），两窗可叠加；
  +`get_bug_actions` 只读工具（工具面 11→12）：bugId 必填+dateFrom/dateTo 按动作
  日期过滤，响应带 total+按 action 分组计数 counts——「今天流转多少」与处置审计
  承接面（此前流转无任何查询通道）。mcp 编目与 zentao-pm-query 技能方法论同步；
  网关二进制 v1.6.0 上产前 12 工具以 tools/list 实际面为准（未部署=启动剔除并
  WARN，装包≠开洞零空转）。

## 0.2.1（2026-10-08）

- 专家 agent.yaml 声明 `target_scope: none`（扁鹊批次二百二十五平台语义，对齐
  om-gitlab-ci 0.1.3 先例）：工作对象是禅道管理数据（网关 API 面），不需要主机/
  集群诊断目标——人工钉本专家建会话免「本机/远程主机/K8s」目标反问。215 实弹
  sess-1008-pb6u2574 再证非声明专家钉会话仍被反问闸拦。

## 0.2.0（2026-10-08）

- 对齐上游 zentao-mini 网关 **v1.5.0**（yi-nology/zentao-mini baf3c19）get_bugs 扩面：
  +`assignedTo`（账号精确匹配）/`severity`(1-5)/`page`/`pageSize`（缺省 100 上界 100，
  响应带 total）——扁鹊 215 实弹 sess-1008-p4z7xq6z 暴露的「无按人过滤、恒首页 100 条」
  取数面缺陷根治；**Lite 轻量列表**（MCP 面缺省开）：steps 剥 HTML 标签截 300 字带
  get_bug 指引——同实弹暴露的「单产品 76 条 steps 富文本 689KB 超上下文截断」根治，
  Web API 缺省关零漂移。215 复测 sess-1008-cmjcsns8：assignedTo 阳性/空对照实验+
  76 条单页取全不再截断+severity 分布双图落卡。工具数不变（11），schema 扩面故
  minor 升版；mcp 编目与 zentao-pm-query 技能文档同步。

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
