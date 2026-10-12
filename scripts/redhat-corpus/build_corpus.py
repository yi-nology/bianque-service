#!/usr/bin/env python3
"""build_corpus.py — 红帽文档语料生成器（批次三百三十五）。

从 HF mtpti5iD/redhat-docs_dataset 的蒸馏产物生成扁鹊知识库可索引的 markdown
语料树（knowledge/redhat/<product>/<id>.md），供 rsync 上生产后由增量重索引
（run_knowledge.go sha256 台账）建向量面。

输入（默认路径 = 本机 redhat-kb 工作区）：
  --distill  蒸馏产物目录（distilled.jsonl：id/url/product/version/title/
             commands/score + llm{domain,symptoms_zh,terms_en,summary_zh}）
  --data     原始 parquet 目录（train-*/validation-*，schema: title/content/
             commands/url；id = sha1(url)[:16] 与 Stage1 同式重算做 join）

筛选与预算：
  - 只收 llm.domain 域内文档（out-of-scope/缺失不收——Stage2 LLM 判非运维诊断
    域，无中文导引头，入语料面只稀释 topK）；
  - 原文正文按 --cap 字符封顶（缺省 12000：74% 文档全文保留；超长截断并在
    文尾标注原文链接——CC-BY-SA-4.0 署名要求 + 引用可回溯）；
  - 每篇结构：英文标题行 → 元数据引用块（原文 URL/产品/域/许可证）→
    中文检索导引（摘要/适用症状/关键术语，dense 检索的中文锚点——embedding
    是 bge-small-zh，纯英文正文对中文问句的近邻质量差）→ 常用命令示例 →
    英文原文正文。

产物：
  <out>/redhat/...            语料树（rsync 进 knowledge/ 根即生效）
  <out>/redhat/README.md      语料 provenance 文档（自身也入索引，1 篇）
  <out>/manifest.jsonl        对账清单（id/path/url/sha256/截断标记）

用法（venv 需 pyarrow）：
  python3 build_corpus.py --out ~/my_project/redhat-kb/corpus
"""
import argparse
import hashlib
import json
import os
import re
import sys
from datetime import date

DOMAIN_LABEL = {
    "security": "安全",
    "kubernetes": "Kubernetes",
    "io-storage": "IO/存储",
    "network": "网络",
    "performance": "性能",
    "system-health": "系统健康",
    "logging": "日志",
    "memory": "内存",
}

SAFE_DIR = re.compile(r"[^a-z0-9_.\-]+")


def slugify_product(product: str) -> str:
    return SAFE_DIR.sub("-", (product or "misc").strip().lower()) or "misc"


def humanize_product(product: str) -> str:
    return (product or "").replace("_", " ").strip() or "unknown"


def load_distill(path: str) -> dict:
    recs = {}
    with open(path, encoding="utf-8") as f:
        for line in f:
            r = json.loads(line)
            llm = r.get("llm") or {}
            dom = (llm.get("domain") or "").strip()
            if not dom or dom == "out-of-scope":
                continue
            r["_domain"] = dom
            recs[r["id"]] = r
    return recs


def join_parquet(data_dir: str, wanted: set) -> dict:
    """id → 原文 content（与 Stage1 同式 sha1(url)[:16] 重算 join）。"""
    try:
        import pyarrow.parquet as pq
    except ImportError:
        sys.exit("需要 pyarrow（venv：python3 -m venv /tmp/rhkb-venv && pip install pyarrow）")
    out = {}
    files = sorted(
        os.path.join(data_dir, n)
        for n in os.listdir(data_dir)
        if n.endswith(".parquet")
    )
    for pf in files:
        t = pq.read_table(pf, columns=["url", "content"])
        for u, c in zip(t.column("url").to_pylist(), t.column("content").to_pylist()):
            h = hashlib.sha1(u.encode()).hexdigest()[:16]
            if h in wanted and h not in out:
                out[h] = c or ""
    return out


def commands_block(cmds, budget: int = 2000) -> str:
    seen, kept, used = set(), [], 0
    for c in cmds or []:
        c = (c or "").strip()
        if not c or c in seen or "```" in c:
            continue
        seen.add(c)
        if used + len(c) > budget:
            break
        kept.append(c)
        used += len(c) + 1
        if len(kept) >= 10:
            break
    if not kept:
        return ""
    return "## 常用命令示例\n\n```text\n" + "\n".join(kept) + "\n```\n\n"


def render_doc(r: dict, content: str, cap: int) -> tuple:
    """→ (markdown, truncated: bool)。"""
    title = (r.get("title") or "").strip() or "(untitled)"
    url = r.get("url", "")
    llm = r.get("llm") or {}
    dom = r.get("_domain", "")
    summary = (llm.get("summary_zh") or "").strip()
    symptoms = [s.strip() for s in (llm.get("symptoms_zh") or []) if s and s.strip()]
    terms = [t.strip() for t in (llm.get("terms_en") or []) if t and t.strip()]

    body = (content or "").strip()
    truncated = len(body) > cap
    if truncated:
        # 截断退到最近换行，避免半行/半代码块悬挂。
        cut = body[:cap]
        nl = cut.rfind("\n")
        body = cut[: nl if nl > cap // 2 else cap].rstrip()

    parts = [
        f"# {title}\n",
        f"> 原文出处: {url}\n"
        f"> 产品: {humanize_product(r.get('product'))} {r.get('version', '')} | "
        f"域: {DOMAIN_LABEL.get(dom, dom)} | "
        "语料: redhat-docs（docs.redhat.com，CC-BY-SA-4.0）\n",
        "## 检索导引（中文）\n",
    ]
    guide = []
    if summary:
        guide.append(f"- 摘要: {summary}")
    if symptoms:
        guide.append("- 适用症状: " + "、".join(symptoms))
    if terms:
        guide.append("- 关键术语: " + ", ".join(terms))
    # 出处行随导引块内联（追加二）：切块按标题分段，文头 blockquote 只保 chunk 0——
    # 正文/命令块被单独召回时专家看不到 URL，CC-BY-SA 署名断链（215 实弹
    # sess-1012-9n5mddpr：答案诚实声明「分块未存 URL，不编造链接」）。
    guide.append(f"- 原文出处链接: {url}")
    parts.append("\n".join(guide) + "\n" if guide else "- 摘要: （无）\n")
    cmd = commands_block(r.get("commands"))
    if cmd:
        parts.append(cmd)
    parts.append(f"## 原文正文（英文）\n\n> 出处: {url}\n\n" + body + "\n")
    if truncated:
        parts.append(
            f"\n> 截断说明: 原文超长（{len(content)} 字符），本语料保留前 {cap} 字符；"
            f"全文见上方原文出处链接。\n"
        )
    return "\n".join(parts), truncated


README_TMPL = """# Red Hat 官方文档语料（redhat-docs）

- 来源数据集: huggingface `mtpti5iD/redhat-docs_dataset`（docs.redhat.com 55,741 篇，许可证 CC-BY-SA-4.0）。
- 筛选管线: Stage1 场景词打分 4,950 候选 → Stage2 LLM 判域收运维诊断域内 {n} 篇（批次三百三十五接入，域外 2,565 篇不收）。
- 每篇结构: 中文检索导引（摘要/适用症状/关键术语）+ 常用命令示例 + 英文原文正文（{cap} 字符封顶，超长截断并标注原文链接）。
- 引用纪律: 每篇头部保留 docs.redhat.com 原文 URL——回答引用本语料须附原文链接（CC-BY-SA-4.0 署名要求）。
- 生成: {date} | 生成器: bianque `scripts/redhat-corpus/build_corpus.py`（清单 manifest.jsonl 含逐篇 sha256）。
"""


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--distill", default=os.path.expanduser("~/my_project/redhat-kb/distill/distilled.jsonl"))
    ap.add_argument("--data", default=os.path.expanduser("~/my_project/redhat-kb/data"))
    ap.add_argument("--out", required=True)
    ap.add_argument("--cap", type=int, default=12000)
    args = ap.parse_args()

    recs = load_distill(args.distill)
    print(f"域内候选: {len(recs)}", file=sys.stderr)
    contents = join_parquet(args.data, set(recs))
    missing = [k for k in recs if k not in contents]
    if missing:
        print(f"WARN: {len(missing)} 条 join 不上原文（跳过）: {missing[:5]}", file=sys.stderr)

    redhat_dir = os.path.join(args.out, "redhat")
    os.makedirs(redhat_dir, exist_ok=True)
    manifest_path = os.path.join(args.out, "manifest.jsonl")
    n_docs = n_trunc = total_bytes = 0
    with open(manifest_path, "w", encoding="utf-8") as mf:
        for rid in sorted(recs):
            r = recs[rid]
            content = contents.get(rid)
            if content is None:
                continue
            md, truncated = render_doc(r, content, args.cap)
            rel = os.path.join("redhat", slugify_product(r.get("product")), rid + ".md")
            full = os.path.join(args.out, rel)
            os.makedirs(os.path.dirname(full), exist_ok=True)
            with open(full, "w", encoding="utf-8") as f:
                f.write(md)
            n_docs += 1
            n_trunc += truncated
            total_bytes += len(md.encode("utf-8"))
            mf.write(json.dumps({
                "id": rid,
                "path": rel,
                "url": r.get("url", ""),
                "product": r.get("product", ""),
                "version": r.get("version", ""),
                "domain": r.get("_domain", ""),
                "sha256": hashlib.sha256(md.encode("utf-8")).hexdigest(),
                "chars_orig": len(content),
                "truncated": truncated,
            }, ensure_ascii=False) + "\n")

    readme = README_TMPL.format(n=n_docs, cap=args.cap, date=date.today().isoformat())
    with open(os.path.join(redhat_dir, "README.md"), "w", encoding="utf-8") as f:
        f.write(readme)
    print(
        f"完成: {n_docs} 篇（截断 {n_trunc}）+README，共 {total_bytes/1048576:.1f}MB → {args.out}",
        file=sys.stderr,
    )


if __name__ == "__main__":
    main()
