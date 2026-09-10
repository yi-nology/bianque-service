#!/usr/bin/env python3
"""defs+agents.yaml+prompts → seed/os-basics 领域包。一次性迁移，幂等（先清 seed/ 再生成）。

对应设计：docs/superpowers/specs/2026-09-10-pluggable-experts-design.md §2/§9。
- 专家一目录：agent.yaml = 原 def 字段 + agents.yaml 路由条目字段合并；prompt.md 迁入同目录。
- 消歧规则包内化：os-basics/disambiguation.yaml（原序保留）。
- 平台级：_shared/scheduler.yaml（ops-scheduler def）、_shared/{change-control,post-verify}.yaml、
  _shared/prompts/platform-matrix.md（共享 prompt 段）、_shared/agents.yaml（api_version+route_groups）。
- pluggable：P0 条目/ask-ops/fault-diagnosis 显式 false；其余缺省 true 不写。
- 旧路径 defs/prompts/agents.yaml 保留不动（加载器切换任务才删）。
"""
import re
import shutil
import pathlib
import yaml

ROOT = pathlib.Path(__file__).resolve().parent.parent
AG = ROOT / "internal" / "agents"
SEED = AG / "seed"

if SEED.exists():
    shutil.rmtree(SEED)

routing = yaml.safe_load((AG / "agents.yaml").read_text())
routes = {r["slug"]: r for r in routing["agents"]}
disamb = routing["disambiguation"]

seed_pack = SEED / "os-basics"
seed_shared = SEED / "_shared" / "prompts"
seed_pack.mkdir(parents=True)
seed_shared.mkdir(parents=True)

# 1) pack.yaml / _shared/agents.yaml
(seed_pack / "pack.yaml").write_text(yaml.safe_dump(
    {"api_version": 1, "name": "os-basics", "version": "1.0.0",
     "description": "Linux/Unix 基础诊断参考包（bianque seed）"},
    allow_unicode=True, sort_keys=False))
(SEED / "_shared" / "agents.yaml").write_text(yaml.safe_dump(
    {"api_version": 1,
     "route_groups": ["system", "storage", "network", "middleware", "infra",
                      "security", "offline", "tooling", "knowledge", "status_query"]},
    allow_unicode=True, sort_keys=False))

# 2) 平台级 def：ops-scheduler → _shared/scheduler.yaml；compliance/* → _shared/
shutil.copy(AG / "defs" / "ops-scheduler.yaml", SEED / "_shared" / "scheduler.yaml")
for n in ("change-control", "post-verify"):
    src = AG / "defs" / "compliance" / f"{n}.yaml"
    text = src.read_text().replace("prompt_file: compliance/", "prompt_file: _shared/prompts/")
    (SEED / "_shared" / f"{n}.yaml").write_text(text)
    pf = yaml.safe_load(text).get("prompt_file")
    if pf:
        shutil.copy(AG / "prompts" / "compliance" / f"{n}.md", SEED / pf)

# 3) 专家目录：agent.yaml = def + 路由条目合并；prompt 迁移 + 共享段路径改写
LOCKED = {"specialists/security-assistant", "platform/ask-ops", "workflow/fault-diagnosis"}
count = 0
for f in sorted((AG / "defs").rglob("*.yaml")):
    rel = f.relative_to(AG / "defs")
    if rel.parts[0] in ("compliance",) or f.name == "ops-scheduler.yaml":
        continue
    d = yaml.safe_load(f.read_text())
    slug = d["slug"]
    out = seed_pack / slug.split("/")[-1]
    out.mkdir()
    merged = dict(d)
    if slug in routes:
        merged.update(routes[slug])
    if slug in LOCKED:
        merged["pluggable"] = False
    pf = merged.get("prompt_file")
    if pf:
        merged["prompt_file"] = "prompt.md"
        inc = merged.get("prompt_includes") or []
        if inc:
            merged["prompt_includes"] = [i.replace("shared/", "_shared/prompts/") for i in inc]
        src_md = AG / "prompts" / pf
        text = re.sub(r"shared/platform-matrix", "_shared/prompts/platform-matrix", src_md.read_text())
        (out / "prompt.md").write_text(text)
    (out / "agent.yaml").write_text(yaml.safe_dump(merged, allow_unicode=True, sort_keys=False))
    count += 1

# 4) 共享 prompt 段
shutil.copy(AG / "prompts" / "shared" / "platform-matrix.md",
            SEED / "_shared" / "prompts" / "platform-matrix.md")

# 5) 消歧规则包内化（原序保留）
(seed_pack / "disambiguation.yaml").write_text(yaml.safe_dump(
    {"disambiguation": disamb}, allow_unicode=True, sort_keys=False))
print(f"seed 迁移完成: {count} 专家")
