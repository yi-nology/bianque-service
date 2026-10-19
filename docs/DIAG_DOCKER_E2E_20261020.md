# 诊断链路在真实 Linux 容器主机上的实测报告（2026-10-20）

> 目的：补上「扁鹊」在**真实主机**上跑通「望闻问切」全链路的证据——此前只有 618 条
> mock 断言与一台 215 真机的部署记录，**从未在真机上验证过「平台能否真的 SSH 到一台
> Linux 主机、采到证据、判出结论、走到审批闸门」**。
>
> 本文是实弹记录，不是设计文档。所有结论都带原始输出或 `文件:行号`。
>
> 复跑入口：`scripts/diag-docker/run-diag-docker.sh`（可复制到别的机器重跑）。

---

## 0. 结论先行

**链路是真的通的，但「通」的范围比宣传口径窄。**

| 维度 | 实测结论 |
|---|---|
| SSH 采集 | ✅ 平台经凭证平面 SSH 进容器，采到真实 `df` / `du` / `/var/log` |
| 采集真伪 | ✅ 报告里是容器内的真实字节（`tmpfs 64M 64M 0 100% /data`） |
| 治理闸门 | ✅ 触发 `chain_gate` 审批单，人工批准后续跑 |
| 审计面 | ✅ 每次工具调用都过审计门（`readonly_allowlist` / `auto_proceed`） |
| **「诊断结论」** | ⚠️ **只有 tool 节点时，产出是「原始证据拼接」而非「判读结论」**——判读必须靠 LLM |
| 采集原文回取 | ❌ 平台**不存**完整采集原文，只存 400/600 字符截断片段 |
| mock 模式 | ⚠️ mock 的 LLM **不发 tool call**，所以 mock 下只有「链 tool 节点 / node-probe」能真调工具 |

**从「拿到容器」到「看到诊断结论」一共 5 步、端到端 4.72 秒**（详见 §3）。
真正卡人的不是链路，是**建链的 6 个动作**（§3.2）——其中 3 个会静默失败或误报成功。

> **可复现性**：脚本第 3 轮起链路全通（该轮 2 项自检误红是**我的断言写错**——
> 期望串与实际分隔符/报告口径不符，已修）；**第 4、5 轮连续 7 项自检全绿**，
> 证据逐字一致（`/data` 100%、目录排行、flaky-app 日志）。
> 第 1、2 轮暴露的是脚本自身缺陷（`ssh-keygen` 旧密钥、`$VAR` 吞多字节），已修。

---

## 1. 实测环境

| 项 | 值 | 说明 |
|---|---|---|
| 被诊断主机 | `bianque-diag-target` 容器 | Debian 12 + openssh-server 9.2p1 |
| 主机可达方式 | **端口映射** `127.0.0.1:22022 → 容器:22` | 见 §2.1 |
| 注入故障 A | `/data` 挂 64 MB tmpfs 并写满 | `df` 报 100% |
| 注入故障 B | `flaky-app` 每 5 秒崩一次并写 `/var/log/flaky-app.log` | 服务反复重启 |
| 平台 | `BQ_LLM_MOCK=1`，端口 8977 | mock 模式，不花 LLM 额度 |
| 平台数据 | 全落 `/tmp/bianque-diag-docker/` | 不碰本机 `bin/` `data/` `experts/` `knowledge/` |
| 凭证 | 平台凭证平面 `ssh` 类型实例 `diagdocker` | 私钥走 API 提交，不落配置文件 |
| 诊断链 | `workflow/custom/diag-docker`（4 个 tool 节点 + 1 个 approval 节点） | tool 节点是确定性直调，不经 LLM |

### 1.1 为什么必须用「链 tool 节点」而不是 LLM 节点

mock 模式的模型桩只回文本、**从不发 tool call**：

- `internal/llm/mock.go:184` `(*MockChatModel).reply` → 只构造 `schema.Message{Content: ...}`，无 `ToolCalls`。
- 于是走 LLM 节点的诊断，**永远碰不到 ask-ops**，产出全是占位文本。

链的 tool 节点是**不经 LLM 的确定性直调**：

- `internal/engine/scheduler/chain_nodes_basic.go:120` `runToolNode` → `Runner.InvokeTool(ctx, ..., server, name, raw)`
- 参数模板支持 `{{host}}`：`internal/engine/scheduler/chain_eval.go:107` `chainRenderValue`

> 这条是本轮最重要的**方法论结论**：mock 模式下验「平台能不能真的采到证据」，
> 必须走 tool 节点或 `POST /api/v1/chains/node-probe`，不能靠 LLM 节点。

---

## 2. 容器可达性：最终用了哪种方式、为什么

### 2.1 最终方案：端口映射 + `HostName 127.0.0.1` + `Port <映射端口>`

```
docker run -d --name bianque-diag-target --hostname bianque-diag-target \
  --privileged -p 127.0.0.1:22022:22 bianque-diag-target:local
```

平台侧凭证落成（`internal/credentials/render_ssh.go:19-23` 渲染）：

```
Host diagdocker
  HostName 127.0.0.1
  Port 22022
  User root
  IdentityFile <staging>/keys/diagdocker.pem
  IdentitiesOnly yes
  StrictHostKeyChecking accept-new
```

**为什么不用容器 IP**：macOS Docker Desktop 的容器跑在 Linux 虚拟机里，容器网段
（`172.17.0.x` 之类）对宿主机不可路由——宿主机 `ssh root@<容器IP>` 直接超时。
`--network host` 在 Docker Desktop 上等于「在虚拟机里 host 网络」，宿主机照样够不着。
端口映射是唯一在 macOS 上稳的路径。

**代价**：`--privileged` 是为了在容器内 `mount -t tmpfs` 造「磁盘写满」故障。

### 2.2 另一个被证伪的方案：直接注入 `BQ_SSH_CONFIG_DIR`

工具面确实支持环境变量直注（`tools/sshx/config.go:40-41` 读 `BQ_SSH_CONFIG_DIR` /
`BQ_SSH_PASSWORDS_DIR`），**工具面自己**跑得通（脚本外手工驱动 stdio 验证过：

```
{"jsonrpc":"2.0","id":2,"result":{"content":[{"type":"text","text":"{\"dir_usage\":\"922088\t/\n909460\t/usr\n10272\t/var\n…"}"}]}}
```

但**平台进程自己设这两个变量没用**：MCP 子进程走环境白名单（`procx.ChildEnv`），
子进程只拿到 `conf mcp.servers.<name>.env` 白名单里的条目 + 凭证平面注入的条目。
`etc/config-local.yaml` 的 ask-ops 段**没有 `env:` 白名单**，所以手工 `export
BQ_SSH_CONFIG_DIR=...` 不会被带进 MCP 子进程。

**平台内可行的两条路**：
1. **凭证平面**（本轮采用）：`POST /api/v1/credentials/create` 建 `ssh` 类型实例 →
   平台 staging 出 `ssh_config.d/<name>.conf` + `keys/<name>.pem` →
   注入 `BQ_SSH_CONFIG_DIR` / `BQ_SSH_PASSWORDS_DIR` 给 ask-ops 子进程。
   契约：`internal/credentials/defs/ssh.yaml:51-68`；消费端 `tools/sshx/config.go:57-80`。
2. 在 `etc/config-local.yaml` 的 ask-ops 段加 `env: [BQ_SSH_CONFIG_DIR, BQ_SSH_PASSWORDS_DIR]`
   （改配置文件，本轮不做——不属于本次交付范围）。

启动期凭证装配事件（`bq_event` 实录）：

```
credentials_staged  {"env_keys":["BQ_SSH_CONFIG_DIR","BQ_SSH_PASSWORDS_DIR"],"refs":["ssh:*"],"server":"ask-ops","trigger":"boot"}
credentials_staged  {"env_keys":["BQ_SSH_CONFIG_DIR","BQ_SSH_PASSWORDS_DIR"],"files":["ssh_config.d/diagdocker.conf","keys/diagdocker.pem"],"server":"ask-ops","staged":["diagdocker"],"trigger":"create"}
```

注意第一条：**零实例时也会注入这两个 env**（`internal/credentials/stage.go:297-300`
「base 条目按绑定类型恒注入」）。于是 staging 目录为空 → `tools/sshx/config.go:84-90`
的 glob 命中 0 个 `*.conf` → **静默回落到 `~/.ssh/config`**（运维自己的 SSH 配置）。
见 §4 缺口 #6。

---

## 3. 从「拿到容器」到「看到诊断结论」：几步、各花多久

### 3.1 运行时实测时间线（DB 落库时间戳，非估算）

第 5 轮（复跑，带计时的最终轮）实录：

```
会话创建      2026-10-20 02:02:42.987
审批单创建    2026-10-20 02:02:45.931   ← 4 次 SSH 采集跑完（+2.94 s）
审批决策      2026-10-20 02:02:47.150   ← 人工批准（+1.22 s）
会话成功      2026-10-20 02:02:47.607   ← 链收尾（+0.46 s）
```

（第 4 轮实录：创建 02:00:41.226 → 审批 02:00:44.381（+3.16 s）→ 决策 02:00:45.470
（+1.09 s）→ 成功 02:00:45.943（+0.47 s）。两轮一致。）

| 阶段 | 耗时 |
|---|---|
| 会话创建 → 审批单（4 个 tool 节点 SSH 采集） | **2.94 ~ 3.16 s** |
| 审批单 → 人工批准 | 1.09 ~ 1.22 s（人为） |
| 批准 → 会话成功 | 0.46 ~ 0.47 s |
| **合计（会话 → 结论）** | **4.62 ~ 4.72 s** |

准备阶段（一次性）：

| 阶段 | 耗时 |
|---|---|
| 构建工具面 + 平台（并行，`CGO_ENABLED=0`） | ~50 s（冷）；之后可用 `BQ_DIAG_SKIP_BUILD=1` 复用 |
| 构建目标镜像（Debian + openssh-server） | ~20 s 冷 / ~5 s 缓存 |
| 起容器 → sshd 就绪 | ~4 s |
| 注入故障（tmpfs 写满 + 崩溃循环） | ~7 s |
| 平台启动 → HTTP 200 | ~2 s |
| 建凭证 + 建链 + 启用 | <2 s |
| **脚本整体（复用二进制，镜像已缓存）** | **22.3 s**（含证据落盘与 7 项自检） |

### 3.2 「建链」这一步才是真卡点：6 个动作、其中 3 个会骗人

| # | 动作 | 卡点 |
|---|---|---|
| 1 | 起容器（装 openssh-server、配免密） | 镜像要 `apt-get`，需网络 |
| 2 | 平台起来 | **必须自己注入 `BQ_TOOLS_BIN`**，否则 7 个 server 全被剔除（§4 缺口 #2） |
| 3 | 建 SSH 凭证 | 私钥 PEM **换行必须保留**；压成一行 → SSH 报 `no key found`（§4 缺口 #4） |
| 4 | 建链模板 | **创建后是停用态**，必须再调一次 `/chains/enabled` 才进引擎视图（否则 `/chains/run` 报 409） |
| 5 | 触发 | `/chains/run` 传的是 **chain_id**（`cht-xxx`）不是 slug |
| 6 | 读会话 | **匿名视角被 403**，要拿 admin token（§4 缺口 #3） |

> 这 6 步在仓内**没有任何一处文档串起来**——README 的「API 速览」只讲
> `POST /sessions`，`docs/PACK_GUIDE.md` 讲链编辑器不讲「tool 节点 + `{{host}}`」
> 的可复现配方。

---

## 4. 易用性缺口清单（按阻塞程度排序）

### #1 【P0·会误判为「平台坏了」】批处理定界符自撞 → 整份性能快照被丢弃

**现象**：`get_performance_snapshot` 返回
`{"error":"SSH batch delimiter collision: a command's output contained the delimiter
'__AIOPS_BATCH_DELIM__47bbf5a86aa7ed78115c6f43a099ac2c', results unreliable"}`，
**本轮 3 次跑，3 次都中**（不是偶发）。

**根因（自观测碰撞）**：
- `tools/sshx/batch.go:43-49` `buildBatchScript`：批处理脚本 = 每条命令 + `echo <定界符>`，
  **整段脚本文本里含定界符**；
- `tools/servers/askops/commands.go:112-113` `top_cpu_procs` / `top_mem_procs`
  用 `ps -eo pid,ppid,user,%cpu,%mem,cmd`——`cmd` 列打印**每个进程的完整命令行**，
  其中就有那个正在跑批处理脚本的 `sh -c …` 进程 → **定界符出现在自己的输出里**；
- `tools/sshx/batch.go:54-60` `splitBatchOut`：`len(parts) > n+1` → **整批丢弃**（不是只丢那一条）。

容器内复现（`ps` 输出第 6 行就是批处理脚本自己）：

```
    378  0.0 sh -c ps -eo pid,%cpu,cmd --sort=-%cpu | head -11 echo __AIOPS_BATCH_DELIM__06daae0c7e61b0ccdc94461705feaf1b
```

**加重项**：`tools/sshx/batch.go:78-87` 的 `RandomDelimiter`（随机 16 字节）注释说
「随机化后碰撞概率归零」——**对自观测无效**：定界符不是「撞上随机值」，是**被脚本
自己印出来**。

**加重项 2**：业务失败面不冒泡（仓内既定设计，AGENTS.md「错误链优先」一节），
于是链节点状态是 **绿**的：

```
seq | step_type | status    | agent_slug
  4 | readonly  | succeeded | ask-ops.get_performance_snapshot   ← 报告里却是 error 载荷
```

**建议修法**（三选一，建议 ③）：
1. `splitBatchOut` 碰撞时**逐段容错**（取前 n 段 + 标记受污染的那条），别整批丢；
2. `buildBatchScript` 改成**把定界符写进环境变量**（`AIOPS_BATCH_DELIM=xxx`）而不是
   塞进脚本文本——脚本正文里就没有定界符了，`ps` 看不见；
3. `top_cpu_procs/top_mem_procs` 的 `ps` 输出**过滤掉自身命令行**（`grep -v "$AIOPS_BATCH_DELIM"`）。

> 这条直接命中「为什么这个平台的性能诊断经常说采集失败」——用户看到的是
> 「delimiter collision」，完全无法联想到「是我自己的 ps 打印了脚本」。

### #2 【P0·静默降级】`${BQ_TOOLS_BIN}` 未展开 → 7 个 MCP server 全被剔除，平台照常起

**实测（不设 `BQ_TOOLS_BIN` 起平台）**：

- 平台**正常启动**，`GET /api/v1/sessions` 返回 **200**；
- 启动日志 7 条剔除告警 + 1 条 ERROR：
  ```
  MCP server ask-ops: command "${BQ_TOOLS_BIN}" 环境变量展开为空（env 未设置？），该 server 已剔除
  …（security-assistant / terminal-assistant / script-assistant / datasources / sysprobe / knowledge-base 同）
  MCP 工具面装配不完整：7 个 enabled server 因环境变量展开为空被剔除（…）——专家将无采集工具可用，
  诊断报告会显性标注缺失。修复：export BQ_TOOLS_BIN=<bianque-tools 可执行文件>…
  ```
  （`internal/conf/config_mcp.go:153` 逐个 WARN；`:191` 汇总 ERROR）
- 试调工具返回 **`{"code":0,"data":{"output":"试调失败: MCP 池未装配"}}`**——
  **HTTP 成功 + code=0**，只有 output 里那句是失败。

**文档现状（要更正一条流传的说法）**：
- `README.md:25-29` **已经**写明「必须用 `make run` 而不是 `go run .`」，并把后果描述得很准；
- 但 `docs/PRODUCT_EVOLUTION_20261020.md:50` 仍写「`README.md:22-23` 教
  `BQ_LLM_MOCK=1 go run . -env local`（不导出 `BQ_TOOLS_BIN`）」——**该引用已过期**（README 工作树里已改）；
- `README.md:27` 说「6 个 enabled 的 MCP server」，`etc/config-local.yaml` 实为 **7 个**
  （ask-ops / security-assistant / terminal-assistant / script-assistant / datasources /
  sysprobe / knowledge-base）。

**建议修法**：
- 启动自检**失败即拒启**（采集面缺失 = 平台核心能力缺失，不该带着空工具面上线），
  或至少把 `tools_plane.go:315` 的「工具不可用，未能采集」在**首条**诊断报告里显著置顶；
- 修 `docs/PRODUCT_EVOLUTION_20261020.md:50` 的过期引用；`README.md:27` 的「6 个」改 7。

### #3 【P1·同一人读不到自己建的会话】链触发会话的 creator 记成 `user:` → 403

**现象**：`POST /api/v1/chains/run` 返回 `session_id`，随后 `GET /api/v1/sessions/<sid>`
返回 **`403 无权访问该会话`**——创建者自己也读不到。

**根因链**：
- `internal/service/chain_svc.go:423`：`s.sessionCreator(ctx, "chain", input, host, "",
  tpl.Slug, "", "user:"+by)`——`by` 取自 operator context，**auth 关闭时为空** →
  creator 落成字面量 **`"user:"`**；
- `biz/handler/bianque/common.go:165` `viewerOf` → auth 关闭时 role=anonymous、identity=`anonymous`；
- `biz/handler/bianque/common.go:207` `sessGuard` → `CanView`；
- `internal/service/session_svc.go:114-136` `canView`：非 admin 时要求
  `sess.Creator == v.Identity`（`"user:"` ≠ `"anonymous"`）→ 403。

**对照**：同文件 `biz/handler/bianque/bianque_api.go:2454` `entryViewerOf` 在 auth 关闭时
**会**升格成 admin，但 `sessGuard` 用的是 `viewerOf`——**两个入口不一致**。

**DB 实录**：

```
session_id          creator  entry  host       status
sess-1020-spszr2ss  user:    chain  diagdocker  waiting_approval
```

**建议修法**：`chain_svc.go:423` 的 creator 改用与普通建会话路径同一口径
（operator 为空时回退 `"anonymous"` 或直接不拼 `"user:"` 前缀）；
`biz/handler/bianque/common.go:207` 的 `sessGuard` 在 auth 关闭时改用 `entryViewerOf`。

### #4 【P1·假绿】凭证「测试」按钮只做 TCP 探活，坏私钥也报 ok

**实测**（私钥 PEM 被压成一行、根本解析不了）：

```
POST /api/v1/credentials/test  {"name":"diagdocker"}
→ {"code":0,"data":{"supported":true,"skipped":false,"ok":true,"reason":"","latency_ms":8}}
```

**根因**：`internal/credentials/defs/ssh.yaml:44-50` 声明的 test 块是
`tool: probe_host` + `success_path: reachable`；而
`tools/servers/askops/observe.go:266-279` `probePayload` 只做
`isLocalFn` / `sshx.ValidateHost` / **TCP 探活**，**从不做密钥认证**。

同一现象的第二处：`GET /api/v1/hosts/probe?host=diagdocker` 在坏私钥下也返回
`{"available":true,"reachable":true,"latency_ms":12}`。

**真正暴露问题的是业务调用**（采集时才炸）：

```
{"error":"SSH batch to diagdocker failed: SSH connect to diagdocker 超时/失败（>30s）: ssh: no key found"}
```

**建议修法**：给 ssh 类型加一个**做认证**的探活（`sshx.Dial` 成功即算通），
或让 test 块改用 `run_readonly_command`（真跑一条命令）判成功；
`hosts/probe` 的 `reachable` 语义在文案上区分「端口通」与「可认证」。

### #5 【P1·取证断链】完整采集原文不落库，报告里是 400/600 字符截断片段

**实测**：`get_logs` 的原始输出约 3 KB，但库里只有：

```
seq | agent_slug                        | length(report_json)
  5 | ask-ops.get_logs                  | 455
  2 | ask-ops.get_hardware_inventory    | 473
```

案例报告里也是被切断的半截 JSON：

```
…；[ask-ops.get_logs] {"dmesg_errors":"[171944.796853] Out of memory: Killed process 43606 (milvus) …
"var_log_recent":"===== /var/log/apt/history.log =====\nUpgrade: perl-base:arm64 (5.36.0-7+deb12u3…
```

**根因**：`internal/engine/scheduler/chain_nodes_basic.go:164`（snippet 400 字符）、
`:171`（结论 600 字符）、`:172`（证据 snippet 400 字符）。
且 `bq_artifact` 表**0 行**、链 tool 节点路径**不产生 `tool_result` 事件**
（`tool_result` 是 LLM 路径的事件类型）——**完整原文在平台里无处可取**。

**建议修法**：tool 节点把原始输出整段落 `bq_artifact`（或 step 的大字段），
报告里给「查看原文」的指针；片段截断应发生在**渲染层**而不是**存储层**。

### #6 【P2·静默回落】零 SSH 实例时 staging 为空 → 悄悄回落到运维自己的 `~/.ssh/config`

`tools/sshx/config.go:84-90`：`BQ_SSH_CONFIG_DIR` 非空时 glob `*.conf`；
**命中 0 个就回落 `~/.ssh/config`**。而凭证平面在**零实例时也注入**
`BQ_SSH_CONFIG_DIR`（`internal/credentials/stage.go:297-300`）→ 目录存在但空 →
**静默用上运维自己的 SSH 配置**。本轮靠沙盘 `HOME` 隔离才没污染本机 `~/.ssh`。

**建议修法**：`BQ_SSH_CONFIG_DIR` 非空且目录可读时**不回落到 `~/.ssh/config`**，
或回落时打一条 WARN。

### #7 【P2·容器目标的证据串味】`dmesg` 泄露宿主/兄弟容器的内核态

实测 `get_logs` 采到的 `dmesg_errors`：

```
[171944.796853] Out of memory: Killed process 43606 (milvus) total-vm:6929236kB, …
[172041.566396] Out of memory: Killed process 43955 (milvus) total-vm:1664916kB, …
```

这**不是**本容器的——`milvus` 是同机 Docker Desktop 虚拟机上的**兄弟容器**
（`bianque-milvus-1`）。容器与宿主共用内核，`dmesg` 必然是宿主的。
后果：诊断报告会拿**兄弟容器的 OOM** 当本机证据，**归因直接错**。

**建议修法**：采集面在容器语境下（`/proc/1/cgroup` 命中 docker/containerd、
`/.dockerenv` 存在）时**不采 dmesg**，或明确标注「宿主内核态，非本容器」。

### #8 【P2·排查盲区】`du -x` 不跨文件系统 → 独立挂载的「写满磁盘」在目录排行里看不见

`tools/servers/askops/dirusage.go:41`：`du -x -d 1 -k`（`-x` = 不跨文件系统）。
本轮故障 `/data` 恰好是独立 tmpfs 挂载 → `get_dir_usage` 的 `/` 排行里
**根本没有 `/data`**，只有 `get_hardware_inventory` 的 `df` 看到了 `100% /data`：

```
dir_usage: 922088 / ; 909460 /usr ; 10272 /var ; 2260 /etc ; 32 /run ; 20 /root …
df:        tmpfs 64M 64M 0 100% /data
```

**建议修法**：`get_dir_usage` 增加「按挂载点」的 `df -h` 维度（现在要靠另一个工具才看得到），
或至少在 `du -x` 结果里显式标注「已跳过 N 个独立挂载点」。

### #9 【P3·文档】链的「创建 → 启用」两步走没有提示

`POST /api/v1/chains/create` 建出来的模板 `Enabled: false`
（`internal/service/chain_svc.go:245`），不显式调 `POST /api/v1/chains/enabled`
就直接 `/chains/run` → **409**「链模板已停用，启用后再触发」。
建链接口的响应里没有「还需启用」这层提示。

**建议修法**：`create` 响应加 `enabled:false` + `next_action:"POST /api/v1/chains/enabled"`；
或 `create` 支持 `enabled` 入参。

### #10 【P3·一致性】`README.md:27` 说 6 个 enabled server，实为 7 个

见 §4 #2 末段。

---

## 5. 真实证据片段（原始输出，未加工）

### 5.1 容器内故障现状（`docker exec` 直看）

```
$ docker exec bianque-diag-target df -h /data | tail -1
tmpfs            64M   64M     0 100% /data
$ docker exec bianque-diag-target tail -2 /var/log/flaky-app.log
2026-10-19T18:00:36+00:00 [flaky-app] starting, will fail to bind
ERROR 2026-10-19T18:00:36+00:00 bind: address already in use
```

### 5.2 平台经 SSH 采到的磁盘事实（`ask-ops.get_hardware_inventory`, section=disk）

```json
{"disk":"NAME     SIZE TYPE FSTYPE MOUNTPOINT\nnbd0       0B disk        \n…\nvda    460.4G disk        \n`-vda1 460.4G part        /etc/resolv.conf\nvdb    646.1M disk        \n…\n===\nFilesystem      Size  Used Avail Use% Mounted on\noverlay         453G   21G  409G   5% /\ntmpfs            64M     0   64M   0% /dev\nshm              64M     0   64M   0% /dev/shm\n/dev/vda1       453G   21G  409G   5% /etc/hosts\ntmpfs            64M   64M     0 100% /data\n","lvm":"control\n===\n"}
```

> `tmpfs 64M 64M 0 100% /data` —— **这就是被诊断容器里那条 100% 的挂载**，
> 与 §5.1 的 `docker exec` 直看逐字一致。平台不是在编数据。

### 5.3 平台采到的目录体积排行（`ask-ops.get_dir_usage`, path=/）

```json
{"dir_usage":"922088\t/\n909460\t/usr\n10272\t/var\n2260\t/etc\n32\t/run\n20\t/root\n12\t/go\n4\t/tmp\n4\t/srv\n4\t/opt\n4\t/mnt\n4\t/media\n4\t/home\n4\t/boot\n"}
```

### 5.4 平台采到的「服务反复重启」证据（`ask-ops.get_logs`）

```
===== /var/log/flaky-app.log =====
2026-10-19T17:56:48+00:00 [flaky-app] starting, will fail to bind
ERROR 2026-10-19T17:56:48+00:00 bind: address already in use
2026-10-19T17:56:53+00:00 [flaky-app] starting, will fail to bind
ERROR 2026-10-19T17:56:53+00:00 bind: address already in use
2026-10-19T17:56:58+00:00 [flaky-app] starting, will fail to bind
ERROR 2026-10-19T17:56:58+00:00 bind: address already in use
2026-10-19T17:57:03+00:00 [flaky-app] starting, will fail to bind
ERROR 2026-10-19T17:57:03+00:00 bind: address already in use
2026-10-19T17:57:08+00:00 [flaky-app] starting, will fail to bind
ERROR 2026-10-19T17:57:08+00:00 bind: address already in use
…
```

同一份输出里还有**串味证据**（见 §4 #7）：

```
"dmesg_errors":"[171944.796853] Out of memory: Killed process 43606 (milvus) …\n[172041.566396] Out of memory: Killed process 43955 (milvus) …\n"
"journal_errors":"no journalctl\n"
```

> `journal_errors` 是 `no journalctl`——容器里没有 journald，
> 走的是 `/var/log` 文件兜底（工具描述里也写明了这一点）。

### 5.5 采集失败的那一项（`ask-ops.get_performance_snapshot`）

```json
{"error":"SSH batch delimiter collision: a command's output contained the delimiter '__AIOPS_BATCH_DELIM__47bbf5a86aa7ed78115c6f43a099ac2c', results unreliable (host=diagdocker)"}
```

**而环节状态是绿的**：

```
seq | step_type | status    | agent_slug
  4 | readonly  | succeeded | ask-ops.get_performance_snapshot
```

### 5.6 治理闸门证据

> 以下是**第 4 轮**实录（`session_id=sess-1020-y7jcrmwt`）；第 5 轮同样全绿。

审批单（`bq_approval`）：

```
appr-1020-tgrkg2q9-6f38 | approved | chain_gate | 1 | 02:00:44.381 | 02:00:45.470 | admin
```

事件流：

```
approval_requested     {"approval_id":"appr-1020-tgrkg2q9-6f38","host":"diagdocker","request_type":"chain_gate","risk_level":1}
chain_gate_requested   {"approval_id":"appr-1020-tgrkg2q9-6f38","chain":"workflow/custom/diag-docker","path":"4","prompt":"确认对 diagdocker 执行磁盘清理处置（删除 /data 下归档文件）？"}
approval_decided       {"approval_id":"appr-1020-tgrkg2q9-6f38","by":"admin","status":"approved"}
```

每次工具调用的审计裁决：

```
operation_audited | {"decider":"rule","mode":"confirm","op_type":"tool_call","reason":"白名单内只读采集工具","rule_id":"readonly_allowlist","tool":"get_hardware_inventory","verdict":"auto_proceed"}
operation_audited | {"decider":"rule","mode":"confirm","op_type":"tool_call","reason":"白名单内只读采集工具","rule_id":"readonly_allowlist","tool":"get_dir_usage","verdict":"auto_proceed"}
operation_audited | {"decider":"rule","mode":"confirm","op_type":"tool_call","reason":"白名单内只读采集工具","rule_id":"readonly_allowlist","tool":"get_performance_snapshot","verdict":"auto_proceed"}
operation_audited | {"decider":"rule","mode":"confirm","op_type":"tool_call","reason":"白名单内只读采集工具","rule_id":"readonly_allowlist","tool":"get_logs","verdict":"auto_proceed"}
```

> 采集**不是**绕过治理的：4 次调用逐次过审计门（`readonly_allowlist` 自动放行），
> 处置类动作必须过人工闸门（`chain_gate`，risk=1）。

### 5.7 平台产出的最终案例报告（节选，完整见脚本产物 `out/report.md`）

```markdown
## workflow/custom/diag-docker

**现象**：检测对象：diagdocker。主机磁盘占用高且某服务反复重启，请诊断并给出处置方案

**结论**：[ask-ops.get_hardware_inventory] {"disk":"…\ntmpfs            64M   64M     0 100% /data\n",…}
；[ask-ops.get_dir_usage] {"dir_usage":"922088\t/\n909460\t/usr\n…"}；
[ask-ops.get_performance_snapshot] {"error":"SSH batch delimiter collision: …"}；
[ask-ops.get_logs] {"dmesg_errors":"…","journal_errors":"no journalctl\n","var_log_recent":"…}

**证据要点**：
- [ask-ops.get_hardware_inventory] 链内工具节点采集原文（未经 LLM 提炼）（关键行：…）（编号：ask-ops.get_hardware_inventory#E1）
- [ask-ops.get_dir_usage] 链内工具节点采集原文（未经 LLM 提炼）（关键行：…）（编号：ask-ops.get_dir_usage#E1）
- [ask-ops.get_performance_snapshot] 链内工具节点采集原文（未经 LLM 提炼）（关键行：{"error":"SSH batch delimiter collision: …"}）（编号：ask-ops.get_performance_snapshot#E1）
- [ask-ops.get_logs] 链内工具节点采集原文（未经 LLM 提炼）（关键行：…）（编号：ask-ops.get_logs#E1）

**未决项与置信度**：
- 置信度：high
- 小结：工具节点采集：ask-ops.get_hardware_inventory；工具节点采集：ask-ops.get_dir_usage；工具节点采集：ask-ops.get_performance_snapshot；工具节点采集：ask-ops.get_logs
```

> **注意「结论」的性质**：这是**原始采集原文的拼接**（每段截到 600 字符），
> 不是「判读出的根因」。tool-only 链**不产出根因判读**——那需要 LLM 节点
> （或真模型）。这正是 §1 表格里「诊断结论 ⚠️」的含义。

---

## 6. 复跑：可直接复制的命令序列

```bash
cd /Users/zhangyi/my_project/bianque

# 一键跑完整实测（含自检；结束后容器/进程自动清理，证据留在 /tmp/bianque-diag-docker/out）
scripts/diag-docker/run-diag-docker.sh

# 复用已构建的二进制（第二轮起 ~22 s）
BQ_DIAG_SKIP_BUILD=1 scripts/diag-docker/run-diag-docker.sh

# 排障：保留容器与沙盘
BQ_DIAG_KEEP=1 scripts/diag-docker/run-diag-docker.sh
```

脚本自检项（任一不绿即非 0 退出）：

```
PASS  SSH 采集到容器真实磁盘占用（/data 100%）
PASS  SSH 采集到容器真实目录体积排行
PASS  采集到容器内反复重启服务的日志
PASS  案例报告含容器内证据
PASS  审批闸门被触发并批准
PASS  每次采集都过了审计闸门
PASS  审批单已落库
NOTE 案例报告不含闸门问语（approval 是闸门不是报告节点，按设计不进结论聚合）
KNOWN 性能快照命中批处理定界符自撞（见报告「易用性缺口」#1）
```

### 6.1 手工分步复现（不跑脚本时）

```bash
# 1) 被诊断主机
docker build -t bianque-diag-target:local scripts/diag-docker/target   # 需先放 id_rsa.pub
docker run -d --name bianque-diag-target --hostname bianque-diag-target \
  --privileged -p 127.0.0.1:22022:22 bianque-diag-target:local
docker exec bianque-diag-target bash -c 'mkdir -p /data; mount -t tmpfs -o size=64m tmpfs /data; dd if=/dev/zero of=/data/backup-archive.bin bs=1M count=200 2>/dev/null; true'

# 2) 平台（必须自己注入 BQ_TOOLS_BIN，否则 7 个 MCP server 全被剔除）
CGO_ENABLED=0 go build -ldflags "-s -w" -o /tmp/bianque-tools ./tools/cmd/bianque-tools
CGO_ENABLED=0 go build -o /tmp/bianque . && \
HOME=/tmp/bq-home BQ_LLM_MOCK=1 BQ_SERVER_PORT=8977 \
BQ_SQLITE_PATH=/tmp/bq-data/bianque.db BQ_EXPERTS_DIR=/tmp/bq-experts \
BQ_KNOWLEDGE_DIR=/tmp/bq-knowledge BQ_RAG_BACKEND=local \
BQ_TOOLS_BIN=/tmp/bianque-tools BQ_CREDENTIAL_KEY=$(openssl rand -hex 32) \
  /tmp/bianque -env local &

# 3) 凭证 → 链 → 触发 → 审批
BASE=http://127.0.0.1:8977
curl -s -X POST -H 'Content-Type: application/json' "$BASE/api/v1/credentials/create" \
  -d '{"name":"diagdocker","type":"ssh","fields":{"address":"127.0.0.1","port":"22022","username":"root","private_key":"<PEM 保留换行>"},"scope":"global"}'
curl -s -X POST -H 'Content-Type: application/json' "$BASE/api/v1/chains/create" \
  -d '{"slug":"workflow/custom/diag-docker","name":"容器主机诊断实测链","spec_yaml":"<见 scripts/diag-docker/run-diag-docker.sh 里的 chain.yaml>"}'
# → 记下返回的 chain.id，再 POST /api/v1/chains/enabled {"chain_id":"cht-xxx","enabled":true}
curl -s -X POST -H 'Content-Type: application/json' "$BASE/api/v1/chains/run" \
  -d '{"chain_id":"cht-xxx","input":"主机磁盘占用高且某服务反复重启，请诊断并给出处置方案","host":"diagdocker"}'
# → 轮询 GET /api/v1/approvals 拿 approval_id，再 POST /api/v1/approvals/<id>/decide {"decision":"approved"}
```

---

## 7. 本轮遇到的全部失败与绕行

| # | 失败现象 | 根因 | 绕行 |
|---|---|---|---|
| 1 | 平台启动即退：`主密钥环境变量非法: 须为 32 字节` | 我拼的 `BQ_CREDENTIAL_KEY` 只有 42 字符 | 改用 `openssl rand -hex 32` |
| 2 | 采集报 `ssh: no key found` | **我的** JSON 拼装把 PEM 换行删了（`tr -d '\n'`）→ 私钥不可解析 | 用 python `json.dumps` 拼装，保留换行；脚本已固化 |
| 3 | `GET /sessions/<sid>` 返回 403 | 链会话 creator 记成 `"user:"`（仓内缺陷，§4 #3） | 登录 admin 拿 token 后带 `Authorization: Bearer` |
| 4 | `get_performance_snapshot` 整份失败 | 批处理定界符自撞（仓内缺陷，§4 #1） | 无绕行（只能记录）；已给修法 |
| 5 | `chains/run` 返回 409「链模板已停用」 | `create` 建出来是停用态 | 再调 `POST /chains/enabled` |
| 6 | 脚本第二次跑挂在 `ssh-keygen` | 旧密钥文件在，ssh-keygen 交互提示 | 脚本内先 `rm -f` 旧密钥 |
| 7 | 脚本报 `CHAIN_ID?: unbound variable` | bash 在 C locale 下把 `$CHAIN_ID（` 的多字节首字节吞进变量名 | 改用 `${CHAIN_ID}` |
| 8 | 首次 `chains/node-probe` 报 `试调失败: MCP 池未装配` | 那一轮实例没起（`$SB` 变量没导出，二进制路径错） | 补上变量后重跑 |
| 9 | 平台建链时报「工具未在 MCP 面发现」告警 | 建链时工具面还没起 | 属 ⚠ 建议级，不阻断；建链后即可用 |

> 其中 **#2、#6、#7、#8 是我自己的脚本/操作错误**，已修进脚本；
> **#3、#4 是仓内真实缺陷**，已写进 §4。
> #1 暴露的是「主密钥不设就自动生成在 `data/credentials.key`」的行为——
> 本轮显式设 env，**避免往本机 `data/` 写文件**。

---

## 8. 清理确认

| 项 | 状态 |
|---|---|
| 容器 `bianque-diag-target` | ✅ `docker rm -f` 已执行，`docker ps -a` 查无此容器 |
| 平台进程 | ✅ 已退出（`kill` + 兜底 `kill -9`），8977 端口已释放 |
| MCP 子进程（ask-ops 等） | ✅ 随平台进程退出；脚本兜底 `pkill -f <沙盘>/bin/bianque-tools` |
| 临时目录 | 沙盘 `/tmp/bianque-diag-docker/`（含 `data/` `experts/` `knowledge/` `home/` 沙盘） |
| **本机用户资产** | ✅ **未触碰**：`bin/bianque`、`data/`、`experts/`、`knowledge/`、`scripts/eval-golden/out/` 均无改动 |

> 脚本默认在结束时删容器、停进程，**保留** `$SB/out/` 下的证据供复查；
> 复查完可 `rm -rf /tmp/bianque-diag-docker`（全是一次性产物）。

---

## 9. 交付物清单

| 路径 | 说明 |
|---|---|
| `scripts/diag-docker/run-diag-docker.sh` | 可复跑实测脚本（9 步 + 7 项自检 + 自动清理） |
| `scripts/diag-docker/target/Dockerfile` | 被诊断主机镜像（Debian + openssh-server，仅公钥登录） |
| `docs/DIAG_DOCKER_E2E_20261020.md` | 本文 |
