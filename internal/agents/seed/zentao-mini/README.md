# zentao-mini —— 禅道项目数据对接包（v0.1.0）

把 [zentao-mini](../../../../zentao-mini)（禅道项目管理数据的轻量网关：MCP 工具 +
REST API）接进扁鹊：一个领域专家经 zentao-mini-mcp stdio 桥做**八类项目数据查询**
（产品/项目/执行/Bug/需求/任务/用户/工时）与 **Bug 处置**（备注/状态流转，用户明示
才动），服务「禅道查数 / bug 积压分析 / 工时统计 / Bug 流转」四类意图。

## 构成

```
packs/zentao-mini/
├── pack.yaml                      # 包清单
├── credentials/zentao-mini.yaml   # 凭证类型：禅道连接 server/account/password + MCP 写 token
├── mcp/zentao-mini.yaml           # MCP 契约：十一工具事实编目（9 读+2 写）+ stdio 定义
├── skills/
│   ├── zentao-pm-query/           # 八类查询方法论（层级导航/分域选工具/分页与工时语义）
│   └── zentao-bug-write/          # Bug 处置写面（参数契约+写前确认四问+错误语义）
└── zentao-pm-analyst/             # 专家：agent.yaml + prompt.md
```

## ⚠ 启用前置（协议适配挂账）

zentao-mini 仅支持**无握手 MCP 2026-07-28**（initialize 已移除=-32022，每请求强制
`params._meta` 协议版本）。**扁鹊现行客户端（agentkit）Initialize 握手即败，本包
装上≠能用**。启用前置二选一：

1. agentkit 增「无握手/stateless」客户端模式（rawlist + `_meta`/头双写基建
   v0.12.5 已备，差临门一步）；
2. zentao-mini 侧恢复 initialize 兼容（对旧客户端回退兼容响应）。

适配落地前本包 `enabled:false` 保持硬关，装包≠开洞。

## 激活面（适配落地后）

1. **装包**：`bq-markettool install --url <本仓> --pack zentao-mini --api <扁鹊>`。
2. **二进制就位**：站点编译 `cd backend && CGO_ENABLED=0 go build -o zentao-mini-mcp ./cmd/mcp`
   并在扁鹊进程 env 钉 `BQ_ZENTAO_MINI_MCP_BIN=<路径>`（缺省展开为空自动剔除并 WARN）。
3. **MCP 激活**：conf `mcp.servers` 加 `zentao-mini` 同名条目（或控制台 MCP 页激活）。
4. **凭证绑定**：控制台凭证页建 `zentao-mini` 类型实例（禅道连接三件 + 写 token），
   inject.env 直供 stdio 子进程；只读用法可不配 mcp_token（写被 403）。

## 边界

- 对象是**禅道管理数据**，不是禅道服务器本体（部署故障归部署面）；
- 不直连禅道库/不绕网关拼 REST——MCP 面与平台账号体系相互独立是网关设计语义；
- 写面最小权限：无 token 匿名只读、服务端 `mcp.read_only: true` 一票否决（403）；
- 本包是**通用分发版**（禅道连接/写 token 全走凭证平面，零实例硬编码）。
