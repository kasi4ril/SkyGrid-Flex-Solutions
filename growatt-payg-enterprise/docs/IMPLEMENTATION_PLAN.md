# SkyGrid Flex Solutions — Implementation Project Plan

**Project:** Growatt PAYG Enterprise Platform
**Scope:** Structural refactor to the PaySplit hexagonal standard, followed by production hardening
**Document status:** Active
**Last updated:** 2026-12-17

---

## 1. Objective

Refactor the existing Growatt PAYG platform into a professional, maintainable, standard-compliant
codebase modelled on the `PaySplit-FinTech` reference architecture:

- Hexagonal (ports & adapters) Go backend with `cmd → internal/{domain, ports, service, adapters,
  transport/http, worker}` layering.
- Router and composition root separated cleanly (`transport/http/router.go` + `cmd/api/main.go`).
- Background jobs extracted into a reusable `internal/worker` package.
- Tests split into `tests/unit` and `tests/integration`, matching the reference project.
- Consistent top-level layout (`backend/`, `frontend/`, `intelligence-engine/`, `mobile-suite/`).
- Professional documentation: README, environment template, and this implementation plan.

Non-goals for this phase: changing product behaviour, adding new provider credentials, or altering
the database schema.

---

## 2. Current State After Refactor

### 2.1 Backend structure (completed)

```
backend/
├── cmd/
│   ├── api/                    composition root (API + in-process worker)
│   ├── mqtt-gateway/           standalone 15-min stay-alive heartbeat process
│   └── cron-scheduler/         standalone credit-clock evaluator process
├── internal/
│   ├── domain/                 pure entities (sizing, ERP, IAM)
│   ├── ports/                  PaymentProvider, NotificationDispatcher, EmailSender
│   ├── service/                auth, ledger, sizing, KYC, finance, installation, maintenance, telemetry
│   ├── adapters/
│   │   ├── postgres/           IAM + ERP repositories, lexical migration runner
│   │   ├── payments/           Paystack/Moniepoint/OPay gateway + webhook verifier
│   │   ├── vfs/                atomic POSIX VFS
│   │   ├── growatt/            Growatt OpenAPI client
│   │   └── notifications/      dispatcher adapter
│   ├── transport/http/
│   │   ├── router.go           full API route surface
│   │   ├── handlers/           REST, webhook, ERP, dashboard and AI proxy handlers
│   │   └── middleware/         JWT auth, RBAC permissions, tenant isolation
│   └── worker/                 credit-clock + heartbeat jobs
├── migrations/                 forward-only SQL, auto-discovered in lexical order
├── templates/, static/         Go html/template web UI
└── tests/
    ├── unit/                   24 tests
    └── integration/            16 HTTP flows
```

Verification: `go build ./...`, `go vet ./...`, and all 40 Go tests pass. The Next.js
`public-showroom` workspace builds cleanly.

### 2.2 Key structural changes made

| Area | Before | After |
|---|---|---|
| Module root | `core-backend/` | `backend/` |
| Module path | `.../growatt-payg-enterprise/core-backend` | `.../growatt-payg-enterprise/backend` |
| Business logic | `internal/usecases` | `internal/service` |
| Persistence | `internal/adapters/repositories` | `internal/adapters/postgres` |
| VFS | `internal/adapters/vfs_store` | `internal/adapters/vfs` |
| Growatt client | `internal/adapters/growatt_oss` | `internal/adapters/growatt` |
| HTTP handlers | `internal/adapters/handlers` | `internal/transport/http/handlers` |
| Auth middleware | inside handlers package | `internal/transport/http/middleware` |
| Provider types | inside payments adapter | `internal/ports` interfaces |
| Routing | inline in `cmd` main | `internal/transport/http/router.go` |
| Background jobs | inside `cmd/*/main.go` | `internal/worker` package |
| Tests | co-located in packages | `tests/unit` + `tests/integration` |
| Migrations | hardcoded filename list (missed `006`) | lexical auto-discovery |
| Docs | minimal README | README + `.env.example` + this plan |

### 2.3 Frontend and supporting services

- `web-suite/` → `frontend/` workspace (apps + shared packages retained unchanged).
- `intelligence-engine/` and `mobile-suite/` retained as-is; Python dependencies unchanged.
- `docker-compose.yml`, `Makefile` and all start/setup/stop scripts updated for new paths and the
  `./cmd/api` entrypoint.

---

## 3. Phased Implementation Plan

### Phase 0 — Baseline and safety net (complete)

- Run `go build ./...` and confirm the existing test suite is green before touching structure.
- Record the reference architecture from `PaySplit-FinTech` (layering, naming, test split).
- Map all cross-package couplings (services → adapters, handlers → services, routing).

**Exit criteria:** green baseline, documented coupling map.

### Phase 1 — Backend package restructure (complete)

1. Move `usecases` → `service`, `repositories` → `adapters/postgres`, `vfs_store` →
   `adapters/vfs`, `growatt_oss` → `adapters/growatt`.
2. Move handlers to `transport/http/handlers`; extract auth middleware to
   `transport/http/middleware` with its own response helper.
3. Split tests into `tests/unit` and `tests/integration`.
4. Rewrite package declarations, imports and module path.
5. Fix shadowing/qualifier issues introduced by moves; rebuild until clean.

**Exit criteria:** `go build ./...` passes; tests relocated and compiling.

### Phase 2 — Ports, router and worker extraction (complete)

1. Introduce `internal/ports` with `PaymentProvider` and `NotificationDispatcher`.
2. Make services and handlers depend on ports; adapters alias and assert implementation.
3. Extract route wiring from `cmd/api/main.go` into `transport/http/router.go` with `RouterDeps`.
4. Move inline dashboard/cloud/AI handlers into `transport/http/handlers`.
5. Create `internal/worker` with credit-clock and heartbeat jobs; both standalone binaries and the
   API in-process worker use it.
6. Rewrite `cmd/api/main.go` as a slim composition root using `log/slog`, graceful `signal.NotifyContext`.

**Exit criteria:** all tests pass; `cmd/api/main.go` contains only wiring and seeding.

### Phase 3 — Layout, migrations and developer tooling (complete)

1. Rename `core-backend/` → `backend/`, `web-suite/` → `frontend/`, `cmd/api-server` → `cmd/api`.
2. Update Go module path, proto `go_package`, Makefile targets and all shell scripts.
3. Make migration runner discover `*.sql` lexically and record every applied file.
4. Align `.env.example` with the variables the code actually reads.
5. Verify frontend workspace build after rename.

**Exit criteria:** `make build`, `make test-backend`, and `npm --workspace=apps/public-showroom run build` succeed.

### Phase 4 — Documentation and standards (complete)

1. Rewrite README in the reference project's format (architecture, features, stack, getting
   started, env vars, providers, API tables, testing, security, design decisions, limitations).
2. Publish this implementation plan.
3. Confirm CONTRIBUTING-style conventions are captured in the README (commit discipline, test
   expectations).

**Exit criteria:** a new developer can clone, configure, run and test using only the docs.

---

## 4. Next Phases (Production Hardening Roadmap)

### Phase 5 — Provider integrations (estimated 1–2 weeks)

| Task | Detail | Done when |
|---|---|---|
| Live NIMC NIN adapter | Implement NIMC provider behind a verification port; remove deterministic mock in prod | Integration test with sandbox credentials passes |
| Live payment rails | Replace derived DVAs with Paystack/Moniepoint/OPay HTTP adapters; per-provider webhook secrets from env | Signed webhook e2e test passes against provider sandbox |
| Transactional email/SMS | Add Brevo/Resend/ZeptoMail + Termii/SMS adapters implementing `ports.NotificationDispatcher` | OTP/2FA delivered through real channel |
| MQTT client | Wire EMQX publish/subscribe in `cmd/mqtt-gateway` and telemetry ingest | Heartbeats and telemetry flow over a real broker |

### Phase 6 — Persistence and data integrity (1 week)

- Add Postgres repositories for ledger, contracts, devices and virtual accounts (currently in-memory
  for those domains) behind existing service signatures.
- Add integration tests against real TimescaleDB (`TEST_DATABASE_URL`) covering:
  - Ledger zero-sum / append-only trigger enforcement.
  - Idempotent webhook replay at the database level.
  - Concurrent credit-clock and ledger updates.
- Add a `make test-integration` target with database lifecycle helper.

### Phase 7 — Test depth and CI (1 week)

- Raise service coverage with table-driven tests for sizing, KYC underwriting, installation and
  maintenance state machines.
- Add adapter contract tests for payments webhook signatures, notification dispatch, Growatt client.
- Add worker unit tests (credit-clock transitions, grace period, heartbeat EEPROM transition flag).
- Add GitHub Actions pipeline: `go vet`, `go test ./...`, `npm run build` for each app, `pytest`.
- Enforce `golangci-lint` and `prettier`/`eslint` on changed paths.

### Phase 8 — Frontend consolidation (1–2 weeks)

- Bring `public-showroom`, `customer-portal` and `admin-command` onto a shared API client package.
- Add `frontend/README.md` documenting workspace commands, env (`NEXT_PUBLIC_API_URL`) and proxy config.
- Replace duplicated `EnterpriseNavbar` / `EnergyAnalyticsSuite` copies with `ui-kit` exports.
- Add a root reverse-proxy config (or Next.js rewrites) so the web apps and API share an origin.

### Phase 9 — Security and operations (1 week)

- Rate limiting middleware on public auth and webhook routes (per-IP + per-account).
- Structured request logging, request IDs, and `/metrics` for Prometheus.
- Secrets management guidance; remove default dev secrets from code paths that can run in prod.
- Container images + healthchecks for `api`, `mqtt-gateway`, `cron-scheduler`, `intelligence-engine`.
- Backup/restore runbook for Postgres and the VFS root.

---

## 5. Conventions for Contributors

| Rule | Detail |
|---|---|
| Layering | Transport must not import adapters directly; services depend on `ports`; domain has no I/O |
| Naming | Services in `internal/service/*_service.go`; routes only in `transport/http/router.go` |
| Migrations | Forward-only `0xx_description.sql`, never edited after merge; lexical order is the apply order |
| Tests | Pure logic in `tests/unit`, HTTP flows in `tests/integration`; no test touches production data |
| Commits | Small, scoped, imperative subject (e.g. `refactor(backend): extract worker package`) |
| Secrets | Never commit `.env`; use `.env.example` placeholders and env injection |
| Error envelope | `{ "status": "error", "message": "..." }` across all JSON endpoints |
| Money | Integer kobo only; never floats in financial paths |

---

## 6. Definition of Done (This Refactor)

- [x] Backend compiles and vets cleanly.
- [x] All 40 Go unit + integration tests pass under the new layout.
- [x] Services depend on `internal/ports` rather than concrete adapters.
- [x] Routing lives in `transport/http/router.go`; `cmd/api/main.go` is a composition root.
- [x] Background jobs live in `internal/worker`.
- [x] Top-level directories and module path aligned with the reference project.
- [x] Migration runner discovers migrations lexically.
- [x] Scripts, Makefile, Docker Compose and proto updated for new paths.
- [x] README, `.env.example` and implementation plan published.
- [x] Frontend `public-showroom` builds after the workspace rename.

---

## 7. Risks and Mitigations

| Risk | Impact | Mitigation |
|---|---|---|
| Module path rename breaks external imports or gRPC generation | Build failures for downstream tooling | Proto `go_package` updated; regenerate stubs in Phase 5 and commit |
| In-memory fallback masks missing persistence in staging | Data loss on restart | Phase 6 adds Postgres repos and requires `DATABASE_URL` when `APP_ENV=production` |
| Deterministic mock NIMC/payment providers reach production | Incorrect identity or payment results | Add startup guard refusing mock providers when `APP_ENV=production` (Phase 5) |
| VFS on local disk with multiple API instances | Inconsistent device state | Document single-writer deployment; move VFS to shared volume or object store in Phase 9 |
| Script duplication (root vs `growatt-payg-enterprise/`) drifts | Confusing boot behaviour | Both were updated in this pass; consolidate to a single script set in Phase 7 |
