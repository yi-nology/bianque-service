# bianque-tools

扁鹊（bianque）工具面：10 个 MCP server（stdio）、64 个工具（50 只读注解）、单静态二进制
`bianque-tools`（子命令选 server），外加治理辅助子命令 `manifest`/`selfcheck`/`version`。
服务 bianque 等宿主的诊断/执行/安全/脚本/知识库工具调用；Python 时代的实现
退场为独立基线仓，仅作行为真相源与对拍基准（定位见 `legacypath`）。

## 架构

```
cmd/bianque-tools/        入口：只做装配与分发（catalog → serverkit / 治理子命令）
catalog/                  ★ 扩展点：ServerSpec 注册表（组合根）
    Spec{Name, InfoName, APIVersion, Description, Register, SelfChecks}
    manifest / selfcheck / 子命令分发全部消费它——新增 server 只改这一处
serverkit/                MCP stdio 骨架：Registrar/Build/Run(Named)、优雅退出、
                          stdout 纯净规约、stderr 日志、注册表快照（Tools）；
                          出参规范双写构造（Structured/StructuredRawResult：
                          structuredContent 主通道 + text 兼容镜像同字节，
                          NewToolResultText 禁用）与 outputSchema 声明注册表
                          （(server,tool)→schema，Add 自动挂接，批次一百零八~一百一十一）
result/                   工具信封契约：_ok/_err/_confirmation_required + 裸错误 dict
                          （BareError）+ 错误码
                          （bianque 解析端共用同一类型，漂移=编译期暴露）
sshx/                     SSH 基建：主机判定/校验/探测（含跳板感知）、凭证 staging
                          消费、拨号（密钥/密码认证链/跳板 direct-tcpip/known_hosts）、
                          批量与单命令执行、sudo 嗅探、会话收口规约
platform/                 Linux 通用原语：os-release 解析、rpm/debian 包族判定
                          （麒麟/openEuler/SUSE 系/UOS/云厂商 Linux 等多发行版）
servers/                  领域 server（一个目录 = 一个 server = 一条 catalog 登记）
    askops/               采集主力（14 工具：清单/快照/日志/进程/端口/探活 + 受审只读命令对 + 受审变更命令对）
    terminalx/            执行面（8 工具：安全门黑名单/风险评级/确认令牌 + 执行审计）
    securityx/            只读安全采集（12 工具）+ parsers/（22 个输出解析器）
                          witty 日志检测的重构设计见 docs/witty-log-detection-redesign.md（分期实施中）
    datasources/          声明式数据源（10 工具：prometheus/alertmanager/loki/elastic/nightingale/n8n 渲染物化出数）
    scriptx/              脚本环境采集与多文件读取（2 工具）
    kbx/                  RAGFlow 检索与健康（2 工具）
    upgradeassessor/      OS 升级评估采集（4 工具：硬件/系统/网络/安全清单）
    sysprobe/             系统探针分析器（2 工具：findings 分析/分组元数据）
    a2ax/                 A2A 卡片抓取与任务投递（2 工具）
    browserops/           浏览器自动化（8 工具：open/content/screenshot/tabs/close 只读 +
                          click/type/eval 执行档；chromedp 无头 Chromium，惰性首启，
                          BQ_BROWSER_PATH/HEADLESS 口径；SPA 正文/截图取证面，批次一百四十八）
manifest/ selfcheck/      治理子命令：清单 YAML（对齐 agentkit pack.ToolManifest）/
                          启动快速自检 JSON——均从 catalog 派生，零手写表
docs/contracts/           契约规范唯一权威源：工具信封 / 凭证 staging 布局 / manifest schema
docs/examples/            示例（如安全门外部规则 YAML）
legacypath/               测试辅助：定位 Python 真相源基线仓（默认同级 aiops-tools，
                          AIOPS_LEGACY_HOME 可覆盖）
```

**依赖方向**：`catalog → servers → (serverkit, result, sshx, platform)`；
治理子命令 → `catalog + serverkit`。无环；server 包不反向 import catalog。

**扩展：新增一个 server 三步**
1. `servers/<name>/` 实现 `Register(*serverkit.Registrar)`（工具用 `serverkit.Structured`
   规范双写出参——禁 `NewToolResultText`；信封形态见 `result` 包与
   `docs/contracts/tool-envelope.md`；程序化消费工具的 outputSchema 声明入
   serverkit 注册表，逐工具对拍载荷后加）；
2. `catalog/catalog.go` 的 `All()` 登记一条 Spec（Name/InfoName/APIVersion/Description/Register）；
3. 可选：登记 `SelfChecks`（自检附加项；工具数与 ssh config 目录是公共项）。

manifest/selfcheck/子命令/健康检查（bianque `/health` 的 `mcp-tools` 项）随之全部自动生效。

## 构建

```bash
make build    # 本机平台 → dist/bianque-tools
make cross    # 交叉矩阵 → dist/bianque-tools-{darwin-arm64,linux-amd64,linux-arm64}
make test     # go vet + 全量单测
```

bianque 侧对接：`etc/config-*.yaml` 的 `mcp.servers` 命令形如
`["/path/to/bianque-tools", "<server 名>"]`；健康探测 `/health` 的 `mcp-tools`
检查项即逐 server 跑 `bianque-tools selfcheck <server>`。

## 契约与兼容纪律

- 三份契约规范的唯一权威源在 `docs/contracts/`（工具信封 / 凭证 staging / manifest
  schema）：先改文档与 golden，再动代码，最后重跑消费方 parity 对拍。
- 依赖钉死 `mark3labs/mcp-go v0.43.0` + `golang.org/x/crypto v0.56.0`——升级必须过
  parity（mcp-go 1.x 有破坏性 API）。
- Python 真相源在独立基线仓（默认同级 `aiops-tools`，`AIOPS_LEGACY_HOME` 可覆盖）；
  tripwire 测试对照其源码（信封类前缀 token 归一后比对）。
