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
## 6. 2026-12-04 实弹校准（首轮部署发现与固化）

| 发现 | 处置 |
|---|---|
| chart 不注入 `BQ_TOOLS_BIN` ⇒ 7 个本机 server 全被剔除、深检 503、报告「0 条实测」 | deployment 缺省注入 `/app/bin/bianque-tools`（可用 `extraEnv` 覆盖） |
| `extraEnv` 是**顶层** values 键，误放 `bianque.extraEnv` 会被静默忽略 | values 注释标注；`extraEnvSecretKeys` 仍在 `bianque:` 下（走 Secret） |
| 建团者不入成员表 ⇒ 绑本队需求被 403 | `repo.TeamSlugsUnion`（成员∪自建队）收编需求域与 MyTeams |
| 追问面分类一次失败（非 JSON）⇒ `llmTried` 跳过基础 LLM 面 ⇒ P5 概念自答，trace 误标确定性模式 | 基础面去掉 `!llmTried` 守卫；失败必须回落（含回归用例） |
| 强档 `qwen3.8-max` 大 prompt 触顶 120s（`llm.call.slow duration_ms=120003`）⇒ 环节失败 | `llm.timeout: 240s` |
| Info 级 SQL 日志洪泛（每 300ms 调度 tick 多行） | `extraEnv.LOG_LEVEL=warn`；排障临时改 info |
| 长会话可烧 800k+ prompt token | `scheduler.session_token_budget: 1200000`（超限停止自动续跑，needs_review 收敛） |
| `BQ_ALLOW_EXAMPLE_SECRETS` 注释承诺但未接线（鉴权开+示例 alert token 拒启动） | 显式 `security.allow_example_secrets: true` 绕过；上游接线待补 |
| 运行中会话遇 Pod 重启 ⇒ 心跳丢失 >90s 收敛 failed（`cluster.resume_interrupted` 缺省关） | 属缺省语义；需要续跑时开该开关 |

## 7. 第二轮性能修复（同轮实弹）

| 发现（LOG_LEVEL=warn 仍可见） | 处置 |
|---|---|
| `slow SQL 0.5–0.9s/条`：engine_event INSERT / lease UPDATE；SQLite 单写者被打满，读请求等锁最长 ~10s | ① DSN 补 `_pragma=synchronous(NORMAL)`（WAL 官方推荐，checkpoint 才 fsync；掉电最多回滚最近事务、库不损坏）；② 在飞租约续期节流：30s TTL 只在剩余 <1/3 时续（≈20s 一次写，原 300ms 每拍 3.3 写/秒） |
| 验收 | `PRAGMA synchronous=1` 读回；续期判据「充足不重写 / 不足必续」；复测 slow SQL 频率与事件写延迟 |
