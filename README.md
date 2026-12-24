# Schedora

Schedora is a mobile-first booking marketplace PWA for Ethiopia. Customers discover salons, barbers, clinics, and tutors and book time slots; providers manage staff calendars backed by PostgreSQL exclusion constraints so double-booking is impossible.

## Fifty customers, one slot

PostgreSQL decides who gets a time, not application code. This test sends 50 booking requests for the same slot at the same moment, each from a different customer, against a real database:

```bash
go test -race -v -run 'TestConcurrencyBooking_FiftyCustomersOneSlot$' ./internal/delivery/http
```

```
    booking_concurrency_test.go:104: 50 customers, one slot: map[409 SLOT_UNAVAILABLE:49 created:1], booking rows: 1
--- PASS: TestConcurrencyBooking_FiftyCustomersOneSlot (5.97s)
```

One customer gets the booking, 49 are told the time is taken, and one row exists. CI runs every concurrency test 20 times and the nightly job runs them 100 times.

## Prerequisites

- [Docker](https://docs.docker.com/get-docker/) and Docker Compose v2
- [Go](https://go.dev/dl/) 1.25 or later
- [Node.js](https://nodejs.org/) 20+ and npm
- Code generation and quality tools:
  - `goose` (`go install github.com/pressly/goose/v3/cmd/goose@latest`)
  - `sqlc` (`go install github.com/sqlc-dev/sqlc/cmd/sqlc@latest`)
  - `oapi-codegen` (`go install github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen@latest`)
  - `golangci-lint` v2 (`go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest`)
  - `govulncheck` (`go install golang.org/x/vuln/cmd/govulncheck@latest`)

## Run everything in Docker

```bash
docker compose up -d --build
```

Then open http://localhost:5173 (stop `npm run dev` first; it uses the same port). This builds and starts the database, Redis, MinIO, the fake sign-in and push services, migrations, the API, the worker and the web app (Linux; the app services use the host network). Sign in with "Continue with Telegram" or "Continue with Google", then press Continue on the fake sign-in page. After changing code, run the same command again. Signing keys are random for each API start, so restarting the API signs everyone out.

## Quick start

1. Copy the example environment file:

   ```bash
   cp .env.example .env
   ```

2. Start the local infrastructure stack (PostgreSQL 17 + PostGIS, Redis 7, MinIO, fake OIDC, fake push) without the app containers, which would take port 8080:

   ```bash
   docker compose up -d postgres redis minio fakeoidc fakepush
   ```

3. Load environment variables and run database migrations:

   ```bash
   set -a && source .env && set +a
   goose -dir migrations postgres "$DATABASE_URL" up
   goose -dir migrations postgres "$DATABASE_URL" down
   goose -dir migrations postgres "$DATABASE_URL" up
   ```

4. Install frontend dependencies and generate code:

   ```bash
   npm --prefix web ci
   npm --prefix web run gen:swagger   # copies Swagger UI assets the API embeds
   sqlc generate
   go generate ./internal/delivery/...
   npm --prefix web run gen:api
   ```

5. Run backend checks and tests (Docker must be running for testcontainers integration tests):

   ```bash
   go vet ./...
   golangci-lint run
   govulncheck ./...
   go test ./internal/domain/... ./internal/usecase/...
   go test -race ./...
   ```

6. Run frontend checks and tests:

   ```bash
   npm --prefix web run typecheck
   npm --prefix web run lint
   npm --prefix web test
   npm --prefix web run build
   npm --prefix web run test:e2e
   ```

   The end-to-end tests need the API and worker running on a seeded database
   (steps 7 and 8).

7. Run the local servers:

   ```bash
   go run ./cmd/api
   go run ./cmd/worker
   npm --prefix web run dev
   ```

   The API listens on `:8080` (`/healthz`, `/readyz`, Swagger UI at
   `/swagger/index.html`); Prometheus metrics are on internal ports
   `127.0.0.1:9100` (API) and `127.0.0.1:9101` (worker). Startup fails fast on
   missing configuration outside development; in development, missing signing
   keys are generated per process and logged as warnings.

8. Optional: seed a sample business (development only, safe to rerun):

   ```bash
   go run ./cmd/seed
   ```

   It creates the verified "Bole Hair Studio" with two staff, three services,
   an option and a default policy. Its owner is the fake sign-in service's
   default Telegram user, so choosing "Continue" on the fake sign-in page
   signs you in as that owner.

9. Optional: measure booking latency with [k6](https://k6.io/). It fills real
   calendar time, so use a throwaway database, and start the API with
   `SIGNIN_RATE_LIMIT_PER_MINUTE=1000`:

   ```bash
   k6 run tests/load/booking.js
   ```

## Database roles

Migration `0002` creates `schedora_app` (API, subject to RLS),
`schedora_worker` (`BYPASSRLS`, background jobs) and `schedora_migrator`.
The API and worker switch to their role with `SET ROLE` on every connection
(`DB_APP_ROLE`, `DB_WORKER_ROLE`), so grants and RLS apply even when
`DATABASE_URL` logs in as a superuser locally. Every new table needs explicit
grants in its migration: `SELECT app_grant_read_write('table')`, or
`SELECT app_grant_append_only('table')` for append-only tables.

## Repository layout

| Directory | Purpose |
|---|---|
| `cmd/api/` | API binary entry point |
| `cmd/worker/` | Worker binary: outbox dispatcher and scheduled jobs |
| `internal/domain/` | Pure business rules: state machine, windows, availability, money, policies (standard library only) |
| `internal/usecase/` | Application services, one file per use case |
| `internal/repository/` | SQL access, transactions, locks, RLS settings, error mapping |
| `internal/repository/queries/` | `sqlc` `.sql` query files |
| `internal/delivery/http/` | HTTP handlers, middleware, response envelopes (implements generated OpenAPI interfaces) |
| `internal/worker/` | Background job implementations |
| `internal/platform/` | Config, logging, OIDC, push, storage, Redis clients |
| `internal/testutil/` | `testcontainers` setup, fixtures, `fakeoidc` and `fakepush` services |
| `migrations/` | `goose` SQL migrations (`NNNN_description.sql`) |
| `api/` | OpenAPI 3.1 contract (`api/openapi.yaml`) for server types and the TypeScript client |
| `web/` | React 19 + TypeScript PWA |
| `web/src/api/` | Generated TypeScript API client (do not edit by hand) |
| `web/src/features/` | Feature modules (search, booking, calendar, admin, etc.) |
| `web/src/components/` | Shared UI components |
| `web/src/styles/` | Design tokens and global stylesheets |
| `web/src/sw/` | Workbox service worker |
| `tests/load/` | k6 load test scripts |
| `tests/e2e/` | Playwright end-to-end specs |
| `docs/adr/` | Architecture decision records |
| `docs/diagrams/` | Mermaid diagram sources |
| `docs/prd/` | Product requirements (`schedora.md`) |
| `docs/spec/` | Technical specification (`schedora-tech-spec.md`) |
| `docs/ui/` | UI flow specification (`UI_FLOW_SPEC.md`) |
| `docs/plan/` | Stage implementation plan (`IMPLEMENTATION_PLAN.md`) |
