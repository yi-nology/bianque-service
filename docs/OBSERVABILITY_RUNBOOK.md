# 观测面 RUNBOOK（Langfuse + OTel + Jaeger）

批次三百一十三（2026-10-12）建立。215 生产的 LLM 观测与追踪面；R6 Langfuse 挂账由此解锁。

## 架构

```
bianque ──OTLP(4317 grpc / 4318 http)──> otel-collector ──┬─> Langfuse（LLM 追踪/质量/成本看板）
                                                          └─> Jaeger（全量 span 检索，排障用）
```

- **Langfuse**（v4 自部署）：web(3210) + worker + clickhouse + redis + minio；复用
  bianque 的 postgres（独立 `langfuse` 库，pgdata 备份链覆盖）。ClickHouse 内存闸
  805MB/线程池 4（`obs/clickhouse-limits.xml`）——215 是多租户盒，观测面不抢业务内存。
- **OTel Collector**（contrib 0.145）：OTLP 双协议接收，batch 后扇出；Langfuse 侧
  Basic Auth（项目 pk/sk）经 `LANGFUSE_AUTH_B64` 环境展开，密钥不落配置文件。
- **Jaeger**（all-in-one 1.72）：内存存储（重启即清，排障面不做留存——留存看 Langfuse）。

## 访问面

| 面 | 地址 | 鉴权 |
|---|---|---|
| Langfuse UI | http://10.44.129.215:3210 | 登录（init 用户，口令在 215 `/opt/bianque/.env` LANGFUSE_INIT_USER_PASSWORD） |
| Jaeger UI | http://127.0.0.1:16686（SSH 隧道） | 无鉴权故只绑 localhost |
| OTLP 入口 | 127.0.0.1:4317/4318 | 仅宿主本地（bianque 走容器网直连 collector 服务名） |

## 密钥与项目

- 全部在 215 `/opt/bianque/.env`（`LANGFUSE_*` 前缀；备份 `.env.bak-pre-obs`）。
- 项目键对：`LANGFUSE_PK`/`LANGFUSE_SK`（Langfuse 项目 `proj-bianque-llm` 的 API 键）；
  `LANGFUSE_AUTH_B64=base64(pk:sk)` 供 collector 出口认证。
- **bianque 侧接线**：`etc/config-prod.yaml` 的 `otel` 段
  （enable: true / endpoint: otel-collector:4317 / insecure: true / sample_ratio 1.0）——
  进程重启生效（排水窗 75s 已配 compose stop_grace_period，批二百九十四前提）。

## 验证

```sh
# Langfuse 追踪到位（会话跑一轮后）：
curl -u "$LANGFUSE_PK:$LANGFUSE_SK" http://10.44.129.215:3210/api/public/traces | head -c 200
# Jaeger 检索：
curl 'http://127.0.0.1:16686/api/traces?service=bianque&limit=5'   # 经 SSH 隧道
# collector 健康：
ssh root@10.44.129.215 'curl -s localhost:8888/metrics | grep otelcol_processor_batch'  # 指标口随 collector
```

## 故障速查

| 症状 | 查法 |
|---|---|
| Langfuse 无追踪 | collector 日志（exporter 401=BASE64 键对不匹配；404=ENDPOINT 拼写）→ web 日志（迁移未完） |
| web 起不来 | `docker logs bianque-langfuse-web-1`：DATABASE_URL 指向 langfuse 库、clickhouse 健康 |
| ClickHouse OOM | limits.xml 闸值；`docker stats` 确认 768MB 内 |
| bianque 无 span | config-prod otel.enable=true 已重启？collector 4317 通？`docker exec bianque-bianque-1 sh -c 'wget -qO- otel-collector:4317'` 探连通 |
| 磁盘增长 | minio 卷 langfuse_minio_data + clickhouse 卷——Langfuse 项目设置里配事件留存期 |

## 拆除

```sh
cd /opt/bianque && docker compose stop langfuse-web langfuse-worker otel-collector jaeger
# 彻底拆除：docker compose rm -f <上述>；卷删除 langfuse_* ；config-prod otel.enable=false 重启
# 回滚点：docker-compose.yml.bak-pre-obs / .env.bak-pre-obs / etc/config-prod.yaml.bak-pre-obs
```
