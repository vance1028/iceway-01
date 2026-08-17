# Arctic Express Booking Coordination Service

A backend service for the **Arctic Express** dangerous-goods booking
coordination platform. The shipowner's dispatch manager allocates per-voyage
dangerous-goods slots (energy-storage cabinets, power batteries, photovoltaic
modules) to manufacturers that apply through booking agents. The service models
the full lifecycle: booking submission, deposit, dual-key slot allocation,
customs release, port gathering, dual-signed loading plans, and automated
reclaim/backfill when a winner fails to meet its obligations.

## Highlights

- **Dual-key allocation** — remaining dangerous-goods quota is frozen in order
  of descending cargo value then ascending declaration-completion time, with no
  oversell. A single-ship lithium-power threshold is enforced alongside the slot
  quota.
- **Rule enforcement** — dangerous-goods declarations must be complete seven
  natural days before sailing with a safety data sheet on file; temperature
  controlled cargo must be packed twelve hours before cut-off with retained
  measurement records; unpaid deposits never enter the allocation queue; loading
  plans are effective only after port + shipowner dual signature.
- **Failure recovery** — when a winner misses the port-gather deadline or has its
  customs declaration rejected, the slot is reclaimed and offered to the
  waitlist in priority order, with reschedule notices emitted to affected
  parties. A background worker performs this sweep automatically.
- **Concurrency safety** — all multi-step operations run inside a single
  store-wide transaction, so concurrent allocation cannot oversell.

## Layout

| Package | Responsibility |
|---|---|
| `internal/domain` | Entities, value objects, state-transition invariants |
| `internal/persistence` | In-memory, mutex-guarded store with transactions |
| `internal/app` | Application orchestration (allocation, reclaim/backfill, flows) |
| `internal/httpapi` | HTTP access layer (Go 1.22+ method+pattern mux) |
| `internal/worker` | Background reclaim sweep |
| `internal/config` | Configuration loading (defaults, JSON, env) |
| `cmd/server` | Process entry point |

## Run locally

```bash
go run ./cmd/server
# listens on :56186
```

Override with environment variables:

```bash
ARCTIC_HTTP_ADDR=:7000 ARCTIC_WORKER_INTERVAL_S=10 go run ./cmd/server
```

## Docker

```bash
docker build -t arctic-express .
docker run --rm -p 56186:56186 arctic-express
```

Multi-architecture build (amd64 + arm64):

```bash
docker buildx build --platform linux/amd64,linux/arm64 -t arctic-express .
```

The build image is pinned to `golang:1.26` (no `latest`); the final image is
`scratch` and contains only the compiled binary, exposing port `56186`.

## Main HTTP API

All bodies are JSON; times are RFC3339.

| Method | Path | Purpose |
|---|---|---|
| `POST` | `/api/voyages` | Register a voyage with DG quota + lithium limit |
| `GET`  | `/api/voyages/{id}` | Fetch a voyage |
| `POST` | `/api/bookings` | Submit a booking application |
| `GET`  | `/api/bookings/{id}` | Fetch a booking |
| `POST` | `/api/bookings/{id}/deposit` | Pay deposit and enqueue |
| `POST` | `/api/voyages/{id}/allocate` | Run dual-key allocation |
| `GET`  | `/api/voyages/{id}/allocations` | Slot usage snapshot |
| `POST` | `/api/customs` | File a customs declaration |
| `POST` | `/api/customs/{id}/clear` | Release customs |
| `POST` | `/api/customs/{id}/reject?reason=` | Reject customs → reclaim + backfill |
| `POST` | `/api/bookings/{id}/gather` | Gather cargo to port |
| `POST` | `/api/loadings` | Create a loading plan |
| `POST` | `/api/loadings/{id}/sign` | Sign (port or shipowner) |
| `POST` | `/api/bookings/{id}/load` | Load onto an effective plan |
| `POST` | `/api/admin/reclaim` | Trigger a reclaim sweep |
| `GET`  | `/api/notices` | List reschedule notices |

### Example

```bash
curl -s -X POST localhost:56186/api/voyages -d '{
  "id":"V2026-09","ship_name":"Polaris","sailing_at":"2026-09-30T08:00:00Z",
  "cutoff_at":"2026-09-28T08:00:00Z","dg_quota":10,"lithium_power_limit":5000}'
```

## Test

```bash
go test -timeout=120s -count=1 ./...
```

Tests cover normal paths, error paths, state migration, concurrent allocation
(no oversell), reclaim/backfill recovery, and the background worker — with no
external services.
