# prod-home（10.10.10.20）部署手册

> 目标集群：`prod-home` context（3×rpi5 控制面 + 3×rpi4 + 1×rk3566 worker，ARM64 k3s）。
> 一条命令：`BQ_DEPLOY_VALUES=<值文件> scripts/deploy-prodhome.sh`
> 值文件含密钥（`OPENAI_API_KEY`/`credentialKey`/`jwtSecret`），**不入仓**。

## 1. 集群事实（发版前已核）

| 项 | 值 |
|---|---|
| API Server | `https://10.10.10.20:6443`（kubeconfig context `prod-home`） |
| 节点 SSH | `root@10.10.10.21/22/23`（rpi5）、`root@10.10.10.11/12/13`（rpi4）、`root@10.10.10.32`（rk3566） |
| 架构 | 全 `aarch64` ⇒ 镜像用 `make release-standalone` 的 **linux-arm64** 产物 |
| StorageClass | `local-path`（缺省）、`nfs-client` |
| 集群 DNS | `10.45.0.10`（`kube-system/kube-dns`） |
| 既有 openresty 镜像 | `openresty/openresty:alpine`（多架构，rpi4-012/013 已缓存） |
| 空闲 NodePort | 30613（本部署前端入口） |

## 2. 拓扑（本部署形态）

```
NodePort 30613 (任一节点 IP)
        │
        ▼
bianque-bianque-web (openresty, 钉 rpi4-012, hostPath /opt/bianque/web)
        │  /api/ → 反代
        ▼
bianque-bianque Service :8900
        │
        ▼
bianque-bianque Pod (钉 rpi5-021, SQLite + local-path PVC 5Gi)
        ├─ /app/data（PVC bianque-bianque-data）
        └─ /app/knowledge（PVC bianque-bianque-knowledge）
```

- `experts` 为 emptyDir：首启由内嵌 seed 落盘（与 43 语义一致）。
- 后端/前端都钉节点：单副本 SQLite 形态（helms 缺省 Recreate），避免 PVC 跨节点漂移。
- 前端 dist 走 hostPath（与 43 同款「原地替换 + nginx 直读」），发版脚本先解到
  `/opt/bianque/web.new` 再整体换，替换期间旧目录保留为 `web.old` 便于回滚。

## 3. 值文件（模板）

完整样例见仓库 `deploy/helm/bianque/values.yaml`；prod-home 的覆盖项：

```yaml
image:
  repository: bianque
  tag: prodhome-<git describe>   # 由 scripts/deploy-prodhome.sh --set 注入
bianque:
  config: |
    ...（standalone + sqlite + MCP 七 server + knowledge.review_experts）
    llm:
      base_url: https://token-plan.cn-beijing.maas.aliyuncs.com/compatible-mode/v1
      api_key_env: OPENAI_API_KEY
      model: deepseek-v4.1-flash-1017
      strong_model: qwen3.8-max
      fallback_model: qwen3.8-flash
      rpm_limit: 30
      rpm_burst: 10
  openaiApiKey: "<百炼团队版 token-plan key>"
  credentialKey: "<32 字节 hex 或 base64>"
  jwtSecret: "<随机串>"
  extraEnvSecretKeys:
    BQ_APPROVAL_SECRET: "<随机串>"
    BQ_ADMIN_PASSWORD: "<管理员口令>"
  extraEnv:
    BQ_TOOLS_BIN: /app/bin/bianque-tools
storage:
  storageClass: local-path
knowledge:
  persistence: {enabled: true, storageClass: local-path}
nodeSelector: {kubernetes.io/hostname: rpi5-021}
frontend:
  enabled: true
  image: {repository: openresty/openresty, tag: alpine}
  service: {type: NodePort, port: 8080, nodePort: 30613}
  distHostPath: /opt/bianque/web
  nodeSelector: {kubernetes.io/hostname: rpi4-012}
  dnsResolver: "10.45.0.10"
```

## 4. 发版与回滚

```bash
# 全流程（构建 → 镜像 → 传输/导入 → dist 上传 → helm → readyz）
BQ_DEPLOY_VALUES=/tmp/bq-prodhome/values.yaml scripts/deploy-prodhome.sh

# 复用已构建产物
BQ_DEPLOY_VALUES=/tmp/bq-prodhome/values.yaml scripts/deploy-prodhome.sh --skip-build

# 现状
scripts/deploy-prodhome.sh --status

# 回滚（旧镜像仍在节点 containerd 里；同一 values，只换 tag）
helm --kube-context prod-home upgrade bianque deploy/helm/bianque -n bianque \
  -f /tmp/bq-prodhome/values.yaml --set image.tag=<旧tag>
```

## 5. 已知注意点

- **不要**把 `openaiApiKey`/`credentialKey`/`jwtSecret` 提交进仓库或写进 ConfigMap；
  helm 已把它们放 Secret（`extraEnvSecretKeys` 同 Secret）。
- `BQ_APPROVAL_SECRET` 必须显式固定：standalone 缺省随机 ⇒ Pod 重建后旧审批单 HMAC
  全失效（在飞审批无法决策）。
- 集群无 Jaeger/OTel collector ⇒ `otel.enable: false`（避免空转与报错日志）。
- 模型名必须取团队版 `/models` 清单：`deepseek-v4.1-flash-1017`（缺省）、
  `qwen3.8-max`（强档）、`qwen3.8-flash`（备）；`decision-model` 不走 `/v1/systemone`
  （该路径 404），System One 决策面保持 `off`。