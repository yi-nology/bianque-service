#!/usr/bin/env python3
"""[历史存档·已不可运行] 一次性迁移脚本：源数据 defs/agents.yaml/prompts 已随平台化切换删除，seed/ 现为唯一源头（直接编辑；脚本会 rmtree seed，勿再执行）。保留迁移规则供溯源。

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

# 2) 平台级 def：链条成员/治理节点/域无关能力 → _shared/（spec §2.1：fault-diagnosis 是
# 平台治理结构非 OS 内容；链条成员被 scheduler 硬编码引用，必须随平台常在）。
# 领域包 os-basics 只装可随包卸载的领域内容：specialists×4 + system-patrol + perf-tuning。
SHARED_DEFS = [
    "ops-scheduler",                      # → _shared/scheduler.yaml（原名保留）
    "compliance/change-control",
    "compliance/post-verify",
    "workflow/fault-diagnosis", "workflow/heal-plan", "workflow/heal-execute",
    "workflow/log-analysis", "workflow/rootcause-analysis",
    "platform/ask-ops", "platform/knowledge-base", "platform/script-assistant",
    "platform/terminal-assistant", "platform/report-assistant", "platform/websearch",
]

shutil.copy(AG / "defs" / "ops-scheduler.yaml", SEED / "_shared" / "scheduler.yaml")
# 平台固定锁（spec §2.1）：ask-ops=兜底自答/工具底座；fault-diagnosis=硬规则处置链入口；
# heal-plan/heal-execute/change-control/post-verify=执行审批链的方案/执行器/风险评估/处置验证
# 环节（scheduler 硬编码直派，禁用即断链或执行无验证——治理铁律组成部分，不是可插拔专家）。
SHARED_LOCKED = {"platform/ask-ops", "workflow/fault-diagnosis", "workflow/heal-plan",
                 "workflow/heal-execute", "compliance/change-control", "compliance/post-verify"}
for ref in SHARED_DEFS[1:]:
    src = AG / "defs" / f"{ref}.yaml"
    d = yaml.safe_load(src.read_text())
    slug = d["slug"]
    if slug in routes:                      # 路由条目字段合并（与包内专家同构）
        d.update(routes[slug])
    if slug in SHARED_LOCKED:
        d["pluggable"] = False
    pf = d.get("prompt_file")
    if pf:                                  # prompt 迁至 _shared/prompts/，路径改根相对
        d["prompt_file"] = "_shared/prompts/" + pf.split("/")[-1]
        shutil.copy(AG / "prompts" / pf, SEED / d["prompt_file"])
        inc = d.get("prompt_includes") or []
        if inc:
            d["prompt_includes"] = [i.replace("shared/", "_shared/prompts/") for i in inc]
    (SEED / "_shared" / f"{slug.split('/')[-1]}.yaml").write_text(
        yaml.safe_dump(d, allow_unicode=True, sort_keys=False))

# 3) 领域包专家目录：agent.yaml = def + 路由条目合并；prompt 迁移 + 共享段路径改写
# 只装可随包卸载的领域内容；SHARED_DEFS 里的平台级 def 已在上面进 _shared/。
LOCKED = {"specialists/security-assistant", "workflow/system-patrol"}  # P0 红线 + OS 包招牌 P1 入口显式锁定
count = 0
for f in sorted((AG / "defs").rglob("*.yaml")):
    rel = f.relative_to(AG / "defs")
    stem = str(rel.with_suffix(""))
    if stem in SHARED_DEFS:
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
