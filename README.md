# Tomato Live

Order dispatch and live tracking: a Go modular monolith.

## Status
- Working in memory: auth, order creation, status changes, payments, rider pings, dispatch, offer accept, admin alerts, `/docs`.
- Returns 501: tracking, track ticket, AI support.
- Not built: Postgres and Redis wiring, batching, surge, rate limits, ETA in responses, simulator.
- Data is lost on restart.

## Order request
    POST /api/orders   (header Idempotency-Key)
    {"restaurant_id":"2","items":[{"menu_item_id":"1","quantity":2}],"location":{"lat":28.55,"lng":77.55}}

Restaurants made by the test hook sell item "1" at 10000. Registered restaurants cannot take orders yet: they have no location or menu endpoint.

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
