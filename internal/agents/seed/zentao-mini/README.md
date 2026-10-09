# zentao-mini —— 禅道项目数据对接包（v0.1.1）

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

## ✓ 协议兼容性（2026-10-07 实测）

zentao-mini 只支持**无握手 MCP 2026-07-28**（initialize 已移除、每请求强制
`params._meta` 协议版本）。曾判「扁鹊现行客户端握手即败」——**实测推翻**：mcp-go
v1.1.1 的 Initialize 默认先走 stateless 现代协商（`server/discover` 免握手探测，
失败才回落旧握手），agentkit v0.14.0 Pool 对 zentao-mini-mcp 直连 `tools/list`
11 工具全装配，调用面 `_meta` 由 mcp-go 现代路径与 agentkit rawlist 按协商版本
自动注入——**零适配**。教训：协议兼容性判定要用真实客户端库实测，裸 JSON-RPC
手搓探测（拿旧版本号打 initialize）会造出假阳性。

## 激活面

1. **装包**：`bianque markettool install zentao-mini --url <本仓>`（实例在本机则 `--api`
   可省，自动探测；站点常设 `BQMT_HUB_URL=<本仓>` 后 `--url` 亦省）。
2. **二进制就位**：站点编译 `cd backend && CGO_ENABLED=0 go build -o zentao-mini-mcp ./cmd/mcp`
   并在扁鹊进程 env 钉 `BQ_ZENTAO_MINI_MCP_BIN=<路径>`（缺省展开为空自动剔除并 WARN）。
3. **MCP 激活**：conf `mcp.servers` 加 `zentao-mini` 同名条目（或控制台 MCP 页激活）。
4. **凭证绑定**：控制台凭证页建 `zentao-mini` 类型实例（禅道连接三件 + 写 token），
   inject.env 直供 stdio 子进程；只读用法可不配 mcp_token（写被 403；stdio 形态下
   进程持有 token 即启用写，值配合扁鹊审批面治理）。

## 边界

- 对象是**禅道管理数据**，不是禅道服务器本体（部署故障归部署面）；
- 不直连禅道库/不绕网关拼 REST——MCP 面与平台账号体系相互独立是网关设计语义；
- 写面最小权限：无 token 匿名只读、服务端 `mcp.read_only: true` 一票否决（403）；
- 本包是**通用分发版**（禅道连接/写 token 全走凭证平面，零实例硬编码）。
