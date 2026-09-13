# kyaiops-tools Go 重构设计 —— 单二进制 MCP 工具面（bianque 对接优化）

日期：2026-09-13
状态：已实施（2026-09-13，SDD 执行记录见 docs/superpowers/plans/2026-09-13-kyaiops-tools-golang-rewrite.md 与 .superpowers ledger）
涉及仓库：`lacus/kyaiops-tools`（主体）、`bianque`（配置与文档小改）

## 0. 背景与动机

kyaiops-tools 现为 7 个 Python FastMCP server，bianque 实际使用其中 5 个（33 个工具，约 5700 行 Python）：

| server | 工具数 | 与 bianque 的耦合点 |
|---|---|---|
| ask-ops | 9 | 采集主力；post-verify 硬编码 `get_performance_snapshot`；凭证平面注入 `BQ_SSH_CONFIG_DIR`；跳板密码认证 |
| terminal-assistant | 8 | 执行面 `shell_execute` 内层 JSON 契约（`internal/engine/executors/realrun.go` 硬解析）；安全门 `BLACKLISTED` 语义（smoke_test 断言）；确认令牌 |
| security-assistant | 12 | 技能 requires_mcp（security-ssh-attack 等 4 个技能）；治理清单对账样例 |
| script-assistant | 2 | `get_system_env` / `read_files` |
| knowledge-base | 2 | RAGFlow 检索（`KB_API_KEY`/`KB_BASE_URL` 注入）；bianque agent 未授予其工具，仍保留 |

未被 bianque 引用：`witty_log_detection`（OCR/离线模型栈 + systemd 服务）、`upgrade-assessor`。

**痛点**：每个 server 需独立 venv（python3.13 + mcp/paramiko/starlette/uvicorn），bianque 的 `etc/config-*.yaml` 硬编码 5 份 `.venv/bin/python` 绝对路径；新机部署 = 先装 uv/Python 再建 5 个环境；smoke 测试无 venv 只能 skip。

**目标**：单个静态 Go 二进制 `kyaiops-tools`，子命令选择 server；部署 = 拷一个文件；bianque 只改启动命令；**线缆契约 100% 兼容**，bianque e2e 全量作为验收网；另交付纯增量的交互/协议优化（manifest/selfcheck/version）。

## 1. 决策记录

| 分叉 | 决策 | 理由 |
|---|---|---|
| Go 全量重写 vs Go壳+Python vs 外置 sh | **Go 全量重写** | 工具底层本就是 exec shell 命令（ps/df/journalctl…），Go 原生保留；sh 无法合理实现 MCP JSON-RPC；保留 Python 不解决部署痛点 |
| 移植范围 | **仅在用 5 个** | witty_log_detection 的 OCR/嵌入模型栈 Go 无法等价移植且 bianque 未引用；upgrade-assessor 未引用 |
| 协议姿态 | **兼容 + 纯增量增强** | e2e 180/180 是验收网；破坏式协议优化需两仓联动全量回归，收益不配风险（留待另行立项） |
| MCP SDK | **mark3labs/mcp-go v0.43.0** | agentkit/bianque 已依赖同一库（client 侧），server 侧同族最稳 |
| 仓库形态 | **原仓新增 Go 树，Python 共存过渡** | 平行对拍需要两套并存；验收后是否删 Python 由用户拍板 |
| 二进制形态 | **单二进制 + 子命令** | 一个构建产物、一份交叉编译；按 server 子命令保持 bianque 治理面（启停/清单/授予）不变。不做「单 server 聚合所有工具」——破坏按 server 授权模型 |

## 2. 目标架构（kyaiops-tools 仓内新增）

```
kyaiops-tools/
├── go.mod                          # module：code.kylinos.cn/server/kyaiops-tools（私有仓，不经 proxy 拉取，路径仅作标识）
├── cmd/kyaiops-tools/main.go       # 子命令：ask-ops | terminal-assistant | security-assistant | script-assistant | knowledge-base | manifest | selfcheck | version
└── internal/
    ├── serverkit/   # mcp-go stdio 装配：serverInfo、工具注册（名称/描述/schema）、stderr 日志、信号优雅退出
    ├── result/      # 三信封构造器 _ok/_err/_confirmation_required + 错误码常量（§3.2）
    ├── sshx/        # common.py/ssh_pool.py 移植：is_local、probe/validate、exec batch、known_hosts、~/.ssh/config 目录解析、跳板密码认证（direct-tcpip）、连接池、KYAIOPS_SSH_* 环境变量契约
    ├── platform/    # os-release 解析、rpm/debian 族判定、平台画像（ask-ops _parse_platform）
    ├── auditlog/    # terminal-assistant audit.py 移植（操作审计落盘）
    ├── askops/      # 9 工具
    ├── terminalx/   # 8 工具 + safety（黑名单/风险评级/确认令牌 TTL 300s）
    ├── securityx/   # 12 工具 + _parsers.py 移植
    ├── scriptx/     # 2 工具
    └── kbx/         # 2 工具（RAGFlow HTTP 客户端）
```

- 每个工具 = `(ctx, argsJSON) → JSON 字符串`，由 serverkit 包进 MCP `content[0].text`（与 FastMCP dict 返回等价）。
- **stdout 只走 MCP JSON-RPC**；日志全走 stderr（沿用现 Python 行为，stdio 模式下生死攸关）。
- 二进制并发模型：单 server 单进程，与现状一致；bianque 池 lazy 拉起、退出回收，无需守护化。

## 3. 线缆契约（冻结，逐条验收）

### 3.1 传输与枚举
- stdio JSON-RPC；`initialize`/`tools/list`/`tools/call` 由 mcp-go 承接。
- serverInfo.name 与现 SERVER_NAME 一致（ask-ops / security-mcp / …）。
- 33 个工具名、入参名、参数类型、默认值**逐字保留**（清单见各 server/tools.py 源码，实现计划逐工具列表）。
- inputSchema 语义对齐 FastMCP：有默认值的参数不进 `required`；描述文本原样搬运（LLM 直接阅读）。

### 3.2 三信封（terminal-assistant 定义，其内通用；其余 server 的输出形状由 §7.2 golden 测试逐工具钉死）
```
_ok:    {"success": true,  "data": {...}}
_err:   {"success": false, "error": {"code", "message", "suggestion"}}
_confirm: {"success": false, "data": {"status": "confirmation_required", "token", "risk", "description"}}
```
- 错误码集合保留：`BLACKLISTED / INVALID_TOKEN / HOST_UNREACHABLE / SSH_ERROR / SESSION_NOT_FOUND / INVALID_PARAMS / NOT_SUPPORTED / SUDO_PASSWORD_REQUIRED` 及各 server 既有码（实现计划阶段从源码穷举成表）。
- `shell_execute` 契约（bianque `realrun.go` 硬解析）：`content[0].text` 内层 JSON 的 `data` 含 `stdout/stderr/exit_code` 三键，键名逐字保留。
- 安全门次序保留：黑名单 → 风险评级 → 令牌验证；`rm -rf /` 必返 `error.code=BLACKLISTED`；确认令牌 TTL 300s、一次性绑定 tool/action/host。
- bianque 侧 `UnwrapMCPText`（信封剥离）无需任何改动。

### 3.3 环境变量契约
`KYAIOPS_SSH_KEY_PATH / KYAIOPS_SSH_USER / KYAIOPS_SSH_PASSPHRASE / KYAIOPS_SSH_KNOWN_HOSTS / KYAIOPS_SSH_STRICT_HOST_KEY / BQ_SSH_CONFIG_DIR / KB_API_KEY / KB_BASE_URL` 及实现计划阶段从 common.py/config.py 穷举的完整清单，行为照抄。

### 3.4 已知坑位行为照抄（源码注释即规格）
- `is_local`：回环全段（127/8、::1 各形态）、IPv6 归一、大小写归一；**不做** `getaddrinfo(hostname)` 推断（Kylin `/etc/hosts` 把 hostname 映到 127.0.1.1 的坑）。
- 工具注册闭包内的命名遮蔽问题（ask-ops tools.py `probe_host` 别名注释）在 Go 中不存在，但工具行为（probe 结果形状）不变。
- api_version 语义保留（ask-ops 0.1.0）。

## 4. 关键移植映射

| Python | Go 方案 | 风险 |
|---|---|---|
| paramiko SSH + 跳板密码认证（direct-tcpip 通道） | `golang.org/x/crypto/ssh`：跳板连接上 `OpenChannel("direct-tcpip")` + `NewClientConn`；密码认证 password/keyboard-interactive 双试 | **最高**——M2 最先攻坚，kylin-39 跳板实弹 |
| `~/.ssh/config` 目录化解析（BQ_SSH_CONFIG_DIR） | 移植 common.py 解析子集；实现计划逐键核对（Hostname/User/Port/IdentityFile/ProxyJump/…，以源码为准） | 高 |
| TokenStore（内存 TTL 300s） | map+mutex+惰性过期清扫 | 低 |
| terminal_session 会话池（create/close/list） | 连接池（mutex map + 空闲保活） | 中 |
| `_parsers.py`（579 行安全日志解析） | 逐函数移植 + golden 测试 | 中（量大） |
| `os-release`/包族/平台画像 | platform 包 + fixtures 单测 | 低 |
| FastMCP schema 生成 | mcp-go `mcp.NewTool(...)` 显式声明 | 低（§3.1 对齐） |

不移植：witty_log_detection（模型栈）、upgrade-assessor；二者的 Python 目录原样保留，README 标注运行时并存关系。

## 5. 交互与协议优化（纯增量，bianque 可选消费）

1. `kyaiops-tools manifest <server>`：stdout 输出该 server 的工具治理清单 YAML（工具名/描述/schema 摘要/manifest_version），供 bianque 治理层 `declared_tools` 对账使用——消除手写 `mcp/<server>.yaml` 与实现的漂移（现状 P10-B 用手写残缺清单做对账样例）。
2. `kyaiops-tools selfcheck <server>`：非交互健康自检（工具注册数、KB 配置状态、SSH 子系统就绪、config 目录可读），退出码 0/1——bianque 启动健康探测从「等 6s+ 的 tools/list 往返」获得可选的快速探针。
3. `kyaiops-tools version`：二进制版本 + git rev；各 server 内部 `_API_VERSION` 语义保留。
4. stderr 日志格式对齐现 Python `%(...)s` 格式，便于既有日志采集/人肉排查习惯无缝延续；`-v` 开 debug。
5. 工具出参 JSON 键序稳定（Go struct 序），平行对拍与对账可 diff。

## 6. bianque 侧配套改动（小批量，随 M6）

- `etc/config-local|smoke|auth|cluster-a|cluster-b.yaml`：5 处 `command` 改为 `["<bin>", "<server>"]`；`cwd` 字段可删可留（Go 二进制不依赖 cwd，保留亦无害）。
- `internal/mcpclient/smoke_test.go`：硬编码路径改为二进制路径探测（环境变量 `KYAIOPS_TOOLS_BIN` 覆盖，缺省仓内构建产物），「无产物自动 skip」语义保留。
- 文档：`docs/SYSTEM_INTRO.md`、`docs/PACK_GUIDE.md`（若有 kyaiops 部署段落）、`docs/OPENOCTA_RESEARCH.md` 不涉及。
- **不改**：runner / protocol / executors / 治理逻辑（契约未动）。

## 7. 测试与验收

1. **Go 单测**：platform / safety / is_local / ssh-config 解析 / 三信封与错误码 / TokenStore TTL——有 pytest 的（upgrade-assessor 仅作风格参考）以源码行为为准补齐。
2. **契约 golden 测试**：33 工具各取代表输入，断言输出 JSON 键集合、错误码、`content[0].text` 形态。
3. **Python↔Go 平行对拍**：脚本同时驱动两套 stdio server，`tools/list` diff + 本机可执行的只读工具抽样 `tools/call`，`jq -S` 归一化后 diff（对拍范围：ask-ops 9 项中本机可跑的、script-assistant 2 项、kb health）。
4. **真实验收**：bianque e2e 全量 180/180（config 已切 Go 二进制，8933 隔离端口跑，不动用户 8900 实例）；`mcpclient/smoke_test` 实跑（含 `rm -rf /` → BLACKLISTED）。
5. **交叉编译矩阵**：darwin/arm64（开发机）+ linux/amd64 + linux/arm64（麒麟目标机）；`CGO_ENABLED=0` 静态。
6. **实弹**：ubuntu-lab 容器（:2223）与 kylin-39 跳板链路（密码认证 direct-tcpip 是重点）。

## 8. 里程碑（供 writing-plans 展开）

| 里程碑 | 内容 | 出口判据 |
|---|---|---|
| M1 | 仓内脚手架 + serverkit + result + platform + manifest/selfcheck/version | 单测绿；`version`/`selfcheck` 可跑 |
| M2 | **sshx**（跳板密码认证先攻坚）+ askops 9 工具 | 平行对拍 ask-ops 本机项零差异；kylin-39 实弹 |
| M3 | terminalx safety + 8 工具 + audit | 契约 golden 绿；bianque smoke（BLACKLISTED/内层 JSON）绿 |
| M4 | scriptx + kbx | 对拍绿 |
| M5 | securityx 12 工具 + _parsers | golden 绿；security-ssh-attack 技能 e2e 路径过 |
| M6 | bianque 配置切换 + smoke/e2e 全量 | e2e 180/180 |
| M7 | 文档（两仓 README/DEPLOYMENT）+ 收尾 | Python 删除与否留用户拍板 |

## 9. 风险与对策

- **SSH 跳板密码认证移植失真** → M2 首项 + 实弹环境前置准备；paramiko 行为以「kylin-39 跳板连通」为唯一判据。
- **FastMCP 隐性行为**（schema required 数组、None 字段省略、unicode 转义）→ 对拍脚本兜底 + golden 测试钉死。
- **33 工具行为漂移** → e2e 180/180 全量验收网，任何一步不绿不进下一里程碑。
- **两仓联动窗口期**（Go 二进制未就绪时 bianque 配置先行切换会导致拉起失败）→ M6 一次性切换；切换前 config 仍指 Python。
- witty_log_detection 的 systemd 服务与 embedding 缓存不受影响（未触碰）。

## 10. 明确不做

- 不改 MCP 传输方式、信封结构、字段名（破坏式优化另立项）。
- 不移植 witty_log_detection / upgrade-assessor。
- 不动 bianque runner / 审批 / 治理逻辑。
- 本设计不删除 Python 实现（验收后由用户拍板）。
