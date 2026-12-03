# Quickstart

```bash
cp quickstart/config.yaml quickstart/config.local.yaml   # optional overrides
docker compose -f quickstart/docker-compose.yml up -d
```

The quickstart mounts `quickstart/config.yaml` into the container. See
etc/README.md for the full configuration reference (exported from the
development repo).
