# SkyGrid Flex Solutions — Growatt PAYG Enterprise Platform

SkyGrid Flex Solutions is a full-stack Pay-As-You-Go (PAYG) solar management platform built around
Growatt inverters and LiFePO4 batteries. It turns an upfront solar installation into an auditable
lease-to-own contract: every cleared payment buys `active_energy_seconds` on the customer's credit
clock, every device is protected by a fail-safe dead-man's switch, and every contract lifecycle
stage (sizing → KYC → installation → maintenance → finance) is tracked end to end.

---

## Contents

- [Architecture](#architecture)
- [Repository layout](#repository-layout)
- [Feature set](#feature-set)
- [Tech stack](#tech-stack)
- [Getting started](#getting-started)
- [Environment variables](#environment-variables)
- [Provider integrations](#provider-integrations)
- [API overview](#api-overview)
- [Testing](#testing)
- [Security notes](#security-notes)
- [Design decisions](#design-decisions)
- [Known limitations](#known-limitations)

---

## Architecture

The core backend is a hexagonal (ports & adapters) Go service. Business logic has no dependency on
transport or vendor SDKs; adapters sit at the edge behind interfaces defined in `internal/ports`.

```
backend/
  cmd/
    api/                composition root: config, adapters, router, background worker
    mqtt-gateway/       EMQX stay-alive heartbeat process (15-minute dead-man's switch)
    cron-scheduler/     standalone credit-clock evaluator process
  internal/
    domain/             pure entities: sizing, ERP, IAM, contracts, ledger types (no I/O)
    ports/              interfaces: PaymentProvider, NotificationDispatcher, EmailSender
    service/            use cases: auth, ledger, sizing, KYC, finance, installation, maintenance, telemetry
    adapters/
      postgres/         IAM + ERP repositories (SQL) and forward-only migration runner
      payments/         Paystack, Moniepoint, OPay DVA provisioning + HMAC-SHA512 webhooks
      vfs/              Atomic POSIX Virtual File System for device blocks
      growatt/          Growatt OpenAPI cloud verification client
      notifications/    email/SMS notification dispatcher
    transport/http/
      router.go         chi-free net/http router mounting the full API surface
      handlers/         HTTP handlers (REST, webhooks, web UI renderer)
      middleware/       JWT authentication, RBAC permissions, customer tenant isolation
    worker/             background jobs: credit-clock evaluation, stay-alive heartbeats
  migrations/           forward-only SQL, applied in lexical order
  templates/, static/   modular Go html/template web UI
  tests/
    unit/               domain + service + adapter tests (in-memory, no Postgres)
    integration/        HTTP flows over real handlers, middleware and services
```

Supporting services in the monorepo:

```
frontend/               Next.js web workspace
  apps/public-showroom  Growatt catalog, sizing calculator, lead capture, signup/login
  apps/customer-portal  customer PWA: live energy, forecasts, payments, AI chat
  apps/admin-command    fleet watchtower, tamper alerts, MRR/PAR metrics
  packages/ui-kit       shared gauges, energy flow components, Tailwind theme
  packages/sizing-sdk   shared sizing validation types
intelligence-engine/    Python FastAPI: 24h/7d/30d forecasting + LocalGridAgent RAG
mobile-suite/           React Native field-engineer and customer apps
proto/                  gRPC definitions between Go backend and Python engine
docker-compose.yml      TimescaleDB (Postgres 16 + pgvector), EMQX 5, Redis 7
```

### Money & energy model

- All money is integer **kobo**; there are no floats in the account path.
- `ledger_entries` is the append-only ledger; a database trigger rejects UPDATE/DELETE.
- Payment webhooks are rejected unless the HMAC-SHA512 signature matches (constant-time comparison).
- Every cleared payment extends `paid_until` by the energy-seconds window, then writes a 20-digit
  offline STS token and atomically updates the device's VFS block.
- Hardware safety is fail-safe: the edge controller cuts AC output locally if heartbeats stop; the
  server sends a signed heartbeat every 15 minutes rather than relying on an over-the-air lock.

### Atomic VFS

Each device gets a deterministic hashed block (`blocks/{h1}/{h2}/{deviceId}`) containing
`identity.json`, `state.json`, `ledger_snap.json`, `telemetry_wal/YYYY-MM-DD.csv`, `forecasts/` and
`audit_vault/`. Writes are atomic (temp file + rename) and guarded against path traversal.

---

## Repository layout

| Path | Purpose |
|---|---|
| `backend/` | Go core API, workers, migrations, tests |
| `frontend/` | Next.js web apps and shared packages |
| `intelligence-engine/` | Python FastAPI forecasting + LocalGridAgent |
| `mobile-suite/` | React Native apps (BLE unlock, offline audit sync) |
| `proto/` | gRPC contracts |
| `docker-compose.yml` | Local infrastructure (TimescaleDB, EMQX, Redis) |
| `Makefile` | Build, test, migrate and run targets |

---

## Feature set

**Onboarding & auth**
- Staff application → email verification → review → activation pipeline with RBAC roles/permissions.
- Customer registration with 11-digit NIN verification (NIMC mock in dev) and automatic DVA provisioning.
- JWT access/refresh tokens with rotation, login 2FA (email/SMS), password recovery and change.
- Development sandbox impersonation tokens (disabled when `APP_ENV=production`).

**Sizing & sales**
- Deterministic electrical sizing (inverter VA, battery Wh, PV Wp) from an appliance library.
- Nigerian geo-zone Peak Sun Hours lookup, 30%+ down-payment floor, LiFePO4 mandate on installments.
- DisCo Band A vs generator ROI comparison; quote creation and site-audit booking.

**Fintech & ledger**
- Multi-rail Dedicated Virtual Accounts (Moniepoint, Paystack, OPay).
- Idempotent webhook processing with HMAC signature verification and replay protection.
- Credit countdown, T-5d / T-1d reminders, 48-hour grace period, automated AC lockout.
- 20-digit STS offline unlock tokens verified on the edge with replay protection.

**Hardware & telemetry**
- 5-minute telemetry ingestion, tamper switch instant lockout, EEPROM-safe transition writes.
- 15-minute cryptographically signed stay-alive heartbeats.
- Field commissioning with COREN earthing check (`<= 5.0 Ohms`), RMA serial swap history.

**Enterprise ERP**
- 16-step installation work-order pipeline; 13-step maintenance ticket lifecycle.
- Invoicing, payment recording, verification queue, rejection and ledger posting.
- Customer analytics storytelling and VFS dashboard aggregator.

**Intelligence**
- Python multi-horizon forecasting with cold-start archetype profiles.
- Read-only `LocalGridAgent` RAG diagnostics proxied through the Go backend.

---

## Tech stack

| Layer | Choice |
|---|---|
| Backend | Go 1.24, `net/http` ServeMux, `lib/pq`, `golang-jwt/jwt/v5`, `golang.org/x/crypto` |
| Database | PostgreSQL 16 + TimescaleDB + pgvector (forward-only SQL migrations) |
| Frontend | Next.js 14 (App Router), React 18, TypeScript 5, Tailwind CSS 3 |
| Mobile | React Native (customer + field engineer) |
| Intelligence | Python 3.10+, FastAPI, uvicorn, scikit-learn, numpy, pandas, psycopg |
| Infrastructure | Docker Compose, EMQX 5 MQTT, Redis 7 |
| Payments | Paystack, Moniepoint, OPay (HMAC-SHA512 webhooks) |
| Hardware | Growatt SPF/SPH inverters, LiFePO4 batteries, Modbus/IoT edge controller |

---

## Getting started

### Prerequisites

- Go 1.24+
- Node.js 20+
- Python 3.10+ (with `python3-venv`)
- PostgreSQL 16+ / Docker (optional: the API falls back to in-memory repositories without a DB)

### 1. Configure the backend

```bash
cd backend
cp ../.env.example .env        # or set variables in your shell
```

At minimum set `JWT_SECRET`, `STS_MASTER_SECRET`, `HEARTBEAT_HMAC_SECRET`, and (for persistence)
`DATABASE_URL`. Generate secrets with:

```bash
openssl rand -hex 32
```

### 2. Database (optional for local dev)

```bash
docker compose up -d timescale_db
make migrate          # applies backend/migrations/0*.sql in lexical order
```

Without `DATABASE_URL` the service uses in-memory IAM/ERP repositories and a local VFS at
`/tmp/payg-vfs-dev`, so the full API is testable with zero infrastructure.

### 3. Run

From `growatt-payg-enterprise/`:

```bash
./start_all.sh        # infrastructure + API + workers + Python engine
```

Or run pieces individually:

```bash
cd backend && go run ./cmd/api                # API on :8080
cd backend && go run ./cmd/mqtt-gateway       # heartbeat worker
cd backend && go run ./cmd/cron-scheduler     # credit-clock worker
cd intelligence-engine && .venv/bin/uvicorn app.main:app --port 8000 --reload
cd frontend && npm run dev:showroom           # showroom on :3000
```

### 4. Verify it is wired up

```bash
curl http://localhost:8080/healthz
curl http://localhost:8080/api/v1/public/catalog
```

The API seeds one reference contract and commissioned device (`DEV-8F3A-GROWATT-00421`) on startup
so dashboards and telemetry endpoints return live data immediately.

---

## Environment variables

See [`.env.example`](.env.example). The key ones:

| Variable | Purpose |
|---|---|
| `APP_ENV` | `development` enables dev codes and sandbox tokens; `production` disables them |
| `API_PORT` | API listen port (default `8080`) |
| `DATABASE_URL` | PostgreSQL DSN; omitted → in-memory repositories |
| `JWT_SECRET` | Signs access/refresh tokens |
| `STS_MASTER_SECRET` | Derives 20-digit offline unlock tokens |
| `HEARTBEAT_HMAC_SECRET` | Signs 15-minute stay-alive MQTT heartbeats |
| `PAYG_VFS_ROOT` | POSIX VFS root (`/tmp/payg-vfs-dev` in dev) |
| `PYTHON_INTELLIGENCE_URL` | Base URL of the Python engine for AI advisor proxying |
| `PAYSTACK_SECRET_KEY`, `MONIEPOINT_SECRET_KEY`, `OPAY_SECRET_KEY` | Webhook HMAC secrets |
| `GROWATT_OSS_URL`, `GROWATT_OSS_TOKEN` | Secondary Growatt cloud verification |
| `TEMPLATE_DIR`, `STATIC_DIR`, `DEV_MODE` | Go template web UI directories |

---

## Provider integrations

### Payments — Paystack, Moniepoint, OPay
`POST /api/v1/webhooks/{provider}` verifies `X-Paystack-Signature`, `Monnify-Signature` or
`X-OPay-Signature` as HMAC-SHA512 over the raw body before parsing. DVAs are derived
deterministically in dev/staging; wire live provider endpoints in `internal/adapters/payments`.

### Identity — NIMC
`POST /api/v1/public/verify-nin` validates an 11-digit NIN. In development, a deterministic NIMC
record is synthesized; NINs starting `000` return 404 (record not found). Replace the lookup with a
live NIMC/NIM verification provider behind a port when credentials are available.

### Growatt Cloud — OpenAPI V1
`GET /api/v1/admin/growatt-cloud-verify?serial=...` provides a secondary audit channel. Without a
live token it returns deterministic summary data.

### MQTT — EMQX
Telemetry topics `devices/+/telemetry` and `devices/+/tamper`; heartbeats publish to
`devices/{device_id}/heartbeat` every 15 minutes.

---

## API overview

All routes are under `/api/v1`. Authenticated routes require `Authorization: Bearer <token>`.

### Public & showroom

| Method | Path | Notes |
|---|---|---|
| `GET` | `/healthz` | Readiness probe |
| `GET` | `/api/v1/public/catalog` | Appliances, geo-zones, Growatt bundles |
| `POST` | `/api/v1/public/calculate-size` | Deterministic sizing + ROI |
| `POST` | `/api/v1/public/leads` | Book site audit (server re-verifies quote) |
| `POST` | `/api/v1/public/contact` | Inquiry ticket |
| `GET`/`POST` | `/api/v1/public/verify-nin` | NIMC identity lookup |
| `POST` | `/api/v1/public/register-customer` | Customer + DVA + STS token |

### Auth & staff onboarding

| Method | Path | Notes |
|---|---|---|
| `POST` | `/api/v1/auth/staff/apply` | Staff application |
| `POST` | `/api/v1/auth/staff/verify-email` | Verify application email |
| `POST` | `/api/v1/auth/staff/activate` | Activate account token |
| `POST` | `/api/v1/auth/login` | Password login (returns MFA challenge if enabled) |
| `POST` | `/api/v1/auth/verify-mfa` | Complete MFA challenge |
| `POST` | `/api/v1/auth/resend-mfa-otp` | Resend MFA code |
| `POST` | `/api/v1/auth/forgot-password` | Start password recovery |
| `POST` | `/api/v1/auth/reset-password` | Complete recovery |
| `POST` | `/api/v1/auth/change-password` | Change password (authenticated) |
| `POST` | `/api/v1/auth/refresh` | Rotate refresh token |
| `GET` | `/api/v1/auth/me` | Current identity claims |
| `POST` | `/api/v1/admin/staff/review` | Approve/reject application (`staff.approve`) |
| `POST` | `/api/v1/admin/staff/invite` | Direct invite (`staff.invite`) |

### Fintech, hardware & customer

| Method | Path | Notes |
|---|---|---|
| `POST` | `/api/v1/webhooks/{provider}` | Paystack / Moniepoint / OPay webhook |
| `POST` | `/api/v1/kyc/verify` | NIN/BVN + liveness + DTI underwriting |
| `POST` | `/api/v1/contracts/provision-dva` | Provision virtual accounts |
| `GET` | `/api/v1/admin/fleet-overview` | Fleet KPIs + device map data |
| `POST` | `/api/v1/admin/rma-swap` | Hardware serial swap |
| `POST` | `/api/v1/field/commission` | Commission device (earthing check) |
| `POST` | `/api/v1/field/telemetry-ingest` | Ingest telemetry frame |
| `GET` | `/api/v1/admin/growatt-cloud-verify` | Growatt cloud summary |
| `GET` | `/api/v1/customer/dashboard/{device_id}` | Aggregated VFS snapshot |
| `GET` | `/api/v1/customer/analytics/{device_id}` | Segment analytics payload |
| `POST` | `/api/v1/customer/ai-advisor`, `/api/v1/agent/chat` | Read-only AI proxy |

### Enterprise ERP

| Method | Path | Notes |
|---|---|---|
| `POST`/`GET` | `/api/v1/installations` | Create / list 16-step work orders |
| `GET` | `/api/v1/installations/{id}` | Work order detail |
| `POST` | `/api/v1/installations/{id}/transition` | Advance pipeline step |
| `POST`/`GET` | `/api/v1/maintenance/tickets` | Report fault / list tickets |
| `GET` | `/api/v1/maintenance/tickets/{id}` | Ticket detail |
| `POST` | `/api/v1/maintenance/tickets/{id}/transition` | Advance ticket step |
| `GET` | `/api/v1/finance/invoices` | List invoices (`payments.view`) |
| `GET` | `/api/v1/finance/payments/queue` | Verification queue (`payments.verify`) |
| `POST` | `/api/v1/finance/payments/record` | Record inbound payment |
| `POST` | `/api/v1/finance/payments/{id}/verify` | Verify payment / post ledger |
| `POST` | `/api/v1/finance/payments/{id}/reject` | Reject payment |

Errors use a consistent envelope:

```json
{ "status": "error", "message": "..." }
```

---

## Testing

```bash
cd backend
go test ./tests/unit/... -v          # 24 unit tests (domain, services, adapters)
go test ./tests/integration/... -v   # 16 HTTP/integration flows
go test ./...                        # everything
go vet ./...

cd ../intelligence-engine
.venv/bin/pytest -v                  # 12 Python tests
```

Coverage highlights:

- Auth: password hashing, JWT lifetime/claims, refresh rotation, sandbox roles, MFA/recovery flows.
- Sizing: geo-zone PSH, 30% down-payment clamp, LiFePO4 mandate, engineering warnings.
- Ledger: idempotent replay protection, offline token edge verification, full amortization.
- Hardware: earthing guardrail, EEPROM transition-only writes, tamper lockout, heartbeat signing.
- ERP: 16-step installation, 13-step maintenance, invoice ↔ payment ↔ STS token posting.
- VFS: atomic writes, concurrent writers, WAL append, path-traversal protection.

---

## Security notes

- Passwords: bcrypt cost 12. Sessions: signed JWTs with 15-minute access / 7-day refresh rotation.
- Webhooks: HMAC-SHA512 verified in constant time before any ledger write; replay rejected by
  idempotency reference.
- Ledger: append-only `ledger_entries` with a database trigger blocking UPDATE/DELETE.
- RBAC: granular permissions checked by middleware; customer tenant isolation enforced per claim.
- Sandbox impersonation tokens are rejected when `APP_ENV=production`.
- VFS paths are validated against traversal; device IDs are hashed into the block path.
- `.env` files are gitignored; only `.env.example` with placeholders is committed.

---

## Design decisions

**Why hexagonal layering.** Services depend on interfaces in `internal/ports` (`PaymentProvider`,
`NotificationDispatcher`) rather than concrete adapters. Swapping Paystack for another rail, or the
logging notifier for Brevo/Termii, is one adapter implementation and one composition-root line.

**Why route wiring is separate from `main`.** `internal/transport/http/router.go` owns the API
surface. `cmd/api/main.go` is a composition root only: construct adapters, services, handlers,
router and worker, then serve. This keeps the route table readable and testable.

**Why a worker package.** Credit-clock evaluation and heartbeat broadcast are pure jobs over
services. `internal/worker` runs them in-process inside the API and as standalone binaries
(`cmd/cron-scheduler`, `cmd/mqtt-gateway`), so deployments can split or co-locate them freely.

**Why fail-safe heartbeats instead of remote locks.** A remote lock can be defeated by jamming GSM
or pulling the SIM. The edge controller keeps a local countdown; if signed 15-minute heartbeats
stop, AC output opens while the solar MPPT keeps charging the LiFePO4 bank. Relay state is written
to Growatt Modbus only on transitions to protect the EEPROM flash.

**Why idempotent webhooks + offline tokens.** Provider webhooks retry; ledger entries record the
unique `idempotency_tx_ref` and return the original result on replay. Offline 20-digit tokens are
counter-bound and verified on the edge so a token cannot be reused.

**Why an atomic POSIX VFS.** Device state must be readable even when Postgres is unavailable. The
VFS block is the single source of truth for live state, WAL telemetry and ledger snapshots; the
API and workers sync to it atomically.

**Why migration discovery is lexical.** Forward-only `0xx_*.sql` files are picked up and applied
in order and recorded in `schema_migrations`, matching the PaySplit convention. Adding a migration
is just adding a file.

---

## Known limitations

- NIMC NIN verification and payment DVA provisioning are deterministic mock providers in dev;
  swap in live credentials behind the existing ports for production.
- EMQX publishing is logged rather than wired to a live MQTT client in this repository state.
- The VFS is POSIX-local; a shared object store would be needed for multi-node API deployment.
- Next.js apps are separate workspaces; a production reverse proxy is required to serve them
  under one origin.
