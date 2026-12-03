# bianque 部署（Linux standalone）

## 1. 产物
`make release-standalone` 产出 bin/release/{bianque-linux-arm64,amd64}（**内嵌 React 控制台**，
构建前置：本机 pnpm，Makefile 自动执行 console-build）+ sha256sums.txt。**免 CGO、静态链接**，
拷入目标 Linux 主机（Ubuntu/CentOS/麒麟 V10/openEuler 等，x86_64/aarch64）即可运行。
无 node 环境时 `go build` 亦可编译（控制台回退单文件页）。

## 2. 目录约定（/opt/bianque）
```
/opt/bianque/
├── bianque                 # 二进制（内嵌控制台）
├── etc/config-prod.yaml    # 配置（**部署时渲染产出**，仓内只有模板
│                           #   deploy/compose/config-prod.yaml.example）
├── knowledge/              # 知识库（飞轮自动归档 cases/，运行时数据不入库）
├── data/                   # SQLite（自动创建）
└── bin/                    # （可选）辅助脚本
```

> 配置与密钥的生成见 [`deploy/compose/README.md`](deploy/compose/README.md) §3：
> 一条命令 `bianque tool deploy --dir /opt/bianque` 即可完成「渲染配置 → 生成密钥 →
> 写 .env → 拉起 → 探活验收」，**验收不过即失败**；手工路径也在同一节。

## 3. systemd
```bash
sudo cp deploy/systemd/bianque.service /etc/systemd/system/
sudo systemctl daemon-reload && sudo systemctl enable --now bianque
journalctl -u bianque -f
```
加固项（NoNewPrivileges/ProtectSystem/ReadWritePaths）已内置 unit。

## 4. 配置要点（etc/config-prod.yaml）
- `approval.secret`：执行凭据 HMAC 密钥，**务必显式配置**（空=每次启动随机，重启后未核销凭据全部失效）。
- `notify`：审批 IM 推送（url=企微/钉钉/飞书机器人 webhook 或 octopus 网关，channel=wecom|dingtalk|feishu|raw，
  base_url=控制台外网前缀，决策回链 `<base_url>/console#approval=<id>`）。url 空=不推送。
- `approval.fast_track`：低风险快速通道（enabled 缺省 false；只改超时档，超时仍 deny by default）。
- `nats.url`：事件外发（可选，跨副本/外部订阅者）。
- `auth`：JWT 鉴权（enabled=true 时 API 强制 Bearer；/console、/metrics、/health 匿名放行；
  dev 签发 `./bianque -mint <user>`）。

## 5. 健康与验收
- `curl 127.0.0.1:8900/health` → **统一信封**：
  `{"code":0,"data":{"status":"ok","checks":[...]},"message":"success","trace_id":"..."}`。
  `data.status` 取值 `ok` / `degraded`（软依赖降级，HTTP 仍 200）/ `error`（HTTP 503）；
  `checks` 条数**随启用组件动态变化**（db 必查 + 可选 mcp-url / mcp-tools + 兜底项）——
  核对时看 `data.status`，不要按固定「几项」数
- 裸状态体另有两个端点（k8s 探针用，零依赖/快探）：
  `curl 127.0.0.1:8900/healthz` → `{"status":"ok"}`（存活，不碰依赖）
  `curl 127.0.0.1:8900/readyz` → `{"status":"ready"}`（就绪，db 快探；db 不可达时 503 + `status=not_ready`）
- 控制台：`http://<host>:8900/console`（创建会话/审批/事件流/报告渲染）
- 指标：`curl :8900/metrics`（bianque_sessions_total / bianque_approvals_total / bianque_llm_tokens_total 等）

### 5.1 一条命令部署（推荐）

`bianque tool deploy` 把「渲染配置 → 生成密钥 → 写 .env → 拉起 → 验收」收敛成一条命令，
且**验收不过即失败**（手工流程里 curl 失败常被下一条命令盖过去，
于是「部署完成」与「服务可用」的差距没人发现）。

```bash
# 部署（构建上下文已就位于 --dir）
bianque tool deploy --dir /opt/bianque

# 只验收已部署实例
bianque tool deploy --dir /opt/bianque --check-only
```

- 密钥由本机 CSPRNG 生成并写入 0600 的 `.env`（不进 shell 历史），**值不打印到终端**；
- 配置占位符**漏一个即报错**（漏填的失效形态是「服务能起、行为不对」）；
- **幂等**：重复执行不轮换密钥、不覆盖既有配置（除非 `--rotate-secrets`），
  故可挂进 CI 或运维巡检反复跑；
- compose 形态的细节与手工路径见 [`deploy/compose/README.md`](deploy/compose/README.md) §3。

## 6. cluster 形态（Phase③）
**推荐：docker compose 一键部署见 deploy/compose/README.md**（应用+PG+Redis+NATS 四容器，
产物本机预构建、内网构建期零拉取；2026-09-18 已实弹部署 215:/opt/bianque）。
三依赖最小参考伞仓 `../bianque/deploy/docker-compose.yml`（PG+Redis+NATS；批646 拆仓迁出）；
systemd 同理多副本：各自 -env cluster-a/cluster-b（不同端口与 instance_id）。
双副本下审批中断恢复与过期收敛由各副本 15s 周期扫描接手（条件迁移保证不双跑）。

> **可用性口径（2026-10-20 订正）**：compose 是**单副本**形态——`docker-compose.yml`
> 只有一个 `bianque` 服务，**没有副本数机制**（`docker compose up --scale bianque=N`
> 会与同机端口/数据目录冲突），helm chart 亦为 `replicas: 1` + `strategy: Recreate`
> （写在 `templates/deployment.yaml` 里，**不是 values 可调项**）。
> 故「compose 一键部署」= **单副本 = 升级期有停机窗口**（与 `UPGRADE_ROLLBACK_RUNBOOK`
> §2 的口径一致），**不是**零停机。真正的多副本形态走 **systemd 段**
> （`cluster-a`/`cluster-b` 各一份进程）或自备多副本编排。
>
> ⚠️ **扩副本不是改个 `replicas` 就行**：helm 模板自带告警——standalone 用 SQLite +
> 内存预约语义，**直接扩副本会双写 SQLite**；cluster 形态须先改外部 PG/Redis，
> 再定副本数**与选主策略**（控制面循环的 leader 门尚未落地，见台账 §4.3 #13）。
**凭证主密钥必须显式注入且全副本一致**（如 `export BQ_CREDENTIAL_KEY=<32字节hex>`）：
bq_credential 全副本共享，缺省本地生成会让各副本钥匙分叉、跨副本凭证全部「解密失败」；
未注入时启动直接拒绝（fail-fast，2026-09-14 审计修复）。

## 7. 升级
停服务 → 替换二进制 → 起服务（AutoMigrate 只增不改，数据天然兼容；
跨版本 schema 变更见 CHANGELOG 迁移说明）。重启后审批中断恢复自动接管：
已批准未核销的审批单重入执行；审批已终态的搁浅会话按 deny by default 收敛 failed。

## 8. 导航页（bianque.example.com 根路径，批次三百三十六）
- 源码单源：`deploy/nav/`——index.html（导航页本体）、00-nav-root.conf（站点根路径精确
  匹配片段）、jaeger.example.com.conf（Jaeger 子域反代 vhost）、sync-215.sh（同步脚本）。
- 215 部署位：`/opt/1panel/www/sites/bianque.example.com/index/index.html`、
  `/opt/1panel/www/sites/bianque.example.com/proxy/00-nav.conf`、
  `/opt/1panel/www/conf.d/jaeger.example.com.conf`。**勿在主机直改**，下次同步会覆盖。
- 同步：`deploy/nav/sync-215.sh`（scp 三件套 → 容器内 `nginx -t` 闸 → reload → 三路验证；
  -t 不过则现役不动）。
- 根路径语义：`location = /` 精确匹配出静态导航页；其余路径（/console、/api、SSE）照旧
  经 `^~ /` 反代扁鹊 app，零影响。jaeger.example.com 走 example.com 泛解析（HTTP 80）。
- 回滚：删上述两个 conf 后 reload——根路径回到扁鹊 app 原状（匿名 401）。

## 9. 按账号启停插件（用户可用面）的生效边界
- **需要开 `auth` 才有治理意义**：auth-off（受信网络）下中间件不注入身份，`requirePerm`
  按「匿名=运维」放行 ⇒ 任何未认证客户端都能写任意用户的 asset-scope。多用户天花板
  场景必须启用鉴权。
- **生效面**：真人交互会话；自动化/事件源在配置保存时按操作者判定，自动化到点/手动
  触发时按「规则作者 + 手动触发者」判定；机器身份（`alerts:`/`automation:`/`im:`/
  `webhook:`/`ticket:`/`openai:`/`extapi:`）无「本人」概念，不套用户作用域。
- **链（内置工作流）不自成可勾选维度**：禁包派生禁用包内链；被禁链不可绑定/触发
  （不再出现「链可跑、步骤被 skip」的半残报告）。
- **知识检索**：全局禁包删缓存并清向量；用户级禁包在检索结果上过滤
  `packs/<pack>/` 语料。`cases/`、`teams/<slug>/` 与根目录手册无包归属，不受影响。
- **多副本吊销延迟**：角色/停用对账缓存 TTL 30s（本副本即时；跨副本最多 30s）。
