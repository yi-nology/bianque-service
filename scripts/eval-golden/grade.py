#!/usr/bin/env python3
# 金标准评测路由自动判分：summary.csv + data-eval/bianque.db → 路由命中表。
# 结论/证据两维仍需人工（score.md），本脚本只填「路由」维度供基线参考。
import csv, sqlite3, sys, pathlib

root = pathlib.Path(__file__).resolve().parent.parent.parent  # repo root（脚本在 /tmp 时改用绝对路径）
# 用法: grade_eval.py <summary.csv> <sqlite> <cases.tsv>
summary_path, db_path, cases_path = sys.argv[1], sys.argv[2], sys.argv[3]

# 工单 → 期望路由（与 cases.tsv hint 对应；宽口径=域命中即 2 分）
EXPECT = {
    "cpu-load": ["workflow/perf-tuning", "specialists/memory-analysis", "specialists/io-analysis", "workflow/system-patrol"],
    "mem-oom": ["specialists/memory-analysis"],
    "disk-full": ["specialists/io-analysis", "workflow/system-patrol"],
    "io-high": ["specialists/io-analysis"],
    "net-loss": ["specialists/network-analysis"],
    "port-conflict": ["specialists/network-analysis", "specialists/io-analysis"],
    "sec-miner": ["specialists/security-assistant"],
    "patrol-full": ["workflow/system-patrol"],
    "nginx-502": ["imports/nginx-employee"],
    "redis-slow": ["imports/redis-employee"],
    "mysql-slow": ["imports/mysql-dba-employee", "imports/mysql-ops-employee"],
    "kafka-lag": ["imports/kafka-employee"],
    "es-yellow": ["imports/es-employee", "imports/elk-employee"],
    "docker-restart": ["imports/docker-employee", "imports/k8s-employee"],
    "prom-target-down": ["imports/prometheus-employee"],
    "zabbix-trigger": ["imports/zabbix-employee"],
    "systemd-crash": ["workflow/log-analysis", "specialists/io-analysis"],
    "log-flood": ["specialists/io-analysis", "workflow/log-analysis"],
    "cert-expiry": [],   # 期望：不派域专家（概念/自答或 os 域轻量）
    "capacity-estimation": [],  # 期望：零环节降级（概念类）
}

db = sqlite3.connect(db_path)
rows = {r["id"]: r for r in csv.DictReader(open(summary_path))}
cases = {line.split("\t")[0]: line.rstrip("\n").split("\t") for line in open(cases_path) if not line.startswith("id")}

print(f"{'工单':<18} {'终态':<10} {'环节专家'}")
print("-" * 90)
hit, total = 0, 0
for cid, r in rows.items():
    if cid == "id":
        continue
    slugs = [x[0] for x in db.execute(
        "SELECT DISTINCT agent_slug FROM bq_case_step WHERE session_id=? AND agent_slug<>''", (r["session_id"],))]
    exp = EXPECT.get(cid)
    mark = ""
    if exp is not None:
        total += 1
        ok = any(e in slugs for e in exp)
        hit += ok
        mark = " ✓" if ok else " ✗(期望 " + "/".join(exp) + ")"
    print(f"{cid:<18} {r['status']:<10} {','.join(slugs) or '(零环节)'}{mark}")
print("-" * 90)
if total:
    print(f"路由命中: {hit}/{total}")
