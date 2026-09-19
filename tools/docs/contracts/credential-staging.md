# 契约：凭证平面 SSH staging 布局（Credential Staging）

权威源：`sshx/config.go`。生产端：bianque 凭证平面（装配期把启用中的 ssh 凭证落盘并通过 `BQ_SSH_CONFIG_DIR` 注入，见 bianque `internal/mcpclient/assemble.go` 与 `main.go`）。消费端：各工具经 `sshx.ConfigFor` / `sshx.PasswordFor`。

改动 staging 布局前必须先改本文档与 `sshx/config_test.go`，并通知 bianque 凭证平面同步。

## ssh_config 目录（`BQ_SSH_CONFIG_DIR`）

- 设非空且目录存在：`sorted(glob("*.conf"))` 依次解析合并，**优先于** `~/.ssh/config`（仅当无任何 `*.conf` 命中才回退）。
- **每次调用重读、不缓存**——保证平台侧新建凭证即刻可测。
- 合并语义：**先见者胜**（OpenSSH/paramiko `_lookup` 语义：每参数取第一个命中值；多文件顺序拼接后同一 host 的同名键不覆盖）。
- 支持键（paramiko SSHConfig 实际用到子集）：`Host`（多模式空格分隔，支持 `*`/前缀通配）、`HostName`、`User`、`Port`、`IdentityFile`（取第一个）、`ProxyJump`。
- `Key Value` 与 `Key=Value` 两形态；`#` 注释；键大小写不敏感；`Match`/`Include`/`ProxyCommand`/`!` 否定模式忽略不报错。
- 坏 `Port`（非数字）→ 整条配置丢弃（镜像 Python `int()` 异常语义）。
- 明确不支持并记录：`%h`/`~` 展开、hashed 之外的 exotic 语法；`!pattern` 否定（paramiko 有，Go 按 `path.Match` 字面处理）。

## 密码文件目录（`BQ_SSH_PASSWORDS_DIR`）

- 布局：`<dir>/<host 别名>` 纯文本，取去尾空白内容为密码。
- 守卫：host 含 `/`、`\` 或含 `..` **子串** → 拒绝（防路径穿越，`a..b` 也拒）。
- 读失败 / 目录未设 → 降级为无密码（不报错，不吞 ssh_config 解析结果）。

## 消费语义

- 认证链：publickey（密钥文件存在才加，支持 passphrase）→ password（`PasswordFor` 命中才加）；跳板（`ProxyJump`）走 direct-tcpip 通道，跳板自身可密码认证；单层跳板。
- known_hosts：已知 key 变更一律拒绝（防 MITM，无论 strict）；未知 host：strict 拒，非 strict AutoAdd 落盘 0600。
- `AIOPS_SSH_*` 环境变量族（key path/user/passphrase/known_hosts/strict/probe timeout）为工具侧配置，不属本契约，见各工具 README。
