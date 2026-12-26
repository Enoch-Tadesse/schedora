# CLAUDE.md

## Project

Schedora is a mobile-first booking marketplace set in New York. Customers find salons, barbers, clinics and tutors and book time slots; providers run staff calendars that can never be double-booked. Single-location providers, English only, PWA only.

- Product requirements: `docs/prd/schedora.md` (PRD-2026-001). Technical spec: `docs/spec/schedora-tech-spec.md` (TSP-2026-001). The spec is the source of truth for schema, API, rules and error codes. If code and spec disagree, stop and ask; do not silently pick one.
- Core parts: booking engine (PostgreSQL-enforced conflicts), booking lifecycle (approval, deposits, no-shows, disputes), schedules with impact preview, notifications (in-app inbox and Web Push), search, admin.

## Stack

- Backend: Go 1.25+, `chi`, `pgx` v5, `sqlc`, `goose`, `oapi-codegen`, `log/slog`.
- Database: PostgreSQL 17 with PostGIS, `btree_gist`, `pg_trgm`. Redis 7 for availability cache and rate limits only. MinIO (S3-compatible) for uploads.
- Frontend: React 19, TypeScript 5, Vite, TanStack Query, React Router, Workbox, Leaflet, Tailwind CSS 4 and shadcn/ui (components in `web/src/components/ui`, themed by the design tokens). Package manager: **npm** (lockfile committed).
- Auth: Telegram and Google OIDC (`coreos/go-oidc`), TOTP (`pquerna/otp`). Push: `webpush-go`.
- Tests: Go `testing`, `testcontainers-go`, k6, Vitest, Testing Library, Playwright, axe-core, Lighthouse CI.

**Do not add:**
- ORMs (GORM, ent, Bun) or query builders. Write SQL in `sqlc` query files.
- SMS, email or Telegram messaging, passwords or OTP. Notifications are inbox plus Web Push only; sign-in is Telegram or Google only, plus the demo accounts where `DEMO_SIGN_IN` is on (refused outside development and test).
- Third-party analytics, SaaS error trackers, Firebase, Google Maps SDK, or any service that sends personal data abroad (data residency is an open legal decision).
- Redux, moment.js, axios, or a second UI kit. Use the generated API client (fetch), shadcn/ui and CSS variables from the design tokens. Radix Dialog and Sheet inject style tags that the content security policy blocks: use `Modal` and `AppMenu`.
- New dependencies without asking first.

## Repository map

```
cmd/api/              API binary entry point
cmd/worker/           Worker binary: outbox dispatcher and scheduled jobs
internal/domain/      Pure rules: state machine, windows, availability, money, policies. Standard library only.
internal/usecase/     Application services: one file per use case (booking_create.go, schedule_change.go, ...)
internal/repository/  SQL access, transactions, locks, RLS settings, error mapping
internal/repository/queries/   sqlc .sql files
internal/delivery/http/        Handlers, middleware, envelopes (implements generated OpenAPI interfaces)
internal/worker/      Job implementations (one file per job in spec Appendix A)
internal/platform/    Config, logging, OIDC, push, storage, Redis clients
internal/testutil/    testcontainers setup, fixtures, fake OIDC and fake push service
migrations/           goose SQL migrations (NNNN_description.sql)
api/openapi.yaml      API contract (source for server types and the TS client)
web/                  React PWA
web/src/api/          Generated client. Do not edit by hand.
web/src/features/     One folder per feature (search, booking, calendar, admin, ...)
web/src/components/   Shared components
web/src/styles/tokens.css   Design tokens from spec Appendix C
web/src/sw/           Service worker
tests/load/           k6 scripts
tests/e2e/            Playwright specs
docs/adr/             Architecture decision records
docs/diagrams/        Mermaid sources
```

New code: a business rule goes in `domain`, orchestration in `usecase`, SQL in `queries/` plus `repository`, HTTP in `delivery`. A new endpoint starts in `api/openapi.yaml`.

## Commands

```bash
# Local stack (PostgreSQL, Redis, MinIO, fake OIDC, fake push)
docker compose up -d

# Database
goose -dir migrations postgres "$DATABASE_URL" up
goose -dir migrations postgres "$DATABASE_URL" down    # must work for every new migration

# Code generation (run after changing queries or openapi.yaml; commit the output)
sqlc generate
go generate ./internal/delivery/...          # oapi-codegen server types
npm --prefix web run gen:api                 # TypeScript client

# Run
go run ./cmd/api
go run ./cmd/worker
npm --prefix web run dev

# Backend checks
go vet ./...
golangci-lint run
govulncheck ./...
go test ./internal/domain/... ./internal/usecase/...        # fast, no Docker
go test -race ./...                                          # full, needs Docker for testcontainers
go test -race -run 'Concurrency' -count=20 ./internal/...    # concurrency suite

# Frontend checks
npm --prefix web run typecheck      # tsc --noEmit
npm --prefix web run lint
npm --prefix web test               # Vitest
npm --prefix web run build
npx --prefix web playwright test    # end to end, needs the local stack running

# Load (nightly, optional locally)
k6 run tests/load/booking.js
```

## Conventions

**Data**
- IDs: 3-letter prefix + `_` + 20 Crockford base32 chars (`bkg_`, `prv_`, `stf_`, ...). UUIDs only for tokens, sessions and junction rows. Prefixes are listed in spec section 3.2.
- `snake_case` everywhere: SQL, JSON fields, query parameters.
- Timestamps are `timestamptz` in UTC. Never use `time.Local`. Local wall-clock values exist only in schedule rules, always with the provider's IANA zone.
- Ranges are half-open `[start, end)` `tstzrange`. Back-to-back bookings must not overlap.
- Money is `int64` minor units plus a currency code. Never floats.
- Soft delete with `deleted_at`. `booking_history`, `ledger_entries`, `policy_versions` and `audit_log` are append-only: never UPDATE or DELETE them.
- Denormalized counters change in the same transaction as the row they count.
- Enums are `text` with `CHECK` constraints.

**API**
- Everything JSON lives under `/v1`. Success: `{"success": true, "data": ...}`. Error: `{"success": false, "error": {"code", "message", "details"}}`. Every 5xx uses the message `internal server error`.
- Error codes are `UPPER_SNAKE_CASE` and must exist in spec section 4.14. Add new codes there first.
- Hidden or unauthorized resources return `404`, never `403`.
- Pagination is keyset: `?cursor=&limit=` returning `{items, next_cursor}`.
- Writes that change bookings, payments or cases require `Idempotency-Key`; booking changes require `expected_version`.
- User-facing text is sentence case with no exclamation marks. Transient notices are a 2 second top message, never a bottom snackbar.

**Gotchas (these are the bugs this codebase exists to prevent)**
- PostgreSQL decides correctness. Never read Redis inside a write transaction, and never check overlap in Go instead of relying on the exclusion constraints.
- Lock order in a write: idempotency row, customer advisory lock, `providers` row, staff rows, booking rows. Schedule changes lock staff rows `FOR UPDATE` in ascending ID. Do not invent a new order.
- Map PostgreSQL errors by SQLSTATE (`23P01`, `23505`, `23503`, `40P01`, `40001`), never by message text. Retry `40P01` and `40001` up to 3 times.
- The idempotency hash covers method, full path and body. Store `2xx`, `409` and `422` responses; never store `5xx`.
- Treat `pending` bookings past `expires_at` as expired in every read and count, even before the expiry job runs.
- Side effects that leave the database (push, cache bumps, `next_open_slots`) go through the outbox in the same transaction. Never send push from a request handler.
- Every calendar-affecting change goes through schedule-change preview and commit. Do not add a direct PATCH that moves working time.
- Every transaction sets `app.scope` and its IDs with `SET LOCAL` for RLS. A query that returns nothing in tests is often a missing scope.
- `internal/domain` must not import `repository`, `platform`, `pgx`, Redis or HTTP packages (enforced by `depguard`).
- Do not edit generated files (`*.sql.go`, `internal/delivery/http/gen*.go`, `web/src/api/`). Change the source and regenerate.
- Migrations are expand-then-contract: a release never drops or renames something the previous release still uses.
- Logs never contain tokens, cookies or full phone numbers (mask to the last 3 digits).
- Frontend: no tokens in `localStorage`, `sessionStorage` or IndexedDB. The offline calendar cache holds no phone numbers.

**Style**
- Go: `gofmt` and `goimports`; errors wrapped with `%w`; context first parameter; no global state outside `main`.
- TypeScript: strict mode, no `any`, no default exports except route components, components in `PascalCase.tsx`, hooks `useThing.ts`.
- SQL: lowercase keywords are fine; one query per `-- name:` block; explicit column lists, never `SELECT *`.

## Testing

What to write for a change:
- **Domain rule** (windows, availability, deposits, quiet hours, money): table-driven unit tests in the same package, including boundaries (exactly at cutoff, DST gap, overnight shift, zero denominators).
- **Anything touching SQL, locks, constraints or RLS**: integration test against real PostgreSQL via `internal/testutil` (testcontainers). Never mock the database for these.
- **Concurrency-sensitive paths** (booking, reschedule, approvals, caps, ledger confirmations, schedule changes): a test named `TestConcurrency...` that fires N goroutines at once and asserts exact outcomes, for example 50 requests to one slot give 1 success, 49 `SLOT_UNAVAILABLE` and 1 row.
- **New endpoint**: handler test for success, each documented error code and the `404` rule for other tenants and roles. Add the route to the authorization matrix test.
- **Frontend**: Vitest for logic and components; Playwright when the change affects a critical flow listed in spec section 9.
- **Bug fix**: first write a failing test that reproduces it, then fix.

Rules:
- Tests use fixed clocks (inject `clock.Clock`); never `time.Sleep` to wait for state.
- Each integration test gets its own database; no shared mutable fixtures.
- Test names describe behavior: `TestBookingCreate_RejectsOverlapIncludingBuffer`.
- A flaky test is a bug. Fix it or ask; do not add retries or skip it.
- Do not weaken, delete or skip an existing test to make a change pass.

## Before you say you're done

1. Regenerate code if queries or `api/openapi.yaml` changed, and confirm the generated diff is committed.
2. `go vet ./... && golangci-lint run && go test -race ./...`
3. If the change touches booking, scheduling, ledger or notifications: run the concurrency suite (`-count=20`).
4. If `web/` changed: `npm --prefix web run typecheck && npm --prefix web run lint && npm --prefix web test && npm --prefix web run build`.
5. If a migration was added: run `up`, `down`, `up` on a seeded local database.
6. If behavior, schema, routes or error codes changed: update the spec section in the same commit.
7. Report what you ran and the results. Never claim tests pass without running them.

## Commits

- Conventional Commits, imperative, lowercase, ≤ 72 characters: `feat(booking): reject overlaps that include buffers`. Types: `feat`, `fix`, `refactor`, `test`, `docs`, `chore`, `perf`, `build`, `ci`. Scope is the area (`booking`, `schedule`, `ledger`, `notify`, `search`, `admin`, `auth`, `web`, `db`).
- Body only when the why is not obvious: one or two short lines. No summaries of the diff, no bullet lists of files.
- Do not add `Co-Authored-By` trailers, "Generated with" lines, or any mention of Claude or Anthropic.
- One logical change per commit. Generated code goes in the same commit as its source change.
- Never commit secrets, `.env` files or real customer data. Test data is synthetic.
- Do not push, force-push, rebase shared branches or merge unless asked. Work on a branch named `type/short-description`, for example `fix/lazy-expiry-cap-count`.
