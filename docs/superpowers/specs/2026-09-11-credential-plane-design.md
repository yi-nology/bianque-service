# 凭证平面（Credential Plane）设计 —— 声明式类型 + 内建引擎（方案 B）

日期：2026-09-11 ｜ 状态：设计稿（待评审） ｜ 前置：`2026-09-10-expert-skill-mcp-full-plan.md`（三平面解耦）、`2026-09-10-pluggable-experts-design.md`（领域包）

## 0. 定位与不变量

bianque 已有三平面：专家 / 技能 / MCP。本设计新增**第四平面：凭证**。目标一句话：

> 任意一种「接入目标所需的凭据」（SSH 私钥、kubeconfig、将来的数据库/云 API 密钥）在控制台录入一次，
> 平台负责**加密存储、连通性测试、按声明注入给消费它的 MCP server**；
> 新增一种凭证类型只需写一个 YAML，不改平台代码。

沿用三平面的铁律并扩展：

| 不变量 | 凭证平面的映射 |
|---|---|
| 文件管定义 | 凭证**类型**（schema/test/inject 声明）= `internal/credentials/defs/*.yaml`，go:embed |
| DB 管实例 | 凭证**实例**（密文 payload）= `bq_credential` 表，AES-256-GCM 加密 |
| 页面管启停 | 控制台凭证页：CRUD / 启停 / 测试 / 审计轨迹 |
| 运行时不做第四闸 | 凭证不参与会话治理链与审批；它只服务 MCP 进程装配 |

与三平面的关系：**平行的独立平面，不进 pack、不进 reload**（v1）。P3 再考虑类型文件随 pack 分发。

## 1. 目标 / 非目标

**P1（本文范围，一期闭环）**

1. 凭证类型声明式引擎：schema 渲染表单、校验矩阵、测试委托、注入白名单。
2. 内建两类型：`ssh`（含跳板引用）与 `kubeconfig`，完整闭环。
3. 注入通道：MCP server conf 声明 `credentials` 引用 → spawn 前物化 staging 文件 + 追加 env。
4. API 8 条 + 控制台凭证页 + 审计事件 6 种 + logredact 扩展。
5. 主密钥管理与日志/落库全链路不泄密文。

**非目标（P1 明确不做，见 §16 分期）**

- SSH **密码认证**（ssh_config 无法表达 password，需 ask-ops 扩展 API，P2）
- k8s MCP server 本身（kubeconfig 注入 v1 只做到 staging+env，端到端消费等 k8s 领域包）
- 类型文件热 reload、密钥轮换、per-use 审计、外部密钥后端（Vault）、审批联动
- 独立「主机台账」实体（v1 靠「凭证实例名 = SSH 别名」隐式关联，见 §8.3）

## 2. 总体架构

```
控制台凭证页 ──/api/v1/credentials*──> service.CredentialSvc ──> credentials.Store ──> bq_credential
                 /api/v1/credential-types      （operator/审计薄壳）      │  AES-256-GCM
                 /api/v1/audit?type_prefix=                          │
                                                                     │ emit 审计
类型定义 defs/*.yaml ──boot 加载──> credentials.Registry          bq_event（同步落库+广播）
（go:embed，校验矩阵）                 ▲
                                      │ schema/校验/渲染
main.go MCP 装配循环 ──> credentials.Stager.Stage(server)
                          ├─ 解析 conf 引用 type:name / type:*
                          ├─ Store 取实例 → 解密 → 类型 Renderer 生成文件（ssh_config.d/、keys/、kubeconfig/）
                          └─ 返回追加 env（KEY=VALUE）→ 并入 agentkitmcp.ServerConfig.Env → Pool 拉起
```

关键事实依据（均已核实）：

- agentkit v0.8.4 `mcp/pool.go`：`Env []string` 条目**含 `=` 即字面注入**、未列出的变量一律不继承（白名单）——平台追加 `KEY=VALUE` 即可注入，**无需改 agentkit**。
- `main.go:244-256` 是唯一装配点：遍历 `cfg.MCP.Servers` 构造 `ServerConfig`，在此接入 Stager。
- `internal/conf/config.go:137-147` `MCPServer.Env` 语义注释已区分「纯名透传 / KEY=VALUE 字面」，conf 结构体加一个 `Credentials []string` 字段即可。

## 3. 目录与模块布局

```
internal/credentials/
  credentials.go   // Registry：Load(defs)/Get/List；RWMutex（对齐 agents.Registry 的闭包锁风格）
  schema.go        // CredentialType/FieldDef/TestSpec/InjectSpec + Validate()（§4.3 校验矩阵）
  store.go         // Store：CRUD + Encrypt/Decrypt + Masked 视图；依赖 repo.DB
  crypto.go        // 主密钥加载/生成、Seal/Open（AES-256-GCM）
  stage.go         // Stager：Resolve 引用 → Materialize(server) → (files[], envKV[])；Cleanup
  render_ssh.go    // ssh 类型内建 Renderer（Host 块 + 私钥文件）
  render_kube.go   // kubeconfig 类型内建 Renderer（整文件落盘）
  *_test.go
  defs/
    ssh.yaml
    kubeconfig.yaml      // go:embed all:defs（对齐 agents seed 的 all: 前缀坑）
internal/service/credential_svc.go   // handler 薄壳：operator 提取 + 调 credentials.Store/Stager + emit 审计
internal/model/models.go             // + Credential（bq_credential）
internal/repo/open.go:41             // AutoMigrate 表清单 + bq_credential（双方言同一来源）
idl/bianque.thrift                   // + 8 个方法（§10）
```

依赖方向：`service → credentials → (repo, model)`；`credentials` 不 import `service`；`main.go` 持有三者完成装配。`credentials` 不依赖 agentkit（Stager 只输出 `map`/`[]string`，由 main 并入 ServerConfig）。

## 4. 凭证类型定义规范

### 4.1 YAML schema

```yaml
# internal/credentials/defs/ssh.yaml
api_version: credential.bianque.io/v1
kind: CredentialType
metadata:
  name: ssh
  title: SSH 凭证
  maturity: stable
spec:
  fields:
    - name: address
      title: 主机地址
      kind: string
      required: true
      placeholder: "IP 或主机名"
    - name: port
      title: 端口
      kind: int
      default: "22"
    - name: username
      title: 登录用户
      kind: string
      required: true
    - name: private_key
      title: 私钥（PEM）
      kind: secret_multiline
      mask: fingerprint        # 掩码模式：指纹，见 §7.4
      help: "OpenSSH/PEM 私钥全文；编辑时留空=保持不变"
    - name: passphrase
      title: 私钥口令（可选）
      kind: secret
    - name: via
      title: 跳板机
      kind: credential_ref
      ref_type: ssh            # v1 仅允许同类型引用（§16 风险 6）
      required: false
      help: "引用另一条 SSH 凭证作为 ProxyJump"
  test:                        # 可选；声明则控制台出现「测试」按钮
    server: ask-ops
    tool: probe_host
    args:
      host: "${name}"          # 插值：${name}=实例名，${field}=字段值
    success_when:
      path: reachable          # 响应内层 JSON 的一层路径
      equals: true
  inject:
    renderer: ssh-host         # 内建渲染器名（见 §5）；与 files.content_from 二选一机制
    files:
      - path: "ssh_config.d/${name}.conf"   # 相对 staging 根；禁止 .. 与绝对路径
        mode: "0600"
      - path: "keys/${name}.pem"
        mode: "0600"
        content_from: private_key        # 直接取字段值写文件
        when: "private_key != ''"        # 字段存在性守卫（v1 仅支持 != ''）
    env:
      - name: BQ_SSH_CONFIG_DIR
        value: "${staging_dir}/ssh_config.d"   # ${staging_dir} 由引擎填充（绝对路径）
```

```yaml
# internal/credentials/defs/kubeconfig.yaml
api_version: credential.bianque.io/v1
kind: CredentialType
metadata:
  name: kubeconfig
  title: K8s 集群凭证
  maturity: experimental        # k8s MCP server 未落地，端到端消费待领域包
spec:
  fields:
    - name: kubeconfig
      title: kubeconfig 全文
      kind: secret_multiline
      required: true
      mask: fingerprint
  inject:
    files:
      - path: "kubeconfig/${name}.yaml"
        mode: "0600"
        content_from: kubeconfig
    env:
      - name: KUBECONFIG
        value: "${staging_dir}/kubeconfig/${name}.yaml"
```

**注入三机制的确切分工**：`files[]` 中**带 `content_from` 的条目**直接写字段值（引擎通用实现）；**不带 `content_from` 的条目**由类型级 `renderer` 生成（如 ssh 的 Host 块是多字段组合）。类型存在无 `content_from` 的 files 条目却未声明 `renderer` → 校验失败（见 §4.3）。

**kind 词表（v1 固定 6 种，控制台按此映射 antd 控件）**：`string`→Input、`int`→InputNumber、`bool`→Switch、`enum`→Select（需 `options: []`）、`secret`→Input.Password、`secret_multiline`→TextArea(rows=8)、`credential_ref`→Select（选项=listCredentials(ref_type 且 enabled)）。

**api_version 门**（对齐领域包）：主版本号不等于引擎已知主版本 → 该类型加载失败并记入启动告警；未知 kind / 非法结构同理（单类型失败不拖垮其他类型，Registry 保留合法者）。

### 4.2 渲染模型：声明「什么」，内建实现「怎么」

安全上有意的收窄：YAML **不含 Go template / 脚本**。三种受控机制：

1. `files[].content_from`：把某字段值原样写文件（kubeconfig 用）；
2. `files[].path` + 类型级 `renderer`：由内建 Go Renderer 生成（ssh 用，因为 Host 块是多字段组合 + 跳板递归）；
3. `env[].value`：字面量 + 三种占位符插值：`${name}`、`${field}`、`${staging_dir}`。仅此三种。

新类型若这三招覆盖不了（如需要拼两个类型），答案是实现新内建 Renderer——类型声明仍是纯数据。

### 4.3 校验矩阵（加载期，单类型局部失败）

| 规则 | 级别 |
|---|---|
| api_version 主版本不识别 / YAML 结构非法 | 该类型失败（启动 warning 列表） |
| metadata.name 非法（§6.5 命名规则）或与已有类型重名 | 该类型失败 |
| 字段名不匹配 `^[a-z][a-z0-9_]*$` 或重复 | 该类型失败 |
| kind 不在词表 / enum 缺 options / credential_ref 缺 ref_type | 该类型失败 |
| ref_type 引用未声明类型 | 该类型失败（Registry 两轮加载：先全部声明再解析引用） |
| 存在无 content_from 的 files 条目但类型未声明 renderer | 该类型失败 |
| renderer 名不在内建 Renderer 注册表 | 该类型失败 |
| files[].path 为绝对路径、含 `..`、或以 `/` 开头 | 该类型失败 |
| mode ∉ {0600, 0644} | 该类型失败 |
| env[].name 不匹配 `^[A-Z_][A-Z0-9_]*$` | 该类型失败 |
| test.server/tool 为空串 / success_when.path 为空 | 该类型失败 |
| required 字段在 required 字段之后又出现无 default 的 required（表单顺序合理性） | 警告 |

## 5. 内建 Renderer

### 5.1 `ssh-host`（render_ssh.go）

对每条（enabled 的）ssh 实例生成：

```sshconfig
# data/run/credentials/<instance_id>/<server>/ssh_config.d/<name>.conf
Host <name>
  HostName <address>
  Port <port>
  User <username>
  IdentityFile <staging_dir>/keys/<name>.pem
  IdentitiesOnly yes
  StrictHostKeyChecking accept-new
```

- `via` 非空：追加一行 `ProxyJump <via-name>`；被引用实例**一并物化**（递归，深度 ≤3，环检测报错并跳过该实例）。
- 引用链上任一环 disabled / 缺失 → **整条实例跳过**，warn 日志 + `credentials_staged` 事件的 `skipped[]` 里留痕。
- 无 `private_key` 字段（用系统 agent 或口令短语场景）：省略 IdentityFile 行；`passphrase` 无法经 ssh_config 表达，v1 仅落 staging 备用（ask-ops P2 扩展时消费）。

**ask-ops 侧接口约定（独立 PR，约 10~20 行）**：读环境变量 `BQ_SSH_CONFIG_DIR`；存在则加载目录下全部 `*.conf` 与 `keys/`，缺省回退现行为 `~/.ssh/config`。该 PR 未合入前，P1 的 SSH 注入链路只验证到 staging 产物为止（e2e 与单测均如此切割）。

### 5.2 kubeconfig（render_kube.go）

`content_from` 原样落盘，无组合逻辑。同一 server 绑定多条 kubeconfig 实例时，`KUBECONFIG` 值按 `path1:path2` 拼接（client-go 标准多文件合并语义），顺序 = conf 引用列表顺序。

## 6. 数据模型与加密

### 6.1 表 `bq_credential`（internal/model/models.go + open.go AutoMigrate，双方言）

```go
type Credential struct {
    ID             uint       `gorm:"primaryKey"`
    Name           string     `gorm:"size:64;uniqueIndex"`   // 实例名（=SSH 别名，见 §6.5）
    Type           string     `gorm:"size:32;index"`          // ssh / kubeconfig / ...
    PayloadEnc     string     `gorm:"type:text"`              // base64(nonce||ct||tag)
    Masked         string     `gorm:"type:text"`              // 掩码视图 JSON（写入时随算随存）
    Labels         string     `gorm:"size:512"`               // JSON []string 标签，v1 仅展示与过滤
    Enabled        bool
    LastTestAt     *time.Time
    LastTestOK     *bool
    LastTestReason string     `gorm:"size:512"`
    CreatedAt      time.Time
    UpdatedAt      time.Time
}
func (Credential) TableName() string { return "bq_credential" }
```

### 6.2 密钥管理

- `credentials.master_key_env`（conf，缺省 `BQ_CREDENTIAL_KEY`）：32 字节 hex(64 字符) 或 base64(32 字节)。
- 未设置时：首次使用自动生成随机 32B 写 `data/credentials.key`（0600），`log.Warnf` 提示「主密钥已落文件，跨部署迁移请配置 master_key_env」。env 优先于文件。
- 密钥错误（解密失败）：该实例按「不可用」处理（staging 跳过 + 事件留痕），**不 panic、不阻塞其他实例**——对齐平台既有降级哲学。

### 6.3 信封格式

`AES-256-GCM`，随机 12B nonce，`AAD = type + "\n" + name`（把实例身份绑进密文，防换名粘贴密文）。存储列 = `base64(nonce || ciphertext || tag)`。

### 6.4 掩码视图（`mask` 字段模式）

| mask 模式 | 显示 | 用于 |
|---|---|---|
| `hidden`（缺省） | `"******"` | password/passphrase 类 |
| `fingerprint` | `"SHA256:<前12位hex>"`（对明文 sha256） | private_key / kubeconfig 等长文本 |

API **任何响应永不携带明文**；列表/详情只出 `masked`。编辑时 secret 类字段回显为空，空 = 保持旧值（见 §10 `UpdateCredentialReq`）。

### 6.5 命名规则

- **类型名**（metadata.name）：`^[a-z][a-z0-9_-]{0,31}$`。
- **实例名**（bq_credential.name）：`^[A-Za-z0-9]([A-Za-z0-9._-]{0,251}[A-Za-z0-9])?$`——与 `session_svc.go:60` 的 host 白名单正则**同源**，因为 SSH 实例名必须等于 ask-ops 侧主机别名（会话 `host` 参数即按此名命中，见 §16 风险 2）。
- 实例名同表唯一索引，重复创建返回 409；类型名冲突在 Registry 加载期失败。

## 7. 解析与注入（Stager）

### 7.1 conf 变更

```yaml
mcp:
  servers:
    ask-ops:
      command: [...]
      credentials: [ssh:*]          # 新字段；缺省 = 不注入任何凭证（安全默认）
      # 语法："type:*"（该类型全部 enabled 实例）或 "type:name"（显式点名）
```

conf 校验（boot fail-fast）：`credentials` 引用的**类型**未声明 → 启动失败（配置错误）。**实例**不存在/未 enabled 不 fail boot——DB 态是运行数据，spawn 时 warn + 跳过（对齐 MCP conf disabled 的日志降级风格）。

### 7.2 staging 布局与生命周期

```
data/run/credentials/<instance_id>/<server>/
  ssh_config.d/<name>.conf
  keys/<name>.pem
  kubeconfig/<name>.yaml
```

- `<instance_id>` 取 `cfg.Cluster.InstanceID`（空则 `"default"`）——双副本共享 data 目录时互不践踏（cluster-a/b 同库场景已核）。
- 文件写入：temp + rename 原子替换；文件 0600，目录 0700。
- 生命周期：**boot 时**先清空本 instance 的 staging 根（此时子进程未起，安全）→ 逐 server 物化 → **停机**经 `app.AddResource("credential-staging", ...)` 清理（对齐 NATS 资源收尾模式）。
- **生效时机（重要语义）**：凭证在 MCP server 进程启动时装载；P1 凭证 CRUD/启停**不影响已运行进程**，下次重启（或 P2 的 MCP resync-with-restart）生效。凭证页删除确认框明确展示「当前已装载该凭证的 server」列表（来自内存 staging 注册表）。

### 7.3 注入

`Stager.Stage(server)` 返回 `(files []StagedFile, envKV []string)`；main.go 把 `envKV` **追加**到 `agentkitmcp.ServerConfig.Env`（含 `=` 字面语义已支持），`files` 已由 Stage 落盘。`${staging_dir}` 插值在 Stage 内完成 `filepath.Abs`（ask-ops 经 `sh -c cd` 包装，相对路径不可靠）。

## 8. 测试执行语义（test 声明）

- 经现有 MCP Pool 调用（与 `HostSvc.Probe` 同路径同超时档 15s）：`args` 按 `${name}/${field}` 插值后下发，取信封内层 JSON，按 `success_when.path/equals` 判定。
- 结果落库 `last_test_*` + emit `credential_tested {name, ok, reason, latency_ms, operator}`。
- 测试设施不可用（pool 未装配 / server 建连失败 / 工具缺失）：HTTP 200 + `{supported:true, ok:false, reason:"测试工具不可用: ..."}`——测试是帮助不是门禁，对齐 HostProbe 降级语义。
- 类型未声明 `test`（kubeconfig v1）：`{supported:false}`，控制台不渲染测试按钮，不落库。
- 测试调用经 Pool 既有进程完成，**不新起子进程**；ask-ops PR 须保证 probe 建连时**每次重读** ssh config（而非启动时缓存），否则 boot 后新建凭证的测试结果不代表注入后的行为。

## 9. 审计与脱敏

### 9.1 事件词表（eventbus.go 新增常量；emit 出口复用「RedactValue → InsertEvent → Broadcast」三步，expert_svc.go:419 范式）

| 事件 | payload | 时机 |
|---|---|---|
| `credential_created` | `{name, type, operator}` | 创建 |
| `credential_updated` | `{name, type, fields[], operator}` | 更新（fields=变更字段名，密文字段只报名字） |
| `credential_deleted` | `{name, type, staged_servers[], operator}` | 删除 |
| `credential_toggled` | `{name, enabled, operator}` | 启停 |
| `credential_tested` | `{name, ok, reason, latency_ms, operator}` | 测试完成 |
| `credentials_staged` | `{server, refs[], staged[], skipped[], env_keys[]}` | 每次 MCP spawn 装载（系统级，无 operator；只记名字不记值） |

per-use 审计（哪次会话用了哪条凭证）v1 不做——ask-ops 侧无回传通道，硬做是猜。P2 随 ask-ops 扩展补。

### 9.2 logredact 扩展（logredact.go:13 rules 清单）

1. PEM 整段：`(?i)-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z ]*PRIVATE KEY-----` → 整块打码；
2. 键值对交替组追加：`private_?key|secret_?key|passphrase|kubeconfig|client_?key`；
配套加 logredact_test 用例（kubeconfig 片段、私钥粘贴、`private_key: xxx` 三种输入）。

## 10. API 设计（idl/bianque.thrift 增补；风格对齐现有 get/post + body；`make idl-gen` 生成三层，types/api.ts 同步）

```thrift
CredentialTypesView ListCredentialTypes() (api.get="/api/v1/credential-types")
ListCredentialsView ListCredentials() (api.get="/api/v1/credentials")
CredentialView CreateCredential(1: CreateCredentialReq req) (api.post="/api/v1/credentials/create")
CredentialView UpdateCredential(1: UpdateCredentialReq req) (api.post="/api/v1/credentials/update")
CredentialDeleteView DeleteCredential(1: DeleteCredentialReq req) (api.post="/api/v1/credentials/delete")
CredentialView SetCredentialEnabled(1: SetCredentialEnabledReq req) (api.post="/api/v1/credentials/enabled")
CredentialTestView TestCredential(1: TestCredentialReq req) (api.post="/api/v1/credentials/test")
AuditListView ListAudit(1: ListAuditReq req) (api.get="/api/v1/audit")
```

wire 类型（snake_case 对齐后端；前端 `XxxView`/`ListXxxResult` 命名法）：

```ts
FieldDefView { name, title, kind, required, default, options[], multiline, placeholder, ref_type, mask, help }
CredentialTypeView { name, title, maturity, fields: FieldDefView[], testable: bool }
CredentialView { name, type, enabled, masked: Record<string,string>, labels: string[],
                 last_test_at, last_test_ok, last_test_reason, created_at, updated_at,
                 staged_servers: string[] }        // 该凭证当前被哪些运行中 server 装载
CreateCredentialReq { name, type, fields: Record<string,string>, labels[] }
UpdateCredentialReq { name, fields, labels }        // type 不可改；secret 字段空串=保持不变
SetCredentialEnabledReq { name, enabled }
TestCredentialReq { name }
CredentialTestView { supported, ok, reason, latency_ms }
CredentialDeleteView { name, staged_servers: string[] }   // staged_servers=当前装载该凭证的运行中 server
ListAuditReq { type_prefix, limit, offset }         // limit≤200 缺省 50；created_at 倒序
AuditItemView { id, type, level, payload, session_id, created_at }
```

**错误语义**：400 参数/校验失败（body 带逐条清单，对齐 reload 400 风格）；404 未知名；409 重名创建。删除不设 409——staging-at-boot 语义下删除运行中引用是安全的（§7.2），`CredentialDeleteView.staged_servers` 返回提示，控制台确认框同源展示。

**鉴权**：全部端点走现有 JWT 中间件与 operator 提取（`auth.OperatorContextKey`，空则 `"anonymous"`）；`ListAudit` 同。凭证管理属控制台管理面，不进审批链（与 expert/mcp 启停同位）。

## 11. 控制台

**导航**：App.tsx `view` 联合类型 + 条件渲染链加 `'credentials'`；AppHeader Segmented 加 `{ label: '凭证', value: 'credentials' }`（AppHeader.tsx:51 现有四项之后）。

**页面 `components/credentials/CredentialsView.tsx`**（照 McpView 模式：本地 state + `AntApp.useApp()` + fetchList 重拉，不建 zustand store）：

- 顶部：`新建凭证`（Modal 两步：先 Select 类型（来自 `/credential-types`），再按 schema 动态渲染字段表单）+ 类型说明 Collapse（字段表、maturity 徽标复用 `MaturityTag`）。
- 卡片网格（照 ExpertCard）：名称、类型 Tag、enabled Switch（关→开直接执行；开→关 `modal.confirm`，对齐 McpView 危险方向确认）、masked 字段行、最近测试 StatusTag（`ok`/`failed`/`未测试`）、`staged_servers` 提示行、更新时间。
- 操作：编辑（Modal 同创建；secret 字段 placeholder「留空=保持不变」）、测试（有 test 声明才显示；结果 message + 刷新）、删除（popconfirm；文案含 staged_servers 警示）。
- 底部 Tab「审计轨迹」：Table 拉 `/api/v1/audit?type_prefix=credential_&limit=50`（时间倒序：时间/事件/名字/operator/payload 摘要）。

**字段 kind → antd 控件映射**见 §4.1 词表；`credential_ref` 控件选项动态拉同类型 enabled 实例（排除自身）。

**触碰文件清单**：`App.tsx`、`layout/AppHeader.tsx`、新建 `components/credentials/CredentialsView.tsx` + `CredentialFormModal.tsx`、新建 `api/credentials.ts`（get/post 封装照 `api/inventory.ts`）、`types/api.ts` 加「── 凭证管理 ──」节。无 router 依赖（本项目无 react-router）。

## 12. conf 新增汇总

```yaml
credentials:
  master_key_env: BQ_CREDENTIAL_KEY   # 可选；缺省自动生成 data/credentials.key
mcp:
  servers:
    ask-ops:
      credentials: [ssh:*]            # 新字段；缺省无 = 不注入
```

`applyDefaults` 补 `master_key_env` 缺省值。各 `etc/config-*.yaml` 本身不改（凭证绑定按部署需要手工加；e2e 用其 start_bianque 实际使用的 env 配置文件加绑定，见 §13）。

## 13. e2e（scripts/e2e-acceptance.sh，顺延 P10-P17；全部 mock 模式；POST 带 JSON Content-Type、空 body `-d '{}'`）

| # | 用例 | 断言 |
|---|---|---|
| P10 | GET /credential-types | 含 ssh、kubeconfig；ssh 有 via 字段且 testable=true；kubeconfig testable=false |
| P11 | 创建 ssh 凭证（内嵌测试 PEM）→ GET 列表 | 响应 masked 为 `SHA256:...`，全文 grep 无 PEM 明文；重名创建 409；未知 type 400 |
| P12 | update：改 username、secret 留空 | username 变、masked 私钥指纹不变；bq_event 有 `credential_updated` 且 fields=[username] |
| P13 | POST /credentials/test | ask-ops 在 e2e 已装配：ok=false（目标不可达）+ `credential_tested` 事件；kubeconfig 实测 supported=false |
| P14 | enabled off/on | 两次 `credential_toggled`；off 后 staging 重启场景由单测覆盖，e2e 只验 API/事件 |
| P15 | delete | `credential_deleted`；列表减一；删不存在 404 |
| P16 | staging 产物 | start_bianque 的 env 配置给 ask-ops 绑 `credentials: [ssh:*]`；重启后 `data/run/credentials/<instance>/ask-ops/ssh_config.d/<name>.conf` 存在且含 Host 块；`credentials_staged` 事件 refs=[ssh:*] |
| P17 | 审计端点 | GET /api/v1/audit?type_prefix=credential_ 返回非空且 created_at 倒序；limit 生效 |

（P10~P17 落点以实施时 e2e 实际 env 配置为准：现用 `-env local` 则绑 config-local.yaml；无实例时 `ssh:*` 行为无害——warn+跳过。）

## 14. 单测清单（对齐各包现有 _test 风格）

- `crypto_test`：Seal/Open 往返；错 key 失败；AAD 换 name/type 解密失败；fingerprint 稳定。
- `schema_test`：§4.3 矩阵逐条（含两轮加载解 ref、路径逃逸 `../x`、env 名小写、mode 0777）。
- `store_test`：CRUD、重名 409、secret 留空保留旧值、masked 不含明文（对 JSON 序列化结果 grep）。
- `stage_test`：via 递归 + 环（A→B→A）跳过且留痕、disabled 中断链、文件 mode/原子替换、KUBECONFIG 多路径拼接顺序、instance 目录隔离、boot 清扫。
- `credential_svc_test`：emit payload 形状、test 降级路径（nil pool → supported=true,ok=false）。
- `logredact_test`：§9.2 新规则。

## 15. 文档与 DoD

- 新文档 `docs/CREDENTIALS_GUIDE.md`：类型作者指南（schema 参考、三种注入机制边界、新增类型 checklist）+ 运维（主密钥、staging、生效时机、审计）。
- README 功能清单加一行；CHANGELOG 新批次条目；`types/api.ts` 与 IDL 同步（文件头既有铁律）。
- **DoD**：① 现有 e2e 全绿（无凭证配置零行为变化）；② P10-P17 全绿；③ 泄密检查：e2e 断言 bq_event.payload 与服务日志 grep 不到 PEM 明文；④ 控制台全流程手工走查（建→测→停→删→审计可见）；⑤ 实弹（ask-ops PR 合入后）：ubuntu-lab 以 ssh 凭证接入，probe + 会话采集成功。

## 16. 分期与风险

**P2**：pack `requires_credentials` 声明 + reload 警告（接三平面校验矩阵）；密钥轮换（re-encrypt CLI）；SSH 密码认证（ask-ops per-host password API 扩展）；MCP resync 支持带凭证重启。
**P3**：类型文件随 pack 分发（pack.yaml `credentials/` 目录 + reload 热替换）；used_by 血缘接入 AssemblyGraph；credential_ref 跨类型放开。

**风险与开放问题（请评审重点看 1、2）**：

1. **ask-ops PR 依赖**：`BQ_SSH_CONFIG_DIR` 接口约定见 §5.1，未合入前 SSH 注入链路只到 staging 为止。是否同期做？
2. **「实例名 = SSH 别名」隐式约定**：v1 无主机台账，会话 `host` 参数仍按现机制由 ask-ops 解析；凭证名必须与目标机别名一致才被命中（卡片与表单 help 文案要写明）。接受否？将来做主机台账需一次性迁移。
3. kubeconfig 端到端消费无验证方（k8s MCP server 未存在），P1 只验 staging——maturity 标 experimental 即为此。
4. 双副本共享 data 目录已按 instanceID 隔离 staging；主密钥同库同文件天然一致，但**双副本必须同 master_key_env**（否则副本 B 解不开副本 A 写的密文）——部署文档需红字。
5. `passphrase` v1 仅落盘不消费（ask-ops 无接口），表单标注「预留」。
6. credential_ref v1 限同类型（ssh.via→ssh），跨类型引用（如 MySQL 凭证 ref SSH 凭证走隧道）P3 放开。
