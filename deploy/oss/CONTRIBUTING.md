# Contributing

## Build and test

```bash
CGO_ENABLED=0 go build ./...
CGO_ENABLED=0 go test ./... (package-scoped runs are fine)
```

Frontend: `cd web && pnpm install && pnpm build` (console is embedded via
go:embed; rebuild the console and the binary as a pair).

## Gates

Every PR runs: build + package-scoped tests + the export sanitizer gate
(`ossync --verify-only`) which scans the tree for internal identifiers
(module paths, internal hostnames, cluster aliases, private IPs, secret
shapes). The same policy file (`oss-sync-policy.yaml`) guards the tree, so
what CI re-verifies is exactly what development guarded.

## Commits

Keep commit messages mechanical and neutral. The public history is distillable
history; detailed change narratives live in each release's CHANGELOG entry.
