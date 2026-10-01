# bianque Kubernetes 部署（Helm）

单副本 standalone 形态（SQLite+PVC）；compose 的 PG/Redis 重栈形态仍走
`deploy/compose/`。镜像构建契约见 `deploy/compose/Dockerfile.runtime` 头注
（`make release-standalone` 四件套 + `--image` 模式拼装，tag 与 chart `image.tag` 对齐）。

## 安装（最小）

```bash
# 镜像进集群：任选 registry push 或目标节点 docker load（image.pullPolicy=IfNotPresent）
helm install bianque deploy/kubernetes/helm/bianque \
  --set-file bianque.config=etc/config-k8s.yaml \
  --set bianque.openaiApiKey="$OPENAI_API_KEY" \
  --set bianque.credentialKey="$BQ_CREDENTIAL_KEY" \
  --set bianque.jwtSecret="$BQ_JWT_SECRET"
```

`etc/config-k8s.yaml` 是 standalone 最小配置样板（SQLite+零外部依赖）。
生产改写：LLM 档案/密钥走设置页（bq_setting 加密面）；experts 建议预灌包内容
挂 PVC（`experts.existingClaim`），否则每 Pod 首启由内嵌 seed 落盘。

## 升级/回滚

```bash
helm upgrade bianque deploy/kubernetes/helm/bianque --reuse-values \
  --set image.tag=<new-tag> --set-file bianque.config=etc/config-k8s.yaml
helm rollback bianque <revision>
```

部署语义：单副本 + Recreate 策略（SQLite 勿多副本；cluster 形态先迁外部 PG/Redis）。
配置变更随 ConfigMap 滚动生效；版本回滚 = image.tag 回拨。

## 验证

```bash
scripts/helm-verify.sh   # helm lint + template 渲染断言（资源齐全/挂载/探针）
```
