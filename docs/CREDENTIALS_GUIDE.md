# 凭证平面指南（Credential Plane）

> 设计稿：`docs/superpowers/specs/2026-09-11-credential-plane-design.md`（方案 B：类型声明式外置 + 内建引擎）。
> 本文面向两类读者：**类型作者**（新增一种凭证类型）与**运维**（主密钥/staging/审计的日常语义）。

## 1. 概览

> **集成平面（升维）**：本平面已从「凭证」泛化为「集成配置」——类型按 `category` 分为
> 凭据(credential)/连接(connection)/服务(service)，统一走「类型 YAML 声明 + 实例加密存储 +
> 探活测试 + 注入」闭环。边界：插件化的是类型声明与实例管理；运行时消费点是 bianque 代码
> （每个新集成类型 = 一份 YAML + 一处消费点）。

凭证是继专家/技能/MCP 之后的第四平面，铁律同源：

| 不变量 | 凭证平面 |
|---|---|
| 文件管定义 | 凭证**类型**（schema/test/inject）= `internal/credentials/defs/*.yaml`（go:embed，boot 加载） |
| DB 管实例 | 凭证**实例** = `bq_credential` 表（payload AES-256-GCM 加密） |
| 页面管启停 | 控制台「凭证」页：CRUD / 启停 / 测试 / 审计轨迹 |
| 注入靠声明 | MCP server conf 的 `credentials: [type:*|type:name]` 引用，boot 时物化 |

内建类型由首批 `ssh`（密钥认证 + ProxyJump 跳板）与 `kubeconfig`（experimental）起步，随批次持续扩编
（http_api/gitlab 等集成类型 + `oauth2` 动态授权类型，见 §5）；类型亦可随 pack 分发（§4）。

## 2. 类型作者指南

### 2.1 新增类型 checklist

1. 写 `internal/credentials/defs/<type>.yaml`（结构见 §2.2；校验矩阵见 §2.3）。
2. 判断注入需求能否被**三种受控机制**覆盖（§2.4）；不能则实现新内建渲染器（`render_*.go` + `builtinRenderers` 注册）。
3. 如需连通性测试，声明 `test:` 并确认目标 MCP server/tool 存在于部署配置。
4. `go build ./... && go test ./internal/credentials/`；类型加载失败会以启动 warning 呈现（不拖垮其他类型）。

### 2.2 schema 速览

```yaml
api_version: credential.bianque.io/v1   # 主版本门，不识别即拒载
kind: CredentialType
metadata: {name: <小写slug>, title: <中文>, maturity: stable|experimental|...}
spec:
  fields:                                # kind 词表：string|int|bool|enum|secret|secret_multiline|credential_ref
    - {name: address, title: 主机地址, kind: string, required: true}
    - {name: private_key, title: 私钥, kind: secret_multiline, mask: fingerprint}
    - {name: via, title: 跳板, kind: credential_ref, ref_type: ssh}
  test:                                  # 可选；声明后控制台出现「测试」按钮
    server: ask-ops
    tool: probe_host
    args: {host: "${name}"}              # ${name}/${field} 插值
    success_path: reachable
    success_value: "true"
  inject:
    renderer: ssh-host                   # 仅当存在无 content_from 的 files 条目时必填
    files:
      - {path: "ssh_config.d/${name}.conf", mode: "0600"}
      - {path: "keys/${name}.pem", mode: "0600", content_from: private_key, when: "private_key != ''"}
    env:
      - {name: BQ_SSH_CONFIG_DIR, value: "${staging_dir}/ssh_config.d"}
```

### 2.3 校验矩阵（加载期，单类型局部失败）

api_version 主版本不识别 / 类型名非法 / 字段名非法或重复 / kind 不在词表 / enum 缺 options /
credential_ref 缺 ref_type 或引用未声明类型 / 文件路径逃逸（绝对路径、`..`）/ mode 非 {0600,0644} /
env 名非大写下划线 / 无 content_from 条目却无 renderer / renderer 未注册 / test 缺 success_path。

### 2.4 三种受控注入机制（安全边界）

YAML **不含模板引擎/脚本**，只有三种能力：

1. `files[].content_from`：字段值原样落盘（kubeconfig 用）；
2. 类型级 `renderer`：内建 Go 渲染器生成（多字段组合场景，如 ssh Host 块）；每类型至多一个 renderer 条目；
3. `env[].value`：字面量 + 三种占位符（`${name}`、`${<字段>}`、`${staging_dir}`）。

覆盖不了 → 写内建渲染器，而不是往 YAML 里加表达能力。

## 3. 运维手册

### 3.1 主密钥

- 来源优先级：环境变量（`credentials.master_key_env`，缺省 `BQ_CREDENTIAL_KEY`，hex 64 字符）> `data/credentials.key`（0600，首次自动生成）。
- 未配置 env 时启动有 WARN 提示；**双副本部署必须共享同一主密钥**，否则副本间解不开对方写入的密文。
- **轮换**：`BQ_CREDENTIAL_KEY_NEW=<新钥> go run ./cmd/cred-rotate -env local`（逐行重封，失败行保留旧密文可重跑）；完成后主进程必须配新钥重启。

### 3.2 掩码语义

掩码只作用于密文类 kind（`secret`/`secret_multiline`）：`hidden` 缺省显示 `******`，`fingerprint` 显示 SHA256 前 12 位。address/port/username 等配置型字段明文展示（否则凭证页看不到自己存的目标）。

### 3.3 staging 与生效时机

- 布局：`data/run/credentials/<instance_id>/<server>/`（ssh_config.d/、keys/、kubeconfig/），文件 0600、目录 0700。
- **装载发生在 MCP server 进程启动时**：凭证的创建/修改/启停不影响已运行进程，重启后生效；停机自动清理，boot 清扫残留。
- conf 引用未声明类型 → 启动失败（配置错误）；引用的实例不存在/禁用 → warn 跳过（运行数据不阻塞启动）。

### 3.4 审计事件

`credential_created/updated/deleted/toggled/tested`（操作留痕，payload 只含字段名不含值）、
`credentials_staged`（MCP spawn 装载留痕：refs/staged/skipped/env 键名/文件清单）与
`credential_oauth`（OAuth 授权/回调/续期两阶段留痕=到期审计）。查询端点：`GET /api/v1/audit?type_prefix=credential_`。

### 3.5 ask-ops 接口约定（SSH 注入的消费端）

ask-ops 读取环境变量 `BQ_SSH_CONFIG_DIR`：存在则加载目录内全部 `*.conf`（Host 块，IdentityFile 指向同级 `keys/`），缺省回退 `~/.ssh/config`；probe 建连时**每次重读**（不缓存），保证 boot 后新建凭证测试有效。

## 4. P2/P3 能力现状

- **SSH 密码认证**：ssh 类型 `password` 字段 → staging `passwords/<别名>` → ask-ops 密码认证（公钥→密码回退链；probe 的 TCP 裸连不受影响）。
- **即时生效（resync）**：`POST /api/v1/credentials/resync` 重物化 staging——ssh 类消费端每次建连重读，进程不重启即生效；env 绑定具体实例路径型（kubeconfig）新增实例仍需进程重启。
- **pack 分发类型**：`<pack>/credentials/*.yaml` 随领域包分发，experts reload 热替换（内建同名拒绝覆盖；跨包同名字典序首个生效）；pack.yaml `requires_credentials: [类型]` 缺 enabled 实例 → reload 警告。
- **used_by 血缘**：凭证卡展示引用该类型的领域包（requires_credentials 反查）。
- 仍待办：per-use 审计、外部密钥后端（Vault）、kubeconfig 端到端消费（待 k8s MCP server/领域包）。

## 5. OAuth2 动态授权（`oauth2` 类型，批次一百九十七/一百九十八）

长尾 SaaS 告别静态贴 token：类型声明 OAuth 授权流，实例的 token 由平台授权获取并自动续期。

- **类型声明**：`defs/oauth2.yaml` 泛型——`base_url/authorize_url/token_url/client_id` 必填，
  `client_secret/scopes` 为 secret；授权流回填 `access_token/refresh_token/expires_at` 三件；
  `test` 以 access_token 非空判就绪。部署侧 `BQ_OAUTH2_*` 九 env 注入（stager 即用）。
- **授权流**（控制台凭证页「去授权/重新授权」发起）：
  `POST /api/v1/credentials/oauth/authorize`（admin）→ 跳 IdP 授权页（state 授权单次 5min TTL，
  重复点击替换旧单；PKCE S256）→ `GET /api/v1/credentials/oauth/callback`（匿名+state 对账，
  HTML 自动关闭页）→ code 交换 → **token 回写实例 secret 字段**（AES-GCM 密封继承，
  secret 红线零新码）。IdP 不轮换 refresh_token 时旧值自动保持（Update 留空保不变语义）。
- **自动续期**：credential-oauth-sweep 每 5min 扫描，expires_at 10min 临近窗内 refresh grant
  续期；失败不静默、保留旧 token（`credential_oauth` 事件留痕见 §3.4）。
- **消费面**：`http_query` 只读平台工具 oauth2 bearer 分支；MCP server conf env 即用。
- **授权态显示**：凭证页授权态 Tag=masked 层 access_token 有无（非密文字段明文透出，
  expires_at 相对时间+过期红字），零 IDL 扩展。

## 6. 已知边界

- ask-ops 密码认证仅作用于目标直连；ProxyJump 跳板自身仍走密钥（BatchMode ssh 语义）。
