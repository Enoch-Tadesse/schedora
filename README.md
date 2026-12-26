# Schedora

A booking marketplace for local services, set in New York. Customers find salons, barbers, clinics and tutors and book a time. Businesses run staff calendars that cannot be double-booked, because PostgreSQL refuses the second booking.

Go, PostgreSQL 17 with PostGIS, Redis, React 19 and TypeScript, installable as a PWA.

![Home page: choose a kind of business and an area](.github/screenshots/home.jpg)

| Find a place | Take several services in one visit |
|---|---|
| ![Search results with the earliest free time of each business, next to a map of New York](.github/screenshots/search.jpg) | ![Free times for a haircut and a beard trim together](.github/screenshots/times.jpg) |
| **Manage the booking** | **The front desk's day** |
| ![A confirmed booking that can be moved or cancelled](.github/screenshots/booking.jpg) | ![Staff calendar with bookings and free times](.github/screenshots/calendar.jpg) |
| **Leave that hits two bookings: decide each before it counts** | **An admin decides a disputed no-show** |
| ![Review of the bookings that a day off affects](.github/screenshots/review.jpg) | ![A dispute with evidence, history and possible decisions](.github/screenshots/dispute.jpg) |

## Try the demo

You need Docker with Compose v2 on Linux (the app containers use the host network) and free ports 5173, 8080, 8090, 8091, 5432, 6379, 9000 and 9001.

```bash
docker compose --profile demo up -d --build
```

Open http://localhost:5173, choose "Sign in" and pick one of the four demo accounts on that page. You need no account of your own.

| Account | What to look at |
|---|---|
| Maya Chen, customer | Search for a spa in SoHo, book two services in one visit, move it, cancel it. "My bookings" has past and coming ones. |
| Priya Shah, front desk | Today's calendar of Foxglove Barbers, a walk-in booking, and three requests waiting for an answer. |
| Daniel Rivera, business owner | Give Hannah a day off next week and see which bookings it affects. Services, policies, team and the QR code are in the menu. |
| Tom Becker, platform admin | Two applications with documents, a disputed no-show with a receipt, and a report about a locked gate. |

The demo accounts skip the two-step code that owners and admins are asked for otherwise. "Continue with Telegram" and "Continue with Google" lead to a local stand-in until you set the client IDs and secrets of your own Telegram bot and Google project (`TELEGRAM_OIDC_*` and `GOOGLE_OIDC_*` in `.env.example`). All businesses, people and documents in the demo are made up, and the shop pictures are public domain photos.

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

## How it works

- **The database keeps the calendar honest.** Two exclusion constraints on `tstzrange` stop overlapping bookings of a staff member (cleaning time included) and of a customer. Application code never decides whether a time is free.
- **Retries are safe.** Booking and case changes need an `Idempotency-Key`. A lost answer can be asked for again without booking twice.
- **Changing working hours shows its consequences first.** A preview lists every booking that loses its time. The change is saved together with a decision for each, or not at all.
- **Messages leave through an outbox.** Push messages and cache updates are written in the same transaction as the booking and sent by a separate worker, so a crash loses neither.
- **Tenants are separated in the database.** Row-level security limits every transaction to its customer or business. Somebody else's booking answers `404`, never `403`.
- **One contract.** `api/openapi.yaml` generates the Go server types and the TypeScript client. A test walks the contract and calls every business and admin route as each role.
- **The front desk keeps working without a connection.** The last calendar stays readable, without phone numbers or private leave reasons, and disappears at sign-out. Nothing is queued to surprise anyone later.
- **Time zones and money are explicit.** Times are stored in UTC, and local times exist only in schedule rules with the zone of the business. Money is whole minor units.

```mermaid
flowchart LR
  PWA["React PWA and service worker"] -->|"/v1, JSON"| API["Go API"]
  API --> PG[("PostgreSQL + PostGIS")]
  API --> Redis[("Redis: free times, rate limits")]
  API --> S3[("S3 storage: photos, evidence")]
  PG -->|outbox| Worker["Go worker: messages and scheduled jobs"]
  Worker --> Push["Web Push"]
  Worker --> PG
  Push --> PWA
```

## What is tested

- About 350 Go tests. Everything that touches SQL runs against a real PostgreSQL in a container; the database is never mocked.
- 35 concurrency tests that fire simultaneous requests and check the exact outcome.
- 387 frontend tests, and 29 browser tests that also check accessibility with axe. The browser tests run under the same content security policy as the real server and fail if it blocks anything.
- After the browser tests, CI searches the server logs for tokens and phone numbers.
- The API contract is walked route by route: whatever is not listed as public must answer a signed-out caller with `401`.
- CI runs the newest migration up, down and up again.

## Put it online

[deploy/server](deploy/server/README.md) runs everything on one machine with automatic HTTPS and nightly database dumps, either as a public demo or for real customers.

## What is not built yet

Paying deposits, reviews, family profiles, an incident mode, and account deletion. Businesses can describe a deposit in their policy, but customers cannot pay it in the app.

# Development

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

`docker compose up -d --build` starts the same as the demo, without the sample data. Stop `npm run dev` first; it uses the same port. Run it again after changing code. Signing keys are random for each API start, so restarting the API signs everyone out.

## Work on the code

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

   It creates the verified "Juniper Hair Studio" with two staff, three services,
   an option and a default policy. Its owner is the fake sign-in service's
   default Telegram user, so choosing "Continue" on the fake sign-in page
   signs you in as that owner. `go run ./cmd/seed demo` adds the demo data on
   top.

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
