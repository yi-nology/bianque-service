# redhat-corpus — 红帽官方文档语料生成与部署配方（批次三百三十五）

让专家回答能引用红帽文档原文：HF `mtpti5iD/redhat-docs_dataset`（docs.redhat.com
55,741 篇，CC-BY-SA-4.0）经蒸馏管线（本机 `~/my_project/redhat-kb/distill-pipeline/`，
Stage1 场景词筛 4,950 → Stage2 LLM 判域）后，域内 2,385 篇由 `build_corpus.py`
生成扁鹊知识库 markdown 语料，rsync 上 215 `knowledge/redhat/` 生效。

## 复跑生成

```sh
python3 -m venv /tmp/rhkb-venv && /tmp/rhkb-venv/bin/pip install pyarrow
/tmp/rhkb-venv/bin/python scripts/redhat-corpus/build_corpus.py \
  --out ~/my_project/redhat-kb/corpus
```

输入：`~/my_project/redhat-kb/distill/distilled.jsonl`（Stage2 产物）+
`~/my_project/redhat-kb/data/*.parquet`（原文，id=sha1(url)[:16] 重算 join）。
产物：`corpus/redhat/<product>/<id>.md` 语料树 + `corpus/manifest.jsonl`
（逐篇 sha256 对账清单）。缺省正文 12000 字符封顶（74% 全文保留，超长截断
并标注原文链接）。

## 语料形态（每篇）

英文标题行 → 元数据引用块（原文 URL/产品/域/许可证）→ 中文检索导引（摘要/
适用症状/关键术语——embedding 是 bge-small-zh，中文导引头是中文问句命中英文
原文的 dense 锚点）→ 常用命令示例 → 英文原文正文。

## 部署 215（已执行 2026-10-12，此处为再生产/更新配方）

```sh
# 1. 语料 rsync（不带 --delete；knowledge 根下新增 redhat/ 子树）
cd ~/my_project/redhat-kb/corpus
RSYNC_RSH="ssh -o ProxyJump=none" rsync -a redhat/ root@10.44.129.215:/opt/bianque/knowledge/redhat/
RSYNC_RSH="ssh -o ProxyJump=none" rsync -a manifest.jsonl root@10.44.129.215:/opt/bianque/corpora/redhat-docs/

# 2. 配置：/opt/bianque/etc/config-prod.yaml rag.milvus.max_index_files: 6000
#    （批335 增量台账上线后上限只约束首轮建索引成本；缺省 500 会截断本语料）

# 3. 部署 ≥ 批335 的二进制并重启（scripts/deploy-215.sh）——启动异步增量重索引，
#    日志锚「milvus 增量重索引完成: … indexed=… skipped=…」
```

回滚：`rm -rf /opt/bianque/knowledge/redhat` + 重启（增量台账会自动对账清理
已删文件的向量行）；配置回退 `config-prod.yaml.bak-pre-batch335`。

## 纪律

- 域外 2,565 篇（Stage2 判 out-of-scope：支持章节/OpenShift 专属延后件等）
  不入语料面——无中文导引头，入面只稀释 topK（批228「垃圾语料零增益」教训）。
- 语料本体不进 git（16.6MB 生成件）：单源=HF 数据集+蒸馏产物+本生成器，
  manifest sha256 对账；215 `knowledge/redhat/` 是部署位非编辑位。
- 引用纪律：回答引用本语料须附文头 docs.redhat.com 原文链接（CC-BY-SA-4.0
  署名要求，语料 README.md 同文声明）。
