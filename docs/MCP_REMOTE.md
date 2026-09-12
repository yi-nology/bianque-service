# 远程 MCP 接入（url/headers）

## 定位

远程 MCP 面向 SaaS / 集中部署的 MCP 服务（streamable HTTP 传输，agentkit `mcp.ServerConfig` 的
URL 模式）；本机 stdio（`command`）仍是默认形态，适合本地 venv 脚手架类 server。二者在配置里
二选一：都配或都空，启动即败（`mcpclient.BuildServerConfig` fail-fast）。

## 配置样例

`etc/config-<env>.yaml` 的 `mcp.servers` 段：

```yaml
mcp:
  servers:
    remote-x:
      url: https://mcp.example.com/mcp
      headers:
        Authorization: "Bearer $REMOTE_MCP_TOKEN"   # $VAR / ${VAR} 环境变量展开
      timeout: 30s
```

说明：

- `headers` 仅 url 模式生效；值支持 `$VAR` / `${VAR}` 环境变量展开（如把密钥放在进程环境，
  配置文件只留引用，避免真实密钥入库）。
- 展开结果为空（变量未设置）= 丢弃该请求头并打告警日志（只记键名与原值长度，不记值）。
- `timeout` 为建连 + Initialize 超时，缺省 30s。

## 安全注意

1. **$ENV 展开值不落日志**：header 展开的告警日志只含键名与原值长度，头值与展开值一律不落日志。
2. **headers 不进审计事件**：凭证 staging、`credentials_staged`、`mcp_pool_error` 等审计事件
   均不携带 headers 内容。
3. **凭证平面不覆盖 url 模式**：`credentials` 引用注入仅限 stdio；url 模式配 `credentials`
   （或 staging 产出非空）启动即败——远程密钥统一走环境变量 + headers 的 `$ENV` 引用。
