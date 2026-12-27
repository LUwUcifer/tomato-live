# Tomato Live

Order dispatch and live tracking: a Go modular monolith.

## Status
- Working on Postgres and Redis: auth, order creation, status changes, payments, rider pings, dispatch, offer accept, admin alerts, live tracking with ETA, `/docs`.
- Returns 501: AI support.
- With a database, dispatch runs on an Asynq queue fed by the outbox.
- AI support, delay reasons, rate limits, batching and surge handling. Not built: ETA in responses, simulator.
- Without `DATABASE_URL` (as in `make run`), data is kept in memory and lost on restart.
- Migrations run at startup.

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
First run `go mod tidy` once to download libraries and create go.sum.

    make test
    make run
For Docker: copy .env.example to .env, fill it in, run scripts/prepare-osrm.sh, then make up.

If you started Compose before migrations moved into the app, reset the old database once with `docker compose down -v` (this deletes its data).

Store tests need real servers and **wipe them**:

    TEST_DATABASE_URL=postgres://... TEST_REDIS_ADDR=localhost:6379 go test ./internal/pgstore/

## Build order
1. Auth, test hooks, first deployment
2. Orders and payments
3. Locations and dispatch, with race tests
4. Tracking and ETA
5. AI support, rate limiting, batching, surge
6. Simulator, load test, docs

## Tracking channel
WebSocket at `GET /api/orders/:id/track`, for the customer who owns the order.
Send `Authorization: Bearer <token>`, or from a browser call `POST /api/orders/:id/track-ticket` and connect with `?ticket=<ticket>` (single use, 30 s).

    {"type":"snapshot","order":{"id":"5","status":"ACCEPTED","total":20000,"time_updated":"..."}}
    {"type":"status","order":{...}}
    {"type":"location","location":{"lat":28.55,"lng":77.55}}
    {"type":"eta","eta_seconds":900}

`location` and `status` messages are sent as changes happen, through Redis pub/sub. The ETA is recalculated at most every 15 s, so after a status change it can take that long to update. A slow client skips old positions. If OSRM fails, the ETA uses straight-line distance x 1.3 at 20 km/h.

The server pings every 15 s and closes after DELIVERED or CANCELLED. After a disconnect, connect again (with a new ticket in a browser) to get a fresh snapshot.

See docs/DECISIONS.md for open points.

## Support and limits

`POST /api/support/ask` takes `{"question", "order_id"?}` and answers from the caller's own order. Without `ANTHROPIC_API_KEY`, or if the model fails, a template answers. `facts` in the response come from the database; the model's wording is not checked against them. Admins see late orders at `GET /api/admin/delays`.

| Limit | Variable | Default | With eval hooks on |
| --- | --- | --- | --- |
| Register and login, per IP per minute | `LIMIT_LOGIN_PER_MINUTE` | 10 | 60 |
| Orders, per customer per minute | `LIMIT_ORDERS_PER_MINUTE` | 60 | 300 |
| Pings, per rider per second | `LIMIT_PINGS_PER_SECOND` | 2 | 2 |
| Support, per customer per minute | `LIMIT_SUPPORT_PER_MINUTE` | 5 | 5 |

0 turns a limit off.
