# bianque Helm Chart（Kubernetes 部署）

43 环境（`10.60.226.43`，ARM64 K3s）实际使用 chart 的**版本化快照**。此前 chart 只存在于
服务器 `/root/bq-chart`，本目录把它固化进仓，避免「chart 只活在服务器上」的漂移。

## 与服务器副本的关系

- 服务器路径：`/root/bq-chart`（`scripts/deploy-43.sh` 的 `BQ_DEPLOY_CHART` 缺省值）。
- 本目录 = 该目录的源码快照 + 两项已实弹验证的修正：
  1. **配置变更自动滚动**：`templates/deployment.yaml` 的 Pod template 注解含
     `checksum/config` / `checksum/secret`（修改 ConfigMap/Secret 后 helm upgrade 会换 Pod；
     未加之前只换 ConfigMap 不重启，旧进程继续用旧配置——2026-12-03 实弹）。
  2. **知识目录持久化选项**：`knowledge.persistence.enabled=true` 时自动创建
     `<fullname>-knowledge` PVC；已有 PVC 用 `knowledge.existingClaim` 指过去。
     默认仍为 `emptyDir`（兼容旧行为，但**每次 Pod 重建会清空知识库**，生产建议开启）。

## 不提交的内容（重要）

真实配置/密钥**不进仓**：

- `bianque.config`：43 的完整 `etc/config-prod.yaml` 字符串在 helm 用户值里
  （`/root/bq-review-values.json`，600 权限），其中含 `auth.admin_password`、
  `alert.webhook_token`、`llm.base_url` 等环境信息。
- `jwtSecret` / `credentialKey` / `openaiApiKey` / `extapi.token`：经 Secret 注入。
- 本仓 `values.yaml` 中这些字段一律留空/示例值；部署时用 overlay 覆盖。

## 发版/同步

```bash
# 本地渲染校验（需要 helm）
helm lint deploy/helm/bianque
helm template bianque deploy/helm/bianque -f <overlay.yaml> >/dev/null

# 同步到 43（覆盖 /root/bq-chart，先备份）
tar -czf - -C deploy/helm bianque | ssh k3s43 '
  rm -rf /root/bq-chart.new && mkdir -p /root/bq-chart.new &&
  tar -xzf - -C /root/bq-chart.new --strip-components=1 &&
  cp -a /root/bq-chart /root/bq-chart.bak-$(date +%s) &&
  rm -rf /root/bq-chart && mv /root/bq-chart.new /root/bq-chart'

# 发版（脚本内部 helm upgrade 用 /root/bq-chart）
BQ_DEPLOY_VER=<git describe> scripts/deploy-43.sh --skip-build
```

> `--reuse-values` 不会读取 chart 新默认值：`bianque.config` 等以**用户值**存在时，
> 改 `values.yaml` 默认值无效，必须同步更新 overlay 或用 `-f` 显式覆盖（2026-12-03 实弹）。

## 关键 values

| Key | 说明 |
|---|---|
| `bianque.env` | 决定读取 `etc/config-<env>.yaml`（43=`prod`） |
| `bianque.config` | 完整应用配置字符串（43 放 overlay，不进仓） |
| `bianque.port` | HTTP 端口（43=8900，容器内） |
| `knowledge.existingClaim` | 已有知识 PVC（43=`bianque-knowledge`） |
| `knowledge.persistence.enabled` | 无既有 PVC 时自动建 5Gi PVC |
| `extapi.enabled` / `extapi.token` | 外部接入面（43 已启用，token 走 overlay） |
| `frontend.*` | web Deployment（openresty + hostPath dist，见 `frontend-deployment.yaml`） |