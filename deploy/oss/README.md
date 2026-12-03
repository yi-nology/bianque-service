# Bianque

Bianque is an open-source AI operations platform for teams that want
diagnosis chains with governance: approval gates, resumable chains, dry-run
checks, cost accounting, and provenance on every step.

It ships as a Go single binary with an embedded web console. Experts are
packaged as on-disk packs (skills, MCP servers, chains) and seeded from the
bundled seed on first boot.

## Quickstart

```bash
docker compose -f deploy/oss/quickstart/docker-compose.yml up -d
# console: http://127.0.0.1:8900
```

Or run the binary directly (SQLite, zero external services):

```bash
go build -o bianque ./cmd/bianque && ./bianque -c etc/config-local.yaml
```

## What is inside

- **Diagnosis chains** with approval gates (deny-by-default), dry-run
  triple-gate, resumable DAG chains, verdict/judge (multi-expert consensus).
- **Expert packs** (SKILL.md + MCP tool surface + chain templates), seeded
  on first boot; a pack registry with install/upgrade/uninstall.
- **IM channels** (Lark/WeCom/QQ/DingTalk-compatible inbound), alert
  webhooks (Alertmanager-compatible), cron/automation.
- **Memory plane** (atoms/recall/distillation), knowledge base with optional
  RAG (local TF-IDF default, Milvus optional).
- **Credentials plane** (sealed at rest, masked in prompts), egress netguard,
  audit hash-chain, RBAC, token budgets and cost ledger.
- **Web console** (React, embedded via go:embed), SSE streaming UI.

## Documentation

- Configuration reference: etc/README.md
- Quickstart compose notes: quickstart/README.md

## License

Apache-2.0. See [LICENSE](LICENSE).
