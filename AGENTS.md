# Repository Guidelines (v2)

## Project Structure

`v2` branch is a Go + React monorepo for the enterprise out-of-band hardware monitoring platform (`main` branch holds the v1 Prometheus/Grafana stack):

```text
cmd/
  bmc-api/            Control plane REST API + SSE + RBAC + SPA static hosting
  bmc-collector/      Distributed zone collector (Redfish -> go-ipmi -> freeipmi fallback + Mock + SEL)
  bmc-ingester/       NATS JetStream (TELEMETRY + SEL) -> TimescaleDB batch COPY ingester
  bmc-alerter/        Alert state machine + silence matcher + DingTalk/WeCom/Feishu/Webhook/SMTP
  bmc-allinone/       Single-process dev / small-scale entrypoint
  bmc-migrate/        v1 (ipmi.yml + bmc-targets.json) -> v2 encrypted PostgreSQL migration CLI
  bmc-bench/          1,000-server NATS/Ingester/API load & latency benchmark tool
internal/
  alert/              Alert engine state machine & multi-channel notifiers
  api/                HTTP handlers, RBAC/ShareToken middleware, gzip, SSE stream, validation
  auth/               Argon2id password hashing, HMAC-SHA256 session tokens, share tokens
  bus/                NATS JetStream streams, KV collector registry, probe RPC, realtime pub/sub
  collector/          Scheduler, Rendezvous sharding, drivers, normalizer
  config/             Environment helpers
  crypto/             AES-256-GCM credential encryption
  ingest/             JetStream pull consumer batch writer
  migrate/            v1 YAML/JSON configuration parser & mapper
  model/              Shared domain structs and telemetry contracts
  store/              PostgreSQL + TimescaleDB repository & embedded SQL migrations
  webui/              Optional go:embed SPA filesystem
web/                  React + TypeScript + Vite + Tailwind CSS v4 + ECharts
deploy/               Docker Compose & multi-stage Dockerfiles
docs/architecture.md  v2 architecture & phased roadmap
docs/benchmark.md     1,000-server ingestion & API latency benchmark report
```

## Build & Test Commands

```bash
go vet ./...
go test -v -race ./...
go build ./...
cd web && npm run build
docker compose -f deploy/docker-compose.yml config --quiet
```

## Coding & Security Conventions

- Go: idiomatic Go 1.24, Chinese comments and user-facing error messages matching repository style.
- Credentials MUST be encrypted via `internal/crypto` (AES-256-GCM) in PostgreSQL and NEVER written to disk on collectors.
- Read-only BMC boundary: do not add power-control / BIOS write / SEL-clear operations without explicit architectural approval.
- Energy kWh MUST use sample-by-sample integration (`total_power_watts * sample_interval_sec / 3600.0`), never `avg(power) * window`.
