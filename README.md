# Tomato Live

Backend for food order dispatch and live tracking, built for one city doing
50,000 orders a day. One Go application with clear modules, using Postgres,
Redis and OSRM.

- [SETUP.md](SETUP.md): how to run and deploy it, and which keys you need
- [DEPLOY.md](DEPLOY.md): putting it on AWS, step by step
- [ARCHITECTURE.md](ARCHITECTURE.md): design, data model and guarantees
- [docs/DECISIONS.md](docs/DECISIONS.md): choices made where the brief was silent
- `/docs` on a running server: interactive API reference (`/openapi.json` for the spec)

## Features

- JWT auth with customer, restaurant, rider and admin roles
- Order state machine with cancellation windows and idempotent creation
- Rider location pings in Redis GEO; riders silent for 60 s go offline
- Queue-based dispatch with 30 s offers and no double assignment
- Live tracking over WebSocket with a recalculated ETA
- Signed, deduplicated payment webhooks
- AI support answering from order data, and delay reasons for ops
- Batching two orders, rush-hour assignment and rate limiting

## Quick start

Needs Go 1.24 or later. Data is kept in memory.

    WEBHOOK_SECRET=whsec_aiopen_r2_test make run

Then, in another terminal:

    go run ./cmd/simulator -orders 5 -riders 5

## Order flow

    customer   POST /api/orders                        PLACED
    provider   POST /api/payments/webhook              paid
    restaurant POST /api/orders/:id/status             ACCEPTED, then READY
    dispatcher offers the order to a rider
    rider      POST /api/riders/:id/offers/:offerId/accept
    rider      POST /api/orders/:id/status             PICKED_UP, then DELIVERED

## API

| Endpoint | Caller |
| --- | --- |
| `POST /api/auth/register`, `POST /api/auth/login` | Public |
| `GET /api/auth/me` | Any signed-in user |
| `PUT /api/restaurants/:id/location` | That restaurant |
| `PUT /api/restaurants/:id/menu/:itemId` | That restaurant |
| `GET /api/restaurants/:id/menu` | Any signed-in user |
| `POST /api/orders` (with `Idempotency-Key`) | Customer |
| `GET /api/orders/:id` | Parties to the order, admin |
| `POST /api/orders/:id/status` | By role, see below |
| `GET /api/orders/:id/track` (WebSocket) | Customer who owns the order |
| `POST /api/orders/:id/track-ticket` | Customer who owns the order |
| `POST /api/riders/:id/location` | That rider |
| `GET /api/riders/:id/offers` | That rider |
| `POST /api/riders/:id/offers/:offerId/accept` | That rider |
| `POST /api/payments/webhook` | Payment provider, by signature |
| `POST /api/support/ask` | Customer |
| `GET /api/admin/alerts`, `GET /api/admin/delays` | Admin |
| `POST /api/eval/actors` | Anyone, only with `ENABLE_EVAL_HOOKS=true` |

| Role | Status changes on their own orders |
| --- | --- |
| customer | `CANCELLED`, within the window |
| restaurant | `ACCEPTED` (paid orders), `READY`, `CANCELLED` within the window |
| rider | `PICKED_UP`, `DELIVERED` (assigned orders) |
| admin | `CANCELLED`, any order before pickup |

Errors share one shape: code, message, details and request ID.

### Set up a restaurant

Register with role `restaurant`, then use the returned ID and token. Set the
location before adding items.

    PUT /api/restaurants/:id/location      {"lat":28.55,"lng":77.55}
    PUT /api/restaurants/:id/menu/1        {"name":"Dosa","price":12000}

Prices are integers in paise. Sending the same item ID again replaces it.

### Create an order

    POST /api/orders   (header Idempotency-Key)
    {"restaurant_id":"2","items":[{"menu_item_id":"1","quantity":2}],"location":{"lat":28.55,"lng":77.55}}

The total is calculated by the server. Restaurants made by the test hook sell
item `"1"` at 10000.

### Tracking channel

WebSocket at `GET /api/orders/:id/track`. Send `Authorization: Bearer <token>`,
or from a browser call `POST /api/orders/:id/track-ticket` and connect with
`?ticket=<ticket>` (single use, 30 s).

    {"type":"snapshot","order":{"id":"5","status":"ACCEPTED","total":20000,"time_updated":"..."}}
    {"type":"status","order":{...}}
    {"type":"location","location":{"lat":28.55,"lng":77.55}}
    {"type":"eta","eta_seconds":900}

The server pings every 15 s and closes after `DELIVERED` or `CANCELLED`. After a
disconnect, connect again to get a fresh snapshot.

## Tests and load

    make test     # unit tests
    make sim      # 200 orders, 100 riders
    make load     # 300 orders in 2 minutes

Test results and how to run the store tests are in [SETUP.md](SETUP.md).

## Layout

| Path | Contents |
| --- | --- |
| `cmd/api`, `cmd/simulator` | Server and load simulator |
| `internal/` | Application modules |
| `db/migrations` | Schema, applied at startup |
| `scripts/`, `deploy/` | Deployment, backup, map build, checks |

## Known limits

- Menu items can be added or changed, but not removed.
- There is no endpoint that lists restaurants: customers need the ID.
- Travel times ignore live traffic.
- The AI model's wording is not checked against the returned facts.
- It runs on one server, so that server is a single point of failure.
