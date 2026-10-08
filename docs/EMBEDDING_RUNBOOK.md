# Embedding / 语义路由层运维 Runbook（215）

> 2026-10-04 批次一百二十二/一百二十三/一百二十四 沉淀。假 embedding 事故
> （409315d）与抢修全文见 CHANGELOG 同日条目。

## 现行架构

- **服务**：TEI（text-embeddings-inference cpu-1.7）独立容器 `tei-embedding`，
  模型 **BAAI/bge-small-zh-v1.5**（512 维，onnx/model.onnx 走 **ORT 后端**）。
- **端口**：宿主 `127.0.0.1:18990`（运维/校准）+ `172.25.0.1:18990`（compose 网关，
  bianque 容器经此访问——config-prod `rag.embedding.base_url` 即此）。
- **护栏**：`--memory 1536m`（自困——OOM 只杀 TEI 不殃及生产；11G 满载宿主上大模型
  必挤爆，见「为什么是 bge-small」）。
- **模型文件**：`/opt/bianque/data/tei/model-small/`（config/tokenizer/special_tokens/
  **onnx/model.onnx**）。⚠️ 必须有 onnx/——**candle 后端在本宿主 GPF（dmesg traps:
  general protection），ORT 后端才稳**；缺 onnx 文件 TEI 会落到 candle 然后崩溃循环。
- **消费方**（`rag.embedding` 段=三主共用面，schema 注释互指；缺配置各自 nil 旁路降级）：
  ① 意图语义路由层（intent.semantic）；② RAG 向量化（索引+检索）；③ 记忆语义检索
  （memory_search 语义轨 atom 向量，批次一百九十五——缺配置回落词面兜底）。
  该段存在即激活意图语义的语义层（假 embedding 事故教训：配置齐即激活须显性化，
  boot WARN 在案）；第三主新增观测项=min_sim 0.45 命中质量（生产回灌校准）。

## 为什么是 bge-small（而不是 bge-m3）

bge-m3 = XLM-R large 560M 参数：TEI 权重+warmup 峰值 ~5.8GB anon，在本机实测触发
**全局 OOM**（11G 宿主已载全栈）；且 m3 仓库只有 pytorch_model.bin，TEI candle 不吃。
bge-small-zh（24M）推理 3-245ms、常驻 ~300MB，语义路由短中文查询够用。
**升级路径**：并行批次在建 bge-m3 TEI（宿主 8092）落地后：改 config-prod
`rag.embedding.base_url/model/dim(1024)` → 重新校准 → 换 min_score，全程无需动 TEI 容器。

## 日常运维

```bash
# 健康与真打
curl -s http://127.0.0.1:18990/health
curl -s -X POST http://127.0.0.1:18990/v1/embeddings -H 'Content-Type: application/json' \
  -d '{"input":"测试"}' | python3 -c 'import sys,json; print(len(json.load(sys.stdin)["data"][0]["embedding"]))'  # 512

# 重建/改参数（⚠️ 改 override 或 run 参数必须 up -d 重建，restart 不吃新 command）
cd /opt/bianque && docker compose up -d tei-embedding   # 仅当服务回归 compose 编排时
# 现行形态=独立 docker run（防 compose orphan 清理，2026-10-04 两次容器消失在案）：
docker rm -f tei-embedding && docker run -d --name tei-embedding --restart unless-stopped \
  --memory 1536m --memory-swap 1536m -p 127.0.0.1:18990:80 -p 172.25.0.1:18990:80 \
  -v /opt/bianque/data/tei:/data tei-embedding:local \
  --model-id /data/model-small --max-batch-tokens 2048 --max-concurrent-requests 16
```

## 校准与开闸（每次换 embedding 服务/模型后必做）

```bash
go build -o bq-routecheck-linux ./cmd/bq-routecheck && scp bq-routecheck-linux 215:/opt/bianque/
scp internal/engine/scheduler/testdata/golden_routing.yaml 215:/opt/bianque/internal/engine/scheduler/testdata/
ssh 215 'cd /opt/bianque && export BQ_CREDENTIAL_KEY=$(grep ^BQ_CREDENTIAL_KEY= .env | cut -d= -f2-) && \
  ./bq-routecheck -semantic -env prod'
```

- 报告=逐用例 top-1 相似度 + 阈值扫描（路由类正确/负类误接管）+ **自混淆审计**
  （条目两两 ≥建议档的冲突对——这类对无论阈值怎么调都会互相摇摆，需词表消歧或改 route_desc）。
- **取档规则**：负类零误接管的最高档再留 0.05 安全边；写入 config-prod
  `intent.semantic.min_score` + `enabled: true` → `docker compose restart bianque`。
- 启动自审：装配时对语义面跑同一审计，冲突对启动 WARN 显形（run.go）。

## 语义接管观察期审计（上线后 3-5 天跑一次）

```sql
-- 语义接管的全部路由（reason 含『embedding 语义匹配』）+ 人工核对 target 正确性
SELECT created_at, session_id,
       convert_from(payload,'UTF8')::jsonb->>'target'  AS target,
       substring(convert_from(payload,'UTF8')::jsonb->>'reason',1,120) AS reason
FROM bq_event WHERE type='intent_routed'
  AND convert_from(payload,'UTF8')::jsonb->>'reason' LIKE 'embedding 语义匹配%'
ORDER BY id DESC LIMIT 100;
```

发现误接管 → 提高 min_score（校准报告对应档位）→ restart bianque。

## 已知坑（全部实弹在案）

1. **candle 后端 GPF**：本宿主上 candle 载入即崩——**必须走 onnx/ORT**（onnx 目录缺失
   = ORT 起不来落 candle = 崩溃循环 139）。
2. **safetensors 混入 I64 张量**（如 embeddings.position_ids）会让 candle GPF——
   自转换权重必须剔除非 F32 张量（转换脚本断言 all-F32）。
3. **hf-mirror 对部分仓库 LFS 报 Entry not found / content-range 缺失**——权重改走
   ModelScope（`/resolve/master/<file>` 国内直连），小文件可用 hf-mirror。
4. **pytorch bin → safetensors 转换**：本机 venv（torch+safetensors+numpy），
   断共享 clone、剔 cls./mlm./position_ids；215 容器内转换会撞 pip torch CUDA 巨轮
   （用 `--index-url https://download.pytorch.org/whl/cpu`）。
5. **compose 编排漂移**：tei 以独立容器运行（防 orphan 清理）；docker-compose.override.yml
   不要再定义同名服务。
6. **假 embedding 教训**：语义层「rag.embedding 配齐即激活」——端点必须校准过
   （常量向量假服务会自信乱接管，409315d 事故）；装配时 min_score 未配置会 WARN。
