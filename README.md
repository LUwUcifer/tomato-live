# Tomato Live

Order dispatch and live tracking: a Go modular monolith.

## Status
- Working against a temporary in-memory store: `POST /api/eval/actors`, `GET /api/riders/:id/offers`, `GET /api/orders/:id`, `POST /api/payments/webhook`, `/docs`.
- Auth: `POST /api/auth/register`, `POST /api/auth/login`, `GET /api/auth/me`. Status changes: `POST /api/orders/:id/status`.
- Returns 501: order creation, location pings, offer accept, tracking and support.
- Nothing creates orders or offers yet, so the running server has none. Data is lost on restart.
- `/openapi.json` is hand-written until Huma is added.

## Roles
| Role | Status changes on their own orders |
| --- | --- |
| customer | CANCELLED, within the window |
| restaurant | ACCEPTED (paid orders), READY, CANCELLED within the window |
| rider | PICKED_UP, DELIVERED (assigned orders) |
| admin | CANCELLED any order before pickup |

`time_updated` is set by the server on each status change.

## Run
    make test
    make run
For Docker: copy .env.example to .env, fill it in, run scripts/prepare-osrm.sh, then make up.

## Build order
1. Auth, test hooks, first deployment
2. Orders and payments
3. Locations and dispatch, with race tests
4. Tracking and ETA
5. AI support, rate limiting, batching, surge
6. Simulator, load test, docs

## Tracking channel (planned, returns 501 today)
WebSocket at `GET /api/orders/:id/track`, for the customer who owns the order.
- Auth: `Authorization: Bearer <token>`. Browsers first call `POST /api/orders/:id/track-ticket` for a single-use, 30 s ticket.
- Server messages: a snapshot on connect, then status, location and ETA updates.
- The server pings every 15 s and closes after DELIVERED or CANCELLED.
- Message schemas and how the ticket is passed will be documented with the implementation.
See docs/DECISIONS.md for open points.
